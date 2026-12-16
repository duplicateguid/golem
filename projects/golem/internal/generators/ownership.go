// Package generators — ownership.go defines THE ownership model: the single
// predicate every render/eject/update consumer asks "may golem write this?".
//
// Ownership is asked at two granularities and answered by one derivation:
//
//   - Whole file. The user owns the artifact outright, signalled by the
//     file-level `golem:keep` marker written by `gol eject workflow`.
//     Golem never rewrites such a file.
//   - Single unit. The user owns one `golem:generated` unit *within* an
//     artifact that golem otherwise still manages. This is what `gol eject
//     task` produces: the task is moved out of the root taskfile into a managed
//     sibling that is wired back in, while the root legitimately keeps its other
//     managed tasks. No file-level marker can express that without wrongly
//     freezing the whole file, so unit ownership is resolved from repo state
//     instead — see externalUnitOwners.
//
// Both questions go through IsOwned. A whole-file target is the Unit-empty case
// of the same call, so there is exactly one ownership predicate, not a
// file-level one plus a unit-level bolt-on. OwnedUnits is the set-shaped form of
// the identical derivation, for renderers that must ask about many units at
// once; IsOwned's unit branch is implemented on top of it so the two can never
// disagree.
//
// Ownership is always DERIVED — from the on-disk keep marker, or from the
// include graph the eject command writes. Nothing here reads a hand-maintained
// ownership registry.
package generators

import (
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/ejectresolver"
)

// OwnershipTarget identifies what ownership is being resolved for. Root and
// Path locate the managed artifact; Kind routes unit resolution to the right
// evidence; Unit names a single managed unit within the artifact, or is empty to
// ask about the artifact as a whole.
type OwnershipTarget struct {
	// Root is the absolute path of the repository root.
	Root string
	// Path is the repo-relative path of the managed artifact.
	Path string
	// Kind is the artifact's routing tag (see the Kind* constants). It selects
	// the unit-ownership evidence and any whole-file evidence (wholeFileOwners).
	Kind string
	// Unit is the name of the managed unit being asked about (e.g. a task
	// name). Empty asks about the whole artifact.
	Unit string
}

// abs returns the absolute on-disk path of the target's artifact.
func (t OwnershipTarget) abs() string {
	return filepath.Join(t.Root, filepath.FromSlash(t.Path))
}

// IsOwned is the ownership predicate shared across the render (F3), eject (F4)
// and update (F5) commands. It reports whether the target is user-owned and
// therefore must not be written or re-seeded by golem.
//
// A whole-file target (Unit empty) is owned when the file carries the
// file-level `golem:keep` marker. A unit target is owned when its artifact is
// owned outright — a kept file owns every unit inside it — or when the unit is
// claimed elsewhere in the repo, which is how an ejected taskfile unit is
// represented. A non-existent artifact is not owned.
//
// Some kinds also derive whole-file ownership from repo state (see
// wholeFileOwners): a managed docs layout the repo has customised is owned
// without a marker, because golem cannot rewrite it without destroying the
// customisation.
func IsOwned(t OwnershipTarget) bool {
	if HasKeepMarker(t.abs()) || ownedWholeByEvidence(t) {
		return true
	}
	if t.Unit == "" {
		return false
	}
	return OwnedUnits(t.Root, t.Path, t.Kind)[t.Unit]
}

// wholeFileOwners maps an artifact kind to evidence that the user owns the
// whole file even without a `golem:keep` marker.
var wholeFileOwners = map[string]func(root, path string) bool{
	KindDocs: isCustomisedDocsFile,
}

// ownedWholeByEvidence reports whether the target's kind derives whole-file
// ownership from the artifact's on-disk content.
func ownedWholeByEvidence(t OwnershipTarget) bool {
	resolve, ok := wholeFileOwners[t.Kind]
	return ok && resolve(t.Root, t.Path)
}

// OwnedUnits returns the set of unit names of the artifact at path that the user
// owns elsewhere in the repo — the set-shaped form of IsOwned's unit branch, for
// renderers that must filter a whole ownership set in one pass. It excludes
// whole-file ownership, which callers resolve with a Unit-empty IsOwned.
//
// The set is derived from repo state via the kind's registered evidence (see
// externalUnitOwners); a kind with no unit-level evidence yields an empty set,
// so artifacts that can only be owned whole are unaffected.
func OwnedUnits(root, path, kind string) map[string]bool {
	resolve, ok := externalUnitOwners[kind]
	if !ok {
		return nil
	}
	return resolve(root, path)
}

// externalUnitOwners maps an artifact kind to the repo-state evidence that
// resolves which of its units are owned outside the artifact itself. It is
// keyed by Kind rather than switched on inline so a new generator can express
// unit-level ownership without editing the predicate. A kind absent from the map
// supports whole-file ownership only.
var externalUnitOwners = map[string]func(root, path string) map[string]bool{
	KindTaskfile: taskfileUnitOwners,
}

// taskfileUnitOwners resolves the taskfile units the user owns: every task the
// repo resolves through the root taskfile's `includes:` graph. `gol eject
// task` moves a task into the managed sibling and wires it back with
// `flatten: true`, so a task reachable through an include — but no longer
// defined in the root — is definitionally ejected. Resolution reuses the
// run-time include walk (internal/ejectresolver) so generate/eject/update all
// see the exact task set go-task would.
func taskfileUnitOwners(root, _ string) map[string]bool {
	return ejectresolver.IncludedTaskNames(root)
}
