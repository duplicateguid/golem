package generators

import (
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
)

// RepoShape is the machine-readable summary of a repository's build surface.
// Its fields (and their kebab-case JSON keys) are a stable CI API surface:
// the `gol ci detect` command emits them verbatim and the golem-ci reusable
// workflow consumes them, so the key names, ordering and value shapes must
// not change without a coordinated cross-repo update.
//
// The registry fields hold the URL of the configured prerelease and release
// docker remotes, or the empty string when a remote is not configured, in which
// case ci.yaml passes no override for it. HelmChartsDir is the directory the
// charts are in (internal/layout), which the reusable workflows look at for
// generated chart files.
type RepoShape struct {
	HasProjects         bool   `json:"has-projects"`
	HasContainers       bool   `json:"has-containers"`
	HasCharts           bool   `json:"has-charts"`
	DockerNeedsProjects bool   `json:"docker-needs-projects"`
	PrereleaseRegistry  string `json:"prerelease-registry"`
	ReleaseRegistry     string `json:"release-registry"`
	HelmChartsDir       string `json:"helm-charts-dir"`
}

// DetectRepoShape scans the repository at root and returns its RepoShape,
// reusing the same detection signals that drive ci.yaml generation
// (project/container/chart presence, container→project dependencies and the
// configured docker registry overrides). It never touches the filesystem for
// writes and tolerates a missing images/ directory.
func DetectRepoShape(root string) RepoShape {
	ctx := NewWizardContext(root)
	loadArtifactMapping(ctx)
	dockerDeps := NewCIOrchestratorGenerator(ctx).dockerDependencies()
	prereleaseRegistry, releaseRegistry := dockerRegistryURLs()
	return newRepoShape(ctx, dockerDeps, prereleaseRegistry, releaseRegistry)
}

// newRepoShape is the single place the RepoShape signals are derived, shared by
// DetectRepoShape and the ci.yaml orchestrator so the detection logic is never
// re-implemented.
func newRepoShape(ctx *WizardContext, dockerDeps []string, prereleaseRegistry, releaseRegistry string) RepoShape {
	return RepoShape{
		HasProjects:         len(ctx.Projects) > 0,
		HasContainers:       len(ctx.Containers) > 0,
		HasCharts:           len(ctx.Charts) > 0,
		DockerNeedsProjects: len(dockerDeps) > 0,
		PrereleaseRegistry:  prereleaseRegistry,
		ReleaseRegistry:     releaseRegistry,
		HelmChartsDir:       ctx.dirs().HelmCharts,
	}
}

// loadArtifactMapping populates ctx.Mapping from the golem.depends-on labels on
// container Dockerfiles so DockerNeedsProjects reflects the repository's real
// container→project dependencies without an interactive wizard. A missing or
// unreadable images/ directory yields an empty mapping.
func loadArtifactMapping(ctx *WizardContext) {
	images, err := builder.DiscoverDockerfiles(filepath.Join(ctx.Root, ctx.dirs().Images))
	if err != nil {
		return
	}
	for _, img := range images {
		if len(img.DependsOn) > 0 {
			ctx.Mapping[img.Name] = img.DependsOn
		}
	}
}
