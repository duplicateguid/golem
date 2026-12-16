package toolexec

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const testCommand = "gol build go"

func setCommand(t *testing.T, path string) {
	t.Helper()
	orig := command
	t.Cleanup(func() { command = orig })
	SetCommand(path)
}

func stubProbe(t *testing.T, err error) *int {
	t.Helper()
	calls := 0
	orig := probeDaemonFn
	t.Cleanup(func() { probeDaemonFn = orig })
	probeDaemonFn = func() error { calls++; return err }
	return &calls
}

// fakeDocker puts a `docker` shell script alone on PATH.
func fakeDocker(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, Docker), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

// exitFailure returns the error of a process that ran and exited non-zero.
func exitFailure(t *testing.T) error {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	err := exec.Command("/bin/sh", "-c", "exit 1").Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("want an exit error, got %v", err)
	}
	return fmt.Errorf("build exited with error: %w", err)
}

func TestExplain_NotFound(t *testing.T) {
	setCommand(t, testCommand)
	lookup := &exec.Error{Name: "x", Err: exec.ErrNotFound}
	tests := []struct {
		tool   string
		remedy string
	}{
		{Docker, "golem never installs it: " + DockerInstallDocs},
		{Helm, "`gol tools install helm`"},
		{Kubectl, "`gol tools install kubectl`"},
		{GH, "install it from https://cli.github.com/ (or `gol tools install gh` once"},
		{Hauler, "`gol tools install hauler`"},
	}
	for _, tt := range tests {
		t.Run(tt.tool, func(t *testing.T) {
			err := Explain(tt.tool, lookup)
			var notFound *NotFoundError
			if !errors.As(err, &notFound) || !errors.Is(err, exec.ErrNotFound) || !Diagnosed(err) {
				t.Fatalf("Explain = %#v, want a NotFoundError wrapping exec.ErrNotFound", err)
			}
			for _, want := range []string{tt.tool + " not found on PATH", "`" + testCommand + "` needs it", tt.remedy} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
		})
	}
}

// TestExplain_GHHasARouteWithoutThePlugin pins that the gh remedy is not
// circular: installing the tools plugin itself needs gh.
func TestExplain_GHHasARouteWithoutThePlugin(t *testing.T) {
	msg := Explain(GH, &exec.Error{Name: GH, Err: exec.ErrNotFound}).Error()
	if !strings.Contains(msg, "install it from https://cli.github.com/") {
		t.Errorf("error %q offers no route outside golem", msg)
	}
	if strings.Contains(msg, "gol plugin install") {
		t.Errorf("error %q sends the user to a command that needs gh", msg)
	}
}

func TestName(t *testing.T) {
	tests := []struct {
		path string
		want string
	}{
		{Docker, Docker},
		{"/usr/bin/docker", Docker},
		{"bin/docker.exe", Docker},
		{"bin/docker.EXE", Docker},
		{"bin/python3.12", "python3.12"},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			if got := Name(tt.path); got != tt.want {
				t.Errorf("Name(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func TestExplain_Unchanged(t *testing.T) {
	plain := errors.New("boom")
	diagnosed := fmt.Errorf("wrapped: %w", &NotFoundError{Tool: Helm, Err: exec.ErrNotFound})
	tests := []struct {
		name string
		tool string
		err  error
	}{
		{name: "nil", tool: Helm},
		{name: "undiagnosed tool", tool: "syft", err: exec.ErrNotFound},
		{name: "other failure", tool: Helm, err: plain},
		{name: "docker failure without a process exit", tool: Docker, err: plain},
		{name: "already diagnosed", tool: Helm, err: diagnosed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := stubProbe(t, errors.New("down"))
			if got := Explain(tt.tool, tt.err); got != tt.err {
				t.Errorf("Explain = %v, want the input %v", got, tt.err)
			}
			if *calls != 0 {
				t.Errorf("probe ran %d times, want 0", *calls)
			}
		})
	}
}

func TestExplain_DockerDaemon(t *testing.T) {
	setCommand(t, testCommand)
	failure := exitFailure(t)
	probeErr := errors.New("Cannot connect to the Docker daemon")
	tests := []struct {
		name     string
		probeErr error
		wantDown bool
	}{
		{name: "daemon answers: the command's own failure stands"},
		{name: "daemon silent", probeErr: probeErr, wantDown: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := stubProbe(t, tt.probeErr)
			err := Explain(Docker, failure)
			if *calls != 1 {
				t.Fatalf("probe ran %d times, want 1", *calls)
			}
			var down *DaemonError
			if got := errors.As(err, &down); got != tt.wantDown {
				t.Fatalf("DaemonError = %v, want %v (%v)", got, tt.wantDown, err)
			}
			if !errors.Is(err, failure) {
				t.Errorf("error %v lost the command failure", err)
			}
			if !tt.wantDown {
				return
			}
			for _, want := range []string{"docker daemon unreachable", "`" + testCommand + "`", probeErr.Error(), failure.Error()} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
		})
	}
}

func TestProbeDaemon(t *testing.T) {
	tests := []struct {
		name    string
		script  string
		wantErr string
	}{
		{name: "answering daemon", script: "exit 0"},
		{name: "reports the last stderr line", script: "echo client >&2; echo no daemon >&2; exit 1", wantErr: "no daemon"},
		{name: "silent failure keeps the exit status", script: "exit 3", wantErr: "exit status 3"},
		{name: "a wedged daemon is bounded", script: "exec /bin/sleep 5", wantErr: "signal: killed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeDocker(t, tt.script)
			orig := daemonProbeTimeout
			t.Cleanup(func() { daemonProbeTimeout = orig })
			daemonProbeTimeout = 500 * time.Millisecond

			err := probeDaemon()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("probeDaemon = %v, want nil", err)
				}
				return
			}
			if err == nil || err.Error() != tt.wantErr {
				t.Errorf("probeDaemon = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestErrorsWithoutACommand(t *testing.T) {
	setCommand(t, "")
	err := Explain(Helm, exec.ErrNotFound)
	if !strings.Contains(err.Error(), "this command needs it") {
		t.Errorf("error %q does not fall back to a generic command", err)
	}
}
