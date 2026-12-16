package eject

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
)

// writeWorkflow writes content to <root>/<rel>, creating parent dirs, for test
// setup of pre-existing on-disk workflows.
func writeWorkflow(t *testing.T, root, rel, content string) {
	t.Helper()
	abs := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func TestEjectWorkflow(t *testing.T) {
	const rel = ".github/workflows/ci.yaml"
	const rendered = "name: ci\non: [push]\n"

	tests := []struct {
		name        string
		preContent  string // "" means the file does not exist on disk
		wantWrote   bool
		wantMarker  bool
		wantOwnedBy bool // AlreadyOwned flag on the result
	}{
		{
			name:       "absent file is written and stamped",
			preContent: "",
			wantWrote:  true,
			wantMarker: true,
		},
		{
			name:       "existing generated file is only stamped",
			preContent: "name: ci\n",
			wantWrote:  false,
			wantMarker: true,
		},
		{
			name:        "already owned is a no-op",
			preContent:  generators.GolemKeepLine + "\nname: ci\n",
			wantWrote:   false,
			wantMarker:  false,
			wantOwnedBy: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			if tt.preContent != "" {
				writeWorkflow(t, root, rel, tt.preContent)
			}

			res, err := EjectWorkflow(WorkflowOptions{
				RepoRoot: root,
				Name:     "ci.yaml",
				Path:     rel,
				Content:  []byte(rendered),
			})
			if err != nil {
				t.Fatalf("EjectWorkflow returned error: %v", err)
			}

			if res.Wrote != tt.wantWrote {
				t.Errorf("Wrote = %v, want %v", res.Wrote, tt.wantWrote)
			}
			if res.MarkerAdded != tt.wantMarker {
				t.Errorf("MarkerAdded = %v, want %v", res.MarkerAdded, tt.wantMarker)
			}
			if res.AlreadyOwned != tt.wantOwnedBy {
				t.Errorf("AlreadyOwned = %v, want %v", res.AlreadyOwned, tt.wantOwnedBy)
			}

			abs := filepath.Join(root, rel)
			if !generators.IsOwned(generators.OwnershipTarget{Root: root, Path: rel, Kind: generators.KindWorkflow}) {
				t.Fatalf("workflow is not IsOwned after eject")
			}
			if !generators.HasKeepMarker(abs) {
				t.Errorf("workflow missing golem:keep marker after eject")
			}
		})
	}
}

// TestEjectWorkflow_Idempotent verifies a second eject of the same workflow is a
// no-op that keeps the file owned and its content unchanged.
func TestEjectWorkflow_Idempotent(t *testing.T) {
	const rel = ".github/workflows/documentation.yaml"
	root := t.TempDir()
	opts := WorkflowOptions{
		RepoRoot: root,
		Name:     "documentation.yaml",
		Path:     rel,
		Content:  []byte("name: docs\n"),
	}

	first, err := EjectWorkflow(opts)
	if err != nil {
		t.Fatalf("first eject: %v", err)
	}
	if !first.Wrote || !first.MarkerAdded {
		t.Fatalf("first eject: Wrote=%v MarkerAdded=%v, want both true", first.Wrote, first.MarkerAdded)
	}

	abs := filepath.Join(root, rel)
	afterFirst, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("read after first: %v", err)
	}

	second, err := EjectWorkflow(opts)
	if err != nil {
		t.Fatalf("second eject: %v", err)
	}
	if !second.AlreadyOwned {
		t.Errorf("second eject AlreadyOwned = false, want true")
	}
	if second.Wrote || second.MarkerAdded {
		t.Errorf("second eject mutated file: Wrote=%v MarkerAdded=%v", second.Wrote, second.MarkerAdded)
	}

	afterSecond, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("read after second: %v", err)
	}
	if string(afterFirst) != string(afterSecond) {
		t.Errorf("file changed on idempotent re-run:\nfirst=%q\nsecond=%q", afterFirst, afterSecond)
	}
}

func TestEjectWorkflow_ValidationErrors(t *testing.T) {
	tests := []struct {
		name string
		opts WorkflowOptions
		want string
	}{
		{
			name: "missing repo root",
			opts: WorkflowOptions{Path: ".github/workflows/ci.yaml"},
			want: "repo root is required",
		},
		{
			name: "missing path",
			opts: WorkflowOptions{RepoRoot: t.TempDir()},
			want: "workflow path is required",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := EjectWorkflow(tt.opts)
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %q, want it to contain %q", err, tt.want)
			}
		})
	}
}

// TestEjectWorkflow_NameDefaultsToBase verifies an empty Name falls back to the
// path's base filename in the result.
func TestEjectWorkflow_NameDefaultsToBase(t *testing.T) {
	root := t.TempDir()
	res, err := EjectWorkflow(WorkflowOptions{
		RepoRoot: root,
		Path:     ".github/workflows/ci.yaml",
		Content:  []byte("name: ci\n"),
	})
	if err != nil {
		t.Fatalf("EjectWorkflow: %v", err)
	}
	if res.Name != "ci.yaml" {
		t.Errorf("Name = %q, want %q", res.Name, "ci.yaml")
	}
}

func TestRenderWorkflowResult(t *testing.T) {
	tests := []struct {
		name string
		res  *WorkflowResult
		want []string
	}{
		{
			name: "written and stamped",
			res:  &WorkflowResult{Name: "ci.yaml", Path: ".github/workflows/ci.yaml", Wrote: true, MarkerAdded: true},
			want: []string{"Ejected workflow", "ci.yaml", "written + golem:keep", "no longer manage"},
		},
		{
			name: "stamped only",
			res:  &WorkflowResult{Name: "ci.yaml", Path: ".github/workflows/ci.yaml", MarkerAdded: true},
			want: []string{"Ejected workflow", "golem:keep marker added", "no longer manage"},
		},
		{
			name: "already owned",
			res:  &WorkflowResult{Name: "ci.yaml", Path: ".github/workflows/ci.yaml", AlreadyOwned: true},
			want: []string{"already ejected", "golem:keep"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RenderWorkflowResult(tt.res)
			for _, sub := range tt.want {
				if !strings.Contains(got, sub) {
					t.Errorf("summary = %q, want it to contain %q", got, sub)
				}
			}
		})
	}
}
