// Package ejectresolver is the core run-time resolver that backs every
// ejectable pipeline step. For a single step, keyed by its fixed ownership-set
// task name, it decides — deterministically and without any persistent
// state — whether Golem runs the user's overriding Taskfile task or the
// built-in default handler.
//
// # Contract
//
// The resolver is the single source of truth for the run-time question
// "which task runs for this step: the ejected override or the default?". Its
// two invariants are:
//
//   - Presence is the sole ejected signal. A step resolves to its overriding
//     task when — and only when — a task with the step's ownership-set name is
//     defined for the repo (the root taskfile.yml or any flattened `include`d
//     sibling). Presence is probed through [TaskExists], backed in production by
//     a hermetic read of the root taskfile and its includes ([defaultExists])
//     that mirrors go-task's own flatten behaviour without shelling out, and
//     which fails closed (an unreadable taskfile means "no override").
//   - No manifest or on-disk state is consulted. The `gol eject` plugin
//     materializes the named task; the mere existence of that task IS ownership.
//     There is no separate ledger of "what has been ejected".
//
// Dispatch mirrors that decision: an overriding task is invoked as
// `task <name> VAR=…` (see [Invocation]), with the same [Step.Vars] the
// `--plan` preview renders; otherwise the in-core default handler
// runs unchanged, so an un-ejected pipeline behaves byte-for-byte as before.
//
// # Extension points for --plan and the default pipeline
//
// This package is the foundation the rest of the eject work builds on. It is
// deliberately shaped so those tasks extend it without re-deriving resolution:
//
//   - `--plan` preview (removal of the inline `--eject`/`--force` flags)
//     consumes [Resolver.ResolveAll] and, per [Resolution], the [Decision] label
//     ("built-in" vs "task"), the exact [Resolution.Invocation] string and the
//     [Resolution.Sources] that define the task, to render the resolved
//     pipeline without executing it.
//   - the default pipeline supplies each step's built-in handler
//     and its [Step.Skip] reason, so graceful empty-`projects/` skips and the
//     per-language default build become policy in the handler, not in the
//     resolver. The resolver stays purely presence-based.
package ejectresolver

import (
	"regexp"
	"sort"
	"strings"
)

// Decision is the resolved outcome for one ejectable step: run the built-in
// default, or run an overriding Taskfile task.
type Decision int

const (
	// RunDefault means no overriding task exists; the step's in-core built-in
	// default handler runs.
	RunDefault Decision = iota
	// RunTask means an overriding task with the step's ownership-set name is
	// defined; that task runs instead of the built-in default.
	RunTask
)

// String renders the decision using the plan-output vocabulary shared with the
// eject subcommands: "built-in" for a default, "task" for an override.
func (d Decision) String() string {
	switch d {
	case RunDefault:
		return "built-in"
	case RunTask:
		return "task"
	default:
		return "unknown"
	}
}

// Step is a single ejectable pipeline step as seen by the resolver. Callers (the
// build/validate/deploy/publish pipelines) populate it; the resolver treats it
// opaquely apart from Task (the presence key) and Skip.
type Step struct {
	// Name is the human-readable step label for plan output (e.g. "Build
	// projects"). It never affects resolution.
	Name string
	// Task is the fixed ownership-set task name that is both the ejected signal
	// and the task invoked on override (e.g. "build-projects", "build-<project>",
	// "stage-artifacts-<container>", "validate-charts"). It is the sole key the
	// resolver looks up.
	Task string
	// Vars are the Taskfile variables forwarded to the overriding task as
	// `task <name> KEY=val …` (e.g. GENERATE_SBOM_ARG, REGISTRY_ARG). They are
	// ignored when the step resolves to the built-in default.
	Vars map[string]string
	// Skip, when non-empty, marks the step as skipped for this run with the
	// given reason; the resolver returns a skipped Resolution and neither the
	// task nor the built-in runs. It is the extension point the default pipeline uses for
	// graceful skips (e.g. "no helm-charts/ directory").
	Skip string
}

// Resolution is the outcome of resolving one Step. It carries everything a
// caller needs both to dispatch (Decision) and to preview (Invocation).
type Resolution struct {
	// Step is the step that was resolved, echoed back for convenience.
	Step Step
	// Decision is RunTask when an overriding task exists, else RunDefault.
	Decision Decision
	// Skipped is true when Step.Skip was set; neither the task nor the built-in
	// will run. Decision is RunDefault in this case.
	Skipped bool
	// Invocation is the exact `task <name> VAR=…` command line that would run on
	// override, populated only when Decision is RunTask. It is empty for a
	// built-in or skipped step. `--plan` output renders it. It is exact
	// only when the caller sets Step.Vars to the variables the run passes.
	Invocation string
	// Sources lists the repo-relative taskfiles that define the overriding
	// task: the root taskfile first, then includes in declaration order. It is
	// populated only when Decision is RunTask. More than one entry means the
	// root and an include both define the task, which go-task itself rejects.
	Sources []string
}

// TaskExists reports whether a task named taskName is defined for the repo at
// dir — the root taskfile.yml plus every flattened `include`d sibling. It is
// the sole ejected signal. The production implementation is [defaultExists]
// (a hermetic taskfile read); tests inject a deterministic stub.
type TaskExists func(dir, taskName string) bool

// TaskSources returns the repo-relative taskfiles that define taskName for the
// repo at dir. It is display-only and never affects resolution. The production
// implementation is [defaultSources].
type TaskSources func(dir, taskName string) []string

// Resolver resolves ejectable steps for a single repository, purely from task
// presence. It holds no mutable state and is safe to reuse across steps.
type Resolver struct {
	repoRoot string
	exists   TaskExists
	sources  TaskSources
}

// New returns a Resolver for repoRoot whose ejected signal is [defaultExists] —
// a hermetic read of the root taskfile plus its flattened includes, mirroring
// go-task's own view. It fails closed: an unreadable taskfile means "no
// override", so the built-in default runs.
func New(repoRoot string) *Resolver {
	return &Resolver{repoRoot: repoRoot, exists: defaultExists, sources: defaultSources}
}

// NewWithExists returns a Resolver for repoRoot using a caller-supplied presence
// probe. It is the seam for hermetic tests and for callers that already hold a
// cheaper or pre-flattened view of the taskfile. A nil exists falls back to the
// default hermetic probe.
func NewWithExists(repoRoot string, exists TaskExists) *Resolver {
	if exists == nil {
		exists = defaultExists
	}
	return &Resolver{repoRoot: repoRoot, exists: exists, sources: defaultSources}
}

// Resolve decides, for a single step, whether an overriding task or the built-in
// default runs. A skipped step short-circuits to a skipped Resolution; otherwise
// the presence of a task named step.Task is the sole determinant.
func (r *Resolver) Resolve(step Step) Resolution {
	if step.Skip != "" {
		return Resolution{Step: step, Decision: RunDefault, Skipped: true}
	}
	if r.exists(r.repoRoot, step.Task) {
		return Resolution{
			Step:       step,
			Decision:   RunTask,
			Invocation: Invocation(step.Task, step.Vars),
			Sources:    r.sources(r.repoRoot, step.Task),
		}
	}
	return Resolution{Step: step, Decision: RunDefault}
}

// ResolveAll resolves every step in order, preserving the caller's sequence. It
// is the entry point used to build a whole-pipeline `--plan` preview.
func (r *Resolver) ResolveAll(steps []Step) []Resolution {
	out := make([]Resolution, 0, len(steps))
	for _, step := range steps {
		out = append(out, r.Resolve(step))
	}
	return out
}

// Run resolves step and dispatches it: an overriding task via runTask, otherwise
// the built-in handler. A skipped step runs neither and returns nil. When the
// step resolves to a task but runTask is nil (no way to run one), it falls back
// to builtin so behaviour degrades safely rather than dropping the step.
func (r *Resolver) Run(step Step, runTask func(task string, vars map[string]string) error, builtin func() error) error {
	res := r.Resolve(step)
	if res.Skipped {
		return nil
	}
	switch res.Decision {
	case RunTask:
		if runTask == nil {
			return builtin()
		}
		return runTask(step.Task, step.Vars)
	case RunDefault:
		return builtin()
	default:
		return builtin()
	}
}

// Invocation renders the deterministic `task <name> KEY=val …` command line for
// an overriding task. Variables are sorted by key so the string is stable across
// runs (important for `--plan` output and its golden tests). Values are
// shell-quoted when needed, so the line can be pasted into a shell and passes
// the same argv the run does (for example REGISTRY_ARG='--registry r.io').
func Invocation(task string, vars map[string]string) string {
	var b strings.Builder
	b.WriteString("task ")
	b.WriteString(task)
	if len(vars) == 0 {
		return b.String()
	}
	keys := make([]string, 0, len(vars))
	for k := range vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteByte(' ')
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(shellQuote(vars[k]))
	}
	return b.String()
}

// shellSafeRe matches values a POSIX shell passes through unchanged.
var shellSafeRe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// shellQuote returns s unchanged when a shell would pass it through as-is, and
// single-quoted otherwise. An empty value is quoted too, so the argument
// survives as an explicit empty string.
func shellQuote(s string) string {
	if shellSafeRe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
