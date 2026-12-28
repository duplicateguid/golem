package generators

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// updateClassifierManifest builds a manifest that marks the "set-version"
// section and the "workflow" kind mandatory, the "ci.yaml" section suggested,
// and everything else suggested by default. Changes carry no Since, so they
// always apply regardless of the on-disk marker version.
func updateClassifierManifest() *Manifest {
	return &Manifest{
		Schema:          severityManifestSchema,
		DefaultSeverity: SeveritySuggested,
		Changes: []Change{
			{ID: "mand-section", Severity: SeverityMandatory, Sections: []string{"set-version"}},
			{ID: "mand-kind", Severity: SeverityMandatory, Kinds: []string{"workflow"}},
			{ID: "sugg-section", Severity: SeveritySuggested, Sections: []string{"ci.yaml"}},
		},
	}
}

// TestFileSeverity drives the mandatory-vs-suggested classification of a drifted
// file through both the section path and the whole-file/kind path.
func TestFileSeverity(t *testing.T) {
	mandSection := section(t, "set-version", "5", "image: OLD\n")
	suggSection := section(t, "ci.yaml", "5", "timeout-minutes: 99\n")

	cases := []struct {
		name     string
		fd       FileDrift
		pathKind map[string]string
		want     Severity
	}{
		{
			name: "section file with a mandatory drift is mandatory",
			fd: FileDrift{
				Path:     "taskfile.yml",
				State:    DriftModified,
				Actual:   []byte(mandSection + suggSection),
				Sections: []SectionDrift{{Name: "set-version", Kind: SectionModified}},
			},
			want: SeverityMandatory,
		},
		{
			name: "section file with only suggested drift is suggested",
			fd: FileDrift{
				Path:     "taskfile.yml",
				State:    DriftModified,
				Actual:   []byte(mandSection + suggSection),
				Sections: []SectionDrift{{Name: "ci.yaml", Kind: SectionModified}},
			},
			want: SeveritySuggested,
		},
		{
			name: "section file with no drifting section is suggested (default)",
			fd: FileDrift{
				Path:     "taskfile.yml",
				State:    DriftModified,
				Actual:   []byte(mandSection),
				Sections: []SectionDrift{{Name: "set-version", Kind: SectionUpToDate}},
			},
			want: SeveritySuggested,
		},
		{
			name:     "whole-file mandatory kind is mandatory",
			fd:       FileDrift{Path: ".github/workflows/ci.yaml", State: DriftModified},
			pathKind: map[string]string{".github/workflows/ci.yaml": "workflow"},
			want:     SeverityMandatory,
		},
		{
			name:     "whole-file unclassified kind is suggested (default)",
			fd:       FileDrift{Path: "docs/x.md", State: DriftModified},
			pathKind: map[string]string{"docs/x.md": "docs"},
			want:     SeveritySuggested,
		},
		{
			name:     "whole-file missing artifact classified by kind",
			fd:       FileDrift{Path: ".github/workflows/rel.yaml", State: DriftMissing},
			pathKind: map[string]string{".github/workflows/rel.yaml": "workflow"},
			want:     SeverityMandatory,
		},
	}

	manifest := updateClassifierManifest()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := fileSeverity(tc.fd, tc.pathKind, manifest)
			if got != tc.want {
				t.Errorf("fileSeverity = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestManifestSuggestedClassifier proves the classifier surfaces suggested drift
// and hides mandatory drift (already forced by ApplyMandatory).
func TestManifestSuggestedClassifier(t *testing.T) {
	manifest := updateClassifierManifest()
	pathKind := map[string]string{".github/workflows/ci.yaml": "workflow", "docs/x.md": "docs"}
	classify := manifestSuggestedClassifier(pathKind, manifest)

	mandatory := FileDrift{Path: ".github/workflows/ci.yaml", State: DriftModified}
	if suggested, _ := classify(mandatory); suggested {
		t.Error("mandatory whole-file drift should not be surfaced as suggested")
	}

	suggested := FileDrift{Path: "docs/x.md", State: DriftModified}
	if ok, _ := classify(suggested); !ok {
		t.Error("suggested whole-file drift should be surfaced")
	}
}

// TestDriftedPaths checks the drifted-path projection preserves report order and
// skips non-drift states.
func TestDriftedPaths(t *testing.T) {
	report := &DriftReport{Files: []FileDrift{
		{Path: "a", State: DriftUpToDate},
		{Path: "b", State: DriftMissing},
		{Path: "c", State: DriftOwned},
		{Path: "d", State: DriftModified},
	}}
	got := driftedPaths(report)
	want := []string{"b", "d"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("driftedPaths = %v, want %v", got, want)
	}
}

// swapUpdateSeam replaces a package-level seam for the duration of a test.
func swapUpdateSeam[T any](t *testing.T, target *T, val T) {
	t.Helper()
	orig := *target
	*target = val
	t.Cleanup(func() { *target = orig })
}

// TestUpdateWorkspaceFlow drives the orchestration matrix deterministically via
// the render-backed seams, while letting the real suggested-review engine write
// under t.TempDir(). It covers CI report-only, local mandatory-applied,
// suggested-accepted, --yes, and the non-TTY nag.
func TestUpdateWorkspaceFlow(t *testing.T) {
	const suggestedPath = "docs/x.md"
	suggestedFile := FileDrift{
		Path:     suggestedPath,
		State:    DriftModified,
		Expected: []byte("new content\n"),
		Actual:   []byte("old content\n"),
	}
	driftReport := func() (*DriftReport, error) {
		return &DriftReport{Files: []FileDrift{suggestedFile}}, nil
	}

	cases := []struct {
		name             string
		opts             UpdateWorkspaceOptions
		mandatoryChanged bool
		tuiAccept        bool
		wantReportOnly   bool
		wantMandatory    bool
		wantWritten      bool
		wantAccepted     int
		wantDeclined     int
		wantNag          bool
	}{
		{
			name:           "CI is report-only and writes nothing",
			opts:           UpdateWorkspaceOptions{IsCI: true},
			wantReportOnly: true,
		},
		{
			name:             "local applies mandatory and reviews suggested",
			opts:             UpdateWorkspaceOptions{IsTTY: true},
			mandatoryChanged: true,
			tuiAccept:        true,
			wantMandatory:    true,
			wantWritten:      true,
			wantAccepted:     1,
		},
		{
			name:         "assume-yes accepts every suggested change",
			opts:         UpdateWorkspaceOptions{AssumeYes: true},
			wantWritten:  true,
			wantAccepted: 1,
		},
		{
			name:         "non-TTY nags and writes nothing",
			opts:         UpdateWorkspaceOptions{IsTTY: false},
			wantDeclined: 1,
			wantNag:      true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			var buf bytes.Buffer
			tc.opts.Out = &buf

			swapUpdateSeam(t, &updateMigrateMarkersFn, func(string, string) (*MigrationResult, error) {
				return &MigrationResult{}, nil
			})
			swapUpdateSeam(t, &updateDetectDriftFn, func(string, string) (*DriftReport, error) {
				return driftReport()
			})
			swapUpdateSeam(t, &updateApplyMandatoryFn, func(string, string) (*ApplyResult, error) {
				if tc.mandatoryChanged {
					return &ApplyResult{Applied: []AppliedFile{{Path: "taskfile.yml", WholeFile: true}}}, nil
				}
				return &ApplyResult{}, nil
			})
			swapUpdateSeam(t, &updateClassifierFn, func(string, string) (SuggestedClassifier, error) {
				return SuggestedAll, nil
			})
			swapUpdateSeam(t, &reviewRunner, func(changes []SuggestedChange) ([]Decision, bool, error) {
				if tc.tuiAccept {
					return acceptAll(len(changes)), false, nil
				}
				return acceptAll(len(changes)), true, nil // aborted
			})

			res, err := UpdateWorkspace(root, "5.0.0", tc.opts)
			if err != nil {
				t.Fatalf("UpdateWorkspace: %v", err)
			}

			if res.ReportOnly != tc.wantReportOnly {
				t.Errorf("ReportOnly = %v, want %v", res.ReportOnly, tc.wantReportOnly)
			}
			if res.MandatoryApplied != tc.wantMandatory {
				t.Errorf("MandatoryApplied = %v, want %v", res.MandatoryApplied, tc.wantMandatory)
			}
			if got := len(res.Review.Accepted); got != tc.wantAccepted {
				t.Errorf("accepted = %d, want %d", got, tc.wantAccepted)
			}
			if got := len(res.Review.Declined); got != tc.wantDeclined {
				t.Errorf("declined = %d, want %d", got, tc.wantDeclined)
			}

			written := fileExists(t, filepath.Join(root, suggestedPath))
			if written != tc.wantWritten {
				t.Errorf("file written = %v, want %v", written, tc.wantWritten)
			}
			if tc.wantWritten {
				got := readRepoFile(t, root, suggestedPath)
				if got != "new content\n" {
					t.Errorf("written content = %q, want %q", got, "new content\n")
				}
			}
			if gotNag := strings.Contains(buf.String(), suggestedPath); gotNag != tc.wantNag {
				t.Errorf("nag printed = %v, want %v (out=%q)", gotNag, tc.wantNag, buf.String())
			}
		})
	}
}

// TestUpdateWorkspaceCIReportOnly runs the real detection path on a fresh repo in
// CI mode and proves it reports drift while writing nothing.
func TestUpdateWorkspaceCIReportOnly(t *testing.T) {
	root, _ := buildDetectedRepo(t)
	before := snapshotTree(t, root)

	res, err := UpdateWorkspace(root, "5.0.0", UpdateWorkspaceOptions{IsCI: true})
	if err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}
	if !res.ReportOnly {
		t.Error("expected ReportOnly in CI")
	}
	if !res.HasDrift || res.DriftCount == 0 {
		t.Errorf("expected drift on a freshly detected repo, got HasDrift=%v count=%d", res.HasDrift, res.DriftCount)
	}
	assertSnapshotsEqual(t, before, snapshotTree(t, root))
}

// TestUpdateWorkspaceReportsOnlyMissingFilesItWrites proves a workflow that does
// not exist, which this command never creates, is not reported as out of date,
// while a missing file it does write still is.
func TestUpdateWorkspaceReportsOnlyMissingFilesItWrites(t *testing.T) {
	const (
		written  = ".gitignore"
		workflow = ".github/workflows/documentation.yaml"
	)
	root, _ := generatedWorkspace(t)
	for _, rel := range []string{written, workflow} {
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			t.Fatalf("remove %s: %v", rel, err)
		}
	}

	res, err := UpdateWorkspace(root, "5.0.0", UpdateWorkspaceOptions{IsCI: true})
	if err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}
	if !slices.Contains(res.DriftedPaths, written) || slices.Contains(res.DriftedPaths, workflow) {
		t.Errorf("DriftedPaths = %v, want %s and not %s", res.DriftedPaths, written, workflow)
	}
	if res.DriftCount != len(res.DriftedPaths) {
		t.Errorf("DriftCount = %d for %v", res.DriftCount, res.DriftedPaths)
	}

	res, err = UpdateWorkspace(root, "5.0.0", UpdateWorkspaceOptions{AssumeYes: true})
	if err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}
	if slices.Contains(res.DriftedPaths, workflow) || fileExists(t, filepath.Join(root, filepath.FromSlash(workflow))) {
		t.Errorf("%s reported or written: %v", workflow, res.DriftedPaths)
	}
	if !fileExists(t, filepath.Join(root, written)) {
		t.Errorf("%s was not written", written)
	}
}

func TestUpdateWorkspaceNotesMiseConfigOfNewDocsSite(t *testing.T) {
	cases := []struct {
		name   string
		config string
		yes    bool
		want   bool
	}{
		{name: "site created beside own config", config: ".mise.toml", yes: true, want: true},
		{name: "site declined", config: ".mise.toml"},
		{name: "site created with golem's mise.toml", yes: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, _ := generatedWorkspace(t)
			for _, rel := range []string{docsDirName, miseTomlFile} {
				if err := os.RemoveAll(filepath.Join(root, rel)); err != nil {
					t.Fatalf("remove %s: %v", rel, err)
				}
			}
			if tc.config != "" {
				writeRepoFile(t, root, tc.config, "[tools]\n")
			}

			var out bytes.Buffer
			if _, err := UpdateWorkspace(root, "5.0.0", UpdateWorkspaceOptions{AssumeYes: tc.yes, Out: &out}); err != nil {
				t.Fatalf("UpdateWorkspace: %v", err)
			}

			created := fileExists(t, filepath.Join(root, docsDirName, hugoTomlFile))
			if created != tc.yes {
				t.Fatalf("docs site created = %v, want %v\n%s", created, tc.yes, out.String())
			}
			note := tc.config + " already exists"
			if got := tc.config != "" && strings.Contains(out.String(), note); got != tc.want {
				t.Errorf("has mise note = %v, want %v\n%s", got, tc.want, out.String())
			}
			if tc.config == "" && strings.Contains(out.String(), "already exists, so golem") {
				t.Errorf("unexpected mise note:\n%s", out.String())
			}
		})
	}
}

// TestMissingWorkflowsAreNotSuggested pins what withoutUnwritten relies on: the
// severity manifest classes workflows as mandatory, so a missing one is neither
// offered nor written.
func TestMissingWorkflowsAreNotSuggested(t *testing.T) {
	root, _ := generatedWorkspace(t)
	classify, err := manifestClassifierFor(root, "5.0.0")
	if err != nil {
		t.Fatalf("manifestClassifierFor: %v", err)
	}
	for _, path := range []string{CIWorkflowPath, DocsWorkflowPath} {
		if suggested, _ := classify(FileDrift{Path: path, State: DriftMissing}); suggested {
			t.Errorf("a missing %s is suggested; `update workspace` would write it", path)
		}
	}
}

// TestUpdateWorkspaceMissingFileClassifierError propagates a classifier failure
// met while deciding which missing files to report.
func TestUpdateWorkspaceMissingFileClassifierError(t *testing.T) {
	swapUpdateSeam(t, &updateDetectDriftFn, func(string, string) (*DriftReport, error) {
		return &DriftReport{Files: []FileDrift{{Path: "gone", State: DriftMissing}}}, nil
	})
	swapUpdateSeam(t, &updateClassifierFn, func(string, string) (SuggestedClassifier, error) {
		return nil, errors.New("boom")
	})
	if _, err := UpdateWorkspace(t.TempDir(), "5.0.0", UpdateWorkspaceOptions{IsCI: true}); err == nil {
		t.Fatal("expected the classifier failure")
	}
}

// TestUpdateWorkspaceDetectError propagates a detection failure without applying
// anything.
func TestUpdateWorkspaceDetectError(t *testing.T) {
	swapUpdateSeam(t, &updateMigrateMarkersFn, func(string, string) (*MigrationResult, error) {
		return &MigrationResult{}, nil
	})
	swapUpdateSeam(t, &updateDetectDriftFn, func(string, string) (*DriftReport, error) {
		return nil, errors.New("boom")
	})
	_, err := UpdateWorkspace(t.TempDir(), "5.0.0", UpdateWorkspaceOptions{})
	if err == nil {
		t.Fatal("expected error from detect failure")
	}
}

// TestUpdateWorkspaceMigratesBeforeDetect proves the pre-marker migration runs
// locally (its section count is surfaced) and is skipped in CI report-only mode.
func TestUpdateWorkspaceMigratesBeforeDetect(t *testing.T) {
	migration := &MigrationResult{Migrated: []MigratedFile{
		{Path: "taskfile.yml", Sections: []string{"build-projects", "clean-projects"}},
	}}
	cases := []struct {
		name         string
		opts         UpdateWorkspaceOptions
		wantRan      bool
		wantMigrated int
	}{
		{name: "local runs migration", opts: UpdateWorkspaceOptions{AssumeYes: true}, wantRan: true, wantMigrated: 2},
		{name: "CI skips migration", opts: UpdateWorkspaceOptions{IsCI: true}, wantRan: false, wantMigrated: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ran := false
			swapUpdateSeam(t, &updateMigrateMarkersFn, func(string, string) (*MigrationResult, error) {
				ran = true
				return migration, nil
			})
			swapUpdateSeam(t, &updateDetectDriftFn, func(string, string) (*DriftReport, error) {
				return &DriftReport{}, nil
			})
			swapUpdateSeam(t, &updateApplyMandatoryFn, func(string, string) (*ApplyResult, error) {
				return &ApplyResult{}, nil
			})
			swapUpdateSeam(t, &updateClassifierFn, func(string, string) (SuggestedClassifier, error) {
				return SuggestedAll, nil
			})

			res, err := UpdateWorkspace(t.TempDir(), "5.0.0", tc.opts)
			if err != nil {
				t.Fatalf("UpdateWorkspace: %v", err)
			}
			if ran != tc.wantRan {
				t.Errorf("migration ran = %v, want %v", ran, tc.wantRan)
			}
			if res.MarkersMigrated != tc.wantMigrated {
				t.Errorf("MarkersMigrated = %d, want %d", res.MarkersMigrated, tc.wantMigrated)
			}
		})
	}
}

// TestUpdateWorkspaceMigrateError propagates a migration failure without running
// detection.
func TestUpdateWorkspaceMigrateError(t *testing.T) {
	detected := false
	swapUpdateSeam(t, &updateMigrateMarkersFn, func(string, string) (*MigrationResult, error) {
		return nil, errors.New("migrate boom")
	})
	swapUpdateSeam(t, &updateDetectDriftFn, func(string, string) (*DriftReport, error) {
		detected = true
		return &DriftReport{}, nil
	})
	if _, err := UpdateWorkspace(t.TempDir(), "5.0.0", UpdateWorkspaceOptions{}); err == nil {
		t.Fatal("expected error from migration failure")
	}
	if detected {
		t.Error("detection must not run after a migration failure")
	}
}

// fileExists reports whether path is a regular file.
func fileExists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err == nil {
		return true
	}
	if os.IsNotExist(err) {
		return false
	}
	t.Fatalf("stat %s: %v", path, err)
	return false
}
