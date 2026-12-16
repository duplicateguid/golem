package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
)

// A self-updater cannot carry a pre-shared digest for a release that did not
// exist when it was built, so the verification material has to ship with the
// release being fetched. A checksums file published next to the binary would
// only prove the transfer was complete: it arrives over the same channel and is
// uploaded with the same token, so whoever can replace the binary can replace
// its checksum. A GitHub artifact attestation cannot be forged that way. It is a
// Sigstore-signed provenance statement over the binary's sha256 digest, and the
// signing identity is the OIDC identity of the workflow run that produced it,
// so it ties the bytes to the release workflow on the release branch rather
// than to whoever holds an upload token.
const (
	// attestationSignerWorkflow is the workflow whose identity signs release
	// provenance. publish_release.yml is a reusable workflow called by ci.yaml,
	// and for reusable workflows the signer is the called workflow, not the
	// caller.
	attestationSignerWorkflow = repo + "/.github/workflows/publish_release.yml"

	// attestationSourceRef is the only ref publish_release.yml accepts. A build
	// attested from any other ref was, by construction, never a release.
	attestationSourceRef = "refs/heads/main"

	// attestationSignerIdentity is the certificate SAN of a release
	// attestation: the signer workflow pinned to the release ref. It is passed
	// with --cert-identity, which gh matches EXACTLY. --signer-workflow and
	// --source-ref are deliberately not used: the first is a pattern match
	// with a history of prefix bugs, the second needs gh 2.68.0 and compared
	// refs case-insensitively until gh 2.102.0 (GHSA-4mq3-hpgx-9cx8).
	attestationSignerIdentity = "https://github.com/" + attestationSignerWorkflow + "@" + attestationSourceRef

	// attestationSourceRepoURI is the repository the attested build ran in.
	attestationSourceRepoURI = "https://github.com/" + repo

	// attestationPredicateType is the SLSA build-provenance predicate that
	// actions/attest-build-provenance emits.
	attestationPredicateType = "https://slsa.dev/provenance/v1"

	// attestationMinGhVersion is the oldest gh that can verify a release.
	// `gh attestation verify` with --cert-identity and --format json exists
	// from 2.49.0, but every release before 2.66.0 crashes with a nil pointer
	// dereference on the attestations GitHub's API returns today (checked
	// against 2.49, 2.55, 2.60, 2.63 and 2.65), so it is refused up front with
	// an actionable message rather than a panic trace.
	attestationMinGhVersion = "2.66.0"

	// stagedVersionTimeout bounds `<downloaded binary> version`.
	stagedVersionTimeout = 30 * time.Second
)

// ErrVerificationFailed marks a downloaded release that was rejected, by the
// provenance check or the version probe: a rejected binary is not installed. A
// failed provenance check is let through with a warning in one case only, a
// private repository with no attestation (see [unattestedPrivateRelease]).
var ErrVerificationFailed = errors.New("integrity verification failed")

// verifyAsset and verifyVersion are the verification steps the install paths
// call: provenance on the downloaded file, then the version probe on the
// executable copy about to be moved into place. They are seams only so that
// tests about install mechanics can stand them down; the tests of verification
// itself drive the real functions.
var (
	verifyAsset   = verifyReleaseAsset
	verifyVersion = verifyReportedVersion
)

// runGh runs gh with args and returns its stdout alone. Its output is parsed,
// so stderr must not be mixed into it; on failure, gh's stderr is carried in
// the error because that is where its reason is.
var runGh = defaultRunGh

func defaultRunGh(args ...string) ([]byte, error) {
	out, err := exec.Command("gh", args...).Output()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
		return out, fmt.Errorf("%s (%w)", strings.TrimSpace(string(exitErr.Stderr)), err)
	}
	return out, toolexec.Explain(toolexec.GH, err)
}

// runStagedVersion runs `<path> version` and returns its stdout. It runs a
// binary that passed the provenance check, or, while the repository is private,
// one that was let through unverified (see [unattestedPrivateRelease]).
var runStagedVersion = defaultRunStagedVersion

func defaultRunStagedVersion(path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), stagedVersionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	// The binary's own directory, and no preflight, so the probe never reads
	// or acts on the user's workspace or toolchain.
	cmd.Dir = filepath.Dir(path)
	cmd.Env = append(os.Environ(), preflight.SkipEnvVar+"=1")
	out, err := cmd.Output()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
		return out, fmt.Errorf("%s (%w)", strings.TrimSpace(string(exitErr.Stderr)), err)
	}
	return out, err
}

// attestationVerifyArgs is the exact `gh` argv used to verify a downloaded
// binary.
func attestationVerifyArgs(path string) []string {
	return []string{
		"attestation", "verify", path,
		"--repo", repo,
		"--cert-identity", attestationSignerIdentity,
		"--predicate-type", attestationPredicateType,
		"--format", "json",
	}
}

// releaseAsset is what a verified attestation must be about: this file's
// exact bytes, under the asset name being installed, built from the commit the
// requested release tag points at.
type releaseAsset struct {
	name   string
	digest string
	commit string
}

// verifyReleaseAsset checks that the file at path is the binary the release
// workflow published for tag. It must run after the download completes and
// before the file is made executable or moved over the installed binary.
//
// gh does the cryptography: it hashes the file, fetches the attestations for
// that digest and verifies their signatures and transparency-log entries, so a
// corrupt, truncated or substituted download has no attestation to match. The
// identity it reports is then checked again here with exact comparisons, so the
// verdict does not depend on how a given gh version matches its policy flags.
//
// The signer alone does not bind the bytes to the release being installed:
// every release binary ever published carries a valid attestation. So the
// attested subject name must be the asset being installed, since one
// attestation covers every platform's binary; the attested build commit must be
// the commit tag points at, which the release workflow guarantees for genuine
// releases. A tag is a mutable ref that anyone able to replace an asset can
// also move, so the install paths additionally run [verifyVersion] on the
// verified bytes once they are executable.
//
// The exception to all of the above is an unattested download from a private
// repository; see [unattestedPrivateRelease].
func verifyReleaseAsset(tag, path string) error {
	if err := requireGhVersion(); err != nil {
		return verificationError(tag, path, err)
	}
	out, err := runGh(attestationVerifyArgs(path)...)
	if err != nil {
		return unattestedPrivateRelease(tag, path, err)
	}
	want, err := expectedAsset(tag, path)
	if err != nil {
		return verificationError(tag, path, err)
	}
	if err := checkVerifiedIdentity(out, want); err != nil {
		return verificationError(tag, path, err)
	}
	log.Debug("verified release provenance", "tag", tag, "sha256", want.digest, "commit", want.commit)
	return nil
}

// unattestedPrivateRelease decides what a failed `gh attestation verify`
// means. GitHub does not offer artifact attestations on a private personal
// repository, so while this repository is private its releases carry none and
// the release workflow does not attest them. Only then is the download let
// through, with a visible warning: GitHub itself, asked through gh, must report
// both that no attestation exists for these exact bytes and that the
// repository is private. Every other outcome, including an error on either
// query or output that cannot be read, is the original rejection.
//
// This gives no protection against a replaced asset. Both answers hold for any
// bytes that were never attested, so while the repository is private, whoever
// can replace a release asset gets it installed, with only the warning and the
// [verifyVersion] check. That check is no defence either: the replacement
// chooses what version it reports, and it is executed to ask. This risk is
// accepted while the repository is private.
func unattestedPrivateRelease(tag, path string, verifyErr error) error {
	if err := attestationUnavailable(path); err != nil {
		log.Debug("attestation verification is not skipped", "reason", err)
		return verificationError(tag, path, verifyErr)
	}
	_, _ = fmt.Fprintf(warnOutput, msgUnattestedPrivate, tag, repo)
	return nil
}

// msgUnattestedPrivate is the warning printed when verification is skipped.
const msgUnattestedPrivate = "WARNING: provenance NOT verified for golem %s: %s is private and GitHub " +
	"offers no attestations there, and GitHub reports none for this download. " +
	"Installing it because it came from the private repository through your authenticated gh.\n"

// warnOutput receives the skipped-verification warning.
var warnOutput io.Writer = os.Stderr

// attestationUnavailable returns nil only when GitHub reports no attestation
// for the file's digest and reports the repository as private.
func attestationUnavailable(path string) error {
	digest, err := fileSHA256(path)
	if err != nil {
		return err
	}
	if err := requireNoAttestation(digest); err != nil {
		return err
	}
	return requirePrivateRepo()
}

// requireNoAttestation asks GitHub for the attestations of digest. A 404 or
// an empty list means there are none; anything else is not proof of absence.
func requireNoAttestation(digest string) error {
	out, err := runGh("api", reposPrefix+repo+"/attestations/sha256:"+digest, "--jq", ".attestations | length")
	if err != nil {
		if strings.Contains(err.Error(), "(HTTP 404)") {
			return nil
		}
		return fmt.Errorf("could not list attestations: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != "0" {
		return fmt.Errorf("GitHub lists %q attestation(s) for sha256:%s", got, digest)
	}
	return nil
}

// requirePrivateRepo requires GitHub to report the repository as private.
func requirePrivateRepo() error {
	out, err := runGh("api", reposPrefix+repo, "--jq", ".private")
	if err != nil {
		return fmt.Errorf("could not read the repository's visibility: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != "true" {
		return fmt.Errorf("%s is not reported as private (private=%q)", repo, got)
	}
	return nil
}

// expectedAsset collects what the attestation must match for the file at path
// to be tag's release asset.
func expectedAsset(tag, path string) (releaseAsset, error) {
	digest, err := fileSHA256(path)
	if err != nil {
		return releaseAsset{}, fmt.Errorf("could not hash the download: %w", err)
	}
	commit, err := releaseCommit(tag)
	if err != nil {
		return releaseAsset{}, err
	}
	return releaseAsset{name: filepath.Base(path), digest: digest, commit: commit}, nil
}

// verifyReportedVersion requires the executable at path, which has been through
// [verifyReleaseAsset], to report tag as its version. For attested bytes the
// version is compiled in, so it cannot change without invalidating the
// attestation; this is what binds them to the requested release even when its
// tag has been moved. For bytes let through unattested from a private
// repository it only catches an honest mix-up, not a deliberate replacement.
//
// The caller must pass a copy on the install directory's filesystem, already
// executable: $TMPDIR is often mounted noexec.
func verifyReportedVersion(tag, path string) error {
	if err := checkReportedVersion(tag, path); err != nil {
		return verificationError(tag, path, err)
	}
	return nil
}

func checkReportedVersion(tag, path string) error {
	out, err := runStagedVersion(path)
	if err != nil {
		return fmt.Errorf("could not run the downloaded binary to read its version: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != tag {
		return fmt.Errorf("the downloaded binary reports version %q, not the requested release %s", got, tag)
	}
	return nil
}

// commitSHAPattern matches a full git commit object ID.
var commitSHAPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// releaseCommit resolves tag to the commit it points at. The commits endpoint
// dereferences annotated and lightweight tags alike.
func releaseCommit(tag string) (string, error) {
	out, err := runGh("api", reposPrefix+repo+"/commits/"+url.PathEscape(tag), "--jq", ".sha")
	if err != nil {
		return "", fmt.Errorf("could not resolve release tag %s to a commit: %w", tag, err)
	}
	sha := strings.TrimSpace(string(out))
	if !commitSHAPattern.MatchString(sha) {
		return "", fmt.Errorf("release tag %s resolved to %q, not a commit SHA", tag, sha)
	}
	return sha, nil
}

// requireGhVersion refuses a gh too old to verify attestations. A version
// that cannot be determined is not refused here: gh's own verdict still
// decides, and it fails closed.
func requireGhVersion() error {
	out, err := runGh("--version")
	if err != nil {
		log.Debug("could not determine gh version", "err", err)
		return nil
	}
	fields := strings.Fields(string(out))
	if len(fields) < 3 || fields[0] != "gh" || fields[1] != "version" {
		log.Debug("unrecognised gh --version output", "out", string(out))
		return nil
	}
	if have := fields[2]; compareSemver(have, attestationMinGhVersion) < 0 {
		return fmt.Errorf("gh %s cannot verify release attestations; upgrade gh to %s or later", have, attestationMinGhVersion)
	}
	return nil
}

// verifiedAttestation is the part of `gh attestation verify --format json`
// that names who signed and what was signed.
type verifiedAttestation struct {
	VerificationResult verificationResult `json:"verificationResult"`
}

type verificationResult struct {
	Signature attestationSignature `json:"signature"`
	Statement attestationStatement `json:"statement"`
}

type attestationSignature struct {
	Certificate signingCertificate `json:"certificate"`
}

// signingCertificate holds the Fulcio certificate extensions that identify the
// workflow run which signed the attestation.
type signingCertificate struct {
	SubjectAlternativeName sanValue `json:"subjectAlternativeName"`
	SourceRepositoryURI    string   `json:"sourceRepositoryURI"`
	SourceRepositoryRef    string   `json:"sourceRepositoryRef"`
	SourceRepositoryDigest string   `json:"sourceRepositoryDigest"`
}

type attestationStatement struct {
	Subject []attestationSubject `json:"subject"`
}

type attestationSubject struct {
	Name   string            `json:"name"`
	Digest map[string]string `json:"digest"`
}

// sanValue accepts both encodings gh has emitted for the certificate SAN: a
// plain string (sigstore-go v0.4+) and a {"type","value"} object (earlier).
type sanValue string

func (s *sanValue) UnmarshalJSON(b []byte) error {
	var str string
	if json.Unmarshal(b, &str) == nil {
		*s = sanValue(str)
		return nil
	}
	var obj struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(b, &obj); err != nil {
		return err
	}
	*s = sanValue(obj.Value)
	return nil
}

// checkVerifiedIdentity accepts gh's verdict only when at least one verified
// attestation was signed by the release workflow on the release ref, for a
// build of want's commit in this repository, over a subject with want's exact
// name and digest.
func checkVerifiedIdentity(out []byte, want releaseAsset) error {
	var results []verifiedAttestation
	if err := json.Unmarshal(out, &results); err != nil {
		return fmt.Errorf("could not parse gh's verification result: %w", err)
	}
	for _, r := range results {
		if isReleaseAttestation(r, want) {
			return nil
		}
	}
	return fmt.Errorf("gh verified %d attestation(s), none signed by %s from %s at commit %s for %s with sha256:%s",
		len(results), attestationSignerIdentity, attestationSourceRepoURI, want.commit, want.name, want.digest)
}

func isReleaseAttestation(r verifiedAttestation, want releaseAsset) bool {
	cert := r.VerificationResult.Signature.Certificate
	if string(cert.SubjectAlternativeName) != attestationSignerIdentity ||
		cert.SourceRepositoryURI != attestationSourceRepoURI ||
		cert.SourceRepositoryRef != attestationSourceRef ||
		cert.SourceRepositoryDigest != want.commit {
		return false
	}
	for _, s := range r.VerificationResult.Statement.Subject {
		if s.Name == want.name && s.Digest["sha256"] == want.digest {
			return true
		}
	}
	return false
}

// verificationError builds the user-facing rejection: what was expected, what
// was received, and where to go next. The caller appends that the existing
// binary was left untouched.
func verificationError(tag, path string, reason error) error {
	received := "an unreadable file"
	if digest, err := fileSHA256(path); err == nil {
		received = "sha256:" + digest
	}
	return fmt.Errorf("%w: the downloaded golem %s was rejected and not installed\n"+
		"  expected: a GitHub build-provenance attestation signed by %s\n"+
		"  received: %s, rejected because: %v\n"+
		"Releases published before verification was introduced carry no attestation, and gh %s or later is required; see `gol update --help`",
		ErrVerificationFailed, tag, attestationSignerIdentity, received, reason, attestationMinGhVersion)
}

// fileSHA256 returns the hex-encoded sha256 digest of the file at path.
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
