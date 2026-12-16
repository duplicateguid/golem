package taskrunner

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
)

// required_tool_hint_test.go covers the exec-time half of the no-install rule: golem no
// longer installs tools, so when a binary it is about to exec is not on PATH
// the error must carry the same copy-pasteable remediation the preflight
// prints, rather than Go's bare `executable file not found in $PATH`.

// rangeCmdANSI matches the SGR sequences lipgloss adds to styled text.
var rangeCmdANSI = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// rangeCmdExpectedHint is the shared hint for binary on the running platform,
// the one requiredToolHint must embed.
func rangeCmdExpectedHint(t *testing.T, binary string) string {
	t.Helper()
	req, ok := toolreq.Lookup(binary)
	if !ok {
		t.Fatalf("toolreq has no %q requirement", binary)
	}
	return toolreq.Hint([]toolreq.Requirement{req}, requiredToolHintOptions())
}

// TestRequiredToolHint_NamesThePlugin pins the exec-time hint's shape for a
// required tool: the plain plugin line, never --required.
func TestRequiredToolHint_NamesThePlugin(t *testing.T) {
	if !toolreq.PluginAvailable(toolreq.CurrentPlatform()) {
		t.Skip("the tools plugin line is only offered on linux/amd64")
	}
	const wantPrefix = "→ gol plugin install tools && gol tools install syft\n"
	got := requiredToolHint("syft", "")
	if !strings.HasPrefix(got, wantPrefix) || strings.Contains(got, "--required") {
		t.Errorf("requiredToolHint(syft) = %q, want it to start with %q", got, wantPrefix)
	}
}

// rangeCmdAssertHintLines fails unless every line of hint appears in got.
func rangeCmdAssertHintLines(t *testing.T, got, hint string) {
	t.Helper()
	clean := rangeCmdANSI.ReplaceAllString(got, "")
	for _, line := range strings.Split(hint, "\n") {
		if !strings.Contains(clean, strings.TrimSpace(line)) {
			t.Errorf("missing hint line %q in:\n%s", line, clean)
		}
	}
}

// rangeCmdEmptyPath points PATH at an empty directory, so no binary resolves.
// It must run BEFORE exec.Command, which resolves the binary when it is built.
func rangeCmdEmptyPath(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
}

func TestRequiredToolHint(t *testing.T) {
	tests := []struct {
		name     string
		binary   string
		indent   string
		wantHint bool
	}{
		{name: "known binary gets the shared hint", binary: "grype", indent: "  ", wantHint: true},
		{name: "known private binary gets the shared hint", binary: "mintaka", indent: "", wantHint: true},
		{name: "unknown binary gets a generic line", binary: "definitely-not-a-binary-xyz", indent: "    "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := requiredToolHint(tt.binary, tt.indent)
			for i, line := range strings.Split(got, "\n") {
				if !strings.HasPrefix(line, tt.indent) {
					t.Errorf("line %d %q is not indented with %q", i, line, tt.indent)
				}
			}
			if !tt.wantHint {
				want := tt.indent + "install " + tt.binary + " and make sure it is on PATH"
				if got != want {
					t.Errorf("requiredToolHint = %q, want %q", got, want)
				}
				return
			}
			rangeCmdAssertHintLines(t, got, rangeCmdExpectedHint(t, tt.binary))
		})
	}
}

func TestMissingRequiredToolError(t *testing.T) {
	present := filepath.Join(t.TempDir(), "present")
	if err := os.WriteFile(present, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		// build constructs the command; it runs after any PATH change.
		build     func() *exec.Cmd
		emptyPath bool
		wantNil   bool
		wantHint  string // binary whose toolreq hint must be embedded
		wantText  []string
	}{
		{name: "nil command", build: func() *exec.Cmd { return nil }, wantNil: true},
		{name: "resolved command", build: func() *exec.Cmd { return exec.Command(present) }, wantNil: true},
		{name: "a non-lookup error is not a missing tool", wantNil: true, build: func() *exec.Cmd {
			return &exec.Cmd{Path: "helm", Err: errors.New("some other failure")}
		}},
		{name: "unknown missing binary gets a generic hint",
			build:    func() *exec.Cmd { return exec.Command("definitely-not-a-binary-xyz") },
			wantText: []string{"definitely-not-a-binary-xyz", "install definitely-not-a-binary-xyz and make sure it is on PATH"}},
		{name: "required binary missing from PATH gets the shared hint", emptyPath: true,
			build:    func() *exec.Cmd { return exec.Command("task", "--version") },
			wantHint: "task", wantText: []string{`"task"`}},
		{name: "a tool only some commands need gets the shared not-found error", emptyPath: true,
			build:    func() *exec.Cmd { return exec.Command("helm", "version") },
			wantText: []string{"helm not found on PATH", "needs it", "`gol tools install helm`"}},
		{name: "a missing docker points at the install docs", emptyPath: true,
			build:    func() *exec.Cmd { return exec.Command("docker", "build", ".") },
			wantText: []string{"docker not found on PATH", toolexec.DockerInstallDocs}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.emptyPath {
				rangeCmdEmptyPath(t)
			}
			err := missingRequiredToolError(tt.build())
			if tt.wantNil {
				if err != nil {
					t.Fatalf("missingRequiredToolError = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("missingRequiredToolError = nil, want the hinted error")
			}
			if !errors.Is(err, exec.ErrNotFound) {
				t.Errorf("error %v does not wrap exec.ErrNotFound", err)
			}
			for _, want := range tt.wantText {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
			if tt.wantHint != "" {
				rangeCmdAssertHintLines(t, err.Error(), rangeCmdExpectedHint(t, tt.wantHint))
				rangeCmdAssertPluginLine(t, err.Error(), tt.wantHint)
			}
		})
	}
}

// rangeCmdAssertPluginLine asserts the plugin install command is offered for
// binary wherever the tools plugin is available.
func rangeCmdAssertPluginLine(t *testing.T, got, binary string) {
	t.Helper()
	if !toolreq.PluginAvailable(toolreq.CurrentPlatform()) {
		return
	}
	if want := "gol tools install " + binary; !strings.Contains(got, want) {
		t.Errorf("error lacks %q:\n%s", want, got)
	}
}

func TestCheckTaskInstalled_LookPathSeam(t *testing.T) {
	tests := []struct {
		name    string
		lookErr error
		wantErr bool
	}{
		{name: "task resolves", wantErr: false},
		{name: "task missing", lookErr: exec.ErrNotFound, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig := lookPathFn
			t.Cleanup(func() { lookPathFn = orig })
			var looked string
			lookPathFn = func(file string) (string, error) {
				looked = file
				if tt.lookErr != nil {
					return "", tt.lookErr
				}
				return "/usr/local/bin/" + file, nil
			}

			err := CheckTaskInstalled()
			if looked != "task" {
				t.Errorf("looked up %q, want task", looked)
			}
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("CheckTaskInstalled = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("CheckTaskInstalled = nil, want an error")
			}
			if !errors.Is(err, ErrTaskUnavailable) {
				t.Errorf("error %v is not ErrTaskUnavailable", err)
			}
			if !strings.Contains(err.Error(), "task not found on PATH") {
				t.Errorf("error %q does not say task is missing", err)
			}
			rangeCmdAssertHintLines(t, err.Error(), rangeCmdExpectedHint(t, "task"))
		})
	}
}

// TestRunCmd_MissingRequiredToolReturnsHintWithoutRunning asserts the real
// RunCmd → execCmd path refuses a command whose binary did not resolve before
// starting anything, and returns the label-prefixed, hinted error.
func TestRunCmd_MissingRequiredToolReturnsHintWithoutRunning(t *testing.T) {
	rangeCmdEmptyPath(t)
	cmd := exec.Command("helm", "version")

	err := NewTaskRunner().RunCmd("deploy chart", cmd)
	var notFound *toolexec.NotFoundError
	if !errors.As(err, &notFound) || notFound.Tool != toolexec.Helm {
		t.Fatalf("RunCmd = %v, want a NotFoundError for helm", err)
	}
	if !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("error %v does not wrap exec.ErrNotFound", err)
	}
	if !strings.HasPrefix(err.Error(), "deploy chart: ") {
		t.Errorf("error %q is not prefixed with the label", err)
	}
	if cmd.Process != nil || cmd.ProcessState != nil {
		t.Error("RunCmd started a process for a command whose binary is missing")
	}
}

// TestRunCmd_DockerFailureNamesAnUnreachableDaemon asserts a failed docker
// command is diagnosed: with no daemon answering it says so, and otherwise the
// command's own failure stands.
func TestRunCmd_DockerFailureNamesAnUnreachableDaemon(t *testing.T) {
	tests := []struct {
		name     string
		script   string
		exe      string // file the docker command resolves to
		wantDown bool
	}{
		{name: "no daemon", script: "exit 1", exe: toolexec.Docker, wantDown: true},
		{name: "no daemon behind a Windows docker.exe", script: "exit 1", exe: "docker.exe", wantDown: true},
		{name: "daemon up, the build failed", script: `[ "$1" = version ]`, exe: toolexec.Docker},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			fake := filepath.Join(dir, tt.exe)
			script := []byte("#!/bin/sh\n" + tt.script + "\n")
			// The daemon probe runs plain `docker`, so that name always exists.
			for _, path := range []string{fake, filepath.Join(dir, toolexec.Docker)} {
				if err := os.WriteFile(path, script, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", dir)

			err := NewTaskRunner().RunCmd("docker build", exec.Command(tt.exe, "build", "."))
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				t.Fatalf("RunCmd = %v, want the command's exit error kept", err)
			}
			var down *toolexec.DaemonError
			if got := errors.As(err, &down); got != tt.wantDown {
				t.Errorf("RunCmd = %v, DaemonError = %v, want %v", err, got, tt.wantDown)
			}
		})
	}
}
