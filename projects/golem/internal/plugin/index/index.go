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
	"strings"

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
	// LayerWorkspace is the repos a workspace's declaration names, added for
	// that workspace only and below every other layer.
	LayerWorkspace Layer = "workspace"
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
	// Warning: the layer was read and is in use; Err says what of it is not.
	Warning bool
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
	reserved        map[string]bool // the seed's reservedNames
	// ManagerSerial describes the manager layer in use (nil when the layer is
	// absent or broken). ManagerSource is where a newer copy is fetched from,
	// set only when the shipped file is built in.
	ManagerSerial *int
	ManagerSource *Source
	// shippedSerial is what a fetched copy has to exceed.
	shippedSerial int
}

// Load reads the seed, the manager layer (managerIndexPath, the shipped file
// of the active plugin-manager version, "" when it is not installed, plus
// the fetched copy under configDir when its serial is higher) and the user
// layer. A broken manager or user layer is empty and reported in the
// returned errors; the caller prints one warning per error. An error marked
// Warning reports a layer that is in use.
//
// The manager layer is built in only if the install record beside
// managerIndexPath says the plugin manager came from a seed repo (§1.9).
func Load(configDir, managerIndexPath string) (*Index, []LayerError) {
	ix, seed := seeded()
	errs := ix.loadManager(configDir, managerIndexPath, seed)

	userPath := filepath.Join(configDir, UserFileName)
	user, err := readFile(userPath, LayerUser)
	if err != nil {
		errs = append(errs, LayerError{Layer: LayerUser, Path: userPath, Err: err})
	}
	ix.add(user, LayerUser, false)
	return ix, errs
}

// seeded returns an index holding the embedded seed alone, and the seed.
func seeded() (*Index, *File) {
	ix := &Index{
		byRepo:          map[string]int{},
		renames:         map[string]string{},
		builtInProvides: map[string]map[string]bool{},
		reserved:        map[string]bool{},
	}
	seed, err := Parse(seedYAML, LayerSeed)
	if err != nil {
		// A unit test parses the seed; reaching this is a build defect.
		panic(fmt.Sprintf("embedded plugin index seed is invalid: %v", err))
	}
	ix.add(seed, LayerSeed, true)
	ix.addBuiltIn(seed)
	for _, name := range seed.ReservedNames {
		ix.reserved[strings.ToLower(name)] = true
	}
	return ix, seed
}

// readFile returns nil, nil when the file does not exist.
func readFile(path string, layer Layer) (*File, error) {
	return readWith(path, func(data []byte) (*File, error) { return Parse(data, layer) })
}

// readWith is [readFile] with the given decoder.
func readWith(path string, decode func([]byte) (*File, error)) (*File, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decode(data)
}

// Reserved reports whether name is a first-party name, which an index lookup
// gives to built-in repos alone. Case does not count: on some filesystems two
// names that differ only in it are one plugin directory.
func (ix *Index) Reserved(name string) bool { return ix.reserved[strings.ToLower(name)] }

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

// add merges one layer into the index, its entries built in when trusted.
// Layers are added highest precedence first, so an existing entry keeps its
// fields; empty fields are filled, provides lists are unioned.
func (ix *Index) add(f *File, layer Layer, trusted bool) {
	if f == nil {
		return
	}
	for _, raw := range f.Repos {
		i, ok := ix.byRepo[repoKey(raw.Repo)]
		if !ok {
			ix.append(raw, layer, trusted)
			continue
		}
		ix.entries[i].merge(raw, layer, trusted)
	}
}

// append lists a repo no earlier layer does.
func (ix *Index) append(raw rawEntry, layer Layer, trusted bool) {
	ix.byRepo[repoKey(raw.Repo)] = len(ix.entries)
	ix.entries = append(ix.entries, RepoEntry{
		Repo: raw.Repo, Description: raw.Description, TagPattern: raw.TagPattern,
		Track: raw.Track, Provides: slices.Clone(raw.Provides), Layer: layer, Trusted: trusted,
	})
}

// addProvides unions names into the entry's list.
func (e *RepoEntry) addProvides(names []string) {
	for _, p := range names {
		if !slices.Contains(e.Provides, p) {
			e.Provides = append(e.Provides, p)
		}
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
	e.addProvides(raw.Provides)
	e.Trusted = e.Trusted || trust
}

// WithWorkspaceRepos is a copy of the index with repos, as a workspace's
// declaration names them, added as one more layer (§8.9). The layer ranks
// below every other, is never built in, and so can never satisfy a reserved
// name; a repo another layer already lists keeps that layer's entry. The
// receiver is not changed, so the repos stay with the workspace that named
// them.
func (ix *Index) WithWorkspaceRepos(repos []string) *Index {
	cp := *ix
	cp.entries = slices.Clone(ix.entries)
	cp.byRepo = make(map[string]int, len(ix.byRepo)+len(repos))
	for k, v := range ix.byRepo {
		cp.byRepo[k] = v
	}
	for _, repo := range repos {
		if _, ok := cp.byRepo[repoKey(repo)]; ok {
			continue
		}
		cp.append(rawEntry{Repo: repo}, LayerWorkspace, false)
	}
	return &cp
}

// Seed returns the embedded seed's entries alone, with no other layer read.
func Seed() []RepoEntry {
	ix, _ := seeded()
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
