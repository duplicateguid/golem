// Package descriptor reads and writes golem-plugins.yaml, the file with which
// a plugin repository describes its plugins.
//
// The same document has two shapes. The one committed at the repository root
// lists each plugin's name, path, tag pattern and description. The one attached
// to a release adds the version, supported Golem range and platforms of the
// plugins built in that release.
package descriptor

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// FileName is the descriptor's file name, at a repository root and as a release
// asset.
const FileName = "golem-plugins.yaml"

const (
	apiVersion = "golem.udit.ca/v1"
	kind       = "PluginRepo"

	namePlaceholder    = "{name}"
	versionPlaceholder = "{version}"

	// yamlIndent is the indentation the descriptor is written with.
	yamlIndent = 2
)

// nameRe is what a plugin name may be: the allowlist installs apply to a
// manifest's name, since a described name becomes an install directory.
var nameRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9_-])?$`)

// Repo is a plugin repository's description.
type Repo struct {
	APIVersion string   `yaml:"apiVersion"`
	Kind       string   `yaml:"kind"`
	Plugins    []Plugin `yaml:"plugins"`
}

// Plugin is one plugin of a repository. Version, GolemVersion and Platforms
// are set only in a release descriptor.
type Plugin struct {
	Name             string   `yaml:"name"`
	Path             string   `yaml:"path"`
	TagPattern       string   `yaml:"tagPattern,omitempty"`
	ShortDescription string   `yaml:"shortDescription,omitempty"`
	Version          string   `yaml:"version,omitempty"`
	GolemVersion     string   `yaml:"golemVersion,omitempty"`
	Platforms        []string `yaml:"platforms,omitempty"`
}

// Parse reads one descriptor document. Unknown keys, a second document and
// invalid names, paths or tag patterns are errors. It is for a local file.
func Parse(data []byte) (*Repo, error) {
	return parse(data, true)
}

// ParseRemote reads a descriptor fetched from a repository or a release. It
// ignores unknown keys, so that a newer descriptor does not break an older gol,
// and is otherwise as strict as Parse. An apiVersion this gol does not know is
// reported before the rest of the document, whose shape it may have changed.
func ParseRemote(data []byte) (*Repo, error) {
	var header Repo
	// Only the apiVersion is wanted here: parse reports a broken document.
	_ = yaml.Unmarshal(data, &header)
	if header.APIVersion != "" && header.APIVersion != apiVersion {
		return nil, fmt.Errorf("invalid %s: %w", FileName, unsupportedAPIVersion(header.APIVersion))
	}
	return parse(data, false)
}

func unsupportedAPIVersion(version string) error {
	return fmt.Errorf("unsupported apiVersion %q, expected %q", version, apiVersion)
}

func parse(data []byte, knownFieldsOnly bool) (*Repo, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(knownFieldsOnly)

	var repo Repo
	if err := decoder.Decode(&repo); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("parsing %s: the file is empty", FileName)
		}
		return nil, fmt.Errorf("parsing %s: %w", FileName, err)
	}
	if err := decoder.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parsing %s: more than one YAML document", FileName)
	}
	if err := repo.validate(); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", FileName, err)
	}
	return &repo, nil
}

// Find returns the entry of the plugin called name. The pointer is into r.
func (r *Repo) Find(name string) (*Plugin, bool) {
	for i := range r.Plugins {
		if r.Plugins[i].Name == name {
			return &r.Plugins[i], true
		}
	}
	return nil, false
}

// Marshal renders r as a descriptor, filling in an empty apiVersion and kind.
// It refuses a descriptor Parse would reject.
func Marshal(r *Repo) ([]byte, error) {
	out := *r
	if out.APIVersion == "" {
		out.APIVersion = apiVersion
	}
	if out.Kind == "" {
		out.Kind = kind
	}
	if err := out.validate(); err != nil {
		return nil, fmt.Errorf("invalid %s: %w", FileName, err)
	}
	return encode(&out)
}

// encode renders v as YAML with the descriptor's indentation.
func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(yamlIndent)
	if err := encoder.Encode(v); err != nil {
		return nil, fmt.Errorf("encoding %s: %w", FileName, err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("encoding %s: %w", FileName, err)
	}
	return buf.Bytes(), nil
}

func (r *Repo) validate() error {
	if r.APIVersion != apiVersion {
		return unsupportedAPIVersion(r.APIVersion)
	}
	if r.Kind != kind {
		return fmt.Errorf("unsupported kind %q, expected %q", r.Kind, kind)
	}
	seen := make(map[string]bool, len(r.Plugins))
	for _, p := range r.Plugins {
		if err := p.validate(); err != nil {
			return err
		}
		if seen[p.Name] {
			return fmt.Errorf("plugin %q is listed twice", p.Name)
		}
		seen[p.Name] = true
	}
	return nil
}

func (p Plugin) validate() error {
	if !nameRe.MatchString(p.Name) || !filepath.IsLocal(p.Name) {
		return fmt.Errorf("plugin name %q is not a valid plugin name", p.Name)
	}
	if err := validatePath(p.Path); err != nil {
		return fmt.Errorf("plugin %q: %w", p.Name, err)
	}
	if err := validateTagPattern(p.TagPattern); err != nil {
		return fmt.Errorf("plugin %q: %w", p.Name, err)
	}
	return nil
}

// validatePath accepts a clean, slash-separated path that stays inside the
// repository; "." is a plugin at the repository root.
func validatePath(dir string) error {
	if !filepath.IsLocal(filepath.FromSlash(dir)) || strings.ContainsRune(dir, '\\') || path.Clean(dir) != dir {
		return fmt.Errorf("path %q must be a clean, slash-separated path inside the repository", dir)
	}
	return nil
}

// refForbidden are the sequences git refuses anywhere in a ref name ("@{" needs
// no entry: the brace check refuses it), and "#" and "%", which git allows but
// which would cut short or re-encode the API path the literal prefix of a
// pattern is put in.
var refForbidden = []string{"..", "//", "?", "*", "[", `\`, "~", "^", ":", "#", "%"}

// validateTagPattern accepts an empty pattern (the default applies) or one with
// a single {version}, no placeholder but {name} and {version}, and nothing a
// tag name cannot hold.
func validateTagPattern(pattern string) error {
	if pattern == "" {
		return nil
	}
	if strings.Count(pattern, versionPlaceholder) != 1 {
		return fmt.Errorf("tagPattern %q must contain %s exactly once", pattern, versionPlaceholder)
	}
	literal := strings.NewReplacer(namePlaceholder, "", versionPlaceholder, "").Replace(pattern)
	if strings.ContainsAny(literal, "{}") {
		return fmt.Errorf("tagPattern %q may only use the placeholders %s and %s",
			pattern, namePlaceholder, versionPlaceholder)
	}
	if strings.ContainsFunc(pattern, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return fmt.Errorf("tagPattern %q must not contain spaces or control characters", pattern)
	}
	return validateRefShape(pattern)
}

// validateRefShape applies git's ref name rules to the pattern as a tag would
// hold it, each placeholder standing for an ordinary word.
func validateRefShape(pattern string) error {
	ref := strings.NewReplacer(namePlaceholder, "x", versionPlaceholder, "x").Replace(pattern)
	for _, forbidden := range refForbidden {
		if strings.Contains(ref, forbidden) {
			return fmt.Errorf("tagPattern %q must not contain %q", pattern, forbidden)
		}
	}
	if strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "-") {
		return fmt.Errorf("tagPattern %q must not start with %q or %q", pattern, "/", "-")
	}
	if strings.HasSuffix(ref, "/") || strings.HasSuffix(ref, ".") {
		return fmt.Errorf("tagPattern %q must not end with %q or %q", pattern, "/", ".")
	}
	for _, component := range strings.Split(ref, "/") {
		if strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") {
			return fmt.Errorf("tagPattern %q has a component starting with %q or ending with %q",
				pattern, ".", ".lock")
		}
	}
	return nil
}
