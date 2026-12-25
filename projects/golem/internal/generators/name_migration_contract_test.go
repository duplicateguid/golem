package generators

// The refs and inputs the CI move writes are held to the workflows of this
// repository that answer them.

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// calledWorkflow is what a reusable workflow declares, as far as a caller
// depends on it.
type calledWorkflow struct {
	On struct {
		WorkflowCall struct {
			Inputs  map[string]yaml.Node `yaml:"inputs"`
			Secrets map[string]yaml.Node `yaml:"secrets"`
		} `yaml:"workflow_call"`
	} `yaml:"on"`
	Jobs map[string]struct {
		Permissions map[string]string `yaml:"permissions"`
	} `yaml:"jobs"`
}

func parseCalledWorkflow(t *testing.T, kind string) calledWorkflow {
	t.Helper()
	var wf calledWorkflow
	if err := yaml.Unmarshal([]byte(readWorkflow(t, kind)), &wf); err != nil {
		t.Fatalf("parsing the %s workflow: %v", kind, err)
	}
	return wf
}

func TestReusableTargetsMatchTheWorkflows(t *testing.T) {
	for kind, target := range reusableTargets {
		t.Run(kind, func(t *testing.T) {
			wf := parseCalledWorkflow(t, kind)

			inputs := slices.Sorted(maps.Keys(wf.On.WorkflowCall.Inputs))
			if want := slices.Sorted(slices.Values(target.inputs)); !slices.Equal(want, inputs) {
				t.Errorf("inputs = %v, the workflow declares %v", want, inputs)
			}
			secrets := slices.Sorted(maps.Keys(wf.On.WorkflowCall.Secrets))
			if target.token != slices.Equal(secrets, []string{golemTokenSecret}) || len(secrets) > 1 {
				t.Errorf("token = %v, the workflow declares %v", target.token, secrets)
			}
			assertPermissionsCover(t, kind, target, wf)
		})
	}
}

// assertPermissionsCover checks that the caller grants cover what every job of
// the workflow asks for, and ask for nothing no job does.
func assertPermissionsCover(t *testing.T, kind string, target reusableTarget, wf calledWorkflow) {
	t.Helper()
	// The docs caller's grants are its own: the move changes its reference only.
	if kind == docsKind {
		return
	}
	asked := map[string]string{}
	for _, job := range wf.Jobs {
		for scope, level := range job.Permissions {
			if levelRank(level) > levelRank(asked[scope]) {
				asked[scope] = level
			}
		}
	}
	granted := map[string]string{}
	for _, grant := range target.permissions {
		granted[grant.scope] = grant.level
	}
	if !maps.Equal(asked, granted) {
		t.Errorf("permissions = %v, the jobs ask for %v", granted, asked)
	}
}

// movedCaller is the part of a moved workflow that calls Golem.
type movedCaller struct {
	Jobs map[string]struct {
		Uses  string         `yaml:"uses"`
		With  map[string]any `yaml:"with"`
		Steps []struct {
			Uses string         `yaml:"uses"`
			With map[string]any `yaml:"with"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// kindOfRef returns the kind of the reusable workflow ref names, held to
// ReusableCIRef.
func kindOfRef(t *testing.T, ref string) string {
	t.Helper()
	for kind := range reusableTargets {
		if ref == reusableWorkflowRef(kind) {
			return kind
		}
	}
	t.Fatalf("%s is not a reusable workflow at %s", ref, ReusableCIRef)
	return ""
}

func TestMovedCIPassesOnlyDeclaredInputs(t *testing.T) {
	ejected := ejectedHead + oldVersionJob +
		dockerJob(needsVersion, "    with:\n      release-registry: ghcr.io/me/rel\n") +
		"  lint:\n    runs-on: x\n    steps:\n      - uses: " + oldActions + "setup-{old}@v1\n" +
		"        with:\n          github-token: x\n          version: 5-latest\n"
	for _, kind := range []string{buildProjectsKind, buildHelmKind, publishHelmKind, publishReleaseKind} {
		ejected += "  " + kind + ":\n    uses: " + oldWorkflows + "{old}-" + kind + ".yaml@4-latest\n" +
			"    permissions:\n      actions: write\n      contents: write\n      packages: write\n"
	}
	for rel, content := range map[string]string{
		".github/workflows/release.yaml": ejected,
		CIWorkflowPath:                   oldThinCI,
		DocsWorkflowPath:                 call(docsRef, ""),
	} {
		t.Run(rel, func(t *testing.T) {
			file, got := planCI(t, t.TempDir(), rel, previous(content))
			if file.unmoved != nil {
				t.Fatalf("unmoved = %+v", file.unmoved)
			}
			var wf movedCaller
			if err := yaml.Unmarshal([]byte(got), &wf); err != nil {
				t.Fatalf("parsing the moved workflow: %v\n%s", err, got)
			}
			assertCallsDeclared(t, wf)
		})
	}
}

// assertCallsDeclared holds every call of wf to what is called.
func assertCallsDeclared(t *testing.T, wf movedCaller) {
	t.Helper()
	for name, job := range wf.Jobs {
		if job.Uses != "" {
			assertDeclared(t, name, job.With, reusableTargets[kindOfRef(t, job.Uses)].inputs)
		}
		for _, step := range job.Steps {
			assertActionInputs(t, step.Uses, step.With)
		}
	}
}

// assertDeclared checks that every input of with is one of declared.
func assertDeclared(t *testing.T, caller string, with map[string]any, declared []string) {
	t.Helper()
	for input := range with {
		if !slices.Contains(declared, input) {
			t.Errorf("%s passes %s, which is not one of %v", caller, input, declared)
		}
	}
}

// assertActionInputs holds a step calling a Golem action to ReusableCIRef and,
// where this repository has the action, to its inputs.
func assertActionInputs(t *testing.T, uses string, with map[string]any) {
	t.Helper()
	if !strings.HasPrefix(uses, sharedRepo+"/") {
		return
	}
	for _, name := range []string{setupAction, versionAction} {
		if uses != compositeActionRef(name) {
			continue
		}
		declared, ok := actionInputs(t, name)
		if ok {
			assertDeclared(t, uses, with, declared)
		}
		return
	}
	t.Errorf("%s is not a Golem action at %s", uses, ReusableCIRef)
}

// actionInputs returns the inputs of the composite action name, false when the
// repository has no such action.
func actionInputs(t *testing.T, name string) ([]string, bool) {
	t.Helper()
	for _, file := range []string{"action.yml", "action.yaml"} {
		content, err := os.ReadFile(filepath.Join(repoRootRel, githubDir, "actions", name, file))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var action struct {
			Inputs map[string]yaml.Node `yaml:"inputs"`
		}
		if err != nil || yaml.Unmarshal(content, &action) != nil {
			t.Fatalf("reading the %s action: %v", name, err)
		}
		return slices.Collect(maps.Keys(action.Inputs)), true
	}
	t.Logf("no %s action in this repository to hold the inputs to", name)
	return nil, false
}

// What the move writes into ejected CI is what `gol eject ci` writes.
func TestMovedCIMatchesTheEjectTemplate(t *testing.T) {
	g := NewCIOrchestratorGenerator(&WizardContext{})
	eject, err := g.renderFatCIWorkflow("main")
	if err != nil {
		t.Fatal(err)
	}
	indented := func(lines []string, indent string) string {
		var b strings.Builder
		for _, line := range lines {
			if line != "" {
				b.WriteString(indent + line + "\n")
			}
		}
		return b.String()
	}
	assertContains(t, eject, indented(setupGolemStep(), "      "))
	assertContains(t, eject, indented(versionOutputs("    "), ""))
	assertContains(t, eject, "DEFAULT_BRANCH_PUSH: ${{ "+defaultRefTest+pushTest+" }}")
}
