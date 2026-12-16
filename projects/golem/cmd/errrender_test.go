package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/fang"
	"github.com/spf13/cobra"
)

// fang computes its render width once per process from the terminal size,
// which would make these assertions depend on the developer's window. Pinning
// it to fang's own no-TTY default (120) makes a local run identical to CI.
// init runs before any test and before anything first calls fang's width().
func init() {
	if os.Getenv("__FANG_TEST_WIDTH") == "" {
		_ = os.Setenv("__FANG_TEST_WIDTH", "120")
	}
}

// renderThroughFang runs a command that fails with err through the real
// fang.Execute wiring, with golem's error handler installed exactly as
// Execute() installs it, and returns everything written to stderr.
//
// It goes through fang rather than calling renderError directly because the
// defect being guarded lives in how fang's styles are applied, and because the
// duplicate-print question can only be answered by counting what a full
// execution emits.
func renderThroughFang(t *testing.T, err error, runE func(*cobra.Command, []string) error) string {
	t.Helper()
	t.Setenv("NO_COLOR", "1")

	root := &cobra.Command{
		Use:           "golem-errrender-test",
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if runE != nil {
				return runE(cmd, args)
			}
			return err
		},
	}
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs([]string{})

	_ = fang.Execute(
		context.Background(),
		root,
		fang.WithErrorHandler(renderError),
		fang.WithoutManpage(),
		fang.WithoutCompletions(),
		fang.WithoutVersion(),
	)
	return buf.String()
}

// trimmedLines splits rendered output into lines with lipgloss's width padding
// removed, so a test can assert on line STRUCTURE — which is exactly what the
// defect destroyed — without depending on the padding.
func trimmedLines(out string) []string {
	raw := strings.Split(out, "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		lines = append(lines, strings.TrimRight(line, " \t"))
	}
	return lines
}

// lineIndexFold is the case-insensitive form of lineIndex. Assertions about
// punctuation must not depend on casing, or the unfixed renderer's title-casing
// makes the search string miss and the assertion passes for the wrong reason.
func lineIndexFold(lines []string, want string) int {
	lowered := strings.ToLower(want)
	for i, line := range lines {
		if strings.Contains(strings.ToLower(line), lowered) {
			return i
		}
	}
	return -1
}

// lineIndex returns the index of the first line containing want, or -1.
func lineIndex(lines []string, want string) int {
	for i, line := range lines {
		if strings.Contains(line, want) {
			return i
		}
	}
	return -1
}

// TestRenderError_PreservesMessageShape is the core guard against duplicated error rendering.
//
// Golem writes a diagnosis line, a blank line, then an actionable remediation
// line. fang's ErrorText style installed `titleFirstWord` as a Transform, which
// is strings.Fields + strings.Join(" ") — a whitespace normaliser that collapsed
// the blank line and the indent, jamming the remediation onto the end of the
// diagnosis. Each case asserts the specific surviving structure, never merely
// that some output was produced.
func TestRenderError_PreservesMessageShape(t *testing.T) {
	tests := []struct {
		name string
		err  error
		// check receives the trimmed lines and the raw output.
		check func(t *testing.T, lines []string, out string)
	}{
		{
			name: "single-line error renders on one line",
			err:  errors.New("something went wrong"),
			check: func(t *testing.T, lines []string, out string) {
				if lineIndex(lines, "something went wrong") < 0 {
					t.Fatal("the message is missing from the output entirely")
				}
				if strings.Count(out, "something went wrong") != 1 {
					t.Errorf("message rendered %d times, want exactly 1", strings.Count(out, "something went wrong"))
				}
			},
		},
		{
			name: "multi-line error keeps the remediation on its own line",
			err:  errors.New("diagnosis-token\n\n  remediation-token"),
			check: func(t *testing.T, lines []string, _ string) {
				diag := lineIndex(lines, "diagnosis-token")
				rem := lineIndex(lines, "remediation-token")
				if diag < 0 || rem < 0 {
					t.Fatalf("diagnosis at %d, remediation at %d — both must be present", diag, rem)
				}
				if diag == rem {
					t.Fatal("the remediation was collapsed onto the diagnosis line; the actionable text is destroyed")
				}
				if rem <= diag {
					t.Errorf("remediation is at line %d, before the diagnosis at %d", rem, diag)
				}
			},
		},
		{
			name: "the blank line separating diagnosis from remediation survives",
			err:  errors.New("diagnosis-token\n\n  remediation-token"),
			check: func(t *testing.T, lines []string, _ string) {
				diag := lineIndex(lines, "diagnosis-token")
				rem := lineIndex(lines, "remediation-token")
				if diag < 0 || rem < 0 {
					t.Fatal("both parts of the message must be present")
				}
				foundBlank := false
				for _, line := range lines[diag+1 : rem] {
					if line == "" {
						foundBlank = true
					}
				}
				if !foundBlank {
					t.Errorf("no blank line between the diagnosis (line %d) and the remediation (line %d)", diag, rem)
				}
			},
		},
		{
			name: "an embedded blank line inside a longer message survives",
			err:  errors.New("first-token\n\nsecond-token\n\nthird-token"),
			check: func(t *testing.T, lines []string, _ string) {
				first, second, third := lineIndex(lines, "first-token"), lineIndex(lines, "second-token"), lineIndex(lines, "third-token")
				if first < 0 || second < 0 || third < 0 {
					t.Fatalf("all three parts must be present, got %d/%d/%d", first, second, third)
				}
				if !(first < second && second < third) {
					t.Errorf("parts are out of order or collapsed: %d, %d, %d", first, second, third)
				}
			},
		},
		{
			name: "a wrapped error chain renders its full text",
			err:  fmt.Errorf("outer-token: %w", fmt.Errorf("middle-token: %w", errors.New("inner-token"))),
			check: func(t *testing.T, lines []string, out string) {
				for _, want := range []string{"outer-token", "middle-token", "inner-token"} {
					if lineIndex(lines, want) < 0 {
						t.Errorf("%q is missing from the rendered chain", want)
					}
				}
				if strings.Count(out, "inner-token") != 1 {
					t.Errorf("chain rendered %d times, want exactly 1", strings.Count(out, "inner-token"))
				}
			},
		},
		{
			name: "the first word is not title-cased",
			err:  errors.New(`cluster "nosuchcluster" is not defined in config`),
			check: func(t *testing.T, _ []string, out string) {
				if strings.Contains(out, `Cluster "nosuchcluster"`) {
					t.Error(`the message was rewritten: "cluster" became "Cluster"`)
				}
				if !strings.Contains(out, `cluster "nosuchcluster"`) {
					t.Error("the original wording is not present in the output")
				}
			},
		},
		{
			name: "no full stop is appended to a message that already ends in one",
			err:  errors.New("Run gol generate all to set up this directory."),
			check: func(t *testing.T, _ []string, out string) {
				if strings.Contains(out, "directory..") {
					t.Error("a second full stop was appended, producing `directory..`")
				}
			},
		},
		{
			name: "no full stop is appended to a message that ends without one",
			err:  errors.New("no trailing stop token"),
			check: func(t *testing.T, lines []string, out string) {
				// Located case-insensitively on purpose: the unfixed renderer
				// title-cases the first word, so a case-sensitive search would
				// miss the line and this assertion would pass on the bug.
				idx := lineIndexFold(lines, "trailing stop token")
				if idx < 0 {
					t.Fatalf("the message is missing from the output\n--- output ---\n%s", out)
				}
				if got := strings.TrimSpace(lines[idx]); strings.HasSuffix(got, ".") {
					t.Errorf("rendered line %q gained a trailing full stop the message did not have", got)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := renderThroughFang(t, tt.err, nil)
			if strings.TrimSpace(out) == "" {
				t.Fatal("no output at all — removing the duplicate prints must not silence the error")
			}
			tt.check(t, trimmedLines(out), out)
		})
	}
}

// TestRenderError_PrintedExactlyOnce asserts the count, not the presence.
//
// The distinction is the whole point: before the fix every failing command
// emitted two copies and `build` emitted three, so an assertion that the error
// "appears" passed on the bug. Both bounds matter — a fix that removed the
// duplicates but failed to route the error to the handler would print zero, and
// silence is the worse regression.
func TestRenderError_PrintedExactlyOnce(t *testing.T) {
	const marker = "exactly-once-marker"
	out := renderThroughFang(t, errors.New(marker+"\n\n  remediation-line"), nil)

	if got := strings.Count(out, marker); got != 1 {
		t.Errorf("error rendered %d times, want exactly 1\n--- output ---\n%s", got, out)
	}
	if got := strings.Count(out, "remediation-line"); got != 1 {
		t.Errorf("remediation rendered %d times, want exactly 1\n--- output ---\n%s", got, out)
	}
}

// TestRenderError_UsageHint covers the hint fang attaches to parse failures.
// It must survive the handler replacement for parse errors and must not be
// attached to ordinary command failures, which --help cannot help with.
func TestRenderError_UsageHint(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		wantHint bool
	}{
		{name: "unknown flag is a usage error", err: errors.New(`unknown flag: --nope`), wantHint: true},
		{name: "flag needs an argument is a usage error", err: errors.New("flag needs an argument: --prerelease-name"), wantHint: true},
		{name: "invalid argument is a usage error", err: errors.New(`invalid argument "x" for "--no-sudo" flag`), wantHint: true},
		{name: "unknown command is a usage error", err: errors.New(`unknown command "nope" for "gol"`), wantHint: true},
		{name: "an ordinary failure is not a usage error", err: errors.New("build failed: exit status 1"), wantHint: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := renderThroughFang(t, tt.err, nil)
			hasHint := strings.Contains(out, "--help") && strings.Contains(out, "for usage.")
			if hasHint != tt.wantHint {
				t.Errorf("usage hint present = %v, want %v\n--- output ---\n%s", hasHint, tt.wantHint, out)
			}
		})
	}
}
