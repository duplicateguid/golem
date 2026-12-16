package explain

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// stubVar replaces *target with val for the duration of the test.
func stubVar[T any](t *testing.T, target *T, val T) {
	t.Helper()
	orig := *target
	*target = val
	t.Cleanup(func() { *target = orig })
}

func TestAnalyze_CopilotNotFound(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "", errors.New("not found")
	})

	// Capture stderr to verify the message.
	origStderr := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	t.Cleanup(func() { os.Stderr = origStderr })

	result := Analyze("some log", "claude-sonnet-4.6")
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

func TestAnalyze_InvokesCopilotWithCorrectArgs(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "/usr/bin/copilot", nil
	})

	var captured []string
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		captured = append(captured, name)
		captured = append(captured, args...)
		return exec.Command("true")
	})

	err := Analyze("build failed", "claude-sonnet-4.6")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(captured) == 0 {
		t.Fatal("newCommand was never called")
	}
	if captured[0] != "copilot" {
		t.Errorf("expected command 'copilot', got %q", captured[0])
	}

	want := map[string]string{
		"--model":           "claude-sonnet-4.6",
		"--available-tools": "",
		"--output-format":   "text",
	}
	for flag, val := range want {
		idx := indexOf(captured, flag)
		if idx < 0 {
			t.Errorf("missing flag %s", flag)
			continue
		}
		if idx+1 >= len(captured) {
			t.Errorf("flag %s has no value", flag)
			continue
		}
		if captured[idx+1] != val {
			t.Errorf("flag %s: got %q, want %q", flag, captured[idx+1], val)
		}
	}

	promptIdx := indexOf(captured, "--prompt")
	if promptIdx < 0 {
		t.Fatal("missing --prompt flag")
	}

	if idx := indexOf(captured, "--allow-all-tools"); idx < 0 {
		t.Error("missing --allow-all-tools flag")
	}
}

func TestAnalyze_ExecError(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "/usr/bin/copilot", nil
	})
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		return exec.Command("false")
	})

	err := Analyze("some log", "claude-sonnet-4.6")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "copilot analysis failed") {
		t.Errorf("error should contain 'copilot analysis failed', got %q", err.Error())
	}
}

func TestAnalyze_PromptContainsLogContent(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "/usr/bin/copilot", nil
	})

	const logContent = "ERROR: undefined reference to 'main'"
	var capturedPrompt string
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		for i, a := range args {
			if a == "--prompt" && i+1 < len(args) {
				capturedPrompt = args[i+1]
			}
		}
		return exec.Command("true")
	})

	err := Analyze(logContent, "claude-sonnet-4.6")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(capturedPrompt, logContent) {
		t.Errorf("prompt should contain log content %q, got %q", logContent, capturedPrompt)
	}

	expectedHeader := fmt.Sprintf(analysisPrompt, logContent)
	if capturedPrompt != expectedHeader {
		t.Errorf("prompt does not match expected format.\nwant: %q\ngot:  %q", expectedHeader, capturedPrompt)
	}
}

// ---------- large-log truncation tests ----------

func TestAnalyze_LargeLogTruncated(t *testing.T) {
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

	bigLog := strings.Repeat("X", maxInlineLogSize+1)
	err := Analyze(bigLog, "claude-sonnet-4.6")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(capturedPrompt, "truncated") {
		t.Error("large log prompt should contain truncation notice")
	}
	if strings.Contains(capturedPrompt, bigLog) {
		t.Error("large log should not be included verbatim in prompt")
	}
}

func TestAnalyze_LargeLogPassesAvailableTools(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "/usr/bin/copilot", nil
	})

	var captured []string
	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		captured = append(captured, name)
		captured = append(captured, args...)
		return exec.Command("true")
	})

	bigLog := strings.Repeat("X", maxInlineLogSize+1)
	err := Analyze(bigLog, "claude-sonnet-4.6")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	idx := indexOf(captured, "--available-tools")
	if idx < 0 {
		t.Error("large log analysis should pass --available-tools")
	}

	// File-based path should include --allow-all-tools to avoid permission prompts.
	if idx := indexOf(captured, "--allow-all-tools"); idx < 0 {
		t.Error("file-based analysis should pass --allow-all-tools")
	}
}

func TestAnalyze_SmallLogUsesInline(t *testing.T) {
	stubVar(t, &execLookPath, func(file string) (string, error) {
		return "/usr/bin/copilot", nil
	})

	stubVar(t, &newCommand, func(name string, args ...string) *exec.Cmd {
		return exec.Command("true")
	})

	smallLog := "short error"
	err := Analyze(smallLog, "claude-sonnet-4.6")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// indexOf returns the index of s in slice, or -1 if not found.
func indexOf(slice []string, s string) int {
	for i, v := range slice {
		if v == s {
			return i
		}
	}
	return -1
}
