package generators

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"charm.land/huh/v2"
	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/chartprofile"
	"gopkg.in/yaml.v3"
)

// addedTaskComment is the head comment golem attaches to every task it adds to
// a user's taskfile. It names no subcommand deliberately: the comment persists
// in a file golem merges into rather than rewrites, so it outlives the release
// that wrote it. Tests derive from this const rather than restating it.
const addedTaskComment = "ADDED by golem — review and customize as needed"

// TaskfileGenerator creates or updates taskfile.yml with required tasks.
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

	taskfilePath := filepath.Join(root, taskfileFile)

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
	taskfilePath := filepath.Join(root, taskfileFile)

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
	taskfile := newRenderedFile(taskfileFile, content, mode, KindTaskfile)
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
	owned := OwnedUnits(filepath.Dir(path), taskfileFile, KindTaskfile)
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
	for _, u := range unitsFromContent(taskfileFile, full) {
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
	owned := OwnedUnits(filepath.Dir(path), taskfileFile, KindTaskfile)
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
	content, _, _, err := g.renderTaskfileFromSource(OwnedUnits(root, taskfileFile, KindTaskfile), taskfileSkeleton(), false)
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

// stampEveryBody returns the stamper for a render from the skeleton, where every
// managed body is the template's: each is stamped as written by cliVersion.
func stampEveryBody(cliVersion string) sectionStamper {
	return func(_, body string) string {
		return contentStamp(body, cliVersion)
	}
}

// provenanceStamper returns the stamper for a merge into an existing taskfile.
// A content hash certifies "golem wrote exactly this body", so a hash
// is only ever CREATED for a body golem is known to have generated:
//
//   - byte-identical to the current template: stamped as written by cliVersion,
//     unless its stamp on disk already certifies it, so the version recorded is
//     the one that first wrote the body and an upgrade adds no churn.
//
// Every other body carries over the stamp its begin marker already has on disk,
// verbatim, or none.
//
// Carrying a hash over is safe whether or not it still matches: a matching one
// is still true, and a stale one keeps recording that the body was edited.
// Re-hashing an edited body instead would launder the edit into something
// golem claims to have written, and the next template change would overwrite
// it.
func provenanceStamper(known map[string]string, src []byte, cliVersion string) sectionStamper {
	onDisk := beginMarkerHashes(src, MarkerStyleHash)
	return func(name, body string) string {
		stamp := onDisk[name]
		if isTemplateBody(known, name, body) && stampHash(stamp) != ContentHash(body) {
			return contentStamp(body, cliVersion)
		}
		return stamp
	}
}

// isTemplateBody reports whether body is the template body of task name in
// known.
func isTemplateBody(known map[string]string, name, body string) bool {
	ref, ok := known[name]
	return ok && sameBody(body, ref)
}

// beginMarkerHashes returns the content hash stamped in every `golem:generated`
// begin marker line of content, keyed by section name, whether or not the line
// pairs with an end marker. The first stamp for a name wins, matching
// coalesceSections; a marker without a hash contributes nothing.
func beginMarkerHashes(content []byte, style MarkerStyle) map[string]string {
	hashes := make(map[string]string)
	for _, line := range splitKeepNewlines(string(content)) {
		m := parseMarkerLine(line, style.delims())
		if _, seen := hashes[m.name]; m.isBegin && m.hash != "" && !seen {
			hashes[m.name] = m.hash
		}
	}
	return hashes
}

// claimedTaskSet narrows managed — every golem task name present in an EXISTING
// taskfile — to the tasks golem actually owns there, which are the only ones
// wrapped in golem:generated markers.
//
// A task is claimed when this merge added it, when the file carries any marker
// line naming it, or when its body is byte-identical to the current template.
// Any marker line suffices, not only a well-formed pair: a task whose end marker
// was lost is still one golem claimed, and must be re-wrapped and reported
// rather than quietly handed to the user. Anything
// else is a task the user defined or customised without markers — typically one
// seeded by a pre-marker golem and edited since, which the pre-marker merge
// never touched again. Wrapping it would assert ownership of content golem did
// not write, and every later update would then try to "repair" the user's
// definition back toward the template: appending template lines into their YAML
// (duplicated cmds, restored deps) or reporting it as edited inside markers the
// user never saw. Leaving it unwrapped keeps the pre-marker contract intact.
//
// body is the document the markers will be inserted into; src is the file as
// read, which still carries any markers; known holds the template body of each
// managed task.
func (g *TaskfileGenerator) claimedTaskSet(known map[string]string, src, body []byte, managed map[string]bool, added []string) map[string]bool {
	claimed := make(map[string]bool, len(managed))
	for _, name := range added {
		if managed[name] {
			claimed[name] = true
		}
	}
	for name := range markerNames(src, MarkerStyleHash) {
		if managed[name] {
			claimed[name] = true
		}
	}
	unclaimed := make(map[string]bool, len(managed))
	for name := range managed {
		if !claimed[name] {
			unclaimed[name] = true
		}
	}
	if len(unclaimed) == 0 {
		return claimed
	}
	for name, current := range taskBodies(body, unclaimed, markerVersion(g.ctx)) {
		if isTemplateBody(known, name, current) {
			claimed[name] = true
		}
	}
	return claimed
}

// markerNames returns the section name of every `golem:generated` begin or end
// marker line in content, whether or not the lines pair up into a section.
func markerNames(content []byte, style MarkerStyle) map[string]bool {
	names := make(map[string]bool)
	for _, line := range splitKeepNewlines(string(content)) {
		isBegin, isEnd, name, _ := classifyLine(line, style.delims())
		if isBegin || isEnd {
			names[name] = true
		}
	}
	return names
}

// pristineTaskBodies returns the template body of every managed task, keyed by
// task name, rendered from the skeleton and never from the file on disk.
func (g *TaskfileGenerator) pristineTaskBodies(owned map[string]bool) (map[string]string, error) {
	content, _, _, err := g.renderTaskfileFromSource(owned, taskfileSkeleton(), false)
	if err != nil {
		return nil, err
	}
	return sectionContentByName(ParseManagedSections(string(content), MarkerStyleHash)), nil
}

// taskBodies returns the body of each named task in the marker-free document
// body, keyed by task name. version only has to make the transient markers
// parseable; it never reaches disk.
func taskBodies(body []byte, names map[string]bool, version string) map[string]string {
	wrapped := wrapTaskfileSections(body, names, version, nil)
	return sectionContentByName(ParseManagedSections(string(wrapped), MarkerStyleHash))
}

// sameBody reports whether two task bodies are identical once line endings are
// normalised, so a CRLF checkout of a pristine task is still recognised as one.
func sameBody(a, b string) bool {
	return withLineEnding(a, lineEndingLF) == withLineEnding(b, lineEndingLF)
}

// managedTaskSet returns the set of task names this generation wraps in
// golem:generated markers: golem's required tasks that are actually present in
// the merged tasks mapping. It is the stable per-section ownership set (fixed
// task names — build-projects, build-<project>, stage-artifacts[-<container>],
// install-charts, test-charts, clean-project[s], default) that eject, drift and
// severity key off. A user-authored task that is not one of golem's required
// tasks is never wrapped, so it is never claimed as a managed section.
func (g *TaskfileGenerator) managedTaskSet(tasksNode *yaml.Node) map[string]bool {
	required := g.requiredTaskNames()
	present := collectMappingKeys(tasksNode)
	managed := make(map[string]bool)
	for name := range present {
		if required[name] {
			managed[name] = true
		}
	}
	return managed
}

// requiredTaskNames returns the set of task names golem manages for this
// repository, derived from requiredTasks.
func (g *TaskfileGenerator) requiredTaskNames() map[string]bool {
	names := make(map[string]bool)
	for _, rt := range g.requiredTasks() {
		names[rt.name] = true
	}
	return names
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

// detectAndCacheExternalSources parses every container Dockerfile and caches
// the external COPY/ADD sources before any rewrites occur.
func (g *TaskfileGenerator) detectAndCacheExternalSources() {
	g.cachedExternal = make(map[string][]builder.ExternalCopySource)
	for _, container := range g.ctx.Containers {
		dockerfilePath := filepath.Join(g.ctx.Root, g.ctx.dirs().Images, container, "Dockerfile")
		if _, err := os.Stat(dockerfilePath); err != nil {
			continue
		}
		sources, err := builder.ParseCopySources(dockerfilePath)
		if err != nil {
			continue
		}
		containerDir := filepath.Join(g.ctx.Root, g.ctx.dirs().Images, container)
		external := builder.DetectExternalSources(g.ctx.Root, containerDir, sources)
		if len(external) > 0 {
			g.cachedExternal[container] = external
		}
	}
}

// rewriteExternalDockerfilePaths iterates over containers and rewrites
// Dockerfile COPY/ADD instructions that reference files outside the build
// context to use the staged (collocated) paths instead.
func (g *TaskfileGenerator) rewriteExternalDockerfilePaths() {
	for container, external := range g.cachedExternal {
		dockerfilePath := filepath.Join(g.ctx.Root, g.ctx.dirs().Images, container, "Dockerfile")
		if err := RewriteDockerfileCopyPaths(dockerfilePath, external); err != nil {
			PrintWarn(fmt.Sprintf("Failed to rewrite Dockerfile for %s: %v", container, err))
		} else {
			PrintStatus(fmt.Sprintf("Rewrote Dockerfile COPY paths for %s", container))
		}
	}
}

// ---------- full creation via skeleton + merge ----------

func (g *TaskfileGenerator) createTaskfile(path string) error {
	PrintInfo("Creating new taskfile.yml")

	// Merge the required tasks into a minimal skeleton in memory so that both
	// fresh and existing repos share one renderer, eliminating drift between a
	// Go template and the YAML-aware merge logic.
	content, added, _, err := g.renderTaskfileFromSource(
		OwnedUnits(filepath.Dir(path), taskfileFile, KindTaskfile), taskfileSkeleton(), false)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, content, 0644); err != nil {
		return fmt.Errorf("writing taskfile: %w", err)
	}
	PrintStatus(fmt.Sprintf("Added tasks to taskfile.yml: %v", added))
	return nil
}

// taskfileSkeleton returns the minimal taskfile bytes used as the merge base
// when no taskfile.yml exists yet.
func taskfileSkeleton() []byte {
	return []byte("version: \"3\"\n\ntasks: {}\n")
}

// ---------- YAML-aware merge ----------

func (g *TaskfileGenerator) mergeTaskfile(path string) error {
	PrintInfo("Merging required tasks into existing taskfile.yml")

	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("reading taskfile: %w", err)
	}

	content, added, changed, err := g.renderTaskfileFromSource(
		OwnedUnits(filepath.Dir(path), taskfileFile, KindTaskfile), data, true)
	if err != nil {
		return err
	}
	if !changed {
		PrintInfo("All required tasks already present in taskfile.yml")
		return nil
	}

	if err := os.WriteFile(path, content, 0644); err != nil {
		return fmt.Errorf("writing taskfile: %w", err)
	}

	PrintStatus(fmt.Sprintf("Added tasks to taskfile.yml: %v", added))
	return nil
}

// parseTaskfileYAMLBytes parses taskfile YAML from an in-memory buffer,
// returning the document node and its root mapping node.
func parseTaskfileYAMLBytes(data []byte) (*yaml.Node, *yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, fmt.Errorf("parsing taskfile YAML: %w", err)
	}

	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, nil, fmt.Errorf("taskfile has unexpected YAML structure")
	}

	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, nil, fmt.Errorf("taskfile root is not a mapping")
	}

	return &doc, root, nil
}

// findOrCreateTasksNode locates the "tasks:" mapping in root, creating it if
// absent. The returned node always uses block style.
func findOrCreateTasksNode(root *yaml.Node) *yaml.Node {
	tasksNode := findMappingValue(root, "tasks")
	if tasksNode == nil {
		root.Content = append(root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "tasks"},
			&yaml.Node{Kind: yaml.MappingNode, Tag: yamlMapTag},
		)
		tasksNode = root.Content[len(root.Content)-1]
	}
	// Ensure block style so the encoder writes readable multi-line YAML
	// instead of collapsing everything into flow style ({}).
	tasksNode.Style = 0
	return tasksNode
}

// addMissingTasks appends any required tasks not already present in the tasks
// mapping. A task the user owns — an ejected task now living in a wired-in
// managed sibling, per the shared ownership model — is never re-added, so eject
// survives generate and update; owned is the set produced by OwnedUnits.
// Returns the names of added and skipped tasks.
func (g *TaskfileGenerator) addMissingTasks(tasksNode *yaml.Node, owned map[string]bool) (added, skipped []string) {
	existing := collectMappingKeys(tasksNode)
	for _, rt := range g.requiredTasks() {
		if _, ok := existing[rt.name]; ok {
			PrintSkip(fmt.Sprintf("Task '%s' already exists, skipping", rt.name))
			skipped = append(skipped, rt.name)
			continue
		}
		if owned[rt.name] {
			PrintSkip(fmt.Sprintf("Task '%s' is ejected (owned by an included taskfile), skipping", rt.name))
			skipped = append(skipped, rt.name)
			continue
		}
		taskNode, err := buildTaskNode(rt.yaml)
		if err != nil {
			PrintWarn(fmt.Sprintf("Failed to build node for task '%s': %v", rt.name, err))
			continue
		}

		keyNode := &yaml.Node{Kind: yaml.ScalarNode, Value: rt.name}
		comment := ""
		if rt.section != "" && !sectionAlreadyPresent(tasksNode, rt.section) {
			comment = rt.section
		}
		comment = appendComment(comment, addedTaskComment)
		keyNode.HeadComment = comment

		tasksNode.Content = append(tasksNode.Content, keyNode, taskNode)
		added = append(added, rt.name)
	}
	return added, skipped
}

// injectMergeSummary adds a summary comment on the first newly-added key node
// so users can see at a glance what changed. Skipped when a summary already
// exists (idempotency on repeated runs).
func injectMergeSummary(tasksNode *yaml.Node, added, skipped []string) {
	if hasMergeSummary(tasksNode) {
		return
	}
	first := findFirstAddedKeyNode(tasksNode, added)
	if first == nil {
		return
	}
	summary := buildMergeSummary(added, skipped)
	first.HeadComment = summary + "\n" + first.HeadComment
}

// encodeTaskfileBytes marshals the document node to bytes with 2-space
// indentation, writing nothing.
func encodeTaskfileBytes(doc *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("marshaling updated taskfile: %w", err)
	}
	_ = enc.Close()
	return buf.Bytes(), nil
}

// ---------- required task definitions ----------

type requiredTask struct {
	name    string
	yaml    string
	section string // section divider to emit before this task (empty = none)
}

func (g *TaskfileGenerator) requiredTasks() []requiredTask {
	var tasks []requiredTask

	hasProjects := len(g.ctx.Projects) > 0

	// default + build tasks are only useful when projects exist.
	if hasProjects {
		tasks = append(tasks, requiredTask{name: "default", yaml: g.defaultTaskYAML()})

		// Per-project build tasks
		firstBuild := true
		for _, project := range g.ctx.Projects {
			rt := requiredTask{
				name: "build-" + project,
				yaml: g.projectBuildTaskYAML(project),
			}
			if firstBuild {
				rt.section = sectionBuild
				firstBuild = false
			}
			tasks = append(tasks, rt)
		}

		// Aggregate build-projects task
		tasks = append(tasks, requiredTask{
			name: "build-projects",
			yaml: g.buildProjectsTaskYAML(),
		})
	}

	// Install charts task (only if charts exist)
	if len(g.ctx.Charts) > 0 {
		tasks = append(tasks, requiredTask{name: "install-charts", yaml: g.installChartsTaskYAML(), section: sectionCharts})
		tasks = append(tasks, requiredTask{name: "test-charts", yaml: g.testChartsTaskYAML()})
	}

	// Per-container stage-artifacts tasks + parent fan-out.
	// Two sources of staging needs:
	// 1. ArtifactMapping: container depends on project build outputs (from depends-on label)
	// 2. Dockerfile analysis: COPY/ADD references files outside the build context
	stagingContainers := g.detectStagingNeeds()
	if len(stagingContainers) > 0 {
		containers := make([]string, 0, len(stagingContainers))
		for c := range stagingContainers {
			containers = append(containers, c)
		}
		sort.Strings(containers)

		firstStage := true
		for _, container := range containers {
			rt := requiredTask{
				name: StageArtifactsTaskName(container),
				yaml: stagingContainers[container],
			}
			if firstStage {
				rt.section = sectionStage
				firstStage = false
			}
			tasks = append(tasks, rt)
		}
		tasks = append(tasks, requiredTask{
			name: "stage-artifacts",
			yaml: g.stageArtifactsParentTaskYAMLFrom(containers),
		})
	} else if len(g.ctx.Containers) > 0 {
		// Containers exist but no staging needs were detected (no artifact
		// mapping and no external COPY/ADD sources).  Generate a simple
		// no-op stage-artifacts task so `gol build images` works.
		tasks = append(tasks, requiredTask{
			name:    "stage-artifacts",
			yaml:    stageArtifactsNoopYAML,
			section: sectionStage,
		})
	}

	// Utility tasks — only needed when projects exist.
	if hasProjects {
		tasks = append(tasks,
			requiredTask{name: "clean-project", yaml: cleanProjectTaskYAML, section: sectionUtility},
			requiredTask{name: "clean-projects", yaml: cleanProjectsTaskYAML},
		)
	}

	return tasks
}

// defaultTaskYAML returns the YAML for the default task. It always
// delegates to build-projects so that `gol deploy` works out of
// the box — the build-projects task itself is a no-op when no
// projects are detected.
func (g *TaskfileGenerator) defaultTaskYAML() string {
	return "cmds:\n  - task: build-projects"
}

func (g *TaskfileGenerator) buildProjectsTaskYAML() string {
	if len(g.ctx.Projects) == 0 {
		return "desc: Build all projects\ncmds:\n  - cmd: 'echo \"No projects detected — nothing to build. Run gol generate to configure projects.\"'"
	}
	// Use deps so the per-project builds run in parallel. Each build-<project>
	// task cleans its own artifacts via its clean-project dependency, so no
	// aggregate clean-projects step is needed here.
	deps := "\ndeps:"
	for _, project := range g.ctx.Projects {
		deps += fmt.Sprintf("\n  - build-%s", project)
	}

	return fmt.Sprintf("desc: Build all projects%s", deps)
}

// stageArtifactsContainerTaskYAML returns the YAML for a single
// stage-artifacts-<container> task that stages all of that container's
// project dependencies.
func stageArtifactsContainerTaskYAML(imagesDir, container string, projects []string) string {
	cmds := fmt.Sprintf("# TODO(golem): Update the copy commands below to match your actual build output paths.\ndesc: \"Stage artifacts for %s container\"\ncmds:\n  - cmd: |", container)
	cmds += "\n      echo \"TODO: Update this task with the artifacts needed for your container build\""
	for _, project := range projects {
		cmds += fmt.Sprintf("\n      mkdir -p %s/%s/artifacts/%s", imagesDir, container, project)
		cmds += fmt.Sprintf("\n      cp -r artifacts/projects/%s/* %s/%s/artifacts/%s/", project, imagesDir, container, project)
	}
	return cmds
}

// stageArtifactsNoopYAML is used when containers exist but no staging needs
// are detected.  It creates a simple no-op stage-artifacts task so that
// `gol build images` works out of the box.
const stageArtifactsNoopYAML = "desc: Stage artifacts into container build contexts"

// stageArtifactsParentTaskYAMLFrom returns the YAML for the fan-out
// stage-artifacts task from an explicit list of container names.
func (g *TaskfileGenerator) stageArtifactsParentTaskYAMLFrom(containers []string) string {
	deps := "desc: Stage artifacts into container build contexts\ndeps:"
	for _, container := range containers {
		deps += yamlTaskListItem + StageArtifactsTaskName(container)
	}
	return deps
}

// detectStagingNeeds merges two sources of staging information:
//  1. ArtifactMapping (project → container build output dependencies)
//  2. Cached Dockerfile COPY/ADD analysis (files outside the build context,
//     detected before any Dockerfile rewrites)
//
// Returns a map of container name → task YAML string for each container
// that needs a stage-artifacts task.
func (g *TaskfileGenerator) detectStagingNeeds() map[string]string {
	result := make(map[string]string)

	// Source 1: project artifact mapping (existing behaviour)
	if g.ctx.Mapping.HasArtifacts() {
		for container, projects := range g.ctx.Mapping {
			result[container] = stageArtifactsContainerTaskYAML(g.ctx.dirs().Images, container, projects)
		}
	}

	// Source 2: cached Dockerfile COPY/ADD analysis — uses pre-rewrite data
	for _, container := range g.ctx.Containers {
		if _, already := result[container]; already {
			continue // already covered by artifact mapping
		}
		external, ok := g.cachedExternal[container]
		if !ok || len(external) == 0 {
			continue
		}
		taskYAML := externalSourcesStageTaskYAML(g.ctx.dirs().Images, container, external)
		if taskYAML == "" {
			continue // only path rewrites needed, no staging
		}
		result[container] = taskYAML
	}

	return result
}

// externalSourcesStageTaskYAML generates a stage-artifacts task for a
// container whose Dockerfile references files outside its build context.
// The task copies each external source into the container build context.
// Sources where NeedsStaging is false are skipped (only a Dockerfile
// rewrite is required for those).
func externalSourcesStageTaskYAML(imagesDir, container string, external []builder.ExternalCopySource) string {
	cmds := fmt.Sprintf("desc: \"Stage external files into %s build context\"\ncmds:\n  - cmd: |", container)
	seen := make(map[string]bool)
	hasCmds := false
	for _, ext := range external {
		if !ext.NeedsStaging || seen[ext.RepoPath] {
			continue
		}
		seen[ext.RepoPath] = true
		hasCmds = true
		cmds += fmt.Sprintf("\n      cp -r %s %s/%s/%s", ext.RepoPath, imagesDir, container, ext.StagedPath)
	}
	if !hasCmds {
		return ""
	}
	return cmds
}

// RewriteDockerfileCopyPaths updates COPY/ADD instructions in a Dockerfile
// to reference collocated staged paths instead of their original external
// paths. Only instructions whose source is in the external set are rewritten.
func RewriteDockerfileCopyPaths(dockerfilePath string, external []builder.ExternalCopySource) error {
	if len(external) == 0 {
		return nil
	}

	data, err := os.ReadFile(dockerfilePath)
	if err != nil {
		return fmt.Errorf("reading Dockerfile %s: %w", dockerfilePath, err)
	}

	// Build a map from original source path to staged path.
	rewrites := make(map[string]string)
	for _, ext := range external {
		rewrites[ext.Src] = ext.StagedPath
	}

	lines := strings.Split(string(data), "\n")
	changed := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		upper := strings.ToUpper(trimmed)
		if !strings.HasPrefix(upper, "COPY ") && !strings.HasPrefix(upper, "ADD ") {
			continue
		}
		// Skip multi-stage COPY --from=
		if strings.Contains(strings.ToLower(trimmed), "--from=") {
			continue
		}
		newLine := line
		for oldSrc, newSrc := range rewrites {
			// Replace the source path in the instruction. Use word-boundary-aware
			// replacement to avoid partial matches.
			if strings.Contains(newLine, oldSrc) {
				newLine = strings.Replace(newLine, oldSrc, newSrc, 1)
			}
		}
		if newLine != line {
			lines[i] = newLine
			changed = true
		}
	}

	if !changed {
		return nil
	}

	return os.WriteFile(dockerfilePath, []byte(strings.Join(lines, "\n")), 0644)
}

// ---------- YAML node helpers ----------

// findMappingValue finds the value node for a given key in a mapping node.
func findMappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// collectMappingKeys returns a set of all keys in a mapping node.
func collectMappingKeys(mapping *yaml.Node) map[string]bool {
	keys := make(map[string]bool)
	if mapping.Kind != yaml.MappingNode {
		return keys
	}
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		keys[mapping.Content[i].Value] = true
	}
	return keys
}

// removeMappingKey removes a key-value pair from a YAML mapping node.
// Returns true if the key was found and removed.
func removeMappingKey(mapping *yaml.Node, key string) bool {
	if mapping.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content = append(mapping.Content[:i], mapping.Content[i+2:]...)
			return true
		}
	}
	return false
}

// removeResetPermissionsTask removes the resetPermissions task entirely from
// a tasks mapping node. Older taskfiles may still contain this task; removing
// it on merge keeps the generated taskfile clean. Returns true if removed.
func removeResetPermissionsTask(tasksNode *yaml.Node) bool {
	return removeMappingKey(tasksNode, "resetPermissions")
}

// normalizeBlockScalars recursively walks the YAML node tree and ensures
// any scalar whose value contains newlines uses literal block style (|).
// This prevents the encoder from collapsing multiline strings into quoted
// scalars with escaped \n characters during a round-trip.
//
// The yaml.v3 encoder refuses to emit literal blocks when any line has
// trailing whitespace, so we also strip trailing spaces/tabs from each line.
func normalizeBlockScalars(node *yaml.Node) {
	if node == nil {
		return
	}
	switch node.Kind {
	case yaml.ScalarNode:
		if strings.Contains(node.Value, "\n") {
			node.Value = trimTrailingLineWhitespace(node.Value)
			node.Style = yaml.LiteralStyle
		}
	case yaml.DocumentNode, yaml.MappingNode, yaml.SequenceNode:
		for _, child := range node.Content {
			normalizeBlockScalars(child)
		}
	case yaml.AliasNode:
		// Aliases reference another node; nothing to normalise.
	}
}

// trimTrailingLineWhitespace removes trailing spaces and tabs from every line
// in s while preserving the final trailing newline (if any).
func trimTrailingLineWhitespace(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return strings.Join(lines, "\n")
}

// ---------- vars merging ----------

// standardVarsYAML is the set of variables every taskfile should declare.
const standardVarsYAML = `
# Required by golem for versioning.
SEMVER:
  sh: gol repo-version

# Required by golem for build control (drop-in CLI args).
SKIP_VALIDATION_ARG: '{{.SKIP_VALIDATION_ARG | default ""}}'
VERBOSE_ARG: '{{.VERBOSE_ARG | default ""}}'
`

// chartVarsYAML declares top-level variables needed by chart install/test
// tasks. Values follow the drop-in pattern: each variable holds a
// fully-formed CLI flag string (e.g. "--cluster dev") or an empty string.
const chartVarsYAML = `
# Required by golem for chart deployment (drop-in CLI args).
CLUSTER_ARG: '{{.CLUSTER_ARG | default ""}}'
KUBE_CONTEXT_ARG: '{{.KUBE_CONTEXT_ARG | default ""}}'
HELM_TIMEOUT_ARG: '{{.HELM_TIMEOUT_ARG | default "--timeout 5m"}}'
PROFILE_ARG: '{{.PROFILE_ARG | default ""}}'
NAMESPACE_ARG: '{{.NAMESPACE_ARG | default ""}}'
`

// mergeVars ensures the root mapping has a "vars:" key and that all
// standard variables are present. Missing vars are appended. It returns how
// many it added.
func (g *TaskfileGenerator) mergeVars(root *yaml.Node) int {
	varsNode := findMappingValue(root, "vars")
	if varsNode == nil {
		// Create vars mapping and insert right after version (index 0-1)
		varsKeyNode := &yaml.Node{Kind: yaml.ScalarNode, Value: "vars"}
		varsValNode := &yaml.Node{Kind: yaml.MappingNode, Tag: yamlMapTag}

		// Insert after the second element (version value) if possible
		if len(root.Content) >= 2 {
			newContent := make([]*yaml.Node, 0, len(root.Content)+2)
			newContent = append(newContent, root.Content[0], root.Content[1])
			newContent = append(newContent, varsKeyNode, varsValNode)
			newContent = append(newContent, root.Content[2:]...)
			root.Content = newContent
		} else {
			root.Content = append(root.Content, varsKeyNode, varsValNode)
		}
		varsNode = varsValNode
	}
	return appendMissingVars(varsNode, standardVarsYAML, "standard")
}

// mergeChartVars adds chart-deployment variables to the top-level vars
// mapping when the repo has charts. Uses the same idempotent merge logic
// as mergeVars, and likewise returns how many it added.
func (g *TaskfileGenerator) mergeChartVars(root *yaml.Node) int {
	if len(g.ctx.Charts) == 0 {
		return 0
	}

	varsNode := findMappingValue(root, "vars")
	if varsNode == nil {
		return 0 // mergeVars should have created it already
	}
	return appendMissingVars(varsNode, chartVarsYAML, "chart")
}

// appendMissingVars appends to varsNode every variable declared in varsYAML
// that it does not already define, and returns how many it appended. label
// names the set in the warning printed if varsYAML cannot be parsed.
func appendMissingVars(varsNode *yaml.Node, varsYAML, label string) int {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(varsYAML), &doc); err != nil {
		PrintWarn(fmt.Sprintf("Failed to parse %s vars: %v", label, err))
		return 0
	}
	mapping := doc.Content[0]

	existing := collectMappingKeys(varsNode)
	added := 0
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		keyNode := mapping.Content[i]
		if existing[keyNode.Value] {
			continue
		}
		if keyNode.HeadComment == "" {
			keyNode.HeadComment = "Required by golem."
		}
		varsNode.Content = append(varsNode.Content, keyNode, mapping.Content[i+1])
		added++
	}
	return added
}

// ensureBlankLineBetweenMappingEntries adds a blank line before every key node
// in a mapping (except the first) by prepending "\n" to HeadComment. This
// causes the yaml.v3 encoder to emit an empty line between entries. Nodes
// whose HeadComment already starts with "\n" are left untouched to avoid
// duplicating blank lines on repeated merges.
func ensureBlankLineBetweenMappingEntries(mapping *yaml.Node) {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return
	}
	// Mapping Content is [key0, val0, key1, val1, …]
	for i := 2; i < len(mapping.Content); i += 2 {
		keyNode := mapping.Content[i]
		if strings.HasPrefix(keyNode.HeadComment, "\n") {
			continue // already has a blank-line prefix
		}
		if keyNode.HeadComment == "" {
			keyNode.HeadComment = "\n"
		} else {
			keyNode.HeadComment = "\n" + keyNode.HeadComment
		}
	}
}

// buildTaskNode parses a YAML string into a yaml.Node suitable for insertion
// as a mapping value.
func buildTaskNode(yamlStr string) (*yaml.Node, error) {
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(yamlStr), &node); err != nil {
		return nil, err
	}
	if node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		return node.Content[0], nil
	}
	return &node, nil
}

// ---------- YAML snippets for individual tasks ----------

// Note: the default task YAML is now generated dynamically by
// defaultTaskYAML() so it can point directly at build-projects when
// projects are present.

// ── Section divider constants ──────────────────────────────────────────

const (
	sectionBuild   = "─── Build Tasks ────────────────────────────────────────────"
	sectionStage   = "─── Stage Tasks ────────────────────────────────────────────"
	sectionUtility = "─── Utility Tasks ──────────────────────────────────────────"
	sectionCharts  = "─── Chart Tasks ────────────────────────────────────────────"
)

// projectBuildTaskYAML returns the YAML for a single build-<project> task.
// When the project's language is auto-detected it calls `gol build <lang>`
// directly; otherwise it falls back to a TODO placeholder the user must edit.
func (g *TaskfileGenerator) projectBuildTaskYAML(project string) string {
	projectDir := filepath.Join(g.ctx.Root, g.ctx.dirs().Projects, project)
	if lang, _ := builder.DetectProjectLanguage(projectDir); lang != builder.LanguageUnknown {
		return fmt.Sprintf(buildProjectGolemYAML, project, string(lang))
	}
	return fmt.Sprintf(buildProjectPlaceholderYAML, project, project)
}

// buildProjectGolemYAML builds a project by delegating to `gol build
// <lang> <project>`. %[1]s is the project name, %[2]s is the build language.
// The drop-in SKIP_VALIDATION_ARG / VERBOSE_ARG vars are forwarded so
// `gol build` honours them.
const buildProjectGolemYAML = `# Managed by golem — builds with ` + "`gol build %[2]s`" + `. Customize if needed.
desc: "Build %[1]s project"
cmds:
  - task: clean-project
    vars:
      PROJECT_NAME: %[1]s
  - cmd: gol build %[2]s %[1]s {{.SKIP_VALIDATION_ARG}} {{.VERBOSE_ARG}}`

const buildProjectPlaceholderYAML = `# TODO(golem): Replace the echo commands below with your actual build steps.
# Copy all required build outputs to artifacts/projects/%[2]s/
#
# For Go projects, use:
#   gol build go %[2]s {{.SKIP_VALIDATION_ARG}}
# For Python projects, use:
#   gol build python %[2]s {{.SKIP_VALIDATION_ARG}}
# For pnpm/Node projects, use:
#   gol build pnpm %[2]s {{.SKIP_VALIDATION_ARG}}
# When invoked with a positional project name (e.g. "gol build go %[2]s"), the coverage path prefix
# is auto-inferred from that name; you can also set it explicitly via --coverage-path-prefix.
desc: "Build %[1]s project"
cmds:
  - task: clean-project
    vars:
      PROJECT_NAME: %[2]s
  - cmd: |
      echo "TODO: implement build for %[2]s"
      echo "You must copy all required build outputs to artifacts/projects/%[2]s/"`

const cleanProjectTaskYAML = `# Managed by golem — safe to customize if needed.
desc: Clean artifacts for a specific project
requires:
  vars: [PROJECT_NAME]
cmds:
  - cmd: |
      rm -rf artifacts/projects/{{.PROJECT_NAME}}
      mkdir -p artifacts/projects/{{.PROJECT_NAME}}
    silent: true`

const cleanProjectsTaskYAML = `# Managed by golem — safe to customize if needed.
desc: Clean all project artifacts
cmds:
  - cmd: rm -rf artifacts/projects
    silent: true`

// yamlTaskListItem starts one item of a list nested under a task key (a
// `deps:` or `cmds:` entry) in the task YAML the generator assembles.
const yamlTaskListItem = "\n  - "

// installChartsCmdFormat is the per-chart command line the install-charts task
// runs. It is a single named constant because the generated task is the only
// route by which 'gol deploy charts' and the root 'gol deploy' reach
// per-chart override resolution: PROFILE_ARG carries --profile down to
// 'gol deploy chart', which is the one place chartprofile.Resolve is called.
// NAMESPACE_ARG does the same for --namespace and --create-namespace.
// Drop an argument here and the plural and root surfaces silently stop honouring
// that flag while still exiting 0.
const installChartsCmdFormat = "gol deploy chart %s {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.PROFILE_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}"

// testChartsCmdFormat is the per-chart command line the test-charts task runs.
// It carries no PROFILE_ARG: overrides apply when a chart is installed, and
// 'gol test chart' runs against what is already deployed. It does carry
// NAMESPACE_ARG, because a release installed into a namespace is only found by
// a test that looks there.
const testChartsCmdFormat = "gol test chart %s {{.CLUSTER_ARG}} {{.HELM_TIMEOUT_ARG}} {{.NAMESPACE_ARG}} {{.VERBOSE_ARG}}"

func (g *TaskfileGenerator) installChartsTaskYAML() string {
	charts := make([]string, len(g.ctx.Charts))
	copy(charts, g.ctx.Charts)
	sort.Strings(charts)

	yamlString := ""
	if len(charts) > 1 {
		yamlString += "# TODO: Please re-order the chart installs as applicable to your component.\n"
	}
	yamlString += "desc: Install Helm charts to the target cluster\ncmds:"
	for _, chart := range charts {
		yamlString += yamlTaskListItem + fmt.Sprintf(installChartsCmdFormat, chart)
	}
	return yamlString
}

func (g *TaskfileGenerator) testChartsTaskYAML() string {
	charts := make([]string, len(g.ctx.Charts))
	copy(charts, g.ctx.Charts)
	sort.Strings(charts)

	yamlString := ""
	if len(charts) > 1 {
		yamlString += "# TODO: Please re-order the chart tests as applicable to your component.\n"
	}
	yamlString += "desc: Run Helm tests for charts on the target cluster\ncmds:"
	for _, chart := range charts {
		yamlString += yamlTaskListItem + fmt.Sprintf(testChartsCmdFormat, chart)
	}
	return yamlString
}

// ---------- chart-overrides seeding ----------

// seedChartOverrides creates the chart-overrides/ root of a repo that has
// charts, and nothing beneath it. Every override file is scoped to a cluster
// (chart-overrides/<cluster>/<profile>/<chart>-overrides.yaml) and only the
// user knows their cluster names, so no per-cluster directory or file is
// seeded. Whatever the tree already holds is left untouched.
func (g *TaskfileGenerator) seedChartOverrides(root string) error {
	if len(g.ctx.Charts) == 0 {
		return nil
	}

	overridesDir := filepath.Join(root, chartprofile.RootDir)
	if err := os.MkdirAll(overridesDir, 0755); err != nil {
		return fmt.Errorf("creating chart-overrides directory: %w", err)
	}
	return nil
}

// ---------- merge-comment helpers ----------

// mergeSummaryPrefix is the sentinel that identifies an existing merge-summary
// comment block so we can detect (and skip) it on repeated runs.
//
// This constant has TWO jobs: it is the text emitted into taskfile.yml, and it
// is the anchor that finds the block again on a re-merge. Changing the emitted
// text without also recognising the old one would leave existing taskfiles with
// an anchor golem no longer knows, and the next `gol generate` would append a
// second summary block above the first.
const mergeSummaryPrefix = "─── Golem Generate Merge"

// mergeSummaryRule is the horizontal rule that pads the banner out to a fixed
// width in the emitted comment block.
const mergeSummaryRule = " ─────────────────────────────────"

// buildMergeSummary constructs a multi-line comment block summarising what
// the merge added and what it left untouched.
func buildMergeSummary(added, skipped []string) string {
	lines := []string{
		mergeSummaryPrefix + mergeSummaryRule,
		fmt.Sprintf("Added tasks:   %s", strings.Join(added, ", ")),
	}
	if len(skipped) > 0 {
		lines = append(lines, fmt.Sprintf("Kept as-is:    %s", strings.Join(skipped, ", ")))
	}
	lines = append(lines, "Review tasks marked with TODO(golem) comments below.")
	return strings.Join(lines, "\n")
}

// sectionAlreadyPresent returns true if any key node in the mapping already
// has a HeadComment that contains the given section text. This prevents
// duplicate section dividers on repeated merges.
func sectionAlreadyPresent(mapping *yaml.Node, section string) bool {
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		if strings.Contains(mapping.Content[i].HeadComment, section) {
			return true
		}
	}
	return false
}

// appendComment appends line to an existing comment string, joining with
// a newline when both are non-empty.
func appendComment(existing, line string) string {
	if existing == "" {
		return line
	}
	return existing + "\n" + line
}

// findFirstAddedKeyNode locates the first key node in a mapping whose
// Value is in the added set.
func findFirstAddedKeyNode(mapping *yaml.Node, added []string) *yaml.Node {
	set := make(map[string]bool, len(added))
	for _, name := range added {
		set[name] = true
	}
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		if set[mapping.Content[i].Value] {
			return mapping.Content[i]
		}
	}
	return nil
}

// hasMergeSummary returns true if any key node in the mapping already has
// the merge-summary comment block (to avoid duplication on re-runs).
//
// Both the current and the legacy prefix count. A taskfile generated before the
// rename carries the legacy spelling and can never be rewritten to the new
// one — the summary is a user-visible comment golem does not own — so reading
// only the current prefix would treat every pre-rename repository as having no
// summary and append a second one on the next generate.
func hasMergeSummary(mapping *yaml.Node) bool {
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		comment := mapping.Content[i].HeadComment
		if strings.Contains(comment, mergeSummaryPrefix) {
			return true
		}
	}
	return false
}
