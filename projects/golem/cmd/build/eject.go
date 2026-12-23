package build

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/eject"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
)

// The generic plan-preview flags, handler and step resolver live in the shared
// internal/ejectcli package. This file keeps only the build-specific glue: the
// sub-command step scoping (for the `--plan` preview) and the task-variable
// forwarding for overriding build tasks.

// stepSelector reports whether a build step is in scope for a sub-command's
// --plan preview. A nil selector means the whole build pipeline is in scope.
type stepSelector func(eject.Step) bool

// buildImagesSelector scopes a --plan run to the container-image steps
// (build-images plus the stage-artifacts family it depends on).
func buildImagesSelector(s eject.Step) bool {
	return s.TaskName == "build-images" || strings.HasPrefix(s.TaskName, "stage-artifacts")
}

// buildChartsSelector scopes a --plan run to the Helm chart build step.
func buildChartsSelector(s eject.Step) bool { return s.TaskName == "build-charts" }

// buildSbomSelector scopes a --plan run to the repository SBOM step.
func buildSbomSelector(s eject.Step) bool { return s.TaskName == "generate-sbom" }

// buildProjectsSelector scopes a --plan run to the project build steps
// (build-projects plus each delegated build-<project> member).
func buildProjectsSelector(s eject.Step) bool {
	return s.Delegated && strings.HasPrefix(s.TaskName, "build-")
}

// scopeFor expands a selector into the concrete list of in-scope task names for
// a resolved command. A nil selector yields nil (whole-command scope).
func scopeFor(cmd eject.Command, sel stepSelector) []string {
	if sel == nil {
		return nil
	}
	var names []string
	for _, s := range cmd.Steps {
		if sel(s) {
			names = append(names, s.TaskName)
		}
	}
	return names
}

// ejectScope resolves the build command against workDir and expands sel into
// the concrete in-scope task names for a sub-command's --plan preview. It
// returns nil on resolution failure; the shared handler surfaces the same error
// when it re-resolves the command, so a nil scope never widens the run.
func ejectScope(workDir string, sel stepSelector) []string {
	cmd, err := eject.CommandFor("build", workDir)
	if err != nil {
		return nil
	}
	return scopeFor(cmd, sel)
}

// Directory names the build pipeline gates its steps on. They are the same
// three probed in buildPipeline/RunFullBuild; applicability must read exactly
// those, or the plan and the run would disagree about a different question.
const (
	chartsDirName     = "helm-charts"
	containersDirName = "images"
)

// Plan skip reasons. Each names the condition that makes a step unrunnable, in
// the same voice the runtime uses, so `--plan` and the build that follows read
// as two accounts of one run rather than two opinions.
const (
	skipNoProjects    = "projects/ is empty or absent"
	skipNoCharts      = "helm-charts/ is empty or absent"
	skipNoContainers  = "images/ is empty or absent"
	skipValidationSet = "--skip-validation set"
	skipNoSBOMFlag    = "--generate-sbom not set"
)

// Task names of the pipeline steps whose applicability is decided before the
// build runs. They mirror the ownership-set task names in internal/eject.
const (
	taskValidateCharts = "validate-charts"
	taskBuildProjects  = "build-projects"
	taskBuildCharts    = "build-charts"
	taskStageArtifacts = "stage-artifacts"
	taskBuildImages    = "build-images"
)

// buildApplicability is the repository and flag state that decides which build
// steps actually run. Every field is available before the first step executes,
// which is the whole point: the run-time skip decision and the previewed one are
// then the same decision rather than two computations of it.
type buildApplicability struct {
	hasCharts      bool
	hasContainers  bool
	hasProjects    bool
	skipValidation bool
	genSBOM        bool
}

// applicabilityFor probes workDir for the three directories the pipeline gates
// on and pairs them with the flag state that gates the remaining two steps.
func applicabilityFor(workDir string, skipValidation, genSBOM bool) buildApplicability {
	return buildApplicability{
		hasCharts:      hasSubdirsFn(filepath.Join(workDir, chartsDirName)),
		hasContainers:  hasSubdirsFn(filepath.Join(workDir, containersDirName)),
		hasProjects:    hasSubdirsFn(filepath.Join(workDir, projectsDirName)),
		skipValidation: skipValidation,
		genSBOM:        genSBOM,
	}
}

// skipReasonFor returns the reason the named step will not run, or "" when it
// will. Only the steps the pipeline actually gates are listed.
//
// The dynamic members — build-<project> and stage-artifacts-<container> — are
// deliberately absent. The catalog expands them from the very directories that
// decide the gate (eject.ProjectDirs, eject.ContainerDirs), so a build-<project>
// step existing already implies projects/ is populated: a guard here could not
// be reached, and an unreachable guard describing a condition is exactly the
// shape this bug hunt keeps finding.
func (a buildApplicability) skipReasonFor(taskName string) string {
	switch taskName {
	case taskValidateCharts:
		return a.validateChartsSkipReason()
	case taskBuildProjects:
		if !a.hasProjects {
			return skipNoProjects
		}
	case generateSBOMName:
		if !a.genSBOM {
			return skipNoSBOMFlag
		}
	case taskBuildCharts:
		if !a.hasCharts {
			return skipNoCharts
		}
	case taskStageArtifacts, taskBuildImages:
		if !a.hasContainers {
			return skipNoContainers
		}
	}
	return ""
}

// validateChartsSkipReason reports why pre-build chart validation will not run.
// --skip-validation is checked first because that is the order runValidationStep
// checks them in, and the reason shown must be the one that actually applied.
func (a buildApplicability) validateChartsSkipReason() string {
	switch {
	case a.skipValidation:
		return skipValidationSet
	case !a.hasCharts:
		return skipNoCharts
	default:
		return ""
	}
}

// annotate marks every unrunnable step of cmd skipped, with its reason, and
// attaches the vars an overriding task for the step would be invoked with.
func (a buildApplicability) annotate(cmd *eject.Command) {
	for i := range cmd.Steps {
		cmd.Steps[i].SkipReason = a.skipReasonFor(cmd.Steps[i].TaskName)
		cmd.Steps[i].Vars = buildStepVars(cmd.Steps[i].TaskName, a.skipValidation, a.genSBOM)
	}
}

// buildStepVars returns the Taskfile variables the build run passes to an
// overriding task for taskName. The `--plan` preview renders them, so the
// previewed invocation is the one that runs.
//
// Staging tasks (stage-artifacts, stage-artifacts-<container>) run bare through
// runStageArtifacts. Every other step runs through runBuildTaskVars, which adds
// SKIP_VALIDATION_ARG under --skip-validation. build-images also gets
// GENERATE_SBOM_ARG under --generate-sbom.
func buildStepVars(taskName string, skipValidation, genSBOM bool) map[string]string {
	if strings.HasPrefix(taskName, taskStageArtifacts) {
		return nil
	}
	var extra map[string]string
	if taskName == taskBuildImages {
		extra = sbomArgVars(genSBOM)
	}
	return buildTaskVars(skipValidation, extra)
}

// annotateBuildPlan returns the ejectcli annotation hook that marks every
// unrunnable build step skipped, with its reason, before the plan renders.
//
// Applicability is captured once, when the hook is built, so every row in one
// preview describes the same repository state.
func annotateBuildPlan(workDir string) func(*eject.Command) {
	return applicabilityFor(workDir, skipBuildValidation, generateSBOM).annotate
}

// handleBuildPlan renders a build (sub-)command's `--plan` preview with the
// pipeline's skip conditions applied. Every previewable command in this package
// goes through it, so none can drift back into previewing work it cannot do.
func handleBuildPlan(f *ejectcli.Flags, workDir string, scope []string) (bool, error) {
	return f.HandleAnnotated("build", workDir, scope, os.Stdout, annotateBuildPlan(workDir))
}

// runStepOrBuiltin routes a build step through the shared eject resolver: it
// runs the ejected override task when one is defined in the root or managed
// sibling taskfile, otherwise the built-in implementation.
func runStepOrBuiltin(runner *taskrunner.TaskRunner, workDir, taskName string, builtin func() error) error {
	return runStepOrBuiltinVars(runner, workDir, taskName, nil, builtin)
}

// runStepOrBuiltinVars is runStepOrBuiltin with extra task variables forwarded
// to the ejected override task (e.g. GENERATE_SBOM_ARG for build-images). When
// runner is nil there is no way to run a task, so it always falls back to the
// built-in — matching un-ejected behaviour byte-for-byte.
func runStepOrBuiltinVars(runner *taskrunner.TaskRunner, workDir, taskName string, extraVars map[string]string, builtin func() error) error {
	var runTask func(string) error
	if runner != nil {
		runTask = func(t string) error {
			cmdlog.Printf("Running ejected task %q...\n", t)
			return runBuildTaskVars(runner, t, skipBuildValidation, extraVars)
		}
	}
	return ejectcli.RunStep(workDir, taskName, runTask, builtin)
}

// sbomArgVars returns the drop-in task variables that forward the repository's
// --generate-sbom state to an ejected build-images task. When SBOM generation
// is off it returns nil so the seed's `| default ""` guard renders nothing.
func sbomArgVars(genSBOM bool) map[string]string {
	if !genSBOM {
		return nil
	}
	return map[string]string{"GENERATE_SBOM_ARG": "--generate-sbom"}
}
