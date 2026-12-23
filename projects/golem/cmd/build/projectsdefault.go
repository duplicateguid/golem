package build

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
	"github.com/duplicateguid/golem/projects/golem/internal/live"
	"github.com/duplicateguid/golem/projects/golem/internal/runreport"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/validate"

	"github.com/spf13/cobra"
)

// buildProjectByLangFn dispatches the language-default build for a single
// project. It is a package var so tests can stub the actual build.
var buildProjectByLangFn = defaultBuildProjectByLang

// projectsSkipReason returns a human-readable reason when the build-projects
// step should be gracefully skipped — i.e. there is nothing to build because
// projects/ is absent or contains no project subdirectories. An empty string
// means there are projects to build.
func projectsSkipReason(workDir string) string {
	dir := layout.For(workDir).Projects
	if hasSubdirsFn(filepath.Join(workDir, dir)) {
		return ""
	}
	return "No projects to build — " + emptyDirReason(dir) + "; skipping project build."
}

// listProjectDirs returns the sorted names of the immediate subdirectories of
// projects/ under workDir. A missing projects/ directory yields an empty slice
// and no error; the caller decides whether that is a graceful skip.
func listProjectDirs(workDir string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(workDir, layout.For(workDir).Projects))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// runBuildProjects resolves the aggregate build-projects step. It gracefully
// skips (non-error) when there are no projects, runs an overriding
// build-projects task when one is defined, and otherwise builds every detected
// project via its language default. The skip reason is threaded into the
// resolver so the step is recorded as skipped rather than executed.
func runBuildProjects(runner *taskrunner.TaskRunner, workDir string, skipValidation bool) error {
	skip := projectsSkipReason(workDir)
	if skip != "" {
		cmdlog.Println(skip)
		return ejectcli.RunStepSkippable(workDir, "build-projects", skip, nil, func() error { return nil })
	}
	cmdlog.Println("Building projects...")
	var runTask func(string) error
	if runner != nil {
		runTask = func(t string) error {
			if err := runBuildTask(runner, t, skipValidation); err != nil {
				return fmt.Errorf("failed to build projects: %w", err)
			}
			return nil
		}
	}
	return ejectcli.RunStep(workDir, "build-projects", runTask, func() error {
		return buildProjectsDefault(workDir)
	})
}

// buildNamedProjects builds an explicit set of named projects. Each project is
// resolved through the build-<name> step: an overriding build-<name> task wins,
// otherwise the project is built via its detected language default. On failure
// it names the projects it therefore never reached before returning the error.
func buildNamedProjects(runner *taskrunner.TaskRunner, workDir string, names []string) error {
	items := projectItems(workDir, names)
	live.Items(items...)
	for i, name := range names {
		task := "build-" + name
		var runTask func(string) error
		if runner != nil {
			runTask = func(t string) error { return runBuildTask(runner, t, skipBuildValidation) }
		}
		project := name
		if err := live.Do(items[i], func() error {
			return ejectcli.RunStep(workDir, task, runTask, func() error {
				return buildProjectByLangFn(workDir, project)
			})
		}); err != nil {
			reportUnattempted("projects", names, i)
			return err
		}
	}
	return nil
}

// buildProjectsDefault is the built-in default for the build-projects step: with
// no overriding build-projects task defined, it builds every detected project
// under projects/ using its language default (`gol build <lang> <project>`).
//
// The loop is fail-fast, which is intended. What it additionally does is say
// which projects that decision left unbuilt: the names are already in hand at
// the point of return, and without them a failure on the first project is
// indistinguishable from a repository that only has one.
func buildProjectsDefault(workDir string) error {
	names, err := listProjectDirs(workDir)
	if err != nil {
		return fmt.Errorf("failed to enumerate projects: %w", err)
	}
	items := projectItems(workDir, names)
	live.Items(items...)
	for i, name := range names {
		if err := live.Do(items[i], func() error { return buildProjectByLangFn(workDir, name) }); err != nil {
			reportUnattempted("projects", names, i)
			return err
		}
	}
	return nil
}

// reportUnattempted prints the items a fail-fast loop never reached, when there
// are any. It prints through cmdlog so the line lands in the command's own
// output and captured session log, alongside the step logs it qualifies —
// deliberately *not* through the shared error renderer, which reports the
// failure itself.
func reportUnattempted(kind string, all []string, failedIdx int) {
	if line := runreport.Unattempted(kind, all, failedIdx); line != "" {
		cmdlog.Println(line)
	}
}

// defaultBuildProjectByLang detects the build language of the named project
// under projects/ and runs the corresponding `gol build <lang> <project>`
// default in-process. A project whose language cannot be recognized is an error:
// Golem cannot infer how to build it without an overriding build task.
func defaultBuildProjectByLang(workDir, name string) error {
	projectDir := filepath.Join(workDir, layout.For(workDir).Projects, name)
	lang, reason := builder.DetectProjectLanguage(projectDir)
	sub, err := languageBuildCmd(lang)
	if err != nil {
		return fmt.Errorf("cannot build project %q (%s): %w", name, reason, err)
	}
	cmdlog.Printf("Building project %s via language default: gol build %s %s (%s)\n", name, lang, name, reason)
	sub.SilenceUsage = true
	sub.SilenceErrors = true
	sub.SetArgs([]string{name})
	defer keepRunners()()
	return sub.Execute()
}

// keepRunners returns a function that puts back the command runners in use now.
// A sub-command run in-process wires runners of its own and clears them when it
// ends, but the command that ran it still has steps to run.
func keepRunners() func() {
	task, build, valid := deps.TaskRunner, builder.Runner, validate.Runner
	return func() {
		deps.TaskRunner, builder.Runner, validate.Runner = task, build, valid
	}
}

// languageBuildCmd returns a fresh build sub-command for a detected language,
// fully wired with its default flags. LanguageUnknown yields an error so the
// caller can surface a clear "no recognized language" message.
func languageBuildCmd(lang builder.BuildLanguage) (*cobra.Command, error) {
	switch lang {
	case builder.LanguageGo:
		return newGoCmd(), nil
	case builder.LanguageJava:
		return newJavaCmd(), nil
	case builder.LanguageDotnet:
		return newDotnetCmd(), nil
	case builder.LanguagePython:
		return newPythonCmd(), nil
	case builder.LanguagePnpm:
		return newPnpmCmd(), nil
	case builder.LanguageUnknown:
		return nil, fmt.Errorf("no recognized build language; add an overriding build task or run `gol generate all`")
	default:
		return nil, fmt.Errorf("unsupported build language %q", lang)
	}
}
