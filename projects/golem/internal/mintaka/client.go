// Package mintaka provides a thin client around the external `mintaka`
// version CLI. Golem no longer computes repository versions in-core; instead
// it delegates to `mintaka repo-version --json`, which is a drop-in for the
// former `gol repo-version` (identical version.yaml contract and output).
//
// mintaka is a required tool (checked against a supported version range by the
// preflight), resolved from PATH at runtime. The subprocess is invoked behind an
// injectable seam (Client.runFn) so unit tests can stub it without the real
// binary present.
package mintaka

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// binaryName is the mintaka executable invoked as a subprocess. It is resolved
// from PATH.
const binaryName = "mintaka"

// CompatibleMajor is the mintaka MAJOR version this Golem CLI is built against.
// Golem consumes `mintaka repo-version --json` at mintaka's `@v1` JSON
// contract, so it is compatible with mintaka major 1. A mintaka whose major
// differs may emit an incompatible JSON shape; the preflight version-skew check
// (internal/preflight) surfaces the mismatch — WARN locally, hard-fail in CI.
const CompatibleMajor = 1

// Options configures a repo-version invocation.
type Options struct {
	// PrereleaseName, when non-empty, is passed as `--prerelease-name` and
	// overrides the version.yaml "name" field.
	PrereleaseName string

	// CreateTag, when true, passes `--tag` so mintaka creates the git tag for
	// the computed version. Defaults to false: computing a version never
	// mutates the checkout.
	CreateTag bool
}

// repoVersionPayload mirrors the fields of `mintaka repo-version --json` that
// Golem consumes. mintaka additionally emits major/minor/patch/name/build,
// which Golem does not need and therefore ignores.
//
// IsRelease is a pointer on purpose. It selects the publish stream — release
// repositories versus prerelease ones — so an absent, null or renamed
// "is_release" must not silently decode to the same false that a genuine
// prerelease produces. A plain bool makes a broken contract indistinguishable
// from a legitimate answer, which would publish a release as a prerelease with
// no error anywhere.
type repoVersionPayload struct {
	VersionTag  string `json:"version_tag"`
	BaseVersion string `json:"base_version"`
	IsRelease   *bool  `json:"is_release"`
}

// Streams bundles the IO endpoints wired to a passthrough subprocess so a
// caller can forward its own stdin/stdout/stderr for a transparent delegation.
// A nil field leaves that stream unconnected (mintaka sees an empty stdin / a
// discarded stdout or stderr).
type Streams struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Client invokes the external mintaka binary.
type Client struct {
	// runFn executes cmd and returns its stdout. It is injected so tests can
	// stub the subprocess. Production uses defaultRun.
	runFn func(cmd *exec.Cmd) ([]byte, error)

	// forwardFn runs cmd wired for a transparent passthrough (streaming the
	// caller's IO) and returns the process exit code. It is injected so tests
	// can stub the subprocess. Production uses defaultForward.
	forwardFn func(cmd *exec.Cmd) (int, error)
}

// NewClient returns a Client wired to the real mintaka subprocess.
func NewClient() *Client {
	return &Client{runFn: defaultRun, forwardFn: defaultForward}
}

// ForwardRepoVersion runs `mintaka repo-version [args...]` as a transparent
// passthrough: args are forwarded verbatim (so any flag mintaka supports —
// --json, --prerelease-name, --tag, … — works unchanged), s.Stdin/Stdout/Stderr
// are streamed straight through, and mintaka's exit code is returned so the
// caller can propagate it. A missing binary yields an actionable error pointing
// at `gol preflight`.
func (c *Client) ForwardRepoVersion(args []string, s Streams) (int, error) {
	cmd := exec.Command(binaryName, append([]string{"repo-version"}, args...)...)
	cmd.Stdin = s.Stdin
	cmd.Stdout = s.Stdout
	cmd.Stderr = s.Stderr
	return c.forwardFn(cmd)
}

// RepoVersion runs `mintaka repo-version --json` in workDir and returns the
// parsed version result. workDir is the directory containing version.yaml.
func (c *Client) RepoVersion(workDir string, opts Options) (*version.VersionResult, error) {
	cmd := exec.Command(binaryName, repoVersionArgs(opts)...)
	cmd.Dir = workDir

	out, err := c.runFn(cmd)
	if err != nil {
		return nil, err
	}
	return parseRepoVersion(out)
}

// repoVersionArgs builds the argument vector for `mintaka repo-version`.
func repoVersionArgs(opts Options) []string {
	args := []string{"repo-version", "--json"}
	if opts.PrereleaseName != "" {
		args = append(args, "--prerelease-name", opts.PrereleaseName)
	}
	if opts.CreateTag {
		args = append(args, "--tag")
	}
	return args
}

// Version runs `mintaka version` and returns the reported version string
// (e.g. "1.0.0"). It reuses the same subprocess seam ([Client.runFn]) as
// [Client.RepoVersion], so there is a single exec path and unit tests can stub
// it without the real binary. It is consumed by the preflight version-skew
// check.
func (c *Client) Version() (string, error) {
	cmd := exec.Command(binaryName, "version")
	out, err := c.runFn(cmd)
	if err != nil {
		return "", err
	}
	return parseVersion(out)
}

// parseVersion extracts the version token from `mintaka version` output. mintaka
// prints "mintaka version: <v>\ncommit: <c>\nbuilt: <d>", so the token is read
// from the first line after the "mintaka version:" marker.
func parseVersion(out []byte) (string, error) {
	const marker = "mintaka version:"
	line := firstLine(string(out))
	if idx := strings.Index(line, marker); idx >= 0 {
		v := strings.TrimSpace(line[idx+len(marker):])
		if v == "" {
			return "", fmt.Errorf("mintaka version returned no parseable version: %q", string(out))
		}
		return v, nil
	}
	if v := strings.TrimSpace(line); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("mintaka version returned no parseable version: %q", string(out))
}

// firstLine returns the first line of s (without its trailing newline).
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimRight(s[:i], "\r")
	}
	return s
}

// MajorOf parses the MAJOR component from a mintaka version string such as
// "1.2.3", "v1.2.3" or "1.2.3-rc.1". It errors when no leading integer major
// can be found (e.g. a "dev" build), so callers can treat an unparseable
// version as "skew undeterminable" rather than a definite mismatch.
func MajorOf(v string) (int, error) {
	s := strings.TrimSpace(v)
	s = strings.TrimPrefix(s, "v")
	end := len(s)
	for i := 0; i < len(s); i++ {
		if b := s[i]; b == '.' || b == '-' || b == '+' {
			end = i
			break
		}
	}
	major, err := strconv.Atoi(s[:end])
	if err != nil {
		return 0, fmt.Errorf("mintaka version %q: cannot parse major: %w", v, err)
	}
	return major, nil
}

// ValidateRepoVersionJSON reports whether out is a usable
// `mintaka repo-version --json` payload.
//
// It applies exactly the rules Golem applies when it consumes the contract
// in-process, by running the same parser. That shared definition is the point:
// the passthrough (`gol repo-version --json`) and the in-process consumer
// ([Client.RepoVersion]) must not disagree about what a valid payload is, and
// two hand-written checks would eventually drift — silently, because the
// disagreement only shows for payloads neither test happens to cover.
func ValidateRepoVersionJSON(out []byte) error {
	_, err := parseRepoVersion(out)
	return err
}

// parseRepoVersion unmarshals mintaka's JSON output into a VersionResult.
//
// Every field Golem consumes is required. Golem does not compute versions;
// it reports what mintaka decided, so a payload missing any of them means the
// contract has drifted and the answer is unknown rather than defaulted.
func parseRepoVersion(out []byte) (*version.VersionResult, error) {
	var payload repoVersionPayload
	if err := json.Unmarshal(out, &payload); err != nil {
		return nil, fmt.Errorf("parsing mintaka repo-version output: %w", err)
	}
	if payload.VersionTag == "" {
		return nil, fmt.Errorf("mintaka repo-version returned no version_tag")
	}
	if payload.BaseVersion == "" {
		return nil, fmt.Errorf("mintaka repo-version returned no base_version")
	}
	if payload.IsRelease == nil {
		return nil, fmt.Errorf(
			"mintaka repo-version returned no is_release: cannot tell a release " +
				"from a prerelease, so the publish target is undecidable")
	}
	return &version.VersionResult{
		VersionTag:  payload.VersionTag,
		BaseVersion: payload.BaseVersion,
		IsRelease:   *payload.IsRelease,
	}, nil
}

// defaultRun executes cmd, returning its stdout. It converts the two failure
// modes callers care about into clear errors: a missing binary and a non-zero
// exit (whose stderr is surfaced).
func defaultRun(cmd *exec.Cmd) ([]byte, error) {
	out, err := cmd.Output()
	if err != nil {
		return nil, wrapRunErr(err)
	}
	return out, nil
}

// wrapRunErr turns a subprocess error into a user-facing message.
func wrapRunErr(err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return errMintakaNotFound(err)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		stderr := strings.TrimSpace(string(exitErr.Stderr))
		if stderr != "" {
			return fmt.Errorf("mintaka repo-version failed: %s", stderr)
		}
		return fmt.Errorf("mintaka repo-version failed: %w", err)
	}
	return fmt.Errorf("mintaka repo-version failed: %w", err)
}

// defaultForward runs cmd (whose IO is already wired for a passthrough) and maps
// the outcome to an exit code. A clean run is code 0. A non-zero exit is returned
// as that code with a nil error, so the caller propagates mintaka's status
// without treating it as a Golem-level failure. A spawn failure (most commonly a
// missing binary) is returned as an actionable error with code 1.
func defaultForward(cmd *exec.Cmd) (int, error) {
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return 1, wrapForwardErr(err)
}

// wrapForwardErr turns a passthrough spawn failure into a user-facing message.
// The non-zero-exit case is handled by the caller (defaultForward), so this only
// covers failures to start the process.
func wrapForwardErr(err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return errMintakaNotFound(err)
	}
	return fmt.Errorf("running mintaka repo-version: %w", err)
}

// errMintakaNotFound is the shared actionable error for a mintaka binary that is
// absent from PATH. Golem no longer installs tools, so it points at
// the opt-in tools plugin and at `gol preflight`, which prints the manual
// download too.
func errMintakaNotFound(err error) error {
	return fmt.Errorf(
		"mintaka not found on PATH: it is a required tool for version resolution; "+
			"install it with `gol plugin install tools && gol tools install mintaka` "+
			"(`gol preflight` also shows the manual download) and retry: %w", err)
}
