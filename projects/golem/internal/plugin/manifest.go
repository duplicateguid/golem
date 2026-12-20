package plugin

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
)

const (
	// ManifestFileName is the expected plugin manifest filename.
	ManifestFileName = "plugin.yaml"
	// SupportedAPIVersion is the current manifest schema version.
	SupportedAPIVersion = "golem.udit.ca/v2"

	fieldGolemMajor   = "golemMajor"
	fieldGolemVersion = "golemVersion"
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
	GolemMajor       int          `yaml:"golemMajor,omitempty"`   // Golem major version this plugin targets
	GolemVersion     string       `yaml:"golemVersion,omitempty"` // supported golem range (§9.4); wins over GolemMajor
	Describe         bool         `yaml:"describe,omitempty"`     // answers `<command> __golem-describe` (§9.1)
	Parent           string       `yaml:"parent,omitempty"`       // register under this built-in command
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

// SourceInfo records where a plugin was installed from. The state file holds
// it (JSON, §7.3); the YAML tags read the record older installs wrote into
// their plugin.yaml, for the migration.
type SourceInfo struct {
	Type      string `yaml:"type" json:"type"`                      // "git", "release", "local"
	URL       string `yaml:"url,omitempty" json:"url"`              // git/release URL
	Ref       string `yaml:"ref,omitempty" json:"ref"`              // git branch/tag
	AssetName string `yaml:"asset-name,omitempty" json:"assetName"` // release asset filename
	LocalPath string `yaml:"local-path,omitempty" json:"localPath"` // absolute path for local installs

	// AssetURL and SHA256 record the release asset that was actually
	// installed: the URL it was resolved to and the SHA-256 of the bytes that
	// were downloaded, verified and extracted. `plugin update` compares a
	// re-resolved asset against them, so the same release asset changing
	// identity after installation is detected instead of silently accepted.
	// Both are empty for non-release sources and for installs that predate
	// the record.
	AssetURL string `yaml:"asset-url,omitempty" json:"assetUrl"`
	SHA256   string `yaml:"sha256,omitempty" json:"sha256"`

	// ReleaseTag and Platform name the release slot the asset was installed
	// from: the release's tag and the "<os>/<arch>" it was selected for. They
	// key the substitution check, so an asset renamed within the same release
	// is caught even though its URL changed. Records written before they
	// existed carry only AssetURL and SHA256; the tag is then read from the
	// asset URL and the platform is taken to be this machine's.
	ReleaseTag string `yaml:"release-tag,omitempty" json:"releaseTag"`
	Platform   string `yaml:"platform,omitempty" json:"platform"`
}

// Hooks defines optional shell commands to run on lifecycle events.
type Hooks struct {
	Install string `yaml:"install,omitempty"`
	Update  string `yaml:"update,omitempty"`
}

// ParseManifest reads a plugin manifest from the given path and validates it.
// The manifest of a version in the store reads with what the state records of
// that version: whether the plugin is enabled, and where it came from.
func ParseManifest(path string) (*PluginManifest, error) {
	m, err := parseManifestFile(path)
	if err != nil {
		return nil, err
	}
	if filepath.Base(path) == ManifestFileName {
		if _, version, p, ok := storeRecord(filepath.Dir(path)); ok {
			applyState(m, p, version)
		}
	}
	return m, nil
}

// parseManifestFile reads and validates the manifest at path as it is.
func parseManifestFile(path string) (*PluginManifest, error) {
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

	if err := validateGolemTarget(m); err != nil {
		return err
	}

	if err := validateSubcommands(m.Subcommands); err != nil {
		return err
	}

	if err := validateExamples(m.Examples); err != nil {
		return err
	}

	return nil
}

// validateGolemTarget requires golemMajor or golemVersion (§9.4): a positive
// major, a range that parses.
func validateGolemTarget(m *PluginManifest) error {
	if m.GolemVersion != "" {
		if _, err := vrange.Parse(m.GolemVersion); err != nil {
			return fmt.Errorf("plugin manifest field %q: %w", fieldGolemVersion, err)
		}
	}
	if m.GolemMajor < 0 || (m.GolemMajor == 0 && m.GolemVersion == "") {
		return fmt.Errorf(
			"plugin manifest field %q must be a positive integer (the Golem major version this plugin targets), "+
				"or %q a range of golem versions", fieldGolemMajor, fieldGolemVersion)
	}
	return nil
}

// GolemRange is the range of golem versions the plugin supports: golemVersion
// when given, else every version of golemMajor; ok is false for neither.
func (m *PluginManifest) GolemRange() (vrange.Range, bool) {
	if m.GolemVersion != "" {
		r, err := vrange.Parse(m.GolemVersion)
		return r, err == nil
	}
	if m.GolemMajor > 0 {
		return vrange.FromMajor(m.GolemMajor), true
	}
	return vrange.Range{}, false
}

// Warnings are the manifest's problems that do not stop it loading: a
// golemMajor outside its golemVersion (§9.4).
func (m *PluginManifest) Warnings() []string {
	if m.GolemVersion == "" || m.GolemMajor <= 0 {
		return nil
	}
	r, ok := m.GolemRange()
	if !ok {
		return nil
	}
	if _, overlap := vrange.Intersect(r, vrange.FromMajor(m.GolemMajor)); overlap {
		return nil
	}
	return []string{fmt.Sprintf("%s: %s %d is outside %s %q, which wins",
		m.Name, fieldGolemMajor, m.GolemMajor, fieldGolemVersion, m.GolemVersion)}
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

// SetEnabled records the plugin's enabled state in the store's state file
// (§7.3). The plugin's own plugin.yaml is never written: it is the package as
// shipped, so a manifest that is broken for any reason can still be switched
// off, and an update cannot reverse the choice.
func SetEnabled(pluginDir, name string, enabled bool) error {
	if err := store.ValidateName(name); err != nil {
		return fmt.Errorf("%w %q: it does not name a directory inside the plugin directory", ErrInvalidName, name)
	}
	s, err := writableStore(pluginDir)
	if err != nil {
		return err
	}
	return s.Update(func(st *store.State) error {
		p := st.Plugin(name)
		if p == nil && st.MigratedFrom != nil && st.MigratedFrom.Failed[name] != "" {
			// A plugin the migration left behind is never edited where it is.
			return fmt.Errorf("reading plugin %q: it was not migrated to the plugin store: %s: %w",
				name, st.MigratedFrom.Failed[name], notInstalledError(name))
		}
		if p == nil {
			return fmt.Errorf("reading plugin %q: %w", name, notInstalledError(name))
		}
		p.Enabled = enabled
		p.WorkspaceOnly = false
		return nil
	})
}

// notInstalledError says that name is not in the store; it is both
// [ErrNotInstalled] and [fs.ErrNotExist].
func notInstalledError(name string) error {
	return fmt.Errorf("%s: %w (%w)", name, ErrNotInstalled, fs.ErrNotExist)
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
