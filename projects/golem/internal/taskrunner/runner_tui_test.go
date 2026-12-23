package taskrunner

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/live"
)

// useTUI makes commands run behind the live tree, without a terminal.
func useTUI(t *testing.T) {
	t.Helper()
	origTTY, origVerbose := isTTYFn, IsVerbose()
	restore := live.Headless()
	t.Cleanup(func() {
		isTTYFn = origTTY
		SetVerbose(origVerbose)
		restore()
	})
	SetVerbose(false)
	isTTYFn = func() bool { return true }
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = orig }()
	out := make(chan string)
	go func() {
		data, _ := io.ReadAll(r)
		out <- string(data)
	}()
	fn()
	_ = w.Close()
	return <-out
}

func TestExecCmd_BehindTheLiveTree(t *testing.T) {
	tests := []struct {
		name           string
		script         string
		showTaskOutput bool
		wantErr        string
		wantSink       string
		wantOut        []string
		notWantOut     []string
	}{
		{
			name: "output of a successful command goes to the sink only", script: "echo alpha; echo beta",
			wantSink: "alpha\nbeta\n", wantOut: []string{"✓", "tui-label"}, notWantOut: []string{"alpha"},
		},
		{
			name: "a failed command prints everything", script: "echo boom-line; echo err-line >&2; exit 3",
			wantErr: "exited with error", wantSink: "boom-line\nerr-line\n",
			wantOut: []string{"✗", "Full output", "boom-line", "err-line"},
		},
		{
			name: "show-task-output keeps the output", script: "echo shown", showTaskOutput: true,
			wantSink: "shown\n", wantOut: []string{"shown"},
		},
		{
			// A reader that gives up on a long line leaves the command
			// blocked on a full pipe.
			name: "a line longer than a pipe holds", script: "head -c 300000 /dev/zero | tr '\\0' x; echo; echo after",
			wantSink: strings.Repeat("x", 300000) + "\nafter\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useTUI(t)
			var sink bytes.Buffer
			r := NewTaskRunner(WithShowTaskOutput(tt.showTaskOutput), WithOutputSink(&sink))

			var err error
			out := captureStdout(t, func() { err = r.RunCmd("tui-label", exec.Command("sh", "-c", tt.script)) })

			if tt.wantErr == "" && err != nil {
				t.Fatalf("RunCmd() error = %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("RunCmd() error = %v, want it to contain %q", err, tt.wantErr)
			}
			if got := sink.String(); got != tt.wantSink {
				t.Errorf("sink has %d bytes, want %d: %.80q", len(got), len(tt.wantSink), got)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(out, want) {
					t.Errorf("output = %q, want it to contain %q", out, want)
				}
			}
			for _, not := range tt.notWantOut {
				if strings.Contains(out, not) {
					t.Errorf("output = %q, want it without %q", out, not)
				}
			}
		})
	}
}

func TestExecCmd_StartFailure(t *testing.T) {
	useTUI(t)
	var err error
	captureStdout(t, func() { err = NewTaskRunner().RunCmd("gone", exec.Command("/no/such/binary")) })
	if err == nil || !strings.Contains(err.Error(), "failed to start") {
		t.Errorf("error = %v, want a start failure", err)
	}
}

func TestInterruptOnCancel(t *testing.T) {
	tests := []struct {
		name   string
		script string
		grace  time.Duration
		kill   bool
	}{
		{"the interrupt ends it", "exec sleep 30", time.Minute, false},
		{"killed after the grace period", "trap '' INT; while :; do sleep 0.05; done", 50 * time.Millisecond, false},
		{"killed when the user insists", "trap '' INT; while :; do sleep 0.05; done", time.Minute, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig := cancelGracePeriod
			t.Cleanup(func() { cancelGracePeriod = orig })
			cancelGracePeriod = tt.grace

			cmd := exec.Command("sh", "-c", "echo ready; exec 1>&-; "+tt.script)
			ready, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadAll(ready); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			killed := make(chan struct{})
			stop := interruptOnCancel(ctx, killed, cmd)
			cancel()
			if tt.kill {
				close(killed)
			}
			t.Cleanup(stop)
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case err := <-done:
				if err == nil {
					t.Error("the command ended normally, want it stopped")
				}
			case <-time.After(20 * time.Second):
				_ = cmd.Process.Kill()
				t.Error("the command was not stopped")
			}
		})
	}
}
