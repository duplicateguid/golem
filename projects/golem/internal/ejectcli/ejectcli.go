// Package ejectcli wires the run-time resolver (internal/ejectresolver) into
// the pipeline cobra commands. It provides the surviving `--plan`/`--dry-run`
// preview flag, the short-circuit handler that renders the resolved pipeline
// without executing, and the run-time routing (RunStep) that lets an ejected
// task override a built-in step.
//
// Resolution — both for the `--plan` preview and for RunStep dispatch — is
// delegated to the core run-time resolver (internal/ejectresolver), which is the
// single, presence-based source of truth for the question "which task runs for
// this step: the ejected override or the built-in default?".
//
// Ejecting is performed by the dedicated `gol eject` subcommands, which
// materialize the named task the resolver then detects.
//
// It is command-agnostic: the per-command packages (cmd/build, cmd/validate,
// cmd/deploy, cmd/publish) supply the command name, repo root and step scope.
package ejectcli

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/duplicateguid/golem/projects/golem/internal/eject"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectresolver"

	"github.com/spf13/cobra"
)

// The preview flags' names. A command run with either only reports.
const (
	FlagPlan   = "plan"
	FlagDryRun = "dry-run"
)

// Flags holds the plan-preview cobra flag values for a single command.
type Flags struct {
	Plan   bool
	DryRun bool
}

// Register adds the plan flags to cmd. `--dry-run` is an alias for `--plan`.
func (f *Flags) Register(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.BoolVar(&f.Plan, FlagPlan, false,
		"Show whether each pipeline step runs a built-in default or an overriding task, then exit without executing")
	fl.BoolVar(&f.DryRun, FlagDryRun, false, "Alias for --"+FlagPlan)
}

// planRequested reports whether --plan or its --dry-run alias was set.
func (f *Flags) planRequested() bool { return f.Plan || f.DryRun }

// Handle renders the `--plan`/`--dry-run` preview when requested. It returns
// handled=true when the command must exit without executing its normal body —
// either because the plan was printed (err nil) or because building it failed
// (err non-nil). When neither --plan nor --dry-run is set it returns (false, nil)
// and the command proceeds normally.
//
// scope restricts the preview to a subset of step task names (nil = all steps).
func (f *Flags) Handle(cmdName, repoRoot string, scope []string, out io.Writer) (bool, error) {
	return f.HandleAnnotated(cmdName, repoRoot, scope, out, nil)
}

// HandleAnnotated is [Flags.Handle] with a caller-supplied hook applied to the
// resolved command before it renders. It is the seam a per-command package uses
// to attach its pipeline-specific skip conditions (eject.Step.SkipReason) while
// the plan is being *built*, which is what makes the preview report the same set
// of steps the run then executes. A nil annotate renders the command exactly as
// the catalog produced it, so Handle is unchanged.
func (f *Flags) HandleAnnotated(cmdName, repoRoot string, scope []string, out io.Writer, annotate func(*eject.Command)) (bool, error) {
	if !f.planRequested() {
		return false, nil
	}
	cmd, err := eject.CommandFor(cmdName, repoRoot)
	if err != nil {
		return true, err
	}
	if annotate != nil {
		annotate(&cmd)
	}
	RenderPlan(out, repoRoot, planTitle(cmdName, scope), cmd, scope)
	return true, nil
}

// RenderPlan resolves the in-scope steps of cmd through the run-time resolver
// (internal/ejectresolver) — the single presence-based authority — and writes
// the `--plan` preview to out. Each step is labelled built-in or task; task
// steps show their exact `task <name> VAR=…` invocation and the taskfile that
// defines the task; skipped steps show their reason. Steps carry a skip reason
// and vars only when the caller annotated them (eject.Step.SkipReason,
// eject.Step.Vars), so pipeline-specific conditions stay in the per-command
// packages.
func RenderPlan(out io.Writer, repoRoot, title string, cmd eject.Command, scope []string) {
	steps := inScopeSteps(cmd, scope)
	resolutions := newResolver(repoRoot).ResolveAll(toResolverSteps(steps))
	_, _ = fmt.Fprint(out, renderPlanText(title, steps, resolutions))
}

// inScopeSteps returns the ordered subset of cmd's steps whose task name is in
// scope. An empty scope means every step is in scope.
func inScopeSteps(cmd eject.Command, scope []string) []eject.Step {
	if len(scope) == 0 {
		return cmd.Steps
	}
	set := make(map[string]bool, len(scope))
	for _, s := range scope {
		set[s] = true
	}
	out := make([]eject.Step, 0, len(cmd.Steps))
	for _, s := range cmd.Steps {
		if set[s.TaskName] {
			out = append(out, s)
		}
	}
	return out
}

// toResolverSteps maps the catalog steps onto resolver steps, forwarding the
// task name (the presence key) and any caller-annotated vars and skip reason.
func toResolverSteps(steps []eject.Step) []ejectresolver.Step {
	out := make([]ejectresolver.Step, len(steps))
	for i, s := range steps {
		out[i] = ejectresolver.Step{Name: s.Name, Task: s.TaskName, Vars: s.Vars, Skip: s.SkipReason}
	}
	return out
}

// renderPlanText formats the plan preview from the resolved steps.
//
// Trailing notes are aligned into a common column so they read as a column
// rather than as ragged suffixes. When no step carries a note the column is
// zero and output is byte-for-byte what it was before notes existed.
func renderPlanText(title string, steps []eject.Step, resolutions []ejectresolver.Resolution) string {
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "Plan for: %s\n", title)
	width := planLabelWidth(steps)
	bodies := make([]string, len(resolutions))
	for i := range resolutions {
		bodies[i] = planLine(steps[i], resolutions[i], width)
	}
	noteCol := planNoteColumn(steps, bodies)
	for i := range bodies {
		_, _ = fmt.Fprintf(&b, "  %d. %s\n", i+1, withNote(bodies[i], steps[i].Note, noteCol))
	}
	return b.String()
}

// planNoteColumn returns the column at which trailing notes begin, wide enough
// to clear every annotated row's body plus a two-space gap. It returns 0 when no
// step carries a note, which is what keeps note-free plans unchanged.
//
// Widths are counted in runes, not bytes, to match how fmt pads strings — the
// rendered bodies contain multi-byte runes (the "→" before a step's invocation),
// so a byte count would overstate the column and widen the gap.
func planNoteColumn(steps []eject.Step, bodies []string) int {
	col := 0
	for i, s := range steps {
		if s.Note == "" {
			continue
		}
		if w := utf8.RuneCountInString(bodies[i]); w > col {
			col = w
		}
	}
	if col == 0 {
		return 0
	}
	return col + 2
}

// withNote appends note to body, padded out to col. An empty note leaves body
// exactly as it was, so an un-annotated row never gains trailing whitespace.
func withNote(body, note string, col int) string {
	if note == "" {
		return body
	}
	return fmt.Sprintf("%-*s%s", col, body, note)
}

// planLabelWidth returns the column width for step names so plan output aligns.
func planLabelWidth(steps []eject.Step) int {
	width := 0
	for _, s := range steps {
		if len(s.Name) > width {
			width = len(s.Name)
		}
	}
	return width
}

// planLine renders a single plan row's body: skipped, an overriding task with
// its exact invocation and source file, or a built-in default with its
// description. Any trailing note is applied by the caller, which is what aligns
// notes across rows.
func planLine(step eject.Step, r ejectresolver.Resolution, width int) string {
	name := fmt.Sprintf("%-*s", width, step.Name)
	if r.Skipped {
		return fmt.Sprintf("%s  skipped    (%s)", name, step.SkipReason)
	}
	switch r.Decision {
	case ejectresolver.RunTask:
		return fmt.Sprintf("%s  task       → %s%s", name, r.Invocation, sourceSuffix(r.Sources))
	case ejectresolver.RunDefault:
		return fmt.Sprintf("%s  built-in   → %s", name, step.BuiltinDesc)
	default:
		return fmt.Sprintf("%s  unknown", name)
	}
}

// sourceSuffix renders where an overriding task is defined, e.g.
// "  (from golem-tasks.yaml)". More than one source is a root-vs-include
// collision, which go-task rejects at run time, so the suffix says so rather
// than picking a winner. No sources (e.g. a stubbed presence probe) renders
// nothing.
func sourceSuffix(sources []string) string {
	switch len(sources) {
	case 0:
		return ""
	case 1:
		return "  (from " + sources[0] + ")"
	default:
		return "  (from " + strings.Join(sources, ", ") + " — conflicting definitions)"
	}
}

// planTitle renders the heading for plan output, noting a restricted scope.
func planTitle(cmdName string, scope []string) string {
	if len(scope) == 0 {
		return "gol " + cmdName
	}
	return fmt.Sprintf("gol %s (%s)", cmdName, strings.Join(scope, ", "))
}

// RunStep resolves a single owned step through the core run-time resolver
// (internal/ejectresolver) and either runs the overriding task (via runTask)
// when a task named taskName is defined in the root taskfile or any flattened
// include, or invokes the built-in fallback. A nil runTask falls back to the
// built-in, so normal (un-ejected) runs are byte-for-byte unchanged. Resolution
// is purely presence-based — no manifest or state is consulted.
func RunStep(repoRoot, taskName string, runTask func(taskName string) error, builtin func() error) error {
	return RunStepSkippable(repoRoot, taskName, "", runTask, builtin)
}

// RunStepSkippable is [RunStep] with an explicit skip reason. When skip is
// non-empty the step is resolved as skipped: the resolver runs neither the
// overriding task nor the built-in and returns nil. It is the seam the default pipeline uses for
// graceful, non-error skips (e.g. an empty or absent projects/ directory), while
// keeping the resolver purely presence-based. An empty skip behaves exactly like
// [RunStep].
func RunStepSkippable(repoRoot, taskName, skip string, runTask func(taskName string) error, builtin func() error) error {
	var rt func(string, map[string]string) error
	if runTask != nil {
		rt = func(task string, _ map[string]string) error { return runTask(task) }
	}
	return newResolver(repoRoot).Run(ejectresolver.Step{Task: taskName, Skip: skip}, rt, builtin)
}

// newResolver builds the run-time resolver for a repo. It is a package var so
// tests can inject a deterministic presence probe in place of the
// taskrunner-backed default.
var newResolver = ejectresolver.New

// Overridden reports whether a Taskfile task takes the place of the built-in
// step of that name.
func Overridden(repoRoot, taskName string) bool {
	return newResolver(repoRoot).Resolve(ejectresolver.Step{Task: taskName}).Decision == ejectresolver.RunTask
}
