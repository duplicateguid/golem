package builder

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/log"
)

// copyBuildArtifacts copies the contents of srcArtifacts to the resolved
// artifactDir. It skips the copy when the destination is inside the source,
// removes the destination entries this build owns, and streams files via
// copyDir. artifactDir is the raw (possibly relative) value: it is validated
// before being absolutised, because ".", ".." and "" are only visible there.
func copyBuildArtifacts(srcArtifacts, artifactDir string) error {
	return copyArtifactsMatching(srcArtifacts, artifactDir, nil)
}

// copyArtifactsMatching is copyBuildArtifacts for the top-level entries of
// srcArtifacts that keep accepts, for a build whose directory may hold output
// of earlier ones. A nil keep accepts every entry.
func copyArtifactsMatching(srcArtifacts, artifactDir string, keep func(string) bool) error {
	if artifactDir == "" {
		return fmt.Errorf("artifact directory must not be empty")
	}

	absSrc, err := filepath.Abs(srcArtifacts)
	if err != nil {
		return fmt.Errorf("resolving source artifacts path: %w", err)
	}

	if _, err := os.Stat(absSrc); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("checking artifacts directory %s: %w", srcArtifacts, err)
	}

	absArtifactDir, err := filepath.Abs(artifactDir)
	if err != nil {
		return fmt.Errorf("resolving artifact directory: %w", err)
	}

	// Skip copy when the destination is inside or equal to the source.
	if absArtifactDir == absSrc || strings.HasPrefix(absArtifactDir, absSrc+string(filepath.Separator)) {
		return nil
	}

	if err := ValidateCleanTargetDir(artifactDir); err != nil {
		return fmt.Errorf("cleaning artifact directory: %w", err)
	}

	return placeArtifacts(absSrc, absArtifactDir, artifactDir, keep)
}

// placeArtifacts creates the destination, removes the entries this build owns
// there, copies the source in, and records the new ownership manifest.
func placeArtifacts(absSrc, absArtifactDir, artifactDir string, keep func(string) bool) error {
	names, err := dirEntryNames(absSrc)
	if err != nil {
		return fmt.Errorf("reading artifacts directory: %w", err)
	}
	if keep != nil {
		names = slices.DeleteFunc(names, func(name string) bool { return !keep(name) })
	}
	if err := os.MkdirAll(absArtifactDir, 0755); err != nil {
		return fmt.Errorf("creating artifact directory: %w", err)
	}
	if err := cleanOwnedArtifacts(absArtifactDir, names, absSrc); err != nil {
		return fmt.Errorf("cleaning artifact directory: %w", err)
	}
	if err := copyDirMatching(absSrc, absArtifactDir, keep); err != nil {
		return fmt.Errorf("copying artifacts: %w", err)
	}
	if err := writeArtifactManifest(absArtifactDir, names); err != nil {
		return fmt.Errorf("recording artifacts: %w", err)
	}
	log.Infof("Artifacts copied to %s", artifactDir)
	return nil
}

// copyDir copies all files from src to dst recursively, preserving file modes.
// Files are streamed via io.Copy to avoid loading entire files into memory.
func copyDir(src, dst string) error {
	return copyDirMatching(src, dst, nil)
}

// copyDirMatching is copyDir for the top-level entries of src that keep
// accepts; what lies below an accepted directory is copied whole.
func copyDirMatching(src, dst string, keep func(string) bool) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		if keep != nil && !keep(entry.Name()) {
			continue
		}
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())

		if entry.IsDir() {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if err := os.MkdirAll(dstPath, info.Mode()); err != nil {
				return err
			}
			if err := copyDir(srcPath, dstPath); err != nil {
				return err
			}
		} else {
			if err := copyFile(srcPath, dstPath); err != nil {
				return err
			}
		}
	}
	return nil
}

// copyFile streams a single file from src to dst, preserving the source file mode.
func copyFile(src, dst string) error {
	srcFile, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = srcFile.Close() }()

	info, err := srcFile.Stat()
	if err != nil {
		return err
	}

	dstFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
	if err != nil {
		return err
	}

	_, err = io.Copy(dstFile, srcFile)
	if cerr := dstFile.Close(); cerr != nil && err == nil {
		err = cerr
	}
	return err
}

// safeRemoveAll removes dir after validating it is not a dangerous system path.
// It refuses to remove root, home, or other obviously unsafe targets while allowing
// valid shallow paths such as "./out" or "/tmp/myapp".
func safeRemoveAll(dir string) error {
	cleaned := filepath.Clean(dir)
	if isDangerousRemovalTarget(cleaned) {
		return fmt.Errorf("refusing to remove dangerous path: %s", dir)
	}
	return os.RemoveAll(dir)
}

// isDangerousRemovalTarget determines whether the cleaned path refers to a location
// that should never be recursively removed, such as filesystem roots, ".", "..",
// the user's home directory, or a volume root on Windows.
//
// The ".", ".." and "" clauses only fire for a path that has not been through
// filepath.Abs, which never returns any of them. Callers must therefore pass the
// raw path as supplied by the user; ValidateCleanTargetDir does exactly that
// before checking the absolutised form separately.
func isDangerousRemovalTarget(cleaned string) bool {
	if cleaned == "" || cleaned == "." || cleaned == ".." || cleaned == string(os.PathSeparator) {
		return true
	}
	if home, err := os.UserHomeDir(); err == nil && cleaned == filepath.Clean(home) {
		return true
	}
	vol := filepath.VolumeName(cleaned)
	if vol != "" {
		rest := strings.TrimPrefix(cleaned, vol)
		rest = strings.TrimPrefix(rest, string(os.PathSeparator))
		if rest == "" || rest == "." {
			return true
		}
	}
	return false
}
