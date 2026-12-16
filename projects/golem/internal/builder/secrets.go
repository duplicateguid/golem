package builder

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
)

// RequiredSecretsLabel is the Dockerfile LABEL key that declares which of the
// BuildKit secrets a Dockerfile mounts are MANDATORY for a CI/publishing build.
// The value is a comma-separated list of secret ids (e.g.
// LABEL golem.required-secrets="aqua_github_token").
//
// The label exists because "the Dockerfile mounts a secret" and "the image is
// broken without it" are different statements. A secret mount is optional by
// default: `docker build` happily omits it, the RUN step sees no secret file
// and the image builds. That is the right behavior for a developer build, and
// exactly the wrong behavior for the pipeline that publishes the image — a
// missing secret there produces a silently degraded image rather than a failed
// build. Listing a secret here makes it a publication gate: in CI, Golem
// refuses to invoke `docker build` at all unless the secret is available.
const RequiredSecretsLabel = "golem.required-secrets"

// dockerSecretFlag is the CLI flag used to forward a BuildKit secret.
const dockerSecretFlag = "--secret"

// mountFlagRe matches a RUN --mount=<spec> flag. The spec is a comma-separated
// key=value list; secretIDFromMount decides whether it is a secret mount.
var mountFlagRe = regexp.MustCompile(`--mount=(\S+)`)

// secretEnvLookup resolves the environment variable backing a build secret.
// Seam for deterministic tests.
var secretEnvLookup = os.Getenv

// isCIFn reports whether this is a CI build. Seam for deterministic tests;
// preflight.IsCI is the single canonical CI definition for all of Golem.
var isCIFn = preflight.IsCI

// SecretEnvVar returns the environment variable name that supplies the given
// BuildKit secret id. The mapping is the conventional one: upper-cased, with
// separators normalized to underscores (aqua_github_token →
// AQUA_GITHUB_TOKEN). Deriving it rather than configuring it keeps a secret's
// two spellings from drifting apart.
func SecretEnvVar(id string) string {
	replacer := strings.NewReplacer("-", "_", ".", "_")
	return strings.ToUpper(replacer.Replace(id))
}

// secretIDFromMount extracts the secret id from a --mount= flag spec, and
// reports whether the mount is in fact a secret mount with a named id.
// An anonymous secret mount (no id=) cannot be forwarded by name and is
// therefore not reported.
func secretIDFromMount(spec string) (string, bool) {
	var isSecret bool
	var id string
	for _, field := range strings.Split(spec, ",") {
		key, value, found := strings.Cut(field, "=")
		if !found {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "type":
			isSecret = strings.EqualFold(strings.TrimSpace(value), "secret")
		case "id":
			id = strings.TrimSpace(value)
		}
	}
	if !isSecret || id == "" {
		return "", false
	}
	return id, true
}

// ParseBuildSecrets reads a Dockerfile and returns the ids of every BuildKit
// secret it mounts (RUN --mount=type=secret,id=<id>), in first-appearance
// order and without duplicates. A Dockerfile that does not exist declares no
// secrets: that is docker build's error to report, not this parser's.
func ParseBuildSecrets(dockerfilePath string) ([]string, error) {
	f, err := os.Open(dockerfilePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("opening Dockerfile %s: %w", dockerfilePath, err)
	}
	defer func() { _ = f.Close() }()

	var ids []string
	seen := map[string]bool{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		for _, m := range mountFlagRe.FindAllStringSubmatch(scanner.Text(), -1) {
			id, ok := secretIDFromMount(m[1])
			if !ok || seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf(errFmtReadingDockerfile, dockerfilePath, err)
	}
	return ids, nil
}

// ParseRequiredSecrets reads the LABEL golem.required-secrets directive and
// returns the secret ids it lists. Returns nil (not an error) when the label
// is absent or empty. As with ParseBuildSecrets, a Dockerfile that does not
// exist declares nothing: reporting its absence is docker build's job.
func ParseRequiredSecrets(dockerfilePath string) ([]string, error) {
	if _, err := os.Stat(dockerfilePath); os.IsNotExist(err) {
		return nil, nil
	}
	return parseLabelList(dockerfilePath, requiredSecretsRe)
}

// secretPlan is the outcome of matching a Dockerfile's declared secrets
// against the environment.
type secretPlan struct {
	// args are the --secret flags to append to docker build.
	args []string
	// missingRequired lists "id (ENV_VAR)" for required secrets with no value.
	missingRequired []string
	// skippedOptional lists ids of optional secrets with no value.
	skippedOptional []string
}

// planSecrets matches each declared secret against the environment. It makes
// no policy decision about missing required secrets; that is the caller's job,
// because the same absence is fatal in CI and merely notable locally.
func planSecrets(declared []string, required map[string]bool) secretPlan {
	var plan secretPlan
	for _, id := range declared {
		env := SecretEnvVar(id)
		if secretEnvLookup(env) != "" {
			plan.args = append(plan.args, dockerSecretFlag, fmt.Sprintf("id=%s,env=%s", id, env))
			continue
		}
		if required[id] {
			plan.missingRequired = append(plan.missingRequired, fmt.Sprintf("%s (%s)", id, env))
			continue
		}
		plan.skippedOptional = append(plan.skippedOptional, id)
	}
	return plan
}

// validateRequiredAreDeclared fails when golem.required-secrets names a
// secret the Dockerfile never mounts. Such an entry can never be satisfied and
// would otherwise sit there looking like an enforced gate while enforcing
// nothing — the same class of defect this label exists to prevent.
func validateRequiredAreDeclared(imageName string, declared []string, required []string) error {
	declaredSet := make(map[string]bool, len(declared))
	for _, id := range declared {
		declaredSet[id] = true
	}
	var undeclared []string
	for _, id := range required {
		if !declaredSet[id] {
			undeclared = append(undeclared, id)
		}
	}
	if len(undeclared) == 0 {
		return nil
	}
	return fmt.Errorf(
		"%s: %s lists %s, but the Dockerfile mounts no such BuildKit secret (declared: %s)",
		imageName, RequiredSecretsLabel, strings.Join(undeclared, ", "), declaredList(declared))
}

// declaredList renders the declared-secret set for an error message.
func declaredList(declared []string) string {
	if len(declared) == 0 {
		return "none"
	}
	return strings.Join(declared, ", ")
}

// buildSecretArgs returns the --secret flags for a Dockerfile's declared
// BuildKit secrets, forwarding each from its conventional environment
// variable.
//
// In CI a secret listed in LABEL golem.required-secrets whose environment
// variable is unset is a hard error: the build is refused before docker runs.
// This is the half of the mintaka defect that lived outside the Dockerfile —
// the publishing pipeline never passed `aqua_github_token`, so every published
// image took the Dockerfile's "no token" branch and shipped without the
// private tool baked in. Nothing failed, because nothing was checked.
//
// Outside CI the same absence is only logged: building the image without the
// private tooling is a deliberate developer affordance.
func buildSecretArgs(imageName, dockerfilePath string) ([]string, error) {
	declared, err := ParseBuildSecrets(dockerfilePath)
	if err != nil {
		return nil, err
	}
	required, err := ParseRequiredSecrets(dockerfilePath)
	if err != nil {
		return nil, fmt.Errorf("parsing required secrets for %s: %w", imageName, err)
	}
	if err := validateRequiredAreDeclared(imageName, declared, required); err != nil {
		return nil, err
	}
	if len(declared) == 0 {
		return nil, nil
	}

	requiredSet := make(map[string]bool, len(required))
	for _, id := range required {
		requiredSet[id] = true
	}
	plan := planSecrets(declared, requiredSet)

	for _, id := range plan.skippedOptional {
		log.Debugf("Build secret %q not set (%s); building %s without it", id, SecretEnvVar(id), imageName)
	}
	if len(plan.missingRequired) == 0 {
		return plan.args, nil
	}
	return nil, missingSecretsResult(imageName, plan.missingRequired)
}

// missingSecretsResult turns absent required secrets into a hard error in CI
// and a warning everywhere else.
func missingSecretsResult(imageName string, missing []string) error {
	joined := strings.Join(missing, ", ")
	if isCIFn() {
		return fmt.Errorf(
			"%s: required build secret(s) unavailable: %s. "+
				"The Dockerfile mounts them and %s marks them mandatory, so building without them "+
				"would publish a silently degraded image. Export the environment variable(s) in the "+
				"publishing pipeline",
			imageName, joined, RequiredSecretsLabel)
	}
	log.Warnf(
		"Building %s WITHOUT required build secret(s): %s. This is allowed for a local build, "+
			"but the resulting image is not publishable.", imageName, joined)
	return nil
}
