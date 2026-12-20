package plugin

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

// execCommandFn is a package-level function variable for testability.
var execCommandFn = execCommand

// PluginExitError indicates a plugin exited with a non-zero status.
type PluginExitError struct {
	PluginName string
	ExitCode   int
}

func (e *PluginExitError) Error() string {
	return fmt.Sprintf("plugin %q exited with code %d", e.PluginName, e.ExitCode)
}

// GolemBinEnvVar names the environment variable through which the host tells
// a plugin where the running golem binary is. A plugin that shells back into
// the CLI must prefer it over a bare `gol`, which resolves through PATH to
// whatever build happens to be installed there — routinely a different version
// than the one that launched the plugin.
const GolemBinEnvVar = "GOLEM_BIN"

// Indirections for testing the resolution fallbacks, which are otherwise
// reachable only on a machine whose executable has been deleted.
var (
	osExecutableFn = os.Executable
	lookPathFn     = exec.LookPath
)

// Execute runs a discovered plugin binary with the given arguments and
// environment context, forwarding stdin/stdout/stderr to the caller.
func Execute(p *DiscoveredPlugin, args []string, env ExecutionEnv) error {
	if p.LockErr != nil {
		return &cmdutil.ExitError{Code: cmdutil.ExitIntegrity, Err: p.LockErr}
	}
	envVars := buildEnvVars(p, env)
	fullEnv := append(os.Environ(), envVars...)

	err := execCommandFn(p.BinaryPath, args, fullEnv)
	if err == nil {
		markVerified(p.Dir)
		return nil
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return &PluginExitError{
			PluginName: p.Manifest.Name,
			ExitCode:   exitErr.ExitCode(),
		}
	}

	return fmt.Errorf("executing plugin %q: %w", p.Manifest.Name, err)
}

// markVerified records that the store version in dir ran and exited 0
// (§7.4): pruning then keeps it as the last version known to work. It never
// waits for the store's lock, and a version outside the store has no record.
func markVerified(dir string) {
	name, version, p, ok := storeRecord(dir)
	if !ok || p.Versions[version].Verified {
		return
	}
	s, err := store.Open(filepath.Dir(filepath.Dir(dir)))
	if err != nil {
		return
	}
	_ = s.SetVerified(name, version)
}

// buildEnvVars constructs the GOLEM_* environment variables passed to a plugin.
func buildEnvVars(p *DiscoveredPlugin, env ExecutionEnv) []string {
	vars := []string{
		"GOLEM_VERSION=" + env.GolemVersion,
		"GOLEM_CONFIG_DIR=" + env.ConfigDir,
		"GOLEM_ACTIVE_CLUSTER=" + env.ActiveCluster,
		"GOLEM_VERBOSE=" + strconv.FormatBool(env.Verbose),
		"GOLEM_PLUGIN_NAME=" + p.Manifest.Name,
		EnvPluginDir + "=" + p.Dir,
	}
	return appendGolemBin(vars)
}

// EnvPluginDir names the directory of the plugin version that runs, for the
// plugin itself and for its install and update hooks.
const EnvPluginDir = "GOLEM_PLUGIN_DIR"

// appendGolemBin adds GOLEM_BIN to vars when the running binary can be
// located, and adds nothing when it cannot.
//
// Adding nothing is deliberate. These variables are appended to os.Environ(),
// so exporting an empty GOLEM_BIN would *shadow* an inherited one — and the
// integration harness sets GOLEM_BIN precisely to pin which binary is under
// test (tasks/integration.yml). Omitting the variable also keeps "the host
// could not tell me" distinguishable from "the host told me to use PATH".
func appendGolemBin(vars []string) []string {
	if bin := golemExecutablePath(); bin != "" {
		return append(vars, GolemBinEnvVar+"="+bin)
	}
	return vars
}

// golemExecutablePath returns an absolute path to the running golem binary,
// or "" if it cannot be established.
//
// The caveats of os.Executable, and what is done about each:
//
//   - On Linux it reads /proc/self/exe, which resolves symlinks. A golem
//     invoked through a symlink therefore yields the real target rather than
//     the link. That is accepted rather than corrected: the point is to
//     identify the *binary*, not the name it was invoked by, and re-execing
//     the same file is what closes the version skew.
//   - If the executable has been deleted or replaced since it started, Linux
//     returns the old path with " (deleted)" appended. That path does not
//     exist, so the stat below rejects it rather than handing a plugin a
//     string that cannot be executed.
//   - On some platforms the result is derived from argv[0] and may be
//     relative, which would resolve against the *plugin's* working directory
//     rather than the host's. It is made absolute before being exported.
//
// Only if all of that fails does it fall back to a PATH lookup — which is the
// very behaviour to avoid, so it is last, and returning "" is preferred
// over inventing a path.
func golemExecutablePath() string {
	if path, err := osExecutableFn(); err == nil {
		if resolved := verifyExecutable(path); resolved != "" {
			return resolved
		}
	}
	if path, err := lookPathFn("gol"); err == nil {
		return verifyExecutable(path)
	}
	return ""
}

// verifyExecutable returns an absolute path to name if it is an existing
// regular file, and "" otherwise.
func verifyExecutable(name string) string {
	abs, err := filepath.Abs(name)
	if err != nil {
		return ""
	}
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return abs
}

// execCommand is the default implementation that runs a binary via os/exec.
func execCommand(binaryPath string, args, environ []string) error {
	cmd := exec.Command(binaryPath, args...)
	cmd.Env = environ
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
