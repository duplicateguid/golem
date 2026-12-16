package cmdlog

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSessionLogs covers the thread-safe logs() accessor.
func TestSessionLogs(t *testing.T) {
	sess := &Session{commandName: "build", startTime: time.Now()}
	if _, err := sess.Writer().Write([]byte("captured logs")); err != nil {
		t.Fatalf("Writer().Write() error: %v", err)
	}
	if got := sess.logs(); got != "captured logs" {
		t.Errorf("logs() = %q, want %q", got, "captured logs")
	}
}

// TestFinish_WriteFileError covers the WriteFile failure branch of finish():
// MkdirAll("logs") succeeds (logs already exists as a dir) but the target log
// file path is itself a directory, so WriteFile fails. finish must not panic and
// must report to stderr.
func TestFinish_WriteFileError(t *testing.T) {
	dir := chdirTemp(t)

	// Pre-create logs/build-success.log AS A DIRECTORY so the file write fails
	// while MkdirAll("logs") still succeeds.
	logPath := filepath.Join(dir, "logs", "build-success.log")
	if err := os.MkdirAll(logPath, 0o755); err != nil {
		t.Fatal(err)
	}

	sess := &Session{
		commandName: "build",
		fullCommand: "gol build go test",
		startTime:   time.Now(),
	}
	sess.buf.WriteString("output\n")

	stderr := captureCmdlogStderr(t, func() { sess.finish(nil) })
	if !strings.Contains(stderr, "failed to write log file") {
		t.Errorf("stderr = %q, want substring %q", stderr, "failed to write log file")
	}

	// The path should remain a directory (nothing was written over it).
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat log path: %v", err)
	}
	if !info.IsDir() {
		t.Error("expected log path to remain a directory")
	}
}

// captureCmdlogStderr redirects os.Stderr around fn and returns what was written.
func captureCmdlogStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stderr
	os.Stderr = w

	fn()

	_ = w.Close()
	os.Stderr = orig

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}
