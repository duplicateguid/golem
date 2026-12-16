package eject

import (
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// This file implements the render-plan-driven eject engine behind the native
// `gol eject task <step>` subcommand. Unlike the flag-based engine in
// eject.go — which is driven by the hardcoded per-command ownership descriptors
// (commands.go) — EjectUnit is generic over a single render-plan unit resolved
// through the shared ownership/seed core API (internal/generators eject_core.go):
// it knows only the unit's name, its rendered seed body, and the artifact file
// it came from. It reuses the same migrate/seed + flatten-include semantics the
// ADR pins (docs/.../convention-based-workspace-generation.md), so an ejected task overrides
// its built-in step through go-task's flatten include exactly as before.
//
// Every ejected task step lands in one managed override taskfile,
// golem-tasks.yaml, wired into the root taskfile with `flatten: true`. The
// engine is additive and idempotent. Conflict resolution mirrors the flag-based
// engine: a task present in both files (collision) aborts the whole
// operation writing nothing unless --force is given; --force re-seeds the fresh
// default, prompting for confirmation before discarding customized/migrated
// content unless --yes (AssumeYes) is set.

const (
	// DefaultSiblingFile is the managed override taskfile that `eject task`
	// seeds ejected steps into and includes from the root taskfile.
	DefaultSiblingFile = "golem-tasks.yaml"
	// DefaultIncludeKey is the namespaced include-map key for the managed
	// override taskfile, chosen so it never clashes with a user include.
	DefaultIncludeKey = "golem-tasks"
)

// UnitOptions controls ejecting one render-plan unit of the taskfile kind into
// the managed override taskfile.
type UnitOptions struct {
	// RepoRoot is the repository root containing the root taskfile.
	RepoRoot string
	// Name is the unit's ownership-set key: a task name for a managed section,
	// or the artifact's repo-relative path for a whole-file unit.
	Name string
	// Seed is the unit's rendered content: a single task body for a managed
	// section, or a whole rendered taskfile for a whole-file unit.
	Seed []byte
	// SourceFile is the repo-relative path of the artifact the unit came from.
	// A unit whose Name equals SourceFile is a whole-file unit.
	SourceFile string
	// SiblingFile overrides the managed override filename (default
	// DefaultSiblingFile). Mainly a test seam.
	SiblingFile string
	// IncludeKey overrides the managed include key (default DefaultIncludeKey).
	IncludeKey string
	// Force re-seeds in-scope tasks to the fresh default, resolving collisions
	// in favour of the seed. Migration never requires Force.
	Force bool
	// AssumeYes bypasses the destructive-confirmation prompt (the CI/non-TTY
	// path, e.g. --yes). Only consulted under Force.
	AssumeYes bool
	// Confirm is invoked before a destructive --force overwrite, listing the
	// tasks that would lose content. Returning false aborts. A nil Confirm on a
	// destructive --force without AssumeYes fails closed (no TTY).
	Confirm func(tasks []string) bool
}

// seedTask is one task the unit ejects: its name and the seed value node used
// when it is not migrated verbatim from the root taskfile.
type seedTask struct {
	name string
	body *yaml.Node
}

// EjectUnit ejects a single taskfile unit into the managed override taskfile.
// For each task the unit carries it migrates the task verbatim out of the root
// taskfile when the user already defines it there (preserving comments and
// task-local vars), or seeds the rendered default otherwise, then wires the
// flatten include. It is additive and idempotent. On a collision (task present
// in both files) without Force it aborts writing nothing; Force re-seeds the
// fresh default, gated by Confirm/AssumeYes when that discards customized
// content.
func EjectUnit(opts UnitOptions) (*Result, error) {
	run, err := newUnitRun(opts)
	if err != nil {
		return nil, err
	}

	tasks, err := run.apply()
	if err != nil {
		return nil, err
	}

	includeAdded := run.wireInclude()

	res := &Result{
		Command:      opts.Name,
		SiblingFile:  run.siblingFile,
		IncludeAdded: includeAdded,
		Tasks:        tasks,
	}
	if err := run.persist(includeAdded); err != nil {
		return nil, err
	}
	return res, nil
}

// wireInclude adds the flatten include for the managed override file, unless
// doing so would point the root taskfile at a file that will not exist.
//
// The include is only meaningful once the override is on disk: go-task refuses
// to run at all when an include target is missing, so wiring one unconditionally
// can leave the repo's taskfile broken rather than merely un-ejected. That is
// reachable for a whole-file unit whose rendered seed carries no `tasks:` block,
// which produces no seed tasks, never marks the sibling dirty, and therefore
// never writes it.
func (r *unitRun) wireInclude() bool {
	if !r.sibDirty && !r.siblingExists() {
		return false
	}
	return ensureManagedInclude(r.root.root, r.includeKey, r.siblingFile)
}

// siblingExists reports whether the managed override file is already on disk, in
// which case an include may be wired even when this run writes nothing new.
func (r *unitRun) siblingExists() bool {
	_, err := os.Stat(r.siblingPath)
	return err == nil
}

// unitRun holds the mutable working state for a single EjectUnit call.
type unitRun struct {
	repoRoot    string
	root        *taskfileDoc
	sibling     *taskfileDoc
	rootTasks   *yaml.Node
	sibTasks    *yaml.Node
	siblingPath string
	siblingFile string
	includeKey  string
	seedTasks   []seedTask
	force       bool
	assumeYes   bool
	confirm     func(tasks []string) bool
	rootDirty   bool
	sibDirty    bool
}

// newUnitRun loads (or skeletons) the root and override taskfiles and derives
// the ordered set of tasks the unit ejects.
func newUnitRun(opts UnitOptions) (*unitRun, error) {
	siblingFile := opts.SiblingFile
	if siblingFile == "" {
		siblingFile = DefaultSiblingFile
	}
	includeKey := opts.IncludeKey
	if includeKey == "" {
		includeKey = DefaultIncludeKey
	}

	rootDoc, _, err := loadOrSkeletonRoot(opts.RepoRoot)
	if err != nil {
		return nil, err
	}
	siblingPath := filepath.Join(opts.RepoRoot, siblingFile)
	sibDoc, err := loadOrSkeletonSibling(siblingPath)
	if err != nil {
		return nil, err
	}

	seedTasks, err := seedTasksFor(opts)
	if err != nil {
		return nil, err
	}

	return &unitRun{
		repoRoot:    opts.RepoRoot,
		root:        rootDoc,
		sibling:     sibDoc,
		rootTasks:   rootDoc.tasksNode(),
		sibTasks:    sibDoc.tasksNode(),
		siblingPath: siblingPath,
		siblingFile: siblingFile,
		includeKey:  includeKey,
		seedTasks:   seedTasks,
		force:       opts.Force,
		assumeYes:   opts.AssumeYes,
		confirm:     opts.Confirm,
	}, nil
}

// seedTasksFor derives the ordered (task name, seed body) pairs the unit ejects.
// A managed-section unit (Name != SourceFile) is a single task keyed by Name; a
// whole-file unit (Name == SourceFile) fans out to every task in the rendered
// taskfile, so the whole managed file can be owned in one step until per-section
// markers land.
func seedTasksFor(opts UnitOptions) ([]seedTask, error) {
	if opts.Name != opts.SourceFile {
		body, err := buildValueNode(string(opts.Seed))
		if err != nil {
			return nil, err
		}
		return []seedTask{{name: opts.Name, body: body}}, nil
	}
	return wholeFileSeedTasks(opts.Seed)
}

// wholeFileSeedTasks parses a rendered whole taskfile and returns one seedTask
// per entry in its tasks mapping, in file order.
func wholeFileSeedTasks(seed []byte) ([]seedTask, error) {
	doc, err := parseTaskfileBytes(seed, "rendered taskfile")
	if err != nil {
		return nil, err
	}
	tasks := findMappingValue(doc.root, "tasks")
	if tasks == nil {
		return nil, nil
	}
	out := make([]seedTask, 0, len(tasks.Content)/2)
	for i := 0; i+1 < len(tasks.Content); i += 2 {
		out = append(out, seedTask{name: tasks.Content[i].Value, body: tasks.Content[i+1]})
	}
	return out, nil
}

// apply ejects every seed task, classifying its state across the root and
// override files and returning the per-task outcomes. It first enforces the
// conflict policy transactionally: a collision without --force, or a declined
// destructive-overwrite confirmation, aborts before any mutation so EjectUnit
// writes nothing.
func (r *unitRun) apply() ([]TaskResult, error) {
	states := r.classify()
	if err := r.guardCollisions(states); err != nil {
		return nil, err
	}
	if err := r.guardForceConfirmation(states); err != nil {
		return nil, err
	}

	results := make([]TaskResult, 0, len(r.seedTasks))
	for _, st := range r.seedTasks {
		state := states[st.name]
		results = append(results, TaskResult{TaskName: st.name, State: state, Action: r.ejectTask(st, state)})
	}
	return results, nil
}

// classify computes the pre-mutation TaskState for every seed task the unit
// ejects, reading the current root and override tasks mappings.
func (r *unitRun) classify() map[string]TaskState {
	states := make(map[string]TaskState, len(r.seedTasks))
	for _, st := range r.seedTasks {
		states[st.name] = classifyState(mappingHasKey(r.rootTasks, st.name), mappingHasKey(r.sibTasks, st.name))
	}
	return states
}

// guardCollisions aborts (writing nothing) when any seed task is present in both
// files and --force was not supplied.
func (r *unitRun) guardCollisions(states map[string]TaskState) error {
	if r.force {
		return nil
	}
	var collisions []string
	for _, st := range r.seedTasks {
		if states[st.name] == StateCollision {
			collisions = append(collisions, st.name)
		}
	}
	if len(collisions) > 0 {
		return &CollisionError{Tasks: collisions}
	}
	return nil
}

// guardForceConfirmation enforces the destructive-overwrite confirmation policy
// for --force runs. It is a no-op when Force is unset or nothing destructive is
// in scope. Without --yes and without an approving Confirm it fails closed.
func (r *unitRun) guardForceConfirmation(states map[string]TaskState) error {
	if !r.force {
		return nil
	}
	destructive := r.destructiveTasks(states)
	if len(destructive) == 0 {
		return nil
	}
	if r.assumeYes {
		return nil
	}
	if r.confirm == nil || !r.confirm(destructive) {
		return &ConfirmationError{Tasks: destructive}
	}
	return nil
}

// destructiveTasks lists seed tasks whose existing body would be discarded by a
// --force re-seed (i.e. they exist and differ from the fresh seed). Absent tasks
// and pristine managed seeds are non-destructive.
func (r *unitRun) destructiveTasks(states map[string]TaskState) []string {
	var destructive []string
	for _, st := range r.seedTasks {
		if states[st.name] == StateAbsent {
			continue
		}
		if r.reseedDiscardsContent(st) {
			destructive = append(destructive, st.name)
		}
	}
	return destructive
}

// reseedDiscardsContent reports whether re-seeding st under --force would throw
// away content the user could not reconstruct.
//
// reseed removes the root copy AND the sibling copy before writing the fresh
// default, so every copy that exists must match that default for the operation
// to be non-destructive. Consulting only one of the two under-reports: in a
// collision where the root holds the pristine default but the sibling holds the
// user's migrated task — precisely the state a repo lands in after the buggy
// older `update workspace`, for which `eject --force` is the documented
// recovery — a root-only check reads "pristine" and skips the confirmation gate
// while reseed silently discards the customized sibling.
func (r *unitRun) reseedDiscardsContent(st seedTask) bool {
	seed := encodeNode(st.body)
	var found bool
	for _, tasks := range []*yaml.Node{r.rootTasks, r.sibTasks} {
		existing := findMappingValue(tasks, st.name)
		if existing == nil {
			continue
		}
		found = true
		if encodeNode(existing) != seed {
			return true
		}
	}
	// Not classified absent yet no copy located: treat defensively as
	// destructive so the confirmation gate fails closed.
	return !found
}

// ejectTask applies the eject decision for a single task and returns the action
// taken. Under --force it re-seeds unconditionally. Otherwise migration
// (root-only) moves the node verbatim so comments and task-local vars ride
// along; an absent task is seeded with the managed banner. Whichever path runs,
// the task lands in the user-owned sibling with its `golem:generated` ownership
// markers stripped — they are true of the generated root taskfile and
// false of the override.
func (r *unitRun) ejectTask(st seedTask, state TaskState) Action {
	if r.force {
		return r.reseed(st)
	}
	switch state {
	case StateAbsent:
		setMappingEntry(r.sibTasks, st.name, st.body, ejectedBanner(st.name))
		stripEjectedTaskMarkers(r.sibTasks, st.name)
		r.sibDirty = true
		return ActionSeeded
	case StateRootOnly:
		moveMappingEntry(r.rootTasks, r.sibTasks, st.name)
		stripEjectedTaskMarkers(r.sibTasks, st.name)
		r.rootDirty = true
		r.sibDirty = true
		return ActionMigrated
	case StateMigrated:
		return ActionSkipped
	case StateCollision:
		// Unreachable without --force (guarded earlier); treat defensively.
		return ActionSkipped
	default:
		return ActionSkipped
	}
}

// reseed re-seeds a task under --force: any root/sibling copy is removed and the
// fresh default is written into the override with the managed banner.
func (r *unitRun) reseed(st seedTask) Action {
	existed := mappingHasKey(r.rootTasks, st.name) || mappingHasKey(r.sibTasks, st.name)
	if removeMappingEntry(r.rootTasks, st.name) {
		r.rootDirty = true
	}
	removeMappingEntry(r.sibTasks, st.name)
	setMappingEntry(r.sibTasks, st.name, st.body, ejectedBanner(st.name))
	stripEjectedTaskMarkers(r.sibTasks, st.name)
	r.sibDirty = true
	if existed {
		return ActionReseeded
	}
	return ActionSeeded
}

// persist encodes and writes the override and root taskfiles, skipping files
// that did not change. Encoding happens before any write so a marshal failure
// leaves the tree untouched.
func (r *unitRun) persist(includeAdded bool) error {
	siblingChanged := r.sibDirty
	rootChanged := r.rootDirty || includeAdded

	var sibBytes, rootBytes []byte
	var err error
	if siblingChanged {
		if sibBytes, err = r.sibling.encode(); err != nil {
			return err
		}
	}
	if rootChanged {
		if rootBytes, err = r.root.encode(); err != nil {
			return err
		}
	}

	if siblingChanged {
		if err := writeFileAtomic(r.siblingPath, sibBytes); err != nil {
			return err
		}
	}
	if rootChanged {
		if err := writeFileAtomic(rootTaskfilePath(r.repoRoot), rootBytes); err != nil {
			return err
		}
	}
	return nil
}
