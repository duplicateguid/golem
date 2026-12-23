package eject

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
)

// ProjectDirs returns the sorted names of the immediate, non-hidden
// sub-directories of the projects directory of repoRoot.
//
// An absent projects/ directory yields nil and no error, which callers treat as
// a graceful skip; an empty one yields nil too. Any other failure to list it —
// projects existing as a file, a permission error, an I/O error — is returned,
// so eject fails instead of seeding an empty build-projects.
func ProjectDirs(repoRoot string) ([]string, error) {
	return subdirNames(repoRoot, layout.For(repoRoot).Projects)
}

// HasProjects reports whether the repo has at least one project directory,
// propagating ProjectDirs' error.
func HasProjects(repoRoot string) (bool, error) {
	names, err := ProjectDirs(repoRoot)
	return len(names) > 0, err
}

// ContainerDirs returns the sorted names of the immediate, non-hidden
// sub-directories of the images directory of repoRoot (used to expand
// stage-artifacts-<container> ownership). Error handling matches ProjectDirs.
//
// Unlike the generators' container detection it does not descend into nested
// Dockerfile directories (`team/tools/go`); stageArtifactsSteps validates the
// nested set separately through generators.ValidateContainerDirs.
func ContainerDirs(repoRoot string) ([]string, error) {
	return subdirNames(repoRoot, layout.For(repoRoot).Images)
}

// subdirNames lists the immediate, non-hidden sub-directories of
// <repoRoot>/<dir>, treating only a non-existent dir as empty.
func subdirNames(repoRoot, dir string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(repoRoot, dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s/: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && !isHidden(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// LanguageDefault detects the build language for a project directory. It is a
// thin, stable wrapper over builder.DetectProjectLanguage so eject callers do
// not import the builder package directly. An unknown language returns
// builder.LanguageUnknown, signalling a seeded provisional placeholder.
func LanguageDefault(projectDir string) (builder.BuildLanguage, string) {
	return builder.DetectProjectLanguage(projectDir)
}

// isHidden reports whether a directory entry name is a dot-directory.
func isHidden(name string) bool {
	return len(name) > 0 && name[0] == '.'
}
