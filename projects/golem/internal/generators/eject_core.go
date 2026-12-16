package generators

import (
	"path/filepath"
	"sort"
)

// This file defines the shared ownership/seed core API layered on the read-only
// RenderPlan seam (render_plan.go). It is the in-process contract that the
// `gol eject task` and `gol eject workflow` subcommands —
// and F5 update-drift — consume so every command reasons about "what
// does golem manage, and what may it (re-)seed" from one source of truth.
//
// The design goal is deliberate genericity over the render plan:
//
//   - A managed artifact's ejectable pieces come from RenderedFile.Units, the
//     `golem:generated` sections parsed by the shared section-marker model
//     (section_markers.go). Each section is one ejectable unit whose Content is
//     the seed body eject writes to own it.
//   - Templates do not yet carry section markers, so RenderedFile.Units is
//     currently nil for every file. This API therefore treats a marker-less
//     file as a single whole-file unit (Name == Path, Content == the whole
//     file). The moment markers land in templates, the same code surfaces the
//     finer-grained per-section units with no change at the call sites. Callers
//     must never special-case the nil-Units state themselves.
//   - Ownership is resolved by IsOwned (ownership.go) at both granularities —
//     the file-level GolemKeepMarker for a whole artifact and the repo-derived
//     unit claim for a single unit — and is surfaced per unit as Owned,
//     combined with the per-unit Managed flag from the section markers. This API
//     exposes both signals; it does not bake in the seed/skip/collision policy,
//     which is owned by the eject subcommands.

// Artifact routing kinds. These are the canonical RenderedFile.Kind values —
// the single source of truth for the coarse routing tag every generator stamps
// and every eject/update consumer switches on. Kinds are plain strings (not a
// typed enum) because they cross the render/eject seam as data and must stay
// open for new generators without a central switch.
const (
	// KindTaskfile tags the merged taskfile.yml artifact.
	KindTaskfile = "taskfile"
	// KindWorkflow tags a GitHub Actions workflow artifact under
	// .github/workflows (ci.yaml, documentation.yaml, …).
	KindWorkflow = "workflow"
	// KindSonar tags the sonar-project.properties artifact.
	KindSonar = "sonar"
	// KindGitignore tags the .gitignore artifact.
	KindGitignore = "gitignore"
	// KindDocs tags a documentation artifact under docs/.
	KindDocs = "docs"
)

// EjectableUnit is one golem-owned, ejectable piece of a render plan: a named
// managed section within an artifact (e.g. a taskfile task or a workflow job),
// together with the seed body eject writes when the user does not yet own it.
//
// It is derived generically from RenderedFile by EjectableUnits:
//
//   - When the file carries `golem:generated` sections, each section produces
//     one unit (Name/Content from RenderedFile.Units, Managed == true).
//   - When the file carries none (Units == nil), the whole file is surfaced as
//     a single unit (Name == File == Path, Content == the whole file,
//     Managed == false), so eject can seed at file granularity until markers
//     land in templates.
type EjectableUnit struct {
	// Name is the ownership-set key: the section name for a managed unit, or
	// the artifact's repo-relative path for a whole-file unit.
	Name string
	// Content is the seed body eject writes to own the unit: the section body
	// for a managed unit, or the whole file's content for a whole-file unit.
	Content []byte
	// File is the repo-relative path of the artifact containing the unit.
	File string
	// Kind is the containing artifact's routing kind (see the Kind* constants).
	Kind string
	// Mode is the write reconciliation mode of the containing artifact.
	Mode WriteMode
	// Managed reports whether the unit came from a parsed `golem:generated`
	// section (true) or is a synthetic whole-file unit (false).
	Managed bool
	// Owned reports that the unit is user-owned and must not be written or
	// re-seeded by golem: either the containing artifact carries the file-level
	// golem:keep marker, or the unit itself is owned elsewhere in the repo
	// (e.g. an ejected task in the wired-in managed sibling). See IsOwned.
	Owned bool
}

// EjectableUnits flattens a render plan into its ejectable units in plan order,
// projecting each RenderedFile with unitsOfFile so both the multi-section and
// whole-file cases are handled uniformly. It performs no filesystem access.
func EjectableUnits(plan []RenderedFile) []EjectableUnit {
	var units []EjectableUnit
	for i := range plan {
		units = append(units, unitsOfFile(plan[i])...)
	}
	return units
}

// unitsOfFile projects one RenderedFile into ejectable units. A file with no
// managed sections (Units == nil) yields a single whole-file unit; otherwise it
// yields one unit per managed section, each carrying the containing file's Path,
// Kind, Mode and Owned so downstream routing needs only the unit.
func unitsOfFile(f RenderedFile) []EjectableUnit {
	if len(f.Units) == 0 {
		return []EjectableUnit{{
			Name:    f.Path,
			Content: f.Content,
			File:    f.Path,
			Kind:    f.Kind,
			Mode:    f.Mode,
			Managed: false,
			Owned:   f.Owned,
		}}
	}
	out := make([]EjectableUnit, 0, len(f.Units))
	for _, u := range f.Units {
		out = append(out, EjectableUnit{
			Name:    u.Name,
			Content: u.Content,
			File:    f.Path,
			Kind:    f.Kind,
			Mode:    f.Mode,
			Managed: u.Managed,
			Owned:   f.Owned || u.Owned,
		})
	}
	return out
}

// UnitsForKind returns the ejectable units of the given artifact kind, in plan
// order. It is the entry point for a kind-specific consumer (e.g. `eject task`
// passes KindTaskfile, `eject workflow` passes KindWorkflow).
func UnitsForKind(plan []RenderedFile, kind string) []EjectableUnit {
	var out []EjectableUnit
	for _, u := range EjectableUnits(plan) {
		if u.Kind == kind {
			out = append(out, u)
		}
	}
	return out
}

// OwnershipSet returns the ordered, de-duplicated set of unit names golem
// manages for the given kind — the fixed task names for KindTaskfile
// (build-projects, build-<project>, stage-artifacts[-<container>],
// install-charts, test-charts, …) once markers land, or the whole-file paths
// until then. Names are returned in first-seen (plan) order and de-duplicated,
// so the result is a stable ownership set the consumer can range over.
func OwnershipSet(plan []RenderedFile, kind string) []string {
	var names []string
	seen := make(map[string]bool)
	for _, u := range UnitsForKind(plan, kind) {
		if seen[u.Name] {
			continue
		}
		seen[u.Name] = true
		names = append(names, u.Name)
	}
	return names
}

// SeedUnit returns the seed body eject writes for the named unit of the given
// kind and whether such a unit exists in the plan. The first matching unit wins
// (names within a kind are unique in a well-formed plan). The returned bytes are
// the unit's Content and must not be mutated by the caller.
func SeedUnit(plan []RenderedFile, kind, name string) ([]byte, bool) {
	for _, u := range UnitsForKind(plan, kind) {
		if u.Name == name {
			return u.Content, true
		}
	}
	return nil, false
}

// WorkflowRegistry returns the ejectable workflow templates of the plan keyed by
// file base name (e.g. "ci.yaml", "documentation.yaml"). It is the registry
// `eject workflow` consults to resolve a workflow name to its seed content and
// ownership. Each value is the whole RenderedFile{Kind:"workflow"} so the caller
// retains Path, Mode, Owned and any Units. When two workflow files share a base
// name the last in plan order wins.
func WorkflowRegistry(plan []RenderedFile) map[string]RenderedFile {
	reg := make(map[string]RenderedFile)
	for i := range plan {
		if plan[i].Kind != KindWorkflow {
			continue
		}
		reg[filepath.Base(plan[i].Path)] = plan[i]
	}
	return reg
}

// WorkflowNames returns the sorted base names of the plan's workflow templates,
// a convenience over WorkflowRegistry for listing/validation output.
func WorkflowNames(plan []RenderedFile) []string {
	reg := WorkflowRegistry(plan)
	names := make([]string, 0, len(reg))
	for name := range reg {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
