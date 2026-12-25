package cmd

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"udit.ca/golem/internal/generators"
)

// TestPrintUpdateWorkspaceSummary covers the summary branches not reached by the
// runUpdateWorkspace matrix: a report-only run with no drift, and a local run
// where nothing at all was applied.
func TestPrintUpdateWorkspaceSummary(t *testing.T) {
	tests := []struct {
		name string
		res  generators.UpdateWorkspaceResult
		want string
	}{
		{
			name: "report-only and up to date",
			res:  generators.UpdateWorkspaceResult{ReportOnly: true, HasDrift: false},
			want: "up to date",
		},
		{
			name: "local run applied nothing",
			res: generators.UpdateWorkspaceResult{
				HasDrift:         true,
				MandatoryApplied: false,
				Review:           generators.ReviewResult{},
			},
			want: "No changes applied.",
		},
		{
			name: "a ci.yaml change applied without drift",
			res: generators.UpdateWorkspaceResult{
				Review: generators.ReviewResult{Applied: []string{generators.CIWorkflowPath}},
			},
			want: "Applied 1 suggested change(s):",
		},
		{
			name: "a ci.yaml change left without drift",
			res: generators.UpdateWorkspaceResult{
				Review: generators.ReviewResult{Declined: []string{generators.CIWorkflowPath}},
			},
			want: "1 suggested change(s) left as-is",
		},
		{name: "ci.yaml left to edit by hand", res: generators.UpdateWorkspaceResult{CIByHand: true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			printUpdateWorkspaceSummary(&buf, tc.res)
			assertSummary(t, buf.String(), tc.want)
		})
	}
}

// assertSummary requires want in summary, or an empty summary when want is "".
func assertSummary(t *testing.T, summary, want string) {
	t.Helper()
	if (want == "" && summary != "") || !strings.Contains(summary, want) {
		t.Errorf("summary = %q, want %q", summary, want)
	}
}

// TestUpdateWorkspaceIsTTYFn_DefaultOffline exercises the default TTY-probe
// closure directly. os.Stdout is redirected to a pipe for the duration rather
// than relying on `go test` inheriting a non-terminal stdout: a developer
// running the suite straight from an interactive shell can leave os.Stdout
// attached to a TTY, which flips the probe and fails this test for reasons
// unrelated to the code. A pipe is deterministically not a terminal, so the
// probe is exercised against a known input on both local and CI runs.
func TestUpdateWorkspaceIsTTYFn_DefaultOffline(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})

	orig := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = orig })

	if updateWorkspaceIsTTYFn() {
		t.Error("expected the default TTY probe to report false when stdout is not a terminal")
	}
}
