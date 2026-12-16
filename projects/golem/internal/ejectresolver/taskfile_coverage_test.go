package ejectresolver

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestIncludedTaskNames covers the run-time include-graph probe: it returns only
// tasks pulled in through the root taskfile's includes, namespaced as go-task
// resolves them, and fails closed on a missing/malformed root.
func TestIncludedTaskNames(t *testing.T) {
	const rootFlatten = "version: \"3\"\n" +
		"includes:\n" +
		"  golem-build:\n" +
		"    taskfile: golem-build-tasks.yaml\n" +
		"    flatten: true\n" +
		"tasks:\n" +
		"  build-projects:\n" +
		"    cmds:\n" +
		"      - echo root\n"
	const rootNamespaced = "version: \"3\"\n" +
		"includes:\n" +
		"  extra: extra-tasks.yaml\n" +
		"tasks: {}\n"
	const sibling = "version: \"3\"\ntasks:\n  build-charts:\n    cmds:\n      - echo sibling\n"
	const namespaced = "version: \"3\"\ntasks:\n  lint:\n    cmds:\n      - echo lint\n"

	tests := []struct {
		name     string
		files    map[string]string
		wantHas  []string
		wantMiss []string
	}{
		{
			name:     "flattened include is bare, root task excluded",
			files:    map[string]string{"taskfile.yml": rootFlatten, "golem-build-tasks.yaml": sibling},
			wantHas:  []string{"build-charts"},
			wantMiss: []string{"build-projects"},
		},
		{
			name:    "namespaced include is prefixed",
			files:   map[string]string{"taskfile.yml": rootNamespaced, "extra-tasks.yaml": namespaced},
			wantHas: []string{"extra:lint"},
		},
		{
			name:     "no taskfile fails closed to empty",
			files:    nil,
			wantMiss: []string{"build-charts"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tt.files {
				writeFile(t, dir, name, content)
			}
			got := IncludedTaskNames(dir)
			for _, want := range tt.wantHas {
				if !got[want] {
					t.Errorf("IncludedTaskNames missing %q; got %v", want, got)
				}
			}
			for _, miss := range tt.wantMiss {
				if got[miss] {
					t.Errorf("IncludedTaskNames unexpectedly contains %q", miss)
				}
			}
		})
	}
}

// TestParseTaskfileMapping_Failures covers the malformed-YAML and
// non-mapping-root failure branches (both yield ok=false).
func TestParseTaskfileMapping_Failures(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{name: "malformed yaml", content: "\tnot: [valid"},
		{name: "empty document", content: ""},
		{name: "comment only document", content: "# just a comment\n"},
		{name: "root is a sequence", content: "- a\n- b\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "taskfile.yml", tt.content)
			if _, ok := parseTaskfileMapping(rootTaskfilePath(dir)); ok {
				t.Fatalf("parseTaskfileMapping ok=true, want false for %s", tt.name)
			}
		})
	}
}

func TestMappingValue_Guards(t *testing.T) {
	tests := []struct {
		name string
		node *yaml.Node
	}{
		{name: "nil node", node: nil},
		{name: "non-mapping node", node: &yaml.Node{Kind: yaml.ScalarNode, Value: "x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mappingValue(tt.node, "k"); got != nil {
				t.Fatalf("mappingValue = %v, want nil", got)
			}
		})
	}
}

// TestAddTaskNames_NoTasksBlock covers the guard where the root has no tasks:
// mapping — nothing is added.
func TestAddTaskNames_NoTasksBlock(t *testing.T) {
	root := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"} // no tasks key
	names := map[string]bool{}
	addTaskNames(names, root, "")
	if len(names) != 0 {
		t.Errorf("addTaskNames added %v, want none", names)
	}
}

// TestForEachInclude_SkipsEmptyAndUnknownSpecs drives forEachInclude across an
// include whose spec has no taskfile path (an empty path, skipped) and a
// non-scalar/non-mapping spec (includeSpec default case, also skipped), while a
// valid flattened include is still visited.
func TestForEachInclude_SkipsEmptyAndUnknownSpecs(t *testing.T) {
	// - seq-include: a sequence node value (includeSpec default -> path "").
	// - empty-include: a mapping with no taskfile: key (path "").
	// - good: a flattened include that resolves to a real sibling.
	const root = "version: \"3\"\n" +
		"includes:\n" +
		"  seq-include:\n" +
		"    - a\n" +
		"    - b\n" +
		"  empty-include:\n" +
		"    flatten: true\n" +
		"  good:\n" +
		"    taskfile: good-tasks.yaml\n" +
		"    flatten: true\n" +
		"tasks: {}\n"
	const good = "version: \"3\"\ntasks:\n  goodtask:\n    cmds:\n      - echo good\n"

	dir := t.TempDir()
	writeFile(t, dir, "taskfile.yml", root)
	writeFile(t, dir, "good-tasks.yaml", good)

	got := IncludedTaskNames(dir)
	if !got["goodtask"] {
		t.Errorf("expected the valid include to be visited; got %v", got)
	}
	if len(got) != 1 {
		t.Errorf("expected only the valid include's task; got %v", got)
	}
}

func TestIncludeSpec(t *testing.T) {
	tests := []struct {
		name        string
		node        *yaml.Node
		wantPath    string
		wantFlatten bool
	}{
		{
			name:     "scalar path",
			node:     &yaml.Node{Kind: yaml.ScalarNode, Value: "sub/Taskfile.yml"},
			wantPath: "sub/Taskfile.yml",
		},
		{
			name: "mapping with taskfile and flatten",
			node: &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{
				{Kind: yaml.ScalarNode, Value: "taskfile"}, {Kind: yaml.ScalarNode, Value: "s.yaml"},
				{Kind: yaml.ScalarNode, Value: "flatten"}, {Kind: yaml.ScalarNode, Value: "true"},
			}},
			wantPath:    "s.yaml",
			wantFlatten: true,
		},
		{
			name: "sequence node yields empty (default case)",
			node: &yaml.Node{Kind: yaml.SequenceNode},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, flatten := includeSpec(tt.node)
			if path != tt.wantPath || flatten != tt.wantFlatten {
				t.Errorf("includeSpec = (%q, %v), want (%q, %v)", path, flatten, tt.wantPath, tt.wantFlatten)
			}
		})
	}
}

// TestResolveIncludePath_Directory covers the directory branch: when an include
// points at a directory, resolveIncludePath descends into it and returns the
// contained taskfile.
func TestResolveIncludePath_Directory(t *testing.T) {
	dir := t.TempDir()
	subdir := filepath.Join(dir, "sub")
	if err := os.MkdirAll(subdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subdir, "taskfile.yml"), []byte("version: \"3\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := resolveIncludePath(dir, "sub")
	want := filepath.Join(subdir, "taskfile.yml")
	if got != want {
		t.Errorf("resolveIncludePath = %q, want %q", got, want)
	}
}

// TestResolveIncludePath_FileAndAbsolute covers the non-directory and
// absolute-path branches (the path is returned unchanged).
func TestResolveIncludePath_FileAndAbsolute(t *testing.T) {
	dir := t.TempDir()
	t.Run("relative file path is joined", func(t *testing.T) {
		got := resolveIncludePath(dir, "s.yaml")
		if got != filepath.Join(dir, "s.yaml") {
			t.Errorf("resolveIncludePath = %q, want joined path", got)
		}
	})
	t.Run("absolute path is returned unchanged", func(t *testing.T) {
		abs := filepath.Join(dir, "abs.yaml")
		if got := resolveIncludePath(dir, abs); got != abs {
			t.Errorf("resolveIncludePath = %q, want %q", got, abs)
		}
	})
}

// TestIncludedTaskNames_ResolvesDirectoryInclude wires an include that points at
// a directory end-to-end through IncludedTaskNames.
func TestIncludedTaskNames_ResolvesDirectoryInclude(t *testing.T) {
	const root = "version: \"3\"\n" +
		"includes:\n" +
		"  sub:\n" +
		"    taskfile: sub\n" +
		"    flatten: true\n" +
		"tasks: {}\n"
	dir := t.TempDir()
	writeFile(t, dir, "taskfile.yml", root)
	subdir := filepath.Join(dir, "sub")
	if err := os.MkdirAll(subdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subdir, "taskfile.yml"),
		[]byte("version: \"3\"\ntasks:\n  subtask:\n    cmds:\n      - echo sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := IncludedTaskNames(dir)
	if !got["subtask"] {
		t.Errorf("expected subtask from a directory include; got %v", got)
	}
}
