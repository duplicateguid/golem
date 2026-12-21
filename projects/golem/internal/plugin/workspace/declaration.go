package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"

	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
)

// KindDeclaration is the kind of .golem/plugins.yaml.
const KindDeclaration = "WorkspacePlugins"

const (
	keyVersion      = "version"
	keyRepo         = "repo"
	errFmtDuplicate = "%q is given twice"
	// errPlainKeys refuses an alias or a complex key, whose text is not what it
	// names.
	errPlainKeys = "keys must be plain text, not aliases or structures"
)

// ErrInvalidDeclaration is a .golem/plugins.yaml that cannot be used.
var ErrInvalidDeclaration = errors.New("invalid workspace plugin declaration")

// nameRe is a plugin name (§4.9 ruling 5).
var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// ValidateName refuses text that is not a plugin name (§4.9 ruling 5); the
// error wraps [store.ErrInvalidName].
func ValidateName(name string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("%w %q: a plugin name is lower-case letters, digits and '-'", store.ErrInvalidName, name)
	}
	return nil
}

// Declared is one plugin a workspace declares.
type Declared struct {
	Name  string
	Range vrange.Range
	// Repo is the repo to take it from, "" to resolve the name through the
	// plugin index's built-in repos.
	Repo string
}

// Declaration is a parsed .golem/plugins.yaml.
type Declaration struct {
	Plugins map[string]Declared
	// Repos are the repos the workspace says it needs; they are not added to
	// the user's index.
	Repos []string
	// SHA256 is the digest of the file's bytes, which the lock records.
	SHA256 string
}

// Names lists the declared plugins, sorted.
func (d *Declaration) Names() []string {
	out := make([]string, 0, len(d.Plugins))
	for name := range d.Plugins {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// ReadDeclaration reads and checks the declaration of w.
func ReadDeclaration(w Workspace) (*Declaration, error) {
	data, err := readKind(w.DeclarationPath(), ErrInvalidDeclaration)
	if err != nil {
		return nil, err
	}
	d, err := ParseDeclaration(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", w.DeclarationPath(), err)
	}
	return d, nil
}

type rawDeclaration struct {
	APIVersion string    `yaml:"apiVersion"`
	Kind       string    `yaml:"kind"`
	Plugins    yaml.Node `yaml:"plugins"`
	Repos      []string  `yaml:"repos"`
}

// ParseDeclaration reads a declaration's bytes. Every name, range and repo is
// checked; an unknown key is an error.
func ParseDeclaration(data []byte) (*Declaration, error) {
	var raw rawDeclaration
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidDeclaration, err)
	}
	if err := checkHeader(raw.APIVersion, raw.Kind, KindDeclaration); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidDeclaration, err)
	}
	d := &Declaration{Plugins: map[string]Declared{}, SHA256: Digest(data)}
	if err := d.readPlugins(&raw.Plugins); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidDeclaration, err)
	}
	for _, repo := range raw.Repos {
		if err := index.ValidateRepoName(repo); err != nil {
			return nil, fmt.Errorf("%w: repos: %w", ErrInvalidDeclaration, err)
		}
		if !slices.Contains(d.Repos, repo) {
			d.Repos = append(d.Repos, repo)
		}
	}
	return d, nil
}

// checkHeader refuses a file of another apiVersion or kind.
func checkHeader(apiVersion, kind, want string) error {
	if apiVersion != APIVersion {
		return fmt.Errorf("apiVersion is %q, want %q", apiVersion, APIVersion)
	}
	if kind != want {
		return fmt.Errorf("kind is %q, want %q", kind, want)
	}
	return nil
}

// readPlugins reads the plugins mapping: name to a range, or to a mapping of
// version and repo.
func (d *Declaration) readPlugins(n *yaml.Node) error {
	if n.Kind == 0 || n.Tag == "!!null" {
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return errors.New("plugins must map plugin names to version ranges")
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Kind != yaml.ScalarNode {
			return errors.New(errPlainKeys)
		}
		name := n.Content[i].Value
		if err := ValidateName(name); err != nil {
			return err
		}
		if _, dup := d.Plugins[name]; dup {
			return fmt.Errorf(errFmtDuplicate, name)
		}
		p, err := readDeclared(name, n.Content[i+1])
		if err != nil {
			return fmt.Errorf("plugin %s: %w", name, err)
		}
		d.Plugins[name] = p
	}
	return nil
}

func readDeclared(name string, v *yaml.Node) (Declared, error) {
	p := Declared{Name: name}
	text := v.Value
	switch v.Kind {
	case yaml.ScalarNode:
	case yaml.MappingNode:
		fields, err := mappingFields(v)
		if err != nil {
			return Declared{}, err
		}
		text, p.Repo = fields[keyVersion], fields[keyRepo]
		if p.Repo != "" {
			if err := index.ValidateRepoName(p.Repo); err != nil {
				return Declared{}, err
			}
		}
	default:
		return Declared{}, errors.New("want a version range, or a mapping of version and repo")
	}
	r, err := vrange.Parse(text)
	if err != nil {
		return Declared{}, err
	}
	p.Range = r
	return p, nil
}

// mappingFields reads a mapping whose keys are version and repo, each a
// string.
func mappingFields(v *yaml.Node) (map[string]string, error) {
	out := map[string]string{}
	for i := 0; i+1 < len(v.Content); i += 2 {
		if v.Content[i].Kind != yaml.ScalarNode {
			return nil, errors.New(errPlainKeys)
		}
		key, val := v.Content[i].Value, v.Content[i+1]
		if key != keyVersion && key != keyRepo {
			return nil, fmt.Errorf("unknown key %q: a plugin has %s and %s", key, keyVersion, keyRepo)
		}
		if val.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("%s must be a string", key)
		}
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf(errFmtDuplicate, key)
		}
		out[key] = val.Value
	}
	if out[keyVersion] == "" {
		return nil, errors.New("no version range")
	}
	return out, nil
}
