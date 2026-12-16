package eject

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// goodDoc returns a well-formed, encodable taskfile document for persist tests.
func goodDoc(t *testing.T) *taskfileDoc {
	t.Helper()
	td, err := parseTaskfileBytes([]byte("version: \"3\"\ntasks: {}\n"), "taskfile.yml")
	if err != nil {
		t.Fatalf("parse good doc: %v", err)
	}
	return td
}

// badDoc returns a taskfile document whose root node has an unknown Kind, so
// encode() fails — used to drive persist's encode error branches.
func badDoc() *taskfileDoc {
	bad := &yaml.Node{Kind: yaml.Kind(99)}
	doc := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{bad}}
	return &taskfileDoc{doc: doc, root: bad, path: "taskfile.yml"}
}

// --- newUnitRun / EjectUnit error propagation ---------------------------------

func TestEjectUnit_NewUnitRunErrors(t *testing.T) {
	const badYAML = "\tnot: [valid yaml"
	tests := []struct {
		name    string
		setup   func(t *testing.T, dir string)
		opts    func(dir string) UnitOptions
		wantSub string
	}{
		{
			name:  "malformed root taskfile",
			setup: func(t *testing.T, dir string) { writeFile(t, dir, "taskfile.yml", badYAML) },
			opts: func(dir string) UnitOptions {
				return UnitOptions{RepoRoot: dir, Name: "x", Seed: []byte("desc: a"), SourceFile: "taskfile.yml"}
			},
			wantSub: "parsing taskfile.yml",
		},
		{
			name:  "malformed managed sibling",
			setup: func(t *testing.T, dir string) { writeFile(t, dir, DefaultSiblingFile, badYAML) },
			opts: func(dir string) UnitOptions {
				return UnitOptions{RepoRoot: dir, Name: "x", Seed: []byte("desc: a"), SourceFile: "taskfile.yml"}
			},
			wantSub: "parsing " + DefaultSiblingFile,
		},
		{
			name:  "malformed section seed",
			setup: func(t *testing.T, dir string) {},
			opts: func(dir string) UnitOptions {
				return UnitOptions{RepoRoot: dir, Name: "x", Seed: []byte("]["), SourceFile: "taskfile.yml"}
			},
			wantSub: "parsing seed YAML",
		},
		{
			name:  "malformed whole-file seed",
			setup: func(t *testing.T, dir string) {},
			opts: func(dir string) UnitOptions {
				return UnitOptions{RepoRoot: dir, Name: "taskfile.yml", Seed: []byte("- a\n- b\n"), SourceFile: "taskfile.yml"}
			},
			wantSub: "root is not a mapping",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			tt.setup(t, dir)
			res, err := EjectUnit(tt.opts(dir))
			if err == nil {
				t.Fatalf("expected an error, got result %+v", res)
			}
			if res != nil {
				t.Errorf("expected a nil result alongside the error, got %+v", res)
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantSub)
			}
			// A run that fails to construct must not have written a sibling.
			if fileExists(t, dir, DefaultSiblingFile) && tt.name != "malformed managed sibling" {
				t.Error("no sibling file should be written when the run fails to construct")
			}
		})
	}
}

// --- persist() error branches (white-box) ------------------------------------

func TestPersist_ErrorBranches(t *testing.T) {
	t.Run("sibling encode error", func(t *testing.T) {
		r := &unitRun{sibling: badDoc(), root: goodDoc(t), sibDirty: true}
		if err := r.persist(false); err == nil {
			t.Fatal("expected a sibling encode error")
		}
	})
	t.Run("root encode error", func(t *testing.T) {
		// sibDirty false so only the root is encoded/written.
		r := &unitRun{sibling: goodDoc(t), root: badDoc(), rootDirty: true}
		if err := r.persist(false); err == nil {
			t.Fatal("expected a root encode error")
		}
	})
	t.Run("sibling write error", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "afile", "x")
		r := &unitRun{
			sibling:     goodDoc(t),
			root:        goodDoc(t),
			sibDirty:    true,
			repoRoot:    dir,
			siblingPath: filepath.Join(dir, "afile", "golem-tasks.yaml"),
		}
		if err := r.persist(false); err == nil {
			t.Fatal("expected a sibling write error")
		}
	})
	t.Run("root write error", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "afile", "x")
		// sibDirty false, rootDirty true: only the root is written, and its repo
		// root is nested under a regular file so the atomic write fails.
		r := &unitRun{
			sibling:   goodDoc(t),
			root:      goodDoc(t),
			rootDirty: true,
			repoRoot:  filepath.Join(dir, "afile", "nested"),
		}
		if err := r.persist(false); err == nil {
			t.Fatal("expected a root write error")
		}
	})
}

// --- EjectCI additional branches ---------------------------------------------

// TestEjectCI_ConfirmError covers the path where the confirm hook itself returns
// an error (distinct from a decline), which EjectCI surfaces to the caller.
func TestEjectCI_ConfirmError(t *testing.T) {
	root := t.TempDir()
	writeCI(t, root, "name: thin\n")
	sentinel := errors.New("prompt exploded")
	_, err := EjectCI(CIOptions{
		RepoRoot: root,
		Content:  []byte(fatCIContent),
		Confirm:  func() (bool, error) { return false, sentinel },
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("error = %v, want the sentinel confirm error", err)
	}
	// The existing file must be preserved when the confirm errored.
	if got := readCI(t, root); got != "name: thin\n" {
		t.Errorf("content = %q, want the untouched thin wrapper", got)
	}
}

// --- EjectWorkflow additional branches ---------------------------------------

// TestEjectWorkflow_AddMarkerError covers the AddKeepMarker error branch: the
// target path already exists as a directory, so stamping the marker fails.
func TestEjectWorkflow_AddMarkerError(t *testing.T) {
	root := t.TempDir()
	// Pre-create the workflow path as a DIRECTORY. ensureWorkflowFile sees it
	// exists (no write) and AddKeepMarker cannot read/write a directory.
	if err := os.MkdirAll(filepath.Join(root, ".github", "workflows", "ci.yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := EjectWorkflow(WorkflowOptions{
		RepoRoot: root,
		Name:     "ci.yaml",
		Path:     ".github/workflows/ci.yaml",
		Content:  []byte("name: ci\n"),
	})
	if err == nil {
		t.Fatal("expected an AddKeepMarker error")
	}
}
