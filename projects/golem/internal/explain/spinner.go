package explain

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"
)

// spinner frames (braille pattern, same feel as bubbletea dot spinner).
var frames = [...]string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// AnalyzeWithSpinner shows a terminal spinner while waiting for copilot to
// start producing output, then seamlessly hands over to the streaming result.
func AnalyzeWithSpinner(logContent, model string) error {
	_, err := execLookPath(copilotBinary)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, copilotNotFoundMsg)
		return nil
	}

	// Set up a pipe: copilot writes to pw, we read from pr.
	pr, pw, err := osPipe()
	if err != nil {
		return Analyze(logContent, model)
	}

	// Build and start the command with stdout pointing at the pipe.
	cmd, cleanup, err := buildSpinnerCommand(logContent, model, pw)
	if err != nil {
		_ = pr.Close()
		_ = pw.Close()
		return err
	}

	return runSpinnerPipeline(pr, pw, cmd, cleanup)
}

// AnalyzeFileWithSpinner shows a terminal spinner while copilot reads and
// analyzes the given log file. The file path is passed in the prompt so
// copilot reads it directly (no inline content piping).
func AnalyzeFileWithSpinner(logFile, model string) error {
	_, err := execLookPath(copilotBinary)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, copilotNotFoundMsg)
		return nil
	}

	pr, pw, err := osPipe()
	if err != nil {
		return AnalyzeFile(logFile, model)
	}

	prompt := fmt.Sprintf(analysisPromptFile, logFile)
	cmd := newFileCopilotCmd(prompt, model)
	cmd.Stdout = pw
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		return fmt.Errorf(errCopilotFailed, err)
	}

	return runSpinnerPipeline(pr, pw, cmd, nil)
}

// runSpinnerPipeline runs the spinner until copilot produces its first output,
// then streams the rest to stdout. It waits for the command to complete.
func runSpinnerPipeline(pr, pw *os.File, cmd *exec.Cmd, cleanup func()) error {
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go runSpinner(os.Stderr, stop, &wg)

	// Wait for the command in a goroutine so we can close pw when done.
	cmdErrCh := make(chan error, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() { _ = pw.Close() }()
		cmdErrCh <- cmd.Wait()
		if cleanup != nil {
			cleanup()
		}
	}()

	// Read first chunk from pipe — this blocks until copilot produces output.
	buf := make([]byte, 4096)
	n, readErr := pr.Read(buf)

	// Stop the spinner and clear its line.
	close(stop)

	// Newline on stdout so copilot output starts on a fresh line.
	_, _ = fmt.Fprintln(os.Stdout)

	// Write the first chunk then stream the rest to stdout.
	if n > 0 {
		_, _ = os.Stdout.Write(buf[:n])
	}
	if readErr == nil {
		_, _ = io.Copy(os.Stdout, pr)
	}
	_ = pr.Close()

	// Wait for the command goroutine and spinner to finish.
	cmdErr := <-cmdErrCh
	wg.Wait()

	if cmdErr != nil {
		return fmt.Errorf(errCopilotFailed, cmdErr)
	}
	return nil
}

// buildSpinnerCommand creates and starts the copilot command, returning it
// along with an optional cleanup function (for temp file removal).
func buildSpinnerCommand(logContent, model string, pw *os.File) (*exec.Cmd, func(), error) {
	if len(logContent) > maxInlineLogSize {
		return startFileCmd(logContent, model, pw)
	}
	return startInlineCmd(logContent, model, pw)
}

func startInlineCmd(logContent, model string, pw *os.File) (*exec.Cmd, func(), error) {
	prompt := fmt.Sprintf(analysisPrompt, logContent)
	cmd := newInlineCopilotCmd(prompt, model)
	cmd.Stdout = pw
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf(errCopilotFailed, err)
	}
	return cmd, nil, nil
}

func startFileCmd(logContent, model string, pw *os.File) (*exec.Cmd, func(), error) {
	tmpName, err := writeTempLog(logContent)
	if err != nil {
		return nil, nil, err
	}

	prompt := fmt.Sprintf(analysisPromptFile, tmpName)
	cmd := newFileCopilotCmd(prompt, model)
	cmd.Stdout = pw
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		_ = removeFile(tmpName)
		return nil, nil, fmt.Errorf(errCopilotFailed, err)
	}

	// The cleanup deliberately discards the removal error rather than
	// propagating it. It runs after copilot has exited and its analysis has
	// already been streamed, so failing `explain` would misreport a successful
	// explanation; the leftover is a single file in the OS temp dir.
	return cmd, func() { _ = removeFile(tmpName) }, nil
}

// runSpinner prints an animated spinner to w until stop is closed.
// It clears the spinner line before returning.
func runSpinner(w io.Writer, stop <-chan struct{}, wg *sync.WaitGroup) {
	defer wg.Done()

	ticker := time.NewTicker(80 * time.Millisecond)
	defer ticker.Stop()

	frame := 0
	_, _ = fmt.Fprintln(w) // blank line before spinner
	for {
		line := fmt.Sprintf("\r  %s Analyzing errors…", frames[frame%len(frames)])
		_, _ = fmt.Fprint(w, line)
		frame++

		select {
		case <-stop:
			// Clear the spinner line.
			_, _ = fmt.Fprint(w, "\r\033[2K")
			return
		case <-ticker.C:
		}
	}
}
