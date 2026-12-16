// Package builder provides container image and Helm chart build functionality.
// It shells out to docker and helm CLIs via os/exec rather than embedding
// SDKs, keeping the dependency footprint small and matching the approach
// used by the legacy taskfiles.
package builder

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// Runner is the command runner used to execute docker and syft CLI commands.
// Tests can replace this with a fake to avoid shelling out to real tools.
// In production, callers should set this to their *taskrunner.TaskRunner instance.
var Runner taskrunner.CommandRunner

// DependsOnLabel is the Dockerfile LABEL key that declares which project
// artifacts a container requires.  The value is a comma-separated list of
// project directory names (e.g. LABEL golem.depends-on="api,worker").
const DependsOnLabel = "golem.depends-on"

// dockerLabelFlag is the CLI flag used to inject OCI metadata into docker build.
const dockerLabelFlag = "--label"

// OCI annotation keys used for dynamic build-time labels.
// These are injected via docker build --label so they don't bust the layer cache.
const (
	OCILabelVersion  = "org.opencontainers.image.version"
	OCILabelRevision = "org.opencontainers.image.revision"
	OCILabelSource   = "org.opencontainers.image.source"
	OCILabelCreated  = "org.opencontainers.image.created"
)

// AliasesFile is the filename that, when placed alongside a Dockerfile,
// declares alternative image names (aliases) that receive the same set of
// tags during build and push.
const AliasesFile = "Dockerfile.aliases"

// File-local format strings and messages extracted to satisfy SonarQube S1192.
const (
	fmtKeyValue                 = "%s=%s"
	errNoImage                  = "no container image %q found in %s"
	fmtImageTag                 = "%s:%s"
	fmtRegistryImageTag         = "%s/%s:%s"
	msgTagging                  = "Tagging %s -> %s"
	errDockerTag                = "docker tag %s"
	errFmtResolvingContainerDir = "resolving container directory: %w"
	errFmtParsingDependsOn      = "parsing depends-on for %s: %w"
	errFmtParsingAliases        = "parsing aliases for %s: %w"
	errFmtInvalidImageName      = "invalid image name %q"
	errFmtReadingDockerfile     = "reading Dockerfile %s: %w"
	errPushingImage             = "pushing image %s: %w"
)

// ImageLabels carries dynamic metadata injected at build time via
// docker build --label flags. Static labels (title, description, vendor,
// depends-on) should live directly in the Dockerfile.
type ImageLabels struct {
	// Version is the semver tag (e.g. "1.2.3-alpha.42.habcdef01").
	Version string
	// Revision is the full git SHA of the commit being built.
	Revision string
	// Source is the repository URL (e.g. "https://github.com/org/repo").
	Source string
	// Created is the RFC-3339 build timestamp.
	Created string
}

// Args returns the --label flags for docker build.
func (l ImageLabels) Args() []string {
	var args []string
	if l.Version != "" {
		args = append(args, dockerLabelFlag, fmt.Sprintf(fmtKeyValue, OCILabelVersion, l.Version))
	}
	if l.Revision != "" {
		args = append(args, dockerLabelFlag, fmt.Sprintf(fmtKeyValue, OCILabelRevision, l.Revision))
	}
	if l.Source != "" {
		args = append(args, dockerLabelFlag, fmt.Sprintf(fmtKeyValue, OCILabelSource, l.Source))
	}
	if l.Created != "" {
		args = append(args, dockerLabelFlag, fmt.Sprintf(fmtKeyValue, OCILabelCreated, l.Created))
	}
	return args
}

// DockerImage represents a discovered container image definition.
type DockerImage struct {
	// Name is the image name, derived from the parent directory of the Dockerfile.
	Name string
	// Dir is the absolute path to the build context directory.
	Dir string
	// DockerfilePath is the absolute path to the Dockerfile.
	DockerfilePath string
	// DependsOn lists project directory names this container requires,
	// read from the LABEL golem.depends-on directive in the Dockerfile.
	DependsOn []string
	// Aliases lists alternative image names read from a Dockerfile.aliases
	// file collocated with the Dockerfile. Each alias receives the full
	// set of tags (semver, release, partial-version) during build and push.
	Aliases []string
}

// SanitizeName replaces forward slashes in a Docker image name with dashes.
// This is used to generate valid Taskfile task names and flat filenames from
// nested image paths (e.g. "team/tools/go" → "team-tools-go").
func SanitizeName(name string) string {
	return strings.ReplaceAll(name, "/", "-")
}

// labelListRe builds a regex matching a LABEL line that sets the given key to
// a comma-separated list. It handles optional quotes around the value and
// surrounding whitespace.
func labelListRe(key string) *regexp.Regexp {
	return regexp.MustCompile(`(?i)^\s*LABEL\s+` + regexp.QuoteMeta(key) + `\s*=\s*"?([^"]*)"?\s*$`)
}

// dependsOnRe matches a LABEL line that sets golem.depends-on.
var dependsOnRe = labelListRe(DependsOnLabel)

// requiredSecretsRe matches a LABEL line that sets golem.required-secrets.
var requiredSecretsRe = labelListRe(RequiredSecretsLabel)

// ParseDependsOn reads a Dockerfile and extracts the project names from
// the LABEL golem.depends-on directive.  Returns nil (not an error) when
// the label is absent or empty.
func ParseDependsOn(dockerfilePath string) ([]string, error) {
	return parseLabelList(dockerfilePath, dependsOnRe)
}

// parseLabelList reads a Dockerfile and returns the comma-separated values of
// the first LABEL line matching re. Returns nil (not an error) when no such
// label is present or its value is empty.
func parseLabelList(dockerfilePath string, re *regexp.Regexp) ([]string, error) {
	f, err := os.Open(dockerfilePath)
	if err != nil {
		return nil, fmt.Errorf("opening Dockerfile %s: %w", dockerfilePath, err)
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		matches := re.FindStringSubmatch(line)
		if matches == nil {
			continue
		}
		raw := strings.TrimSpace(matches[1])
		if raw == "" {
			return nil, nil
		}
		var deps []string
		for _, part := range strings.Split(raw, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				deps = append(deps, part)
			}
		}
		return deps, nil
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf(errFmtReadingDockerfile, dockerfilePath, err)
	}
	return nil, nil
}

// ParseAliases reads the Dockerfile.aliases file collocated with the given
// Dockerfile and returns one alias per non-blank, non-comment line.
// Returns nil, nil when no aliases file exists.
func ParseAliases(dockerfilePath string) ([]string, error) {
	aliasPath := filepath.Join(filepath.Dir(dockerfilePath), AliasesFile)
	f, err := os.Open(aliasPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("opening aliases file %s: %w", aliasPath, err)
	}
	defer func() { _ = f.Close() }()

	var aliases []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		aliases = append(aliases, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("reading aliases file %s: %w", aliasPath, err)
	}
	return aliases, nil
}

// CopySource represents a single COPY or ADD source path extracted from a
// Dockerfile, along with the line number and instruction it came from.
type CopySource struct {
	// Src is the source path as written in the Dockerfile.
	Src string
	// Dest is the destination path inside the container.
	Dest string
	// Line is the 1-based line number in the Dockerfile.
	Line int
	// Instruction is "COPY" or "ADD".
	Instruction string
}

// copyAddRe matches COPY or ADD instructions. It handles optional flags
// like --from=, --chown=, --chmod= before the source/dest operands.
var copyAddRe = regexp.MustCompile(`(?i)^\s*(COPY|ADD)\s+(.+)$`)

// copyFlagRe matches --flag=value prefixes on COPY/ADD arguments.
var copyFlagRe = regexp.MustCompile(`^--\w+=\S+`)

// ParseCopySources reads a Dockerfile and extracts all COPY/ADD source
// paths. Multi-stage COPY --from= instructions are skipped since they
// reference build stages, not the build context. Returns nil when no
// COPY/ADD instructions are found.
func ParseCopySources(dockerfilePath string) ([]CopySource, error) {
	f, err := os.Open(dockerfilePath)
	if err != nil {
		return nil, fmt.Errorf("opening Dockerfile %s: %w", dockerfilePath, err)
	}
	defer func() { _ = f.Close() }()

	var sources []CopySource
	scanner := bufio.NewScanner(f)
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := scanner.Text()
		matches := copyAddRe.FindStringSubmatch(line)
		if matches == nil {
			continue
		}
		instruction := strings.ToUpper(matches[1])
		rest := matches[2]

		// Skip multi-stage COPY --from= instructions.
		if strings.Contains(strings.ToLower(rest), "--from=") {
			continue
		}

		// Strip flags (--chown=, --chmod=, etc.)
		fields := strings.Fields(rest)
		var args []string
		for _, f := range fields {
			if copyFlagRe.MatchString(f) {
				continue
			}
			args = append(args, f)
		}

		// Need at least src + dest.
		if len(args) < 2 {
			continue
		}

		dest := args[len(args)-1]
		for _, src := range args[:len(args)-1] {
			sources = append(sources, CopySource{
				Src:         src,
				Dest:        dest,
				Line:        lineNum,
				Instruction: instruction,
			})
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf(errFmtReadingDockerfile, dockerfilePath, err)
	}
	return sources, nil
}

// ExternalCopySource is a COPY/ADD source that references a file or
// directory outside the container's build context.
type ExternalCopySource struct {
	CopySource
	// RepoPath is the path relative to the repository root where the source exists.
	RepoPath string
	// StagedPath is the path relative to the container build context where
	// the source should be staged (filename only, collocated in the context).
	StagedPath string
	// NeedsStaging is true when the file must be copied into the build
	// context before docker build.  It is false when the base name already
	// exists in the context and only a Dockerfile path rewrite is needed.
	NeedsStaging bool
}

// DetectExternalSources compares Dockerfile COPY/ADD source paths against
// what exists in the container build context directory. Sources that don't
// exist in the build context but do exist somewhere under the repo root
// are returned as external sources.
//
// repoRoot is the absolute path to the repository root.
// containerDir is the absolute path to the container's build context directory.
// sources is the list of CopySource entries from ParseCopySources.
func DetectExternalSources(repoRoot, containerDir string, sources []CopySource) []ExternalCopySource {
	var external []ExternalCopySource
	for _, cs := range sources {
		src := filepath.Clean(cs.Src)

		// Check if source exists in the build context.
		contextPath := filepath.Join(containerDir, src)
		if _, err := os.Stat(contextPath); err == nil {
			continue // exists in build context — not external
		}

		// Check if it exists relative to the repo root.
		repoPath := filepath.Join(repoRoot, src)
		if _, err := os.Stat(repoPath); err == nil {
			staged := filepath.Base(src)
			// If the base name already exists in the context the file
			// is local but referenced with a repo-root-relative path.
			// Only a Dockerfile path rewrite is needed, not a copy.
			_, localErr := os.Stat(filepath.Join(containerDir, staged))
			external = append(external, ExternalCopySource{
				CopySource:   cs,
				RepoPath:     src,
				StagedPath:   staged,
				NeedsStaging: localErr != nil,
			})
		}
	}
	return external
}

// DiscoverDockerfiles recursively scans containerDir for directories
// containing a Dockerfile and returns a DockerImage for each one found.
// The image name is the relative path from containerDir to the Dockerfile's
// parent directory using forward slashes (e.g. containers/foo/Dockerfile →
// "foo", containers/team/tools/go/Dockerfile → "team/tools/go").
// Each image's DependsOn field is populated from the LABEL golem.depends-on
// directive in its Dockerfile.
func DiscoverDockerfiles(containerDir string) ([]DockerImage, error) {
	absDir, err := filepath.Abs(containerDir)
	if err != nil {
		return nil, fmt.Errorf(errFmtResolvingContainerDir, err)
	}

	if err := validateContainerDir(absDir, containerDir); err != nil {
		return nil, err
	}

	var images []DockerImage
	err = filepath.WalkDir(absDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		img, skip, parseErr := parseDockerfileEntry(absDir, path, d)
		if parseErr != nil {
			return parseErr
		}
		if !skip {
			images = append(images, img)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walking container directory: %w", err)
	}

	if len(images) == 0 {
		log.Infof("No Dockerfiles found in %q, nothing to build", containerDir)
		return nil, nil
	}

	return images, nil
}

// validateContainerDir checks that absDir exists and is a directory.
func validateContainerDir(absDir, containerDir string) error {
	info, err := os.Stat(absDir)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("container directory %q does not exist", containerDir)
		}
		return fmt.Errorf("reading container directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("container directory %q is not a directory", containerDir)
	}
	return nil
}

// parseDockerfileEntry inspects a single WalkDir entry and returns a
// DockerImage when the entry is a Dockerfile inside a subdirectory of
// absDir. When the entry should be skipped, skip is true.
func parseDockerfileEntry(absDir, path string, d os.DirEntry) (img DockerImage, skip bool, err error) {
	if d.IsDir() || d.Name() != "Dockerfile" {
		return img, true, nil
	}
	dir := filepath.Dir(path)
	if dir == absDir {
		return img, true, nil
	}
	rel, err := filepath.Rel(absDir, dir)
	if err != nil {
		return img, false, fmt.Errorf("computing relative path for %s: %w", dir, err)
	}
	name := filepath.ToSlash(rel)
	deps, err := ParseDependsOn(path)
	if err != nil {
		return img, false, fmt.Errorf(errFmtParsingDependsOn, name, err)
	}
	aliases, err := ParseAliases(path)
	if err != nil {
		return img, false, fmt.Errorf(errFmtParsingAliases, name, err)
	}
	return DockerImage{
		Name:           name,
		Dir:            dir,
		DockerfilePath: path,
		DependsOn:      deps,
		Aliases:        aliases,
	}, false, nil
}

// FindOne discovers all container images under containerDir and returns the
// one matching name. Returns an error if no match is found.
func FindOne(containerDir, name string) (*DockerImage, error) {
	if img, found, err := findOneByDirectPath(containerDir, name); err != nil {
		return nil, err
	} else if found {
		return img, nil
	}

	images, err := DiscoverDockerfiles(containerDir)
	if err != nil {
		return nil, err
	}
	for i := range images {
		if images[i].Name == name {
			return &images[i], nil
		}
	}
	return nil, fmt.Errorf(errNoImage, name, containerDir)
}

func findOneByDirectPath(containerDir, name string) (*DockerImage, bool, error) {
	canonicalName, err := validateImageNamePath(name)
	if err != nil {
		return nil, false, err
	}

	absContainerDir, err := filepath.Abs(containerDir)
	if err != nil {
		return nil, false, fmt.Errorf(errFmtResolvingContainerDir, err)
	}
	if err := validateContainerDir(absContainerDir, containerDir); err != nil {
		return nil, false, err
	}

	dockerfilePath := filepath.Join(absContainerDir, filepath.FromSlash(canonicalName), "Dockerfile")
	info, err := os.Stat(dockerfilePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf(errFmtReadingDockerfile, dockerfilePath, err)
	}
	if info.IsDir() {
		return nil, false, nil
	}

	deps, err := ParseDependsOn(dockerfilePath)
	if err != nil {
		return nil, false, fmt.Errorf(errFmtParsingDependsOn, canonicalName, err)
	}
	aliases, err := ParseAliases(dockerfilePath)
	if err != nil {
		return nil, false, fmt.Errorf(errFmtParsingAliases, canonicalName, err)
	}
	return &DockerImage{
		Name:           canonicalName,
		Dir:            filepath.Dir(dockerfilePath),
		DockerfilePath: dockerfilePath,
		DependsOn:      deps,
		Aliases:        aliases,
	}, true, nil
}

func validateImageNamePath(name string) (string, error) {
	if filepath.VolumeName(name) != "" || hasWindowsVolumeName(name) || containsParentPathElement(name) {
		return "", fmt.Errorf(errFmtInvalidImageName, name)
	}

	cleaned := filepath.Clean(filepath.FromSlash(name))
	if cleaned == "." || cleaned == string(filepath.Separator) {
		return "", fmt.Errorf(errFmtInvalidImageName, name)
	}
	if filepath.IsAbs(cleaned) {
		return "", fmt.Errorf(errFmtInvalidImageName, name)
	}
	return filepath.ToSlash(cleaned), nil
}

func containsParentPathElement(name string) bool {
	for _, element := range strings.FieldsFunc(name, isPathSeparator) {
		if element == ".." {
			return true
		}
	}
	return false
}

func isPathSeparator(r rune) bool {
	switch r {
	case '/', '\\':
		return true
	default:
		return false
	}
}

func hasWindowsVolumeName(name string) bool {
	return strings.HasPrefix(name, `\\`) || hasWindowsDriveVolume(name)
}

func hasWindowsDriveVolume(name string) bool {
	return len(name) >= 2 && name[1] == ':' && isASCIIAlpha(name[0])
}

func isASCIIAlpha(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

// BuildImage runs "docker build" for a single image. The image is tagged with
// the full semver, an optional releaseTag (e.g. "latest-dev" for pre-release
// builds; empty for release builds), and partial-version aliases derived from
// baseVersion (e.g. "4-latest", "4.7-latest"). A --build-arg version=<semver>
// is passed for backward compatibility with Dockerfiles that still reference
// the legacy ARG. Dynamic OCI labels are injected via --label flags from the
// supplied ImageLabels so they don't affect the build cache.
//
// When docker-network-host is enabled in config.yaml (default: true), the
// build uses --network=host so that RUN steps share the host's network stack.
// This is required in WSL2 environments where Docker's default bridge network
// cannot reach internal registries (e.g. Artifactory for NuGet restore).
// Users can disable this by setting docker-network-host: false in config.yaml.
func BuildImage(image DockerImage, semver, baseVersion, releaseTag string, labels ImageLabels) error {
	log.Infof("Building image %s:%s from %s", image.Name, semver, image.DockerfilePath)

	args := []string{
		"build",
	}

	// When docker-network-host is enabled (default), share the host's network
	// stack so RUN steps can reach internal registries behind corporate proxies.
	if config.DockerNetworkHost() {
		args = append(args, "--network", "host")
	}

	// When verbose mode is enabled, use --progress=plain to show all build steps
	// in plain text output instead of the default progress output.
	if taskrunner.IsVerbose() {
		args = append(args, "--progress=plain")
	}

	// Forward the BuildKit secrets the Dockerfile declares, from their
	// conventional environment variables. In CI a secret the Dockerfile marks
	// mandatory (LABEL golem.required-secrets) but the environment does not
	// supply aborts the build here, before docker runs: a publishing pipeline
	// that silently omits a secret ships a degraded image, and an image that
	// builds green while missing part of its payload is worse than one that
	// fails.
	secretArgs, err := buildSecretArgs(image.Name, image.DockerfilePath)
	if err != nil {
		return err
	}
	args = append(args, secretArgs...)

	// Tell a Dockerfile that opts in (ARG GOLEM_IMAGE_MODE) that a CI build is
	// a publishing build, so it can require what a developer build may skip.
	modeArgs, err := buildImageModeArgs(image.DockerfilePath)
	if err != nil {
		return err
	}
	args = append(args, modeArgs...)

	args = append(args, "--build-arg", fmt.Sprintf("version=%s", semver))
	args = append(args, labels.Args()...)
	args = append(args, "-t", fmt.Sprintf(fmtImageTag, image.Name, semver))

	// Tag with the release tag (e.g. "latest-dev") when set.
	// Release builds use an empty releaseTag and rely on partial-version tags only.
	if releaseTag != "" {
		args = append(args, "-t", fmt.Sprintf(fmtImageTag, image.Name, releaseTag))
	}

	// Add partial-version tags (e.g. "4-latest", "4.7-latest")
	for _, pTag := range partialVersionTags(baseVersion, releaseTag) {
		args = append(args, "-t", fmt.Sprintf(fmtImageTag, image.Name, pTag))
	}

	args = append(args, aliasTagArgs(image.Aliases, semver, releaseTag, baseVersion)...)

	args = append(args, image.Dir)

	label := fmt.Sprintf("docker build %s:%s", image.Name, semver)
	return runDockerWithLabel(label, args...)
}

// aliasTagArgs returns the "-t alias:tag" argument pairs for all aliases.
// Each alias receives the semver tag, the optional releaseTag, and all
// partial-version tags — mirroring the canonical image's tag set.
func aliasTagArgs(aliases []string, semver, releaseTag, baseVersion string) []string {
	var args []string
	for _, alias := range aliases {
		args = append(args, "-t", fmt.Sprintf(fmtImageTag, alias, semver))
		if releaseTag != "" {
			args = append(args, "-t", fmt.Sprintf(fmtImageTag, alias, releaseTag))
		}
		for _, pTag := range partialVersionTags(baseVersion, releaseTag) {
			args = append(args, "-t", fmt.Sprintf(fmtImageTag, alias, pTag))
		}
	}
	return args
}

// TagImage tags a locally built image with a registry-qualified semver name.
func TagImage(image DockerImage, semver, registry string) error {
	semverTag := fmt.Sprintf(fmtRegistryImageTag, registry, image.Name, semver)
	srcTag := fmt.Sprintf(fmtImageTag, image.Name, semver)

	log.Infof(msgTagging, image.Name, semverTag)
	return runDockerWithLabel(fmt.Sprintf(errDockerTag, semverTag), "tag", srcTag, semverTag)
}

// BuildOne discovers Dockerfiles under containerDir, finds the image matching
// the given name, builds it, and optionally generates an SPDX JSON SBOM
// when generateSBOM is true. Returns an error if no image with that name is found.
func BuildOne(containerDir, name, semver, baseVersion, releaseTag string, generateSBOM bool, labels ImageLabels) error {
	images, err := DiscoverDockerfiles(containerDir)
	if err != nil {
		return err
	}

	var target *DockerImage
	for i := range images {
		if images[i].Name == name {
			target = &images[i]
			break
		}
	}
	if target == nil {
		return fmt.Errorf(errNoImage, name, containerDir)
	}

	log.Infof("Building single container image %s:%s", name, semver)
	if err := BuildImage(*target, semver, baseVersion, releaseTag, labels); err != nil {
		return fmt.Errorf("building image %s: %w", name, err)
	}

	if generateSBOM {
		if err := GenerateImageSBOM(target.Name, semver, SBOMOutputDir); err != nil {
			return fmt.Errorf("generating SBOM for %s: %w", name, err)
		}
	}
	return nil
}

// BuildAll discovers all Dockerfiles under containerDir, builds each one
// in parallel (respecting DependsOn ordering between container images),
// and optionally generates an SPDX JSON SBOM for every built image
// when generateSBOM is true. SBOMs are only generated when all image
// builds succeed; a partial failure aborts before SBOM generation.
func BuildAll(containerDir, semver, baseVersion, releaseTag string, generateSBOM bool, labels ImageLabels) error {
	images, err := DiscoverDockerfiles(containerDir)
	if err != nil {
		return err
	}
	if len(images) == 0 {
		return nil
	}

	log.Infof("Found %d container image(s) to build", len(images))
	if err := buildParallel(images, semver, baseVersion, releaseTag, labels); err != nil {
		return err
	}
	log.Infof("All container images built successfully")

	if generateSBOM {
		log.Infof("Generating SBOMs for %d container image(s)", len(images))
		for _, img := range images {
			if err := GenerateImageSBOM(img.Name, semver, SBOMOutputDir); err != nil {
				return fmt.Errorf("generating SBOM for %s: %w", img.Name, err)
			}
		}
	}
	return nil
}

// RunDockerLogin is a package-level function variable for executing docker login.
// Tests can replace this to avoid shelling out to real docker.
var RunDockerLogin = defaultDockerLogin

// DockerLogin authenticates with a Docker registry using --password-stdin.
// The password/token is piped via stdin to avoid leaking it in process arguments.
func DockerLogin(registry, username, password string) error {
	return RunDockerLogin(registry, username, password)
}

func defaultDockerLogin(registry, username, password string) error {
	log.Infof("Logging in to Docker registry %s as %s", registry, username)

	cmd := exec.Command("docker", "login", registry, "-u", username, "--password-stdin")
	cmd.Stdin = strings.NewReader(password)
	return Runner.RunCmd("docker-login", cmd)
}

// versionParts extracts the major and major.minor components from a
// base version string (e.g. "1.7.0" → "1", "1.7"). Returns empty
// strings when the input does not have exactly three dot-separated components.
func versionParts(baseVersion string) (major, majorMinor string) {
	parts := strings.SplitN(baseVersion, ".", 3)
	if len(parts) != 3 {
		return "", ""
	}
	return parts[0], parts[0] + "." + parts[1]
}

// runDockerWithLabel executes a docker CLI command inside the TUI runner
// using the provided label for the spinner/summary output. If the command
// fails the full log is dumped automatically.
func runDockerWithLabel(label string, args ...string) error {
	cmd := exec.Command("docker", args...)
	return Runner.RunCmd(label, cmd)
}

// imageHasRegistryHost reports whether the image reference already begins with
// a registry hostname. Docker treats the first path segment as a registry host
// when it contains a dot or colon, or equals "localhost". Otherwise the first
// segment is interpreted as a Docker Hub user/org.
//
// Returns the host segment (or "" when none), the remainder after the first
// '/', and whether a host was found. When the image contains no '/', it is a
// bare name (e.g. "maven:latest") and hasHost is false.
func imageHasRegistryHost(image string) (host, rest string, hasHost bool) {
	firstSlash := strings.IndexByte(image, '/')
	if firstSlash == -1 {
		return "", image, false
	}
	firstSegment := image[:firstSlash]
	if strings.ContainsAny(firstSegment, ".:") || firstSegment == "localhost" {
		return firstSegment, image[firstSlash+1:], true
	}
	return "", image, false
}

// qualifyBuildImage prefixes the configured pull registry
// (`registries.pull`) to an image reference that has a repository path but no
// registry hostname, so "team/maven:latest" is pulled from that registry
// rather than Docker Hub.
//
// References that already name a registry, bare names such as "maven:latest",
// and every reference when no pull registry is configured are returned
// unchanged.
func qualifyBuildImage(image string) string {
	registry := config.PullRegistry()
	if registry == "" || image == "" {
		return image
	}
	if _, _, hasHost := imageHasRegistryHost(image); hasHost {
		// Already has a registry hostname (or localhost) — leave unchanged.
		return image
	}
	if strings.IndexByte(image, '/') == -1 {
		// Bare image name like "maven:latest". Leave as-is so Docker resolves
		// it from its default registry (Docker Hub).
		return image
	}
	return registry + "/" + image
}

// applyPullRegistry rewrites the registry host of a fully-qualified build image
// to the configured pull registry (`registries.pull`), preserving the
// repository path and tag. For example, with `registries.pull:
// registry.example.com`, "ghcr.io/team/go:1-latest" becomes
// "registry.example.com/team/go:1-latest".
//
// Only the leading host segment is swapped. When no pull registry is
// configured the image is returned untouched, as are bare names, Docker Hub
// references, and "localhost/..." images, so local and Docker Hub workflows
// keep working.
func applyPullRegistry(image string) string {
	registry := config.PullRegistry()
	if registry == "" || image == "" {
		return image
	}
	host, rest, hasHost := imageHasRegistryHost(image)
	if !hasHost || host == "localhost" || strings.HasPrefix(host, "localhost:") {
		return image
	}
	return registry + "/" + rest
}
