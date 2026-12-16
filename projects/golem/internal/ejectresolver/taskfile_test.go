package ejectresolver

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func TestDefaultExists_RootAndIncludes(t *testing.T) {
	const rootWithFlattenInclude = "version: \"3\"\n" +
		"includes:\n" +
		"  golem-build:\n" +
		"    taskfile: golem-build-tasks.yaml\n" +
		"    flatten: true\n" +
		"tasks:\n" +
		"  build-projects:\n" +
		"    cmds:\n" +
		"      - echo root\n"
	const rootWithNamespacedInclude = "version: \"3\"\n" +
		"includes:\n" +
		"  extra: extra-tasks.yaml\n" +
		"tasks: {}\n"
	const sibling = "version: \"3\"\n" +
		"tasks:\n" +
		"  build-charts:\n" +
		"    cmds:\n" +
		"      - echo sibling\n"

	tests := []struct {
		name  string
		files map[string]string
		query string
		want  bool
	}{
		{
			name:  "root task present",
			files: map[string]string{"taskfile.yml": rootWithFlattenInclude, "golem-build-tasks.yaml": sibling},
			query: "build-projects",
			want:  true,
		},
		{
			name:  "flattened include task present un-namespaced",
			files: map[string]string{"taskfile.yml": rootWithFlattenInclude, "golem-build-tasks.yaml": sibling},
			query: "build-charts",
			want:  true,
		},
		{
			name:  "absent task",
			files: map[string]string{"taskfile.yml": rootWithFlattenInclude, "golem-build-tasks.yaml": sibling},
			query: "build-images",
			want:  false,
		},
		{
			name:  "non-flattened include is namespaced",
			files: map[string]string{"taskfile.yml": rootWithNamespacedInclude, "extra-tasks.yaml": "version: \"3\"\ntasks:\n  lint:\n    cmds:\n      - echo lint\n"},
			query: "lint",
			want:  false,
		},
		{
			name:  "non-flattened include reachable via namespace",
			files: map[string]string{"taskfile.yml": rootWithNamespacedInclude, "extra-tasks.yaml": "version: \"3\"\ntasks:\n  lint:\n    cmds:\n      - echo lint\n"},
			query: "extra:lint",
			want:  true,
		},
		{
			name:  "empty tasks map fails closed",
			files: map[string]string{"taskfile.yml": "version: \"3\"\ntasks: {}\n"},
			query: "build-projects",
			want:  false,
		},
		{
			name:  "no taskfile fails closed",
			files: nil,
			query: "build-projects",
			want:  false,
		},
		{
			name:  "malformed taskfile fails closed",
			files: map[string]string{"taskfile.yml": "::: not yaml :::\n"},
			query: "build-projects",
			want:  false,
		},
		{
			name:  "missing include file is skipped, root still read",
			files: map[string]string{"taskfile.yml": rootWithFlattenInclude}, // sibling not written
			query: "build-projects",
			want:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tt.files {
				writeFile(t, dir, name, content)
			}
			if got := defaultExists(dir, tt.query); got != tt.want {
				t.Errorf("defaultExists(%q) = %v, want %v", tt.query, got, tt.want)
			}
		})
	}
}

func TestNew_UsesHermeticProbe(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "taskfile.yml",
		"version: \"3\"\ntasks:\n  build-projects:\n    cmds:\n      - echo hi\n")

	r := New(dir)
	if got := r.Resolve(Step{Task: "build-projects"}); got.Decision != RunTask {
		t.Errorf("New().Resolve(build-projects) = %v, want RunTask", got.Decision)
	}
	if got := r.Resolve(Step{Task: "absent"}); got.Decision != RunDefault {
		t.Errorf("New().Resolve(absent) = %v, want RunDefault", got.Decision)
	}
}
