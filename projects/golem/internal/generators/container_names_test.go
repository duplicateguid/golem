package generators

import (
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Container directory names are validated the way project names are validated,
// plus one rule projects do not need: `/` is legal (nested layouts), so the
// `/`→`-` flattening in StageArtifactsTaskName can merge two directories, and
// that merge is rejected naming both.
//
// Observed before the production change, via RenderPlan on the fixtures below:
//   - `my runner` rendered `stage-artifacts-my runner:` with markers that
//     classifyLine read back as unit `stage-artifacts-my` — eject offered a task
//     that does not exist.
//   - `a:b` rendered `stage-artifacts-a:b:` with NO markers; the task was absent
//     from the units and from EjectableUnits.
//   - `a/b` + `a-b` rendered the `stage-artifacts-a-b` key and its marker pair
//     twice, and the fan-out listed the dep twice.

func TestStageArtifactsTaskName(t *testing.T) {
	tests := []struct {
		container string
		want      string
	}{
		{container: "runner", want: "stage-artifacts-runner"},
		{container: "a/b", want: "stage-artifacts-a-b"},
		{container: "base/secure/go", want: "stage-artifacts-base-secure-go"},
	}
	for _, tc := range tests {
		t.Run(tc.container, func(t *testing.T) {
			if got := StageArtifactsTaskName(tc.container); got != tc.want {
				t.Errorf("StageArtifactsTaskName(%q) = %q, want %q", tc.container, got, tc.want)
			}
		})
	}
}

func TestValidateContainerName(t *testing.T) {
	tests := []struct {
		name      string
		container string
		wantErr   bool
	}{
		{name: "plain", container: "runner"},
		{name: "hyphenated", container: "my-runner"},
		{name: "underscore and dot", container: "my_runner.v2"},
		{name: "hidden", container: ".hidden"},
		{name: "unicode letters", container: "café"},
		{name: "nested layout", container: "base/secure/go"},

		{name: "space", container: "my runner", wantErr: true},
		{name: "colon", container: "a:b", wantErr: true},
		{name: "space in nested segment", container: "base/my runner", wantErr: true},
		{name: "tab", container: "a\tb", wantErr: true},
		{name: "hash", container: "#x", wantErr: true},
		{name: "empty", container: "", wantErr: true},
		{name: "empty segment", container: "a//b", wantErr: true},
		{name: "trailing slash", container: "a/", wantErr: true},
		{name: "dot segment", container: "a/./b", wantErr: true},
		{name: "dot-dot segment", container: "../x", wantErr: true},
		{name: "punctuation-only segment", container: "a/---", wantErr: true},
		{name: "leading hyphen", container: "-x", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateContainerName(tc.container)
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("ValidateContainerName(%q) = %v, want nil", tc.container, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateContainerName(%q) = nil, want an error", tc.container)
			}
			if !strings.Contains(err.Error(), tc.container) {
				t.Errorf("error %q does not name the directory %q", err, tc.container)
			}
		})
	}
}

// TestContainerNamesAtRender drives the real RenderPlan over repositories whose
// containers are mapped to a project, so every container gets a
// stage-artifacts-<container> task.
func TestContainerNamesAtRender(t *testing.T) {
	tests := []struct {
		name       string
		containers []string
		// wantErrNames must all appear in the error; nil means success.
		wantErrNames []string
		wantTasks    []string
	}{
		{name: "no containers"},
		{name: "flat control", containers: []string{"runner"}, wantTasks: []string{"stage-artifacts-runner"}},
		{name: "nested alone keeps its flattened name", containers: []string{"a/b"}, wantTasks: []string{"stage-artifacts-a-b"}},
		{name: "deep nesting", containers: []string{"base/secure/go"}, wantTasks: []string{"stage-artifacts-base-secure-go"}},
		{name: "a/b collides with a-b", containers: []string{"a/b", "a-b"}, wantErrNames: []string{`"a/b"`, `"a-b"`, "stage-artifacts-a-b"}},
		{name: "a/b/c collides with a-b-c", containers: []string{"a/b/c", "a-b-c"}, wantErrNames: []string{`"a/b/c"`, `"a-b-c"`, "stage-artifacts-a-b-c"}},
		{name: "space", containers: []string{"my runner"}, wantErrNames: []string{`"my runner"`}},
		{name: "colon", containers: []string{"a:b"}, wantErrNames: []string{`"a:b"`}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := mappedContainerRepo(t, tc.containers)
			plan, err := RenderPlan(ctx)
			if tc.wantErrNames != nil {
				if err == nil {
					t.Fatalf("RenderPlan succeeded for containers %q; want an error", tc.containers)
				}
				for _, want := range tc.wantErrNames {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q does not mention %s", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("RenderPlan: %v", err)
			}
			assertStageTasksRoundTrip(t, plan, tc.wantTasks)
		})
	}
}

// TestRenderPlanValidatesMappingOnlyContainers covers a mapping key that is not
// a detected directory: it still emits a task, so it is held to the same rules.
func TestRenderPlanValidatesMappingOnlyContainers(t *testing.T) {
	ctx := mappedContainerRepo(t, []string{"a-b"})
	ctx.Mapping["a/b"] = []string{"api"}
	_, err := RenderPlan(ctx)
	if err == nil {
		t.Fatal("RenderPlan succeeded with mapping keys a/b and a-b; want a collision error")
	}
	if !strings.Contains(err.Error(), `"a/b"`) || !strings.Contains(err.Error(), `"a-b"`) {
		t.Errorf("error %q does not name both containers", err)
	}
}

func TestValidateContainerDirs(t *testing.T) {
	tests := []struct {
		name       string
		containers []string
		wantErr    bool
	}{
		{name: "no containers directory"},
		{name: "valid nested", containers: []string{"base/secure/go", "runner"}},
		{name: "collision", containers: []string{"a/b", "a-b"}, wantErr: true},
		{name: "unrepresentable", containers: []string{"a:b"}, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, c := range tc.containers {
				writeRepoFile(t, root, filepath.Join("containers", filepath.FromSlash(c), "Dockerfile"), "FROM scratch\n")
			}
			err := ValidateContainerDirs(root)
			if tc.wantErr && err == nil {
				t.Fatalf("ValidateContainerDirs = nil for %q, want an error", tc.containers)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("ValidateContainerDirs = %v, want nil", err)
			}
		})
	}
}

// mappedContainerRepo builds a repo with projects/api and one Dockerfile per
// container, each mapped to api so a stage-artifacts-<container> task is emitted.
func mappedContainerRepo(t *testing.T, containers []string) *WizardContext {
	t.Helper()
	root := t.TempDir()
	writeRepoFile(t, root, filepath.Join("projects", "api", "go.mod"), "module api\n\ngo 1.23\n")
	for _, c := range containers {
		writeRepoFile(t, root, filepath.Join("containers", filepath.FromSlash(c), "Dockerfile"), "FROM scratch\n")
	}
	ctx := NewWizardContext(root)
	ctx.MajorVersion = "5"
	for _, c := range containers {
		ctx.Mapping[c] = []string{"api"}
	}
	return ctx
}

// assertStageTasksRoundTrip checks that the rendered taskfile parses as YAML and
// that each wanted task is a real key, carried by exactly one managed unit that
// eject offers under the same name.
func assertStageTasksRoundTrip(t *testing.T, plan []RenderedFile, wantTasks []string) {
	t.Helper()
	taskfile := findRenderedFile(t, plan, "taskfile.yml")
	var doc struct {
		Tasks map[string]any `yaml:"tasks"`
	}
	if err := yaml.Unmarshal(taskfile.Content, &doc); err != nil {
		t.Fatalf("rendered taskfile does not parse: %v", err)
	}
	units := make(map[string]int)
	for _, u := range taskfile.Units {
		units[u.Name]++
	}
	ejectable := make(map[string]bool)
	for _, u := range EjectableUnits(plan) {
		ejectable[u.Name] = true
	}
	for _, task := range wantTasks {
		if _, ok := doc.Tasks[task]; !ok {
			t.Errorf("task %q is not a key in the rendered taskfile", task)
		}
		if units[task] != 1 {
			t.Errorf("task %q has %d managed units, want 1", task, units[task])
		}
		if !ejectable[task] {
			t.Errorf("task %q is not offered by EjectableUnits", task)
		}
	}
}

func findRenderedFile(t *testing.T, plan []RenderedFile, path string) RenderedFile {
	t.Helper()
	for _, f := range plan {
		if f.Path == path {
			return f
		}
	}
	t.Fatalf("plan has no %s", path)
	return RenderedFile{}
}
