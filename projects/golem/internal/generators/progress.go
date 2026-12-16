// Package generators — progress.go provides a progress display for the init
// wizard's generation phase using ANSI escape sequences.
//
// In non-verbose mode, each step shows a spinner while running, then replaces
// it with a ✓/✗ result line. Intermediate output (PrintInfo, PrintStatus,
// etc.) is captured and shown transiently, then erased when the step finishes.
// In verbose mode all output persists as-is.
package generators

import (
	"bytes"
	"fmt"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"charm.land/lipgloss/v2"
)

// ── Spinner frames ─────────────────────────────────────────────────────────

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// ── Progress runner ────────────────────────────────────────────────────────

// GeneratorStep bundles a generator with metadata for the progress display.
type GeneratorStep struct {
	Name string
	Gen  Generator
}

// StepResult holds the outcome of running a single generator step.
type StepResult struct {
	Name string
	Err  error
}

// RunWithProgress executes the given generator steps with a live progress
// display. In non-verbose mode, intermediate output is captured and shown
// transiently below a spinner, then erased when the step completes. In
// verbose mode all output persists. When autoYes is true, generators skip
// their interactive prompts.
func RunWithProgress(steps []GeneratorStep, root string, verbose bool, autoYes bool) (results []StepResult, filesCreated int) {
	total := len(steps)

	if autoYes {
		origAO := AutoOverwrite
		AutoOverwrite = true
		defer func() { AutoOverwrite = origAO }()
	}

	// Install signal handler so Ctrl+C during generation cleans up the
	// spinner line and restores the terminal.
	// syscall.SIGTERM is included for Linux/macOS; it compiles on Windows but
	// never fires there (Windows only sends os.Interrupt for Ctrl+C).
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	go func() {
		<-sigCh
		// Clear any active spinner lines, then exit with 130 (SIGINT convention).
		fmt.Fprint(os.Stderr, "\033[2K\r")
		ResetOutput()
		fmt.Fprintln(os.Stderr)
		PrintSkip("Interrupted.")
		os.Exit(130)
	}()

	for i, step := range steps {
		gen := step.Gen
		gen.SetConfirmed(true)

		if verbose {
			// Verbose mode: print step indicator only (no redundant PrintHeader).
			PrintStepIndicator(i+1, total, step.Name)

			if !autoYes {
				if err := gen.Prompt(); err != nil {
					results = append(results, StepResult{Name: step.Name, Err: err})
					return results, filesCreated
				}
			}
			if err := gen.Generate(root); err != nil {
				results = append(results, StepResult{Name: step.Name, Err: err})
				return results, filesCreated
			}
			results = append(results, StepResult{Name: step.Name})
			filesCreated++
			continue
		}

		// Non-verbose mode: run interactive prompts first (before the
		// spinner), then show spinner only during generation. Starting
		// the spinner while huh prompts are active causes both to fight
		// over the terminal with competing ANSI escape sequences.
		if !autoYes {
			promptErr := gen.Prompt()
			if promptErr != nil {
				results = append(results, StepResult{Name: step.Name, Err: promptErr})
				return results, filesCreated
			}
		}

		sp := newStepProgress(i+1, total, step.Name)
		sp.start()
		SetOutput(sp)

		genErr := gen.Generate(root)
		sp.stop()
		ResetOutput()
		sp.renderResult(genErr)

		results = append(results, StepResult{Name: step.Name, Err: genErr})
		if genErr != nil {
			return results, filesCreated
		}
		filesCreated++
	}

	return results, filesCreated
}

// ── Per-step spinner ───────────────────────────────────────────────────────

type stepProgress struct {
	index int
	total int
	name  string

	mu         sync.Mutex
	lines      []string // captured output lines
	buf        bytes.Buffer
	linesShown int // how many transient lines are currently displayed
	stopCh     chan struct{}
	stoppedCh  chan struct{}
}

func newStepProgress(index, total int, name string) *stepProgress {
	return &stepProgress{
		index:     index,
		total:     total,
		name:      name,
		stopCh:    make(chan struct{}),
		stoppedCh: make(chan struct{}),
	}
}

// Write implements io.Writer. Captures output lines from generators.
func (sp *stepProgress) Write(data []byte) (int, error) {
	sp.mu.Lock()
	defer sp.mu.Unlock()

	sp.buf.Write(data)

	// Process complete lines
	for {
		line, err := sp.buf.ReadString('\n')
		if err != nil {
			// Incomplete line — put it back
			sp.buf.WriteString(line)
			break
		}
		trimmed := strings.TrimRight(line, "\n\r")
		if trimmed != "" {
			sp.lines = append(sp.lines, trimmed)
			// Keep only last 3 transient lines
			if len(sp.lines) > 3 {
				sp.lines = sp.lines[len(sp.lines)-3:]
			}
		}
	}

	return len(data), nil
}

// start begins the spinner animation in a goroutine.
func (sp *stepProgress) start() {
	go func() {
		defer close(sp.stoppedCh)
		frame := 0
		ticker := time.NewTicker(80 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-sp.stopCh:
				sp.clearTransient()
				return
			case <-ticker.C:
				sp.render(frame)
				frame = (frame + 1) % len(spinnerFrames)
			}
		}
	}()
}

// stop signals the spinner to stop and waits for it to finish.
func (sp *stepProgress) stop() {
	close(sp.stopCh)
	<-sp.stoppedCh
}

// render draws the spinner line and any transient output lines.
func (sp *stepProgress) render(frame int) {
	sp.mu.Lock()
	captured := make([]string, len(sp.lines))
	copy(captured, sp.lines)
	sp.mu.Unlock()

	// Clear previously shown transient lines
	sp.clearTransient()

	// Print spinner line
	spinChar := lipgloss.NewStyle().Foreground(ColorAccent).Render(spinnerFrames[frame])
	counter := StyleAccent.Render(fmt.Sprintf("[%d/%d]", sp.index, sp.total))
	label := StyleHeader.Render(sp.name)
	_, _ = fmt.Fprintf(os.Stderr, "\r  %s %s %s", spinChar, counter, label)
	sp.linesShown = 0

	// Print transient captured lines below
	if len(captured) > 0 {
		fmt.Fprintln(os.Stderr) // newline after spinner
		for _, line := range captured {
			fmt.Fprintln(os.Stderr, StyleSubText.Render("    "+stripAnsi(line)))
			sp.linesShown++
		}
	}
}

// clearTransient erases the spinner line and any transient output lines using
// ANSI escape sequences.
func (sp *stepProgress) clearTransient() {
	// Move to start of spinner line and clear it
	total := sp.linesShown + 1 // +1 for the spinner line itself
	for i := 0; i < total; i++ {
		fmt.Fprint(os.Stderr, "\033[2K") // clear current line
		if i < total-1 {
			fmt.Fprint(os.Stderr, "\033[A") // move up one line
		}
	}
	fmt.Fprint(os.Stderr, "\r") // return to start of line
	sp.linesShown = 0
}

// renderResult prints the final ✓ or ✗ line after a step completes.
func (sp *stepProgress) renderResult(err error) {
	if err != nil {
		sym := StyleError.Render("  ✗ ")
		label := StyleInfo.Render(sp.name)
		detail := StyleError.Render(fmt.Sprintf(" — %v", err))
		fmt.Fprintln(os.Stderr, sym+label+detail)
	} else {
		sym := StyleSuccess.Render("  ✓ ")
		label := StyleInfo.Render(sp.name)
		fmt.Fprintln(os.Stderr, sym+label)
	}
}

// ansiRe matches ANSI escape sequences: CSI (\033[...X) and OSC (\033]...\a or \033]...\033\\).
var ansiRe = regexp.MustCompile(`\x1b(?:\[[0-9;?]*[a-zA-Z]|\].*?(?:\a|\x1b\\))`)

// stripAnsi removes ANSI escape sequences from a string for cleaner transient display.
func stripAnsi(s string) string {
	return ansiRe.ReplaceAllString(s, "")
}
