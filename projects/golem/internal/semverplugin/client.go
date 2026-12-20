// Package semverplugin is the client of the `semver` plugin (golem-semver),
// which computes repository versions. Golem does not compute them in-core: it
// runs the installed plugin's `repo-version --json` and reads the result.
//
// The plugin is looked up in the plugin directory, never on PATH, and its
// binary is run directly, so none of golem's global flags reach it. The
// subprocess is behind an injectable seam (Client.runFn) so unit tests can stub
// it without the plugin being installed.
package semverplugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

const (
	// PluginName is the name golem-semver is installed under.
	PluginName = "semver"

	// CompatibleMajor is the plugin MAJOR version this Golem CLI is built
	// against. Golem consumes `repo-version --json` at its `@v1` JSON contract;
	// a different major may emit an incompatible shape, which the preflight
	// reports.
	CompatibleMajor = plugin.SemverCompatibleMajor

	// InstallHint says how to get the plugin.
	InstallHint = "install it with `gol plugin install " + PluginName + "`"

	// repoVersionCommand is the plugin subcommand golem runs.
	repoVersionCommand = "repo-version"

	// ToolName names the delegated command in messages; its first word is the
	// program to blame for a failure.
	ToolName = "golem-semver " + repoVersionCommand

	failedMessage = ToolName + " failed"
)

// ErrNotInstalled is returned (wrapped) when no usable semver plugin is
// installed. Callers may test for it with [errors.Is].
var ErrNotInstalled = errors.New("the " + PluginName + " plugin is not installed")

// locateFn is [plugin.LocateIn], replaceable in tests.
var locateFn = plugin.LocateIn

// isLockError reports whether err is a workspace lock refusing a plugin.
func isLockError(err error) bool {
	return errors.Is(err, plugin.ErrLockMissingVersion) || errors.Is(err, plugin.ErrLockMismatch) ||
		errors.Is(err, plugin.ErrLockStale)
}

// Find returns the usable semver plugin under pluginDir. The error wraps
// [ErrNotInstalled] and says what to run.
//
// The copy is the one [plugin.LocateIn] says runs here, so the versioned
// store and a workspace lock decide it in one place (spec §13.2).
func Find(pluginDir string) (*plugin.DiscoveredPlugin, error) {
	loc, err := locateFn(pluginDir, PluginName)
	if errors.Is(err, plugin.ErrNotInstalled) {
		return nil, fmt.Errorf("%w: %s", ErrNotInstalled, InstallHint)
	}
	if isLockError(err) {
		// A workspace lock refuses the plugin: reinstalling it with --force
		// would not change that, so the lock's own message goes through,
		// with the integrity exit code.
		return nil, &cmdutil.ExitError{Code: cmdutil.ExitIntegrity, Err: err}
	}
	var p *plugin.DiscoveredPlugin
	if err == nil {
		p, err = plugin.DiscoverOne(loc.Dir)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v; reinstall it with `gol plugin install %s --force`",
			ErrNotInstalled, err, PluginName)
	}
	if !p.Manifest.IsEnabled() {
		return nil, fmt.Errorf("%w: it is disabled; run `gol plugin enable %s`", ErrNotInstalled, PluginName)
	}
	return p, nil
}

// InstalledVersion returns the version the manifest of the installed plugin
// declares.
func InstalledVersion(pluginDir string) (string, error) {
	p, err := Find(pluginDir)
	if err != nil {
		return "", err
	}
	return p.Manifest.Version, nil
}

// Options configures a repo-version invocation.
type Options struct {
	// PrereleaseName, when non-empty, is passed as `--prerelease-name` and
	// overrides the version.yaml "name" field.
	PrereleaseName string

	// CreateTag, when true, passes `--tag` so the plugin creates the git tag
	// for the computed version. Defaults to false: computing a version never
	// mutates the checkout.
	CreateTag bool
}

// repoVersionPayload mirrors the fields of `repo-version --json` that Golem
// consumes. The plugin also emits major/minor/patch/name/build, which Golem
// ignores.
//
// IsRelease is a pointer on purpose. It selects the publish stream — release
// repositories versus prerelease ones — so an absent, null or renamed
// "is_release" must not silently decode to the same false that a genuine
// prerelease produces.
type repoVersionPayload struct {
	VersionTag  string `json:"version_tag"`
	BaseVersion string `json:"base_version"`
	IsRelease   *bool  `json:"is_release"`
}

// Streams bundles the IO endpoints wired to a passthrough subprocess so a
// caller can forward its own stdin/stdout/stderr for a transparent delegation.
// A nil field leaves that stream unconnected.
type Streams struct {
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Client invokes the installed semver plugin.
type Client struct {
	// pluginDirFn resolves the directory the plugin is installed under.
	pluginDirFn func() string

	// runFn executes cmd and returns its stdout.
	runFn func(cmd *exec.Cmd) ([]byte, error)

	// forwardFn runs cmd wired for a transparent passthrough and returns the
	// process exit code.
	forwardFn func(cmd *exec.Cmd) (int, error)
}

// NewClient returns a Client for the plugin in golem's plugin directory.
func NewClient() *Client {
	return &Client{pluginDirFn: config.PluginDir, runFn: defaultRun, forwardFn: defaultForward}
}

// command builds the invocation of the installed plugin with args, under the
// environment a plugin run by `gol` sees.
func (c *Client) command(args []string) (*exec.Cmd, error) {
	p, err := Find(c.pluginDirFn())
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(p.BinaryPath, args...)
	cmd.Env = append(os.Environ(),
		"GOLEM_PLUGIN_NAME="+PluginName,
		"GOLEM_PLUGIN_DIR="+p.Dir,
	)
	return cmd, nil
}

// ForwardRepoVersion runs the plugin's `repo-version [args...]` as a
// transparent passthrough: args are forwarded verbatim, the streams are wired
// straight through and the exit code is returned so the caller can propagate
// it.
func (c *Client) ForwardRepoVersion(args []string, s Streams) (int, error) {
	cmd, err := c.command(append([]string{repoVersionCommand}, args...))
	if err != nil {
		return 1, err
	}
	cmd.Stdin = s.Stdin
	cmd.Stdout = s.Stdout
	cmd.Stderr = s.Stderr
	return c.forwardFn(cmd)
}

// RepoVersion runs `repo-version --json` in workDir, the directory containing
// version.yaml, and returns the parsed result.
func (c *Client) RepoVersion(workDir string, opts Options) (*version.VersionResult, error) {
	cmd, err := c.command(repoVersionArgs(opts))
	if err != nil {
		return nil, err
	}
	cmd.Dir = workDir

	out, err := c.runFn(cmd)
	if err != nil {
		return nil, err
	}
	return parseRepoVersion(out)
}

// repoVersionArgs builds the argument vector for `repo-version`.
func repoVersionArgs(opts Options) []string {
	args := []string{repoVersionCommand, "--json"}
	if opts.PrereleaseName != "" {
		args = append(args, "--prerelease-name", opts.PrereleaseName)
	}
	if opts.CreateTag {
		args = append(args, "--tag")
	}
	return args
}

// MajorOf parses the MAJOR component from a version string such as "1.2.3",
// "v1.2.3" or "1.2.3-rc.1". It errors when no leading integer major can be
// found, so callers can treat an unparseable version as "skew undeterminable"
// rather than a definite mismatch.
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
		return 0, fmt.Errorf("%s plugin version %q: cannot parse major: %w", PluginName, v, err)
	}
	return major, nil
}

// ValidateRepoVersionJSON reports whether out is a usable `repo-version --json`
// payload.
//
// It applies exactly the rules Golem applies when it consumes the contract
// in-process, by running the same parser: the passthrough (`gol repo-version
// --json`) and [Client.RepoVersion] must not disagree about what a valid
// payload is.
func ValidateRepoVersionJSON(out []byte) error {
	_, err := parseRepoVersion(out)
	return err
}

// parseRepoVersion unmarshals the plugin's JSON output into a VersionResult.
//
// Every field Golem consumes is required. A payload missing any of them means
// the contract has drifted and the answer is unknown rather than defaulted.
func parseRepoVersion(out []byte) (*version.VersionResult, error) {
	var payload repoVersionPayload
	if err := json.Unmarshal(out, &payload); err != nil {
		return nil, fmt.Errorf("parsing %s output: %w", ToolName, err)
	}
	if payload.VersionTag == "" {
		return nil, fmt.Errorf("%s returned no version_tag", ToolName)
	}
	if payload.BaseVersion == "" {
		return nil, fmt.Errorf("%s returned no base_version", ToolName)
	}
	if payload.IsRelease == nil {
		return nil, fmt.Errorf(
			"%s returned no is_release: cannot tell a release from a prerelease, "+
				"so the publish target is undecidable", ToolName)
	}
	return &version.VersionResult{
		VersionTag:  payload.VersionTag,
		BaseVersion: payload.BaseVersion,
		IsRelease:   *payload.IsRelease,
	}, nil
}

// defaultRun executes cmd, returning its stdout; a non-zero exit surfaces the
// plugin's stderr.
func defaultRun(cmd *exec.Cmd) ([]byte, error) {
	out, err := cmd.Output()
	if err != nil {
		return nil, wrapRunErr(err)
	}
	return out, nil
}

// wrapRunErr turns a subprocess error into a user-facing message.
func wrapRunErr(err error) error {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if stderr := strings.TrimSpace(string(exitErr.Stderr)); stderr != "" {
			return fmt.Errorf("%s: %s", failedMessage, stderr)
		}
	}
	return fmt.Errorf("%s: %w", failedMessage, err)
}

// defaultForward runs cmd (whose IO is already wired) and maps the outcome to
// an exit code. A non-zero exit is returned as that code with a nil error, so
// the caller propagates the plugin's status. A spawn failure is returned as an
// error with code 1.
func defaultForward(cmd *exec.Cmd) (int, error) {
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return 1, fmt.Errorf("running %s: %w", ToolName, err)
}
