// Package layout says where a repository keeps its projects, container images
// and Helm charts. The names are a convention, and a repository that deviates
// from it says so in a .golem.yaml file at its root:
//
//	dirs:
//	  projects: apps
//	  images: docker
//	  helm-charts: deploy/charts
//
// The file is not called .golem because that is the directory holding a
// workspace's plugin declaration and lock (internal/plugin/workspace).
package layout

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// FileName is the layout file at the root of a repository.
const FileName = ".golem.yaml"

// The directories a repository without a layout file uses.
const (
	DefaultProjects   = "projects"
	DefaultImages     = "images"
	DefaultHelmCharts = "helm-charts"
)

// misnamedFiles are names easily written in place of FileName. A file under one
// of them is an error: ignoring it would build the wrong directories silently.
var misnamedFiles = []string{".golem", ".golem.yml"}

// reservedDirs are top-level names that cannot be, or hold, a source directory.
var reservedDirs = []string{".git", ".github", ".golem", "artifacts"}

// dirRe is the text a directory may be. The value is written into generated
// taskfiles, Sonar globs and workflow steps unquoted, so it is an allow-list,
// and no segment may start with a hyphen, which would read as a flag.
var dirRe = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.-]*(/[A-Za-z0-9_.][A-Za-z0-9_.-]*)*$`)

// ErrInvalid is a layout file that cannot be used.
var ErrInvalid = errors.New("invalid repository layout")

// Dirs are a repository's source directories: slash-separated paths relative to
// its root, with no trailing slash.
type Dirs struct {
	Projects   string `yaml:"projects"`
	Images     string `yaml:"images"`
	HelmCharts string `yaml:"helm-charts"`
}

// file is the content of FileName.
type file struct {
	Dirs Dirs `yaml:"dirs"`
}

// Default returns the conventional directories.
func Default() Dirs {
	return Dirs{Projects: DefaultProjects, Images: DefaultImages, HelmCharts: DefaultHelmCharts}
}

// namedDir is one directory with the key that sets it.
type namedDir struct{ key, dir, def string }

func (d Dirs) named() []namedDir {
	return []namedDir{
		{"projects", d.Projects, DefaultProjects},
		{"images", d.Images, DefaultImages},
		{"helm-charts", d.HelmCharts, DefaultHelmCharts},
	}
}

// Load returns the directories of the repository at root: the conventional ones,
// with those its layout file sets replaced. A missing file is not an error. An
// unknown key is, so that a misspelled one cannot be ignored.
func Load(root string) (Dirs, error) {
	for _, name := range misnamedFiles {
		if info, err := os.Lstat(filepath.Join(root, name)); err == nil && !info.IsDir() {
			return Dirs{}, fmt.Errorf("%w: found a file named %s; the layout file is %s", ErrInvalid, name, FileName)
		}
	}
	data, err := os.ReadFile(filepath.Join(root, FileName))
	if errors.Is(err, fs.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Dirs{}, fmt.Errorf("%w: reading %s: %w", ErrInvalid, FileName, err)
	}
	d, err := parse(data)
	if err != nil {
		return Dirs{}, fmt.Errorf("%w: %s: %w", ErrInvalid, FileName, err)
	}
	return d, nil
}

// Check loads the layout of the repository at root and also requires each
// directory the file moves to exist. A missing conventional directory means
// there is nothing of that kind to build, but a missing directory someone named
// is a mistake, and skipping it would pass with nothing built.
func Check(root string) (Dirs, error) {
	d, err := Load(root)
	if err != nil {
		return Dirs{}, err
	}
	for _, n := range d.named() {
		if n.dir == n.def {
			continue
		}
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(n.dir)))
		if err != nil || !info.IsDir() {
			return Dirs{}, fmt.Errorf("%w: %s: dirs.%s is %q, which is not a directory in this repository", ErrInvalid, FileName, n.key, n.dir)
		}
	}
	return d, nil
}

// For is Load for code that cannot return an error. It falls back to the
// conventional directories when the layout file is invalid; the root command
// has already refused to run in such a repository (see cmd/layout.go).
func For(root string) Dirs {
	d, err := Load(root)
	if err != nil {
		return Default()
	}
	return d
}

func parse(data []byte) (Dirs, error) {
	var f file
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return Dirs{}, err
	}
	d := f.Dirs
	for _, p := range []struct {
		dir *string
		def string
	}{{&d.Projects, DefaultProjects}, {&d.Images, DefaultImages}, {&d.HelmCharts, DefaultHelmCharts}} {
		*p.dir = strings.TrimSuffix(strings.TrimPrefix(*p.dir, "./"), "/")
		if *p.dir == "" {
			*p.dir = p.def
		}
	}
	return d, d.validate()
}

func (d Dirs) validate() error {
	all := d.named()
	for i, n := range all {
		if err := validateDir(n.dir); err != nil {
			return fmt.Errorf("dirs.%s: %w", n.key, err)
		}
		for _, o := range all[:i] {
			if within(n.dir, o.dir) || within(o.dir, n.dir) {
				return fmt.Errorf("dirs.%s (%q) and dirs.%s (%q) overlap; each needs a directory of its own", o.key, o.dir, n.key, n.dir)
			}
		}
	}
	return nil
}

func validateDir(dir string) error {
	if !dirRe.MatchString(dir) || path.Clean(dir) != dir || dir == "." || dir == ".." || strings.HasPrefix(dir, "../") {
		return fmt.Errorf("%q must be a path inside the repository, relative to its root, made of letters, digits, '-', '_', '.' and '/'", dir)
	}
	for _, r := range reservedDirs {
		if within(dir, r) {
			return fmt.Errorf("%q is reserved", dir)
		}
	}
	return nil
}

// within reports whether dir is parent or is below it.
func within(dir, parent string) bool {
	return dir == parent || strings.HasPrefix(dir, parent+"/")
}
