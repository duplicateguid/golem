package generators

import "sort"

// This file defines the expected-output API: the core-importable, read-only
// "what SHOULD be on disk" surface consumed in-process by drift detection
// (`gol update`). It is a thin, additive projection over RenderPlan —
// it never forks the renderer, never re-implements templates, and never writes
// to disk.
//
// Drift detection asks a single question per managed path: "does the file on
// disk match what `gol generate` would produce at the current CLI version?"
// Answering it needs four things per path — the byte-exact expected content,
// whether the user owns the file (`golem:keep`), the file's WRITE MODE, and —
// for the merge-mode artifacts — the pristine REFERENCE body of each managed
// section.
//
// The write mode was originally dropped here, on the stated grounds that it was
// one of "the eject-oriented RenderedFile fields (Units, Kind, Mode)" and that
// omitting it kept "the drift contract minimal and stable". That justification
// was wrong on its face, and the comment asserting it outlived the code it
// described: write_plan.go:17 says reconciliation is "driven entirely by each
// file's WriteMode". Mode is not eject-oriented — it IS the write contract.
//
// Dropping it cost user data. With only Owned to reason with, classifyFile
// could not tell "this file must match the template" from "this file is a
// scaffold seed golem wrote once and must never touch again", so every user
// edit to a WriteModeCreate artifact became DriftModified and
// `gol update workspace --yes` reverted it to the empty seed — 11 of 11
// artifacts, silently.
//
// The reference is the same lesson at the level of CONTENT rather than write
// mode. For a merge-mode artifact the expected content is the merge result,
// which is computed FROM the file on disk, so diffing it against disk compares
// every managed section with itself. Detection needs a body derived from the
// template alone — see managed_reference.go.
//
// Units and Kind ARE eject-oriented and remain dropped. Neither Mode nor
// Reference belongs with them.
//
// Contract, mirrored from RenderPlan:
//
//   - ExpectedOutput performs ZERO filesystem writes and issues no prompts. It
//     reads the target repo (to detect structure and compute merge results /
//     ownership) but never mutates it. The read-only guarantee is proven by the
//     same read-only-tree test that guards RenderPlan.
//   - ExpectedFile.Content is byte-exact to what `gol generate` writes to
//     disk at the given version, including the `golem:generated` section
//     markers stamped at that version. A consumer diffs it directly against the
//     on-disk bytes.
//   - ExpectedFile.Owned is the unified ownership predicate (IsOwned): a
//     user-owned (`golem:keep`) file that drift must skip.
//   - ExpectedFile.Mode is the write contract, carried verbatim from
//     RenderedFile.Mode. It is what lets a consumer honour the scaffold-seed
//     contract (seed_contract.go) instead of overwriting user content.
//   - Results are sorted by Path for deterministic output regardless of
//     generator or map iteration order.

// ExpectedFile is one file golem expects to exist on disk with specific
// content, computed entirely in memory by ExpectedOutput. It is the
// drift-detection view of a RenderedFile: the expected bytes, whole-file
// ownership and the write mode, with the eject-only Units/Kind fields dropped.
type ExpectedFile struct {
	// Path is the repo-relative path of the managed artifact (forward-slash
	// form as produced by filepath.Join on the host).
	Path string
	// Content is the full expected file content, byte-exact to what
	// `gol generate` writes to disk at the requested version. Diff it
	// directly against the on-disk bytes to detect drift.
	Content []byte
	// Owned reports whole-file ownership: the on-disk file carries the
	// golem:keep marker (see IsOwned). Drift detection must skip owned files —
	// golem never overwrites them, so they can never be "drifted".
	Owned bool
	// Mode is the write contract for this artifact, carried over verbatim from
	// RenderedFile.Mode. Reconciliation is "driven entirely by each file's
	// WriteMode" (write_plan.go), so drift detection cannot tell "must match
	// the template" from "is a scaffold seed the user owns" without it.
	//
	// ZERO-VALUE HAZARD: WriteModeCreate is the zero value of WriteMode
	// (render_plan.go), so an ExpectedFile built by hand WITHOUT setting Mode
	// silently claims to be a create-mode scaffold seed and will be preserved
	// rather than reconciled. Build one with expectedFileFor rather than a bare
	// struct literal.
	Mode WriteMode
	// Reference carries the pristine template body of each `golem:generated`
	// section, computed WITHOUT reading the file on disk. It is projected
	// straight from RenderedFile.Reference and is nil for every artifact whose
	// Content is already a genuine template render; see managed_reference.go
	// for why merge-mode artifacts cannot use Content as their reference.
	//
	// Its zero value is the SAFE one — nil means "derive the reference from
	// Content", which is the behaviour that shipped first. That is the
	// opposite of Mode above, and the difference is not luck: it is why an
	// omitted Reference degrades to the old behaviour while an omitted Mode
	// silently reclassifies a managed file as an untouchable seed. Both still go
	// through expectedFileFor, because "safe when omitted" is a weaker guarantee
	// than "cannot be omitted".
	Reference []ManagedSection
}

// expectedFileFor projects a RenderedFile into its drift-detection view. EVERY
// construction of an ExpectedFile goes through here, because the field that
// matters most has a dangerous zero value: WriteModeCreate is the zero WriteMode
// (render_plan.go), so a bare struct literal that omits Mode silently claims to
// be an untouchable user scaffold seed. A golem-managed file built that way
// would stop being reconciled at all — including on the mandatory path, the one
// path in `update workspace` that already discloses its overwrites correctly.
//
// Reference is populated here for the same structural reason rather than for its
// own zero-value hazard: one construction path is what makes "did this artifact
// publish its reference?" answerable in one place instead of at every call site.
func expectedFileFor(rf RenderedFile) ExpectedFile {
	return ExpectedFile{
		Path:      rf.Path,
		Content:   rf.Content,
		Owned:     rf.Owned,
		Mode:      rf.Mode,
		Reference: rf.Reference,
	}
}

// ExpectedOutput returns the reference ("what SHOULD be on disk") output for the
// repository rooted at root, stamped for the given CLI version, computed
// entirely in memory. It writes nothing and prompts for nothing.
//
// It is the primary entrypoint for drift detection: scan the repo,
// render every applicable generator at the current version, and hand back one
// ExpectedFile per managed artifact for the caller to diff against disk. The
// version string (e.g. "1.0.0") is reduced to its major component and stamped
// into the rendered `golem:generated` section markers, exactly as
// `gol generate` does.
//
// It returns the first render error encountered, wrapped with the failing
// generator's name.
func ExpectedOutput(root, version string) ([]ExpectedFile, error) {
	ctx := NewWizardContext(root)
	ctx.MajorVersion = ParseMajorVersion(version)
	ctx.CLIVersion = version
	return ExpectedOutputForContext(ctx)
}

// ExpectedOutputForContext is the lower-level entrypoint used when the caller
// has already built and tuned a WizardContext (e.g. to inject a detected
// structure or a specific MajorVersion). It projects RenderPlan's output into
// the drift-focused ExpectedFile shape and sorts by Path. Like RenderPlan, it
// performs zero filesystem writes.
func ExpectedOutputForContext(ctx *WizardContext) ([]ExpectedFile, error) {
	plan, err := RenderPlan(ctx)
	if err != nil {
		return nil, err
	}
	files := make([]ExpectedFile, 0, len(plan))
	for i := range plan {
		files = append(files, expectedFileFor(plan[i]))
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].Path < files[j].Path
	})
	return files, nil
}

// ExpectedOutputByPath is a convenience wrapper around ExpectedOutput that keys
// the expected files by their repo-relative Path, so a drift consumer can look
// up the expected content for an on-disk file in O(1). Paths are unique within
// a render plan, so no entry is lost.
func ExpectedOutputByPath(root, version string) (map[string]ExpectedFile, error) {
	files, err := ExpectedOutput(root, version)
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]ExpectedFile, len(files))
	for _, f := range files {
		byPath[f.Path] = f
	}
	return byPath, nil
}
