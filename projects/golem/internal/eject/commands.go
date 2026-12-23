package eject

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
)

// The seed bodies below are PROVISIONAL. The ownership sets (task names, order,
// Delegated/BuiltinDesc metadata) are owned by this package; the exact seeded
// command strings are finalised by the per-command packages (build, validate,
// deploy, publish). They are kept here so the engine is functional end-to-end
// and testable in isolation.

// Pinned validate seed bodies. validate-charts is shared with the build
// pipeline's pre-build validation, so both commands seed the SAME task body and
// resolve to the same override.
const (
	validateChartsSeed   = "desc: Validate Helm charts\ncmds:\n  - cmd: gol validate charts {{.SKIP_VALIDATION_ARG}} {{.VERBOSE_ARG}}"
	validateSecuritySeed = "desc: Run security scans\ncmds:\n  - cmd: gol validate security {{.VERBOSE_ARG}}"
)

// validateChartsStep is the shared "validate-charts" ownership step used by both
// the build and validate commands. Keeping it in one place guarantees the task
// name, seed body, and plan description stay consistent so an ejected task
// overrides the step in either pipeline.
func validateChartsStep() Step {
	return Step{
		Name:        "Validate charts",
		TaskName:    "validate-charts",
		BuiltinDesc: "gol validate charts",
		Seed:        validateChartsSeed,
	}
}

// CommandFor returns the fully-expanded ownership descriptor for a top-level
// command name, with dynamic members (build-<project>, stage-artifacts-<container>)
// expanded against repoRoot. An unknown name returns an error.
func CommandFor(name, repoRoot string) (Command, error) {
	switch name {
	case "build":
		return buildCommand(repoRoot)
	case "validate":
		return validateCommand(), nil
	case "deploy":
		return deployCommand(), nil
	case "publish":
		return publishCommand(), nil
	default:
		return Command{}, fmt.Errorf("%q is not an ejectable command", name)
	}
}

// EjectableCommands lists the top-level commands the engine supports.
func EjectableCommands() []string {
	return []string{"build", "validate", "deploy", "publish"}
}

// ---------- build ----------

// buildCommand expands the build ownership set against repoRoot. A projects/
// or images/ directory that exists but cannot be listed is an error: seeding
// from it would silently produce an empty build-projects.
func buildCommand(repoRoot string) (Command, error) {
	projects, err := ProjectDirs(repoRoot)
	if err != nil {
		return Command{}, err
	}
	stageSteps, err := stageArtifactsSteps(repoRoot)
	if err != nil {
		return Command{}, err
	}

	steps := []Step{
		validateChartsStep(),
		{
			Name:        "Build projects",
			TaskName:    "build-projects",
			Delegated:   true,
			BuiltinDesc: "build every project under " + layout.For(repoRoot).Projects + "/",
			Seed:        buildProjectsSeed(projects),
		},
	}

	for _, project := range projects {
		steps = append(steps, projectBuildStep(repoRoot, project))
	}

	steps = append(steps,
		Step{
			Name:        "Generate SBOM",
			TaskName:    "generate-sbom",
			BuiltinDesc: "builder.GenerateRepoSBOM",
			Seed:        "desc: Generate the repository SBOM\ncmds:\n  - cmd: gol build sbom --repo {{.VERBOSE_ARG}}",
		},
		Step{
			Name:        "Build charts",
			TaskName:    "build-charts",
			BuiltinDesc: "builder.BuildCharts",
			Seed:        "desc: Build Helm charts\ncmds:\n  - cmd: gol build charts --skip-validation {{.VERBOSE_ARG}}",
		},
	)

	steps = append(steps, stageSteps...)

	steps = append(steps, Step{
		Name:        "Build images",
		TaskName:    "build-images",
		BuiltinDesc: "builder.BuildAll",
		Seed:        "desc: Build container images\ncmds:\n  - cmd: gol build images {{.GENERATE_SBOM_ARG | default \"\"}} {{.VERBOSE_ARG}}",
	})

	return Command{
		Name:        "build",
		SiblingFile: "golem-build-tasks.yaml",
		IncludeKey:  "golem-build",
		Steps:       steps,
	}, nil
}

// buildProjectsSeed builds the aggregate build-projects task, delegating to each
// per-project build task.
func buildProjectsSeed(projects []string) string {
	if len(projects) == 0 {
		return "desc: Build all projects (no projects detected)\ncmds: []"
	}
	var b strings.Builder
	b.WriteString("desc: Build all projects\ncmds:")
	for _, p := range projects {
		_, _ = fmt.Fprintf(&b, "\n  - task: build-%s", p)
	}
	return b.String()
}

// projectBuildStep builds the Step for a single build-<project> task, seeding a
// `gol build <lang> <project>` command when the language is detected, or a
// provisional placeholder otherwise.
func projectBuildStep(repoRoot, project string) Step {
	projectDir := filepath.Join(repoRoot, layout.For(repoRoot).Projects, project)
	lang, _ := builder.DetectProjectLanguage(projectDir)

	var seed string
	if lang != builder.LanguageUnknown {
		seed = fmt.Sprintf("desc: Build %s project\ncmds:\n  - cmd: gol build %s %s {{.SKIP_VALIDATION_ARG}} {{.VERBOSE_ARG}}",
			project, string(lang), project)
	} else {
		seed = fmt.Sprintf("# Provisional placeholder: replace with the real build steps for %s.\ndesc: Build %s project\ncmds:\n  - cmd: |\n      echo \"Placeholder build for %s\"",
			project, project, project)
	}

	return Step{
		Name:        "Build " + project,
		TaskName:    "build-" + project,
		Delegated:   true,
		BuiltinDesc: fmt.Sprintf("gol build %s %s", languageOrPlaceholder(lang), project),
		Seed:        seed,
	}
}

// languageOrPlaceholder renders a language for plan output, or a placeholder token.
func languageOrPlaceholder(lang builder.BuildLanguage) string {
	if lang == builder.LanguageUnknown {
		return "<lang?>"
	}
	return string(lang)
}

// stageArtifactsSteps expands the stage-artifacts ownership set: the parent
// stage-artifacts task plus one stage-artifacts-<container> per container.
//
// The container directories are held to the same rules RenderPlan enforces
// (generators.ValidateContainerDirs), so eject refuses a repository that
// generate refuses instead of seeding a task name two containers share
// or one the section markers cannot carry.
func stageArtifactsSteps(repoRoot string) ([]Step, error) {
	containers, err := ContainerDirs(repoRoot)
	if err != nil {
		return nil, err
	}
	if err := generators.ValidateContainerDirs(repoRoot); err != nil {
		return nil, err
	}
	steps := []Step{{
		Name:        "Stage artifacts",
		TaskName:    "stage-artifacts",
		Delegated:   true,
		BuiltinDesc: "stage artifacts into container build contexts",
		Seed:        "desc: Stage artifacts into container build contexts",
	}}
	for _, container := range containers {
		steps = append(steps, Step{
			Name:        "Stage " + container,
			TaskName:    generators.StageArtifactsTaskName(container),
			Delegated:   true,
			BuiltinDesc: "stage artifacts for " + container,
			Seed:        fmt.Sprintf("desc: Stage artifacts for %s\ncmds: []", container),
		})
	}
	return steps, nil
}

// ---------- validate ----------

func validateCommand() Command {
	return Command{
		Name:        "validate",
		SiblingFile: "golem-validate-tasks.yaml",
		IncludeKey:  "golem-validate",
		Steps: []Step{
			validateChartsStep(),
			{
				Name:        "Security scans",
				TaskName:    "validate-security",
				BuiltinDesc: "gol validate security",
				Seed:        validateSecuritySeed,
			},
		},
	}
}

// ---------- deploy ----------

func deployCommand() Command {
	return Command{
		Name:        "deploy",
		SiblingFile: "golem-deploy-tasks.yaml",
		IncludeKey:  "golem-deploy",
		Steps: []Step{
			{
				Name:        "Build",
				TaskName:    "deploy-build",
				BuiltinDesc: "gol build (full pipeline)",
				Seed:        "desc: Build before deploy\ncmds:\n  - cmd: gol build",
			},
			{
				Name:        "Push images",
				TaskName:    "push-images",
				BuiltinDesc: "builder.PushAll",
				Seed:        "desc: Push container images to the cluster registries\ncmds:\n  - cmd: gol deploy images {{.CLUSTER_ARG}}",
			},
			{
				Name:        "Install charts",
				TaskName:    "install-charts",
				Delegated:   true,
				BuiltinDesc: "install Helm charts to the target cluster",
				Seed:        "desc: Install Helm charts to the target cluster\ncmds:\n  - cmd: gol deploy chart {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}}",
			},
			{
				Name:        "Test charts",
				TaskName:    "test-charts",
				Delegated:   true,
				BuiltinDesc: "run helm tests",
				Seed:        "desc: Run Helm tests for charts on the target cluster\ncmds:\n  - cmd: helm test {{.KUBE_CONTEXT_ARG}} {{.HELM_TIMEOUT_ARG}} {{.NAMESPACE_ARG}} --logs",
			},
		},
	}
}

// ---------- publish ----------

func publishCommand() Command {
	return Command{
		Name:        "publish",
		SiblingFile: "golem-publish-tasks.yaml",
		IncludeKey:  "golem-publish",
		Steps: []Step{
			{
				Name:        "Publish images",
				TaskName:    "publish-images",
				BuiltinDesc: "builder.PushAll",
				Seed:        "desc: Publish container images\ncmds:\n  - cmd: gol publish images {{.REGISTRY_ARG}} {{.VERBOSE_ARG}}",
			},
		},
	}
}
