// Package layout says where a repository keeps its projects, container images
// and Helm charts. The names are a convention, and a repository that deviates
// from it says so in a .golem.yaml file at its root:
//
//	dirs:
//	  projects: apps
//	  images: docker
//	  helm-charts: deploy/charts
//
// The same file lists the paths a security scan of the repository skips, in
// addition to those of the user config and the ones golem works out itself
// (internal/scanpaths):
//
//	scan:
//	  exclude:
//	    - testdata/vulnerable-app
//
// It also says what the CI variant keeps of the build stats on the stats branch
// (detail, full by default) and what it draws on its card (card, summary by
// default):
//
//	stats:
//	  ci:
//	    detail: full
//	    card: summary
//
// The file is not called .golem because that is the directory holding a
// workspace's plugin declaration and lock (internal/plugin/workspace).
package layout

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// FileName is the layout file at the root of a repository.
const FileName = ".golem.yaml"

// ScanExcludeKey is the key of the paths a security scan skips, in the layout
// file and in the user config alike.
const ScanExcludeKey = "scan.exclude"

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
// taskfiles and workflow steps unquoted, so it is an allow-list,
// and no segment may start with a hyphen, which would read as a flag.
var dirRe = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.-]*(/[A-Za-z0-9_.][A-Za-z0-9_.-]*)*$`)

// driveRe matches a Windows drive prefix, which is absolute there and must be
// refused on every platform.
var driveRe = regexp.MustCompile(`^[A-Za-z]:`)

// ErrInvalid is a layout file that cannot be used.
var ErrInvalid = errors.New("invalid repository layout")

// Dirs are a repository's source directories: slash-separated paths relative to
// its root, with no trailing slash.
type Dirs struct {
	Projects   string `yaml:"projects"`
	Images     string `yaml:"images"`
	HelmCharts string `yaml:"helm-charts"`
}

// StatsLevel is how much of the build stats the CI variant keeps or draws.
type StatsLevel string

// The values of stats.ci.detail and stats.ci.card.
const (
	// StatsSummary keeps counts only, or draws the short card.
	StatsSummary StatsLevel = "summary"
	// StatsFull also keeps each finding, or draws every section.
	StatsFull StatsLevel = "full"
)

// StatsCI is what the layout file says about the stats of the CI variant.
type StatsCI struct {
	// Detail is what the stats branch keeps.
	Detail StatsLevel `yaml:"detail"`
	// Card is what stats.svg draws.
	Card StatsLevel `yaml:"card"`
}

// file is the content of FileName.
type file struct {
	Dirs  Dirs        `yaml:"dirs"`
	Scan  scan        `yaml:"scan"`
	Stats statsConfig `yaml:"stats"`
}

// scan is the part of the file that concerns security scans.
type scan struct {
	Exclude []string `yaml:"exclude"`
}

// statsConfig is the part of the file that concerns build stats.
type statsConfig struct {
	CI StatsCI `yaml:"ci"`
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
	f, err := loadFile(root)
	return f.Dirs, err
}

// ScanExcludes returns the scan.exclude entries of the repository at root:
// slash-separated paths relative to it, with no trailing slash. They are names,
// not patterns, and need not exist. A repository without a layout file has none.
func ScanExcludes(root string) ([]string, error) {
	f, err := loadFile(root)
	return f.Scan.Exclude, err
}

// StatsCIOptions returns stats.ci of the repository at root. A repository without
// a layout file, or whose file leaves a key unset or empty, has that key's
// default: StatsFull for Detail and StatsSummary for Card.
func StatsCIOptions(root string) (StatsCI, error) {
	f, err := loadFile(root)
	if err != nil {
		return StatsCI{}, err
	}
	return StatsCI{
		Detail: cmp.Or(f.Stats.CI.Detail, StatsFull),
		Card:   cmp.Or(f.Stats.CI.Card, StatsSummary),
	}, nil
}

// loadFile reads and validates the layout file of the repository at root.
func loadFile(root string) (file, error) {
	for _, name := range misnamedFiles {
		if info, err := os.Lstat(filepath.Join(root, name)); err == nil && !info.IsDir() {
			return file{}, fmt.Errorf("%w: found a file named %s; the layout file is %s", ErrInvalid, name, FileName)
		}
	}
	data, err := os.ReadFile(filepath.Join(root, FileName))
	if errors.Is(err, fs.ErrNotExist) {
		return file{Dirs: Default()}, nil
	}
	if err != nil {
		return file{}, fmt.Errorf("%w: reading %s: %w", ErrInvalid, FileName, err)
	}
	f, err := parse(data)
	if err != nil {
		return file{}, fmt.Errorf("%w: %s: %w", ErrInvalid, FileName, err)
	}
	return f, nil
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

func parse(data []byte) (file, error) {
	var f file
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return file{}, err
	}
	d := &f.Dirs
	for _, p := range []struct {
		dir *string
		def string
	}{{&d.Projects, DefaultProjects}, {&d.Images, DefaultImages}, {&d.HelmCharts, DefaultHelmCharts}} {
		*p.dir = strings.TrimSuffix(strings.TrimPrefix(*p.dir, "./"), "/")
		if *p.dir == "" {
			*p.dir = p.def
		}
	}
	if err := d.validate(); err != nil {
		return file{}, err
	}
	if err := f.Scan.normalize(); err != nil {
		return file{}, err
	}
	if err := f.Stats.CI.validate(); err != nil {
		return file{}, err
	}
	return f, nil
}

// validate accepts, for each key on its own, no value and the known ones.
func (c StatsCI) validate() error {
	for _, k := range []struct {
		name  string
		level StatsLevel
	}{{"detail", c.Detail}, {"card", c.Card}} {
		switch k.level {
		case "", StatsSummary, StatsFull:
		default:
			return fmt.Errorf("stats.ci.%s: %q is not a known value; use %q or %q", k.name, k.level, StatsSummary, StatsFull)
		}
	}
	return nil
}

// normalize strips stray slashes from the entries and validates them.
func (s scan) normalize() error {
	for i, entry := range s.Exclude {
		normalized, err := NormalizeScanExclude(entry)
		if err != nil {
			return fmt.Errorf("%s[%d]: %w", ScanExcludeKey, i, err)
		}
		s.Exclude[i] = normalized
	}
	return nil
}

// NormalizeScanExclude strips stray slashes from one entry of ScanExcludeKey and
// validates it.
func NormalizeScanExclude(entry string) (string, error) {
	entry = strings.TrimSuffix(strings.TrimPrefix(entry, "./"), "/")
	if err := validateScanExclude(entry); err != nil {
		return "", err
	}
	return entry, nil
}

// validateScanExclude accepts a path strictly below the repository root. Unlike
// a source directory it may hold any name a file can have, so only text that
// would be read as something other than one path is refused: a wildcard, a
// Windows separator or drive, and control characters.
func validateScanExclude(entry string) error {
	if !filepath.IsLocal(entry) || path.Clean(entry) != entry || entry == "." || driveRe.MatchString(entry) {
		return fmt.Errorf("%q must be a path inside the repository, relative to its root", entry)
	}
	if strings.ContainsAny(entry, `*?\`) || strings.ContainsFunc(entry, unicode.IsControl) {
		return fmt.Errorf("%q must be a plain path with '/' separators; patterns are not supported", entry)
	}
	return nil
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
