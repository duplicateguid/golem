package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/log"
	"github.com/spf13/viper"
)

// configDir is the resolved path to the Golem config directory.
// See DefaultConfigDir for how it is chosen. Package-level for testing.
var configDir string

// configDirExplicit records that the config directory was chosen by the user
// through the --config flag (via SetConfigDir) rather than auto-selected.
// An explicitly chosen directory is never silently redirected to a fallback.
var configDirExplicit bool

// EnvConfigDir is the environment variable that overrides the Golem config
// directory. It takes precedence over the platform default but not over the
// --config flag. Note that sudo strips it unless invoked as `sudo -E`.
const EnvConfigDir = "GOLEM_CONFIG_DIR"

// systemConfigDir is the machine-wide config directory on Linux. It is never
// selected by default, and keeps a shared 0755 mode when chosen explicitly.
// It is a variable rather than a constant so tests can redirect it.
var systemConfigDir = "/etc/golem"

// userConfigDirName is the per-user config directory name on macOS and
// Windows.
const userConfigDirName = ".golem"

// envXDGConfigHome and xdgDirName locate the Linux XDG config directory.
const (
	envXDGConfigHome = "XDG_CONFIG_HOME"
	xdgDirName       = "golem"
)

// FileName is the single file name golem reads and writes config from.
const FileName = "config.yaml"

// configFileName is the unexported alias used throughout this package.
const configFileName = FileName

// SetConfigDir overrides the config directory. It must be called before
// InitConfig to take effect, and is how the --config flag is applied (the
// flag cannot be read via Cobra because InitConfig runs before flag parsing).
func SetConfigDir(dir string) {
	configDir = normalizeConfigDir(dir)
	configDirExplicit = configDir != ""
}

// normalizeConfigDir trims and cleans a user-supplied config directory.
//
// Directories are compared by exact string (e.g. for the shared directory
// mode), so "/a/b/" must not differ from "/a/b". An empty value stays empty
// rather than becoming ".".
func normalizeConfigDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	return filepath.Clean(dir)
}

// ConfigDirExplicitlySet reports whether the user picked the config
// directory explicitly, through the --config flag or GOLEM_CONFIG_DIR,
// as opposed to it being auto-selected for the platform.
func ConfigDirExplicitlySet() bool {
	return configDirExplicit || strings.TrimSpace(os.Getenv(EnvConfigDir)) != ""
}

// Viper / map-literal keys extracted to avoid duplicate string literals
// (SonarQube S1192).
const (
	keyKubeContext     = "kube-context"
	keyClusters        = "clusters"
	keyRegistries      = "registries"
	keyActiveCluster   = "active-cluster"
	keyLastUpdateCheck = "last-update-check"
	keyCompletionFile  = "completion-file"
	fmtClusterKey      = "clusters.%s"

	// Remote registry keys.
	keyRemotes         = "remotes"
	keyRemotesHelm     = "remotes.helm"
	keyRemotesDocker   = "remotes.docker"
	fmtHelmRemoteKey   = "remotes.helm.%s"
	fmtDockerRemoteKey = "remotes.docker.%s"

	errSaveConfig = "failed to save config: %w"

	// Remote lookup errors, formatted with the remote's name and config key.
	errFmtRemoteNotFound = "%s remote %q not found: set %s.url in config.yaml or run 'gol config remote add'"
	errFmtRemoteNoURL    = "%s remote %q has no url configured: set %s.url in config.yaml"
	remoteTypeHelm       = "helm"
	remoteTypeDocker     = "docker"

	// Floating-tag refresh keys. Configurable so consumer repos (e.g.
	// docker-hardened-base) can point at their own Artifactory base URL and
	// repository keys without golem hardcoding any `docker-hardened-*` value.
	keyFloatingArtifactoryURL = "floating-tags.artifactory-url"
	keyFloatingReleaseRepo    = "floating-tags.release-repo-key"
	keyFloatingPrereleaseRepo = "floating-tags.prerelease-repo-key"
	keyFloatingTagPattern     = "floating-tags.tag-pattern"

	// Registry host keys. `registries.pull` is the host that `build`
	// subcommands pull build images from; `registries.push` is the default
	// host `publish images` pushes to when no --registry/--cluster is given.
	// Neither has a default.
	keyRegistriesPull = "registries.pull"
	keyRegistriesPush = "registries.push"
)

// DefaultFloatingTagPattern matches the floating Docker tags whose
// tag→digest mapping Artifactory tends to serve stale: `latest`,
// `N-latest`, `N.M-latest`, and their `-prerelease`/`-dev` variants. Mirrors the
// proof-of-concept regex. Used when no `floating-tags.tag-pattern` is set.
const DefaultFloatingTagPattern = `^(latest|[0-9]+-latest|[0-9]+\.[0-9]+-latest)(-prerelease|-dev)?$`

// DefaultConfigDir returns the default config directory path for the
// current platform, applying this precedence (the --config flag, applied via
// SetConfigDir, outranks all of it):
//
//  1. the GOLEM_CONFIG_DIR environment variable, when set
//  2. on Linux, $XDG_CONFIG_HOME/golem when XDG_CONFIG_HOME is an absolute
//     path, otherwise ~/.config/golem
//  3. on macOS and Windows, ~/.golem
//
// The machine-wide /etc/golem is never selected by default (see the ADR
// "Per-User Configuration Directory"). A root run (sudo golem) therefore uses
// root's own XDG directory; pass --config or GOLEM_CONFIG_DIR to share one.
func DefaultConfigDir() string {
	if dir := normalizeConfigDir(os.Getenv(EnvConfigDir)); dir != "" {
		return guardTestDir(dir)
	}
	return UserConfigDir()
}

// UserConfigDir returns the per-user config directory for the current
// platform (see DefaultConfigDir), or an empty string when the home
// directory cannot be determined.
func UserConfigDir() string {
	return guardTestDir(userConfigDir())
}

// userConfigDir is UserConfigDir without the test-isolation guard.
func userConfigDir() string {
	if goosFn() == "linux" {
		if xdg := os.Getenv(envXDGConfigHome); filepath.IsAbs(xdg) {
			return filepath.Join(filepath.Clean(xdg), xdgDirName)
		}
		return homeXDGConfigDir()
	}
	return homeDotConfigDir()
}

// effectiveDefaultConfigDir is DefaultConfigDir with the Linux fallback
// InitConfig applies already resolved: when $XDG_CONFIG_HOME/golem cannot be
// created, it is ~/.config/golem. Nothing is created, and an explicit
// GOLEM_CONFIG_DIR is never redirected.
func effectiveDefaultConfigDir() string {
	if ConfigDirExplicitlySet() {
		return DefaultConfigDir()
	}
	dir := DefaultConfigDir()
	effective := withUsableFallback(dir)
	if effective != dir {
		log.Warn("config directory cannot be created; using the fallback",
			"path", dir,
			"fallback", effective,
			"hint", configDirHint)
	}
	return effective
}

// withUsableFallback returns ~/.config/golem on Linux when dir is unusable,
// otherwise dir.
func withUsableFallback(dir string) string {
	if dir == "" || goosFn() != "linux" || dirUsable(dir) {
		return dir
	}
	if fallback := homeXDGConfigDir(); fallback != "" {
		return fallback
	}
	return dir
}

// dirUsable reports whether dir exists as a readable, traversable directory
// (even a read-only one) or, when missing, could be created — judged by its nearest existing
// ancestor, which must be a writable directory. It creates nothing beyond a
// probe file that is removed immediately.
func dirUsable(dir string) bool {
	dir = filepath.Clean(dir)
	for p := dir; ; p = filepath.Dir(p) {
		info, err := os.Stat(p)
		if err == nil {
			if p == dir {
				return info.IsDir() && isReadableDir(dir)
			}
			return info.IsDir() && isWritableDir(p)
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(p) == p {
			return false
		}
	}
}

// goosFn reports the running OS. Package-level variable so tests can fake it.
var goosFn = func() string { return runtime.GOOS }

// configDirHint is the guidance appended to messages about an unusable
// config directory.
var configDirHint = "select a writable directory with --config <dir> or " + EnvConfigDir + "=<dir>"

// homeSubdir joins elem under the user's home directory, or returns an empty
// string when the home directory cannot be determined. It is guarded here so
// that every home-derived path, the ~/.config/golem fallback included, is
// checked before anything is read or created there.
func homeSubdir(elem ...string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return guardTestDir(filepath.Join(append([]string{home}, elem...)...))
}

// homeXDGConfigDir returns ~/.config/golem, the XDG default that applies
// when XDG_CONFIG_HOME is unset or unusable.
func homeXDGConfigDir() string {
	return homeSubdir(".config", xdgDirName)
}

// homeDotConfigDir returns ~/.golem, the default on macOS and Windows.
func homeDotConfigDir() string {
	return homeSubdir(userConfigDirName)
}

// isReadableDir reports whether the current user can list dir and traverse
// into it, as a root-created 0700 directory is not for another user.
func isReadableDir(dir string) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	if _, err := f.Readdirnames(1); err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	_, err = os.Stat(dir + string(filepath.Separator) + ".") // Join would clean the "." away
	return err == nil
}

// isWritableDir reports whether a file can be created inside dir. The probe
// file is removed immediately.
func isWritableDir(dir string) bool {
	f, err := os.CreateTemp(dir, ".golem-probe-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// PluginDir returns the path to the plugin installation directory.
// Plugins are stored as subdirectories under this path.
func PluginDir() string {
	base := configDir
	if base == "" {
		base = DefaultConfigDir()
	}
	return filepath.Join(base, "plugins")
}

// ConfigDir returns the resolved config directory. If InitConfig has
// been called, this returns the directory that was resolved (which may
// have been overridden via --config). Otherwise it falls back to
// DefaultConfigDir.
func ConfigDir() string {
	if configDir != "" {
		return configDir
	}
	return DefaultConfigDir()
}

// ClusterS3Config holds S3 credentials and bucket information for a cluster,
// read by the directory-sync S3 deploy paths.
type ClusterS3Config struct {
	AccessKey string `mapstructure:"access-key"`
	SecretKey string `mapstructure:"secret-key"`
	// Bucket is the S3 bucket name. Optional; discovered from the cluster
	// when omitted.
	Bucket string `mapstructure:"bucket"`
	// Region is the AWS region for the S3 bucket. Optional; discovered from
	// the cluster when omitted.
	Region string `mapstructure:"region"`
}

// ClusterConfig holds the kube context, optional registries and optional S3
// settings for a named cluster. Keys in config.yaml that are not listed here
// (including those of removed cluster types) are ignored when loading.
type ClusterConfig struct {
	// Registries is an optional list of container registry URLs to push
	// images to.
	Registries []string `mapstructure:"registries"`
	// KubeContext is the name of the kubectl context to use for this cluster.
	KubeContext string `mapstructure:"kube-context"`
	// S3 holds optional S3 settings for the directory-sync deploy paths.
	S3 ClusterS3Config `mapstructure:"s3"`
}

// HelmRemoteConfig holds the URL for a named Helm chart repository.
type HelmRemoteConfig struct {
	URL string `mapstructure:"url"`
}

// DockerRemoteConfig holds the URL for a named Docker registry.
type DockerRemoteConfig struct {
	URL string `mapstructure:"url"`
}

// completionFileName is the shell completion script written into the config
// directory.
const completionFileName = "gol.completion"

// generatedCompletionFile is the completion path this package last derived
// from the config directory. A configured value equal to it was produced by
// us rather than chosen by the user, which is what makes it safe to move when
// the directory changes.
var generatedCompletionFile string

// loadedConfigDir is the directory the current viper state was built from. It
// is what makes a directory switch detectable; see
// discardStateFromPreviousConfigDir.
var loadedConfigDir string

// invocationOverrides holds settings supplied on the command line, such as
// --no-sudo. They belong to the invocation rather than to any configuration
// directory, and are deliberately kept *out* of viper: viper.Set makes a value
// part of AllSettings and therefore of everything WriteConfig persists, so
// `gol config remote add --no-sudo` would write `use-sudo: false` into config.yaml
// and a directory switch would seed it into the destination. Staying outside
// viper also means a viper.Reset cannot drop them, so nothing has to re-apply
// them after a directory switch. Reads go through the override* accessors.
var invocationOverrides = map[string]any{}

// SetInvocationOverride records a setting that came from the command line. Use
// it instead of viper.Set for anything flag-driven.
func SetInvocationOverride(key string, value any) {
	invocationOverrides[key] = value
}

// ResetInvocationOverrides forgets every command-line override. The CLI sets
// these once per process, so this exists for tests that need one case not to
// leak into the next.
func ResetInvocationOverrides() {
	invocationOverrides = map[string]any{}
}

// overrideBool returns the command line's value for key, falling back to the
// configured one when this invocation did not supply it.
func overrideBool(key string) bool {
	if value, ok := invocationOverrides[key].(bool); ok {
		return value
	}
	return viper.GetBool(key)
}

// setCompletionFileDefault points the completion-file default at the
// resolved config directory, so it follows a fallback config directory instead of
// staying pinned to the machine-wide path.
//
// A default alone is not enough when the directory changes mid-run: a
// config-directory switch may seed a config.yaml with the completion path as a
// concrete value under the old directory, and that loaded value outranks any
// default — leaving completion pinned to the old directory. A value we
// generated ourselves is therefore migrated to the new directory; a genuinely
// customised one is left alone.
func setCompletionFileDefault() {
	if path := completionFilePath(); path != "" {
		viper.SetDefault(keyCompletionFile, path)
	}
}

// completionFilePath returns the completion file belonging to the resolved
// config directory, or "" when no directory could be resolved.
func completionFilePath() string {
	dir := configDir
	if dir == "" {
		dir = DefaultConfigDir()
	}
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, completionFileName)
}

// configDirChanged reports whether the configuration currently in viper was
// loaded from a different directory than the one now resolved, so it is being
// carried into the destination.
//
// The carry is provisional and exists for exactly one case: a config-directory
// switch (for example when `--config`/`GOLEM_CONFIG_DIR` selects a directory
// that has no config.yaml yet), where the destination has no config.yaml and
// bindAndReadConfigFile seeds it from the state in hand. Whenever the
// destination turns out to have a file of its own, that file wins and the
// carried state is discarded — see
// bindAndReadConfigFile. Only the read can settle that; a stat here would race
// a concurrent Golem creating the file before the read.
//
// Discarding matters because rebinding the file name is not enough: viper.Set
// installs highest-precedence overrides that outlive it. A run may load one
// directory first and repair it in the process (adding a missing required
// cluster or remote, for example), then switch to another — and those
// overrides would go on masking the destination's values. Worse, the next
// repair pass would persist the masked map, writing the per-user clusters over
// the destination's and dropping any it alone defined.
func configDirChanged() bool {
	if loadedConfigDir == "" || loadedConfigDir == configDir {
		return false
	}
	log.Debug("config directory changed; carrying configuration until the destination is read",
		"from", loadedConfigDir, "to", configDir)
	return true
}

// migrateGeneratedCompletionFile moves a completion path that this process
// generated to the directory now in use.
//
// It must run *after* the destination config.yaml has been read: viper.Set
// installs a highest-precedence override, so doing this beforehand would pin a
// path derived from the previous directory and make the destination's own
// value unreadable. Comparing against generatedCompletionFile is what
// distinguishes a value we derived — safe to move — from one the user chose,
// which is always left alone.
func migrateGeneratedCompletionFile() {
	path := completionFilePath()
	if path == "" {
		return
	}
	if current := viper.GetString(keyCompletionFile); current == generatedCompletionFile && current != path {
		viper.Set(keyCompletionFile, path)
		persistMigratedCompletionFile(path)
	}
	generatedCompletionFile = path
}

// persistMigratedCompletionFile writes the migrated path to the destination
// config.yaml. viper.Set is in-memory only, so without this the destination
// keeps recording the previous directory's path; the next process reads that
// concrete value and cannot migrate it again, because it has no record of
// having generated it. A failure is not fatal — the path is still correct for
// this run.
func persistMigratedCompletionFile(path string) {
	if err := PrepareSecretConfigWrite(); err != nil {
		log.Debug("could not prepare config write for completion path", "err", err)
		return
	}
	if err := viper.WriteConfig(); err != nil {
		log.Debug("could not persist migrated completion path", "path", path, "err", err)
	}
}

// ensureConfigDir creates the resolved config directory. When the
// auto-selected directory cannot be created (e.g. an unwritable
// XDG_CONFIG_HOME, or one that exists but cannot be read) it falls back to ~/.config/golem; it never falls back to
// /etc/golem. An explicit --config or GOLEM_CONFIG_DIR value is never
// redirected, so a typo surfaces instead of being masked.
func ensureConfigDir() error {
	err := makeConfigDir(configDir)
	if err == nil {
		return nil
	}
	if ConfigDirExplicitlySet() {
		return err
	}

	hinted := fmt.Errorf("cannot create config directory %s: %w (%s)", configDir, err, configDirHint)
	if goosFn() != "linux" {
		return hinted
	}
	fallback := homeXDGConfigDir()
	if fallback == "" || fallback == configDir || makeConfigDir(fallback) != nil {
		return hinted
	}

	log.Warn("config directory could not be created, using the fallback instead",
		"from", configDir, "to", fallback)
	configDir = fallback
	setCompletionFileDefault()
	return nil
}

// makeConfigDir creates dir with the permissions configDirMode asks for.
//
// MkdirAll alone is not enough: it applies the process umask, so under a
// hardened umask such as 077 the machine-wide directory would be created 0700
// and lock every other user out of the clusters and plugins it exists to
// share. The mode is therefore set explicitly, but only on a directory this
// call created — an administrator who deliberately tightened an existing
// shared directory keeps their choice.
func makeConfigDir(dir string) error {
	mode := configDirMode(dir)
	_, statErr := os.Stat(dir)
	if err := os.MkdirAll(dir, mode); err != nil {
		return err
	}
	if !errors.Is(statErr, os.ErrNotExist) {
		return nil
	}
	if err := os.Chmod(dir, mode); err != nil {
		log.Warn("could not set permissions on the config directory; other users may not be able to read it",
			"path", dir, "mode", fmt.Sprintf("%#o", mode), "err", err)
	}
	return nil
}

// configDirMode returns the permissions to create dir with. The per-user
// directory is 0700 because its config.yaml can hold plaintext cluster
// passwords and no other user has any business reading it. The shared
// machine-wide directory keeps 0755 so that every user of a packaged
// install can still read cluster definitions and installed plugins; the
// secrets inside config.yaml are protected by the file's own 0600 mode
// (see secureConfigFile) rather than by the directory.
func configDirMode(dir string) os.FileMode {
	if dir == systemConfigDir {
		return 0755
	}
	return 0700
}

// warnIfConfigDirReadOnly reports, at Warn level, that configuration changes
// cannot be persisted. Silence here previously meant every write was lost
// without the user ever being told.
func warnIfConfigDirReadOnly() {
	path, ok := configWriteTarget()
	if ok {
		return
	}
	log.Warn("golem configuration cannot be saved — the config file or its directory is not writable",
		"path", path,
		"hint", configDirHint)
}

// configWriteTarget returns the path a config write would touch and whether
// that write can actually succeed. Once config.yaml exists, its own mode and
// ownership decide the outcome — a root-owned 0644 file inside a directory
// the user owns is writable by the directory probe but not by viper — so the
// file is probed directly and the directory probe applies only before it
// exists.
func configWriteTarget() (string, bool) {
	path := ConfigFilePath()
	if path == "" {
		return configDir, isWritableDir(configDir)
	}
	if _, err := os.Stat(path); err == nil {
		return path, isWritableFile(path)
	}
	return configDir, isWritableDir(configDir)
}

// isWritableFile reports whether an existing file can be opened for writing.
func isWritableFile(path string) bool {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// secretKeyFragments are substrings that mark a config field as sensitive.
// Matching on fragments rather than an explicit list of paths means a secret
// added to the cluster schema later is protected by default instead of
// silently shipping world-readable.
var secretKeyFragments = []string{"password", "secret", "token", "credential"}

// isSecretKey reports whether a config key name denotes a sensitive value.
func isSecretKey(key string) bool {
	lower := strings.ToLower(key)
	for _, fragment := range secretKeyFragments {
		if strings.Contains(lower, fragment) {
			return true
		}
	}
	return false
}

// hasSecretValue recursively reports whether v contains a non-empty value
// stored under a key that isSecretKey considers sensitive.
func hasSecretValue(v interface{}) bool {
	switch typed := v.(type) {
	case map[string]interface{}:
		return mapHasSecretValue(typed)
	case []interface{}:
		return sliceHasSecretValue(typed)
	}
	return false
}

// mapHasSecretValue reports whether any key in m is sensitive and holds a
// non-empty value, or whether any nested value does.
func mapHasSecretValue(m map[string]interface{}) bool {
	for key, value := range m {
		if isSecretKey(key) && holdsSecret(value) {
			return true
		}
		if hasSecretValue(value) {
			return true
		}
	}
	return false
}

// holdsSecret reports whether a value stored under a sensitive key carries a
// secret. A sensitive key may hold a structured value — `credentials: {value:
// hunter2}` — whose inner keys need not look sensitive themselves, so once the
// parent key is known to be sensitive the whole subtree is scanned for any
// non-empty scalar rather than being handed back to the key-based walk.
func holdsSecret(v interface{}) bool {
	children, isContainer := containerValues(v)
	if !isContainer {
		return isNonEmptySecretValue(v)
	}
	for _, inner := range children {
		if holdsSecret(inner) {
			return true
		}
	}
	return false
}

// containerValues returns the child values of a map or slice, and whether v
// was a container at all. Flattening the three shapes here keeps holdsSecret
// to a single walk instead of one loop per type.
func containerValues(v interface{}) ([]interface{}, bool) {
	switch typed := v.(type) {
	case map[string]interface{}:
		out := make([]interface{}, 0, len(typed))
		for _, inner := range typed {
			out = append(out, inner)
		}
		return out, true
	case map[interface{}]interface{}:
		out := make([]interface{}, 0, len(typed))
		for _, inner := range typed {
			out = append(out, inner)
		}
		return out, true
	case []interface{}:
		return typed, true
	}
	return nil, false
}

// sliceHasSecretValue reports whether any element of items holds a secret.
func sliceHasSecretValue(items []interface{}) bool {
	for _, item := range items {
		if hasSecretValue(item) {
			return true
		}
	}
	return false
}

// isNonEmptySecretValue reports whether v is a scalar that actually carries a
// secret. Restricting this to strings would fail open: YAML decodes an
// unquoted `password: 123456` as an int, and a future numeric or otherwise
// non-string token would be left world-readable. Booleans are excluded
// deliberately — a bool under a secret-sounding key is metadata such as
// `password-required: true`, never a credential. Containers are handled by
// holdsSecret, which walks them.
func isNonEmptySecretValue(v interface{}) bool {
	switch typed := v.(type) {
	case nil, bool:
		return false
	case string:
		return strings.TrimSpace(typed) != ""
	case map[string]interface{}, map[interface{}]interface{}, []interface{}:
		return false
	}
	return true
}

// configHasSecrets reports whether the loaded config holds a plaintext
// credential anywhere — an S3 secret key, a legacy password, or a
// secret-bearing field added to any other section later. Scanning every loaded
// setting rather than just `clusters` is what makes the fragment matching
// fail-closed: a new top-level token would otherwise ship world-readable.
func configHasSecrets() bool {
	return hasSecretValue(viper.AllSettings())
}

// secretConfigFileMode is the permission set config.yaml must carry once it
// holds plaintext cluster credentials.
const secretConfigFileMode = 0600

// defaultConfigFileMode is what a secret-less config.yaml is created with,
// matching viper, so a shared config directory stays readable by everyone.
const defaultConfigFileMode = 0644

// PrepareSecretConfigWrite restricts config.yaml to 0600 *before* a write
// that will persist a secret. Viper opens the file with O_CREATE|O_TRUNC and
// mode 0644, which only takes effect when the file does not yet exist, so
// pre-creating (or tightening) it here means the secret is never briefly
// world-readable. Secret-less configs are left alone so a shared config directory
// install stays readable by every user. Callers must treat a failure as fatal
// to the write.
func PrepareSecretConfigWrite() error {
	if !configHasSecrets() {
		return nil
	}
	path := ConfigFilePath()
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, secretConfigFileMode)
	if err == nil {
		return f.Close()
	}
	if !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("could not create %s with restricted permissions: %w", path, err)
	}
	return restrictConfigFile(path)
}

// seedConfigFile writes the initial config.yaml for a directory that does not
// have one yet. Viper may already hold values read from a different directory —
// a config-directory switch carries them over — so the seed can carry cluster
// passwords, and viper would create the file 0644 and expose them until a
// chmod caught up.
//
// The file is built beside its destination and published with a hard link.
// That settles three concerns at once: the content and the permissions are
// complete before the name exists, so no other process can ever observe an
// empty or world-readable config.yaml; and link — unlike rename — fails when
// the destination is already there, so a config.yaml that appeared since the
// failed read, written by another Golem process racing this first run, is
// reported rather than replaced.
func seedConfigFile(path string) error {
	mode := os.FileMode(defaultConfigFileMode)
	if configHasSecrets() {
		mode = secretConfigFileMode
	}

	// The suffix matters: viper picks its output format from the extension.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.yaml")
	if err != nil {
		return fmt.Errorf("could not stage %s: %w", path, err)
	}
	staged := tmp.Name()
	defer func() { _ = os.Remove(staged) }()
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not stage %s: %w", path, err)
	}

	if err := viper.WriteConfigAs(staged); err != nil {
		return fmt.Errorf("could not write %s: %w", path, err)
	}
	// WriteConfigAs rebinds viper to whatever it wrote, which must not outlive
	// this function — the destination is the file viper reads and writes.
	viper.SetConfigFile(path)

	if err := os.Chmod(staged, mode); err != nil {
		return fmt.Errorf("could not set permissions for %s: %w", path, err)
	}
	if err := os.Link(staged, path); err != nil {
		return fmt.Errorf("could not create %s: %w", path, err)
	}
	return nil
}

// SecureConfigFile tightens config.yaml to 0600 when it contains secrets.
// Permission-free (secret-less) configs are left alone so a shared
// shared install stays readable by every user.
func SecureConfigFile() error {
	if !configHasSecrets() {
		return nil
	}
	path := ConfigFilePath()
	if path == "" {
		return nil
	}
	return restrictConfigFile(path)
}

// ReloadAndSecureConfigFile re-reads config.yaml and re-applies the secret
// file mode. Hardening normally happens during InitConfig, which runs before
// a command executes, so anything that rewrites the file out of band — most
// obviously `gol config edit` — must call this on success. Without it a
// secret added by the editor stays world-readable until the next Golem
// invocation.
func ReloadAndSecureConfigFile() error {
	path := ConfigFilePath()
	if path == "" {
		return nil
	}
	// Rebuild viper from the defaults and the file rather than layering another
	// read on top of the running process's state. ReadInConfig does not clear
	// explicit overrides, and the running process may have installed one (for
	// example `config remote remove` Sets a whole remotes map) which outranks
	// the file. A password the editor just added would then be invisible to secret
	// detection and the file would stay world-readable, which is precisely the
	// case this function exists to prevent.
	readErr := reloadFromConfigFile(path)
	secErr := secureAfterRead(readErr)
	if readErr != nil {
		readErr = fmt.Errorf("re-reading config: %w", readErr)
	}
	return errors.Join(readErr, secErr)
}

// configFileMissing reports whether a ReadInConfig error simply means there is
// no config file yet. An explicitly bound path that does not exist surfaces as
// a *fs.PathError rather than ConfigFileNotFoundError; both mean the same thing.
func configFileMissing(err error) bool {
	var notFound viper.ConfigFileNotFoundError
	return errors.As(err, &notFound) || errors.Is(err, os.ErrNotExist)
}

// secureAfterRead applies the config file permissions once a read attempt has
// finished. When the file failed to parse, viper holds none of its values, so
// secret detection would fail open — the file is then restricted regardless,
// because the very content that could not be parsed may hold a password.
func secureAfterRead(readErr error) error {
	if readErr == nil || configFileMissing(readErr) {
		return SecureConfigFile()
	}
	path := ConfigFilePath()
	if path == "" {
		return nil
	}
	return restrictConfigFile(path)
}

// restrictConfigFile chmods path to 0600. A missing file is not an error:
// there is nothing to expose.
func restrictConfigFile(path string) error {
	if err := os.Chmod(path, secretConfigFileMode); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("could not restrict permissions on %s to %#o — it may hold a plaintext password readable by other users: %w",
			path, secretConfigFileMode, err)
	}
	return nil
}

// bindAndReadConfigFile pins viper to the resolved directory's config.yaml and
// reads it, seeding a default file when there is none yet. The read error is
// returned so the caller can decide how to harden the file.
//
// The file is bound explicitly rather than through viper's search path:
// AddConfigPath only appends and viper caches the file it resolved on a
// previous call, so after SetConfigDir switches directories a search-based
// setup would keep reading and writing the old file. ConfigFilePath already
// treats config.yaml as the single config file name, so pinning it here also
// removes a divergence between the two.
func bindAndReadConfigFile(carried bool) error {
	configFile := filepath.Join(configDir, configFileName)
	viper.SetConfigType("yaml")
	viper.SetConfigFile(configFile)

	err := viper.ReadInConfig()
	if configFileMissing(err) {
		return seedOrLoadConcurrentConfigFile(configFile, err)
	}
	// The destination already has a config.yaml, so nothing needed seeding and
	// the previous directory's state has no claim here — whether the file read
	// cleanly or not. Carrying on would let those overrides mask this file's
	// values and let the next repair pass write the masked map back over it.
	if carried {
		err = reloadFromConfigFile(configFile)
	}
	if err == nil || configFileMissing(err) {
		return err
	}
	// The file exists but could not be parsed. Its contents are unknown, so
	// nothing may be written back: the repair passes would populate viper from
	// defaults and WriteConfig the result straight over it, turning a typo into
	// data loss. InitConfig still hardens it to 0600 — an unreadable file is
	// exactly as likely to hold a plaintext password as a readable one.
	log.Warn("could not read config file", "path", configFile, "err", err)
	return fmt.Errorf("%w: %s: %w", errConfigFileUnusable, configFile, err)
}

// reloadFromConfigFile rebuilds viper from the built-in defaults and the file
// that is actually on disk, discarding everything else. viper.Set installs
// highest-precedence overrides that survive a rebind, so a plain re-read would
// leave them in place; a bare Reset would take the defaults with them, which is
// why they are registered again here.
func reloadFromConfigFile(configFile string) error {
	viper.Reset()
	registerDefaults()
	viper.SetConfigType("yaml")
	viper.SetConfigFile(configFile)
	return viper.ReadInConfig()
}

// errConfigFileUnusable marks a directory whose config.yaml could neither be
// read nor created. Later repair passes write the configuration back out, so
// they must not run against a target that could not be initialised.
var errConfigFileUnusable = errors.New("config file could not be initialised")

// seedOrLoadConcurrentConfigFile writes the default config.yaml for a
// directory that has none, and resolves the race the exclusive seed exists to
// detect.
//
// A file that appeared between the failed read and the write belongs to
// another Golem process, and it wins. The state in hand was assembled on the
// assumption that the destination was empty — during a directory switch it is
// the *previous* directory's configuration — so letting a repair pass write it
// back out would overwrite that process's file and undo the O_EXCL guard.
// Viper is therefore rebuilt from defaults and the file that is actually there.
func seedOrLoadConcurrentConfigFile(configFile string, readErr error) error {
	seedErr := seedConfigFile(configFile)
	switch {
	case seedErr == nil:
		return readErr
	case !errors.Is(seedErr, os.ErrExist):
		log.Warn("could not write default config", "path", configFile, "err", seedErr)
		return fmt.Errorf("%w: %s: %w", errConfigFileUnusable, configFile, seedErr)
	}

	log.Debug("config file was created by another process while seeding; loading it instead",
		"path", configFile)
	return reloadFromConfigFile(configFile)
}

// registerDefaults installs every built-in setting. It runs before the config
// file is read, and again whenever viper has to be rebuilt from scratch, so
// callers always get sensible values even when no config directory is
// available.
func registerDefaults() {
	viper.SetDefault("auto-update", true)
	viper.SetDefault("show-task-output", false)
	viper.SetDefault("ai-model", "claude-sonnet-4.6")
	viper.SetDefault(keyLastUpdateCheck, "")
	// Set completion-file default based on the resolved config directory.
	setCompletionFileDefault()
	viper.SetDefault("always-show-timeline", false)
	viper.SetDefault("docker-network-host", true)
	viper.SetDefault("use-sudo", true)
	viper.SetDefault(keyFloatingTagPattern, DefaultFloatingTagPattern)
	viper.SetDefault(keyActiveCluster, "")
}

// UnreadableConfigError reports a config file that exists but could not be
// turned into a configuration — a YAML syntax error, a document of the wrong
// shape, or an I/O failure reading it.
//
// It is deliberately distinct from viper.ConfigFileNotFoundError. An absent
// file means "first run", and seeding it with defaults is correct. A file that
// is present but unreadable means the opposite: there is user data there that
// Golem failed to understand, and writing over it destroys it.
type UnreadableConfigError struct {
	// Path is the config file Golem tried to read.
	Path string
	// Err is the underlying parse or I/O failure.
	Err error
}

func (e *UnreadableConfigError) Error() string {
	return fmt.Sprintf("config file %s could not be read: %v", e.Path, e.Err)
}

func (e *UnreadableConfigError) Unwrap() error { return e.Err }

// unreadableConfigPath names the file a read failure refers to. viper records
// the file it located before parsing it, so ConfigFileUsed is set even when the
// read failed; the fallback covers the case where it is not, because an error
// that cannot name the file it is about is not actionable.
func unreadableConfigPath() string {
	if used := viper.ConfigFileUsed(); used != "" {
		return used
	}
	return filepath.Join(configDir, "config.yaml")
}

// configFileExists reports whether the config file is present on disk. It
// distinguishes the fatal case (a file that exists but cannot be parsed)
// from the tolerated one (an absent file whose defaults could not be seeded).
// os.Stat needs only directory-traversal permission, so it still succeeds for
// a mode-0000 file, which is exactly a "present but unreadable" config.
func configFileExists() bool {
	_, err := os.Stat(unreadableConfigPath())
	return err == nil
}

// InitConfig ensures the config directory and config.yaml exist and loads
// the file via viper. It is designed to be called before every command.
//
// It returns a non-nil error only when the config file exists but cannot be
// read. That case is fatal by design: the caller must abort, because the only
// alternative — continuing with an empty in-memory config — is what let a
// single typo destroy a hand-maintained config file. All other
// problems (an unavailable config directory, a failed write of the defaults)
// are logged and tolerated, since they cost the user nothing.
func InitConfig() error {
	if configDir == "" {
		configDir = effectiveDefaultConfigDir()
	}
	carried := configDirChanged()

	// Register defaults first so callers always get sensible values even
	// when the config directory is unavailable (e.g. in CI or tests).
	registerDefaults()

	if configDir == "" {
		log.Warn("could not determine config directory, skipping config")
		return nil
	}

	if err := ensureConfigDir(); err != nil {
		log.Warn("config directory could not be created — configuration will not be saved",
			"path", configDir, "err", err)
		return nil
	}

	warnIfConfigDirReadOnly()

	log.Debug("using golem config directory", "path", configDir)

	readErr := bindAndReadConfigFile(carried)
	loadedConfigDir = configDir

	// A pre-existing config.yaml may still be world-readable while holding
	// plaintext cluster passwords; tighten it on every run, including one that
	// could not read it. This is a read path, so a failure is reported but not
	// fatal — the write paths propagate it instead.
	if err := secureAfterRead(readErr); err != nil {
		log.Warn("config file permissions", "err", err)
	}

	// Everything below writes the configuration back out, so none of it may run
	// against a file that could neither be read nor created.
	if errors.Is(readErr, errConfigFileUnusable) {
		// A file that is present but could not be parsed is fatal:
		// continuing would populate viper from defaults and write that straight
		// over the user's data. Report it so the caller aborts before any
		// command runs, and leave the file untouched. An *absent* file whose
		// defaults simply could not be seeded (e.g. a read-only config dir) is
		// not fatal — nothing is at risk — so fall through to a warning and run
		// with in-memory defaults, preserving the non-root/CI behaviour.
		if configFileExists() {
			return &UnreadableConfigError{Path: unreadableConfigPath(), Err: readErr}
		}
		log.Warn("configuration will not be saved",
			"path", ConfigFilePath(), "err", readErr, "hint", configDirHint)
		return nil
	}

	migrateGeneratedCompletionFile()

	if errs := ValidateConfig(); len(errs) > 0 {
		for _, e := range errs {
			log.Warn("config validation", "err", e)
		}
	}

	return nil
}

// AutoUpdate returns the value of the auto-update setting.
// Defaults to true when the key is absent or the config was not loaded.
// Use "gol update" for on-demand updates.
func AutoUpdate() bool {
	return viper.GetBool("auto-update")
}

// ShowTaskOutput returns whether sub-task output should remain visible
// after a successful completion. When false (the default), only the ✓
// summary line is shown; output is always shown on failure regardless.
func ShowTaskOutput() bool {
	return viper.GetBool("show-task-output")
}

// AlwaysShowTimeline reports whether the pipeline timeline view should be
// shown by default for multi-step commands (build, deploy).
func AlwaysShowTimeline() bool {
	return viper.GetBool("always-show-timeline")
}

// DockerNetworkHost reports whether docker build invocations should use
// --network=host so that RUN steps share the host's network stack. This
// is required in environments where Docker's default bridge network
// cannot reach internal registries (e.g. WSL2 behind a corporate proxy).
// Defaults to true.
func DockerNetworkHost() bool {
	return viper.GetBool("docker-network-host")
}

// UseSudo reports whether golem should use sudo for local privileged commands.
// Defaults to true; the --no-sudo flag forces this off for one invocation.
func UseSudo() bool {
	return overrideBool("use-sudo")
}

// AIModel returns the configured AI model name used for error analysis.
func AIModel() string {
	return viper.GetString("ai-model")
}

// PullRegistry returns the Docker registry host that `build` subcommands pull
// build images from, as configured by `registries.pull`. It is "" when none is
// configured, in which case image references are used as they are written.
func PullRegistry() string {
	return viper.GetString(keyRegistriesPull)
}

// PushRegistry returns the default Docker registry host that `publish images`
// pushes to when neither --registry nor --cluster is supplied, as configured by
// `registries.push`. It is "" when none is configured.
func PushRegistry() string {
	return viper.GetString(keyRegistriesPush)
}

// FloatingTagsArtifactoryURL returns the configured Artifactory base URL used
// by the floating-tag refresh feature (e.g.
// "https://artifactory.example.com/artifactory"). Empty when unset; callers
// should treat an empty value as "must be supplied via flag".
func FloatingTagsArtifactoryURL() string {
	return viper.GetString(keyFloatingArtifactoryURL)
}

// FloatingTagsReleaseRepoKey returns the Artifactory repository key for the
// release channel used by the floating-tag refresh (e.g.
// "docker-hardened-release-local"). Empty when unset.
func FloatingTagsReleaseRepoKey() string {
	return viper.GetString(keyFloatingReleaseRepo)
}

// FloatingTagsPrereleaseRepoKey returns the Artifactory repository key for the
// prerelease channel used by the floating-tag refresh (e.g.
// "docker-hardened-prerelease-local"). Empty when unset.
func FloatingTagsPrereleaseRepoKey() string {
	return viper.GetString(keyFloatingPrereleaseRepo)
}

// FloatingTagsPattern returns the regular expression used to identify floating
// tags. Defaults to DefaultFloatingTagPattern when unset.
func FloatingTagsPattern() string {
	if p := viper.GetString(keyFloatingTagPattern); p != "" {
		return p
	}
	return DefaultFloatingTagPattern
}

// LastUpdateCheck returns the value of the last-update-check setting as a
// time.Time. Returns the zero time if the value is empty or unparseable.
func LastUpdateCheck() time.Time {
	s := viper.GetString(keyLastUpdateCheck)
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// SetLastUpdateCheck persists the given time as the last-update-check
// timestamp in the config file.
func SetLastUpdateCheck(t time.Time) {
	viper.Set(keyLastUpdateCheck, t.Format(time.RFC3339))
	if err := viper.WriteConfig(); err != nil {
		log.Debug("could not persist last-update-check", "err", err)
	}
}

// CompletionFile returns the path where shell completion should be written
// after an auto-update. It defaults to gol.completion inside the config
// directory. A leading "~/" in a configured value means the home directory.
func CompletionFile() string {
	path := viper.GetString(keyCompletionFile)
	rest, ok := strings.CutPrefix(path, "~/")
	if !ok {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, rest)
}

// ConfigFilePath returns the path to the active config.yaml file. If the
// config has been loaded by viper it returns viper.ConfigFileUsed(); otherwise
// it falls back to <configDir>/config.yaml.
func ConfigFilePath() string {
	if p := viper.ConfigFileUsed(); p != "" {
		return p
	}
	dir := configDir
	if dir == "" {
		dir = DefaultConfigDir()
	}
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, configFileName)
}

// ActiveCluster returns the value of the active-cluster setting.
// Returns an empty string when the key is absent or unset.
func ActiveCluster() string {
	return viper.GetString(keyActiveCluster)
}

// ClusterNames returns a sorted list of cluster names defined in the config.
func ClusterNames() []string {
	raw := viper.GetStringMap(keyClusters)
	names := make([]string, 0, len(raw))
	for k := range raw {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// GetCluster returns the cluster configuration for the given name.
// It reads from the "clusters.<name>" key in the config file.
// Returns an error if the cluster is not defined or has no kube-context.
// Registries are optional; see RequirePushRegistries.
func GetCluster(name string) (*ClusterConfig, error) {
	key := fmt.Sprintf(fmtClusterKey, name)
	if !viper.IsSet(key) {
		return nil, fmt.Errorf("cluster %q is not defined in %s/config.yaml — add a clusters.%s section", name, configDir, name)
	}

	var cfg ClusterConfig
	if err := viper.UnmarshalKey(key, &cfg); err != nil {
		return nil, fmt.Errorf("parsing cluster %q config: %w", name, err)
	}

	if cfg.KubeContext == "" {
		return nil, fmt.Errorf("cluster %q has no kube-context configured", name)
	}

	return &cfg, nil
}

// RequirePushRegistries rejects a cluster that has no registries before an
// image-pushing command uses it. GetCluster accepts such entries (show and
// switch need only a kube-context), but a push loop over an empty list would
// push nothing and still report success.
func RequirePushRegistries(name string, cfg *ClusterConfig) error {
	if len(cfg.Registries) == 0 {
		return fmt.Errorf("cluster %q has no registries configured — add a registries list to clusters.%s in %s/config.yaml to push images to it", name, name, configDir)
	}
	return nil
}

// HelmRemoteNames returns a sorted list of helm remote names defined in the config.
func HelmRemoteNames() []string {
	raw := viper.GetStringMap(keyRemotesHelm)
	names := make([]string, 0, len(raw))
	for k := range raw {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// DockerRemoteNames returns a sorted list of docker remote names defined in the config.
func DockerRemoteNames() []string {
	raw := viper.GetStringMap(keyRemotesDocker)
	names := make([]string, 0, len(raw))
	for k := range raw {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// GetHelmRemote returns the helm remote configuration for the given name.
func GetHelmRemote(name string) (*HelmRemoteConfig, error) {
	key := fmt.Sprintf(fmtHelmRemoteKey, name)
	if !viper.IsSet(key) {
		return nil, fmt.Errorf(errFmtRemoteNotFound, remoteTypeHelm, name, key)
	}
	var cfg HelmRemoteConfig
	if err := viper.UnmarshalKey(key, &cfg); err != nil {
		return nil, fmt.Errorf("parsing helm remote %q config: %w", name, err)
	}
	if cfg.URL == "" {
		return nil, fmt.Errorf(errFmtRemoteNoURL, remoteTypeHelm, name, key)
	}
	return &cfg, nil
}

// GetDockerRemote returns the docker remote configuration for the given name.
func GetDockerRemote(name string) (*DockerRemoteConfig, error) {
	key := fmt.Sprintf(fmtDockerRemoteKey, name)
	if !viper.IsSet(key) {
		return nil, fmt.Errorf(errFmtRemoteNotFound, remoteTypeDocker, name, key)
	}
	var cfg DockerRemoteConfig
	if err := viper.UnmarshalKey(key, &cfg); err != nil {
		return nil, fmt.Errorf("parsing docker remote %q config: %w", name, err)
	}
	if cfg.URL == "" {
		return nil, fmt.Errorf(errFmtRemoteNoURL, remoteTypeDocker, name, key)
	}
	return &cfg, nil
}

// AddHelmRemote adds or updates a named helm remote in the config.
func AddHelmRemote(name string, cfg HelmRemoteConfig) error {
	key := fmt.Sprintf(fmtHelmRemoteKey, name)
	viper.Set(key, map[string]interface{}{"url": cfg.URL})
	if err := viper.WriteConfig(); err != nil {
		return fmt.Errorf(errSaveConfig, err)
	}
	return nil
}

// AddDockerRemote adds or updates a named docker remote in the config.
func AddDockerRemote(name string, cfg DockerRemoteConfig) error {
	key := fmt.Sprintf(fmtDockerRemoteKey, name)
	viper.Set(key, map[string]interface{}{"url": cfg.URL})
	if err := viper.WriteConfig(); err != nil {
		return fmt.Errorf(errSaveConfig, err)
	}
	return nil
}

// RemoveHelmRemote removes a named helm remote from the config.
func RemoveHelmRemote(name string) error {
	m := viper.GetStringMap(keyRemotesHelm)
	if _, ok := m[name]; !ok {
		return fmt.Errorf("helm remote %q not found", name)
	}
	delete(m, name)
	viper.Set(keyRemotesHelm, m)
	if err := viper.WriteConfig(); err != nil {
		return fmt.Errorf(errSaveConfig, err)
	}
	return nil
}

// RemoveDockerRemote removes a named docker remote from the config.
func RemoveDockerRemote(name string) error {
	m := viper.GetStringMap(keyRemotesDocker)
	if _, ok := m[name]; !ok {
		return fmt.Errorf("docker remote %q not found", name)
	}
	delete(m, name)
	viper.Set(keyRemotesDocker, m)
	if err := viper.WriteConfig(); err != nil {
		return fmt.Errorf(errSaveConfig, err)
	}
	return nil
}

// ValidateConfig checks the loaded configuration against the expected schema
// and returns a slice of validation errors. An empty slice means the config
// is valid. This is called automatically from InitConfig and can also be
// called explicitly after config operations.
func ValidateConfig() []error {
	var errs []error

	// Validate clusters structure: each cluster must have the required fields.
	clusters := viper.GetStringMap(keyClusters)
	for name := range clusters {
		key := fmt.Sprintf(fmtClusterKey, name)
		var cfg ClusterConfig
		if err := viper.UnmarshalKey(key, &cfg); err != nil {
			errs = append(errs, fmt.Errorf("cluster %q: invalid structure: %w", name, err))
			continue
		}

		if cfg.KubeContext == "" {
			errs = append(errs, fmt.Errorf("cluster %q: missing required field \"kube-context\"", name))
		}
	}

	// Validate active-cluster references an existing cluster.
	// Use viper.IsSet (which resolves across all configuration layers)
	// rather than the clusters map from GetStringMap, because a call to
	// viper.Set("clusters.<name>", ...) elsewhere may cause
	// GetStringMap("clusters") to return only the overridden entry,
	// omitting clusters defined only in the config file layer.
	ac := viper.GetString(keyActiveCluster)
	if ac != "" {
		if !viper.IsSet(fmt.Sprintf(fmtClusterKey, ac)) {
			errs = append(errs, fmt.Errorf("active-cluster %q is not defined in clusters", ac))
		}
	}

	return errs
}
