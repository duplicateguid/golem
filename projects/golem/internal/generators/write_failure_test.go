package generators

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This file covers the failure branches of the write helpers and of the
// suggested-review apply path. Every one of them is a point where golem either
// touches a user's repo or declines to: an error that goes unreported here is an
// apply the user was told succeeded, and a fail-safe default that goes the wrong
// way is a write the user never agreed to.

// TestWritePlanFileReportsFailures pins that both filesystem steps of the shared
// writer report the offending path. writePlanFile is the single funnel every
// generator, mandatory apply and accepted suggestion writes through, so a
// swallowed error here would be invisible everywhere.
func TestWritePlanFileReportsFailures(t *testing.T) {
	// Both cases use path nesting rather than chmod so they hold under uid 0,
	// where CI runs and permission bits are not enforced.
	tests := []struct {
		name    string
		setup   func(t *testing.T, root string) string
		wantSub string
	}{
		{
			name: "parent directory cannot be created",
			setup: func(t *testing.T, root string) string {
				// A regular file where a parent directory must go.
				blocker := filepath.Join(root, "blocker")
				if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
					t.Fatalf("write blocker: %v", err)
				}
				return filepath.Join(blocker, "nested", "out.yaml")
			},
			wantSub: "creating directory",
		},
		{
			name: "file cannot be written over a directory",
			setup: func(t *testing.T, root string) string {
				// A directory at the target path: MkdirAll of the parent
				// succeeds and the write itself fails with EISDIR.
				path := filepath.Join(root, "out.yaml")
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				return path
			},
			wantSub: "writing",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := tt.setup(t, t.TempDir())
			err := writePlanFile(path, []byte("content\n"))
			if err == nil {
				t.Fatal("want an error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("error %q does not mention %q", err, tt.wantSub)
			}
			if !strings.Contains(err.Error(), filepath.Base(path)) &&
				!strings.Contains(err.Error(), filepath.Dir(path)) {
				t.Errorf("error %q names neither the file nor its directory", err)
			}
		})
	}
}

// TestApplyDecisionsAbortsOnFailure pins that a failing or unrecognised decision
// aborts the batch with an error naming the change, rather than continuing and
// reporting a partially applied set as complete.
func TestApplyDecisionsAbortsOnFailure(t *testing.T) {
	tests := []struct {
		name     string
		decision Decision
		readOnly bool
		wantSub  string
	}{
		{
			name:     "an accepted change that cannot be written",
			decision: DecisionAccept,
			readOnly: true,
			wantSub:  "applying",
		},
		{
			name:     "an unrecognised decision fails safe",
			decision: Decision(99),
			wantSub:  "unknown decision",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeRepoFile(t, root, "out.yaml", "drifted\n")
			if tt.readOnly {
				if os.Geteuid() == 0 {
					t.Skip("chmod does not constrain uid 0, so this permission-based failure cannot be produced")
				}
				restore := makeTreeReadOnly(t, root)
				defer restore()
			}
			change := SuggestedChange{
				Path:     "out.yaml",
				State:    DriftModified,
				Expected: []byte("expected\n"),
				Actual:   []byte("drifted\n"),
			}
			res, err := ApplyDecisions(root, []SuggestedChange{change}, []Decision{tt.decision})
			if err == nil {
				t.Fatal("want an error, got nil")
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("error %q does not mention %q", err, tt.wantSub)
			}
			if len(res.Applied) != 0 {
				t.Errorf("got %d applied paths on failure, want 0", len(res.Applied))
			}
		})
	}
}

// TestPlanAcceptedIsANoOpForNonActionableStates enumerates every DriftState so
// the ones that must never write are pinned explicitly and the fail-safe default
// is proven, rather than being an unobserved branch. Accepting an up-to-date, a
// user-owned or a user-authored scaffold-seed file would overwrite content the
// user asked golem not to manage.
func TestPlanAcceptedIsANoOpForNonActionableStates(t *testing.T) {
	tests := []struct {
		name    string
		state   DriftState
		wantErr bool
	}{
		{name: "up to date", state: DriftUpToDate},
		{name: "user owned", state: DriftOwned},
		{name: "user-authored scaffold seed", state: DriftSeeded},
		{name: "unrecognised state fails safe", state: DriftState(99), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			const rel = "out.yaml"
			writeRepoFile(t, root, rel, "on disk\n")

			pw, err := planAccepted(root, SuggestedChange{
				Path:     rel,
				State:    tt.state,
				Expected: []byte("expected\n"),
			}, false)
			if tt.wantErr {
				if err == nil {
					t.Fatal("want an error for an unrecognised drift state, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("planAccepted: %v", err)
			}
			if pw.write {
				t.Errorf("state %v planned a write; it must plan none", tt.state)
			}
			if err := pw.apply(); err != nil {
				t.Fatalf("apply: %v", err)
			}
			if got := readRepoFile(t, root, rel); got != "on disk\n" {
				t.Errorf("file was modified for state %v: got %q", tt.state, got)
			}
		})
	}
}

// TestReviewAndApplySuggestedPropagatesRunnerError pins that a TUI failure is
// surfaced rather than being read as "the user declined everything", which would
// quietly drop the review.
func TestReviewAndApplySuggestedPropagatesRunnerError(t *testing.T) {
	want := errors.New("terminal exploded")
	swapUpdateSeam(t, &reviewRunner, func([]SuggestedChange) ([]Decision, bool, error) {
		return nil, false, want
	})
	res, err := ReviewAndApplySuggested(t.TempDir(),
		[]SuggestedChange{{Path: "out.yaml", State: DriftMissing, Expected: []byte("x\n")}},
		ReviewOptions{IsTTY: true})
	if !errors.Is(err, want) {
		t.Fatalf("ReviewAndApplySuggested error = %v, want %v", err, want)
	}
	if len(res.Accepted)+len(res.Declined)+len(res.Applied) != 0 {
		t.Errorf("want an empty result on runner failure, got %+v", res)
	}
}

// TestResolveOutDefaultsToStdout pins the nil-writer default. It is the one line
// standing between a nil ReviewOptions.Out and a nil-pointer write when the
// non-TTY nag runs, which is the path every CI run takes.
func TestResolveOutDefaultsToStdout(t *testing.T) {
	if got := resolveOut(nil); got != os.Stdout {
		t.Errorf("resolveOut(nil) = %v, want os.Stdout", got)
	}
	var buf bytes.Buffer
	if got := resolveOut(&buf); got != &buf {
		t.Errorf("resolveOut(&buf) did not return the supplied writer")
	}
}

// TestFileDriftDriftedIsExhaustive enumerates every DriftState against the
// predicate that decides whether an artifact is acted on at all, including the
// fail-safe default. Reporting an unrecognised state as drifted would invite a
// write nobody classified.
func TestFileDriftDriftedIsExhaustive(t *testing.T) {
	tests := []struct {
		state DriftState
		want  bool
	}{
		{state: DriftMissing, want: true},
		{state: DriftModified, want: true},
		{state: DriftUpToDate},
		{state: DriftOwned},
		{state: DriftState(99)},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%v", tt.state), func(t *testing.T) {
			if got := (FileDrift{State: tt.state}).Drifted(); got != tt.want {
				t.Errorf("Drifted() = %v for state %v, want %v", got, tt.state, tt.want)
			}
		})
	}
}

// TestBackupUnmarkedWorkflowsRefusesToClobber pins that the backup refuses to
// run when a previous backup is still present. Merging into it would mix two
// generations of workflows in one directory, and the user would have no way to
// tell which run produced which file.
func TestBackupUnmarkedWorkflowsRefusesToClobber(t *testing.T) {
	root := t.TempDir()
	writeRepoFile(t, root, ghWorkflowsDir+"/ci.yaml", "name: ci\n")
	writeRepoFile(t, root, ghWorkflowsBackupDir+"/ci.yaml", "name: older\n")

	n, err := BackupUnmarkedWorkflows(root)
	if err == nil {
		t.Fatal("want an error when the backup directory already exists, got nil")
	}
	if n != 0 {
		t.Errorf("got %d backed up files, want 0", n)
	}
	if !strings.Contains(err.Error(), ghWorkflowsBackupDir) {
		t.Errorf("error %q does not name the backup directory", err)
	}
	if got := readRepoFile(t, root, ghWorkflowsDir+"/ci.yaml"); got != "name: ci\n" {
		t.Errorf("the workflow was moved despite the error: got %q", got)
	}
	if got := readRepoFile(t, root, ghWorkflowsBackupDir+"/ci.yaml"); got != "name: older\n" {
		t.Errorf("the existing backup was overwritten: got %q", got)
	}
}

// TestAddKeepMarkerReportsFailures pins that a file golem cannot read or write
// yields an error rather than a false "added" verdict, which would tell the user
// their file is protected when it is not.
func TestAddKeepMarkerReportsFailures(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, path string)
		wantSub string
	}{
		{
			// A directory at the path cannot be read (EISDIR) by any uid,
			// unlike a mode-0000 file, which root reads anyway.
			name: "unreadable file",
			setup: func(t *testing.T, path string) {
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
			},
			wantSub: "reading",
		},
		{
			// Reading must succeed and only the write fail, so no path trick
			// applies and the permission bit is the only lever.
			name: "read-only file",
			setup: func(t *testing.T, path string) {
				if os.Geteuid() == 0 {
					t.Skip("chmod does not constrain uid 0, so this permission-based failure cannot be produced")
				}
				if err := os.WriteFile(path, []byte("name: ci\n"), 0o644); err != nil {
					t.Fatalf("write: %v", err)
				}
				if err := os.Chmod(path, 0o444); err != nil {
					t.Fatalf("chmod: %v", err)
				}
				t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
			},
			wantSub: "writing",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "ci.yaml")
			tt.setup(t, path)

			added, err := AddKeepMarker(path)
			if err == nil {
				t.Fatal("want an error, got nil")
			}
			if added {
				t.Error("AddKeepMarker reported the marker as added despite failing")
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("error %q does not mention %q", err, tt.wantSub)
			}
		})
	}
}

// TestListContainerDirsIgnoresARootDockerfile pins that a Dockerfile sitting
// directly in the containers root does not register as a nested container. It
// has no directory name to contribute, so accepting it would emit a container
// whose name is "." and generate a broken build task.
func TestListContainerDirsIgnoresARootDockerfile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatalf("write root Dockerfile: %v", err)
	}
	nested := filepath.Join(root, "svc", "api")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(nested, "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatalf("write nested Dockerfile: %v", err)
	}

	got := listContainerDirs(root)
	want := map[string]bool{"svc": true, "svc/api": true}
	for _, g := range got {
		if !want[g] {
			t.Errorf("unexpected container dir %q in %v", g, got)
		}
		delete(want, g)
	}
	for missing := range want {
		t.Errorf("missing container dir %q in %v", missing, got)
	}
}
