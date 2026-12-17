// Package generators — name_migration.go implements the migration `gol update
// workspace` runs over a repository generated under the tool's previous name
// (PreviousName). It rewrites the contract strings golem reads (section and
// keep markers, Dockerfile labels, override taskfile names) and the commands
// golem generated, in the files the tool generated or marked. Outside those
// files it only follows a renamed override taskfile in another taskfile's
// includes. It also moves the CI of the workflows generated under either name
// from the old shared repositories to Golem's (name_migration_ci.go). What it
// cannot safely change it reports.
//
// Like the CI migration (ci_migration.go), detection performs no writes:
// DetectNameMigration returns the whole plan and Apply carries it out. The
// migration is idempotent, and it never overwrites an existing override
// taskfile.
package generators

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// NameMigrationFile is one file the name migration changes.
type NameMigrationFile struct {
	// Path is the repo-relative, slash-separated path of the file.
	Path string
	// RenamedTo is the repo-relative path the file moves to, empty when it
	// keeps its name.
	RenamedTo string
	// content is the rewritten file, nil when only the name changes.
	content []byte
	// missing names what the moved workflow lacks.
	missing []string
	// unmoved is what the CI move left to the user.
	unmoved *NameMigrationUnmoved
}

// NameMigrationKept is an override taskfile left under its previous name.
type NameMigrationKept struct {
	// Path is the override taskfile that was not renamed.
	Path string
	// Reason says why, and what to do about it.
	Reason string
}

// NameMigrationManual is a line still using the previous name that the user has
// to change. It carries no line number: the rest of `update workspace` may
// still edit the file.
type NameMigrationManual struct {
	// Path is the repo-relative path of the file, after any rename.
	Path string
	// Text is the line without its indentation.
	Text string
}

// NameMigrationIncomplete is a workflow moved to the current reusable workflow
// without something that one needs.
type NameMigrationIncomplete struct {
	// Path is the repo-relative path of the workflow.
	Path string
	// Missing names what to add.
	Missing []string
}

// NameMigration is what the name migration changes in one repository, and what
// it leaves to the user.
type NameMigration struct {
	// Files lists every file changed, in path order.
	Files []NameMigrationFile
	// Kept lists the override taskfiles that stay under their previous name.
	Kept []NameMigrationKept
	// Manual lists the lines to change by hand.
	Manual []NameMigrationManual
	// Incomplete lists the moved workflows that need an addition by hand.
	Incomplete []NameMigrationIncomplete
	// Unmoved lists the workflows whose CI the user has to change or check.
	Unmoved []NameMigrationUnmoved
}

// Empty reports whether there is nothing to change or to tell the user.
func (m NameMigration) Empty() bool {
	return len(m.Files) == 0 && len(m.Kept) == 0 && len(m.Manual) == 0 && len(m.Incomplete) == 0 &&
		len(m.Unmoved) == 0
}

// migrationMaxFileSize bounds the files the migration reads; everything golem
// generates is far smaller.
const migrationMaxFileSize = 1 << 20

// migrationTempPattern names the file a rewrite is staged in; it has no
// extension the migration reads.
const migrationTempPattern = ".golem-migrate-*"

// migrationSkippedDirs are directories holding no file the tool generated:
// version control, dependencies, build output and test fixtures.
var migrationSkippedDirs = []string{
	".git", ".pnpm-store", ".venv", "__pycache__", "artifacts", "dist",
	"node_modules", "target", "testdata", "vendor",
}

// migrationExtensions are the file types golem generates or marks.
var migrationExtensions = []string{".html", ".md", ".properties", ".toml", ".yaml", ".yml"}

// Seams for failing the writes in tests.
var (
	nameMigrationRenameFn     = os.Rename
	nameMigrationCreateTempFn = os.CreateTemp
)

// nameMigrationRenderThinFn is the seam for failing the render the CI move
// compares old workflows with.
var nameMigrationRenderThinFn = RenderThinCIWorkflowFor

// nameRewriter holds what rewriting one repository's files needs.
type nameRewriter struct {
	root      string
	major     string
	overrides overridePlan
	// thin is the current thin CI workflow of the repository.
	thin string
}

// newNameRewriter builds the rewriter for the repository at root and a CLI of
// the given version.
func newNameRewriter(root, version string) (*nameRewriter, error) {
	overrides, err := planOverrides(root)
	if err != nil {
		return nil, err
	}
	thin, err := nameMigrationRenderThinFn(root)
	if err != nil {
		return nil, err
	}
	return &nameRewriter{root: root, major: ParseMajorVersion(version), overrides: overrides, thin: thin}, nil
}

// plan returns the change the migration makes to the file at rel, whether it
// makes one, and the lines it leaves to the user.
func (r *nameRewriter) plan(rel string) (NameMigrationFile, bool, []NameMigrationManual, error) {
	file := NameMigrationFile{Path: rel, RenamedTo: r.overrides.renames[rel]}
	path := filepath.Join(r.root, filepath.FromSlash(rel))
	info, err := os.Stat(path)
	if err != nil {
		return file, false, nil, err
	}
	if info.Size() > migrationMaxFileSize {
		return file, false, nil, nil
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return file, false, nil, err
	}
	owned := file.RenamedTo != "" || generatedUnderPreviousName(rel, content)
	var updated string
	if owned {
		updated = r.rewrite(rel, string(content))
	} else {
		updated = r.rewriteIncludes(rel, string(content))
	}
	if isGeneratedWorkflow(rel, content) {
		move := r.moveCI(rel, updated)
		updated, file.missing, file.unmoved = move.content, move.missing, move.unmoved
	}
	if updated != string(content) {
		file.content = []byte(updated)
	}
	var manual []NameMigrationManual
	if owned || mayRunTheTool(rel, content) {
		manual = r.leftovers(rel, cmp.Or(file.RenamedTo, rel), updated)
	}
	return file, file.content != nil || file.RenamedTo != "", manual, nil
}

// isGeneratedWorkflow reports whether the file at rel is a workflow the tool
// marked as generated, under either name.
func isGeneratedWorkflow(rel string, content []byte) bool {
	return strings.HasPrefix(rel, workflowsDir) &&
		(hasMarkerOf(PreviousName, rel, content) || hasMarkerOf(productName, rel, content))
}

// add records what planning one file found.
func (m *NameMigration) add(file NameMigrationFile, changed bool, manual []NameMigrationManual) {
	if changed {
		m.Files = append(m.Files, file)
	}
	m.Manual = append(m.Manual, manual...)
	if len(file.missing) > 0 {
		m.Incomplete = append(m.Incomplete, NameMigrationIncomplete{Path: file.Path, Missing: file.missing})
	}
	if file.unmoved != nil {
		m.Unmoved = append(m.Unmoved, *file.unmoved)
	}
}

// partlyApplied returns what is true of a migration that stopped after changing
// applied: nothing is claimed of a workflow it did not reach, while one that
// could not be moved still calls what it called.
func (m NameMigration) partlyApplied(applied []NameMigrationFile) NameMigration {
	unwritten := func(path string) bool {
		return !slices.ContainsFunc(applied, func(f NameMigrationFile) bool { return f.Path == path })
	}
	m.Files = applied
	m.Incomplete = slices.DeleteFunc(slices.Clone(m.Incomplete), func(w NameMigrationIncomplete) bool {
		return unwritten(w.Path)
	})
	m.Unmoved = slices.DeleteFunc(slices.Clone(m.Unmoved), func(w NameMigrationUnmoved) bool {
		return w.Moved && unwritten(w.Path)
	})
	return m
}

// DetectNameMigration reports what migrating the repository at root from the
// previous name would change, without writing anything. version is the running
// CLI version, which the rewritten section markers carry.
func DetectNameMigration(root, version string) (NameMigration, error) {
	var plan NameMigration
	rewriter, err := newNameRewriter(root, version)
	if err != nil {
		return plan, err
	}
	candidates, err := migrationCandidates(root)
	if err != nil {
		return plan, err
	}
	for _, rel := range candidates {
		file, changed, manual, err := rewriter.plan(rel)
		if err != nil {
			return NameMigration{}, err
		}
		plan.add(file, changed, manual)
	}
	plan.Kept = rewriter.overrides.kept
	return plan, nil
}

// Apply carries the migration out under root and returns the files it changed,
// which on error are those changed before the failure. Every rewrite is staged
// beside its file before anything changes, so a failure to stage one leaves the
// repository as it was. Renamed files are then committed first, so no include is
// rewritten to a name that does not exist. A failure after one rename can leave
// an include naming that file's previous name; running again finishes the
// migration, which the error says.
func (m NameMigration) Apply(root string) ([]NameMigrationFile, error) {
	ordered := slices.Clone(m.Files)
	slices.SortStableFunc(ordered, func(a, b NameMigrationFile) int {
		return cmp.Compare(renameRank(a), renameRank(b))
	})
	staged, err := stageAll(root, ordered)
	if err != nil {
		return nil, err
	}
	var applied []NameMigrationFile
	var failed error
	for i, file := range ordered {
		done, changed, err := file.commit(root, staged[i])
		if changed {
			applied = append(applied, done)
		}
		if err != nil {
			failed = fmt.Errorf(migratingFormat, file.Path, err)
			if len(applied) > 0 {
				failed = fmt.Errorf("%w; %s", failed, rerunToFinish)
			}
			failed = errors.Join(failed, discardStaged(staged[i+1:]))
			break
		}
	}
	slices.SortFunc(applied, func(a, b NameMigrationFile) int { return strings.Compare(a.Path, b.Path) })
	return applied, failed
}

// migratingFormat wraps the error the migration of one file failed with.
const migratingFormat = "migrating %s: %w"

// rerunToFinish follows the error of a migration that stopped part-way.
const rerunToFinish = "the migration is partly applied: run `gol update workspace` again to finish it"

// renameRank orders the files that are renamed before the rest.
func renameRank(f NameMigrationFile) int {
	if f.RenamedTo != "" {
		return 0
	}
	return 1
}

// stageAll refuses a rename onto an existing file and writes every rewrite of
// files to a staged file beside it. It returns the staged paths, empty for a
// file that is only renamed. On error it removes what it staged.
func stageAll(root string, files []NameMigrationFile) ([]string, error) {
	for _, f := range files {
		if f.RenamedTo == "" {
			continue
		}
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(f.RenamedTo))); !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf(migratingFormat, f.Path, fmt.Errorf("%s already exists", f.RenamedTo))
		}
	}
	staged := make([]string, len(files))
	for i, f := range files {
		if f.content == nil {
			continue
		}
		name, err := stageFile(filepath.Join(root, filepath.FromSlash(f.Path)), f.content)
		if err != nil {
			return nil, errors.Join(fmt.Errorf(migratingFormat, f.Path, err), discardStaged(staged[:i]))
		}
		staged[i] = name
	}
	return staged, nil
}

// discardStaged removes the staged files named in staged.
func discardStaged(staged []string) error {
	var errs []error
	for _, name := range staged {
		if name != "" {
			errs = append(errs, os.Remove(name))
		}
	}
	return errors.Join(errs...)
}

// stageFile writes content, with the mode of the file at path, to a new file
// beside it and returns its name. An interrupted write cannot truncate the file.
func stageFile(path string, content []byte) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	staged, err := nameMigrationCreateTempFn(filepath.Dir(path), migrationTempPattern)
	if err != nil {
		return "", err
	}
	if err := writeStaged(staged, content, info.Mode().Perm()); err != nil {
		return "", errors.Join(err, os.Remove(staged.Name()))
	}
	return staged.Name(), nil
}

// commit moves the staged rewrite, if any, over the file and then renames it.
// It returns the change it made and whether it made one, which after a failed
// rename is the rewrite alone.
func (f NameMigrationFile) commit(root, staged string) (NameMigrationFile, bool, error) {
	path := filepath.Join(root, filepath.FromSlash(f.Path))
	if staged != "" {
		if err := nameMigrationRenameFn(staged, path); err != nil {
			return f, false, errors.Join(err, os.Remove(staged))
		}
	}
	if f.RenamedTo == "" {
		return f, true, nil
	}
	if err := nameMigrationRenameFn(path, filepath.Join(root, filepath.FromSlash(f.RenamedTo))); err != nil {
		f.RenamedTo = ""
		return f, staged != "", err
	}
	return f, true, nil
}

// writeStaged writes content to f with the given mode, flushes and closes it.
func writeStaged(f *os.File, content []byte, mode fs.FileMode) error {
	_, err := f.Write(content)
	return errors.Join(err, f.Chmod(mode), f.Sync(), f.Close())
}

// migrationCandidates lists, in path order, the repo-relative paths of the
// regular files under root the migration reads. It stays out of nested
// repositories and unreadable directories, and never follows a symlink.
func migrationCandidates(root string) ([]string, error) {
	var candidates []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return skipUnreadable(d, err)
		}
		if d.IsDir() {
			if path != root && skipMigrationDir(path, d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !isMigrationCandidate(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		candidates = append(candidates, filepath.ToSlash(rel))
		return nil
	})
	return candidates, err
}

// skipUnreadable passes over a directory the user may not read, such as build
// output a container left behind, and fails on every other walk error.
func skipUnreadable(d fs.DirEntry, err error) error {
	if d != nil && d.IsDir() && errors.Is(err, fs.ErrPermission) {
		return fs.SkipDir
	}
	return err
}

// skipMigrationDir reports whether the directory at path, named name, is left
// out of the migration.
func skipMigrationDir(path, name string) bool {
	return slices.Contains(migrationSkippedDirs, name) || FileExists(filepath.Join(path, ".git"))
}

// isMigrationCandidate reports whether a file named name is of a type golem
// generates or marks.
func isMigrationCandidate(name string) bool {
	return isDockerfileName(name) || name == gitignoreFile ||
		slices.Contains(migrationExtensions, strings.ToLower(filepath.Ext(name)))
}

// isDockerfileName reports whether name is a Dockerfile.
func isDockerfileName(name string) bool {
	const dockerfile = "Dockerfile"
	return name == dockerfile || strings.HasPrefix(name, dockerfile+".") ||
		strings.HasSuffix(name, ".dockerfile")
}
