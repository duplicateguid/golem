package cmdlog

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

func TestPrintln_NoSession(t *testing.T) {
	// Should not panic when no session is active.
	activeSession = nil
	// Redirect stdout so test output isn't noisy.
	old := os.Stdout
	os.Stdout, _ = os.Open(os.DevNull)
	defer func() { os.Stdout = old }()

	Println("hello", "world")
}

func TestPrintln_WithSession(t *testing.T) {
	sess := &Session{commandName: "build", startTime: time.Now()}
	activeSession = sess
	defer func() { activeSession = nil }()

	old := os.Stdout
	os.Stdout, _ = os.Open(os.DevNull)
	defer func() { os.Stdout = old }()

	Println("captured line")

	sess.mu.Lock()
	got := sess.buf.String()
	sess.mu.Unlock()

	if !strings.Contains(got, "captured line") {
		t.Errorf("session buffer missing expected text, got: %q", got)
	}
}

func TestPrintf_WithSession(t *testing.T) {
	sess := &Session{commandName: "build", startTime: time.Now()}
	activeSession = sess
	defer func() { activeSession = nil }()

	old := os.Stdout
	os.Stdout, _ = os.Open(os.DevNull)
	defer func() { os.Stdout = old }()

	Printf("value=%d\n", 42)

	sess.mu.Lock()
	got := sess.buf.String()
	sess.mu.Unlock()

	if !strings.Contains(got, "value=42") {
		t.Errorf("session buffer missing expected text, got: %q", got)
	}
}

func TestFprintln_WithSession(t *testing.T) {
	sess := &Session{commandName: "deploy", startTime: time.Now()}
	activeSession = sess
	defer func() { activeSession = nil }()

	var buf bytes.Buffer
	Fprintln(&buf, "stderr msg")

	if !strings.Contains(buf.String(), "stderr msg") {
		t.Errorf("writer buffer missing expected text, got: %q", buf.String())
	}

	sess.mu.Lock()
	got := sess.buf.String()
	sess.mu.Unlock()

	if !strings.Contains(got, "stderr msg") {
		t.Errorf("session buffer missing expected text, got: %q", got)
	}
}

func TestFinish_SuccessLog(t *testing.T) {
	dir := t.TempDir()
	oldDir, _ := os.Getwd()
	_ = os.Chdir(dir)
	defer func(dir string) {
		_ = os.Chdir(dir)
	}(oldDir)

	sess := &Session{
		commandName: "build",
		fullCommand: "gol build go test",
		startTime:   time.Date(2026, 3, 12, 10, 0, 0, 0, time.UTC),
	}
	sess.buf.WriteString("build output here\n")

	sess.finish(nil)

	data, err := os.ReadFile(filepath.Join(dir, "logs", "build-success.log"))
	if err != nil {
		t.Fatalf("failed to read log file: %v", err)
	}

	content := string(data)
	for _, want := range []string{
		"Golem Build Log",
		"Command: gol build go test",
		"Status:  SUCCESS",
		"2026-03-12T10:00:00Z",
		"build output here",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("log missing %q\ngot:\n%s", want, content)
		}
	}
}

func TestFinish_FailureLog(t *testing.T) {
	dir := t.TempDir()
	oldDir, _ := os.Getwd()
	_ = os.Chdir(dir)
	defer func(dir string) {
		_ = os.Chdir(dir)
	}(oldDir)

	sess := &Session{
		commandName: "deploy",
		fullCommand: "gol deploy --cluster dev",
		startTime:   time.Date(2026, 6, 1, 15, 30, 0, 0, time.UTC),
	}
	sess.buf.WriteString("deploy output\n")

	sess.finish(io.ErrUnexpectedEOF)

	data, err := os.ReadFile(filepath.Join(dir, "logs", "deploy-failure.log"))
	if err != nil {
		t.Fatalf("failed to read log file: %v", err)
	}

	content := string(data)
	for _, want := range []string{
		"Golem Deploy Log",
		"Status:  FAILURE",
		"deploy output",
		"Error: unexpected EOF",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("log missing %q\ngot:\n%s", want, content)
		}
	}
}

func TestSessionWriter_ThreadSafety(t *testing.T) {
	sess := &Session{commandName: "build", startTime: time.Now()}
	w := sess.Writer()

	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = w.Write([]byte("x"))
		}()
	}
	wg.Wait()

	sess.mu.Lock()
	got := sess.buf.Len()
	sess.mu.Unlock()

	if got != 100 {
		t.Errorf("expected 100 bytes, got %d", got)
	}
}

func TestReconstructCommand(t *testing.T) {
	old := os.Args
	defer func() { os.Args = old }()

	os.Args = []string{"gol", "build", "go", "myapp"}
	got := reconstructCommand()
	want := "gol build go myapp"
	if got != want {
		t.Errorf("reconstructCommand() = %q, want %q", got, want)
	}
}

// chdirTemp changes the working directory to a temp dir and restores it on cleanup.
func chdirTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldDir) })
	return dir
}

func TestWrapRunE(t *testing.T) {
	tests := []struct {
		name         string
		commandName  string
		hasSinks     bool
		runErr       error
		wantErr      bool
		wantLogFile  string
		wantLogParts []string
	}{
		{
			name:        "success without setSinks",
			commandName: "build",
			hasSinks:    false,
			runErr:      nil,
			wantErr:     false,
			wantLogFile: "logs/build-success.log",
			wantLogParts: []string{
				"Golem Build Log",
				"Status:  SUCCESS",
			},
		},
		{
			name:        "success with setSinks",
			commandName: "build",
			hasSinks:    true,
			runErr:      nil,
			wantErr:     false,
			wantLogFile: "logs/build-success.log",
			wantLogParts: []string{
				"Golem Build Log",
				"Status:  SUCCESS",
			},
		},
		{
			name:        "error propagated from RunE",
			commandName: "deploy",
			hasSinks:    false,
			runErr:      errors.New("deploy failed"),
			wantErr:     true,
			wantLogFile: "logs/deploy-failure.log",
			wantLogParts: []string{
				"Golem Deploy Log",
				"Status:  FAILURE",
				"Error: deploy failed",
			},
		},
		{
			name:        "error with setSinks",
			commandName: "build",
			hasSinks:    true,
			runErr:      errors.New("build broke"),
			wantErr:     true,
			wantLogFile: "logs/build-failure.log",
			wantLogParts: []string{
				"Golem Build Log",
				"Status:  FAILURE",
				"Error: build broke",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := chdirTemp(t)

			oldArgs := os.Args
			os.Args = []string{"gol", tt.commandName, "arg1"}
			t.Cleanup(func() { os.Args = oldArgs })

			// Track setSinks calls: each call appends true (non-nil writer) or false (nil).
			var sinkCalls []bool
			var setSinks func(io.Writer)
			if tt.hasSinks {
				setSinks = func(w io.Writer) {
					sinkCalls = append(sinkCalls, w != nil)
				}
			}

			cmd := &cobra.Command{Use: tt.commandName}
			wrapped := WrapRunE(tt.commandName, setSinks, func(_ *cobra.Command, _ []string) error {
				return tt.runErr
			})

			err := wrapped(cmd, []string{"arg1"})

			if (err != nil) != tt.wantErr {
				t.Fatalf("WrapRunE returned error = %v, wantErr %v", err, tt.wantErr)
			}

			if activeSession != nil {
				t.Fatal("activeSession should be nil after WrapRunE returns")
			}

			if !cmd.SilenceUsage {
				t.Error("expected cmd.SilenceUsage to be true")
			}
			if !cmd.SilenceErrors {
				t.Error("expected cmd.SilenceErrors to be true")
			}

			if tt.hasSinks {
				// setSinks should be called twice: once with a writer, once with nil.
				if len(sinkCalls) != 2 {
					t.Fatalf("setSinks called %d times, want 2", len(sinkCalls))
				}
				if !sinkCalls[0] {
					t.Error("first setSinks call should receive non-nil writer")
				}
				if sinkCalls[1] {
					t.Error("second setSinks call (cleanup) should receive nil")
				}
			}

			data, readErr := os.ReadFile(filepath.Join(dir, tt.wantLogFile))
			if readErr != nil {
				t.Fatalf("expected log file %s: %v", tt.wantLogFile, readErr)
			}
			content := string(data)
			for _, part := range tt.wantLogParts {
				if !strings.Contains(content, part) {
					t.Errorf("log file missing %q\ngot:\n%s", part, content)
				}
			}

			// The reconstructed command should appear in the log.
			if !strings.Contains(content, "gol "+tt.commandName+" arg1") {
				t.Errorf("log file missing reconstructed command, got:\n%s", content)
			}
		})
	}
}

func TestWrapRunE_ActiveSessionDuringExecution(t *testing.T) {
	chdirTemp(t)

	oldArgs := os.Args
	os.Args = []string{"gol", "build"}
	t.Cleanup(func() { os.Args = oldArgs })

	var captured *Session
	wrapped := WrapRunE("build", nil, func(_ *cobra.Command, _ []string) error {
		captured = activeSession
		return nil
	})

	cmd := &cobra.Command{Use: "build"}
	if err := wrapped(cmd, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if captured == nil {
		t.Fatal("activeSession should be non-nil during RunE execution")
	}
	if captured.commandName != "build" {
		t.Errorf("session commandName = %q, want %q", captured.commandName, "build")
	}
}

func TestFinish_MkdirAllError(t *testing.T) {
	dir := chdirTemp(t)

	// Place a regular file named "logs" so MkdirAll fails.
	if err := os.WriteFile(filepath.Join(dir, "logs"), []byte("blocker"), 0o644); err != nil {
		t.Fatal(err)
	}

	sess := &Session{
		commandName: "build",
		fullCommand: "gol build go test",
		startTime:   time.Now(),
	}
	sess.buf.WriteString("some output\n")

	// finish should not panic; it prints to stderr and returns.
	sess.finish(nil)

	// "logs" should still be a regular file, not a directory.
	info, err := os.Stat(filepath.Join(dir, "logs"))
	if err != nil {
		t.Fatal(err)
	}
	if info.IsDir() {
		t.Error("expected logs to remain a regular file")
	}
}

// TestWrapRunE_ReturnsTheErrorWithoutPrintingIt replaces a test that asserted
// the opposite — that WrapRunE writes the error to stderr itself.
//
// That print was the second of the two-to-three copies every failing command
// emitted. The wrapper's job is to close the session log and hand the
// error back; rendering belongs to the single error handler at the top of the
// process. Asserting the error is still RETURNED matters as much as asserting
// it is not printed: dropping it here would replace duplication with silence.
func TestWrapRunE_ReturnsTheErrorWithoutPrintingIt(t *testing.T) {
	dir := t.TempDir()
	oldDir, _ := os.Getwd()
	_ = os.Chdir(dir)
	defer func(d string) { _ = os.Chdir(d) }(oldDir)

	errSentinel := errors.New("something went wrong")

	wrapped := WrapRunE("build", nil, func(_ *cobra.Command, _ []string) error {
		return errSentinel
	})

	cmd := &cobra.Command{Use: "test"}

	// Capture stderr.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origStderr := os.Stderr
	os.Stderr = w

	gotErr := wrapped(cmd, nil)

	_ = w.Close()
	os.Stderr = origStderr

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatal(err)
	}

	if gotErr == nil {
		t.Fatal("expected error to be returned")
	}
	if !errors.Is(gotErr, errSentinel) {
		t.Fatalf("returned %v, want the original error so the renderer receives it", gotErr)
	}
	stderr := buf.String()
	if strings.Contains(stderr, "something went wrong") {
		t.Errorf("WrapRunE printed the error itself, duplicating the renderer's copy: %q", stderr)
	}
}

func TestWrapRunE_NoStderrOnSuccess(t *testing.T) {
	dir := t.TempDir()
	oldDir, _ := os.Getwd()
	_ = os.Chdir(dir)
	defer func(d string) { _ = os.Chdir(d) }(oldDir)

	wrapped := WrapRunE("build", nil, func(_ *cobra.Command, _ []string) error {
		return nil
	})

	cmd := &cobra.Command{Use: "test"}

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origStderr := os.Stderr
	os.Stderr = w

	gotErr := wrapped(cmd, nil)

	_ = w.Close()
	os.Stderr = origStderr

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatal(err)
	}

	if gotErr != nil {
		t.Fatalf("expected nil error, got: %v", gotErr)
	}
	stderr := buf.String()
	if strings.Contains(stderr, "Error:") {
		t.Errorf("expected no error on stderr for success, got: %q", stderr)
	}
}

func TestWrapRunE_NestedKeepsOuterSession(t *testing.T) {
	t.Chdir(t.TempDir())
	inner := WrapRunE("inner", nil, func(*cobra.Command, []string) error {
		Println("from inner")
		return nil
	})
	outer := WrapRunE("outer", nil, func(cmd *cobra.Command, args []string) error {
		if err := inner(cmd, args); err != nil {
			return err
		}
		Println("after inner")
		log.Error("logged after inner")
		return nil
	})
	if err := outer(&cobra.Command{}, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("logs/outer-success.log")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"after inner", "logged after inner"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("outer log lacks %q:\n%s", want, data)
		}
	}
	if activeSession != nil {
		t.Error("activeSession should be nil after the outer command returns")
	}
}
