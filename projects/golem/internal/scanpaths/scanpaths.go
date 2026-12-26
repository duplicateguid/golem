// Package scanpaths decides which paths a security scan of a repository skips,
// so that it reports on the checked-out source and the current build output
// only. The SBOM and the filesystem scan both use it and so cannot differ.
//
// Every entry hides findings. Where it cannot be established that a path is
// stale, the path is left in the scan.
package scanpaths

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/log"
	"gopkg.in/yaml.v3"

	"udit.ca/golem/internal/artifactmanifest"
	"udit.ca/golem/internal/config"
	"udit.ca/golem/internal/layout"
)

// PnpmStoreDir is the directory in a project folder that golem's pnpm builds use
// as the package store unless told otherwise.
const PnpmStoreDir = ".pnpm-store"

const (
	gitEntry       = ".git"
	artifactsDir   = "artifacts"
	projectsDir    = artifactsDir + "/projects"
	testResultsDir = "test-results"
	nodeModulesDir = "node_modules"
	// modulesFile is the record of an install that pnpm writes in node_modules.
	modulesFile = ".modules.yaml"
	// globalLinksDir is where a pnpm store keeps the packages of its global
	// virtual store, below the directory of its layout version.
	globalLinksDir = "links"

	gitCommand = "git"
	// pathKey is the key a path is logged under.
	pathKey = "path"
	// worktreeWord is git's worktree subcommand and the key worktrees are
	// logged under.
	worktreeWord = "worktree"
	// worktreesDir is where git keeps the data of linked worktrees, below the
	// common git directory.
	worktreesDir = "worktrees"
	// gitdirPrefix starts the line of a .git file that names the git directory.
	gitdirPrefix = "gitdir: "
)

// UnescapableInRoot are the characters of a repository root that break the
// --exclude patterns of syft and grype. A lone ] or } does not.
const UnescapableInRoot = `[{\`

var errNoWorkTree = errors.New("not inside a git work tree")

// globEscaper escapes the characters that syft and grype (doublestar) treat as
// pattern syntax.
var globEscaper = strings.NewReplacer(
	`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`, `{`, `\{`, `}`, `\}`,
)

// Path is one path to skip.
type Path struct {
	// Rel is slash-separated and relative to the repository root.
	Rel string
	// IsDir is true when everything below the path is skipped too.
	IsDir bool
	// UserAdded is true when the path is skipped only because the user added it
	// to scan.exclude in their own config, so other machines still scan it.
	UserAdded bool
}

// Glob returns the path as an --exclude value of syft and grype for a directory
// source: "./path/**" for a directory and "./path" for a file. Pattern
// characters in the name are escaped, so it never matches another path.
func (p Path) Glob() string {
	glob := "./" + globEscaper.Replace(p.Rel)
	if p.IsDir {
		glob += "/**"
	}
	return glob
}

// Resolve returns the existing paths a scan of the repository at repoRoot must
// skip, sorted, with none inside another:
//
//   - the scan.exclude entries of the user config, which starts out with .git
//     and the sboms, sarif and logs directories of artifacts/;
//   - linked worktrees below the root, when the root is inside a work tree;
//   - every test-results directory in artifacts/;
//   - entries of artifacts/projects/<project>/ that its manifest does not list
//     and that are older than it;
//   - the pnpm store of a project folder whose node_modules records that the
//     installed packages are in a directory inside the root, outside any store
//     and not at or below a scan.exclude entry of either list, unless the store
//     has a global virtual store or something in the folder links into a store;
//   - the scan.exclude entries of the repository's .golem.yaml.
//
// The lists add up: neither can put back a path that another source skips.
//
// It never fails: what cannot be determined is logged at debug level and stays
// in the scan.
func Resolve(repoRoot string) []Path {
	root, err := resolvedPath(repoRoot)
	if err != nil {
		log.Debug("scan exclusions: cannot resolve the repository root", "root", repoRoot, "err", err)
		return nil
	}
	candidates, added := userConfigured()
	repository := configured(root)
	listed := slices.Concat(candidates, added, repository)
	candidates = append(candidates, linkedWorktrees(root)...)
	candidates = append(candidates, testResults(root)...)
	candidates = append(candidates, staleArtifacts(root)...)
	candidates = append(candidates, pnpmStores(root, listed)...)
	candidates = append(candidates, repository...)
	// The added ones go last: one that another source skips too is not UserAdded.
	paths := existing(root, candidates)
	for _, p := range existing(root, added) {
		p.UserAdded = true
		paths = append(paths, p)
	}
	return outermost(paths)
}

// LogSkipped logs each path under message. One the user added is logged at info
// level with its source, as it hides findings on this machine only; the others
// at debug level.
func LogSkipped(message string, paths []Path) {
	for _, p := range paths {
		if p.UserAdded {
			log.Info(message, pathKey, p.Rel, "source", UserSource())
			continue
		}
		log.Debug(message, pathKey, p.Rel)
	}
}

// UserSource names where the paths with UserAdded set come from.
func UserSource() string {
	return layout.ScanExcludeKey + " in " + config.ConfigFilePath()
}

// ExclusionsUnreliable reports whether the scanners may silently ignore the
// --exclude values of a scan of repoRoot. syft and grype put the resolved root in
// front of each pattern without escaping it, so pattern syntax in the root keeps
// the pattern from matching. A caller should warn about it. A root that cannot
// be resolved gives false, as Resolve returns nothing to exclude for it.
func ExclusionsUnreliable(repoRoot string) bool {
	root, err := resolvedPath(repoRoot)
	if err != nil {
		log.Debug("scan exclusions: cannot resolve the repository root", "root", repoRoot, "err", err)
		return false
	}
	// ToSlash leaves only the backslashes that are part of a name.
	return strings.ContainsAny(filepath.ToSlash(root), UnescapableInRoot)
}

// resolvedPath returns name absolute with symlinks resolved, which is the form
// git prints worktree paths in.
func resolvedPath(name string) (string, error) {
	abs, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// existing returns the candidates that are on disk, with their kind.
func existing(root string, candidates []string) []Path {
	var paths []Path
	for _, rel := range candidates {
		info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			log.Debug("scan exclusions: path not skipped", pathKey, rel, "err", err)
			continue
		}
		paths = append(paths, Path{Rel: rel, IsDir: info.IsDir()})
	}
	return paths
}

// outermost sorts paths and drops those inside another one and all but the
// first of duplicates.
func outermost(paths []Path) []Path {
	dirs := make(map[string]bool, len(paths))
	for _, p := range paths {
		if p.IsDir {
			dirs[p.Rel] = true
		}
	}
	paths = slices.DeleteFunc(paths, func(p Path) bool {
		for parent := path.Dir(p.Rel); parent != "."; parent = path.Dir(parent) {
			if dirs[parent] {
				return true
			}
		}
		return false
	})
	slices.SortStableFunc(paths, func(a, b Path) int { return strings.Compare(a.Rel, b.Rel) })
	return slices.CompactFunc(paths, func(a, b Path) bool { return a.Rel == b.Rel })
}

// userConfigured returns the scan.exclude entries of the user config: those it
// was seeded with, and those the user added.
func userConfigured() (seeded, added []string) {
	for _, entry := range config.ScanExcludes() {
		if entry.Seeded {
			seeded = append(seeded, entry.Path)
			continue
		}
		added = append(added, entry.Path)
	}
	return seeded, added
}

// configured returns the scan.exclude entries of the repository.
func configured(root string) []string {
	entries, err := layout.ScanExcludes(root)
	if err != nil {
		log.Debug("scan exclusions: "+layout.ScanExcludeKey+" ignored", "err", err)
		return nil
	}
	return entries
}

// linkedWorktrees returns the linked worktrees of the repository that are
// strictly below root. There are none unless root is inside a work tree: in a
// bare repository with its worktrees side by side, they are the only source.
func linkedWorktrees(root string) []string {
	adminDir, err := worktreeAdminDir(root)
	if err != nil {
		log.Debug("scan exclusions: git worktrees not skipped", "err", err)
		return nil
	}
	out, err := gitOutput(root, worktreeWord, "list", "--porcelain")
	if err != nil {
		log.Debug("scan exclusions: cannot list git worktrees", "err", err)
		return nil
	}
	var worktrees []string
	for line := range bytes.Lines(out) {
		name, ok := strings.CutPrefix(strings.TrimRight(string(line), "\r\n"), worktreeWord+" ")
		if !ok {
			continue
		}
		if rel, ok := linkedWorktreeBelow(root, adminDir, filepath.FromSlash(name)); ok {
			worktrees = append(worktrees, rel)
		}
	}
	return worktrees
}

// worktreeAdminDir returns the directory that holds the data of the linked
// worktrees of the repository whose work tree root is in.
func worktreeAdminDir(root string) (string, error) {
	out, err := gitOutput(root, "rev-parse", "--is-inside-work-tree", "--git-common-dir")
	if err != nil {
		return "", err
	}
	inside, common, _ := strings.Cut(strings.TrimRight(string(out), "\r\n"), "\n")
	if strings.TrimRight(inside, "\r") != "true" {
		return "", errNoWorkTree
	}
	return resolvedPath(filepath.Join(absoluteFrom(root, common), worktreesDir))
}

func gitOutput(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command(gitCommand, args...)
	cmd.Dir = dir
	return cmd.Output()
}

// absoluteFrom returns name, which git writes with slashes, as a path: relative
// names are taken from dir.
func absoluteFrom(dir, name string) string {
	name = filepath.FromSlash(name)
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(dir, name)
}

// linkedWorktreeBelow returns name relative to root when it is a linked worktree
// strictly below it. Checking what is on disk rejects a registered path that
// something else, such as a submodule, has since replaced, and a path cut short
// by a newline in its name.
func linkedWorktreeBelow(root, adminDir, name string) (string, bool) {
	resolved, err := resolvedPath(name)
	if err != nil {
		log.Debug("scan exclusions: worktree not skipped", worktreeWord, name, "err", err)
		return "", false
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", false
	}
	if !isLinkedWorktree(resolved, adminDir) {
		log.Debug("scan exclusions: not a linked worktree", pathKey, name)
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// isLinkedWorktree reports whether the .git of dir is a file that names a
// directory directly in adminDir. A main worktree has a .git directory, and the
// .git file of a submodule names a directory elsewhere.
func isLinkedWorktree(dir, adminDir string) bool {
	gitFile := filepath.Join(dir, gitEntry)
	info, err := os.Lstat(gitFile)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	content, err := os.ReadFile(gitFile)
	if err != nil {
		return false
	}
	target, ok := strings.CutPrefix(strings.TrimRight(string(content), "\r\n"), gitdirPrefix)
	if !ok {
		return false
	}
	resolved, err := resolvedPath(absoluteFrom(dir, target))
	return err == nil && filepath.Dir(resolved) == adminDir
}

// pnpmStores returns the pnpm store of each project folder that is known to hold
// what was installed from it in a scanned directory outside the store, and that
// holds no installed packages of another project. The store is then a cache of
// that and of older downloads. listed holds the scan.exclude entries of both
// lists: what is at or below one is not scanned.
func pnpmStores(root string, listed []string) []string {
	dirs, err := layout.Load(root)
	if err != nil {
		log.Debug("scan exclusions: pnpm stores not skipped, no usable layout", "err", err)
		return nil
	}
	var stores []string
	for _, project := range readDir(root, dirs.Projects) {
		if !project.IsDir() {
			continue
		}
		rel := path.Join(dirs.Projects, project.Name())
		store := path.Join(rel, PnpmStoreDir)
		if !isDir(root, store) || !isDir(root, path.Join(rel, nodeModulesDir)) {
			continue
		}
		if !installedOutsideStore(root, rel, listed) || hasGlobalVirtualStore(root, store) || linksIntoStore(root, rel, store) {
			log.Debug("scan exclusions: pnpm store kept, installed packages may not be scanned elsewhere", "dir", store)
			continue
		}
		stores = append(stores, store)
	}
	return stores
}

// isDir reports whether rel is a directory, and not a symlink to one.
func isDir(root, rel string) bool {
	info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel)))
	return err == nil && info.IsDir()
}

// installedOutsideStore reports whether the record pnpm leaves of an install
// names a directory for the installed packages that is scanned and is not in a
// .pnpm-store. With a global virtual store they are in the store, and there may
// be no link to them in the project: nodeLinker pnp or loaded, virtualStoreOnly,
// or a workspace that includes folders beside it. It is false without a record
// that says where they are, as a node_modules directory may hold nothing but the
// caches of tools.
func installedOutsideStore(root, project string, listed []string) bool {
	dir, err := virtualStoreDir(root, project)
	if err != nil {
		log.Debug("scan exclusions: no usable record of a pnpm install", "dir", project, "err", err)
		return false
	}
	if dir == "" || inPnpmStore(dir) {
		return false
	}
	modules := filepath.Join(root, filepath.FromSlash(project), nodeModulesDir)
	return isScannedDir(root, absoluteFrom(modules, dir), listed)
}

// isScannedDir reports whether name is an existing directory that, with links
// resolved, is inside root, outside any pnpm store and not excluded by listed. A
// directory elsewhere, such as one in a build container, is not part of the
// scan.
func isScannedDir(root, name string, listed []string) bool {
	resolved, err := resolvedPath(name)
	if err != nil {
		log.Debug("scan exclusions: installed packages not found", "dir", name, "err", err)
		return false
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || !filepath.IsLocal(rel) {
		return false
	}
	if slashed := filepath.ToSlash(rel); inPnpmStore(slashed) || atOrBelow(slashed, listed) {
		return false
	}
	info, err := os.Stat(resolved)
	return err == nil && info.IsDir()
}

// atOrBelow reports whether the slash-separated rel is one of paths or inside
// one of them.
func atOrBelow(rel string, paths []string) bool {
	return slices.ContainsFunc(paths, func(listed string) bool {
		return rel == listed || strings.HasPrefix(rel, listed+"/")
	})
}

// hasGlobalVirtualStore reports whether packages may be installed in store
// itself. A sibling project can use it with --store-dir and a global virtual
// store, and leaves no record of that in this project folder. It is true when the
// store cannot be read.
func hasGlobalVirtualStore(root, store string) bool {
	dir := filepath.Join(root, filepath.FromSlash(store))
	versions, err := os.ReadDir(dir)
	if err != nil {
		log.Debug("scan exclusions: cannot read the pnpm store", "dir", store, "err", err)
		return true
	}
	return slices.ContainsFunc(versions, func(version os.DirEntry) bool {
		if version.Type().IsRegular() {
			return false
		}
		_, err := os.Lstat(filepath.Join(dir, version.Name(), globalLinksDir))
		return !errors.Is(err, fs.ErrNotExist)
	})
}

// virtualStoreDir returns where the record of the install in the project folder
// says the installed packages are. pnpm writes the record as JSON, which is read
// as such because YAML limits the length of a key; older releases wrote YAML.
func virtualStoreDir(root, project string) (string, error) {
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(project), nodeModulesDir, modulesFile))
	if err != nil {
		return "", err
	}
	var record struct {
		VirtualStoreDir string `json:"virtualStoreDir" yaml:"virtualStoreDir"`
	}
	if json.Unmarshal(content, &record) == nil {
		return record.VirtualStoreDir, nil
	}
	err = yaml.Unmarshal(content, &record)
	return record.VirtualStoreDir, err
}

// inPnpmStore reports whether a part of the path name is a pnpm store. The name
// may have the separators of Windows, whatever system reads it.
func inPnpmStore(name string) bool {
	return slices.Contains(strings.Split(strings.ReplaceAll(name, `\`, "/"), "/"), PnpmStoreDir)
}

// linksIntoStore reports whether a link in the project folder, outside store,
// leads into a pnpm store. It is a second check beside the record of the install,
// for packages that are linked from the store although the record does not say
// so, such as those of a workspace package with a record of its own. It finds
// nothing when packages are used from the store without a link in this folder.
// The target's text is compared, not where it resolves to: a link made in a build
// container may not resolve here. It is true when the folder cannot be read in
// full.
func linksIntoStore(root, project, store string) bool {
	found := false
	err := fs.WalkDir(os.DirFS(root), project, func(rel string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if rel == store {
			return fs.SkipDir
		}
		if !namesStore(root, rel, entry) {
			return nil
		}
		found = true
		return fs.SkipAll
	})
	if err != nil {
		log.Debug("scan exclusions: cannot search for links into the pnpm store", "dir", project, "err", err)
		return true
	}
	return found
}

// namesStore reports whether entry is a link with a pnpm store in its target. A
// Windows junction is an irregular file, not a symlink, so everything that is
// neither a directory nor a regular file is read as a link.
func namesStore(root, rel string, entry fs.DirEntry) bool {
	if entry.IsDir() || entry.Type().IsRegular() {
		return false
	}
	target, err := os.Readlink(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return entry.Type()&fs.ModeSymlink != 0
	}
	return inPnpmStore(target)
}

// testResults returns every test-results directory below artifacts/, except one
// that is the artifact directory of a project with that name.
func testResults(root string) []string {
	var found []string
	walkArtifacts(root, artifactsDir, func(rel string, entry fs.DirEntry) error {
		if !entry.IsDir() || entry.Name() != testResultsDir || path.Dir(rel) == projectsDir {
			return nil
		}
		found = append(found, rel)
		return fs.SkipDir
	})
	return found
}

// staleArtifacts returns the entries of each project's artifact directory that
// its manifest does not list and that are older than it. The manifest covers direct children only, and only
// golem's own language and plugin builds write one. A directory without a
// readable manifest is kept whole: a build defined in the repository's taskfile
// writes none, and its output is current.
func staleArtifacts(root string) []string {
	var stale []string
	for _, project := range readDir(root, projectsDir) {
		if !project.IsDir() {
			continue
		}
		rel := path.Join(projectsDir, project.Name())
		manifest, err := artifactmanifest.Read(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			log.Debug("scan exclusions: build output kept, no usable manifest", "dir", rel, "err", err)
			continue
		}
		stale = append(stale, unlisted(root, rel, manifest.Entries)...)
	}
	return stale
}

// unlisted returns the children of the artifact directory rel that are not in
// listed and were left there before the manifest was written. What is as new or
// newer was added after the build, by a later step of the same run, and is kept.
// The limit of this: a file built before `gol build` in the same task, or copied
// with its old time (cp -p), is still skipped. A child directory that holds a manifest is the output of another
// build, addressed with --artifact-dir, and is kept.
func unlisted(root, rel string, listed []string) []string {
	manifest, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel), artifactmanifest.FileName))
	if err != nil {
		log.Debug("scan exclusions: build output kept, manifest time unknown", "dir", rel, "err", err)
		return nil
	}
	var names []string
	for _, entry := range readDir(root, rel) {
		name := entry.Name()
		if name == artifactmanifest.FileName || slices.Contains(listed, name) {
			continue
		}
		child := path.Join(rel, name)
		if entry.IsDir() && holdsManifest(root, child) {
			log.Debug("scan exclusions: kept, holds the output of another build", "dir", child)
			continue
		}
		if !olderThan(root, child, manifest.ModTime()) {
			continue
		}
		names = append(names, child)
	}
	return names
}

// olderThan reports whether rel and everything below it was last modified before
// built. It is false when that cannot be established.
func olderThan(root, rel string, built time.Time) bool {
	newest, err := newestModTime(root, rel)
	if err != nil {
		log.Debug("scan exclusions: kept, modification time unknown", pathKey, rel, "err", err)
		return false
	}
	return newest.Before(built)
}

// newestModTime returns the latest modification time of rel and, for a
// directory, of everything in it.
func newestModTime(root, rel string) (time.Time, error) {
	var newest time.Time
	err := fs.WalkDir(os.DirFS(root), rel, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		return nil
	})
	return newest, err
}

// holdsManifest reports whether an artifact manifest is anywhere below rel.
func holdsManifest(root, rel string) bool {
	found := false
	walkArtifacts(root, rel, func(_ string, entry fs.DirEntry) error {
		if entry.Name() != artifactmanifest.FileName {
			return nil
		}
		found = true
		return fs.SkipAll
	})
	return found
}

// walkArtifacts calls visit for everything at and below start, a slash-separated
// path relative to root. What cannot be read is logged and passed over.
func walkArtifacts(root, start string, visit func(rel string, entry fs.DirEntry) error) {
	_ = fs.WalkDir(os.DirFS(root), start, func(rel string, entry fs.DirEntry, err error) error {
		if err != nil {
			log.Debug("scan exclusions: cannot read build output", pathKey, rel, "err", err)
			return nil
		}
		return visit(rel, entry)
	})
}

// readDir returns the entries of rel, or none when it cannot be read.
func readDir(root, rel string) []os.DirEntry {
	entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		log.Debug("scan exclusions: cannot read directory", pathKey, rel, "err", err)
		return nil
	}
	return entries
}
