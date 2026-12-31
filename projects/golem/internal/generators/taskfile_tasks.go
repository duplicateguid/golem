package generators

import (
	"fmt"
	"path/filepath"
	"sort"

	"udit.ca/golem/internal/builder"
)

// ---------- required task definitions ----------

type requiredTask struct {
	name    string
	yaml    string
	section string // section divider to emit before this task (empty = none)
}

func (g *TaskfileGenerator) requiredTasks() []requiredTask {
	var tasks []requiredTask

	hasProjects := len(g.ctx.Projects) > 0

	// default + build tasks are only useful when projects exist.
	if hasProjects {
		tasks = append(tasks, requiredTask{name: "default", yaml: g.defaultTaskYAML()})

		// Per-project build tasks
		firstBuild := true
		for _, project := range g.ctx.Projects {
			rt := requiredTask{
				name: "build-" + project,
				yaml: g.projectBuildTaskYAML(project),
			}
			if firstBuild {
				rt.section = sectionBuild
				firstBuild = false
			}
			tasks = append(tasks, rt)
		}

		// Aggregate build-projects task
		tasks = append(tasks, requiredTask{
			name: "build-projects",
			yaml: g.buildProjectsTaskYAML(),
		})
	}

	// Install charts task (only if charts exist)
	if len(g.ctx.Charts) > 0 {
		tasks = append(tasks, requiredTask{name: "install-charts", yaml: g.installChartsTaskYAML(), section: sectionCharts})
		tasks = append(tasks, requiredTask{name: "test-charts", yaml: g.testChartsTaskYAML()})
	}

	// Per-container stage-artifacts tasks + parent fan-out.
	// Two sources of staging needs:
	// 1. ArtifactMapping: container depends on project build outputs (from depends-on label)
	// 2. Dockerfile analysis: COPY/ADD references files outside the build context
	stagingContainers := g.detectStagingNeeds()
	if len(stagingContainers) > 0 {
		containers := make([]string, 0, len(stagingContainers))
		for c := range stagingContainers {
			containers = append(containers, c)
		}
		sort.Strings(containers)

		firstStage := true
		for _, container := range containers {
			rt := requiredTask{
				name: StageArtifactsTaskName(container),
				yaml: stagingContainers[container],
			}
			if firstStage {
				rt.section = sectionStage
				firstStage = false
			}
			tasks = append(tasks, rt)
		}
		tasks = append(tasks, requiredTask{
			name: "stage-artifacts",
			yaml: g.stageArtifactsParentTaskYAMLFrom(containers),
		})
	} else if len(g.ctx.Containers) > 0 {
		// Containers exist but no staging needs were detected (no artifact
		// mapping and no external COPY/ADD sources).  Generate a simple
		// no-op stage-artifacts task so `gol build images` works.
		tasks = append(tasks, requiredTask{
			name:    "stage-artifacts",
			yaml:    stageArtifactsNoopYAML,
			section: sectionStage,
		})
	}

	// Utility tasks — only needed when projects exist.
	if hasProjects {
		tasks = append(tasks,
			requiredTask{name: "clean-project", yaml: cleanProjectTaskYAML, section: sectionUtility},
			requiredTask{name: "clean-projects", yaml: cleanProjectsTaskYAML},
		)
	}

	return tasks
}

// defaultTaskYAML returns the YAML for the default task. It always
// delegates to build-projects so that `gol deploy` works out of
// the box — the build-projects task itself is a no-op when no
// projects are detected.
func (g *TaskfileGenerator) defaultTaskYAML() string {
	return "cmds:\n  - task: build-projects"
}

func (g *TaskfileGenerator) buildProjectsTaskYAML() string {
	if len(g.ctx.Projects) == 0 {
		return "desc: Build all projects\ncmds:\n  - cmd: 'echo \"No projects detected — nothing to build. Run gol generate to configure projects.\"'"
	}
	// Use deps so the per-project builds run in parallel. Each build-<project>
	// task cleans its own artifacts via its clean-project dependency, so no
	// aggregate clean-projects step is needed here.
	deps := "\ndeps:"
	for _, project := range g.ctx.Projects {
		deps += fmt.Sprintf("\n  - build-%s", project)
	}

	return fmt.Sprintf("desc: Build all projects%s", deps)
}

// ---------- YAML snippets for individual tasks ----------

// Note: the default task YAML is now generated dynamically by
// defaultTaskYAML() so it can point directly at build-projects when
// projects are present.

// ── Section divider constants ──────────────────────────────────────────

const (
	sectionBuild   = "─── Build Tasks ────────────────────────────────────────────"
	sectionStage   = "─── Stage Tasks ────────────────────────────────────────────"
	sectionUtility = "─── Utility Tasks ──────────────────────────────────────────"
	sectionCharts  = "─── Chart Tasks ────────────────────────────────────────────"
)

// projectBuildTaskYAML returns the YAML for a single build-<project> task.
// When the project's language is auto-detected it calls `gol build <lang>`
// directly; otherwise it falls back to a TODO placeholder the user must edit.
func (g *TaskfileGenerator) projectBuildTaskYAML(project string) string {
	projectDir := filepath.Join(g.ctx.Root, g.ctx.dirs().Projects, project)
	if lang, _ := builder.DetectProjectLanguage(projectDir); lang != builder.LanguageUnknown {
		return fmt.Sprintf(buildProjectGolemYAML, project, string(lang))
	}
	return fmt.Sprintf(buildProjectPlaceholderYAML, project, project)
}

// buildProjectGolemYAML builds a project by delegating to `gol build
// <lang> <project>`. %[1]s is the project name, %[2]s is the build language.
// The drop-in SKIP_VALIDATION_ARG / VERBOSE_ARG vars are forwarded so
// `gol build` honours them.
const buildProjectGolemYAML = `# Managed by golem — builds with ` + "`gol build %[2]s`" + `. Customize if needed.
desc: "Build %[1]s project"
cmds:
  - task: clean-project
    vars:
      PROJECT_NAME: %[1]s
  - cmd: gol build %[2]s %[1]s {{.SKIP_VALIDATION_ARG}} {{.VERBOSE_ARG}}`

const buildProjectPlaceholderYAML = `# TODO(golem): Replace the echo commands below with your actual build steps.
# Copy all required build outputs to artifacts/projects/%[2]s/
#
# For Go projects, use:
#   gol build go %[2]s {{.SKIP_VALIDATION_ARG}}
# For Python projects, use:
#   gol build python %[2]s {{.SKIP_VALIDATION_ARG}}
# For Blood projects, use:
#   gol build blood %[2]s {{.SKIP_VALIDATION_ARG}}
# For pnpm/Node projects, use:
#   gol build pnpm %[2]s {{.SKIP_VALIDATION_ARG}}
# When invoked with a positional project name (e.g. "gol build go %[2]s"), the coverage path prefix
# is auto-inferred from that name; you can also set it explicitly via --coverage-path-prefix.
desc: "Build %[1]s project"
cmds:
  - task: clean-project
    vars:
      PROJECT_NAME: %[2]s
  - cmd: |
      echo "TODO: implement build for %[2]s"
      echo "You must copy all required build outputs to artifacts/projects/%[2]s/"`

const cleanProjectTaskYAML = `# Managed by golem — safe to customize if needed.
desc: Clean artifacts for a specific project
requires:
  vars: [PROJECT_NAME]
cmds:
  - cmd: |
      rm -rf artifacts/projects/{{.PROJECT_NAME}}
      mkdir -p artifacts/projects/{{.PROJECT_NAME}}
    silent: true`

const cleanProjectsTaskYAML = `# Managed by golem — safe to customize if needed.
desc: Clean all project artifacts
cmds:
  - cmd: rm -rf artifacts/projects
    silent: true`

// yamlTaskListItem starts one item of a list nested under a task key (a
// `deps:` or `cmds:` entry) in the task YAML the generator assembles.
const yamlTaskListItem = "\n  - "

// installChartsCmdFormat is the per-chart command line the install-charts task
// runs. It is a single named constant because the generated task is the only
// route by which 'gol deploy charts' and the root 'gol deploy' reach
// per-chart override resolution: PROFILE_ARG carries --profile down to
// 'gol deploy chart', which is the one place chartprofile.Resolve is called.
// NAMESPACE_ARG does the same for --namespace and --create-namespace.
// Drop an argument here and the plural and root surfaces silently stop honouring
// that flag while still exiting 0.
const installChartsCmdFormat = "gol deploy chart %s {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}"

// testChartsCmdFormat is the per-chart command line the test-charts task runs.
// It carries no PROFILE_ARG: overrides apply when a chart is installed, and
// 'gol test chart' runs against what is already deployed. It does carry
// NAMESPACE_ARG, because a release installed into a namespace is only found by
// a test that looks there.
const testChartsCmdFormat = "gol test chart %s {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}"

func (g *TaskfileGenerator) installChartsTaskYAML() string {
	charts := make([]string, len(g.ctx.Charts))
	copy(charts, g.ctx.Charts)
	sort.Strings(charts)

	yamlString := ""
	if len(charts) > 1 {
		yamlString += "# TODO: Please re-order the chart installs as applicable to your component.\n"
	}
	yamlString += "desc: Install Helm charts to the target cluster\ncmds:"
	for _, chart := range charts {
		yamlString += yamlTaskListItem + fmt.Sprintf(installChartsCmdFormat, chart)
	}
	return yamlString
}

func (g *TaskfileGenerator) testChartsTaskYAML() string {
	charts := make([]string, len(g.ctx.Charts))
	copy(charts, g.ctx.Charts)
	sort.Strings(charts)

	yamlString := ""
	if len(charts) > 1 {
		yamlString += "# TODO: Please re-order the chart tests as applicable to your component.\n"
	}
	yamlString += "desc: Run Helm tests for charts on the target cluster\ncmds:"
	for _, chart := range charts {
		yamlString += yamlTaskListItem + fmt.Sprintf(testChartsCmdFormat, chart)
	}
	return yamlString
}
