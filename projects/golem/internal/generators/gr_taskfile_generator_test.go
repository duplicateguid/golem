package generators

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"gopkg.in/yaml.v3"
)

// grCaptureOutput redirects the generators printer to a buffer for the duration
// of the test, returning the buffer so assertions can inspect emitted warnings
// or status lines. Output is restored on cleanup.
func grCaptureOutput(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	SetOutput(&buf)
	t.Cleanup(ResetOutput)
	return &buf
}

// grTaskfileRoot parses a small taskfile body into its root mapping node so the
// pure merge helpers can be driven directly.
func grTaskfileRoot(t *testing.T, body string) *yaml.Node {
	t.Helper()
	_, root, err := parseTaskfileYAMLBytes([]byte(body))
	if err != nil {
		t.Fatalf("parse taskfile body: %v", err)
	}
	return root
}

// TestGrMergeVars verifies mergeVars creates the vars mapping when absent and
// folds in every standard golem variable exactly once.
func TestGrMergeVars(t *testing.T) {
	root := grTaskfileRoot(t, "version: '3'\ntasks: {}\n")
	gen := NewTaskfileGenerator(&WizardContext{})

	gen.mergeVars(root)

	vars := findMappingValue(root, "vars")
	if vars == nil {
		t.Fatal("mergeVars should have created the vars mapping")
	}
	keys := collectMappingKeys(vars)
	for _, want := range []string{"SEMVER", "SKIP_VALIDATION_ARG", "VERBOSE_ARG"} {
		if !keys[want] {
			t.Errorf("expected standard var %q to be merged, keys=%v", want, keys)
		}
	}
}

// TestGrMergeChartVars covers all three branches of mergeChartVars: no charts
// (no-op), charts present but no vars node (early return), and charts present
// with a vars node (chart variables folded in).
func TestGrMergeChartVars(t *testing.T) {
	t.Run("no charts is a no-op", func(t *testing.T) {
		root := grTaskfileRoot(t, "version: '3'\nvars: {}\n")
		gen := NewTaskfileGenerator(&WizardContext{})

		gen.mergeChartVars(root)

		vars := findMappingValue(root, "vars")
		if len(collectMappingKeys(vars)) != 0 {
			t.Errorf("no charts should leave vars empty, got %v", collectMappingKeys(vars))
		}
	})

	t.Run("charts without vars node returns early", func(t *testing.T) {
		root := grTaskfileRoot(t, "version: '3'\ntasks: {}\n")
		gen := NewTaskfileGenerator(&WizardContext{Charts: []string{"app"}})

		gen.mergeChartVars(root)

		if findMappingValue(root, "vars") != nil {
			t.Error("mergeChartVars must not create the vars mapping itself")
		}
	})

	t.Run("charts with vars node merges chart vars", func(t *testing.T) {
		root := grTaskfileRoot(t, "version: '3'\nvars: {}\n")
		gen := NewTaskfileGenerator(&WizardContext{Charts: []string{"app"}})

		gen.mergeChartVars(root)

		keys := collectMappingKeys(findMappingValue(root, "vars"))
		for _, want := range []string{"CLUSTER_ARG", "KUBE_CONTEXT_ARG", "HELM_TIMEOUT_ARG"} {
			if !keys[want] {
				t.Errorf("expected chart var %q to be merged, keys=%v", want, keys)
			}
		}
	})
}

// TestGrAddMissingTasks verifies addMissingTasks appends golem's required tasks
// into an empty tasks node, skips tasks already present, and skips tasks the
// user owns (ejected).
func TestGrAddMissingTasks(t *testing.T) {
	t.Run("adds required tasks into empty node", func(t *testing.T) {
		root := grTaskfileRoot(t, "version: '3'\ntasks: {}\n")
		tasks := findOrCreateTasksNode(root)
		gen := NewTaskfileGenerator(&WizardContext{Projects: []string{"api"}})

		added, skipped := gen.addMissingTasks(tasks, nil)

		addedSet := grToSet(added)
		for _, want := range []string{"default", "build-api", "build-projects"} {
			if !addedSet[want] {
				t.Errorf("expected %q to be added, added=%v", want, added)
			}
		}
		if len(skipped) != 0 {
			t.Errorf("nothing should be skipped for a fresh node, got %v", skipped)
		}
	})

	t.Run("skips existing and owned tasks", func(t *testing.T) {
		root := grTaskfileRoot(t, "version: '3'\ntasks:\n  build-projects:\n    cmds: [echo hi]\n")
		tasks := findOrCreateTasksNode(root)
		gen := NewTaskfileGenerator(&WizardContext{Projects: []string{"api"}})

		added, skipped := gen.addMissingTasks(tasks, map[string]bool{"build-api": true})

		addedSet := grToSet(added)
		skippedSet := grToSet(skipped)
		if addedSet["build-api"] {
			t.Error("owned build-api should not be re-added")
		}
		if !skippedSet["build-api"] {
			t.Errorf("owned build-api should be skipped, skipped=%v", skipped)
		}
		if !skippedSet["build-projects"] {
			t.Errorf("already-present build-projects should be skipped, skipped=%v", skipped)
		}
	})
}

// grToSet converts a slice of names to a membership set for order-independent
// assertions.
func grToSet(names []string) map[string]bool {
	s := make(map[string]bool, len(names))
	for _, n := range names {
		s[n] = true
	}
	return s
}

// TestGrBuildTaskNode covers both buildTaskNode outcomes: a normal document
// (returns the inner mapping node) and empty input (falls through to the raw
// node return).
func TestGrBuildTaskNode(t *testing.T) {
	t.Run("valid yaml returns inner node", func(t *testing.T) {
		node, err := buildTaskNode("cmds:\n  - echo hi\n")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if node == nil || node.Kind != yaml.MappingNode {
			t.Fatalf("expected a mapping node, got %+v", node)
		}
	})

	t.Run("empty input returns raw node", func(t *testing.T) {
		node, err := buildTaskNode("")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if node == nil {
			t.Fatal("expected a non-nil node for empty input")
		}
		if len(node.Content) != 0 {
			t.Errorf("empty input should yield a node with no content, got %d", len(node.Content))
		}
	})
}

// TestGrDetectAndCacheExternalSourcesSkipsUnparseable covers the ParseCopySources
// error branch: a container whose Dockerfile is actually a directory is skipped,
// leaving no cache entry for it.
func TestGrDetectAndCacheExternalSourcesSkipsUnparseable(t *testing.T) {
	root := t.TempDir()
	// containers/app/Dockerfile is a directory, so os.Stat succeeds but
	// ParseCopySources fails to read it.
	if err := os.MkdirAll(filepath.Join(root, "containers", "app", "Dockerfile"), 0o755); err != nil {
		t.Fatalf("mkdir dockerfile-as-dir: %v", err)
	}
	gen := NewTaskfileGenerator(&WizardContext{Root: root, Containers: []string{"app"}})

	gen.detectAndCacheExternalSources()

	if gen.cachedExternal == nil {
		t.Fatal("cache map should be initialised")
	}
	if _, ok := gen.cachedExternal["app"]; ok {
		t.Error("a container with an unparseable Dockerfile must not be cached")
	}
}

// TestGrRewriteExternalDockerfilePathsWarnsOnMissing covers the rewrite failure
// branch: a cached container whose Dockerfile does not exist produces a warning
// and no rewrite.
func TestGrRewriteExternalDockerfilePathsWarnsOnMissing(t *testing.T) {
	out := grCaptureOutput(t)
	root := t.TempDir()
	gen := NewTaskfileGenerator(&WizardContext{Root: root, Containers: []string{"app"}})
	gen.cachedExternal = map[string][]builder.ExternalCopySource{
		"app": {{RepoPath: "shared/lib", StagedPath: "lib"}},
	}

	gen.rewriteExternalDockerfilePaths()

	if !bytes.Contains(out.Bytes(), []byte("Failed to rewrite Dockerfile")) {
		t.Errorf("expected a rewrite-failure warning, got %q", out.String())
	}
	dockerfile := filepath.Join(root, "containers", "app", "Dockerfile")
	if _, err := os.Stat(dockerfile); err == nil {
		t.Error("no Dockerfile should be created by a failed rewrite")
	}
}
