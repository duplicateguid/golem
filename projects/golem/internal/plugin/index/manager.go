package index

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// The manager layer is the index the plugin manager ships, plus a newer copy
// fetched from its source (spec §1.3). Which of it is built in is decided here
// (§1.9): the shipped file only when the plugin manager came from a seed repo,
// the fetched copy never.

const (
	// ManagerFileName is the index file the plugin manager ships.
	ManagerFileName = "golem-plugin-index.yaml"

	// installRecordName and gitDirName are read beside the shipped file to
	// tell how the plugin manager was installed.
	installRecordName = "plugin.yaml"
	gitDirName        = ".git"

	installRelease = "release"
	installSource  = "git"
)

// repoURLPrefixes are the spellings of a GitHub repo URL that are read as
// naming that repo. Anything else confers nothing.
var repoURLPrefixes = []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"}

var (
	errGitCheckout   = errors.New("it is a git checkout")
	errNotSeedRepo   = errors.New("it was not installed from a built-in repo")
	errNoSourceBuild = errors.New("it was not installed from a release or from source")
)

// loadManager adds the manager layer of the plugin manager whose shipped index
// is shippedPath, "" when none is installed.
func (ix *Index) loadManager(configDir, shippedPath string, seed *File) []LayerError {
	if shippedPath == "" {
		return nil
	}
	broken := func(err error) []LayerError {
		return []LayerError{{Layer: LayerManager, Path: shippedPath, Err: err}}
	}
	shipped, err := readFile(shippedPath, LayerManager)
	if err != nil {
		return broken(err)
	}
	if shipped == nil {
		return nil
	}
	if err := checkRenames(seed, shipped); err != nil {
		return broken(err)
	}
	ix.ManagerSerial = shipped.Serial

	if reason := untrustedInstall(filepath.Dir(shippedPath), seed); reason != nil {
		ix.add(shipped, LayerManager, false)
		ix.warnIgnoredRenames(shipped)
		return []LayerError{{
			Layer: LayerManager, Path: shippedPath, Warning: true,
			Err: fmt.Errorf("none of its repos is built in, and no newer copy is fetched: "+
				"the plugin manager is not trusted as %w", reason),
		}}
	}

	ix.ManagerSource, ix.shippedSerial = shipped.Source, serialOf(shipped)
	ix.add(shipped, LayerManager, true)
	ix.addBuiltIn(shipped)
	ix.warnIgnoredRenames(shipped)
	return ix.loadFetched(filepath.Join(configDir, FetchedManagerSubdir, FetchedManagerName), shipped)
}

// loadFetched overlays the fetched copy at path when its serial is higher than
// the shipped file's.
func (ix *Index) loadFetched(path string, shipped *File) []LayerError {
	fetched, err := readWith(path, parseFetched)
	if err != nil {
		return []LayerError{{Layer: LayerManager, Path: path, Err: err}}
	}
	if fetched == nil || serialOf(fetched) <= serialOf(shipped) {
		return nil
	}
	ix.ManagerSerial = fetched.Serial
	ix.overlay(fetched)
	ix.warnIgnoredRenames(fetched)
	if fetched.Source == nil || (shipped.Source != nil && *fetched.Source == *shipped.Source) {
		return nil
	}
	return []LayerError{{
		Layer: LayerManager, Path: path, Warning: true,
		Err: errors.New("the source of a fetched copy is ignored; the shipped file's is used"),
	}}
}

// overlay merges a fetched copy over what is already listed: it adds names to
// a listed repo and lists new repos, which are not built in. Every other field
// of a listed repo stays as it was (§1.9 points 2 and 3).
func (ix *Index) overlay(f *File) {
	for _, raw := range f.Repos {
		if i, ok := ix.byRepo[repoKey(raw.Repo)]; ok {
			ix.entries[i].addProvides(raw.Provides)
			continue
		}
		ix.append(raw, LayerManager, false)
	}
}

// installRecord is the part of an installed plugin's plugin.yaml that says
// where it came from.
type installRecord struct {
	Source struct {
		Type string `yaml:"type"`
		URL  string `yaml:"url"`
	} `yaml:"source"`
}

// untrustedInstall says why the plugin manager installed in dir does not make
// its shipped index built in, nil when it does: it has to be a release or a
// source install of a seed repo (§1.9 point 5). What cannot be established
// counts against it.
func untrustedInstall(dir string, seed *File) error {
	// A clone tracks its own plugin.yaml, so whoever writes the repo writes
	// what it says of its source. No install gol makes from a seed repo has one.
	if _, err := os.Lstat(filepath.Join(dir, gitDirName)); !errors.Is(err, fs.ErrNotExist) {
		return errGitCheckout
	}
	data, err := os.ReadFile(filepath.Join(dir, installRecordName))
	if err != nil {
		return fmt.Errorf("its install record cannot be read: %w", err)
	}
	var rec installRecord
	if err := yaml.Unmarshal(data, &rec); err != nil {
		return fmt.Errorf("its install record cannot be read: %w", err)
	}
	if rec.Source.Type != installRelease && rec.Source.Type != installSource {
		return errNoSourceBuild
	}
	if !namesSeedRepo(rec.Source.URL, seed) {
		return errNotSeedRepo
	}
	return nil
}

// namesSeedRepo reports whether url is the URL of a seed repo, under its name
// today or a former one. Only the seed's former names count: the file being
// judged must not be able to vouch for where it came from.
func namesSeedRepo(url string, seed *File) bool {
	// GitHub names are ASCII; folding other letters could make two differ
	// that GitHub tells apart.
	if strings.IndexFunc(url, func(r rune) bool { return r > unicode.MaxASCII }) >= 0 {
		return false
	}
	got := strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(url), "/"), ".git")
	for _, e := range seed.Repos {
		for _, repo := range append([]string{e.Repo}, e.Formerly...) {
			if slices.ContainsFunc(repoURLPrefixes, func(prefix string) bool {
				return got == prefix+repoKey(repo)
			}) {
				return true
			}
		}
	}
	return false
}
