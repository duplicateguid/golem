package generators

import (
	"path/filepath"
	"sort"

	"charm.land/huh/v2"
	"github.com/duplicateguid/golem/projects/golem/internal/builder"
)

const (
	// ReusableActionsVersion is the pinned ref of the externalized orion-actions
	// reusable actions the generated CI references. orion-actions moved to a 2.x
	// line and left its floating v1 tag stale, so this is pinned at @v2 to keep
	// generated repos on the live line. It is exported so the
	// `gol preflight` report can surface which orion refs Golem emits.
	// It is the sole orion-actions reference in the template set (the fat/eject
	// ci.yaml's golem-version call); the thin default has no orion-actions ref.
	//
	// Renovate tracks this pin through the annotation below and proposes the
	// next floating major tag (v3, …) as its own pull request. It
	// versions independently of ReusableWorkflowsVersion; never bump the two in
	// lockstep.
	// renovate: datasource=github-tags packageName=duplicateguid/orion-actions versioning=regex:^v(?<major>\d+)$
	ReusableActionsVersion = "v2"
	// ReusableWorkflowsVersion is the pinned ref (@4-latest) of the externalized
	// orion-workflows reusable workflows the generated CI references. orion-workflows
	// publishes a floating `<major>-latest` tag per major line; this pins the line
	// that runs on the current golem runner image. Exported for the same preflight
	// version-surfacing reason. Renovate tracks it independently of
	// ReusableActionsVersion, as its own pull request, and proposes the
	// next floating major.
	// renovate: datasource=github-tags packageName=duplicateguid/orion-workflows versioning=regex:^(?<major>\d+)-latest$
	ReusableWorkflowsVersion = "4-latest"
	// ThinCIRunnerImageTag is the golem runner image tag the thin ci.yaml
	// passes to the single-entry meta-workflow. The tag is the version
	// contract: it carries the CLI together with the aqua-pinned toolchain and the
	// baked private `mintaka`. Without it the meta-workflow falls back to its own
	// default image, whose CLI need not match the generated workflow.
	ThinCIRunnerImageTag = "1-latest"
)

// CIOrchestratorGenerator creates the ci.yaml orchestrator workflow.
type CIOrchestratorGenerator struct {
	ctx       *WizardContext
	confirmed bool
}

// NewCIOrchestratorGenerator creates a CIOrchestratorGenerator.
func NewCIOrchestratorGenerator(ctx *WizardContext) *CIOrchestratorGenerator {
	return &CIOrchestratorGenerator{ctx: ctx}
}

func (g *CIOrchestratorGenerator) Name() string { return "CI Orchestrator" }

func (g *CIOrchestratorGenerator) Description() string {
	return "Creates the thin ci.yaml entry point that calls the orion-workflows\nCI meta-workflow (use `gol eject ci` for the full inline orchestration)."
}

func (g *CIOrchestratorGenerator) Requires() []string {
	var deps []string
	if len(g.ctx.Projects) > 0 {
		deps = append(deps, "Build Projects")
	}
	if len(g.ctx.Containers) > 0 {
		deps = append(deps, "Build Containers")
	}
	if len(g.ctx.Charts) > 0 {
		deps = append(deps, "Build Helm Charts")
	}
	return deps
}

func (g *CIOrchestratorGenerator) Detect(_ string) bool { return true }

func (g *CIOrchestratorGenerator) SetConfirmed(v bool) { g.confirmed = v }

func (g *CIOrchestratorGenerator) Prompt() error {
	if g.confirmed {
		return nil
	}
	return huh.NewConfirm().
		Title("Generate CI orchestrator workflow?").
		Description("Creates ci.yaml orchestrator.").
		Affirmative("Yes").
		Negative("Skip").
		Value(&g.confirmed).
		WithTheme(GolemTheme()).
		Run()
}

func (g *CIOrchestratorGenerator) Generate(root string) error {
	if !g.confirmed {
		return nil
	}

	content, err := g.renderCIWorkflow()
	if err != nil {
		return err
	}

	path := filepath.Join(root, ghWorkflowsDir, ciWorkflowFile)
	PrintInfo("Generating ci.yaml orchestrator workflow")
	return WriteFileSkipKept(path, content)
}

// Render renders the ci.yaml orchestrator workflow to memory without writing.
func (g *CIOrchestratorGenerator) Render(_ string) ([]RenderedFile, error) {
	content, err := g.renderCIWorkflow()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(ghWorkflowsDir, ciWorkflowFile)
	return []RenderedFile{
		newRenderedFile(path, []byte(content), WriteModeOverwriteGuarded, KindWorkflow),
	}, nil
}

// RenderEject renders the fat six-job orchestrator ci.yaml — the
// `gol eject ci` output (F7 / decisions D1a-D1b, T4). Unlike the thin default
// (renderCIWorkflow) it expands the full inline orchestration from the detected
// repo shape; the repo then owns the result, which is excluded from drift. It is
// retained only as this escape hatch and is never the default generate output.
func (g *CIOrchestratorGenerator) RenderEject(_ string) ([]RenderedFile, error) {
	content, err := g.renderFatCIWorkflow()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(ghWorkflowsDir, ciWorkflowFile)
	return []RenderedFile{
		newRenderedFile(path, []byte(content), WriteModeOverwriteGuarded, KindWorkflow),
	}, nil
}

// ---------- ci.yaml (loaded from embedded templates) ----------

var (
	// ciThinTmpl is the DEFAULT generate/render output (F7 / decision D1): a
	// thin single-entry wrapper that owns only the repo's on: triggers and calls
	// the orion-workflows CI meta-workflow. All orchestration lives in the
	// meta-workflow, so the wrapper is repo-shape-independent.
	ciThinTmpl = MustLoadTemplate("templates/workflows/ci.thin.yaml.tmpl")
	// ciOrchestratorTmpl is the fat six-job orchestrator, retained ONLY as the
	// `gol eject ci` output (F7 / decision D1b, T4). It is never the default.
	ciOrchestratorTmpl = MustLoadTemplate("templates/workflows/ci.yaml.tmpl")
)

// renderCIWorkflow renders the DEFAULT thin ci.yaml content. The thin wrapper is
// repo-shape-independent — it owns only the on: triggers and a single meta-call
// job — so it needs no project/container/chart detection, only the Renovate-owned
// meta-workflow pin.
func (g *CIOrchestratorGenerator) renderCIWorkflow() (string, error) {
	return RenderThinCIWorkflow()
}

// RenderThinCIWorkflow renders the DEFAULT thin ci.yaml content (F7 / decision
// D1). It is repo-shape independent — the thin wrapper owns only the on:
// triggers and a single meta-call job — so it needs no WizardContext, only the
// floating orion-workflows major tag and the runner image tag. The fat→thin CI migration recognizer
// uses it to produce the migration target bytes (stamped ci-schema=2).
func RenderThinCIWorkflow() (string, error) {
	return RenderTemplate("ci.thin.yaml", ciThinTmpl, struct {
		ReusableWorkflowsVersion string
		RunnerImageTag           string
	}{
		ReusableWorkflowsVersion: ReusableWorkflowsVersion,
		RunnerImageTag:           ThinCIRunnerImageTag,
	})
}

// runnerImageName is the runner container the generated ci.yaml runs jobs in,
// relative to builder.ImageRegistryPrefix.
const runnerImageName = "golem-runner"

// renderFatCIWorkflow renders the fat orchestrator ci.yaml content from the
// detected context without touching the filesystem. It backs RenderEject only.
//
// The rendered job set is repo-shape dependent, and one invariant follows from
// that: publish_release must depend on build_docker exactly when
// build_docker is emitted. build_docker is the sole producer of the
// `sbom-images` artifact the release job downloads, but it is emitted only for
// repos that have containers, so naming it unconditionally would make GitHub
// reject the whole workflow for every container-less consumer. The template
// keeps the two in step structurally rather than by repeating the condition —
// see the comment at the head of templates/workflows/ci.yaml.tmpl.
func (g *CIOrchestratorGenerator) renderFatCIWorkflow() (string, error) {
	dockerDeps := g.dockerDependencies()
	prereleaseRegistry, releaseRegistry := dockerRegistryURLs()
	shape := newRepoShape(g.ctx, dockerDeps, prereleaseRegistry, releaseRegistry)

	data := struct {
		HasProjects                bool
		HasContainers              bool
		HasCharts                  bool
		DockerNeedsProjects        bool
		DockerDeps                 []string
		MajorVersion               string
		RunnerImage                string
		ReusableActionsVersion     string
		ReusableWorkflowsVersion   string
		PrereleaseRegistry         string
		ReleaseRegistry            string
		OverridePrereleaseRegistry bool
		OverrideReleaseRegistry    bool
	}{
		HasProjects:                shape.HasProjects,
		HasContainers:              shape.HasContainers,
		HasCharts:                  shape.HasCharts,
		DockerNeedsProjects:        shape.DockerNeedsProjects,
		DockerDeps:                 dockerDeps,
		MajorVersion:               g.ctx.MajorVersion,
		RunnerImage:                builder.ImageRegistryPrefix + runnerImageName,
		ReusableActionsVersion:     ReusableActionsVersion,
		ReusableWorkflowsVersion:   ReusableWorkflowsVersion,
		PrereleaseRegistry:         prereleaseRegistry,
		ReleaseRegistry:            releaseRegistry,
		OverridePrereleaseRegistry: shape.PrereleaseRegistry != "",
		OverrideReleaseRegistry:    shape.ReleaseRegistry != "",
	}

	return RenderTemplate(ciWorkflowFile, ciOrchestratorTmpl, data)
}

// dockerDependencies returns a deduplicated sorted list of project names
// that at least one container depends on (from the artifact mapping).
func (g *CIOrchestratorGenerator) dockerDependencies() []string {
	seen := map[string]bool{}
	var deps []string
	for _, projects := range g.ctx.Mapping {
		for _, p := range projects {
			if !seen[p] {
				seen[p] = true
				deps = append(deps, p)
			}
		}
	}
	sort.Strings(deps)
	return deps
}
