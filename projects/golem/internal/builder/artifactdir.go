package builder

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/charmbracelet/log"

	"udit.ca/golem/internal/artifactmanifest"
)

// artifactManifestName is the ownership record golem writes into an artifact
// directory. It lists the entries the previous gol build placed there so a
// later build can remove its own stale output without touching anything golem
// did not produce.
const artifactManifestName = artifactmanifest.FileName

// artifactManifestVersion is the on-disk schema version of the manifest.
const artifactManifestVersion = artifactmanifest.Version

// maxReportedUnownedEntries caps how many preserved entry names are named in a
// single warning, so a directory full of unrelated files cannot flood the log.
const maxReportedUnownedEntries = 10

// ErrUnsafeCleanTarget is returned for a directory golem must not clean.
var ErrUnsafeCleanTarget = errors.New("unsafe directory")

// errDestinationInsideSource is returned when an artifact directory lies inside
// the build directory it would be filled from. Copying or moving a directory
// into its own subtree makes the source grow as it is read.
var errDestinationInsideSource = errors.New("destination is inside the source")

// ValidateCleanTargetDir reports whether path may be used as a directory whose
// contents golem removes.
//
// It inspects path twice on purpose. First as the caller supplied it: ".", ".."
// and "" only exist in the raw value, and absolutising before checking is what
// made the original guard unreachable — filepath.Abs never returns any of them.
// Then again on the absolute, symlink-resolved value, because the working
// directory, the home directory and a filesystem root can all be named by an
// absolute path or reached through a symlink that the raw check cannot see.
func ValidateCleanTargetDir(path string) error {
	if err := validateRawCleanTarget(path); err != nil {
		return err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("resolving %q: %w", path, err)
	}
	return validateResolvedCleanTarget(path, abs)
}

// validateRawCleanTarget applies the safety rules that are only observable on
// the path exactly as the user typed it.
func validateRawCleanTarget(path string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("%w: path is empty", ErrUnsafeCleanTarget)
	}
	cleaned := filepath.Clean(path)
	if isDangerousRemovalTarget(cleaned) {
		return fmt.Errorf("%w: %q", ErrUnsafeCleanTarget, path)
	}
	// A bare ".." never reaches here: isDangerousRemovalTarget rejects it.
	// The prefix check is the live one — it rejects "../x" and "../../etc".
	if strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%w: %q escapes the working directory", ErrUnsafeCleanTarget, path)
	}
	return nil
}

// validateResolvedCleanTarget applies the safety rules that only hold once the
// path has been absolutised and its symlinks followed. raw is carried through
// for error messages so the user sees the value they supplied.
func validateResolvedCleanTarget(raw, abs string) error {
	resolved := resolveExistingSymlinks(abs)
	if isDangerousRemovalTarget(resolved) {
		return fmt.Errorf("%w: %q resolves to %q", ErrUnsafeCleanTarget, raw, resolved)
	}
	if err := assertNotWorkingDirectory(raw, resolved); err != nil {
		return err
	}
	if isRepositoryRoot(resolved) {
		return fmt.Errorf("%w: %q is a repository root", ErrUnsafeCleanTarget, raw)
	}
	if info, err := os.Stat(resolved); err == nil && !info.IsDir() {
		return fmt.Errorf("%w: %q is not a directory", ErrUnsafeCleanTarget, raw)
	}
	return nil
}

// assertNotWorkingDirectory rejects a target that is, or contains, the process
// working directory. This is the clause that stops "--artifact-dir ." and every
// absolute or symlinked spelling of it.
func assertNotWorkingDirectory(raw, resolved string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return nil
	}
	cwdResolved := resolveExistingSymlinks(filepath.Clean(cwd))
	if resolved == cwdResolved {
		return fmt.Errorf("%w: %q is the current working directory", ErrUnsafeCleanTarget, raw)
	}
	if pathContains(resolved, cwdResolved) {
		return fmt.Errorf("%w: %q contains the current working directory", ErrUnsafeCleanTarget, raw)
	}
	return nil
}

// isRepositoryRoot reports whether dir holds a .git entry, which makes it the
// root of a working tree that must never be cleaned.
func isRepositoryRoot(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// resolveExistingSymlinks returns path with every symlink in its existing
// prefix resolved. Components that do not exist yet are appended unchanged, so
// a destination that has not been created is still compared as the location it
// will occupy.
func resolveExistingSymlinks(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return filepath.Clean(resolved)
	}
	parent := filepath.Dir(path)
	if parent == path {
		return filepath.Clean(path)
	}
	return filepath.Join(resolveExistingSymlinks(parent), filepath.Base(path))
}

// pathContains reports whether child lies strictly inside parent.
func pathContains(parent, child string) bool {
	if parent == child {
		return false
	}
	return strings.HasPrefix(child, parent+string(filepath.Separator))
}

// pathContainsOrEquals reports whether child is parent or lies inside it.
func pathContainsOrEquals(parent, child string) bool {
	return parent == child || pathContains(parent, child)
}

// comparablePath returns path in the form used for containment comparisons:
// absolute where possible, cleaned, with existing symlinks resolved.
func comparablePath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = filepath.Clean(path)
	}
	return resolveExistingSymlinks(abs)
}

// assertDestinationOutsideSource refuses a destination that lies inside the
// source directory. Reading a directory while writing into its own subtree
// never terminates on its own.
func assertDestinationOutsideSource(srcDir, dstDir string) error {
	if pathContains(comparablePath(srcDir), comparablePath(dstDir)) {
		return fmt.Errorf("%w: artifact directory %q is inside build directory %q",
			errDestinationInsideSource, dstDir, srcDir)
	}
	return nil
}

// artifactManifest is the on-disk ownership record.
type artifactManifest = artifactmanifest.Manifest

// readArtifactManifest returns the entry names the previous gol build
// recorded in dir. A missing, unreadable or malformed manifest yields no
// entries: golem then owns nothing in dir and removes nothing from it.
func readArtifactManifest(dir string) []string {
	data, err := os.ReadFile(filepath.Join(dir, artifactManifestName))
	if err != nil {
		return nil
	}
	var manifest artifactManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		log.Warnf("ignoring malformed artifact manifest in %s: %v", dir, err)
		return nil
	}
	return manifest.Entries
}

// writeArtifactManifest records the entries this build placed in dir so the
// next build can remove exactly them and nothing else.
func writeArtifactManifest(dir string, entries []string) error {
	recorded := ownedArtifactNames(entries, nil)
	sort.Strings(recorded)
	data, err := json.Marshal(artifactManifest{Version: artifactManifestVersion, Entries: recorded})
	if err != nil {
		return fmt.Errorf("encoding artifact manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, artifactManifestName), data, 0644); err != nil {
		return fmt.Errorf("writing artifact manifest: %w", err)
	}
	return nil
}

// cleanOwnedArtifacts removes from dir only what this build owns: the entries
// it is about to write, plus the entries the previous build recorded. Content
// golem did not produce is preserved and reported.
//
// protect is an absolute path that must survive even if it is named as owned;
// it covers the case where the build directory itself lives inside dir. Pass ""
// when there is nothing to protect.
func cleanOwnedArtifacts(dir string, incoming []string, protect string) error {
	owned := ownedArtifactNames(incoming, readArtifactManifest(dir))
	protectResolved := ""
	if protect != "" {
		protectResolved = comparablePath(protect)
	}
	for _, name := range owned {
		target := filepath.Join(dir, name)
		if protectResolved != "" && pathContainsOrEquals(comparablePath(target), protectResolved) {
			continue
		}
		if _, err := os.Lstat(target); err != nil {
			// Nothing is recorded there any more; there is nothing to remove.
			continue
		}
		if err := safeRemoveAll(target); err != nil {
			return fmt.Errorf("removing stale artifact %s: %w", name, err)
		}
	}
	warnUnownedArtifacts(dir, owned)
	return nil
}

// warnUnownedArtifacts names the entries left in dir that this build does not
// own. They are deliberately kept: silently deleting them is the data loss this
// guard exists to prevent, and silently keeping them is how output from an
// earlier build goes unnoticed.
func warnUnownedArtifacts(dir string, owned []string) {
	unowned := unownedArtifactNames(dir, owned)
	if len(unowned) == 0 {
		return
	}
	log.Warnf("artifact directory %s holds %d entries this build did not produce; leaving them in place: %s",
		dir, len(unowned), strings.Join(truncateNames(unowned), ", "))
}

// unownedArtifactNames lists the entries in dir that are not owned by this
// build. The manifest is never reported: it is golem's own bookkeeping.
func unownedArtifactNames(dir string, owned []string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	ownedSet := make(map[string]struct{}, len(owned))
	for _, name := range owned {
		ownedSet[name] = struct{}{}
	}
	var unowned []string
	for _, entry := range entries {
		if entry.Name() == artifactManifestName {
			continue
		}
		if _, isOwned := ownedSet[entry.Name()]; !isOwned {
			unowned = append(unowned, entry.Name())
		}
	}
	return unowned
}

// truncateNames caps a name list for logging.
func truncateNames(names []string) []string {
	if len(names) <= maxReportedUnownedEntries {
		return names
	}
	return append(names[:maxReportedUnownedEntries:maxReportedUnownedEntries], "...")
}

// ownedArtifactNames merges incoming and recorded entry names, dropping
// duplicates, the manifest itself, and any name that is not a direct child of
// the directory. A recorded name containing a separator or ".." would escape
// the artifact directory, so it is never acted on.
func ownedArtifactNames(incoming, recorded []string) []string {
	seen := make(map[string]struct{}, len(incoming)+len(recorded))
	names := make([]string, 0, len(incoming)+len(recorded))
	for _, group := range [][]string{incoming, recorded} {
		for _, name := range group {
			if !isPlainEntryName(name) {
				continue
			}
			if _, duplicate := seen[name]; duplicate {
				continue
			}
			seen[name] = struct{}{}
			names = append(names, name)
		}
	}
	return names
}

// isPlainEntryName reports whether name addresses a direct child of a
// directory: not empty, not "." or "..", not the manifest, and free of any path
// separator.
func isPlainEntryName(name string) bool {
	if name == "" || name == "." || name == ".." || name == artifactManifestName {
		return false
	}
	if strings.ContainsRune(name, '/') || strings.ContainsRune(name, filepath.Separator) {
		return false
	}
	return true
}

// dirEntryNames lists the direct children of dir, excluding the manifest.
func dirEntryNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Name() == artifactManifestName {
			continue
		}
		names = append(names, entry.Name())
	}
	return names, nil
}
