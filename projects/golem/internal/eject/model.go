// Package eject implements the shared, command-agnostic engine behind Golem's
// `--eject`, `--force`, and `--plan`/`--dry-run` flags.
//
// Eject converts a built-in pipeline step into a user-owned, overridable
// Taskfile task. It is also a migration tool: when a repo already carries a
// customized version of an owned task in its root taskfile.yml, eject *moves*
// that task verbatim (comments and task-local vars intact) into a Golem-managed
// sibling taskfile rather than re-seeding a pristine default.
//
// This package provides the mechanism only. The per-command packages
// (cmd/build, cmd/validate, cmd/deploy, cmd/publish) supply the concrete
// ownership sets and exact seeded command strings and wire the cobra flags.
package eject

import "fmt"

// TaskState classifies an owned task's presence across the root taskfile and
// its managed sibling. It drives the eject decision (seed, move, skip, abort).
type TaskState int

const (
	// StateAbsent means the task is in neither the root nor the sibling file.
	StateAbsent TaskState = iota
	// StateRootOnly means the task lives only in the root taskfile.yml and is a
	// candidate for non-destructive migration into the sibling.
	StateRootOnly
	// StateMigrated means the task already lives only in the managed sibling
	// (pristine or customized). Re-ejecting it is a no-op unless --force.
	StateMigrated
	// StateCollision means the task is defined in BOTH the root and the sibling.
	// Without --force this aborts the whole operation.
	StateCollision
)

// String renders the state for diagnostics.
func (t TaskState) String() string {
	switch t {
	case StateAbsent:
		return "absent"
	case StateRootOnly:
		return "root-only"
	case StateMigrated:
		return "migrated"
	case StateCollision:
		return "collision"
	default:
		return "unknown"
	}
}

// Action records what eject did for a single owned task.
type Action int

const (
	// ActionSkipped means nothing was written for the task (idempotent no-op).
	ActionSkipped Action = iota
	// ActionSeeded means the default task body was written into the sibling.
	ActionSeeded
	// ActionMigrated means the task was moved verbatim from root into the sibling.
	ActionMigrated
	// ActionReseeded means an existing task was overwritten with the fresh
	// default (only under --force).
	ActionReseeded
)

// String renders the action for summary output.
func (a Action) String() string {
	switch a {
	case ActionSkipped:
		return "skipped"
	case ActionSeeded:
		return "seeded"
	case ActionMigrated:
		return "moved"
	case ActionReseeded:
		return "re-seeded"
	default:
		return "unknown"
	}
}

// Step is a single ejectable pipeline step. The per-command packages populate
// these; the engine treats them opaquely.
type Step struct {
	// Name is the human-readable step label shown in plan output (e.g.
	// "Validate charts").
	Name string
	// TaskName is the bare task name the resolver looks up (e.g.
	// "validate-charts"). For dynamic members it is the expanded name
	// (e.g. "build-pickle").
	TaskName string
	// Seed is the default task *body* YAML (desc/cmds/…) written when the task
	// is absent. It must NOT include the managed banner comment — the engine
	// applies that. Exact strings are owned by the per-command sub-issues.
	Seed string
	// BuiltinDesc describes the built-in default for plan output when no task
	// overrides the step.
	BuiltinDesc string
	// Delegated is true for steps that already run through a Taskfile task today
	// (build-projects, stage-artifacts, install-charts, test-charts).
	Delegated bool
	// Vars are the Taskfile variables the run passes to an overriding task, as
	// `task <name> KEY=val …`. The catalog leaves them empty because they
	// depend on the command's flags. The per-command package fills them in,
	// using the same helper its run path uses, so the `--plan` invocation is
	// the command line that actually runs.
	Vars map[string]string
	// SkipReason, when non-empty, marks the step as skipped in plan output with
	// this reason (e.g. "no helm-charts/ directory").
	SkipReason string
	// Note, when non-empty, is a trailing annotation appended to the step's plan
	// row (e.g. "(profile: qa-example-1 — applied)"). Like SkipReason it is
	// supplied by the per-command package rather than by the catalog, so the
	// renderer stays command-agnostic: it prints whatever it is handed and knows
	// nothing about what the annotation means.
	Note string
}

// Command describes an ejectable top-level command and its ownership set.
type Command struct {
	// Name is the top-level command name (build, validate, deploy, publish).
	Name string
	// SiblingFile is the managed sibling taskfile filename
	// (e.g. golem-build-tasks.yaml).
	SiblingFile string
	// IncludeKey is the include-map key used for the managed include
	// (e.g. golem-build). It is namespaced to avoid clashing with any
	// pre-existing include of the same base name.
	IncludeKey string
	// Steps is the ordered ownership set. Dynamic members (build-<project>,
	// stage-artifacts-<container>) are expanded by CommandFor.
	Steps []Step
}

// TaskResult records the classification and outcome for one owned task.
type TaskResult struct {
	TaskName string
	State    TaskState
	Action   Action
}

// Result summarizes an Eject run for the caller to print.
type Result struct {
	Command      string
	SiblingFile  string
	IncludeAdded bool
	DryRun       bool
	Tasks        []TaskResult
}

// CollisionError is returned when one or more owned tasks exist in both the root
// and the sibling file and --force was not supplied. Eject writes nothing.
type CollisionError struct {
	Tasks []string
}

func (e *CollisionError) Error() string {
	return fmt.Sprintf("owned task(s) present in both taskfile.yml and the sibling file: %v; re-run with --force to re-seed", e.Tasks)
}

// ConfirmationError is returned when a destructive --force would overwrite
// customized/migrated tasks but confirmation was declined or unavailable.
type ConfirmationError struct {
	Tasks []string
}

func (e *ConfirmationError) Error() string {
	return fmt.Sprintf("refusing to overwrite customized task(s) %v without confirmation (pass --yes for non-interactive use)", e.Tasks)
}
