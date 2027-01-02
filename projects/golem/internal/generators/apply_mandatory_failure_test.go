package generators

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This file covers the failure and fail-safe branches of the mandatory-apply
// path. They matter more than their statement count suggests: ApplyMandatory
// force-writes a user's files without prompting, so every branch that decides
// "do not write" is a guard against unrequested modification, and every error
// return is what stops a partial apply being reported as a success.

// unreadableRepo builds a repo whose single artifact exists but cannot be read,
// which is how a permission problem reaches the plan walkers. classifyFile
// distinguishes "not found" (drift: missing) from any other read error, and only
// the latter aborts the walk.
func unreadableRepo(t *testing.T, rel string) (root string, plan []RenderedFile) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("chmod does not constrain uid 0, so this permission-based failure cannot be produced")
	}
	root = t.TempDir()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte("on disk\n"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	return root, []RenderedFile{{Path: rel, Content: []byte("expected\n"), Kind: "workflow", Mode: WriteModeOverwriteGuarded}}
}

// TestPlanWalkersAbortOnUnreadableFile pins that an unexpected read error stops
// the walk and surfaces, rather than being folded into "missing" and silently
// overwriting a file the process could not inspect.
func TestPlanWalkersAbortOnUnreadableFile(t *testing.T) {
	tests := []struct {
		name string
		run  func(root string, plan []RenderedFile) error
	}{
		{
			name: "applyMandatoryPlan",
			run: func(root string, plan []RenderedFile) error {
				_, err := applyMandatoryPlan(root, plan, applyTestManifest())
				return err
			},
		},
		{
			name: "migrateFileMarkers",
			run: func(root string, plan []RenderedFile) error {
				// A section-bearing render, so migration gets as far as reading.
				plan[0].Content = []byte(blockDoc("set-version", "v1", "body\n"))
				return migrateFileMarkers(root, plan[0], &MigrationResult{})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, plan := unreadableRepo(t, ".github/workflows/ci.yaml")
			err := tt.run(root, plan)
			if err == nil {
				t.Fatal("want an error for an unreadable artifact, got nil")
			}
			if !errors.Is(err, os.ErrPermission) {
				t.Errorf("want a permission error, got %v", err)
			}
		})
	}
}

// TestApplyMandatoryPlanReportsWriteFailure pins that a write failure aborts
// with an error naming the artifact. Reporting a file as Applied when the write
// failed would tell the user their repo was reconciled when it was not.
func TestApplyMandatoryPlanReportsWriteFailure(t *testing.T) {
	// The artifact must be read before it is written, so the write failure can
	// only come from the read-only tree, which does not bind uid 0.
	if os.Geteuid() == 0 {
		t.Skip("chmod does not constrain uid 0, so this permission-based failure cannot be produced")
	}
	tests := []struct {
		name    string
		path    string
		kind    string
		content string
		onDisk  string
	}{
		{
			name:    "whole file",
			path:    ".github/workflows/ci.yaml",
			kind:    "workflow",
			content: "expected\n",
			onDisk:  predecessorMarked + "drifted\n",
		},
		{
			name:    "managed sections",
			path:    ".github/workflows/sections.yaml",
			kind:    "workflow",
			content: blockDoc("set-version", "v2", "new\n"),
			onDisk:  blockDoc("set-version", "v1", "old\n"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeRepoFile(t, root, tt.path, tt.onDisk)
			restore := makeTreeReadOnly(t, root)
			defer restore()

			plan := []RenderedFile{{Path: tt.path, Content: []byte(tt.content), Kind: tt.kind, Mode: WriteModeOverwriteGuarded}}
			res, err := applyMandatoryPlan(root, plan, applyTestManifest())
			if err == nil {
				t.Fatal("want an error when the artifact cannot be written, got nil")
			}
			if res != nil {
				t.Errorf("want a nil result on failure, got %+v", res)
			}
			if !strings.Contains(err.Error(), tt.path) {
				t.Errorf("error %q does not name the artifact %q", err, tt.path)
			}
		})
	}
}

// TestApplyMandatoryWholeFileOnlyForcesMandatory pins the severity gate on the
// whole-file path, including the fail-safe: a severity outside the enum must be
// treated as "not mandatory" and leave the file alone. Defaulting the other way
// would turn an unrecognised classification into a silent overwrite.
func TestApplyMandatoryWholeFileOnlyForcesMandatory(t *testing.T) {
	tests := []struct {
		name      string
		severity  Severity
		wantWrite bool
	}{
		{name: "mandatory forces the write", severity: SeverityMandatory, wantWrite: true},
		{name: "suggested is left for review", severity: SeveritySuggested},
		{name: "an unrecognised severity fails safe", severity: Severity(99)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			const path = ".github/workflows/ci.yaml"
			writeRepoFile(t, root, path, "drifted\n")

			manifest := &Manifest{Schema: severityManifestSchema, DefaultSeverity: tt.severity}
			rf := RenderedFile{Path: path, Content: []byte("expected\n"), Kind: "workflow", Mode: WriteModeOverwriteGuarded}
			fd := FileDrift{Path: path, Expected: rf.Content, Actual: []byte("drifted\n"), State: DriftModified}
			res := &ApplyResult{}
			if err := applyMandatoryWholeFile(root, rf, fd, manifest, res); err != nil {
				t.Fatalf("applyMandatoryWholeFile: %v", err)
			}

			got := readRepoFile(t, root, path)
			if tt.wantWrite {
				if got != "expected\n" {
					t.Errorf("file was not forced: got %q", got)
				}
				if len(res.Applied) != 1 {
					t.Errorf("got %d applied entries, want 1", len(res.Applied))
				}
				return
			}
			if got != "drifted\n" {
				t.Errorf("file was modified for a non-mandatory severity: got %q", got)
			}
			if len(res.Applied) != 0 {
				t.Errorf("got %d applied entries, want 0", len(res.Applied))
			}
		})
	}
}

// TestApplyMandatorySectionsLeavesTheFileAloneWhenNothingApplies pins that a
// file whose only drifting section is non-mandatory is not rewritten at all —
// not even byte-identically. Rewriting it would churn the mtime and, in the
// section path, risk a re-render of user-owned regions for no benefit.
func TestApplyMandatorySectionsLeavesTheFileAloneWhenNothingApplies(t *testing.T) {
	root := t.TempDir()
	const path = ".gitignore"
	onDisk := blockDoc("ci.yaml", "v1", "old\n")
	writeRepoFile(t, root, path, onDisk)

	rf := RenderedFile{Path: path, Content: []byte(blockDoc("ci.yaml", "v2", "new\n")), Kind: KindGitignore, Mode: WriteModeMerge}
	fd, err := classifyFile(root, expectedFileFor(rf))
	if err != nil {
		t.Fatalf("classifyFile: %v", err)
	}
	if fd.State != DriftModified {
		t.Fatalf("fixture is not drifted: state %v", fd.State)
	}

	res := &ApplyResult{}
	// "ci.yaml" is classified suggested by the shared test manifest.
	if err := applyMandatorySections(root, rf, fd, applyTestManifest(), res); err != nil {
		t.Fatalf("applyMandatorySections: %v", err)
	}
	if got := readRepoFile(t, root, path); got != onDisk {
		t.Errorf("file was rewritten for a suggested-only change:\n got %q\nwant %q", got, onDisk)
	}
	if len(res.Applied) != 0 {
		t.Errorf("got %d applied entries, want 0", len(res.Applied))
	}
}

// TestApplyMandatorySectionSelects covers the per-section decision in isolation,
// enumerating every SectionDriftKind so the fail-safe default is pinned rather
// than incidental. Returning a name here is what causes a force-write, so every
// case that must not write has to return "".
func TestApplyMandatorySectionSelects(t *testing.T) {
	const name = "set-version"
	expected := map[string]ManagedSection{
		name: {Name: name, Version: "v2", Content: "new\n"},
	}
	tests := []struct {
		name     string
		drift    SectionDrift
		section  string
		wantName string
	}{
		{
			name:     "a modified mandatory section is applied",
			drift:    SectionDrift{Name: name, Kind: SectionModified},
			section:  name,
			wantName: name,
		},
		{
			name:    "an up-to-date section is never applied",
			drift:   SectionDrift{Name: name, Kind: SectionUpToDate},
			section: name,
		},
		{
			name:    "a removed section is not force-deleted",
			drift:   SectionDrift{Name: name, Kind: SectionRemoved},
			section: name,
		},
		{
			name:    "an unrecognised drift kind fails safe",
			drift:   SectionDrift{Name: name, Kind: SectionDriftKind(99)},
			section: name,
		},
		{
			name:    "a suggested section is left for review",
			drift:   SectionDrift{Name: "ci.yaml", Kind: SectionModified},
			section: "ci.yaml",
		},
		{
			name:    "a section absent from the document cannot be applied",
			drift:   SectionDrift{Name: name, Kind: SectionAdded},
			section: "something-else",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := ParseSectionDocument(blockDoc(tt.section, "v1", "old\n"), MarkerStyleHash)
			exp := expected
			if tt.drift.Name != name {
				exp = map[string]ManagedSection{tt.drift.Name: {Name: tt.drift.Name, Version: "v2", Content: "new\n"}}
			}
			got := applyMandatorySection(doc, tt.drift, exp, map[string]string{}, applyTestManifest())
			if got != tt.wantName {
				t.Errorf("applyMandatorySection = %q, want %q", got, tt.wantName)
			}
		})
	}
}
