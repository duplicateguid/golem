// Package toolexec turns the failure to run an external tool into an error the
// operator can act on.
//
// The preflight requires only the tools in [toolreq]. docker, helm, kubectl, gh
// and hauler are needed by some commands only, so nothing checks them up front:
// each call site passes the failure of its own exec through [Explain], which
// names the tool, the golem command that needs it and how to get it.
//
// The package imports only the standard library, so any package can use it.
//
// [toolreq]: github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq
package toolexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// The tools [Explain] diagnoses, by the name they are run as.
const (
	Docker  = "docker"
	Helm    = "helm"
	Kubectl = "kubectl"
	GH      = "gh"
	Hauler  = "hauler"
)

// DockerInstallDocs is where docker is installed from. Golem never installs it:
// a CLI without its daemon or Desktop is not a Docker.
const DockerInstallDocs = "https://docs.docker.com/engine/install/ (Docker Engine) " +
	"or https://docs.docker.com/desktop/ (Docker Desktop)"

// ghRemedy is gh's own: golem downloads plugins and releases with gh, so the
// tools plugin cannot be the only way to get it.
const ghRemedy = "install it from https://cli.github.com/ " +
	"(or `gol tools install gh` once the tools plugin is installed)"

// toolsPluginRemedy is the remedy for a tool the `tools` plugin installs.
const toolsPluginRemedy = "install it with `gol tools install %s` " +
	"(needs the tools plugin: `gol plugin install tools`)"

// remedies says, per diagnosed tool, how to get it.
var remedies = map[string]string{
	Docker:  "install it yourself, golem never installs it: " + DockerInstallDocs,
	Helm:    pluginRemedy(Helm),
	Kubectl: pluginRemedy(Kubectl),
	GH:      ghRemedy,
	Hauler:  pluginRemedy(Hauler),
}

func pluginRemedy(tool string) string { return fmt.Sprintf(toolsPluginRemedy, tool) }

// windowsExeSuffix ends the path of a resolved executable on Windows.
const windowsExeSuffix = ".exe"

// Name returns the tool an executable path runs: its file name, without the
// suffix Windows adds when it resolves one on PATH.
func Name(path string) string {
	base := filepath.Base(path)
	if ext := filepath.Ext(base); strings.EqualFold(ext, windowsExeSuffix) {
		return strings.TrimSuffix(base, ext)
	}
	return base
}

// command is the path of the golem command being run, e.g. "gol build go".
var command string

// SetCommand records the golem command being run, so a diagnosis can name it.
// The root command's pre-run hook calls it once per invocation.
func SetCommand(path string) { command = path }

// neededBy renders the command half of a diagnosis.
func neededBy(path string) string {
	if path == "" {
		return "this command"
	}
	return "`" + path + "`"
}

// NotFoundError reports a diagnosed tool that does not resolve on PATH.
type NotFoundError struct {
	// Tool is the executable that was not found.
	Tool string
	// Command is the golem command that needs it, or "" when unknown.
	Command string
	// Err is the lookup failure; it wraps [exec.ErrNotFound].
	Err error
}

func (e *NotFoundError) Error() string {
	return fmt.Sprintf("%s not found on PATH: %s needs it; %s", e.Tool, neededBy(e.Command), remedies[e.Tool])
}

// Unwrap returns the lookup failure.
func (e *NotFoundError) Unwrap() error { return e.Err }

// DaemonError reports a docker command that failed because no daemon answers.
type DaemonError struct {
	// Command is the golem command that needs the daemon, or "" when unknown.
	Command string
	// Probe is why the daemon did not answer.
	Probe error
	// Err is the failure of the docker command itself.
	Err error
}

func (e *DaemonError) Error() string {
	return fmt.Sprintf("docker daemon unreachable: %s needs it; start Docker Engine or Docker Desktop "+
		"and check DOCKER_HOST (%v): %v", neededBy(e.Command), e.Probe, e.Err)
}

// Unwrap returns the failure of the docker command.
func (e *DaemonError) Unwrap() error { return e.Err }

// Managed reports whether [Explain] diagnoses tool.
func Managed(tool string) bool {
	_, ok := remedies[tool]
	return ok
}

// Diagnosed reports whether err is, or wraps, a diagnosis from [Explain].
func Diagnosed(err error) bool {
	var notFound *NotFoundError
	var daemon *DaemonError
	return errors.As(err, &notFound) || errors.As(err, &daemon)
}

// Explain diagnoses err, the failure of running tool. A tool that is not on
// PATH yields a [*NotFoundError]; a docker command that ran and failed while no
// daemon answers yields a [*DaemonError]. Every other error, including nil, any
// failure of an undiagnosed tool and an existing diagnosis, is returned as is.
func Explain(tool string, err error) error {
	if err == nil || !Managed(tool) || Diagnosed(err) {
		return err
	}
	if errors.Is(err, exec.ErrNotFound) {
		return &NotFoundError{Tool: tool, Command: command, Err: err}
	}
	if tool == Docker {
		return explainDaemon(err)
	}
	return err
}

// explainDaemon asks the daemon whether it answers, but only when the docker
// process itself ran and exited non-zero: a command that succeeds pays nothing.
func explainDaemon(err error) error {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return err
	}
	if probeErr := probeDaemonFn(); probeErr != nil {
		return &DaemonError{Command: command, Probe: probeErr, Err: err}
	}
	return err
}

// probeDaemonFn is the seam for the daemon probe.
var probeDaemonFn = probeDaemon

// daemonProbeTimeout bounds the probe, so a wedged daemon cannot stall the
// report of the failure. It is a variable so tests can shorten it.
var daemonProbeTimeout = 10 * time.Second

// daemonProbeWaitDelay bounds how long a killed docker CLI may hold its output
// pipes open.
const daemonProbeWaitDelay = 250 * time.Millisecond

// probeDaemon runs `docker version`, which round-trips to the daemon and exits
// non-zero when none answers. It takes no --format: a podman acting as docker
// has no server section to select.
func probeDaemon() error {
	ctx, cancel := context.WithTimeout(context.Background(), daemonProbeTimeout)
	defer cancel()

	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, Docker, "version")
	cmd.Stderr = &stderr
	cmd.WaitDelay = daemonProbeWaitDelay
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if detail := lastLine(stderr.String()); detail != "" {
		return errors.New(detail)
	}
	return err
}

// lastLine returns the last non-blank line of s.
func lastLine(s string) string {
	s = strings.TrimSpace(s)
	return s[strings.LastIndex(s, "\n")+1:]
}
