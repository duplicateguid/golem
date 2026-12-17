package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// thinRunnerImageCIWorkflow is a schema-2 thin ci.yaml, the shape that called
// the old shared workflows with runner-image-tag.
func thinRunnerImageCIWorkflow() string {
	return CISchemaMarkerLine(CISchemaThinRunnerImage) + `
name: ci (golem)
jobs:
  ci:
    uses: duplicateguid/orion-workflows/.github/workflows/golem-ci.yaml@4-latest
    with:
      runner-image-tag: 1-latest
`
}

// fatCIWorkflow is a minimal fat orchestrator ci.yaml body: it composes two
// orion golem-*.yaml leaf workflows (not the thin meta). schemaLine, when
// non-empty, is prepended as the first line so tests can stamp a ci-schema.
func fatCIWorkflow(schemaLine string) string {
	body := `name: ci (golem)
on:
  push:
jobs:
  build:
    uses: duplicateguid/orion-workflows/.github/workflows/golem-build-projects.yaml@v1
  release:
    uses: duplicateguid/orion-workflows/.github/workflows/golem-publish-release.yaml@v1
`
	if schemaLine == "" {
		return body
	}
	return schemaLine + "\n" + body
}

// stampedFatCIWorkflow is fatCIWorkflow stamped with the fat schema, the shape
// the recognizer offers to migrate.
func stampedFatCIWorkflow() string {
	return fatCIWorkflow(CISchemaMarkerLine(CISchemaFat))
}

// localCallsCIWorkflow is a stamped fat ci.yaml that calls repo-local build
// workflows, which the thin template no longer runs.
func localCallsCIWorkflow() string {
	return CISchemaMarkerLine(CISchemaFat) + `
name: ci (golem)
jobs:
  build_projects:
    uses: ./.github/workflows/build_projects.yaml
  build_helm:
    uses: ./.github/workflows/build_helm.yaml
`
}

func TestIsLegacyCIWorkflow(t *testing.T) {
	tests := []struct {
		name    string
		schema  int
		content string
		want    bool
	}{
		{"schema-1 fat is legacy", CISchemaFat, fatCIWorkflow(""), true},
		{"schema-2 thin is moved in place, not replaced", CISchemaThinRunnerImage, thinRunnerImageCIWorkflow(), false},
		{"schema-3 thin is not legacy", CISchemaThin, "name: ci\n", false},
		{"unstamped fat file is the user's", CISchemaLegacy, fatCIWorkflow(""), false},
		{"unstamped fat file with a bare keep marker is the user's", CISchemaLegacy, fatCIWorkflow(GolemKeepMarker), false},
		{"unstamped unrelated ci.yaml is not legacy", CISchemaLegacy, "name: ci\non:\n  push:\n", false},
		{"empty content is not legacy", CISchemaLegacy, "", false},
		{"current-schema wins even over fat leaf refs", CurrentCISchema, fatCIWorkflow(""), false},
		{"ejected fat file is not legacy", CISchemaFat, fatCIWorkflow(CIEjectedMarkerLine()), false},
		{"ejected token wins even when unstamped", CISchemaLegacy, fatCIWorkflow(GolemKeepMarker + " " + CIEjectedToken), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsLegacyCIWorkflow(tt.schema, []byte(tt.content)); got != tt.want {
				t.Errorf("IsLegacyCIWorkflow(%d, %q) = %v, want %v",
					tt.schema, tt.content, got, tt.want)
			}
		})
	}
}

// writeCIWorkflow writes content to root/.github/workflows/ci.yaml.
func writeCIWorkflow(t *testing.T, root, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(CIWorkflowPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write ci.yaml: %v", err)
	}
}

// writeCIWorkflowFile writes a placeholder workflow named name beside ci.yaml.
func writeCIWorkflowFile(t *testing.T, root, name string) {
	t.Helper()
	path := filepath.Join(root, ".github", "workflows", name)
	if err := os.WriteFile(path, []byte("name: "+name+"\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

type ciMigrationCase struct {
	name       string
	write      func(t *testing.T, root string)
	wantOK     bool
	wantErr    bool
	wantReason string
}

// runDetectCIMigrationCases runs each case against a fresh temp repo.
func runDetectCIMigrationCases(t *testing.T, tests []ciMigrationCase) {
	t.Helper()
	thin, err := RenderThinCIWorkflow()
	if err != nil {
		t.Fatalf("RenderThinCIWorkflow: %v", err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			tt.write(t, root)
			change, ok, err := DetectCIMigration(root)
			assertCIMigrationResult(t, tt, thin, change, ok, err)
		})
	}
}

// assertCIMigrationResult checks a DetectCIMigration outcome against tt.
func assertCIMigrationResult(t *testing.T, tt ciMigrationCase, thin string, change SuggestedChange, ok bool, err error) {
	t.Helper()
	if (err != nil) != tt.wantErr {
		t.Fatalf("DetectCIMigration err = %v, wantErr %v", err, tt.wantErr)
	}
	if ok != tt.wantOK {
		t.Fatalf("DetectCIMigration ok = %v, want %v", ok, tt.wantOK)
	}
	if !ok {
		return
	}
	if change.Path != CIWorkflowPath {
		t.Errorf("Path = %q, want %q", change.Path, CIWorkflowPath)
	}
	if change.State != DriftModified {
		t.Errorf("State = %v, want %v", change.State, DriftModified)
	}
	if change.Reason != tt.wantReason {
		t.Errorf("Reason = %q, want %q", change.Reason, tt.wantReason)
	}
	if string(change.Expected) != thin {
		t.Errorf("Expected bytes do not match the thin template render")
	}
	if marker := CISchemaMarkerLine(CurrentCISchema); !strings.Contains(string(change.Expected), marker) {
		t.Errorf("Expected bytes must carry %q", marker)
	}
}

func TestDetectCIMigrationLegacyFat(t *testing.T) {
	tests := []ciMigrationCase{
		{
			name:   "no ci.yaml yields no migration",
			write:  func(*testing.T, string) {},
			wantOK: false,
		},
		{
			name: "schema-1 fat file is offered migration",
			write: func(t *testing.T, root string) {
				writeCIWorkflow(t, root, fatCIWorkflow(CISchemaMarkerLine(CISchemaFat)))
			},
			wantOK:     true,
			wantReason: CIMigrationReason,
		},
		{
			name: "unstamped fat file is left alone",
			write: func(t *testing.T, root string) {
				writeCIWorkflow(t, root, fatCIWorkflow(GolemKeepMarker))
			},
			wantOK: false,
		},
		{
			name: "fat file names the local workflows it orphans",
			write: func(t *testing.T, root string) {
				writeCIWorkflow(t, root, localCallsCIWorkflow())
				writeCIWorkflowFile(t, root, "build_projects.yaml")
				writeCIWorkflowFile(t, root, "build_helm.yaml")
			},
			wantOK: true,
			wantReason: CIMigrationReason + orphanedWorkflowsNote +
				".github/workflows/build_projects.yaml, .github/workflows/build_helm.yaml",
		},
		{
			name: "fat file whose local workflows are gone names none",
			write: func(t *testing.T, root string) {
				writeCIWorkflow(t, root, localCallsCIWorkflow())
			},
			wantOK:     true,
			wantReason: CIMigrationReason,
		},
	}
	runDetectCIMigrationCases(t, tests)
}

func TestDetectCIMigrationUserOwned(t *testing.T) {
	tests := []ciMigrationCase{
		{
			name: "ejected fat file is not offered migration",
			write: func(t *testing.T, root string) {
				writeCIWorkflow(t, root, fatCIWorkflow(CIEjectedMarkerLine()))
			},
			wantOK: false,
		},
		{
			name: "thin file at an older ref is not offered migration",
			write: func(t *testing.T, root string) {
				thin, err := RenderThinCIWorkflow()
				if err != nil {
					t.Fatalf("RenderThinCIWorkflow: %v", err)
				}
				writeCIWorkflow(t, root, strings.Replace(thin, ReusableCIRef, "v0", 1))
			},
			wantOK: false,
		},
		{
			name: "current thin file is not offered migration",
			write: func(t *testing.T, root string) {
				thin, err := RenderThinCIWorkflow()
				if err != nil {
					t.Fatalf("RenderThinCIWorkflow: %v", err)
				}
				writeCIWorkflow(t, root, thin)
			},
			wantOK: false,
		},
	}
	runDetectCIMigrationCases(t, tests)
}

// A thin file holds the user's triggers and inputs, so it is never offered the
// wholesale replacement.
func TestDetectCIMigrationSchema2Thin(t *testing.T) {
	runDetectCIMigrationCases(t, []ciMigrationCase{{
		name: "schema-2 thin file is not offered a replacement",
		write: func(t *testing.T, root string) {
			writeCIWorkflow(t, root, thinRunnerImageCIWorkflow())
		},
	}})
}

// TestDetectCIMigrationUsesDefaultBranch proves the replacement triggers on the
// repository's own default branch, not on the fallback.
func TestDetectCIMigrationUsesDefaultBranch(t *testing.T) {
	root := gitRepoWithOriginHead(t, "master")
	writeCIWorkflow(t, root, stampedFatCIWorkflow())

	change, ok, err := DetectCIMigration(root)
	if err != nil || !ok {
		t.Fatalf("DetectCIMigration = (ok=%v, err=%v), want an offer", ok, err)
	}
	assertContains(t, string(change.Expected), "      - master\n")
}

// seamOutMigrationNoise stubs the non-migration phases so an end-to-end
// UpdateWorkspace run exercises only the real fat→thin CI migration recognizer
// (updateDetectCIMigrationFn is left REAL, reading root).
func seamOutMigrationNoise(t *testing.T) {
	t.Helper()
	swapUpdateSeam(t, &updateMigrateMarkersFn, func(string, string) (*MigrationResult, error) {
		return &MigrationResult{}, nil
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
}

// TestUpdateWorkspaceCIMigrationAccept proves that accepting the fat→thin CI
// migration through the real orchestration writes the thin ci.yaml (stamped
// with the current schema) over the fat keep-marked file.
func TestUpdateWorkspaceCIMigrationAccept(t *testing.T) {
	thin, err := RenderThinCIWorkflow()
	if err != nil {
		t.Fatalf("RenderThinCIWorkflow: %v", err)
	}
	root := t.TempDir()
	writeCIWorkflow(t, root, stampedFatCIWorkflow())
	seamOutMigrationNoise(t)
	swapUpdateSeam(t, &reviewRunner, func(changes []SuggestedChange) ([]Decision, bool, error) {
		return acceptAll(len(changes)), false, nil
	})

	res, err := UpdateWorkspace(root, "5.0.0", UpdateWorkspaceOptions{IsTTY: true})
	if err != nil {
		t.Fatalf("UpdateWorkspace: %v", err)
	}
	if got := len(res.Review.Applied); got != 1 {
		t.Fatalf("applied = %d, want 1", got)
	}
	got := readRepoFile(t, root, CIWorkflowPath)
	if got != thin {
		t.Errorf("ci.yaml after accept = %q, want the thin render", got)
	}
	if !strings.Contains(got, CISchemaMarkerLine(CurrentCISchema)) {
		t.Errorf("migrated ci.yaml must carry the current schema marker, got %q", got)
	}
}

// TestUpdateWorkspaceCIMigrationDeclineRenags proves the stateless contract: a
// non-TTY run nags about the migration and writes nothing, and a second run
// re-detects and re-nags because no dismissed state is persisted.
func TestUpdateWorkspaceCIMigrationDeclineRenags(t *testing.T) {
	root := t.TempDir()
	fat := stampedFatCIWorkflow()
	writeCIWorkflow(t, root, fat)
	seamOutMigrationNoise(t)

	for _, run := range []string{"first", "second"} {
		var buf strings.Builder
		res, err := UpdateWorkspace(root, "5.0.0", UpdateWorkspaceOptions{IsTTY: false, Out: &buf})
		if err != nil {
			t.Fatalf("%s run UpdateWorkspace: %v", run, err)
		}
		if got := len(res.Review.Declined); got != 1 {
			t.Fatalf("%s run declined = %d, want 1", run, got)
		}
		if !strings.Contains(buf.String(), CIWorkflowPath) {
			t.Errorf("%s run nag must mention %s, got %q", run, CIWorkflowPath, buf.String())
		}
		if got := readRepoFile(t, root, CIWorkflowPath); got != fat {
			t.Errorf("%s run must leave the fat ci.yaml untouched, got %q", run, got)
		}
	}
}

func TestWarnOrphanedCIWorkflows(t *testing.T) {
	tests := []struct {
		name     string
		existing []string
		want     []string
	}{
		{"no local workflows on disk prints nothing", nil, nil},
		{"one surviving workflow is named", []string{"build_projects.yaml"}, []string{".github/workflows/build_projects.yaml"}},
		{
			"every surviving workflow is named",
			[]string{"build_projects.yaml", "build_helm.yaml"},
			[]string{".github/workflows/build_projects.yaml", ".github/workflows/build_helm.yaml", "build-projects task"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeCIWorkflow(t, root, localCallsCIWorkflow())
			for _, name := range tt.existing {
				writeCIWorkflowFile(t, root, name)
			}
			var out strings.Builder
			WarnOrphanedCIWorkflows(&out, root, []byte(localCallsCIWorkflow()))
			if len(tt.want) == 0 && out.Len() != 0 {
				t.Fatalf("want no warning, got %q", out.String())
			}
			for _, w := range tt.want {
				if !strings.Contains(out.String(), w) {
					t.Errorf("warning %q does not name %q", out.String(), w)
				}
			}
		})
	}
	WarnOrphanedCIWorkflows(nil, t.TempDir(), []byte(localCallsCIWorkflow()))
}
