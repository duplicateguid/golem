package generators

import (
	"fmt"
	"sort"
)

// This file defines the read-only render-plan API: the in-process seam consumed
// by `gol eject` (F4) and `gol update workspace` (F5). It lets callers
// render every applicable generator to memory — writing nothing — so drift can
// be detected against on-disk files and ownership can be reasoned about without
// mutating the workspace.
//
// The contract is intentionally small and stable:
//
//   - RenderPlan(ctx) renders all applicable generators, returning one
//     RenderedFile per managed artifact. It performs zero filesystem writes.
//   - RenderedFile.Content is byte-exact to what `gol generate` writes to
//     disk, so a consumer can diff it directly against the working tree.
//   - IsOwned is the ownership predicate (superseding bare HasKeepMarker),
//     defined in ownership.go: a file — or a single unit within one — that the
//     user owns is never overwritten or re-seeded by golem.
//
// Managed sub-sections within a file (the `golem:generated` blocks defined by
// section_markers.go) are surfaced as RenderedUnit values so eject can seed
// individual units, each carrying its own resolved ownership. Marker parsing is
// delegated entirely to the shared section-marker model — this file never
// hand-writes or hand-parses markers.

// WriteMode classifies how a RenderedFile's write step reconciles the rendered
// content with any file already on disk. It is a typed enum; every switch over
// a WriteMode must handle all three cases.
type WriteMode int

const (
	// WriteModeCreate writes the file only when it does not already exist.
	// Used for user-owned scaffold files that golem seeds once and never
	// touches again.
	WriteModeCreate WriteMode = iota
	// WriteModeMerge reconciles rendered content into an existing file
	// non-destructively (adding only what is missing) — the Content is the
	// full merge result, i.e. what the file would become. Used by the
	// taskfile, sonar and gitignore generators.
	WriteModeMerge
	// WriteModeOverwriteGuarded replaces the whole file from the current
	// template, unless the on-disk file carries the golem:keep marker (in
	// which case it is left untouched). Used by the workflow generators.
	WriteModeOverwriteGuarded
)

// String returns a short, stable identifier for the write mode.
func (m WriteMode) String() string {
	switch m {
	case WriteModeCreate:
		return "create"
	case WriteModeMerge:
		return "merge"
	case WriteModeOverwriteGuarded:
		return "overwrite-guarded"
	default:
		return "unknown"
	}
}

// RenderedUnit is a single golem-managed sub-section within a RenderedFile,
// derived from the file's `golem:generated` section markers via the shared
// section-marker model. Eject seeds ownership per unit; F5 drift detection
// generally ignores units and diffs whole-file Content.
type RenderedUnit struct {
	// Name is the ownership-set key from the section's begin marker (e.g. a
	// task name or workflow job id).
	Name string
	// Content is the verbatim body between the section's begin and end
	// markers (the marker lines themselves excluded).
	Content []byte
	// Managed reports that the unit is a golem-managed section (always true
	// for units produced from parsed markers).
	Managed bool
	// Owned reports unit-level ownership: the user owns this unit, either
	// because the whole artifact carries the golem:keep marker or because the
	// unit is owned elsewhere in the repo (e.g. an ejected task living in the
	// wired-in managed sibling). See IsOwned in ownership.go. It is populated by
	// RenderPlan against the target repo; a generator's own Render leaves it
	// false.
	Owned bool
}

// RenderedFile is one managed artifact rendered fully to memory. It is the unit
// of the render plan returned by RenderPlan.
type RenderedFile struct {
	// Path is the repo-relative path of the artifact (forward-slash form as
	// produced by filepath.Join on the host).
	Path string
	// Content is the full expected file content, byte-exact to what
	// `gol generate` writes to disk.
	Content []byte
	// Mode is the write reconciliation strategy for this file.
	Mode WriteMode
	// Kind is a coarse routing tag for the artifact (e.g. "taskfile",
	// "workflow", "sonar", "gitignore", "docs"). Eject uses
	// it to route seeding; F5 ignores it.
	Kind string
	// Owned reports coarse whole-file ownership: the on-disk file carries the
	// golem:keep marker (see IsOwned). It enables an early skip for
	// user-owned files. It is populated by RenderPlan against the target repo;
	// a generator's own Render leaves it false.
	Owned bool
	// Units holds the golem-managed sub-sections within Content. It is nil for
	// whole-file artifacts and populated for structured multi-unit files.
	Units []RenderedUnit
	// Reference holds the PRISTINE body of each `golem:generated` section in
	// this file: the template render, computed WITHOUT reading the file on
	// disk. It is the reference drift detection diffs against.
	//
	// It is nil for WriteModeCreate and WriteModeOverwriteGuarded, where
	// Content IS the template render and parsing it back is already a genuine
	// reference — those artifacts are unaffected by this field.
	//
	// It MUST be populated by a WriteModeMerge generator whose Content carries
	// managed sections. There, Content is the merge result and therefore a
	// function of the on-disk bytes, so diffing it against disk compares every
	// section with itself. RenderPlan rejects a merge-mode file
	// that omits it — see validateMergeReference.
	Reference []ManagedSection
}

// Renderer is implemented by generators that can render their managed artifacts
// to memory without writing to disk. RenderPlan consumes it; the write path of
// each generator's Generate is expressed as rendering followed by a write.
type Renderer interface {
	// Render returns the artifacts this generator would produce for the repo
	// rooted at root, computed in memory. It may read existing files (to
	// compute merge results) but must never write.
	Render(root string) ([]RenderedFile, error)
}

// newRenderedFile builds a RenderedFile for a whole-file artifact, populating
// Units by parsing any `golem:generated` sections in content with the shared
// section-marker model (never a local parse). Owned is left false; RenderPlan
// fills it against the target repo.
func newRenderedFile(path string, content []byte, mode WriteMode, kind string) RenderedFile {
	return RenderedFile{
		Path:    path,
		Content: content,
		Mode:    mode,
		Kind:    kind,
		Units:   unitsFromContent(path, content),
	}
}

// unitsFromContent extracts the managed sub-sections of content as RenderedUnit
// values, choosing the marker style from the file name. It returns nil when the
// content carries no managed sections.
func unitsFromContent(path string, content []byte) []RenderedUnit {
	sections := ParseManagedSections(string(content), MarkerStyleForFilename(path))
	if len(sections) == 0 {
		return nil
	}
	units := make([]RenderedUnit, 0, len(sections))
	for _, s := range sections {
		units = append(units, RenderedUnit{
			Name:    s.Name,
			Content: []byte(s.Content),
			Managed: true,
		})
	}
	return units
}

// RenderPlan renders every applicable generator to memory and returns the
// resulting artifacts, performing zero filesystem writes and emitting no
// output. It is the read-only seam consumed by eject (F4) and update-drift
// (F5):
//
//   - Applicability is decided by each generator's Detect against ctx.Root, so
//     the plan reflects the detected target-repo structure (projects,
//     containers, charts, docs).
//   - Each RenderedFile.Content is byte-exact to what `gol generate` writes.
//   - Owned is populated per file via IsOwned against the target repo, so a
//     consumer can skip files the user owns.
//   - Every rendered file honours the SINGLE-BLOCK invariant: a managed-section
//     name identifies exactly one `golem:generated` block. A generator that
//     emits the same name twice is rejected with an error rather than allowed to
//     produce a shape the drift and apply engines cannot reconcile (see
//     managed_block.go).
//   - Every WriteModeMerge file that carries managed sections declares the
//     pristine RenderedFile.Reference those sections are diffed against. A
//     generator that omits it is rejected, because its Content — the merge
//     result — is computed from the file on disk and cannot detect a changed
//     section body (see managed_reference.go).
//
// Silence is part of the contract, deliberately widened: this seam was
// originally specified as write-free only, which left narration permitted, and
// merge-mode generators (taskfile, sonar, gitignore) duly narrate their
// reconciliation through the shared printer, whose sink is os.Stdout. A bare
// render therefore leaked lines like "Task 'build' already exists, skipping"
// onto the stdout of whatever command triggered it. Because the report-only
// drift check calls this on every single invocation, that noise reached the
// stdout of machine-read commands: it is what corrupted `gol repo-version
// --json`, whose stdout is a mintaka JSON passthrough that CI pipes into jq.
// RenderPlan now silences the printer for its own duration.
//
// Do not re-introduce Print* narration on a render path in the belief that
// write-free is sufficient — it is not. Callers that want to narrate do so
// around RenderPlan, from the write half.
//
// It returns the first render error encountered, wrapped with the generator's
// name.
// planGeneratorsFn resolves the generator set RenderPlan renders. It is a
// package variable purely so a test can drive the REAL RenderPlan with an
// adversarial generator.
//
// That matters here more than it usually would. The guards RenderPlan calls
// (validateSingleBlock, validateMergeReference) exist to reject shapes a
// generator must never emit, and a guard tested only by calling it directly with
// a hand-made argument proves nothing about whether the plan can reach it —
// which is the exact failure mode this package keeps finding (a mechanism that
// is present, documented, and structurally unable to fire). Injecting the
// adversary here makes the guard's reachability the thing under test.
var planGeneratorsFn = AllGenerators

func RenderPlan(ctx *WizardContext) ([]RenderedFile, error) {
	defer SilenceOutput()()

	// Reject a project directory golem cannot represent BEFORE rendering
	// anything. Every consumer — generate, eject, drift detection, update
	// workspace — renders through here, so this is the one place the check can
	// hold for all of them at once.
	if err := validateProjectNames(ctx.Projects); err != nil {
		return nil, err
	}
	// The same holds for container directories, which additionally must not
	// flatten onto one stage-artifacts-<container> task name.
	if err := validateContainerNames(renderedContainerNames(ctx)); err != nil {
		return nil, err
	}

	var plan []RenderedFile
	for _, gen := range planGeneratorsFn(ctx) {
		renderer, ok := gen.(Renderer)
		if !ok || !gen.Detect(ctx.Root) {
			continue
		}
		files, err := renderer.Render(ctx.Root)
		if err != nil {
			return nil, fmt.Errorf("rendering %s: %w", gen.Name(), err)
		}
		if err := validateSingleBlock(ctx.Root, gen.Name(), files); err != nil {
			return nil, err
		}
		if err := validateMergeReference(gen.Name(), files); err != nil {
			return nil, err
		}
		for i := range files {
			resolveOwnership(ctx.Root, &files[i])
			plan = append(plan, files[i])
		}
	}
	return plan, nil
}

// resolveOwnership populates a rendered file's ownership against the target
// repo: whole-file ownership on the file, and unit-level ownership on each of
// its units, both through the shared IsOwned predicate (ownership.go). The unit
// set is resolved once per file rather than per unit so a multi-unit artifact
// costs a single include-graph walk.
func resolveOwnership(root string, f *RenderedFile) {
	f.Owned = IsOwned(OwnershipTarget{Root: root, Path: f.Path, Kind: f.Kind})
	if len(f.Units) == 0 {
		return
	}
	ownedUnits := OwnedUnits(root, f.Path, f.Kind)
	for i := range f.Units {
		f.Units[i].Owned = f.Owned || ownedUnits[f.Units[i].Name]
	}
}

// IsOwned is the unified ownership predicate shared across the render/eject/
// update commands (superseding bare HasKeepMarker). It has moved to
// ownership.go, where it resolves both whole-file and unit-level ownership; see
// that file for the model.

// sortRenderedFiles orders files by Path in place, giving RenderPlan and
// multi-file generators deterministic output regardless of map iteration order.
func sortRenderedFiles(files []RenderedFile) {
	sort.Slice(files, func(i, j int) bool {
		return files[i].Path < files[j].Path
	})
}
