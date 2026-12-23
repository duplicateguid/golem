package explain

import (
	"fmt"
	"os"
	"os/exec"
)

// Package-level function vars for testability.
var (
	execLookPath   = exec.LookPath
	newCommand     = exec.Command
	createTempFile = os.CreateTemp
	removeFile     = os.Remove
	osPipe         = os.Pipe
)

// maxInlineLogSize is the threshold above which log content is written to a
// temp file instead of passed inline via --prompt. This avoids the OS
// "argument list too long" error from execve(2).
const maxInlineLogSize = 100 * 1024 // 100 KB

// copilotBinary is the executable name looked up in PATH.
const copilotBinary = "copilot"

// copilotNotFoundMsg is the user-facing message when copilot is not installed.
const copilotNotFoundMsg = "copilot CLI not found — install GitHub Copilot CLI to enable AI-powered error analysis"

// errCopilotFailed wraps command execution failures.
const errCopilotFailed = "copilot analysis failed: %w"

const analysisPrompt = `Analyze the following build log. Provide:
1. A concise summary of all errors and warnings (use colours and icons if possible/applicable; use bullets and formatting to enhance readability)
2. A root cause analysis identifying the most likely underlying cause
3. Suggested fixes
4. Preventative measures to avoid similar issues in the future (if applicable)

Build log:
%s`

const analysisPromptFile = `Read and analyze the build log in the file at: %s

Provide:
1. A concise summary of all errors and warnings (use colours and icons if possible/applicable; use bullets and formatting to enhance readability)
2. A root cause analysis identifying the most likely underlying cause
3. Suggested fixes
4. Preventative measures to avoid similar issues in the future (if applicable)`

// Available reports whether the copilot CLI is installed.
func Available() bool {
	_, err := execLookPath(copilotBinary)
	return err == nil
}

// Analyze sends logContent to the copilot CLI for AI-powered error analysis.
// The model parameter specifies which AI model to use (e.g. "claude-sonnet-4.6").
// Output streams directly to os.Stdout/os.Stderr.
// Returns nil if copilot is not installed (graceful degradation).
func Analyze(logContent, model string) error {
	_, err := execLookPath(copilotBinary)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, copilotNotFoundMsg)
		return nil
	}

	if len(logContent) > maxInlineLogSize {
		return analyzeViaFile(logContent, model)
	}
	return analyzeInline(logContent, model)
}

// AnalyzeFile sends a log file path to the copilot CLI for AI-powered error
// analysis. Copilot reads the file directly. Output streams to os.Stdout/os.Stderr.
// Returns nil if copilot is not installed (graceful degradation).
func AnalyzeFile(logFile, model string) error {
	_, err := execLookPath(copilotBinary)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, copilotNotFoundMsg)
		return nil
	}

	prompt := fmt.Sprintf(analysisPromptFile, logFile)
	cmd := newFileCopilotCmd(prompt, model)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf(errCopilotFailed, err)
	}
	return nil
}

// analyzeInline passes log content directly in the --prompt argument.
func analyzeInline(logContent, model string) error {
	prompt := fmt.Sprintf(analysisPrompt, logContent)
	cmd := newInlineCopilotCmd(prompt, model)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf(errCopilotFailed, err)
	}
	return nil
}

// analyzeViaFile handles log content that exceeds the inline size limit by
// truncating to the most relevant (most recent) portion and using inline
// analysis. The tail of a build/test log typically contains the actionable
// errors, and this avoids requiring copilot tool-access permissions.
func analyzeViaFile(logContent, model string) error {
	const overhead = 1024 // prompt template overhead
	tail := logContent
	if len(logContent) > maxInlineLogSize-overhead {
		tail = logContent[len(logContent)-(maxInlineLogSize-overhead):]
	}
	return analyzeInline("[...log truncated — showing last portion...]\n"+tail, model)
}

// newInlineCopilotCmd builds a copilot command for inline prompt analysis.
// Tools are restricted to none since the log is embedded in the prompt.
func newInlineCopilotCmd(prompt, model string) *exec.Cmd {
	return newCommand(copilotBinary,
		"--prompt", prompt,
		"--model", model,
		"--available-tools", "",
		"--allow-all-tools",
		"--output-format", "text",
	)
}

// newFileCopilotCmd builds a copilot command for file-based analysis.
// Tools are not restricted because copilot needs to read the temp file.
func newFileCopilotCmd(prompt, model string) *exec.Cmd {
	return newCommand(copilotBinary,
		"--prompt", prompt,
		"--model", model,
		"--allow-all-tools",
		"--output-format", "text",
	)
}

// writeTempLog writes logContent to a temporary file and returns its path.
func writeTempLog(logContent string) (string, error) {
	f, err := createTempFile("", "golem-explain-*.log")
	if err != nil {
		return "", fmt.Errorf("failed to create temp file for error log: %w", err)
	}

	if _, err := f.WriteString(logContent); err != nil {
		_ = f.Close()
		_ = removeFile(f.Name())
		return "", fmt.Errorf("failed to write error log to temp file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = removeFile(f.Name())
		return "", fmt.Errorf("failed to close temp file: %w", err)
	}
	return f.Name(), nil
}
