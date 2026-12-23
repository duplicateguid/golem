// Package generators provides the init wizard's modular file generators.
// Each generator handles detection, user prompting, and file generation
// for a specific category (config, workflows, docs, taskfile, etc.).
package generators

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"

	"charm.land/huh/v2"

	"github.com/duplicateguid/golem/projects/golem/internal/layout"
)

// GolemKeepMarker is the machine-detectable prefix used to mark workflow
// files that golem should not overwrite on re-runs.
const GolemKeepMarker = "# golem:keep"

// GolemKeepLine is the full human-readable marker line written into workflow
// files. It is derived from GolemKeepMarker so the detectable prefix exists in
// exactly one place, and its suffix matches CISchemaMarkerLine's.
//
// The prose deliberately names no subcommand. A marker outlives the release
// that wrote it, so naming one bakes a command into files golem will never
// rewrite: the marker is skip-protected, so WriteFileSkipKept leaves an
// already-marked file alone and the text can never be corrected in place.
const GolemKeepLine = GolemKeepMarker + " \u2014 golem will not overwrite this file"

// ghWorkflowsDir is the relative path from the repo root to the GitHub workflows directory.
const ghWorkflowsDir = ".github/workflows"

// ghWorkflowsBackupDir is the relative path used when backing up workflows.
const ghWorkflowsBackupDir = ".github/workflows.old"

// ciWorkflowFile is the base name of the CI orchestrator workflow that Golem
// generates under ghWorkflowsDir. It doubles as the template name the CI
// renderers report in parse/execute errors.
const ciWorkflowFile = "ci.yaml"

// docsWorkflowFile is the base name of the GitHub Pages documentation workflow
// that Golem generates under ghWorkflowsDir. It doubles as the template name
// the documentation renderer reports in parse/execute errors.
const docsWorkflowFile = "documentation.yaml"

// gitignoreFile is the base name of the repo-root .gitignore that Golem merges
// its managed entries into.
const gitignoreFile = ".gitignore"

// taskfileFile is the base name of the repo-root Taskfile that Golem creates
// or merges its required tasks into.
const taskfileFile = "taskfile.yml"

// Generator is the interface every init-wizard category implements.
type Generator interface {
	// Name returns a human-readable label for this generator.
	Name() string
	// Description returns a short (1–2 sentence) explanation of what
	// this generator creates or modifies.
	Description() string
	// Requires returns the Names of generators that this generator depends on.
	// When the user selects this generator, its dependencies are auto-included.
	Requires() []string
	// Detect returns true when this generator is applicable to the repo at root.
	Detect(root string) bool
	// SetConfirmed pre-confirms the generator so that Prompt() skips its
	// top-level yes/skip question. This is used by the init wizard after
	// the user has already opted-in via the multi-select picker.
	SetConfirmed(bool)
	// Prompt shows interactive prompts and stores user choices.
	Prompt() error
	// Generate writes files into the repo rooted at root.
	Generate(root string) error
}

// Updater is implemented by generators whose behavior changes under
// `gol generate <sub> --update`. The non-interactive init flow and the
// interactive wizard never call SetUpdate, so init behavior is unaffected.
type Updater interface {
	// SetUpdate enables update mode (refresh managed files / run dependency
	// upgrades) for the generator.
	SetUpdate(bool)
}

// ArtifactMapping holds the many-to-many relationship between container
// directories and the project artifacts they require.
// Key: container directory name, Value: list of project directory names.
type ArtifactMapping map[string][]string

// HasArtifacts returns true if any container requires at least one project artifact.
func (am ArtifactMapping) HasArtifacts() bool {
	for _, projects := range am {
		if len(projects) > 0 {
			return true
		}
	}
	return false
}

// AllProjects returns a deduplicated, sorted list of all project names
// that appear as values in the mapping.
func (am ArtifactMapping) AllProjects() []string {
	seen := map[string]bool{}
	var out []string
	for _, projects := range am {
		for _, p := range projects {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

// ContainerLabels holds the static OCI-compliant labels to inject into a
// container's Dockerfile.  These are values that do NOT change per-build
// so they can safely live in the Dockerfile without busting the cache.
type ContainerLabels struct {
	// Title is the human-readable name (org.opencontainers.image.title).
	Title string
	// Description is a short summary (org.opencontainers.image.description).
	Description string
	// Vendor is the distributing entity (org.opencontainers.image.vendor).
	Vendor string
	// DependsOn is the comma-separated project list (golem.depends-on).
	DependsOn string
}

// InjectDependsOnLabels writes or updates the LABEL golem.depends-on
// directive in each container's Dockerfile based on the artifact mapping.
// Containers not present in the mapping get an empty label (no dependencies).
func InjectDependsOnLabels(root string, containers []string, mapping ArtifactMapping) error {
	for _, container := range containers {
		deps := mapping[container]
		labels := ContainerLabels{
			DependsOn: strings.Join(deps, ","),
		}
		if err := InjectDockerfileLabels(root, container, labels, false); err != nil {
			return err
		}
	}
	return nil
}

// InjectDockerfileLabels writes or updates static OCI labels in a container's
// Dockerfile.  When fullSet is true, all label keys are written (title,
// description, vendor, depends-on).  When false, only golem.depends-on is
// touched (backward-compatible behavior used by the artifact-mapping wizard step).
//
// Existing LABEL lines for the same key are updated in place.  New labels are
// inserted as a block before the legacy "ARG version / LABEL version" stanza,
// or appended at the end if that stanza is not present.
func InjectDockerfileLabels(root, container string, cl ContainerLabels, fullSet bool) error {
	dockerfilePath := filepath.Join(root, layout.For(root).Images, container, "Dockerfile")
	exists, err := PathExists(dockerfilePath)
	if err != nil || !exists {
		return err
	}

	data, err := os.ReadFile(dockerfilePath)
	if err != nil {
		return fmt.Errorf("reading Dockerfile %s: %w", dockerfilePath, err)
	}

	lines := strings.Split(string(data), "\n")
	desired := buildDesiredLabels(container, cl, fullSet)

	lines, updated := updateExistingLabels(lines, desired)
	newLines := collectNewLabels(desired, updated)

	if len(newLines) > 0 {
		lines = insertLabelBlock(lines, newLines)
	}

	content := strings.Join(lines, "\n")
	if err := os.WriteFile(dockerfilePath, []byte(content), 0644); err != nil {
		return fmt.Errorf("writing Dockerfile %s: %w", dockerfilePath, err)
	}
	PrintStatus(fmt.Sprintf("Updated %s with OCI labels", dockerfilePath))
	return nil
}

// labelEntry holds a key-value pair for a Dockerfile LABEL directive.
type labelEntry struct {
	key   string
	value string
}

// buildDesiredLabels assembles the list of labels to inject based on the
// provided ContainerLabels and whether a full set is requested.
func buildDesiredLabels(container string, cl ContainerLabels, fullSet bool) []labelEntry {
	var desired []labelEntry
	if fullSet {
		title := cl.Title
		if title == "" {
			title = container
		}
		desired = append(desired, labelEntry{"org.opencontainers.image.title", title})
		if cl.Description != "" {
			desired = append(desired, labelEntry{"org.opencontainers.image.description", cl.Description})
		}
		if cl.Vendor != "" {
			desired = append(desired, labelEntry{"org.opencontainers.image.vendor", cl.Vendor})
		}
	}
	desired = append(desired, labelEntry{"golem.depends-on", cl.DependsOn})
	return desired
}

// updateExistingLabels scans Dockerfile lines for existing LABEL directives
// that match the desired keys and updates them in place. It returns the
// modified lines and a set of keys that were updated.
func updateExistingLabels(lines []string, desired []labelEntry) ([]string, map[string]bool) {
	updated := map[string]bool{}
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		upper := strings.ToUpper(trimmed)
		for _, lbl := range desired {
			prefix := "LABEL " + strings.ToUpper(lbl.key) + "="
			if strings.HasPrefix(upper, prefix) {
				lines[i] = fmt.Sprintf("LABEL %s=\"%s\"", lbl.key, lbl.value)
				updated[lbl.key] = true
				break
			}
		}
	}
	return lines, updated
}

// collectNewLabels returns formatted LABEL lines for entries that were not
// already present (i.e. not in the updated set).
func collectNewLabels(desired []labelEntry, updated map[string]bool) []string {
	var newLines []string
	for _, lbl := range desired {
		if !updated[lbl.key] {
			newLines = append(newLines, fmt.Sprintf("LABEL %s=\"%s\"", lbl.key, lbl.value))
		}
	}
	return newLines
}

// walkBackOverPreamble steps idx backward over a preceding ARG line
// and/or comment line that mention "version".
func walkBackOverPreamble(lines []string, idx int) int {
	if idx > 0 {
		prev := strings.TrimSpace(lines[idx-1])
		if strings.HasPrefix(strings.ToUpper(prev), "ARG") && strings.Contains(strings.ToLower(prev), "version") {
			idx--
		}
	}
	if idx > 0 {
		prev := strings.TrimSpace(lines[idx-1])
		if strings.HasPrefix(prev, "#") && strings.Contains(strings.ToLower(prev), "version") {
			idx--
		}
	}
	return idx
}

// findLegacyVersionIndex searches for the legacy "ARG version / LABEL version"
// block and returns the insertion index (walking backward over preceding ARG
// and comment lines). Returns -1 if no such block exists.
func findLegacyVersionIndex(lines []string) int {
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToUpper(trimmed), "LABEL VERSION=") ||
			strings.HasPrefix(trimmed, "LABEL version=") {
			return walkBackOverPreamble(lines, i)
		}
	}
	return -1
}

// insertLabelBlock inserts the new label lines (with a comment header) either
// before the legacy version block or at the end of the file.
func insertLabelBlock(lines []string, newLines []string) []string {
	block := []string{"# OCI image labels — static metadata managed by golem."}
	block = append(block, newLines...)
	block = append(block, "")

	insertIdx := findLegacyVersionIndex(lines)
	if insertIdx >= 0 {
		merged := make([]string, 0, len(lines)+len(block))
		merged = append(merged, lines[:insertIdx]...)
		merged = append(merged, block...)
		merged = append(merged, lines[insertIdx:]...)
		return merged
	}

	lines = append(lines, "")
	lines = append(lines, block...)
	return lines
}

// WizardContext carries state between generators so that decisions made in
// one category (e.g. the docker artifact mapping) can influence another
// (e.g. the CI workflow wiring or taskfile generation).
type WizardContext struct {
	// Root is the absolute path to the repository root.
	Root string
	// Projects lists detected project directory names under projects/.
	Projects []string
	// Containers lists detected container directory names under images/.
	Containers []string
	// Charts lists detected chart directory names under helm-charts/.
	Charts []string
	// HasDocs is true when a docs/ directory exists at the repo root.
	HasDocs bool
	// GHWorkflows lists workflow filenames found in .github/workflows/.
	GHWorkflows []string
	// Mapping holds the container-to-projects artifact mapping chosen by the user.
	Mapping ArtifactMapping
	// Existing tracks which generator categories are already configured.
	// Key: generator Name(), Value: true if the main artifact(s) exist.
	Existing map[string]bool
	// Vendor is the distributing entity written to org.opencontainers.image.vendor.
	// Defaults to the owner of the git origin remote; the label is not written
	// when it is empty.
	Vendor string
	// MajorVersion is the major component of the Golem CLI version
	// (e.g. "1" from "1.8.0"), written into managed section begin markers.
	MajorVersion string
	// CLIVersion is the full Golem CLI version (e.g. "1.1.0"). It is recorded
	// in the content-hash stamp of a managed section so a later CLI can tell a
	// body an OLDER template wrote, which it may upgrade, from one a newer CLI
	// wrote, which it must not downgrade. Empty when unknown.
	CLIVersion string
}

// ParseMajorVersion extracts the major version component from a semver string.
// For example, "1.8.0" returns "1". If the version cannot be parsed
// (e.g. "dev"), it is returned as-is.
func ParseMajorVersion(version string) string {
	if major, _, ok := strings.Cut(version, "."); ok {
		return major
	}
	return version
}

// NewWizardContext scans the repo at root and populates detected directories
// and existing-artifact status.
func NewWizardContext(root string) *WizardContext {
	ctx := &WizardContext{
		Root:     root,
		Mapping:  make(ArtifactMapping),
		Existing: make(map[string]bool),
		Vendor:   ownerFromRemote(originRemoteURLFn(root)),
	}
	dirs := ctx.dirs()
	ctx.Projects = listSubdirs(filepath.Join(root, dirs.Projects))
	ctx.Containers = listContainerDirs(filepath.Join(root, dirs.Images))
	ctx.Charts = listSubdirs(filepath.Join(root, dirs.HelmCharts))
	ctx.HasDocs = DirExists(filepath.Join(root, "docs"))
	ctx.GHWorkflows = listWorkflowFiles(filepath.Join(root, ghWorkflowsDir))
	ctx.detectExisting(root)
	return ctx
}

// dirs returns the directories Projects, Containers and Charts are found in.
func (ctx *WizardContext) dirs() layout.Dirs { return layout.For(ctx.Root) }

// detectExisting populates ctx.Existing by checking for key files.
func (ctx *WizardContext) detectExisting(root string) {
	wfDir := filepath.Join(root, ghWorkflowsDir)

	ctx.Existing["Taskfile Generation"] = FileExists(filepath.Join(root, taskfileFile))
	ctx.Existing["SonarQube Properties"] = FileExists(filepath.Join(root, sonarPropertiesFile))
	ctx.Existing["CI Orchestrator"] = FileExists(filepath.Join(wfDir, ciWorkflowFile))
	ctx.Existing["Build Projects"] = FileExists(filepath.Join(wfDir, "build_projects.yaml")) ||
		ciWorkflowReferences(wfDir, "golem-build-projects.yaml")
	ctx.Existing["Build Containers"] = FileExists(filepath.Join(wfDir, "build_docker.yaml")) ||
		ciWorkflowReferences(wfDir, "golem-build-docker.yaml")
	ctx.Existing["Build Helm Charts"] = FileExists(filepath.Join(wfDir, "build_helm.yaml")) ||
		ciWorkflowReferences(wfDir, "golem-build-helm.yaml")
	ctx.Existing["GitHub Pages Workflow"] = FileExists(filepath.Join(wfDir, docsWorkflowFile))
	ctx.Existing["Documentation"] = DirExists(filepath.Join(root, "docs"))

	// .gitignore is "existing" if it already contains all required entries
	gitignorePath := filepath.Join(root, gitignoreFile)
	if FileExists(gitignorePath) {
		data, err := os.ReadFile(gitignorePath)
		if err == nil {
			content := string(data)
			allPresent := true
			for _, entry := range requiredGitignoreEntries {
				if !containsLine(content, entry) {
					allPresent = false
					break
				}
			}
			ctx.Existing[".gitignore Updates"] = allPresent
		}
	}
}

func ciWorkflowReferences(wfDir, reference string) bool {
	data, err := os.ReadFile(filepath.Join(wfDir, ciWorkflowFile))
	if err != nil {
		return false
	}
	return strings.Contains(string(data), reference)
}

// BackupWorkflows renames .github/workflows/ to .github/workflows.old/ when
// the directory exists and contains workflow files. This prevents conflicts
// between pre-existing workflows and the ones golem generates.
// It returns true if a backup was performed, false otherwise.
func BackupWorkflows(root string) (bool, error) {
	wfDir := filepath.Join(root, ghWorkflowsDir)
	backupDir := filepath.Join(root, ghWorkflowsBackupDir)

	// Nothing to back up if the workflows directory doesn't exist.
	if !DirExists(wfDir) {
		return false, nil
	}

	// Nothing to back up if there are no workflow files.
	files := listWorkflowFiles(wfDir)
	if len(files) == 0 {
		return false, nil
	}

	// If a previous backup already exists, don't overwrite it.
	if DirExists(backupDir) {
		return false, fmt.Errorf("backup directory %s already exists; please remove or rename it first", backupDir)
	}

	if err := os.Rename(wfDir, backupDir); err != nil {
		return false, fmt.Errorf("renaming %s to %s: %w", wfDir, backupDir, err)
	}

	return true, nil
}

// BackupUnmarkedWorkflows moves unmarked workflow files to .github/workflows.old/,
// preserving any file that carries the golem:keep marker. It returns the number
// of files backed up and an error if something went wrong.
func BackupUnmarkedWorkflows(root string) (int, error) {
	wfDir := filepath.Join(root, ghWorkflowsDir)
	backupDir := filepath.Join(root, ghWorkflowsBackupDir)

	if !DirExists(wfDir) {
		return 0, nil
	}

	files := listWorkflowFiles(wfDir)
	if len(files) == 0 {
		return 0, nil
	}

	var toBackup []string
	for _, name := range files {
		if !HasKeepMarker(filepath.Join(wfDir, name)) {
			toBackup = append(toBackup, name)
		}
	}

	if len(toBackup) == 0 {
		return 0, nil
	}

	if DirExists(backupDir) {
		return 0, fmt.Errorf("backup directory %s already exists; please remove or rename it first", backupDir)
	}
	if err := os.MkdirAll(backupDir, 0755); err != nil {
		return 0, fmt.Errorf("creating backup directory %s: %w", backupDir, err)
	}

	for _, name := range toBackup {
		src := filepath.Join(wfDir, name)
		dst := filepath.Join(backupDir, name)
		if err := os.Rename(src, dst); err != nil {
			return 0, fmt.Errorf("moving %s to %s: %w", src, dst, err)
		}
	}

	return len(toBackup), nil
}

// keepMarkerScanLines bounds how far into a file the keep marker may appear.
// HasKeepMarker and ExtractCISchema share it so the two agree by construction
// on where the marker may live, rather than by two copies of the number 5.
const keepMarkerScanLines = 5

// HasKeepMarker returns true if the file at path contains the golem:keep
// marker in one of its first keepMarkerScanLines lines.
//
// Detection matches GolemKeepMarker, never the human-readable prose that
// follows it. That is deliberate: it lets the prose be reworded without
// orphaning files already written, which is the only way the prose
// can ever be corrected at all, since a marked file is never rewritten.
func HasKeepMarker(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for i := 0; i < keepMarkerScanLines && scanner.Scan(); i++ {
		if strings.HasPrefix(strings.TrimSpace(scanner.Text()), GolemKeepMarker) {
			return true
		}
	}
	return false
}

// AddKeepMarker prepends the golem:keep marker line to a file if it doesn't
// already have one. Returns true if the marker was added.
func AddKeepMarker(path string) (bool, error) {
	if HasKeepMarker(path) {
		return false, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", path, err)
	}

	newContent := GolemKeepLine + "\n" + string(data)
	if err := os.WriteFile(path, []byte(newContent), 0644); err != nil {
		return false, fmt.Errorf("writing %s: %w", path, err)
	}
	return true, nil
}

// WorkflowEntry represents a workflow file and whether it has the keep marker.
type WorkflowEntry struct {
	Name      string
	HasMarker bool
}

// ListWorkflowEntries returns WorkflowEntry items for every .yml/.yaml file
// in .github/workflows/.
func ListWorkflowEntries(root string) []WorkflowEntry {
	wfDir := filepath.Join(root, ghWorkflowsDir)
	names := listWorkflowFiles(wfDir)
	entries := make([]WorkflowEntry, 0, len(names))
	for _, name := range names {
		entries = append(entries, WorkflowEntry{
			Name:      name,
			HasMarker: HasKeepMarker(filepath.Join(wfDir, name)),
		})
	}
	return entries
}

// WriteFileSkipKept is like WriteFileWithPrompt but additionally checks for
// the golem:keep marker. If the target file exists and has the marker, the
// write is silently skipped and a log message is emitted.
func WriteFileSkipKept(path, content string) error {
	exists, err := PathExists(path)
	if err != nil {
		return err
	}
	if exists && HasKeepMarker(path) {
		PrintSkip(fmt.Sprintf("Skipped %s (golem:keep)", filepath.Base(path)))
		return nil
	}
	return WriteFileWithPrompt(path, content)
}

// ---------- helpers ----------

// listWorkflowFiles returns the base names of .yml/.yaml files in dir.
func listWorkflowFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// listSubdirs returns the names of immediate subdirectories of dir.
func listSubdirs(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}

// listContainerDirs discovers container directories under dir.
// Immediate subdirectories are always included (flat layout).
// Additionally, any deeper nested directory that contains a Dockerfile
// is included using its path relative to dir with forward slashes,
// supporting nested container layouts (e.g. "base/secure/go").
func listContainerDirs(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	seen := make(map[string]bool)
	// Include all immediate subdirectories (flat layout, backward compat).
	for _, e := range entries {
		if e.IsDir() {
			seen[e.Name()] = true
		}
	}

	// Walk deeper to find nested directories containing a Dockerfile.
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "Dockerfile" {
			return nil
		}
		parent := filepath.Dir(path)
		if parent == dir {
			return nil
		}
		rel, relErr := filepath.Rel(dir, parent)
		if relErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if strings.Contains(relSlash, "/") {
			seen[relSlash] = true
		}
		return nil
	})

	if len(seen) == 0 {
		return nil
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// DirExists checks if a directory exists at the given path.
func DirExists(path string) bool {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false
	}
	return info.IsDir()
}

// PathExists stats path and distinguishes the three outcomes a bare bool
// cannot: the path exists (true, nil), it is definitely absent (false, nil), or
// its state could not be determined (false, error naming the path).
//
// Only ENOENT counts as absent. ENOTDIR, ELOOP, EACCES and every other stat
// failure are errors, because a caller that reads them as "absent" writes where
// it cannot, and a caller that reads them as "present" reports a file preserved
// that was never there. Callers that decide whether to skip, create or
// overwrite must use this, and fail on the error.
func PathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	default:
		// os.Stat's *PathError already names the path and the operation.
		return false, err
	}
}

// FileExists reports whether path was observed to exist. A path whose state
// cannot be determined reports false, not true: "not observed" is the only
// safe collapse for the informational callers this serves (wizard detection),
// since the write it leads to surfaces the underlying error.
//
// Anything that decides to skip, create or overwrite must use PathExists
// instead and fail on its error.
func FileExists(path string) bool {
	exists, err := PathExists(path)
	return exists && err == nil
}

// AutoOverwrite controls whether ConfirmOverwrite skips the interactive
// prompt and always returns true. This is set to true when running inside
// the fullscreen TUI, where the user has already confirmed via the wizard.
var AutoOverwrite bool

// ConfirmOverwrite asks the user whether to overwrite an existing file.
// Returns true if the file doesn't exist, AutoOverwrite is set, or the user confirms.
//
// A path whose state cannot be determined is treated as writable: nothing was
// observed to overwrite, and the write that follows fails with the real error
// rather than this prompt guessing.
func ConfirmOverwrite(path string) bool {
	if exists, err := PathExists(path); !exists || err != nil {
		return true
	}
	if AutoOverwrite {
		return true
	}
	var ok bool
	err := huh.NewConfirm().
		Title(fmt.Sprintf("Overwrite existing %s?", path)).
		Affirmative("Yes").
		Negative("No").
		Value(&ok).
		WithTheme(GolemTheme()).
		Run()
	if err != nil {
		return false
	}
	return ok
}

// WriteFileWithPrompt writes content to path, prompting for overwrite if it exists.
// It creates parent directories as needed.
func WriteFileWithPrompt(path, content string) error {
	if !ConfirmOverwrite(path) {
		PrintSkip(fmt.Sprintf("Skipped %s (user chose not to overwrite)", path))
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return fmt.Errorf("creating directory %s: %w", dir, err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	PrintStatus(fmt.Sprintf("Created %s", path))
	return nil
}

// RenderTemplate executes a text/template with the given data and returns the result.
func RenderTemplate(name, tmpl string, data any) (string, error) {
	t, err := template.New(name).
		Funcs(template.FuncMap{
			"join":     strings.Join,
			"contains": strings.Contains,
			"indent":   indentStr,
		}).
		Parse(tmpl)
	if err != nil {
		return "", fmt.Errorf("parsing template %s: %w", name, err)
	}
	var buf strings.Builder
	if err := t.Execute(&buf, data); err != nil {
		return "", fmt.Errorf("executing template %s: %w", name, err)
	}
	return buf.String(), nil
}

// indentStr indents every line of s by n spaces.
func indentStr(n int, s string) string {
	pad := strings.Repeat(" ", n)
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if line != "" {
			lines[i] = pad + line
		}
	}
	return strings.Join(lines, "\n")
}
