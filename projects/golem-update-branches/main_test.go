package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// disableColors zeroes out all ANSI color variables for deterministic output.
func disableColors(t *testing.T) {
	t.Helper()
	orig := [4]string{colorReset, colorGreen, colorYellow, colorGray}
	colorReset, colorGreen, colorYellow, colorGray = "", "", "", ""
	t.Cleanup(func() {
		colorReset = orig[0]
		colorGreen = orig[1]
		colorYellow = orig[2]
		colorGray = orig[3]
	})
}

// stubRunGit replaces runGitFn for the duration of the test.
func stubRunGit(t *testing.T, fn func(args ...string) (string, error)) {
	t.Helper()
	orig := runGitFn
	runGitFn = fn
	t.Cleanup(func() { runGitFn = orig })
}

// ---------- parseBranchLine ----------

func TestParseBranchLine(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		wantName string
		wantUp   string
		wantA    int
		wantB    int
	}{
		{
			name:     "name only",
			line:     "feature-x",
			wantName: "feature-x",
		},
		{
			name:     "name and upstream",
			line:     "main|origin/main",
			wantName: "main",
			wantUp:   "origin/main",
		},
		{
			name:     "name upstream and track ahead",
			line:     "dev|origin/dev|[ahead 3]",
			wantName: "dev",
			wantUp:   "origin/dev",
			wantA:    3,
		},
		{
			name:     "name upstream and track behind",
			line:     "dev|origin/dev|[behind 5]",
			wantName: "dev",
			wantUp:   "origin/dev",
			wantB:    5,
		},
		{
			name:     "name upstream and track ahead+behind",
			line:     "topic|origin/topic|[ahead 2, behind 7]",
			wantName: "topic",
			wantUp:   "origin/topic",
			wantA:    2,
			wantB:    7,
		},
		{
			name:     "empty upstream field",
			line:     "orphan||",
			wantName: "orphan",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseBranchLine(tc.line)
			if got.name != tc.wantName {
				t.Errorf("name = %q, want %q", got.name, tc.wantName)
			}
			if got.upstream != tc.wantUp {
				t.Errorf("upstream = %q, want %q", got.upstream, tc.wantUp)
			}
			if got.ahead != tc.wantA {
				t.Errorf("ahead = %d, want %d", got.ahead, tc.wantA)
			}
			if got.behind != tc.wantB {
				t.Errorf("behind = %d, want %d", got.behind, tc.wantB)
			}
		})
	}
}

// ---------- parseTrackInfo ----------

func TestParseTrackInfo(t *testing.T) {
	tests := []struct {
		name     string
		track    string
		wantA    int
		wantB    int
		wantGone bool
	}{
		{name: "empty string", track: ""},
		{name: "no tracking info", track: "[]"},
		{name: "ahead only", track: "[ahead 4]", wantA: 4},
		{name: "behind only", track: "[behind 12]", wantB: 12},
		{name: "ahead and behind", track: "[ahead 1, behind 9]", wantA: 1, wantB: 9},
		// This row previously asserted gone == (implicitly) nothing, i.e. that
		// "[gone]" parsed to 0 ahead / 0 behind and was otherwise
		// indistinguishable from a converged branch. That is the defect, and
		// the suite was asserting it as the specification.
		{name: "gone marker", track: "[gone]", wantGone: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a, b, gone := parseTrackInfo(tc.track)
			if a != tc.wantA {
				t.Errorf("ahead = %d, want %d", a, tc.wantA)
			}
			if b != tc.wantB {
				t.Errorf("behind = %d, want %d", b, tc.wantB)
			}
			if gone != tc.wantGone {
				t.Errorf("gone = %v, want %v", gone, tc.wantGone)
			}
		})
	}
}

// TestParseBranchLineCarriesGone pins the whole path from git's output line to
// branchInfo. parseTrackInfo could report gone correctly while parseBranchLine
// dropped it, which would restore the bug with the unit test still passing.
func TestParseBranchLineCarriesGone(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		wantGone bool
	}{
		{
			name:     "deleted upstream",
			line:     "my-merged-pr|origin/my-merged-pr|[gone]",
			wantGone: true,
		},
		{
			name: "live upstream behind",
			line: "dev|origin/dev|[behind 2]",
		},
		{
			name: "no upstream at all",
			line: "orphan||",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseBranchLine(tc.line)
			if got.gone != tc.wantGone {
				t.Errorf("gone = %v, want %v (line %q)", got.gone, tc.wantGone, tc.line)
			}
		})
	}
}

// ---------- updateBranch ----------

func TestUpdateBranch(t *testing.T) {
	disableColors(t)

	tests := []struct {
		name       string
		branch     branchInfo
		current    string
		dryRun     bool
		gitFn      func(args ...string) (string, error)
		wantStatus updateStatus
	}{
		{
			name:       "no upstream",
			branch:     branchInfo{name: "orphan"},
			current:    "main",
			wantStatus: statusNoUpstream,
		},
		{
			// The reported bug. git keeps branch.<name>.merge when a remote
			// branch is deleted, so upstream is still populated and only the
			// track field says [gone]; before the fix this fell through to the
			// behind == 0 test and was reported as already up to date.
			name:       "upstream deleted",
			branch:     branchInfo{name: "my-merged-pr", upstream: "origin/my-merged-pr", gone: true},
			current:    "master",
			wantStatus: statusGone,
		},
		{
			// gone must win over the behind == 0 test, which is the one that
			// used to claim these branches were converged.
			name:       "upstream deleted while current branch",
			branch:     branchInfo{name: "master", upstream: "origin/master", gone: true},
			current:    "master",
			wantStatus: statusGone,
		},
		{
			name:       "diverged",
			branch:     branchInfo{name: "feat", upstream: "origin/feat", ahead: 2, behind: 3},
			current:    "main",
			wantStatus: statusSkipped,
		},
		{
			name:       "ahead only",
			branch:     branchInfo{name: "feat", upstream: "origin/feat", ahead: 3},
			current:    "main",
			wantStatus: statusUpToDate,
		},
		{
			name:       "already up to date",
			branch:     branchInfo{name: "main", upstream: "origin/main", behind: 0},
			current:    "main",
			wantStatus: statusUpToDate,
		},
		{
			name:       "behind dry-run",
			branch:     branchInfo{name: "dev", upstream: "origin/dev", behind: 4},
			current:    "main",
			dryRun:     true,
			wantStatus: statusUpdated,
		},
		{
			name:    "behind current branch pull",
			branch:  branchInfo{name: "main", upstream: "origin/main", behind: 2},
			current: "main",
			gitFn: func(args ...string) (string, error) {
				if len(args) >= 1 && args[0] == "pull" {
					return "", nil
				}
				return "", fmt.Errorf("unexpected git call: %v", args)
			},
			wantStatus: statusUpdated,
		},
		{
			name:    "behind non-current branch force",
			branch:  branchInfo{name: "feat", upstream: "origin/feat", behind: 5},
			current: "main",
			gitFn: func(args ...string) (string, error) {
				if len(args) >= 1 && args[0] == "branch" {
					return "", nil
				}
				return "", fmt.Errorf("unexpected git call: %v", args)
			},
			wantStatus: statusUpdated,
		},
		{
			name:    "behind git error",
			branch:  branchInfo{name: "feat", upstream: "origin/feat", behind: 1},
			current: "main",
			gitFn: func(args ...string) (string, error) {
				return "", fmt.Errorf("git failed")
			},
			wantStatus: statusError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.gitFn != nil {
				stubRunGit(t, tc.gitFn)
			} else {
				// Ensure no real git calls for cases that shouldn't invoke git.
				stubRunGit(t, func(args ...string) (string, error) {
					t.Fatalf("unexpected runGitFn call with args: %v", args)
					return "", nil
				})
			}

			got := updateBranch(tc.branch, tc.current, tc.dryRun)
			if got != tc.wantStatus {
				t.Errorf("updateBranch() = %d, want %d", got, tc.wantStatus)
			}
		})
	}
}

// TestUpdateBranchGoneMessage pins what a gone branch is told to the user.
// The status alone is not enough: reporting statusGone while printing "already
// up to date" would leave the operator with the same wrong answer.
func TestUpdateBranchGoneMessage(t *testing.T) {
	disableColors(t)
	stubRunGit(t, func(args ...string) (string, error) {
		t.Fatalf("unexpected runGitFn call with args: %v", args)
		return "", nil
	})

	b := branchInfo{name: "my-merged-pr", upstream: "origin/my-merged-pr", gone: true}
	out := captureStdout(t, func() {
		if got := updateBranch(b, "master", true); got != statusGone {
			t.Errorf("updateBranch() = %d, want statusGone (%d)", got, statusGone)
		}
	})

	for _, want := range []string{"my-merged-pr", "origin/my-merged-pr", "gone"} {
		if !strings.Contains(out, want) {
			t.Errorf("gone branch output missing %q\ngot: %q", want, out)
		}
	}
	if strings.Contains(out, "already up to date") {
		t.Errorf("gone branch still reported as up to date\ngot: %q", out)
	}
}

// captureStdout runs fn with os.Stdout redirected and returns what it wrote.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}

	orig := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = orig }()

	fn()

	if err := w.Close(); err != nil {
		t.Fatalf("close pipe writer: %v", err)
	}

	var sb strings.Builder
	if _, err := io.Copy(&sb, r); err != nil {
		t.Fatalf("read pipe: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("close pipe reader: %v", err)
	}

	return sb.String()
}

// ---------- tallyResults ----------

func TestTallyResults(t *testing.T) {
	disableColors(t)
	stubRunGit(t, func(args ...string) (string, error) {
		return "", nil
	})

	branches := []branchInfo{
		{name: "a", upstream: "origin/a", behind: 3},           // statusUpdated (dry-run)
		{name: "b", upstream: "origin/b"},                      // statusUpToDate
		{name: "c"},                                            // statusNoUpstream
		{name: "d", upstream: "origin/d", ahead: 1, behind: 2}, // statusSkipped
		{name: "e", upstream: "origin/e"},                      // statusUpToDate
		{name: "f", upstream: "origin/f", gone: true},          // statusGone
		{name: "g", upstream: "origin/g", gone: true},          // statusGone
	}

	counts := tallyResults(branches, "current", true)

	want := map[updateStatus]int{
		statusUpdated:    1,
		statusUpToDate:   2,
		statusSkipped:    1,
		statusNoUpstream: 1,
		statusGone:       2,
		statusError:      0,
	}

	for status, wantN := range want {
		if counts[status] != wantN {
			t.Errorf("status %d: got %d, want %d", status, counts[status], wantN)
		}
	}
}

// TestTallyResultsGoneNotCountedAsUpToDate is the reported symptom stated as an
// assertion: the summary claimed "3 up to date, 0 no upstream" for a repo whose
// upstreams git reported as [gone]. Counting them anywhere other than up-to-date
// is the fix; counting them as up-to-date is the bug.
func TestTallyResultsGoneNotCountedAsUpToDate(t *testing.T) {
	disableColors(t)
	stubRunGit(t, func(args ...string) (string, error) {
		t.Fatalf("unexpected runGitFn call with args: %v", args)
		return "", nil
	})

	// Exactly the reproduction in the issue: master live, two upstreams gone.
	branches := []branchInfo{
		{name: "main", upstream: "origin/main", gone: true},
		{name: "master", upstream: "origin/master"},
		{name: "my-merged-pr", upstream: "origin/my-merged-pr", gone: true},
	}

	counts := captureStdoutDiscard(t, func() map[updateStatus]int {
		return tallyResults(branches, "master", true)
	})

	if counts[statusUpToDate] != 1 {
		t.Errorf("up to date = %d, want 1 (only master has a live upstream)",
			counts[statusUpToDate])
	}
	if counts[statusGone] != 2 {
		t.Errorf("gone = %d, want 2", counts[statusGone])
	}
}

// captureStdoutDiscard runs fn with stdout redirected to a temp file so the
// tally's per-branch printing does not pollute test output, and returns fn's
// value. It writes only under t.TempDir().
func captureStdoutDiscard(t *testing.T, fn func() map[updateStatus]int) map[updateStatus]int {
	t.Helper()

	sink, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatalf("create sink: %v", err)
	}
	defer func() { _ = sink.Close() }()

	orig := os.Stdout
	os.Stdout = sink
	defer func() { os.Stdout = orig }()

	return fn()
}

// ---------- printBranch ----------

func TestPrintBranch(t *testing.T) {
	disableColors(t)

	tests := []struct {
		name    string
		bName   string
		color   string
		symbol  string
		message string
		want    string
	}{
		{
			name:    "simple output",
			bName:   "main",
			symbol:  "✓",
			message: "updated",
			want:    "  main                 ✓ updated\n",
		},
		{
			name:    "long branch name",
			bName:   "feature/very-long-name",
			symbol:  "·",
			message: "already up to date",
			want:    "  feature/very-long-name · already up to date\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}

			origStdout := os.Stdout
			os.Stdout = w
			t.Cleanup(func() { os.Stdout = origStdout })

			printBranch(tc.bName, tc.color, tc.symbol, tc.message)

			_ = w.Close()
			buf := make([]byte, 512)
			n, _ := r.Read(buf)
			got := string(buf[:n])

			// Trim trailing spaces before newline for comparison (%-20s padding).
			gotTrimmed := trimTrailingSpacesPerLine(got)
			wantTrimmed := trimTrailingSpacesPerLine(tc.want)

			if gotTrimmed != wantTrimmed {
				t.Errorf("printBranch output:\ngot:  %q\nwant: %q", gotTrimmed, wantTrimmed)
			}
		})
	}
}

func trimTrailingSpacesPerLine(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " ")
	}
	return strings.Join(lines, "\n")
}
