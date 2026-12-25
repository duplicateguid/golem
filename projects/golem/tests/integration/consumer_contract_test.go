//go:build integration && linux

package integration

import (
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"gopkg.in/yaml.v3"

	"udit.ca/golem/internal/generators"
)

// Consumer contract guard.
//
// The generated CI and the consumer-smoke workflows call the golem-*.yaml reusable
// workflows by name. GitHub rejects a run that passes an undeclared input,
// omits a required one or grants less than a called job asks for, and nothing
// in this repo would notice until a consumer's CI failed to start. These tests
// read files only.

const (
	contractWorkflowsDir  = ".github/workflows"
	contractWorkflowGlob  = "golem-*.yaml"
	contractSmokeWorkflow = "consumer-smoke.yml"
	contractDocsWorkflow  = "consumer-smoke-docs.yml"
	contractRepoPrefix    = "duplicateguid/golem/.github/"
	contractOwnerPrefix   = "duplicateguid/"
	contractTemplatesDir  = "projects/golem/internal/generators/templates"
	contractRefTemplate   = "{{.ReusableCIRef}}"
)

// contractLiteralRefRe matches a ref into a repository of the Golem owner, as a
// template writes it; group 1 is the path and group 2 the ref.
var contractLiteralRefRe = regexp.MustCompile(`uses:\s*(` + contractOwnerPrefix + `[^\s@]+)@(\S+)`)

type contractWorkflow struct {
	On          yaml.Node              `yaml:"on"`
	Permissions map[string]string      `yaml:"permissions"`
	Jobs        map[string]contractJob `yaml:"jobs"`
}

type contractJob struct {
	Uses        string            `yaml:"uses"`
	With        map[string]any    `yaml:"with"`
	Secrets     yaml.Node         `yaml:"secrets"`
	Permissions map[string]string `yaml:"permissions"`
}

type contractInterface struct {
	Inputs map[string]struct {
		Required bool `yaml:"required"`
	} `yaml:"inputs"`
	Secrets map[string]struct {
		Required bool `yaml:"required"`
	} `yaml:"secrets"`
}

type contractCallee struct {
	call contractInterface
	jobs map[string]contractJob
}

func parseContractWorkflow(t *testing.T, name, content string) contractWorkflow {
	t.Helper()
	var wf contractWorkflow
	if err := yaml.Unmarshal([]byte(content), &wf); err != nil {
		t.Fatalf("parsing %s: %v\n%s", name, err, content)
	}
	return wf
}

// contractCallees reads the workflow_call interface of every golem-*.yaml,
// keyed by file name.
func contractCallees(t *testing.T, root string) map[string]contractCallee {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(root, contractWorkflowsDir, contractWorkflowGlob))
	if err != nil || len(paths) == 0 {
		t.Fatalf("found no reusable workflows (%v)", err)
	}
	callees := make(map[string]contractCallee, len(paths))
	for _, p := range paths {
		name := filepath.Base(p)
		wf := parseContractWorkflow(t, name, readRepoText(t, root, path.Join(contractWorkflowsDir, name)))
		var on struct {
			Call *contractInterface `yaml:"workflow_call"`
		}
		if err := wf.On.Decode(&on); err != nil || on.Call == nil {
			t.Fatalf("%s declares no workflow_call interface (%v)", name, err)
		}
		callees[name] = contractCallee{call: *on.Call, jobs: wf.Jobs}
	}
	return callees
}

// contractRenderedCallers renders every workflow the generators emit, over the
// repo shape that emits every job, with and without registry overrides.
func contractRenderedCallers(t *testing.T) map[string]string {
	t.Helper()
	ctx := &generators.WizardContext{
		Projects:   []string{"api"},
		Containers: []string{"runner"},
		Charts:     []string{"chart"},
		Mapping:    generators.ArtifactMapping{"runner": {"api"}},
	}
	ci := generators.NewCIOrchestratorGenerator(ctx)
	root := t.TempDir()
	callers := map[string]string{}
	render := func(name string, fn func(string) ([]generators.RenderedFile, error)) {
		files, err := fn(root)
		if err != nil || len(files) != 1 {
			t.Fatalf("rendering %s: %d files, %v", name, len(files), err)
		}
		callers[name] = string(files[0].Content)
	}
	render("thin ci.yaml", ci.Render)
	render("ejected ci.yaml", ci.RenderEject)
	render("documentation.yaml", generators.NewGHPagesWorkflowGenerator(ctx).Render)

	t.Cleanup(viper.Reset)
	viper.Set("remotes.docker.release.url", "ghcr.io/release")
	viper.Set("remotes.docker.prerelease.url", "ghcr.io/prerelease")
	render("ejected ci.yaml with registries", ci.RenderEject)
	if !strings.Contains(callers["ejected ci.yaml with registries"], "image-registry:") {
		t.Fatal("the registry overrides were not rendered")
	}
	return callers
}

// contractCalleeName returns the golem-*.yaml file a job calls, or "".
func contractCalleeName(uses string) string {
	target, _, _ := strings.Cut(uses, "@")
	name := path.Base(target)
	if ok, _ := path.Match(contractWorkflowGlob, name); ok {
		return name
	}
	return ""
}

func assertContractInputs(t *testing.T, caller string, job contractJob, callee contractCallee) {
	t.Helper()
	for key := range job.With {
		if _, ok := callee.call.Inputs[key]; !ok {
			t.Errorf("%s passes undeclared input %q to %s", caller, key, job.Uses)
		}
	}
	for key, input := range callee.call.Inputs {
		if _, passed := job.With[key]; input.Required && !passed {
			t.Errorf("%s omits required input %q of %s", caller, key, job.Uses)
		}
	}
}

// assertContractSecrets checks a job passes the secrets the called workflow
// declares by name. `inherit` would hand it every secret of the repository.
func assertContractSecrets(t *testing.T, caller string, job contractJob, callee contractCallee) {
	t.Helper()
	passed := map[string]string{}
	if job.Secrets.Kind == yaml.ScalarNode {
		t.Errorf("%s passes `secrets: %s` to %s; name the secrets it declares", caller, job.Secrets.Value, job.Uses)
		return
	}
	if job.Secrets.Kind == yaml.MappingNode {
		if err := job.Secrets.Decode(&passed); err != nil {
			t.Fatalf("%s: decoding secrets: %v", caller, err)
		}
	}
	for key := range passed {
		if _, ok := callee.call.Secrets[key]; !ok {
			t.Errorf("%s passes undeclared secret %q to %s", caller, key, job.Uses)
		}
	}
	for key, secret := range callee.call.Secrets {
		if _, ok := passed[key]; secret.Required && !ok {
			t.Errorf("%s omits required secret %q of %s", caller, key, job.Uses)
		}
	}
}

// assertContractPermissions checks the caller grants every permission a job of
// the called workflow asks for.
func assertContractPermissions(t *testing.T, caller string, granted map[string]string, callee contractCallee, uses string) {
	t.Helper()
	rank := map[string]int{"": 0, "none": 0, "read": 1, "write": 2}
	for jobName, job := range callee.jobs {
		for scope, level := range job.Permissions {
			if rank[granted[scope]] < rank[level] {
				t.Errorf("%s grants %s: %q to %s, whose job %s asks for %q",
					caller, scope, granted[scope], uses, jobName, level)
			}
		}
	}
}

// assertContractCaller checks every call of a golem-*.yaml in one workflow and
// returns how many it found.
func assertContractCaller(t *testing.T, caller, content string, callees map[string]contractCallee) int {
	t.Helper()
	wf := parseContractWorkflow(t, caller, content)
	calls := 0
	for jobName, job := range wf.Jobs {
		name := contractCalleeName(job.Uses)
		if name == "" {
			continue
		}
		calls++
		where := caller + " job " + jobName
		callee, ok := callees[name]
		if !ok {
			t.Errorf("%s calls %s, which does not exist", where, name)
			continue
		}
		granted := job.Permissions
		if granted == nil {
			granted = wf.Permissions
		}
		assertContractInputs(t, where, job, callee)
		assertContractSecrets(t, where, job, callee)
		assertContractPermissions(t, where, granted, callee, job.Uses)
	}
	return calls
}

func TestConsumerContractCallsMatchReusableWorkflows(t *testing.T) {
	root := repoRootForGuards(t)
	callees := contractCallees(t, root)
	// Reusable workflows call each other; a leaf calls none, so no minimum.
	for name := range callees {
		assertContractCaller(t, name, readRepoText(t, root, path.Join(contractWorkflowsDir, name)), callees)
	}
	callers := contractRenderedCallers(t)
	for _, smoke := range []string{contractSmokeWorkflow, contractDocsWorkflow} {
		callers[smoke] = readRepoText(t, root, path.Join(contractWorkflowsDir, smoke))
	}

	for caller, content := range callers {
		if assertContractCaller(t, caller, content, callees) == 0 {
			t.Errorf("%s calls no reusable workflow; this guard checked nothing", caller)
		}
	}
}

// TestConsumerContractRefFollowsReleaseMajor holds the ref and release line the
// generated CI asks for to the major of version.yaml, the version Golem releases,
// and with it the floating major tag, are cut from.
func TestConsumerContractRefFollowsReleaseMajor(t *testing.T) {
	var v struct {
		Major *int `yaml:"major"`
	}
	if err := yaml.Unmarshal([]byte(readRepoText(t, repoRootForGuards(t), "version.yaml")), &v); err != nil || v.Major == nil {
		t.Fatalf("version.yaml has no major: %v", err)
	}
	major := strconv.Itoa(*v.Major)
	if want := "v" + major; generators.ReusableCIRef != want {
		t.Errorf("ReusableCIRef = %q, want %q", generators.ReusableCIRef, want)
	}
	if want := major + "-latest"; generators.GolemVersionLine != want {
		t.Errorf("GolemVersionLine = %q, want %q", generators.GolemVersionLine, want)
	}
}

// TestConsumerContractRenderedRefs holds every ref the generated CI makes into
// a repository of the Golem owner to this repository at ReusableCIRef.
func TestConsumerContractRenderedRefs(t *testing.T) {
	for caller, content := range contractRenderedCallers(t) {
		refs := contractLiteralRefRe.FindAllStringSubmatch(content, -1)
		if len(refs) == 0 {
			t.Errorf("%s makes no ref into %s", caller, contractRepoPrefix)
		}
		for _, ref := range refs {
			if !strings.HasPrefix(ref[1], contractRepoPrefix) || ref[2] != generators.ReusableCIRef {
				t.Errorf("%s calls %s@%s, want a %s path at %s",
					caller, ref[1], ref[2], contractRepoPrefix, generators.ReusableCIRef)
			}
		}
	}
}

// TestConsumerContractTemplateRefsUseTheConstant reads the template sources, so
// a literal ref in a branch no render above takes is caught too.
func TestConsumerContractTemplateRefsUseTheConstant(t *testing.T) {
	root := repoRootForGuards(t)
	paths, err := filepath.Glob(filepath.Join(root, contractTemplatesDir, "*", "*.tmpl"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("found no templates (%v)", err)
	}
	found := 0
	for _, p := range paths {
		rel, err := filepath.Rel(root, p)
		if err != nil {
			t.Fatal(err)
		}
		for _, ref := range contractLiteralRefRe.FindAllStringSubmatch(readRepoText(t, root, rel), -1) {
			found++
			if ref[2] != contractRefTemplate {
				t.Errorf("%s calls %s at the literal ref %q, want %s", rel, ref[1], ref[2], contractRefTemplate)
			}
		}
	}
	if found == 0 {
		t.Fatal("no template calls into the Golem repository; this guard checked nothing")
	}
}

// TestConsumerContractDocsInheritsPermissions holds golem-docs.yaml to
// declaring no permissions: GitHub checks a nested job's permissions before its
// `if:`, so any block would fail a validate-only caller at startup. With no
// block to compare against, the deploying caller's grant is checked here.
func TestConsumerContractDocsInheritsPermissions(t *testing.T) {
	const docs = "golem-docs.yaml"
	root := repoRootForGuards(t)
	wf := parseContractWorkflow(t, docs, readRepoText(t, root, path.Join(contractWorkflowsDir, docs)))
	if wf.Permissions != nil {
		t.Errorf("%s declares top-level permissions %v", docs, wf.Permissions)
	}
	for name, job := range wf.Jobs {
		if job.Permissions != nil {
			t.Errorf("%s job %s declares permissions %v", docs, name, job.Permissions)
		}
	}

	deployGrant := map[string]string{"contents": "read", "pages": "write", "id-token": "write"}
	rendered := contractRenderedCallers(t)["documentation.yaml"]
	for name, job := range parseContractWorkflow(t, "documentation.yaml", rendered).Jobs {
		for scope, level := range deployGrant {
			if job.Permissions[scope] != level {
				t.Errorf("documentation.yaml job %s grants %s: %q, want %q", name, scope, job.Permissions[scope], level)
			}
		}
	}
}
