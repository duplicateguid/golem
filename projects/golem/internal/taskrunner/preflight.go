// Package taskrunner provides shared logic for invoking Taskfile targets
// with preflight validation and a bubbletea-based TUI.
package taskrunner

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/duplicateguid/golem/projects/golem/internal/layout"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
)

const (
	cmdGolemGenerate = "gol generate all"
	fmtPreflightErr  = "%s\n\n  %s %s %s"
)

// ErrTaskUnavailable marks a preflight failure meaning the named task cannot be
// run *here*: there is no taskfile, the taskfile does not define it, or the task
// binary itself is absent. It is deliberately distinct from a task that ran and
// failed.
//
// That distinction is the whole point. A caller invoking an optional task — the
// build pipeline's stage-artifacts, which not every repository defines — needs
// to tolerate absence without also swallowing a genuine failure. Before this
// sentinel existed the only available choices were "return every error" (which
// made `gol build images` refuse repositories `gol build` accepts) and
// "swallow every error" (which hid real staging failures); both were in the tree
// at once.
var ErrTaskUnavailable = errors.New("task unavailable")

// unavailableTaskError tags a rendered preflight error as an ErrTaskUnavailable
// without disturbing the message. Error() is the embedded error's, so what the
// user sees is byte-for-byte unchanged; Unwrap reports the sentinel so
// errors.Is can recognise the condition.
type unavailableTaskError struct{ error }

// Unwrap reports the sentinel this error represents.
func (e unavailableTaskError) Unwrap() error { return ErrTaskUnavailable }

// unavailable tags err as an ErrTaskUnavailable, preserving its message.
func unavailable(err error) error { return unavailableTaskError{err} }

var (
	errStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("9")).Bold(true)  // red
	hintStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))            // yellow
	codeStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("12")).Bold(true) // blue
)

// lookPathFn resolves a binary on PATH. Seam for tests.
var lookPathFn = exec.LookPath

// requiredToolHintOptions renders the hint as the local preflight warning
// does.
func requiredToolHintOptions() toolreq.HintOptions {
	return toolreq.HintOptions{Platform: toolreq.CurrentPlatform()}
}

// CheckTaskInstalled verifies that the task binary is available on PATH. When
// it is not, the error carries the same remediation the preflight prints:
// golem no longer installs tools, so the fix must be copy-pasteable.
func CheckTaskInstalled() error {
	if _, err := lookPathFn("task"); err != nil {
		return unavailable(fmt.Errorf("%s\n\n%s",
			errStyle.Render("✗ task not found on PATH"),
			hintStyle.Render(requiredToolHint("task", "  "))))
	}
	return nil
}

// requiredToolHint renders the shared remediation for a required binary,
// indented, or a generic line for a binary core does not declare.
func requiredToolHint(binary, indent string) string {
	req, ok := toolreq.Lookup(binary)
	if !ok {
		return indent + "install " + binary + " and make sure it is on PATH"
	}
	hint := toolreq.Hint([]toolreq.Requirement{req}, requiredToolHintOptions())
	return indent + strings.ReplaceAll(hint, "\n", "\n"+indent)
}

// missingRequiredToolError reports a command whose binary was not found on PATH
// with an actionable message, or nil when cmd's binary resolved. It turns an
// opaque `exec: "helm": executable file not found in $PATH` at exec time into
// one that says what to do: the [toolexec] diagnosis for the tools only
// some commands need, the preflight's remediation hint for the required ones.
func missingRequiredToolError(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Err == nil || !errors.Is(cmd.Err, exec.ErrNotFound) {
		return nil
	}
	binary := filepath.Base(cmd.Path)
	if toolexec.Managed(binary) {
		return toolexec.Explain(binary, cmd.Err)
	}
	return fmt.Errorf("%w\n%s", cmd.Err, requiredToolHint(binary, "  "))
}

// CheckTaskfileExists verifies that a taskfile.yml is present in dir.
func CheckTaskfileExists(dir string) error {
	candidates := []string{"taskfile.yml", "Taskfile.yml", "taskfile.yaml", "Taskfile.yaml"}
	for _, name := range candidates {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			return nil
		}
	}
	return unavailable(fmt.Errorf(
		fmtPreflightErr,
		errStyle.Render("✗ No taskfile found in the current directory"),
		hintStyle.Render("Run"),
		codeStyle.Render(cmdGolemGenerate),
		hintStyle.Render("to generate one."),
	))
}

// CheckTaskExists verifies that a specific task is defined in the taskfile.
func CheckTaskExists(dir, taskName string) error {
	// Try JSON output first (task v3.23+), which is more reliable than text parsing.
	cmd := exec.Command("task", "--list-all", "--json")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err == nil {
		// JSON output contains task names as quoted keys. A simple string
		// search is sufficient since task names are unique identifiers.
		if strings.Contains(string(out), fmt.Sprintf("%q", taskName)) {
			return nil
		}
	}

	// Fallback: parse text output from task --list-all.
	cmd = exec.Command("task", "--list-all")
	cmd.Dir = dir
	out, err = cmd.Output()
	if err != nil {
		// If --list-all fails, fall through and let the actual run surface the error.
		return nil
	}

	// task --list-all outputs lines like "* taskname: description" (older versions)
	// or "- taskname: description" (newer versions).
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		var name string
		if strings.HasPrefix(line, "* ") {
			name = strings.TrimPrefix(line, "* ")
		} else if strings.HasPrefix(line, "- ") {
			name = strings.TrimPrefix(line, "- ")
		} else {
			continue
		}
		if idx := strings.Index(name, ":"); idx > 0 {
			name = strings.TrimSpace(name[:idx])
		}
		if name == taskName {
			return nil
		}
	}

	return unavailable(fmt.Errorf(
		fmtPreflightErr,
		errStyle.Render(fmt.Sprintf("✗ Task '%s' not found in taskfile", taskName)),
		hintStyle.Render("Run"),
		codeStyle.Render(cmdGolemGenerate),
		hintStyle.Render("to generate the missing task."),
	))
}

// CheckGolemRepo verifies that dir looks like a golem-managed repository
// by checking for a version.yaml file. This is the primary indicator that
// gol generate all has been run and the directory is ready for build/deploy/publish.
func CheckGolemRepo(dir string) error {
	path := filepath.Join(dir, "version.yaml")
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	return fmt.Errorf(
		fmtPreflightErr,
		errStyle.Render("✗ Not a golem-managed repository (version.yaml not found)"),
		hintStyle.Render("Run"),
		codeStyle.Render(cmdGolemGenerate),
		hintStyle.Render("to set up this directory."),
	)
}

// CheckBuildable verifies that at least one of the conventional build
// directories (projects/, images/, helm-charts/) exists and contains
// subdirectories. If none do, there is nothing for the build pipeline
// to operate on.
func CheckBuildable(dir string) error {
	dirs := layout.For(dir)
	for _, sub := range []string{dirs.Projects, dirs.Images, dirs.HelmCharts} {
		if HasSubdirs(filepath.Join(dir, sub)) {
			return nil
		}
	}
	return fmt.Errorf(
		"%s\n\n  %s\n  %s %s %s",
		errStyle.Render("✗ Nothing to build — no projects, containers, or charts found"),
		hintStyle.Render(fmt.Sprintf("Expected at least one of: %s/, %s/, or %s/.", dirs.Projects, dirs.Images, dirs.HelmCharts)),
		hintStyle.Render("Run"),
		codeStyle.Render(cmdGolemGenerate),
		hintStyle.Render("to configure your repository."),
	)
}

// HasSubdirs returns true if dir exists and contains at least one subdirectory.
func HasSubdirs(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() {
			return true
		}
	}
	return false
}

// RunPreflight performs all pre-execution checks in order.
func RunPreflight(dir, taskName string) error {
	if err := CheckTaskInstalled(); err != nil {
		return err
	}
	if err := CheckTaskfileExists(dir); err != nil {
		return err
	}
	if err := CheckTaskExists(dir, taskName); err != nil {
		return err
	}
	return nil
}
