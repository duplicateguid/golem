package build

import (
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
	"github.com/duplicateguid/golem/projects/golem/internal/live"
)

// Names of the build steps in the live tree.
const (
	stepValidateCharts = "Validate Helm charts"
	stepBuildProjects  = "Build projects"
	stepRepoSBOM       = "Generate SBOM"
	stepBuildCharts    = "Build Helm charts"
	stepBuildImages    = "Build container images"
)

// PlanFullBuild lists the steps [RunFullBuild] will run, for the live tree. The
// deploy command announces them together with its own.
func PlanFullBuild(workDir string, skipValidation, genSBOM bool) []live.StepPlan {
	app := applicabilityFor(workDir, skipValidation, genSBOM)
	all := []struct {
		name, task string
		items      func() []live.ItemPlan
	}{
		{stepValidateCharts, taskValidateCharts, nil},
		{stepBuildProjects, taskBuildProjects, func() []live.ItemPlan {
			names, err := listProjectDirs(workDir)
			if err != nil {
				return nil
			}
			return projectItems(workDir, names)
		}},
		{stepRepoSBOM, generateSBOMName, nil},
		{stepBuildCharts, taskBuildCharts, nil},
		{stepBuildImages, taskBuildImages, func() []live.ItemPlan { return imageItems(containerDir) }},
	}
	var plan []live.StepPlan
	for _, s := range all {
		if app.skipReasonFor(s.task) != "" {
			continue
		}
		p := live.StepPlan{Name: s.name}
		// An overriding task does the work its own way, so what it will
		// build is not known.
		if s.items != nil && !ejectcli.Overridden(workDir, s.task) {
			p.Items = s.items()
		}
		plan = append(plan, p)
	}
	return plan
}

// imageItems lists the images under dir. The build reports a directory it
// cannot read, so the plan does not.
func imageItems(dir string) []live.ItemPlan {
	images, err := discoverDockerfilesFn(dir)
	if err != nil {
		return nil
	}
	return builder.ImageItems(images, builder.BuildImagesCommand)
}

func projectItems(workDir string, names []string) []live.ItemPlan {
	return namedItems(names, live.KindProject, filepath.Join(workDir, layout.For(workDir).Projects), "gol build projects")
}

// namedItems lists items that each have a directory of their name under parent.
// retry is the command that takes such a name.
func namedItems(names []string, kind, parent, retry string) []live.ItemPlan {
	items := make([]live.ItemPlan, len(names))
	for i, name := range names {
		items[i] = live.ItemPlan{Kind: kind, Name: name, Dir: filepath.Join(parent, name), Retry: retry + " " + name}
	}
	return items
}
