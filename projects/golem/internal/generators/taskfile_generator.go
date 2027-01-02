package generators

import (
	"fmt"
	"os"
	"path/filepath"

	"charm.land/huh/v2"
	"udit.ca/golem/internal/builder"
	"udit.ca/golem/internal/chartprofile"
)

// TaskfileGenerator creates or updates the root taskfile with required tasks,
// under the name the repository already gives it (see taskfileName).
type TaskfileGenerator struct {
	ctx       *WizardContext
	confirmed bool
	// cachedExternal stores per-container external sources discovered before
	// Dockerfile rewriting. It is per-generator rather than package-global
	// because a render is a per-instance operation: as a global it was written
	// by every concurrent Render, which the race detector reports and which let
	// one render observe another's containers.
	cachedExternal map[string][]builder.ExternalCopySource
}

// NewTaskfileGenerator creates a TaskfileGenerator.
func NewTaskfileGenerator(ctx *WizardContext) *TaskfileGenerator {
	return &TaskfileGenerator{ctx: ctx}
}

func (g *TaskfileGenerator) Name() string { return "Taskfile Generation" }

func (g *TaskfileGenerator) Description() string {
	return "Creates or updates taskfile.yml with the required build\nand stage-artifacts tasks for your project."
}

func (g *TaskfileGenerator) Requires() []string { return nil }

func (g *TaskfileGenerator) Detect(_ string) bool {
	return len(g.ctx.Projects) > 0 || len(g.ctx.Charts) > 0 || len(g.ctx.Containers) > 0 || g.ctx.Mapping.HasArtifacts()
}

func (g *TaskfileGenerator) SetConfirmed(v bool) { g.confirmed = v }

func (g *TaskfileGenerator) Prompt() error {
	if g.confirmed {
		return nil
	}
	return huh.NewConfirm().
		Title("Generate/update taskfile.yml?").
		Description("Creates or merges required tasks (build, stage-artifacts, etc.) into your taskfile.yml.").
		Affirmative("Yes").
		Negative("Skip").
		Value(&g.confirmed).
		WithTheme(GolemTheme()).
		Run()
}

func (g *TaskfileGenerator) Generate(root string) error {
	if !g.confirmed {
		return nil
	}

	taskfilePath := filepath.Join(root, taskfileName(root))

	// Detect external COPY/ADD sources BEFORE rewriting, so staging
	// tasks can reference the original repo-relative paths.
	g.detectAndCacheExternalSources()

	// Rewrite Dockerfiles whose COPY/ADD instructions reference files outside
	// their build context — update the paths to use collocated staged names.
	g.rewriteExternalDockerfilePaths()

	exists, err := PathExists(taskfilePath)
	if err != nil {
		return err
	}
	if exists {
		if err := g.mergeTaskfile(taskfilePath); err != nil {
			return err
		}
	} else {
		if err := g.createTaskfile(taskfilePath); err != nil {
			return err
		}
	}

	return g.seedChartOverrides(root)
}

// Render renders the taskfile.yml merge result to memory without writing. The
// taskfile Content is the full file the merge would produce (fresh file or
// existing plus missing tasks). The Dockerfile COPY-path rewrite and the
// chart-overrides directory creation are write-time side effects of Generate
// and are intentionally excluded from the read-only plan.
//
// Content and Units answer two different questions and are computed separately.
// Content is what SHOULD be on disk, so a unit the user owns is excluded from
// it and can never be re-seeded. Units is the ownership set eject reasons over,
// so it lists every managed unit — including the owned ones, flagged Owned —
// and re-ejecting an already-ejected step stays a clean no-op instead of
// failing to resolve.
func (g *TaskfileGenerator) Render(root string) ([]RenderedFile, error) {
	taskfilePath := filepath.Join(root, taskfileName(root))

	// Populate the external-source cache from the current (un-rewritten)
	// Dockerfiles so staging tasks render identically to Generate. This only
	// reads Dockerfiles; it never writes.
	g.detectAndCacheExternalSources()

	content, _, _, err := g.renderTaskfileContent(taskfilePath)
	if err != nil {
		return nil, err
	}

	exists, err := PathExists(taskfilePath)
	if err != nil {
		return nil, err
	}
	mode := WriteModeMerge
	if !exists {
		mode = WriteModeCreate
	}
	taskfile := newRenderedFile(filepath.Base(taskfilePath), content, mode, KindTaskfile)
	if taskfile.Reference, err = g.referenceSections(root); err != nil {
		return nil, err
	}
	appendUnclaimedUnits(&taskfile)
	if err := g.appendOwnedUnits(taskfilePath, &taskfile); err != nil {
		return nil, err
	}
	return []RenderedFile{taskfile}, nil
}

// appendUnclaimedUnits adds to the ownership set every managed task the taskfile
// defines WITHOUT markers — one the user customised, which claimedTaskSet leaves
// unwrapped. Units is parsed from the markers in Content, so without this such a
// task would be invisible to `gol eject task`, whose documented job includes
// moving exactly that customised root task into the managed sibling.
//
// A reference task absent from Content's sections can only be one of these: the
// merge adds every task that is missing outright, and an owned task is excluded
// from the reference. Its seed is the template body, as for any other unit.
func appendUnclaimedUnits(file *RenderedFile) {
	present := make(map[string]bool, len(file.Units))
	for _, u := range file.Units {
		present[u.Name] = true
	}
	for _, s := range file.Reference {
		if present[s.Name] {
			continue
		}
		file.Units = append(file.Units, RenderedUnit{Name: s.Name, Content: []byte(s.Content), Managed: true})
	}
}

// appendOwnedUnits adds the managed units the user already owns to the rendered
// taskfile's ownership set. They are absent from Content by construction (the
// merge never re-seeds an owned task), so their seed bodies are recovered from
// an ownership-blind template render — the very content golem would produce if
// the unit had never been ejected. Each is flagged Owned so consumers
// can tell "golem manages this and it is already yours" from "golem manages
// this and it is on disk".
func (g *TaskfileGenerator) appendOwnedUnits(path string, file *RenderedFile) error {
	owned := OwnedUnits(filepath.Dir(path), filepath.Base(path), KindTaskfile)
	if len(owned) == 0 {
		return nil
	}
	full, err := g.renderTaskfileIgnoringOwnership()
	if err != nil {
		return err
	}
	present := make(map[string]bool, len(file.Units))
	for _, u := range file.Units {
		present[u.Name] = true
	}
	for _, u := range unitsFromContent(filepath.Base(path), full) {
		if !owned[u.Name] || present[u.Name] {
			continue
		}
		u.Owned = true
		file.Units = append(file.Units, u)
	}
	return nil
}

// renderTaskfileContent computes the taskfile.yml content for the file at path
// in memory, writing nothing. It assumes detectAndCacheExternalSources has
// already populated the external-source cache. It reads the existing file when
// present, otherwise merges into a fresh skeleton. Units the user owns are
// excluded from the result. changed reports whether the merge altered an
// existing file (always true when the file is new); when an existing file is
// unchanged the returned content is its verbatim bytes.
func (g *TaskfileGenerator) renderTaskfileContent(path string) (content []byte, added []string, changed bool, err error) {
	existed, err := PathExists(path)
	if err != nil {
		return nil, nil, false, err
	}
	src, err := taskfileSource(path, existed)
	if err != nil {
		return nil, nil, false, err
	}
	owned := OwnedUnits(filepath.Dir(path), filepath.Base(path), KindTaskfile)
	return g.renderTaskfileFromSource(owned, src, existed)
}

// referenceSections renders the PRISTINE body of every managed task: the
// template render, computed WITHOUT reading the taskfile on disk. It is the
// reference drift detection diffs against, and it exists because the merge
// render cannot serve that purpose.
//
// renderTaskfileContent reads the file at path and re-wraps its bodies verbatim.
// That is correct for WRITING — a merge must read what is on disk, and
// write_plan.go's contract requires Content to be the full merge result — but it
// makes `expected = f(actual)`, so a diff can only ever surface what the merge
// would ADD. A managed section present with a wrong body compares equal to
// itself and is invisible. Rendering from the skeleton instead makes the
// two sides of the diff genuinely independent quantities.
//
// Ownership is still honoured: an ejected task is excluded from the reference
// exactly as it is excluded from the merge, so eject remains the escape hatch
// from managed-body enforcement rather than a source of permanent drift.
func (g *TaskfileGenerator) referenceSections(root string) ([]ManagedSection, error) {
	content, _, _, err := g.renderTaskfileFromSource(OwnedUnits(root, taskfileName(root), KindTaskfile), taskfileSkeleton(), false)
	if err != nil {
		return nil, err
	}
	return ParseManagedSections(string(content), MarkerStyleHash), nil
}

// renderTaskfileIgnoringOwnership renders the taskfile as if nothing were
// ejected, so every managed unit — including the owned ones — appears with its
// seed body. It is the inventory render behind appendOwnedUnits and is never
// written to disk.
//
// It renders from the skeleton, not the file on disk, so every managed task is
// present and wrapped with its template body — the fresh default eject seeds.
// Rendering the on-disk file instead would drop an owned task the root still
// defines without markers (claimedTaskSet), and eject could then no longer find
// it to report the collision.
func (g *TaskfileGenerator) renderTaskfileIgnoringOwnership() ([]byte, error) {
	content, _, _, err := g.renderTaskfileFromSource(nil, taskfileSkeleton(), false)
	return content, err
}

// renderTaskfileFromSource merges the required tasks into src (existing file
// bytes or the fresh skeleton) and returns the encoded content, the names of
// the added tasks, and whether an existing document changed. It performs no
// filesystem writes. Pre-existing golem:generated markers are stripped from src
// before parsing and re-emitted around the managed task bodies afterwards, so
// output stays byte-stable and idempotent. When an existing document is
// otherwise unchanged, its stripped bytes are re-wrapped verbatim so formatting
// is preserved. A change to an existing document is spliced into its lines, so
// the user's own lines are not rewritten (taskfile_splice.go).
//
// owned is the set of unit names the user owns, as resolved by the shared
// ownership model (ownership.go); those tasks are never re-seeded and are left
// out of both the merge and the managed section set, so an ejected task survives
// generate and update. Pass nil to render the full managed set regardless of
// ownership.
//
// Only the tasks golem actually owns in the document are wrapped — see
// claimedTaskSet. A task the user defined without markers keeps its body and
// stays theirs.
func (g *TaskfileGenerator) renderTaskfileFromSource(owned map[string]bool, src []byte, existed bool) (content []byte, added []string, changed bool, err error) {
	// Pre-existing markers are stripped before parsing and re-emitted around the
	// managed task bodies afterwards, so output stays byte-stable and idempotent.
	clean := stripSectionMarkerLines(string(src), MarkerStyleHash)

	// The document is parsed from LF text and a re-encoded result is given the
	// source's line endings back. yaml.v3 keeps a CRLF source's carriage
	// returns inside comments and blank lines, and re-encoding them corrupts
	// the file: stray blank lines, and a marker comment moved out of its task.
	doc, rootNode, err := parseTaskfileYAMLBytes([]byte(withLineEnding(clean, lineEndingLF)))
	if err != nil {
		return nil, nil, false, err
	}

	tasksNode := findOrCreateTasksNode(rootNode)
	added, skipped := g.addMissingTasks(tasksNode, owned)
	varsAdded := g.mergeVars(rootNode) + g.mergeChartVars(rootNode)
	modified := removeResetPermissionsTask(tasksNode)

	managed := g.managedTaskSet(tasksNode)
	version := markerVersion(g.ctx)

	content = []byte(clean)
	// A root var added to an existing file counts as a change like an added
	// task. Before it did, a var a newer template declares (NAMESPACE_ARG)
	// reached an existing taskfile only when some task was added too.
	changed = !existed || len(added) > 0 || varsAdded > 0 || modified
	if changed {
		injectMergeSummary(tasksNode, added, skipped)
		ensureBlankLineBetweenMappingEntries(tasksNode)
		normalizeBlockScalars(doc)
		if content, err = encodeTaskfileBytes(doc); err != nil {
			return nil, nil, false, err
		}
		if existed {
			content = keepLayout(withLineEnding(clean, lineEndingLF), content, rootNode, managed, version)
		}
		content = []byte(withLineEnding(string(content), dominantLineEnding(src)))
	}

	if !existed {
		return wrapTaskfileSections(content, managed, version, stampEveryBody(g.ctx.CLIVersion)), added, changed, nil
	}
	known, err := g.pristineTaskBodies(owned)
	if err != nil {
		return nil, nil, false, err
	}
	claimed := g.claimedTaskSet(known, src, content, managed, added)
	stamp := provenanceStamper(known, src, g.ctx.CLIVersion)
	return wrapTaskfileSections(content, claimed, version, stamp), added, changed, nil
}

// taskfileSource returns the bytes to merge into: the existing file contents
// when it exists, otherwise the minimal skeleton used for fresh taskfiles.
func taskfileSource(path string, existed bool) ([]byte, error) {
	if !existed {
		return taskfileSkeleton(), nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading taskfile: %w", err)
	}
	return data, nil
}

// ---------- full creation via skeleton + merge ----------

func (g *TaskfileGenerator) createTaskfile(path string) error {
	PrintInfo("Creating new " + filepath.Base(path))

	// Merge the required tasks into a minimal skeleton in memory so that both
	// fresh and existing repos share one renderer, eliminating drift between a
	// Go template and the YAML-aware merge logic.
	content, added, _, err := g.renderTaskfileFromSource(
		OwnedUnits(filepath.Dir(path), filepath.Base(path), KindTaskfile), taskfileSkeleton(), false)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, content, 0644); err != nil {
		return fmt.Errorf("writing taskfile: %w", err)
	}
	PrintStatus(fmt.Sprintf("Added tasks to %s: %v", filepath.Base(path), added))
	return nil
}

// taskfileSkeleton returns the minimal taskfile bytes used as the merge base
// when no taskfile.yml exists yet.
func taskfileSkeleton() []byte {
	return []byte("version: \"3\"\n\ntasks: {}\n")
}

// ---------- YAML-aware merge ----------

func (g *TaskfileGenerator) mergeTaskfile(path string) error {
	PrintInfo("Merging required tasks into existing " + filepath.Base(path))

	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("reading taskfile: %w", err)
	}

	content, added, changed, err := g.renderTaskfileFromSource(
		OwnedUnits(filepath.Dir(path), filepath.Base(path), KindTaskfile), data, true)
	if err != nil {
		return err
	}
	if !changed {
		PrintInfo("All required tasks already present in " + filepath.Base(path))
		return nil
	}

	if err := os.WriteFile(path, content, 0644); err != nil {
		return fmt.Errorf("writing taskfile: %w", err)
	}

	PrintStatus(fmt.Sprintf("Added tasks to %s: %v", filepath.Base(path), added))
	return nil
}

// ---------- chart-overrides seeding ----------

// seedChartOverrides creates the chart-overrides/ root of a repo that has
// deployable charts, and nothing beneath it. Every override file is scoped to a cluster
// (chart-overrides/<cluster>/<profile>/<chart>-overrides.yaml) and only the
// user knows their cluster names, so no per-cluster directory or file is
// seeded. Whatever the tree already holds is left untouched.
func (g *TaskfileGenerator) seedChartOverrides(root string) error {
	if len(g.ctx.deployableCharts()) == 0 {
		return nil
	}

	overridesDir := filepath.Join(root, chartprofile.RootDir)
	if err := os.MkdirAll(overridesDir, 0755); err != nil {
		return fmt.Errorf("creating chart-overrides directory: %w", err)
	}
	return nil
}
