// Package index reads the plugin index: the embedded seed, the plugin
// manager's index and the user's plugin-repos.yaml, merged by precedence
// (spec §1).
package index

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/charmbracelet/log"
)

// Layer names one index source.
type Layer string

// Track says how a repo's releases map to plugin versions (§1.4).
type Track string

// Layers, highest precedence first.
const (
	LayerSeed    Layer = "seed"
	LayerManager Layer = "manager"
	LayerUser    Layer = "user"
)

// Tracks.
const (
	TrackCore Track = "core"
	TrackOwn  Track = "own"
)

// File names under the config directory.
const (
	UserFileName         = "plugin-repos.yaml"
	FetchedManagerSubdir = "cache/plugin-repos"
	FetchedManagerName   = "manager-index.yaml"
)

//go:embed seed.yaml
var seedYAML []byte

// RepoEntry is one effective, merged index entry.
type RepoEntry struct {
	Repo, Description, TagPattern string
	Track                         Track
	Provides                      []string
	Layer                         Layer // highest-precedence layer that lists the repo
	Trusted                       bool  // built in: hooks run without asking (B5)
}

// LayerError reports a layer that could not be read; that layer is empty.
type LayerError struct {
	Layer Layer
	Path  string
	Err   error
}

func (e LayerError) Error() string {
	return fmt.Sprintf("plugin index %s layer %s: %v", e.Layer, e.Path, e.Err)
}

func (e LayerError) Unwrap() error { return e.Err }

// Index is the merged view of every layer.
type Index struct {
	entries []RepoEntry
	byRepo  map[string]int    // keyed by repoKey
	renames map[string]string // former repoKey to today's name, built-in entries only
	// builtInProvides holds, per repoKey, the names listed by the seed or the
	// shipped manager file. Lower layers never add to it.
	builtInProvides map[string]map[string]bool
	// ManagerSerial and ManagerSource describe the manager layer in use
	// (nil when the layer is absent or broken).
	ManagerSerial *int
	ManagerSource *Source
}

// Load reads the seed, the manager layer (managerIndexPath, the shipped file
// of the active plugin-manager version, "" when it is not installed, plus
// the fetched copy under configDir when its serial is higher) and the user
// layer. A broken manager or user layer is empty and reported in the
// returned errors; the caller prints one warning per error.
func Load(configDir, managerIndexPath string) (*Index, []LayerError) {
	ix := &Index{
		byRepo:          map[string]int{},
		renames:         map[string]string{},
		builtInProvides: map[string]map[string]bool{},
	}
	seed, err := Parse(seedYAML, LayerSeed)
	if err != nil {
		// A unit test parses the seed; reaching this is a build defect.
		panic(fmt.Sprintf("embedded plugin index seed is invalid: %v", err))
	}
	ix.add(seed, LayerSeed, nil)
	ix.addBuiltIn(seed)

	var errs []LayerError
	manager, shipped, mErrs := loadManager(configDir, managerIndexPath, seed)
	errs = append(errs, mErrs...)
	if manager != nil {
		ix.ManagerSerial, ix.ManagerSource = manager.Serial, manager.Source
		ix.add(manager, LayerManager, repoSet(shipped))
		ix.addBuiltIn(shipped)
		ix.warnIgnoredRenames(manager)
	}

	userPath := filepath.Join(configDir, UserFileName)
	user, err := readFile(userPath, LayerUser)
	if err != nil {
		errs = append(errs, LayerError{Layer: LayerUser, Path: userPath, Err: err})
	}
	ix.add(user, LayerUser, nil)
	return ix, errs
}

// readFile returns nil, nil when the file does not exist.
func readFile(path string, layer Layer) (*File, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(data, layer)
}

// loadManager picks the shipped file or the fetched copy with the higher
// serial, and returns the shipped file beside it: only its entries are built
// in (§1.3, §1.9). A shipped file whose renames clash with the seed is broken.
func loadManager(configDir, shippedPath string, seed *File) (chosen, shipped *File, errs []LayerError) {
	if shippedPath == "" {
		return nil, nil, nil
	}
	shipped, err := readFile(shippedPath, LayerManager)
	if err != nil {
		return nil, nil, []LayerError{{Layer: LayerManager, Path: shippedPath, Err: err}}
	}
	if shipped == nil {
		return nil, nil, nil
	}
	if err := checkRenames(seed, shipped); err != nil {
		return nil, nil, []LayerError{{Layer: LayerManager, Path: shippedPath, Err: err}}
	}
	fetchedPath := filepath.Join(configDir, FetchedManagerSubdir, FetchedManagerName)
	fetched, err := readFile(fetchedPath, LayerManager)
	if err != nil {
		return shipped, shipped, []LayerError{{Layer: LayerManager, Path: fetchedPath, Err: err}}
	}
	if fetched != nil && serialOf(fetched) > serialOf(shipped) {
		return fetched, shipped, nil
	}
	return shipped, shipped, nil
}

func repoSet(f *File) map[string]bool {
	set := make(map[string]bool, len(f.Repos))
	for _, e := range f.Repos {
		set[repoKey(e.Repo)] = true
	}
	return set
}

// addBuiltIn records the listed and former names of a built-in file's
// entries. The first claim of a former name wins.
func (ix *Index) addBuiltIn(f *File) {
	for _, e := range f.Repos {
		key := repoKey(e.Repo)
		if ix.builtInProvides[key] == nil {
			ix.builtInProvides[key] = map[string]bool{}
		}
		for _, p := range e.Provides {
			ix.builtInProvides[key][p] = true
		}
		for _, old := range e.Formerly {
			if _, ok := ix.renames[repoKey(old)]; !ok {
				ix.renames[repoKey(old)] = e.Repo
			}
		}
	}
}

// warnIgnoredRenames reports formerly on entries that are not built in.
func (ix *Index) warnIgnoredRenames(f *File) {
	for _, e := range f.Repos {
		if len(e.Formerly) > 0 && !ix.Trusted(e.Repo) {
			log.Warn("ignoring formerly on a plugin repo that is not built in", "repo", e.Repo)
		}
	}
}

func serialOf(f *File) int {
	if f.Serial == nil {
		return 0
	}
	return *f.Serial
}

// add merges one layer into the index. Layers are added highest precedence
// first, so an existing entry keeps its fields; empty fields are filled,
// provides lists are unioned.
func (ix *Index) add(f *File, layer Layer, trusted map[string]bool) {
	if f == nil {
		return
	}
	builtIn := layer == LayerSeed
	for _, raw := range f.Repos {
		key := repoKey(raw.Repo)
		trust := builtIn || trusted[key]
		i, ok := ix.byRepo[key]
		if !ok {
			ix.byRepo[key] = len(ix.entries)
			ix.entries = append(ix.entries, RepoEntry{
				Repo: raw.Repo, Description: raw.Description, TagPattern: raw.TagPattern,
				Track: raw.Track, Provides: slices.Clone(raw.Provides), Layer: layer, Trusted: trust,
			})
			continue
		}
		ix.entries[i].merge(raw, layer, trust)
	}
}

func (e *RepoEntry) merge(raw rawEntry, layer Layer, trust bool) {
	if raw.Track != e.Track || raw.TagPattern != e.TagPattern {
		log.Debug("ignoring conflicting plugin index fields from a lower layer",
			"repo", e.Repo, "layer", layer, "track", raw.Track, "tagPattern", raw.TagPattern)
	}
	if e.Description == "" {
		e.Description = raw.Description
	}
	for _, p := range raw.Provides {
		if !slices.Contains(e.Provides, p) {
			e.Provides = append(e.Provides, p)
		}
	}
	e.Trusted = e.Trusted || trust
}

// Seed returns the embedded seed's entries alone, with no other layer read.
func Seed() []RepoEntry {
	ix := &Index{byRepo: map[string]int{}}
	seed, err := Parse(seedYAML, LayerSeed)
	if err != nil {
		panic(fmt.Sprintf("embedded plugin index seed is invalid: %v", err))
	}
	ix.add(seed, LayerSeed, nil)
	return ix.Repos()
}

// Repos returns every effective entry, in layer order, then file order.
func (ix *Index) Repos() []RepoEntry {
	out := make([]RepoEntry, len(ix.entries))
	for i, e := range ix.entries {
		e.Provides = slices.Clone(e.Provides)
		out[i] = e
	}
	return out
}

// CurrentRepo maps a former name of a built-in repo to its name today. Any
// other repo is returned unchanged with renamed false.
func (ix *Index) CurrentRepo(repo string) (current string, renamed bool) {
	if to, ok := ix.renames[repoKey(repo)]; ok {
		return to, true
	}
	return repo, false
}

// Repo returns the effective entry for repo, in any casing.
func (ix *Index) Repo(repo string) (RepoEntry, bool) {
	i, ok := ix.byRepo[repoKey(repo)]
	if !ok {
		return RepoEntry{}, false
	}
	e := ix.entries[i]
	e.Provides = slices.Clone(e.Provides)
	return e, true
}

// Trusted reports whether repo is built in (hooks run without asking).
func (ix *Index) Trusted(repo string) bool {
	e, ok := ix.Repo(repo)
	return ok && e.Trusted
}
