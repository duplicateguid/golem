package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// ManifestFileName is the expected plugin manifest filename.
	ManifestFileName = "plugin.yaml"
	// SupportedAPIVersion is the current manifest schema version.
	SupportedAPIVersion = "golem.udit.ca/v2"
)

// PluginManifest represents the contents of a plugin.yaml file.
type PluginManifest struct {
	APIVersion       string       `yaml:"apiVersion"`
	Name             string       `yaml:"name"`
	Version          string       `yaml:"version"`
	ShortDescription string       `yaml:"shortDescription"`
	LongDescription  string       `yaml:"longDescription,omitempty"`
	Command          string       `yaml:"command"`
	Enabled          *bool        `yaml:"enabled,omitempty"` // nil or absent = true
	Author           string       `yaml:"author,omitempty"`
	Homepage         string       `yaml:"homepage,omitempty"`
	GolemMajor       int          `yaml:"golemMajor"`       // Golem major version this plugin targets
	Parent           string       `yaml:"parent,omitempty"` // register under this built-in command
	Examples         []string     `yaml:"examples"`
	Platforms        []Platform   `yaml:"platforms,omitempty"`
	Subcommands      []Subcommand `yaml:"subcommands,omitempty"`
	Source           *SourceInfo  `yaml:"source,omitempty"`
	Hooks            *Hooks       `yaml:"hooks,omitempty"`
	// Prebuilt records that the package already holds the compiled command,
	// so install and update hooks, which exist to build it, are skipped.
	// `gol build plugin` sets it in the release tarball only, never in the
	// project's own plugin.yaml, so an install from source still builds.
	Prebuilt bool `yaml:"prebuilt,omitempty"`
}

// Subcommand describes a named sub-action exposed by a plugin.
// When subcommands are declared, golem registers each one as a
// real Cobra child command so shell completion works natively.
type Subcommand struct {
	Name           string `yaml:"name"`
	Description    string `yaml:"description"`
	Default        bool   `yaml:"default,omitempty"`        // run when parent invoked with no args
	CompletionType string `yaml:"completionType,omitempty"` // e.g. "clusters" for cluster-name arg completion
}

// Platform describes a platform-specific command override.
type Platform struct {
	OS      string `yaml:"os"`
	Arch    string `yaml:"arch"`
	Command string `yaml:"command,omitempty"`
}

// SourceInfo records where a plugin was installed from.
type SourceInfo struct {
	Type      string `yaml:"type"`                 // "git", "release", "local"
	URL       string `yaml:"url,omitempty"`        // git/release URL
	Ref       string `yaml:"ref,omitempty"`        // git branch/tag
	AssetName string `yaml:"asset-name,omitempty"` // release asset filename
	LocalPath string `yaml:"local-path,omitempty"` // absolute path for local installs

	// AssetURL and SHA256 record the release asset that was actually
	// installed: the URL it was resolved to and the SHA-256 of the bytes that
	// were downloaded, verified and extracted. `plugin update` compares a
	// re-resolved asset against them, so the same release asset changing
	// identity after installation is detected instead of silently accepted.
	// Both are empty for non-release sources and for installs that predate
	// the record.
	AssetURL string `yaml:"asset-url,omitempty"`
	SHA256   string `yaml:"sha256,omitempty"`

	// ReleaseTag and Platform name the release slot the asset was installed
	// from: the release's tag and the "<os>/<arch>" it was selected for. They
	// key the substitution check, so an asset renamed within the same release
	// is caught even though its URL changed. Records written before they
	// existed carry only AssetURL and SHA256; the tag is then read from the
	// asset URL and the platform is taken to be this machine's.
	ReleaseTag string `yaml:"release-tag,omitempty"`
	Platform   string `yaml:"platform,omitempty"`
}

// Hooks defines optional shell commands to run on lifecycle events.
type Hooks struct {
	Install string `yaml:"install,omitempty"`
	Update  string `yaml:"update,omitempty"`
}

// ParseManifest reads a plugin manifest from the given path and validates it.
func ParseManifest(path string) (*PluginManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading manifest %s: %w", path, err)
	}

	var m PluginManifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parsing manifest %s: %w", path, err)
	}

	if err := m.Validate(); err != nil {
		return nil, err
	}

	return &m, nil
}

// Validate checks that all required manifest fields are present and valid.
func (m *PluginManifest) Validate() error {
	if err := validateRequiredFields(m); err != nil {
		return err
	}

	if m.APIVersion != SupportedAPIVersion {
		return fmt.Errorf("unsupported apiVersion %q, expected %q", m.APIVersion, SupportedAPIVersion)
	}

	if m.GolemMajor <= 0 {
		return fmt.Errorf(
			"plugin manifest field %q must be a positive integer (the Golem major version this plugin targets)",
			"golemMajor",
		)
	}

	if err := validateSubcommands(m.Subcommands); err != nil {
		return err
	}

	if err := validateExamples(m.Examples); err != nil {
		return err
	}

	return nil
}

func validateSubcommands(subs []Subcommand) error {
	seen := make(map[string]bool, len(subs))
	defaultCount := 0
	for _, s := range subs {
		if s.Name == "" {
			return fmt.Errorf("subcommand missing required field: name")
		}
		if s.Description == "" {
			return fmt.Errorf("subcommand %q missing required field: description", s.Name)
		}
		if seen[s.Name] {
			return fmt.Errorf("duplicate subcommand name: %q", s.Name)
		}
		seen[s.Name] = true
		if s.Default {
			defaultCount++
		}
	}
	if defaultCount > 1 {
		return fmt.Errorf("at most one subcommand may be marked as default")
	}
	return nil
}

func validateExamples(examples []string) error {
	if len(examples) == 0 {
		return fmt.Errorf("plugin manifest missing required field: examples (at least one usage example)")
	}
	for i, ex := range examples {
		if ex == "" {
			return fmt.Errorf("examples[%d] must not be empty", i)
		}
	}
	return nil
}

// DefaultSubcommand returns the subcommand marked as default, or nil.
func (m *PluginManifest) DefaultSubcommand() *Subcommand {
	for i := range m.Subcommands {
		if m.Subcommands[i].Default {
			return &m.Subcommands[i]
		}
	}
	return nil
}

// IsEnabled returns whether the plugin is enabled.
// A nil or absent Enabled field is treated as true (opt-out model).
func (m *PluginManifest) IsEnabled() bool {
	return m.Enabled == nil || *m.Enabled
}

// SetEnabled sets the plugin's enabled state and persists it to disk.
// Uses yaml.Node round-trip to preserve comments and formatting.
//
// It fails without writing when the existing `enabled` key holds anything that
// is not a scalar. A command that reports success must leave the plugin in the
// state it claims, and forcing a boolean tag onto a sequence or a mapping
// produces a manifest that no longer parses at all.
func SetEnabled(pluginDir, name string, enabled bool) error {
	dir, err := ChildDir(pluginDir, name)
	if err != nil {
		return err
	}
	manifestPath := filepath.Join(dir, ManifestFileName)

	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("reading plugin %q: %w", name, err)
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parsing manifest for %q: %w", name, err)
	}

	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return fmt.Errorf("invalid manifest structure for %q", name)
	}

	mapping := doc.Content[0]
	if mapping.Kind != yaml.MappingNode {
		return fmt.Errorf("manifest root is not a mapping for %q", name)
	}

	if err := setEnabledNode(mapping, name, manifestPath, enabled); err != nil {
		return err
	}

	out, err := yaml.Marshal(&doc)
	if err != nil {
		return fmt.Errorf("marshaling manifest for %q: %w", name, err)
	}

	if err := checkManifestParses(out, name, manifestPath); err != nil {
		return err
	}

	return os.WriteFile(manifestPath, out, manifestFileMode)
}

// setEnabledNode rewrites the manifest mapping's `enabled` value in place, or
// appends the key when it is absent.
func setEnabledNode(mapping *yaml.Node, name, path string, enabled bool) error {
	value := "false"
	if enabled {
		value = "true"
	}

	for i := 0; i < len(mapping.Content)-1; i += 2 {
		if mapping.Content[i].Value != "enabled" {
			continue
		}
		node := mapping.Content[i+1]
		if node.Kind != yaml.ScalarNode {
			return fmt.Errorf(
				"cannot set enabled state for %q: manifest field %q is not a boolean "+
					"(found a %s at %s line %d)",
				name, "enabled", nodeKindName(node.Kind), path, node.Line)
		}
		node.Value = value
		node.Tag = "!!bool"
		// The style must be cleared as well as the tag. A hand-written
		// `enabled: "false"` is a quoted scalar, and leaving the quoting in
		// place emits `enabled: "true"` — a string, which will not unmarshal
		// into *bool and makes the plugin vanish from discovery entirely.
		node.Style = 0
		return nil
	}

	mapping.Content = append(mapping.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Value: "enabled", Tag: "!!str"},
		&yaml.Node{Kind: yaml.ScalarNode, Value: value, Tag: "!!bool"},
	)
	return nil
}

// checkManifestParses refuses to persist a manifest that would no longer load.
// The Kind guard above rejects the shape that is known to break; this catches
// any other shape it does not anticipate, so no future value node can be
// written behind a reported success.
//
// Only YAML type-correctness is checked, deliberately: a manifest that is
// already invalid for an unrelated reason — a missing field, a stale
// apiVersion — must still be disable-able, which is often exactly what a user
// needs to do with it.
func checkManifestParses(data []byte, name, path string) error {
	var probe PluginManifest
	if err := yaml.Unmarshal(data, &probe); err != nil {
		return fmt.Errorf(
			"refusing to write a manifest for %q that would no longer parse (%s): %w",
			name, path, err)
	}
	return nil
}

// nodeKindName renders a yaml.Kind for an error message.
func nodeKindName(k yaml.Kind) string {
	switch k {
	case yaml.DocumentNode:
		return "document"
	case yaml.SequenceNode:
		return "sequence"
	case yaml.MappingNode:
		return "mapping"
	case yaml.ScalarNode:
		return "scalar"
	case yaml.AliasNode:
		return "alias"
	default:
		return "value"
	}
}

func validateRequiredFields(m *PluginManifest) error {
	if m.APIVersion == "" {
		return fmt.Errorf("plugin manifest missing required field: apiVersion")
	}
	if m.Name == "" {
		return fmt.Errorf("plugin manifest missing required field: name")
	}
	if m.Version == "" {
		return fmt.Errorf("plugin manifest missing required field: version")
	}
	if m.ShortDescription == "" {
		return fmt.Errorf("plugin manifest missing required field: shortDescription")
	}
	if m.Command == "" {
		return fmt.Errorf("plugin manifest missing required field: command")
	}
	return nil
}

// ResolveCommand determines the executable path for the plugin in the given directory.
func (m *PluginManifest) ResolveCommand(pluginDir string) (string, error) {
	cmd, err := m.resolveCommandName()
	if err != nil {
		return "", err
	}

	resolved := filepath.Join(pluginDir, cmd)

	cleanResolved := filepath.Clean(resolved)
	cleanPluginDir := filepath.Clean(pluginDir)
	if !strings.HasPrefix(cleanResolved, cleanPluginDir+string(filepath.Separator)) && cleanResolved != cleanPluginDir {
		return "", fmt.Errorf("command path %q escapes plugin directory", cmd)
	}

	if err := checkExecutable(resolved); err != nil {
		return "", err
	}

	abs, err := filepath.Abs(resolved)
	if err != nil {
		return "", fmt.Errorf("resolving absolute path: %w", err)
	}

	return abs, nil
}

func (m *PluginManifest) resolveCommandName() (string, error) {
	if len(m.Platforms) == 0 {
		return m.Command, nil
	}

	for _, p := range m.Platforms {
		if p.OS == runtime.GOOS && p.Arch == runtime.GOARCH {
			if p.Command != "" {
				return p.Command, nil
			}
			return m.Command, nil
		}
	}

	return "", fmt.Errorf("plugin does not support %s/%s", runtime.GOOS, runtime.GOARCH)
}

func checkExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("command not found: %w", err)
	}

	if !info.Mode().IsRegular() {
		return fmt.Errorf("command %s is not a regular file", path)
	}

	if runtime.GOOS != "windows" && info.Mode()&0111 == 0 {
		return fmt.Errorf("command %s is not executable", path)
	}

	return nil
}

// manifestFileMode is the permission mode for plugin.yaml files.
const manifestFileMode = 0644

// WriteManifest marshals a PluginManifest to YAML and writes it to the given path.
func WriteManifest(path string, m *PluginManifest) error {
	data, err := yaml.Marshal(m)
	if err != nil {
		return fmt.Errorf("marshaling manifest: %w", err)
	}

	if err := os.WriteFile(path, data, manifestFileMode); err != nil {
		return fmt.Errorf("writing manifest %s: %w", path, err)
	}

	// Best-effort chmod for pre-existing files; on new files
	// os.WriteFile already applies the mode. Ignore errors because
	// only the file owner (or root) can change permissions on an
	// existing file, and the write above already succeeded.
	_ = os.Chmod(path, manifestFileMode)

	return nil
}
