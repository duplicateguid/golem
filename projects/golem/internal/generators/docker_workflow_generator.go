package generators

import (
	"fmt"
	"path/filepath"
	"sort"

	"charm.land/huh/v2"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
)

// getDockerRemoteFn is a package-level variable for testability.
var getDockerRemoteFn = config.GetDockerRemote

// DockerWorkflowGenerator collects the many-to-many artifact mapping between
// containers and projects for the CI orchestrator.
type DockerWorkflowGenerator struct {
	ctx       *WizardContext
	confirmed bool
}

// NewDockerWorkflowGenerator creates a DockerWorkflowGenerator.
func NewDockerWorkflowGenerator(ctx *WizardContext) *DockerWorkflowGenerator {
	return &DockerWorkflowGenerator{ctx: ctx}
}

func (g *DockerWorkflowGenerator) Name() string { return "Build Containers" }

func (g *DockerWorkflowGenerator) Description() string {
	return "Configures container image builds in ci.yaml with artifact staging\nsupport."
}

func (g *DockerWorkflowGenerator) Requires() []string { return []string{"CI Orchestrator"} }

func (g *DockerWorkflowGenerator) Detect(root string) bool {
	return DirExists(filepath.Join(root, layout.For(root).Images)) && len(g.ctx.Containers) > 0
}

func (g *DockerWorkflowGenerator) SetConfirmed(v bool) { g.confirmed = v }

func (g *DockerWorkflowGenerator) Prompt() error {
	if !g.confirmed {
		err := huh.NewConfirm().
			Title("Generate Docker build workflow?").
			Description("Configures ci.yaml with container build support.").
			Affirmative("Yes").
			Negative("Skip").
			Value(&g.confirmed).
			WithTheme(GolemTheme()).
			Run()
		if err != nil || !g.confirmed {
			return err
		}
	}

	// Only ask about artifact mapping if there are projects to map
	if len(g.ctx.Projects) == 0 {
		return nil
	}

	// Build huh.MultiSelect options from project names
	totalContainers := len(g.ctx.Containers)
	for i, container := range g.ctx.Containers {
		PrintArtifactProgress(i+1, totalContainers)

		options := make([]huh.Option[string], 0, len(g.ctx.Projects))
		for _, p := range g.ctx.Projects {
			options = append(options, huh.NewOption(p, p))
		}

		var selected []string
		err := huh.NewMultiSelect[string]().
			Title(fmt.Sprintf("Which project artifacts does '%s' require?", container)).
			Description("Select all projects whose build artifacts this container needs. Leave empty if none.").
			Options(options...).
			Value(&selected).
			WithTheme(GolemTheme()).
			Run()
		if err != nil {
			return err
		}
		if len(selected) > 0 {
			sort.Strings(selected)
			g.ctx.Mapping[container] = selected
		}
	}

	return nil
}

func (g *DockerWorkflowGenerator) Generate(root string) error {
	return nil
}

// dockerRegistryURLs returns the URLs of the configured prerelease and release
// docker remotes, each "" when that remote is not configured.
func dockerRegistryURLs() (string, string) {
	var prereleaseRegistry, releaseRegistry string

	if remote, err := getDockerRemoteFn("prerelease"); err == nil {
		prereleaseRegistry = remote.URL
	}
	if remote, err := getDockerRemoteFn("release"); err == nil {
		releaseRegistry = remote.URL
	}
	return prereleaseRegistry, releaseRegistry
}
