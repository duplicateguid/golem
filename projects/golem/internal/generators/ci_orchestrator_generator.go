package generators

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"charm.land/huh/v2"
)

const (
	// ReusableCIRef is the ref the generated CI calls Golem's reusable workflows
	// and actions at: the floating major tag each Golem release moves. It
	// changes only with Golem's own major version, which its test holds it to.
	ReusableCIRef = "v1"
	// GolemVersionLine is the release line of gol the generated CI asks
	// setup-golem to install.
	GolemVersionLine = "1-latest"
	// ghcrHost is the only registry the reusable workflows publish images to.
	ghcrHost = "ghcr.io"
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
	return "Creates the thin ci.yaml entry point that calls the Golem\nCI reusable workflow (use `gol eject ci` for the full inline orchestration)."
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

	content, err := RenderThinCIWorkflowFor(root)
	if err != nil {
		return err
	}

	path := filepath.Join(root, ghWorkflowsDir, ciWorkflowFile)
	g.ReportNotices(root)
	PrintInfo("Generating ci.yaml orchestrator workflow")
	return WriteFileSkipKept(path, content)
}

// Render renders the ci.yaml orchestrator workflow to memory without writing.
func (g *CIOrchestratorGenerator) Render(root string) ([]RenderedFile, error) {
	content, err := RenderThinCIWorkflowFor(root)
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
// (Render) it expands the full inline orchestration from the detected
// repo shape; the repo then owns the result, which is excluded from drift. It is
// retained only as this escape hatch and is never the default generate output.
func (g *CIOrchestratorGenerator) RenderEject(root string) ([]RenderedFile, error) {
	content, err := g.renderFatCIWorkflow(DetectDefaultBranch(root))
	if err != nil {
		return nil, err
	}
	path := filepath.Join(ghWorkflowsDir, ciWorkflowFile)
	return []RenderedFile{
		newRenderedFile(path, []byte(content), WriteModeOverwriteGuarded, KindWorkflow),
	}, nil
}

// ReportNotices tells the user what the workflows generated for root did not
// take from the repository or the configuration as they stand: a fallback
// default branch and ignored docker remotes. Generate and eject call it; renders
// used for drift detection stay silent.
func (g *CIOrchestratorGenerator) ReportNotices(root string) {
	reportDefaultBranch(root)
	_, _, ignored := g.reusableRegistries()
	for _, remote := range ignored {
		PrintWarn(fmt.Sprintf("docker remote %q is ignored: the reusable workflow only publishes to %s",
			remote, ghcrNamespace(g.ctx.Vendor)))
	}
}

// reusableRegistries returns the configured prerelease and release docker
// remotes the reusable workflow can publish to, "" for any other, and the
// remotes it cannot.
func (g *CIOrchestratorGenerator) reusableRegistries() (prerelease, release string, ignored []string) {
	accept := func(remote string) string {
		registry, ok := ghcrRegistry(remote, g.ctx.Vendor)
		if !ok && remote != "" {
			ignored = append(ignored, remote)
		}
		return registry
	}
	configuredPrerelease, configuredRelease := dockerRegistryURLs()
	prerelease = accept(configuredPrerelease)
	release = accept(configuredRelease)
	return prerelease, release, ignored
}

// ghcrNamespace returns the ghcr.io path owner publishes under.
func ghcrNamespace(owner string) string {
	if owner == "" {
		owner = "<owner>"
	}
	return ghcrHost + "/" + strings.ToLower(owner)
}

// ghcrRegistry returns remote, without any scheme, as a lower-case
// ghcr.io/<owner>[/...] path. It reports false for a remote elsewhere or under
// another owner; an unknown owner ("") accepts any.
func ghcrRegistry(remote, owner string) (string, bool) {
	if _, rest, ok := strings.Cut(remote, "://"); ok {
		remote = rest
	}
	registry := strings.ToLower(strings.TrimRight(remote, "/"))
	segments := strings.Split(registry, "/")
	if len(segments) < 2 || segments[0] != ghcrHost || segments[1] == "" {
		return "", false
	}
	if owner != "" && !strings.EqualFold(segments[1], owner) {
		return "", false
	}
	return registry, true
}

// ---------- ci.yaml (loaded from embedded templates) ----------

var (
	// ciThinTmpl is the DEFAULT generate/render output (F7 / decision D1): a
	// thin single-entry wrapper that owns only the repo's on: triggers and calls
	// the Golem CI reusable workflow. All orchestration lives in that workflow,
	// so the wrapper is repo-shape-independent.
	ciThinTmpl = MustLoadTemplate("templates/workflows/ci.thin.yaml.tmpl")
	// ciOrchestratorTmpl is the fat six-job orchestrator, retained ONLY as the
	// `gol eject ci` output (F7 / decision D1b, T4). It is never the default.
	ciOrchestratorTmpl = MustLoadTemplate("templates/workflows/ci.yaml.tmpl")
)

// RenderThinCIWorkflow renders the DEFAULT thin ci.yaml for a repository whose
// default branch is unknown, which triggers on fallbackDefaultBranch.
func RenderThinCIWorkflow() (string, error) {
	return renderThinCIWorkflow(fallbackDefaultBranch)
}

// RenderThinCIWorkflowFor renders the DEFAULT thin ci.yaml (F7 / decision D1)
// for the repository at root, triggering on its default branch. It is
// otherwise repo-shape independent, so it needs no WizardContext. The fat->thin
// CI migration recognizer uses it to produce the migration target bytes.
func RenderThinCIWorkflowFor(root string) (string, error) {
	return renderThinCIWorkflow(DetectDefaultBranch(root))
}

// renderThinCIWorkflow renders the thin ci.yaml triggering on defaultBranch.
func renderThinCIWorkflow(defaultBranch string) (string, error) {
	return RenderTemplate("ci.thin.yaml", ciThinTmpl, struct {
		DefaultBranch    string
		ReusableCIRef    string
		GolemVersionLine string
	}{
		DefaultBranch:    yamlScalar(defaultBranch),
		ReusableCIRef:    ReusableCIRef,
		GolemVersionLine: GolemVersionLine,
	})
}

// renderFatCIWorkflow renders the fat orchestrator ci.yaml content, triggering
// on defaultBranch, from the detected context without touching the filesystem.
// It backs RenderEject only.
//
// The rendered job set is repo-shape dependent, and one invariant follows from
// that: publish_release must depend on build_docker exactly when
// build_docker is emitted. build_docker is the sole producer of the
// `sbom-images` artifact the release job downloads, but it is emitted only for
// repos that have containers, so naming it unconditionally would make GitHub
// reject the whole workflow for every container-less consumer. The template
// keeps the two in step structurally rather than by repeating the condition —
// see the comment at the head of templates/workflows/ci.yaml.tmpl.
func (g *CIOrchestratorGenerator) renderFatCIWorkflow(defaultBranch string) (string, error) {
	prereleaseRegistry, releaseRegistry, _ := g.reusableRegistries()
	shape := newRepoShape(g.ctx, g.dockerDependencies(), prereleaseRegistry, releaseRegistry)

	data := struct {
		HasProjects         bool
		HasContainers       bool
		HasCharts           bool
		DockerNeedsProjects bool
		DefaultBranch       string
		ReusableCIRef       string
		GolemVersionLine    string
		ImageRegistry       string
	}{
		HasProjects:         shape.HasProjects,
		HasContainers:       shape.HasContainers,
		HasCharts:           shape.HasCharts,
		DockerNeedsProjects: shape.DockerNeedsProjects,
		DefaultBranch:       yamlScalar(defaultBranch),
		ReusableCIRef:       ReusableCIRef,
		GolemVersionLine:    GolemVersionLine,
		ImageRegistry:       imageRegistryExpr(shape.PrereleaseRegistry, shape.ReleaseRegistry),
	}

	return RenderTemplate(ciWorkflowFile, ciOrchestratorTmpl, data)
}

// imageRegistryExpr returns the workflow expression choosing the image registry
// by version kind from the docker remotes it can use, or "" when there are
// none. An empty result of the expression selects the reusable workflow's
// own default registry.
func imageRegistryExpr(prerelease, release string) string {
	const (
		whenRelease    = "needs.set_version.outputs.is_release == 'true'"
		whenPrerelease = "needs.set_version.outputs.is_release != 'true'"
		expr           = "${{ %s && %s || %s }}"
		none           = ""
	)
	switch {
	case release != none && prerelease != none:
		return fmt.Sprintf(expr, whenRelease, expressionString(release), expressionString(prerelease))
	case release != none:
		return fmt.Sprintf(expr, whenRelease, expressionString(release), expressionString(none))
	case prerelease != none:
		return fmt.Sprintf(expr, whenPrerelease, expressionString(prerelease), expressionString(none))
	default:
		return none
	}
}

// expressionString quotes s as a GitHub expression string literal.
func expressionString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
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
