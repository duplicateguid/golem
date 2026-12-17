package index

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Format constants for every index file (spec §1.1).
const (
	APIVersion = "golem.udit.ca/v1"
	Kind       = "PluginIndex"

	// DefaultTagPattern is the tag pattern of a repo that does not set one (§1.4).
	DefaultTagPattern = "plugins/{name}/{version}"

	namePlaceholder    = "{name}"
	versionPlaceholder = "{version}"

	serialKey   = "serial"
	sourceKey   = "source"
	formerlyKey = "formerly"
	reservedKey = "reservedNames"
)

var (
	repoNameRe = regexp.MustCompile(`^[A-Za-z0-9](?:-?[A-Za-z0-9]){0,38}/[A-Za-z0-9._-]+$`)

	// pluginNameRe mirrors the installer's rule of the same name; this
	// package cannot import internal/plugin, which imports it.
	pluginNameRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9_-])?$`)

	// tagLiteralRe is what a tagPattern may hold besides its placeholders.
	tagLiteralRe = regexp.MustCompile(`^[A-Za-z0-9._/-]*$`)
)

// Source says where a newer copy of the manager layer can be fetched (§1.3).
type Source struct {
	Repo string `yaml:"repo"`
	Path string `yaml:"path"`
	Ref  string `yaml:"ref"`
}

type rawEntry struct {
	Repo        string   `yaml:"repo"`
	Track       Track    `yaml:"track"`
	Provides    []string `yaml:"provides"`
	TagPattern  string   `yaml:"tagPattern"`
	Description string   `yaml:"description"`
	Formerly    []string `yaml:"formerly"`
}

// File is one parsed index file.
type File struct {
	APIVersion string     `yaml:"apiVersion"`
	Kind       string     `yaml:"kind"`
	Serial     *int       `yaml:"serial"`
	Source     *Source    `yaml:"source"`
	Repos      []rawEntry `yaml:"repos"`
	// ReservedNames are the plugin names only a built-in repo is looked up
	// for. Only the seed has them.
	ReservedNames []string `yaml:"reservedNames"`
}

// Parse decodes an index file strictly for the given layer. Unknown keys, a
// second document, a wrong apiVersion or kind, an invalid or repeated entry, a
// formerly naming a listed repo, reservedNames outside the seed, serial/source
// outside the manager layer and formerly in the user layer (even when empty)
// are errors.
func Parse(data []byte, layer Layer) (*File, error) {
	return parse(data, layer, true)
}

// parseFetched decodes a fetched copy of the manager layer as [Parse] does,
// but passes over keys it does not know, so that a newer index does not break
// an older gol.
func parseFetched(data []byte) (*File, error) {
	return parse(data, LayerManager, false)
}

func parse(data []byte, layer Layer, strict bool) (*File, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(strict)
	var f File
	if err := dec.Decode(&f); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("empty index file")
		}
		return nil, err
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return nil, errors.New("only one YAML document is allowed")
	}
	if strict {
		if err := checkLayerKeys(data, layer); err != nil {
			return nil, err
		}
	}
	if err := f.validate(layer); err != nil {
		return nil, err
	}
	if err := checkRenames(&f); err != nil {
		return nil, err
	}
	return &f, nil
}

// checkLayerKeys rejects keys a layer may not have, by presence: an empty or
// null value decodes like an absent one.
func checkLayerKeys(data []byte, layer Layer) error {
	if layer == LayerSeed {
		return checkAbsent(data, LayerManager, serialKey, sourceKey)
	}
	if err := checkAbsent(data, LayerSeed, reservedKey); err != nil || layer == LayerManager {
		return err
	}
	if err := checkAbsent(data, LayerManager, serialKey, sourceKey); err != nil {
		return err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	repos, _ := doc["repos"].([]any)
	for i, r := range repos {
		entry, _ := r.(map[string]any)
		if _, ok := entry[formerlyKey]; ok {
			return fmt.Errorf("repos[%d]: %s is not allowed in the %s layer", i, formerlyKey, LayerUser)
		}
	}
	return nil
}

// checkAbsent rejects keys that only the owner layer may have.
func checkAbsent(data []byte, owner Layer, keys ...string) error {
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	for _, key := range keys {
		if _, ok := doc[key]; ok {
			return fmt.Errorf("%s is only allowed in the %s layer", key, owner)
		}
	}
	return nil
}

// checkRenames rejects a formerly naming a repo the same set lists as current.
func checkRenames(files ...*File) error {
	current := map[string]bool{}
	for _, f := range files {
		for _, e := range f.Repos {
			current[repoKey(e.Repo)] = true
		}
	}
	for _, f := range files {
		for _, e := range f.Repos {
			for _, old := range e.Formerly {
				if current[repoKey(old)] {
					return fmt.Errorf("%s: %q is listed as a current repo", formerlyKey, old)
				}
			}
		}
	}
	return nil
}

func (f *File) validate(layer Layer) error {
	if f.APIVersion != APIVersion {
		return fmt.Errorf("apiVersion must be %q, got %q", APIVersion, f.APIVersion)
	}
	if f.Kind != Kind {
		return fmt.Errorf("kind must be %q, got %q", Kind, f.Kind)
	}
	if err := f.validateOrigin(); err != nil {
		return err
	}
	if err := validateNames(reservedKey, f.ReservedNames); err != nil {
		return err
	}
	seen := make(map[string]bool, len(f.Repos))
	for i := range f.Repos {
		e := &f.Repos[i]
		if err := e.normalise(); err != nil {
			return fmt.Errorf("repos[%d]: %w", i, err)
		}
		if seen[repoKey(e.Repo)] {
			return fmt.Errorf("repos[%d]: repo %q is listed more than once", i, e.Repo)
		}
		seen[repoKey(e.Repo)] = true
	}
	return nil
}

// validateOrigin checks the values of serial and source.
func (f *File) validateOrigin() error {
	if f.Serial != nil && *f.Serial < 1 {
		return fmt.Errorf("serial must be at least 1, got %d", *f.Serial)
	}
	if f.Source == nil {
		return nil
	}
	if err := f.Source.validate(); err != nil {
		return fmt.Errorf("source: %w", err)
	}
	return nil
}

func (s *Source) validate() error {
	if err := validateRepoName(s.Repo); err != nil {
		return err
	}
	if s.Path == "." || s.Path != path.Clean(s.Path) || !filepath.IsLocal(s.Path) {
		return fmt.Errorf("path %q must be a clean relative path without a %q element", s.Path, "..")
	}
	if s.Ref == "" {
		return errors.New("ref must not be empty")
	}
	return nil
}

// repoKey is the identity of a repo: GitHub names are case-insensitive.
func repoKey(repo string) string { return strings.ToLower(repo) }

func validateRepoName(repo string) error {
	_, name, _ := strings.Cut(repo, "/")
	if !repoNameRe.MatchString(repo) || name == "." || name == ".." {
		return fmt.Errorf("repo %q is not owner/name", repo)
	}
	return nil
}

func (e *rawEntry) normalise() error {
	if err := validateRepoName(e.Repo); err != nil {
		return err
	}
	switch e.Track {
	case "":
		e.Track = TrackOwn
	case TrackCore, TrackOwn:
	default:
		return fmt.Errorf("track %q must be %q or %q", e.Track, TrackCore, TrackOwn)
	}
	if e.TagPattern == "" {
		e.TagPattern = DefaultTagPattern
	}
	if err := validateTagPattern(e.TagPattern); err != nil {
		return err
	}
	if err := validateNames("provides", e.Provides); err != nil {
		return err
	}
	return validateFormerly(e.Formerly)
}

func validateTagPattern(pattern string) error {
	rest := strings.ReplaceAll(pattern, namePlaceholder, "")
	rest = strings.ReplaceAll(rest, versionPlaceholder, "")
	if strings.Count(pattern, versionPlaceholder) != 1 {
		return fmt.Errorf("tagPattern %q needs exactly one %s", pattern, versionPlaceholder)
	}
	if !tagLiteralRe.MatchString(rest) || strings.Contains(pattern, "..") {
		return fmt.Errorf("tagPattern %q may hold only %s, %s, letters, digits, '.', '_', '-', '/' and no %q",
			pattern, namePlaceholder, versionPlaceholder, "..")
	}
	return nil
}

// validateNames checks the plugin names listed under key.
func validateNames(key string, names []string) error {
	seen := make(map[string]bool, len(names))
	for _, n := range names {
		if !pluginNameRe.MatchString(n) || !filepath.IsLocal(n) {
			return fmt.Errorf("%s: %q is not a valid plugin name", key, n)
		}
		if seen[n] {
			return fmt.Errorf("%s: %q is listed more than once", key, n)
		}
		seen[n] = true
	}
	return nil
}

func validateFormerly(names []string) error {
	for _, n := range names {
		if err := validateRepoName(n); err != nil {
			return fmt.Errorf("%s: %w", formerlyKey, err)
		}
	}
	return nil
}
