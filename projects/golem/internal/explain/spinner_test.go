package explain

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRunSpinner_StopsOnClose(t *testing.T) {
	var buf bytes.Buffer
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go runSpinner(&buf, stop, &wg)

	// Let a few frames render.
	time.Sleep(200 * time.Millisecond)
	close(stop)
	wg.Wait()

	output := buf.String()
	if !strings.Contains(output, "Analyzing errors") {
		t.Fatalf("spinner output should contain 'Analyzing errors', got: %q", output)
	}
	// Should end with the clear sequence.
	if !strings.HasSuffix(output, "\r\033[2K") {
		t.Fatal("spinner should clear the line on stop")
	}
}

func TestBuildSpinnerCommand_InlinePath(t *testing.T) {
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		return exec.Command("true")
	})

	_, r, w := makeTestPipe(t)
	defer r.Close()
	defer w.Close()

	_, _, err := buildSpinnerCommand("small log", "test-model", w)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBuildSpinnerCommand_FilePath(t *testing.T) {
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		return exec.Command("true")
	})

	_, r, w := makeTestPipe(t)
	defer r.Close()
	defer w.Close()

	bigLog := strings.Repeat("X", maxInlineLogSize+1)
	_, cleanup, err := buildSpinnerCommand(bigLog, "test-model", w)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cleanup != nil {
		cleanup()
	}
}

func TestStartInlineCmd(t *testing.T) {
	var captured []string
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		captured = append(captured, name)
		captured = append(captured, args...)
		cmd := exec.Command("true")
		return cmd
	})

	_, r, w := makeTestPipe(t)
	defer r.Close()
	defer w.Close()

	cmd, cleanup, err := startInlineCmd("test log", "test-model", w)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cleanup != nil {
		t.Fatal("inline cleanup should be nil")
	}
	_ = cmd.Wait()

	if captured[0] != copilotBinary {
		t.Fatalf("expected command %q, got %q", copilotBinary, captured[0])
	}
	if idx := indexOf(captured, "--available-tools"); idx < 0 {
		t.Error("inline cmd should have --available-tools")
	}
	if idx := indexOf(captured, "--allow-all-tools"); idx < 0 {
		t.Error("inline cmd should have --allow-all-tools")
	}
}

func TestStartFileCmd(t *testing.T) {
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		return exec.Command("true")
	})

	_, r, w := makeTestPipe(t)
	defer r.Close()
	defer w.Close()

	bigLog := strings.Repeat("X", maxInlineLogSize+1)
	cmd, cleanup, err := startFileCmd(bigLog, "test-model", w)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cleanup == nil {
		t.Fatal("file cleanup should not be nil")
	}
	_ = cmd.Wait()
	cleanup()
}

func TestStartInlineCmd_StartError(t *testing.T) {
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		return exec.Command("nonexistent-binary-that-will-fail")
	})

	_, r, w := makeTestPipe(t)
	defer r.Close()
	defer w.Close()

	_, _, err := startInlineCmd("log", "model", w)
	if err == nil {
		t.Fatal("expected error from failed Start")
	}
}

func TestStartFileCmd_StartError(t *testing.T) {
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		return exec.Command("nonexistent-binary-that-will-fail")
	})

	_, r, w := makeTestPipe(t)
	defer r.Close()
	defer w.Close()

	bigLog := strings.Repeat("X", maxInlineLogSize+1)
	_, _, err := startFileCmd(bigLog, "model", w)
	if err == nil {
		t.Fatal("expected error from failed Start")
	}
}

func TestAnalyzeWithSpinner_CopilotNotFound(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "", errors.New("not found")
	})

	err := AnalyzeWithSpinner("log", "model")
	if err != nil {
		t.Fatalf("should return nil when copilot not found, got: %v", err)
	}
}

func TestWriteTempLog(t *testing.T) {
	path, err := writeTempLog("test content")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if path == "" {
		t.Fatal("path should not be empty")
	}
	t.Cleanup(func() {
		if err := removeFile(path); err != nil {
			t.Errorf("remove temp log %s: %v", path, err)
		}
	})
}

func TestWriteTempLog_CreateError(t *testing.T) {
	stubVar(t, &createTempFile, func(dir, pattern string) (*os.File, error) {
		return nil, errors.New("disk full")
	})

	_, err := writeTempLog("content")
	if err == nil {
		t.Fatal("expected error")
	}
}

// makeTestPipe creates an os.Pipe for testing, returning a cleanup func.
func makeTestPipe(t *testing.T) (func(), *os.File, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("failed to create pipe: %v", err)
	}
	return func() { r.Close(); w.Close() }, r, w
}

func TestAnalyzeWithSpinner_PipeError(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "/usr/bin/copilot", nil
	})
	stubVar(t, &osPipe, func() (*os.File, *os.File, error) {
		return nil, nil, errors.New("pipe failed")
	})
	// When pipe fails, it falls back to Analyze which also needs copilot.
	// Stub newCommand to avoid actually running copilot.
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		return exec.Command("echo", "mocked")
	})

	// This should fall back to Analyze, not panic.
	_ = AnalyzeWithSpinner("log", "model")
}

func TestAnalyzeWithSpinner_BuildCommandError(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "/usr/bin/copilot", nil
	})
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		return exec.Command("nonexistent-binary-that-will-fail")
	})

	err := AnalyzeWithSpinner("small log", "model")
	if err == nil {
		t.Fatal("expected error when command fails to start")
	}
}

func TestAnalyzeWithSpinner_Success(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "/usr/bin/copilot", nil
	})
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		return exec.Command("echo", "analysis output")
	})

	// Redirect stdout to discard so test output is clean.
	origStdout := os.Stdout
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = devNull
	t.Cleanup(func() {
		os.Stdout = origStdout
		devNull.Close()
	})

	origStderr := os.Stderr
	stderrNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = stderrNull
	t.Cleanup(func() {
		os.Stderr = origStderr
		stderrNull.Close()
	})

	err = AnalyzeWithSpinner("small log", "model")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAnalyzeWithSpinner_CmdFailure(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "/usr/bin/copilot", nil
	})
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		return exec.Command("false")
	})

	origStdout := os.Stdout
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = devNull
	t.Cleanup(func() {
		os.Stdout = origStdout
		devNull.Close()
	})

	origStderr := os.Stderr
	stderrNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = stderrNull
	t.Cleanup(func() {
		os.Stderr = origStderr
		stderrNull.Close()
	})

	err = AnalyzeWithSpinner("small log", "model")
	if err == nil {
		t.Fatal("expected error when command fails")
	}
}

func TestWriteTempLog_WriteError(t *testing.T) {
	// Create a file that we immediately close, so WriteString fails.
	stubVar(t, &createTempFile, func(dir, pattern string) (*os.File, error) {
		f, err := os.CreateTemp("", "test-write-err-*")
		if err != nil {
			return nil, err
		}
		// Close the file so WriteString will fail.
		f.Close()
		// Reopen read-only to trigger write failure.
		ro, err := os.Open(f.Name())
		if err != nil {
			return nil, err
		}
		return ro, nil
	})

	_, err := writeTempLog("content")
	if err == nil {
		t.Fatal("expected write error")
	}
}

// ---------- AnalyzeFileWithSpinner ----------

func TestAnalyzeFileWithSpinner_CopilotNotFound(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "", errors.New("not found")
	})

	err := AnalyzeFileWithSpinner("/tmp/test.log", "model")
	if err != nil {
		t.Fatalf("should return nil when copilot not found, got: %v", err)
	}
}

func TestAnalyzeFileWithSpinner_UsesFilePath(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "/usr/bin/copilot", nil
	})

	var capturedArgs []string
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		capturedArgs = append(capturedArgs, name)
		capturedArgs = append(capturedArgs, args...)
		return exec.Command("echo", "analysis output")
	})

	// Redirect stdout/stderr to discard.
	origStdout := os.Stdout
	origStderr := os.Stderr
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = devNull
	os.Stderr = devNull
	t.Cleanup(func() {
		os.Stdout = origStdout
		os.Stderr = origStderr
		devNull.Close()
	})

	err = AnalyzeFileWithSpinner("/tmp/test-failure.log", "claude-sonnet-4.6")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify the prompt contains the file path.
	promptIdx := indexOf(capturedArgs, "--prompt")
	if promptIdx < 0 || promptIdx+1 >= len(capturedArgs) {
		t.Fatal("missing --prompt flag")
	}
	prompt := capturedArgs[promptIdx+1]
	if !strings.Contains(prompt, "/tmp/test-failure.log") {
		t.Errorf("prompt should reference log file path, got: %q", prompt)
	}

	// Should NOT have --available-tools "" (file-based needs tool access).
	if idx := indexOf(capturedArgs, "--available-tools"); idx >= 0 {
		t.Error("file-based analysis should not restrict --available-tools")
	}

	// Should have --allow-all-tools.
	if idx := indexOf(capturedArgs, "--allow-all-tools"); idx < 0 {
		t.Error("file-based analysis should have --allow-all-tools")
	}
}

func TestAnalyzeFileWithSpinner_PipeError(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "/usr/bin/copilot", nil
	})
	stubVar(t, &osPipe, func() (*os.File, *os.File, error) {
		return nil, nil, errors.New("pipe failed")
	})
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		return exec.Command("echo", "mocked")
	})

	// Should fall back to AnalyzeFile, not panic.
	_ = AnalyzeFileWithSpinner("/tmp/test.log", "model")
}

// ---------- AnalyzeFile ----------

func TestAnalyzeFile_CopilotNotFound(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "", errors.New("not found")
	})

	origStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	t.Cleanup(func() { os.Stderr = origStderr })

	result := AnalyzeFile("/tmp/test.log", "model")
	w.Close()

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatal(err)
	}

	if result != nil {
		t.Errorf("expected nil error, got %v", result)
	}
	if !strings.Contains(buf.String(), "copilot CLI not found") {
		t.Errorf("expected stderr to contain 'copilot CLI not found', got %q", buf.String())
	}
}

func TestAnalyzeFile_UsesFilePrompt(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "/usr/bin/copilot", nil
	})

	var capturedPrompt string
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		for i, a := range args {
			if a == "--prompt" && i+1 < len(args) {
				capturedPrompt = args[i+1]
			}
		}
		return exec.Command("true")
	})

	err := AnalyzeFile("/tmp/build-failure.log", "claude-sonnet-4.6")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(capturedPrompt, "/tmp/build-failure.log") {
		t.Errorf("prompt should contain file path, got: %q", capturedPrompt)
	}
	if strings.Contains(capturedPrompt, "Build log:") {
		t.Error("file-based prompt should not contain inline 'Build log:' section")
	}
}
