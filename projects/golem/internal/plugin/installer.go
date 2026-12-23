package plugin

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/charmbracelet/log"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
)

// Package-level function variables for testability.
var (
	runGitFn     = runGit
	runShellFn   = runShell
	runCommandFn = runCommand
	osMkdirAll   = os.MkdirAll
	osRemoveAll  = os.RemoveAll
	osStat       = os.Stat
	osMkdirTemp  = os.MkdirTemp
	osRename     = os.Rename
	copyDirFn    = copyDir
	moveDirFn    = moveDir
)

// Shared error format strings extracted to avoid duplicate string literals
// (SonarQube S1192).
const (
	errFmtCreatingTempDir = "creating temp dir: %w"
)

// shorthandRe matches GitHub shorthand like "org/repo" or "org/repo@ref".
var shorthandRe = regexp.MustCompile(`^([^/]+/[^/@]+)(?:@(.+))?$`)

// InstallOpts controls plugin installation behavior.
type InstallOpts struct {
	Force      bool
	FromSource string // repo (org/repo or URL) to clone and find plugin in projects/ subdir
	Branch     string // git branch/tag for --from-source (empty: the repository's default branch)
	Name       string // plugin name hint for discovering plugin-specific releases
	// Checksum is a user-supplied expected SHA-256 of the release asset, either
	// bare hex or "sha256:<hex>". It is the only integrity source that survives
	// a compromised release, because an attacker able to replace the asset can
	// replace the digest GitHub publishes beside it.
	Checksum string
	// CLIVersion is the running gol version. A first-party plugin installed
	// by bare name comes from the core release tagged with it, or from the
	// latest release when it is not a release version.
	CLIVersion string
	// Repo is the "owner/name" to install a plugin name from (--repo),
	// whatever the plugin index says.
	Repo string
	// Hooks says what to do about an install hook that needs consent (§5).
	Hooks HookPolicy
}

// UpdateResult describes the outcome of a plugin update.
type UpdateResult struct {
	Name       string
	OldVersion string
	NewVersion string
	// activeVersion is the store's name for the active version the update
	// started from: its directory, which differs from OldVersion (the
	// manifest's) for a migrated version. placeUpdate requires it unchanged.
	activeVersion string
	UpToDate      bool
	Skipped       bool // true if plugin has no updatable source
	// Disabled records that the plugin was disabled before the update and
	// still is. An update changes a plugin's code, not the user's decision
	// about whether to run it, so the state is carried across and reported.
	Disabled bool
	// AssetChanged records that the user accepted a release asset that
	// changed since it was installed from the same release tag and platform:
	// its bytes, its URL, or both. PreviousSHA256 and NewSHA256 are the
	// recorded and the accepted digests, and are equal when only the URL
	// changed. PreviousAssetURL and NewAssetURL are the recorded and the
	// accepted asset URLs; they differ when the asset was renamed within its
	// release.
	AssetChanged     bool
	PreviousSHA256   string
	NewSHA256        string
	PreviousAssetURL string
	NewAssetURL      string
	Error            error
}

// UpdateOpts controls plugin update behavior.
type UpdateOpts struct {
	// AcceptAssetChange accepts a release asset that differs from the one
	// recorded at install for the same release tag and platform — other
	// bytes, or another asset URL — for the one legitimate cause of that: a
	// re-release with rebuilt artifacts. Without it such a change is refused.
	AcceptAssetChange bool
	// CLIVersion is the running gol version. A first-party plugin updates
	// from the core release tagged with it, or from the latest release when
	// it is not a release version.
	CLIVersion string
	// Hooks says what to do about an update hook that needs consent (§5).
	Hooks HookPolicy
}

// InstallResult describes what an install did.
type InstallResult struct {
	Manifest *PluginManifest
	// AlreadyInstalled reports that the same version was already installed,
	// so nothing changed.
	AlreadyInstalled bool
	// InstalledRelease and ResolvedRelease are the release tags of the
	// existing install and of the release this install resolved, set when
	// AlreadyInstalled and they differ. ReleasedBy names the repository those
	// releases belong to.
	InstalledRelease, ResolvedRelease string
	ReleasedBy                        string
}

// Install routes to the appropriate install strategy based on opts and source,
// returning the manifest of the installed plugin.
func Install(source, pluginDir string, opts InstallOpts) (*PluginManifest, error) {
	res, err := InstallDetailed(source, pluginDir, opts)
	if err != nil {
		return nil, err
	}
	return res.Manifest, nil
}

// InstallDetailed installs as Install does, and also reports whether the
// install found the plugin already in place and left it untouched. A version
// it placed is then asked to describe itself (§9.2).
func InstallDetailed(source, pluginDir string, opts InstallOpts) (InstallResult, error) {
	res, err := installDetailed(source, pluginDir, opts)
	if err == nil && !res.AlreadyInstalled && res.Manifest != nil {
		for _, w := range res.Manifest.Warnings() {
			log.Warn(w, "plugin", res.Manifest.Name)
		}
		describePlaced(pluginDir, res.Manifest.Name, res.Manifest.Version)
	}
	return res, err
}

func installDetailed(source, pluginDir string, opts InstallOpts) (InstallResult, error) {
	if err := validateChecksumOpt(source, opts); err != nil {
		return InstallResult{}, err
	}
	source, want, err := splitRange(source)
	if err != nil {
		return InstallResult{}, err
	}
	name, repo, err := splitSource(source, opts.Repo)
	if err != nil {
		return InstallResult{}, err
	}
	if !want.IsZero() {
		return installInRange(name, repo, pluginDir, want, opts)
	}
	if opts.FromSource != "" {
		if repo != "" {
			return InstallResult{}, errors.New("--from-source already names the repo; omit --repo and " + repo + ":")
		}
		return newInstallResult(installFromSource(source, pluginDir, opts))
	}
	named, ok, err := resolveSource(name, repo, pluginDir)
	if err != nil {
		return InstallResult{}, err
	}
	if ok {
		return installIndexed(named, pluginDir, opts)
	}
	if isLocalPath(source) {
		return newInstallResult(installFromLocal(source, pluginDir, opts))
	}
	return installFromRelease(source, pluginDir, opts)
}

// installInRange installs a `name@range` source (§1.5): through the index or
// the named repo only, at the newest version in want.
func installInRange(name, repo, pluginDir string, want vrange.Range, opts InstallOpts) (InstallResult, error) {
	if opts.FromSource != "" {
		return InstallResult{}, fmt.Errorf("--from-source builds a ref, not a version range; drop @%s", want)
	}
	named, ok, err := resolveSource(name, repo, pluginDir)
	if err != nil {
		return InstallResult{}, err
	}
	if !ok {
		return InstallResult{}, fmt.Errorf(
			"%w: %s@%s: a version range installs a plugin the index knows, and %q is not one; see `gol plugin search`",
			index.ErrUnknownPlugin, name, want, name)
	}
	named.want = want
	return installIndexed(named, pluginDir, opts)
}

// newInstallResult is the result of an install that wrote manifest into place.
func newInstallResult(manifest *PluginManifest, err error) (InstallResult, error) {
	if err != nil {
		return InstallResult{}, err
	}
	return InstallResult{Manifest: manifest}, nil
}

// expandTilde replaces a leading "~/" or bare "~" with the user's home directory.
func expandTilde(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return path
		}
		return filepath.Join(home, path[1:])
	}
	return path
}

// compareSemver compares two semantic version strings.
// Returns 1 if a > b, -1 if a < b, 0 if equal.
// Both versions may optionally have a "v" prefix.
func compareSemver(a, b string) int {
	parseVer := func(s string) (major, minor, patch int) {
		s = strings.TrimPrefix(s, "v")
		parts := strings.SplitN(s, ".", 3)
		if len(parts) >= 1 {
			major, _ = strconv.Atoi(parts[0])
		}
		if len(parts) >= 2 {
			minor, _ = strconv.Atoi(parts[1])
		}
		if len(parts) >= 3 {
			patchStr := strings.SplitN(parts[2], "-", 2)[0]
			patch, _ = strconv.Atoi(patchStr)
		}
		return
	}
	aMaj, aMin, aPat := parseVer(a)
	bMaj, bMin, bPat := parseVer(b)
	switch {
	case aMaj != bMaj:
		if aMaj > bMaj {
			return 1
		}
		return -1
	case aMin != bMin:
		if aMin > bMin {
			return 1
		}
		return -1
	case aPat != bPat:
		if aPat > bPat {
			return 1
		}
		return -1
	default:
		return 0
	}
}

// isLocalPath returns true when source is written as a local filesystem path.
// Only the text decides, never what the current directory holds: a bare name
// is the index's and "owner/name" is a repo, even where a folder of that name
// exists (§1.9 point 9).
func isLocalPath(source string) bool {
	return hasPathSyntax(source, filepath.Separator == '\\')
}

// hasPathSyntax reports whether source is ".", "..", or starts with "./",
// "../", "/" or "~"; on Windows '\' counts as '/', and a drive letter is a path
// too.
func hasPathSyntax(source string, windows bool) bool {
	if windows {
		if hasDriveLetter(source) {
			return true
		}
		source = strings.ReplaceAll(source, `\`, "/")
	}
	if source == "." || source == ".." {
		return true
	}
	return slices.ContainsFunc([]string{"./", "../", "/", "~"}, func(prefix string) bool {
		return strings.HasPrefix(source, prefix)
	})
}

// hasDriveLetter reports whether path starts as "C:" does.
func hasDriveLetter(path string) bool {
	if len(path) < 2 || path[1] != ':' {
		return false
	}
	letter := path[0] | 0x20 // ASCII lower case
	return letter >= 'a' && letter <= 'z'
}

// pluginNameRe is what a plugin name may be: letters, digits, '_' and '-',
// with inner dots. It is an allowlist because path rules differ by platform:
// Windows strips trailing dots and spaces, so "..." would name the plugin dir
// itself and "tools." the tools plugin.
var pluginNameRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]*[A-Za-z0-9_-])?$`)

// pluginDestDir is where plugin name is installed under pluginDir. The name
// comes from the manifest of whatever is being installed, so it is refused,
// before anything is written, unless [ValidateName] accepts it: a name such as
// "../x" would otherwise place the plugin, and the directories created for it,
// outside pluginDir. filepath.IsLocal also rejects names reserved on Windows,
// such as "nul".
func pluginDestDir(pluginDir, name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", fmt.Errorf("refusing to install the plugin: %w", err)
	}
	if !filepath.IsLocal(name) {
		return "", fmt.Errorf("refusing to install the plugin: %w %q: the name is reserved", ErrInvalidName, name)
	}
	return ChildDir(pluginDir, name)
}

// installFromLocal copies a plugin from a local directory.
func installFromLocal(source, pluginDir string, opts InstallOpts) (manifest *PluginManifest, err error) {
	source = expandTilde(source)
	absSource, err := filepath.Abs(source)
	if err != nil {
		return nil, fmt.Errorf("resolving source path: %w", err)
	}

	manifest, err = ParseManifest(filepath.Join(absSource, ManifestFileName))
	if err != nil {
		return nil, fmt.Errorf("reading local manifest: %w", err)
	}

	if _, err := pluginDestDir(pluginDir, manifest.Name); err != nil {
		return nil, err
	}
	// A local path is the user's own directory: its hook runs unasked (§5.2).
	if err = checkHookConsent(hookRun{manifest: manifest, kind: HookInstall, local: true}); err != nil {
		return nil, err
	}
	return placeInstall(pluginDir, manifest, stagedFrom{dir: absSource, copy: true}, opts.Force,
		&SourceInfo{Type: "local", LocalPath: absSource})
}

// stagedFrom is the tree an install puts into the store: copied, or moved
// when it is a scratch directory of the install's own.
type stagedFrom struct {
	dir  string
	copy bool
	// staging is the staging directory consent was asked for, which the
	// placement creates and runs the hook in; "" when no one was asked.
	staging string
	// base is the version an update started from. The update is refused when
	// it is no longer the plugin's active version once the store is locked;
	// "" asks for nothing.
	base string
}

// hookGate is the consent decision for a hook about to run in dir.
type hookGate func(dir string) error

// hookDir is the directory the hook of a placement runs in: its staging
// directory. The consent prompt named this same value (see allowHook), so
// what the user approves is where the hook runs.
func (pl *placement) hookDir() string { return pl.staging }

// askInstallHook asks consent for the install hook of manifest, a package in
// srcDir, before the store is locked, and returns the staging directory it
// named, for placeInstall. Without force a plugin already installed is
// refused first, so a question is not asked for an install that cannot happen
// (placeInstall checks again under the lock).
func askInstallHook(pluginDir string, manifest *PluginManifest, srcDir string, force bool, gate hookGate) (string, error) {
	if err := store.ValidateVersion(manifest.Version); err != nil {
		return "", fmt.Errorf("refusing to install the plugin: %w", err)
	}
	if !force {
		if err := refuseInstalledIn(pluginDir, manifest.Name); err != nil {
			return "", err
		}
	}
	if err := requirePrebuiltCommand(manifest, srcDir); err != nil {
		return "", err
	}
	return allowHook(pluginDir, manifest.Name, gate)
}

// placeInstall installs the plugin in from as a new version in the store,
// active once its install hook has run in the staging directory (§7.2).
// force replaces an installed plugin; without it one is refused.
func placeInstall(pluginDir string, manifest *PluginManifest, from stagedFrom, force bool, source *SourceInfo) (*PluginManifest, error) {
	if err := store.ValidateVersion(manifest.Version); err != nil {
		return nil, fmt.Errorf("refusing to install the plugin: %w", err)
	}
	pl, err := beginPlacementAt(pluginDir, manifest.Name, force, from.staging)
	if err != nil {
		return nil, err
	}
	defer pl.close()
	if err := pl.fill(from.dir, from.copy); err != nil {
		if from.copy {
			return nil, fmt.Errorf("copying plugin from %s: %w", from.dir, err)
		}
		return nil, fmt.Errorf("moving plugin to %s: %w", pl.staging, err)
	}
	if err := requirePrebuiltCommand(manifest, pl.staging); err != nil {
		return nil, err
	}
	if err := runInstallHook(manifest, pl.hookDir()); err != nil {
		return nil, err
	}
	if _, err := manifest.ResolveCommand(pl.staging); err != nil {
		log.Warn("plugin command not found after install", "plugin", manifest.Name, "err", err)
	}
	if err := pl.install(manifest.Version, source); err != nil {
		return nil, err
	}
	manifest.Source = source
	enabled := true
	if st, err := pl.s.State(); err == nil && st.Plugin(manifest.Name) != nil {
		enabled = st.Plugin(manifest.Name).Enabled
	}
	manifest.Enabled = &enabled
	return manifest, nil
}

// activeDir is the directory of the active version of name, "" when it is
// not installed.
func activeDir(pluginDir, name string) string {
	l, err := locateActive(pluginDir, name)
	if errors.Is(err, ErrNotInstalled) {
		return ""
	}
	return l.Dir
}

// installFromSource clones a repo and installs a plugin from its projects/ subdir.
func installFromSource(pluginName, pluginDir string, opts InstallOpts) (manifest *PluginManifest, err error) {
	url, _, err := parseSource(opts.FromSource)
	if err != nil {
		return nil, fmt.Errorf("parsing source repo: %w", err)
	}
	if _, err := githubSource(url); err != nil {
		return nil, err
	}

	tmpDir, err := os.MkdirTemp("", "golem-plugin-source-*")
	if err != nil {
		return nil, fmt.Errorf(errFmtCreatingTempDir, err)
	}
	defer func() { _ = osRemoveAll(tmpDir) }()

	if err := cloneRepo(url, opts.Branch, tmpDir); err != nil {
		return nil, err
	}

	dirs, err := layout.Load(tmpDir)
	if err != nil {
		return nil, err
	}
	projectPath := dirs.Projects + "/golem-" + pluginName
	projectDir := filepath.Join(tmpDir, filepath.FromSlash(projectPath))
	if _, err := osStat(projectDir); err != nil {
		return nil, fmt.Errorf("plugin %q not found in repository: expected %s/ directory", pluginName, projectPath)
	}

	manifest, err = ParseManifest(filepath.Join(projectDir, ManifestFileName))
	if err != nil {
		return nil, fmt.Errorf("invalid plugin manifest in %s/: %w", projectPath, err)
	}

	if _, err := pluginDestDir(pluginDir, manifest.Name); err != nil {
		return nil, err
	}
	// --from-source names both the plugin and the repo.
	if err := refuseReservedName(manifest.Name, url, pluginName); err != nil {
		return nil, err
	}
	staging, err := askInstallHook(pluginDir, manifest, projectDir, opts.Force, installHookGate(manifest, ConsentRepo(url), opts))
	if err != nil {
		return nil, err
	}
	return placeInstall(pluginDir, manifest, stagedFrom{dir: projectDir, copy: true, staging: staging}, opts.Force,
		&SourceInfo{Type: "git", URL: url, Ref: opts.Branch})
}

// installFromRelease downloads a GitHub release tarball, falling back to git clone.
func installFromRelease(source, pluginDir string, opts InstallOpts) (InstallResult, error) {
	url, ref, err := parseSource(source)
	if err != nil {
		return InstallResult{}, fmt.Errorf("parsing source: %w", err)
	}

	// Read once: the release is fetched from this repo, and consent is asked
	// of the repo the asset came from.
	repo, err := githubSource(url)
	if err != nil {
		return InstallResult{}, err
	}
	// Only a GitHub URL has releases to look for.
	if repo == "" {
		return newInstallResult(installFromGitLegacy(url, ref, pluginDir, opts))
	}
	org, name, _ := strings.Cut(repo, "/")
	asset, err := fetchReleaseAsset(org, name, ref, opts.Name)
	if err != nil {
		log.Warn("no release assets found, falling back to git clone", "source", source, "err", err)
		return newInstallResult(installFromGitLegacy(url, ref, pluginDir, opts))
	}

	return downloadAndInstallRelease(asset, url, ref, pluginDir, opts, nil)
}

// downloadAndInstallRelease fetches a release tarball and installs it. A
// non-nil want is the indexed plugin the asset was selected for: the
// tarball's manifest must name it, and without --force an install of it
// already in place is settled by keepIndexedInstall instead of refused.
func downloadAndInstallRelease(asset releaseAsset, url, ref, pluginDir string, opts InstallOpts, want *indexedPlugin) (res InstallResult, err error) {
	var wantName string
	if want != nil {
		wantName = want.name
	}
	tmpDir, err := os.MkdirTemp("", "golem-plugin-release-*")
	if err != nil {
		return InstallResult{}, fmt.Errorf(errFmtCreatingTempDir, err)
	}
	defer func() { _ = osRemoveAll(tmpDir) }()

	manifest, extractDir, sha, err := unpackReleaseAsset(asset, tmpDir, opts.Checksum, wantName)
	if err != nil {
		return InstallResult{}, err
	}

	if _, err := pluginDestDir(pluginDir, manifest.Name); err != nil {
		return InstallResult{}, err
	}
	// An indexed install holds the name it was resolved for; a direct one
	// names none.
	if err := refuseReservedName(manifest.Name, url, wantName); err != nil {
		return InstallResult{}, err
	}
	if err := requireCoreVersion(want, manifest, opts.CLIVersion); err != nil {
		return InstallResult{}, err
	}
	if want != nil && !opts.Force {
		installed := activeDir(pluginDir, manifest.Name)
		if kept, done, keepErr := keepIndexedInstall(want, installed, manifest, asset, sha, opts.Checksum); done || keepErr != nil {
			return kept, keepErr
		}
	}
	staging, err := askInstallHook(pluginDir, manifest, extractDir, opts.Force, installHookGate(manifest, asset.Repo, opts))
	if err != nil {
		return InstallResult{}, err
	}
	return newInstallResult(placeInstall(pluginDir, manifest, stagedFrom{dir: extractDir, staging: staging}, opts.Force,
		releaseSource(url, ref, asset, sha)))
}

// requireCoreVersion applies the `name@range` the user asked for to the
// version of a core-track plugin's own manifest, before it is placed.
func requireCoreVersion(want *indexedPlugin, manifest *PluginManifest, cliVersion string) error {
	if want == nil || want.entry.Track != index.TrackCore {
		return nil
	}
	return requireCoreInRange(manifest.Name, manifest.Version, cliVersion, want.want)
}

// unpackReleaseAsset downloads asset into tmpDir, verifies it, and extracts
// it, returning its manifest, the extracted tree and the asset's SHA-256. A
// non-empty wantName is the plugin the manifest must name.
func unpackReleaseAsset(asset releaseAsset, tmpDir, checksum, wantName string) (*PluginManifest, string, string, error) {
	tarPath := filepath.Join(tmpDir, asset.Name)
	if err := fetchAsset(asset, tarPath); err != nil {
		return nil, "", "", asKind(fmt.Errorf("downloading release asset: %w", err), ErrDownloadFailed)
	}

	// Before anything is unpacked and before any hook runs: the archive is
	// about to be extracted and executed with the user's privileges.
	sha, err := verifyAsset(tarPath, asset, checksum)
	if err != nil {
		return nil, "", "", err
	}

	extractDir := filepath.Join(tmpDir, "extracted")
	if err := extractTarGz(tarPath, extractDir); err != nil {
		return nil, "", "", fmt.Errorf("extracting release: %w", err)
	}

	manifest, err := ParseManifest(filepath.Join(extractDir, ManifestFileName))
	if err != nil {
		return nil, "", "", fmt.Errorf("reading release manifest: %w", err)
	}
	if wantName != "" && manifest.Name != wantName {
		return nil, "", "", fmt.Errorf("release asset %q holds plugin %q, not %q; refusing to install it",
			asset.Name, manifest.Name, wantName)
	}
	return manifest, extractDir, sha, nil
}

// installFromGitLegacy preserves the original git-clone install behavior.
func installFromGitLegacy(url, ref, pluginDir string, opts InstallOpts) (manifest *PluginManifest, err error) {
	tmpDir, err := os.MkdirTemp("", "golem-plugin-*")
	if err != nil {
		return nil, fmt.Errorf(errFmtCreatingTempDir, err)
	}
	defer func() { _ = osRemoveAll(tmpDir) }()

	if err := cloneRepo(url, ref, tmpDir); err != nil {
		return nil, err
	}

	manifest, err = ParseManifest(filepath.Join(tmpDir, ManifestFileName))
	if err != nil {
		return nil, fmt.Errorf("reading cloned manifest: %w", err)
	}

	if _, err := pluginDestDir(pluginDir, manifest.Name); err != nil {
		return nil, err
	}
	if err := refuseReservedName(manifest.Name, url, ""); err != nil {
		return nil, err
	}
	staging, err := askInstallHook(pluginDir, manifest, tmpDir, opts.Force, installHookGate(manifest, ConsentRepo(url), opts))
	if err != nil {
		return nil, err
	}
	// The clone's tracked plugin.yaml is left as committed: the install record
	// lives in the state file only (§5.9 ruling 4).
	return placeInstall(pluginDir, manifest, stagedFrom{dir: tmpDir, staging: staging}, opts.Force,
		&SourceInfo{Type: "git", URL: url, Ref: ref})
}

// Update checks for and applies updates based on the plugin's source type.
func Update(name, pluginDir string) (*UpdateResult, error) {
	return UpdateWithOpts(name, pluginDir, UpdateOpts{})
}

// UpdateWithOpts is Update with explicit options. A version it placed is then
// asked to describe itself (§9.2).
func UpdateWithOpts(name, pluginDir string, opts UpdateOpts) (*UpdateResult, error) {
	res, err := updateWithOpts(name, pluginDir, opts)
	if err == nil && res != nil && !res.UpToDate && !res.Skipped && res.NewVersion != "" {
		warnUpdated(pluginDir, name)
		describePlaced(pluginDir, name, res.NewVersion)
	}
	return res, err
}

// warnUpdated logs the warnings of the manifest an update just placed, as an
// install does (§9.4).
func warnUpdated(pluginDir, name string) {
	loc, err := locateActive(pluginDir, name)
	if err != nil {
		return
	}
	m, err := ParseManifest(filepath.Join(loc.Dir, ManifestFileName))
	if err != nil {
		return
	}
	for _, w := range m.Warnings() {
		log.Warn(w, "plugin", name)
	}
}

func updateWithOpts(name, pluginDir string, opts UpdateOpts) (*UpdateResult, error) {
	if _, err := ChildDir(pluginDir, name); err != nil {
		return nil, err
	}
	// An update of every plugin comes here with the names on disk.
	if err := ValidateRunnableName(pluginDir, name); err != nil {
		return nil, err
	}
	if err := refuseUnfinished(pluginDir); err != nil {
		return nil, err
	}
	loc, err := locateActive(pluginDir, name)
	if errors.Is(err, ErrNotInstalled) {
		return nil, fmt.Errorf("reading manifest for %s: %w (%w)", name, err, fs.ErrNotExist)
	}
	pluginPath := loc.Dir
	manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
	if err != nil {
		return nil, fmt.Errorf("reading manifest for %s: %w", name, err)
	}

	result := &UpdateResult{
		Name:          name,
		OldVersion:    manifest.Version,
		activeVersion: loc.Version,
		Disabled:      !manifest.IsEnabled(),
	}

	if manifest.Source == nil {
		result.Skipped = true
		return result, nil
	}

	switch manifest.Source.Type {
	case "git":
		return updateFromGit(gitUpdate{name: name, pluginDir: pluginDir, installed: pluginPath},
			manifest, result, opts.Hooks)
	case sourceTypeRelease:
		return updateFromRelease(name, pluginDir, manifest, result, opts)
	case "local":
		return updateFromLocal(name, pluginDir, manifest, result)
	default:
		result.Skipped = true
		return result, nil
	}
}

// gitOrigin is the consent key of the clone at pluginPath, read from its own
// git config: plugin.yaml is tracked, so upstream can write what it says of
// its source. The directory must be a work tree root, or git would act on
// whatever repository happens to hold the plugin directory.
func gitOrigin(name, pluginPath string) (string, error) {
	up, err := runGitFn("-C", pluginPath, "rev-parse", "--show-cdup")
	if err != nil || strings.TrimSpace(up) != "" {
		return "", fmt.Errorf("cannot update %s: %s is not a git checkout of its own; "+
			"reinstall it with `gol plugin install --force`", name, pluginPath)
	}
	// A clone with no origin has no known repo, which needs consent. get-url
	// applies url.<base>.insteadOf, so the key is the URL git fetches from.
	origin, _ := runGitFn("-C", pluginPath, "remote", "get-url", "origin")
	origin = strings.TrimSpace(origin)
	if _, err := githubSource(origin); err != nil {
		return "", fmt.Errorf("cannot update %s: %w", name, err)
	}
	return ConsentRepo(origin), nil
}

// sameSource reports whether two install records say the same.
func sameSource(a, b *SourceInfo) bool {
	return a != nil && b != nil && *a == *b
}

// gitUpdate is the clone a git update starts from.
type gitUpdate struct {
	name      string
	pluginDir string
	installed string // the active version's directory, never changed
}

// updateFromGit fetches and pulls the latest changes for a git-cloned plugin.
// The pull happens in a scratch copy of the active version, outside the store
// and so without its lock, so a refused or failed update leaves the installed
// version and the store exactly as they were. The copy is staged and becomes a
// version of its own only once consent was given and its hook has run (§7.2).
func updateFromGit(g gitUpdate, manifest *PluginManifest, result *UpdateResult, hooks HookPolicy) (*UpdateResult, error) {
	name := g.name
	repo, err := gitOrigin(name, g.installed)
	if err != nil {
		return nil, err
	}
	scratch, err := os.MkdirTemp("", "golem-plugin-update-*")
	if err != nil {
		return nil, fmt.Errorf(errFmtCreatingTempDir, err)
	}
	defer func() { _ = osRemoveAll(scratch) }()
	if err := copyDir(g.installed, scratch); err != nil {
		return nil, fmt.Errorf("copying %s to update it: %w", name, err)
	}
	if err := pullStaged(name, scratch); err != nil {
		return nil, err
	}
	updated, err := parseManifestFile(filepath.Join(scratch, ManifestFileName))
	if err != nil {
		return nil, fmt.Errorf("reading updated manifest for %s: %w", name, err)
	}
	if err := checkUpdatedName(name, updated, "new commit"); err != nil {
		return nil, err
	}

	result.NewVersion = updated.Version
	result.UpToDate = result.OldVersion == result.NewVersion

	// The record of where a plugin came from is golem's, not upstream's.
	if was, err := parseManifestFile(filepath.Join(g.installed, ManifestFileName)); err == nil &&
		!sameSource(was.Source, updated.Source) && (was.Source != nil || updated.Source != nil) {
		return nil, fmt.Errorf("updating %s: the new commit changes the install source in plugin.yaml; "+
			"the update is refused", name)
	}
	if err := requirePrebuiltCommand(updated, scratch); err != nil {
		return nil, fmt.Errorf("updating %s: %w", name, err)
	}
	staging, err := allowHook(g.pluginDir, name, updateHookGate(updated, repo, hooks))
	if err != nil {
		return nil, err
	}
	if err := placeUpdate(name, g.pluginDir, updated, stagedFrom{dir: scratch, copy: true, staging: staging, base: result.activeVersion}, manifest.Source); err != nil {
		return nil, err
	}
	return result, nil
}

// pullStaged fetches and fast-forwards the staged copy of a clone at dir.
// The installed clone is never pulled, so a refused update has nothing to
// return to.
func pullStaged(name, dir string) error {
	if _, err := runGitFn("-C", dir, "fetch", "--tags", "origin"); err != nil {
		return fmt.Errorf("fetching updates for %s: %w", name, err)
	}
	if _, err := runGitFn("-C", dir, "pull", "--ff-only"); err != nil {
		return fmt.Errorf("pulling updates for %s: %w", name, err)
	}
	return nil
}

// UpdateNameError is an update refused because the new package is another
// plugin, or one whose name no install accepts (§4.9 ruling 7). Nothing was
// replaced.
type UpdateNameError struct {
	code string
	msg  string
}

func (e *UpdateNameError) Error() string { return e.msg }

// Code is the error code a --json result reports: name-mismatch or
// invalid-name.
func (e *UpdateNameError) Code() string { return e.code }

// Error codes of an [UpdateNameError].
const (
	CodeNameMismatch = "name-mismatch"
	CodeInvalidName  = "invalid-name"
)

// checkUpdatedName refuses an update of name to a package that names another
// plugin. what says which package, for the message.
func checkUpdatedName(name string, updated *PluginManifest, what string) error {
	if err := ValidateName(updated.Name); err != nil {
		return &UpdateNameError{code: CodeInvalidName, msg: fmt.Sprintf(
			"updating %s: the %s names plugin %q, which is not a valid plugin name; %s was not changed",
			name, what, Printable(updated.Name), name)}
	}
	if updated.Name != name {
		return &UpdateNameError{code: CodeNameMismatch, msg: fmt.Sprintf(
			"updating %s: the %s holds plugin %q, not %q; %s was not changed",
			name, what, updated.Name, name, name)}
	}
	return nil
}

// installHookGate decides whether the install hook of manifest, from the repo
// the package was fetched from, may run in the directory it is given (§5.2).
func installHookGate(manifest *PluginManifest, repo string, opts InstallOpts) hookGate {
	return func(dir string) error {
		return checkHookConsent(hookRun{
			manifest: manifest, kind: HookInstall, repo: repo, dir: dir, policy: opts.Hooks,
		})
	}
}

// updateFromRelease checks for a newer release and installs it if available.
func updateFromRelease(name, pluginDir string, manifest *PluginManifest, result *UpdateResult, opts UpdateOpts) (*UpdateResult, error) {
	// A record naming two repos is refused, not read as either.
	if _, err := githubSource(manifest.Source.URL); err != nil {
		return nil, fmt.Errorf("cannot update %s: %w", name, err)
	}
	target, err := fetchUpdateAsset(name, manifest.Source, opts.CLIVersion)
	asset := target.asset
	// A fetch that failed says nothing about the installed plugin, so it is a
	// failed update and not a skipped one.
	if errors.Is(err, ErrDownloadFailed) {
		return nil, fmt.Errorf("fetching the release to update %s from: %w", name, err)
	}
	if err != nil {
		log.Debug("no release asset to update from", "plugin", name, "err", err)
		result.Skipped, result.Error = true, notOffered(name, manifest.Source, err)
		return result, nil
	}

	tmpDir, err := os.MkdirTemp("", "golem-plugin-update-*")
	if err != nil {
		return nil, fmt.Errorf(errFmtCreatingTempDir, err)
	}
	defer func() { _ = osRemoveAll(tmpDir) }()

	sha, changed, err := downloadVerifiedUpdate(name, tmpDir, asset, manifest.Source, target.renamedFrom(), opts)
	if err != nil {
		return nil, err
	}

	extractDir := filepath.Join(tmpDir, "extracted")
	if err := extractTarGz(filepath.Join(tmpDir, asset.Name), extractDir); err != nil {
		return nil, fmt.Errorf("extracting release: %w", err)
	}

	updated, err := parseManifestFile(filepath.Join(extractDir, ManifestFileName))
	if err != nil {
		return nil, fmt.Errorf("reading new release manifest: %w", err)
	}
	// The asset was selected for this plugin; an asset holding another one
	// would be installed, and recorded, under this plugin's name.
	if err := checkUpdatedName(name, updated, fmt.Sprintf("release asset %q", asset.Name)); err != nil {
		return nil, err
	}

	result.NewVersion = updated.Version
	// An accepted asset change is applied even at the same version: the user
	// accepted the new bytes, and recording a digest for bytes that are not
	// the ones installed would make the record a lie. So is a record made for
	// another platform, which names an asset this machine never installed:
	// left in place, it would keep the check off until a new release. And so
	// is a first-party plugin whose release moved (see followsAnotherRelease).
	if result.NewVersion == result.OldVersion && !changed && !recordedForAnotherPlatform(manifest.Source) &&
		!target.followsAnotherRelease(manifest.Source) {
		result.UpToDate = true
		return result, nil
	}
	if changed {
		result.AssetChanged = true
		result.PreviousSHA256 = manifest.Source.SHA256
		result.NewSHA256 = sha
		result.PreviousAssetURL = manifest.Source.AssetURL
		result.NewAssetURL = asset.URL
	}

	source := releaseSource(target.url(manifest.Source), "", asset, sha)
	if _, err := ChildDir(pluginDir, updated.Name); err != nil {
		return nil, err
	}
	if target.indexed != nil && target.indexed.moved() {
		_, _ = fmt.Fprintf(indexStderr, "%s: %s is now %s\n", name, target.indexed.recorded, target.indexed.entry.Repo)
	}
	return applyReleaseUpdate(name, pluginDir, updated, extractDir, source,
		updateHookGate(updated, asset.Repo, opts.Hooks), result)
}

// updateHookGate decides whether the update hook of updated, a release from
// repo it was fetched from, may run in the directory it is given (§5.2).
func updateHookGate(updated *PluginManifest, repo string, policy HookPolicy) hookGate {
	return func(dir string) error {
		return checkHookConsent(hookRun{
			manifest: updated, kind: HookUpdate, repo: repo, dir: dir, policy: policy,
		})
	}
}

// updateTarget is the asset an installed plugin updates to, and the index
// entry that chose it (nil for a repo the index does not cover).
type updateTarget struct {
	asset   releaseAsset
	indexed *indexedPlugin
}

// url is the repo URL the update records: the resolved repo for an indexed
// plugin (so a renamed repo or a moved plugin is recorded), else the old one.
func (t updateTarget) url(installed *SourceInfo) string {
	if t.indexed == nil {
		return installed.URL
	}
	return repoURL(t.indexed.entry.Repo)
}

// fetchUpdateAsset resolves the release asset an installed plugin updates to.
// A plugin whose recorded repo the index covers follows that repo's track
// (§1.5 point 1); any other plugin follows its repository's newest
// "plugins/<name>/*" release.
func fetchUpdateAsset(name string, source *SourceInfo, cliVersion string) (updateTarget, error) {
	if p, ok := indexedRelease(name, source); ok {
		asset, _, err := resolveIndexedAsset(p, cliVersion, false)
		return updateTarget{asset: asset, indexed: p}, err
	}
	org, repo := extractOrgRepo(source.URL)
	if org == "" || repo == "" {
		return updateTarget{}, fmt.Errorf("no GitHub repository in source URL %q", source.URL)
	}
	asset, err := fetchReleaseAsset(org, repo, "", name)
	return updateTarget{asset: asset}, err
}

// renamedFrom is the former name of the repo the update resolved to, when the
// install records it, and "" for any other change of repo.
func (t updateTarget) renamedFrom() string {
	if t.indexed == nil || !t.indexed.renamed {
		return ""
	}
	return t.indexed.recorded
}

// followsAnotherRelease reports whether an indexed plugin's update resolved a
// different release, or another repo, than the one it was installed from. A
// plugin's version can stay the same across releases, so the version alone
// would keep the previous release's package and record after `gol update`.
func (t updateTarget) followsAnotherRelease(installed *SourceInfo) bool {
	if t.indexed == nil {
		return false
	}
	if t.indexed.moved() {
		return true
	}
	was, wasKnown := installedSlot(installed)
	now, nowKnown := resolvedSlot(t.asset)
	return wasKnown && nowKnown && was.tag != now.tag
}

// downloadVerifiedUpdate downloads asset into tmpDir and checks it on both
// counts before anything is extracted: against the digest published for it,
// and against the record of what was installed. It returns the asset's
// SHA-256 and whether an accepted change to the installed asset occurred.
//
// An update downloads, extracts and executes exactly as an install does, so
// verifying only at install time would leave the same hole one command over.
// There is no --checksum here: an update resolves a version the user has not
// seen, so there is nothing for them to have pinned.
func downloadVerifiedUpdate(name, tmpDir string, asset releaseAsset, installed *SourceInfo, renamedFrom string, opts UpdateOpts) (string, bool, error) {
	tarPath := filepath.Join(tmpDir, asset.Name)
	if err := fetchAsset(asset, tarPath); err != nil {
		return "", false, asKind(fmt.Errorf("downloading release: %w", err), ErrDownloadFailed)
	}

	sha, err := verifyAsset(tarPath, asset, "")
	if err != nil {
		return "", false, err
	}

	changed, err := checkAssetProvenance(name, installed, asset, sha, renamedFrom, opts.AcceptAssetChange)
	if err != nil {
		return "", false, err
	}
	return sha, changed, nil
}

// releaseSource is the install record for a release asset: where the plugin
// came from, and exactly which bytes were installed.
func releaseSource(repoURL, ref string, asset releaseAsset, sha string) *SourceInfo {
	return &SourceInfo{
		Type:       sourceTypeRelease,
		URL:        repoURL,
		Ref:        ref,
		AssetName:  asset.Name,
		AssetURL:   asset.URL,
		SHA256:     sha,
		ReleaseTag: asset.Tag,
		Platform:   currentPlatform(),
	}
}

// applyReleaseUpdate installs a new release as a version of its own, active
// once its update hook has run (§7.2).
func applyReleaseUpdate(name, pluginDir string, updated *PluginManifest, extractDir string, source *SourceInfo, gate hookGate, result *UpdateResult) (*UpdateResult, error) {
	if err := requirePrebuiltCommand(updated, extractDir); err != nil {
		return nil, err
	}
	staging, err := allowHook(pluginDir, name, gate)
	if err != nil {
		return nil, err
	}
	if err := placeUpdate(name, pluginDir, updated, stagedFrom{dir: extractDir, staging: staging, base: result.activeVersion}, source); err != nil {
		return nil, err
	}
	return result, nil
}

// errChangedWhileAsked is the refusal of an update whose plugin was changed
// by another gol while the user was being asked about its hook.
var errChangedWhileAsked = errors.New("the plugin changed while you were asked; run update again")

// requireActive refuses when name is no longer installed with base as its
// active version, as it was when the update began. It runs under the store's
// lock, so what it sees is what the update then replaces. base "" asks for
// nothing.
func (pl *placement) requireActive(base string) error {
	if base == "" {
		return nil
	}
	st, err := pl.s.State()
	if err != nil {
		return err
	}
	if p := st.Plugin(pl.name); p == nil || p.Active != base {
		return fmt.Errorf("updating %s: %w", pl.name, errChangedWhileAsked)
	}
	return nil
}

// placeUpdate stages the tree in from, runs updated's update hook in it, and
// makes it the active version of name, provided from.base is still active.
func placeUpdate(name, pluginDir string, updated *PluginManifest, from stagedFrom, source *SourceInfo) error {
	pl, err := beginPlacementAt(pluginDir, name, true, from.staging)
	if err != nil {
		return err
	}
	defer pl.close()
	if err := pl.requireActive(from.base); err != nil {
		return err
	}
	if err := pl.fill(from.dir, from.copy); err != nil {
		return fmt.Errorf("installing update: %w", err)
	}
	if err := runUpdateHook(updated, pl.hookDir()); err != nil {
		return fmt.Errorf("running update hook: %w", err)
	}
	return pl.install(updated.Version, source)
}

// updateFromLocal compares versions and re-copies from the local source if the source version is newer.
func updateFromLocal(name, pluginDir string, manifest *PluginManifest, result *UpdateResult) (*UpdateResult, error) {
	sourcePath := manifest.Source.LocalPath
	if sourcePath == "" {
		result.Skipped = true
		return result, nil
	}

	if _, err := osStat(sourcePath); err != nil {
		log.Warn("local source path no longer exists"+requiredLocalHint(name), "plugin", name, "path", sourcePath)
		result.Skipped = true
		return result, nil
	}

	sourceManifest, err := parseManifestFile(filepath.Join(sourcePath, ManifestFileName))
	if err != nil {
		return nil, fmt.Errorf("reading source manifest: %w", err)
	}
	if err := checkUpdatedName(name, sourceManifest, "plugin at "+sourcePath); err != nil {
		return nil, err
	}

	result.NewVersion = sourceManifest.Version
	if compareSemver(sourceManifest.Version, manifest.Version) <= 0 {
		result.UpToDate = true
		return result, nil
	}
	if err := requirePrebuiltCommand(sourceManifest, sourcePath); err != nil {
		return nil, err
	}

	// A local path is the user's own directory: its hook runs unasked (§5.2).
	if err := checkHookConsent(hookRun{manifest: sourceManifest, kind: HookUpdate, local: true}); err != nil {
		return nil, err
	}
	source := &SourceInfo{Type: "local", LocalPath: sourcePath}
	if err := placeUpdate(name, pluginDir, sourceManifest, stagedFrom{dir: sourcePath, copy: true, base: result.activeVersion}, source); err != nil {
		return nil, err
	}
	return result, nil
}

// Remove deletes every installed version of a plugin and its record. A
// plugin whose migration failed is left to `gol plugin migrate`.
func Remove(name, pluginDir string) error {
	if _, err := ChildDir(pluginDir, name); err != nil {
		return err
	}
	s, err := writableStore(pluginDir)
	if err != nil {
		return err
	}
	if dir := failedLegacyDir(s, name); dir != "" {
		return fmt.Errorf("plugin %q was not migrated to the plugin store, so there is nothing of it to "+
			"remove there; to discard it, delete %s yourself and run `gol plugin migrate`", name, dir)
	}
	if err := s.RemovePlugin(name); err != nil {
		if errors.Is(err, store.ErrNotInStore) {
			return fmt.Errorf("plugin %q not found: %w", name, fs.ErrNotExist)
		}
		return fmt.Errorf("removing plugin %q: %w", name, err)
	}
	return nil
}

// failedLegacyDir is the old directory of name when the migration could not
// bring it into the store, "" otherwise.
func failedLegacyDir(s *store.Store, name string) string {
	st, err := s.State()
	if err != nil || st.Plugin(name) != nil || st.MigratedFrom == nil {
		return ""
	}
	if _, failed := st.MigratedFrom.Failed[name]; !failed {
		return ""
	}
	return filepath.Join(st.MigratedFrom.Dir, name)
}

// parseSource extracts a git URL and optional ref from various source formats.
func parseSource(source string) (url, ref string, err error) {
	if source == "" {
		return "", "", fmt.Errorf("empty source")
	}

	if isFullURL(source) {
		return splitURLRef(source)
	}

	if m := shorthandRe.FindStringSubmatch(source); m != nil {
		ref = m[2]
		return "https://github.com/" + m[1] + ".git", ref, nil
	}

	return "", "", fmt.Errorf("invalid source format: %q", source)
}

func isFullURL(source string) bool {
	return strings.Contains(source, "://") || strings.HasPrefix(source, "git@")
}

func splitURLRef(source string) (string, string, error) {
	// For git@ URLs like "git@github.com:org/repo.git@v1.0",
	// find the colon that separates host:path, then look for @ after .git
	if strings.HasPrefix(source, "git@") {
		colonIdx := strings.Index(source, ":")
		if colonIdx < 0 {
			return source, "", nil
		}
		// Look for @ref after the host:path portion
		afterColon := source[colonIdx+1:]
		if idx := strings.LastIndex(afterColon, "@"); idx > 0 {
			return source[:colonIdx+1+idx], afterColon[idx+1:], nil
		}
		return source, "", nil
	}

	// For https:// URLs, split on the last @ of the path: one before it is
	// the URL's user ("ssh://git@host/…"), not a ref.
	schemeEnd := strings.Index(source, "://")
	if schemeEnd < 0 {
		return source, "", nil
	}
	slash := strings.Index(source[schemeEnd+3:], "/")
	if idx := strings.LastIndex(source, "@"); slash >= 0 && idx > schemeEnd+3+slash {
		return source[:idx], source[idx+1:], nil
	}

	return source, "", nil
}

func cloneRepo(url, ref, dest string) error {
	// A clone resolves a branch or tag, both of which are mutable, and nothing
	// about the resulting tree is checksummed. There is no digest to check it
	// against, so the exposure is disclosed rather than verified.
	log.Warn("plugin source is NOT verified — cloning a mutable git ref, whose contents can "+
		"change between installs and are not checksummed", "url", url, "ref", displayRef(ref))

	args := []string{"clone", "--depth", "1"}
	if ref != "" {
		args = append(args, "--branch", ref)
	}
	args = append(args, url, dest)

	if _, err := runGitFn(args...); err != nil {
		return fmt.Errorf("cloning %s: %w", url, err)
	}
	return nil
}

// displayRef renders a git ref for a log line, naming the implicit default.
func displayRef(ref string) string {
	if ref == "" {
		return "(default branch)"
	}
	return ref
}

func runInstallHook(manifest *PluginManifest, pluginDir string) error {
	if manifest.Hooks == nil {
		return nil
	}
	if err := runLifecycleHook(manifest, pluginDir, manifest.Hooks.Install); err != nil {
		return fmt.Errorf("running install hook: %w", err)
	}
	return nil
}

// runUpdateHook runs the manifest's update hook, if it has one that applies.
func runUpdateHook(manifest *PluginManifest, pluginDir string) error {
	if manifest.Hooks == nil {
		return nil
	}
	return runLifecycleHook(manifest, pluginDir, manifest.Hooks.Update)
}

// runLifecycleHook runs hook in pluginDir unless it is empty or the plugin
// ships its command prebuilt.
//
// Every shipped hook is `task build`, which compiles the command and needs Go
// and task. A tarball packaged by `gol build plugin` already holds the
// compiled command and says so with `prebuilt: true`, so building again would
// only demand a toolchain the user may not have — the tools plugin exists to
// install that toolchain. A prebuilt manifest whose command is missing or not
// executable is a broken package, and is refused rather than built.
func runLifecycleHook(manifest *PluginManifest, pluginDir, hook string) error {
	if hook == "" {
		return nil
	}
	if manifest.Prebuilt {
		if err := requirePrebuiltCommand(manifest, pluginDir); err != nil {
			return err
		}
		log.Info("skipping hook: the plugin ships its command prebuilt", "plugin", manifest.Name, "hook", hook)
		return nil
	}
	return runHook(pluginDir, hook)
}

// requirePrebuiltCommand refuses a package that claims to ship its command
// prebuilt but does not hold it, executable, in dir. Such a package is broken
// whether or not it has a hook to skip, so every install and update checks it,
// before the package replaces anything where the path allows.
//
// A command that is, or sits behind, a symlink does not count: copying and
// extracting a plugin both skip symlinks, so the installed copy would not
// hold it.
func requirePrebuiltCommand(manifest *PluginManifest, dir string) error {
	if !manifest.Prebuilt {
		return nil
	}
	command, err := manifest.ResolveCommand(dir)
	if err == nil {
		err = rejectSymlinkedPath(dir, command)
	}
	if err != nil {
		return fmt.Errorf("plugin %q is packaged prebuilt but its command is not usable: %w", manifest.Name, err)
	}
	return nil
}

// rejectSymlinkedPath fails when target, a path under root, is or passes
// through a symlink.
func rejectSymlinkedPath(root, target string) error {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", root, err)
	}
	rel, err := filepath.Rel(absRoot, target)
	if err != nil {
		return fmt.Errorf("locating %s under %s: %w", target, root, err)
	}
	path := absRoot
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if err != nil {
			return fmt.Errorf("inspecting %s: %w", path, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("command path %s is a symlink, which is not installed", path)
		}
	}
	return nil
}

func runHook(pluginPath, hook string) error {
	log.Info("running hook", "dir", pluginPath, "cmd", Printable(hook))
	return runShellFn(pluginPath, hook)
}

// githubHost is the only host gh is asked to supply git credentials for.
const githubHost = "github.com"

// githubCredentialKey scopes the helper setting: git consults it only for
// https://github.com itself, so GitHub credentials are never offered to
// another host and other hosts keep the user's helpers.
const githubCredentialKey = "credential.https://" + githubHost + ".helper="

// ghCredentialHelper is gh's git credential helper. It reads the token from
// gh's own store at the moment git asks, so no token appears in argv, in the
// environment or in a saved remote URL.
const ghCredentialHelper = "!gh auth git-credential"

// ghLoggedInFn reports whether gh is installed and holds a github.com token; a
// seam for tests. The check is local and the token it prints is discarded.
var ghLoggedInFn = ghHoldsToken

// ghHoldsToken is the real [ghLoggedInFn]: it runs `gh auth token`.
func ghHoldsToken() bool {
	return exec.Command("gh", "auth", "token", "--hostname", githubHost).Run() == nil
}

// SetGHLoggedInForTests replaces the check of whether gh holds a github.com
// token, so that tests of other packages never run the real `gh auth token`
// and so never read the owner's credentials. It returns what restores it.
func SetGHLoggedInForTests(fn func() bool) (restore func()) {
	orig := ghLoggedInFn
	ghLoggedInFn = fn
	return func() { ghLoggedInFn = orig }
}

// gitCredentialArgs returns the `-c` options that let git authenticate to
// github.com through gh, so a private repository clones and fetches with the
// user's gh login. They apply to this one invocation only, and do what `gh
// auth setup-git` configures: the empty value first drops every helper
// configured so far for github.com, then gh's is added. Without the reset,
// git would hand gh's token to the user's helpers to `store` after a
// successful fetch, writing it to a credentials file or a keychain. When gh
// is missing or not logged in they are omitted, and the user's helpers work
// as they always did.
func gitCredentialArgs() []string {
	if !ghLoggedInFn() {
		return nil
	}
	return []string{
		"-c", githubCredentialKey,
		"-c", githubCredentialKey + ghCredentialHelper,
	}
}

// runGit returns what git printed on stdout alone, so that a warning on stderr
// is never read as a commit or a URL.
func runGit(args ...string) (string, error) {
	cmd := exec.Command("git", append(gitCredentialArgs(), args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		said := strings.TrimSpace(stderr.String() + string(out))
		return string(out), fmt.Errorf("git %s: %s: %w", args[0], said, err)
	}
	return string(out), nil
}

func runShell(dir, command string) error {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		// cmd.exe is the Windows equivalent of sh — the conventional default shell.
		// PowerShell 5.1 doesn't support && chaining and has unreliable exit-code propagation.
		cmd = exec.Command("cmd.exe", "/C", command)
	} else {
		cmd = exec.Command("sh", "-c", command)
	}
	env, err := hookEnv()
	if err != nil {
		return err
	}
	cmd.Dir = dir
	// The hook runs in a staging directory that becomes the version's own once
	// it succeeds; GOLEM_PLUGIN_DIR names where it runs (§7.2).
	cmd.Env = append(env, EnvPluginDir+"="+dir)
	cmd.Stdout = hookStdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// hookEnv is the environment a lifecycle hook runs with: the host's own, plus
// GOLEM_BIN and GOLEM_CONFIG_DIR.
//
// This is the second route to the same defect, and it is not reachable from the fix
// in buildEnvVars. Install and update hooks are run by the host through
// runShell, not through Execute, and every shipped hook is `task build`, whose
// Taskfile shells back into golem. Left alone, a `gol plugin install`
// driven by one build would keep compiling the plugin with whatever `gol`
// PATH resolves to — the defect surviving its own fix on a second path.
//
// The same child golem must also use the config directory the host selected.
// --config is read from the host's argv only, so without GOLEM_CONFIG_DIR the
// child would resolve its own default. Both are appended last, so they win
// over any ambient value already in os.Environ().
//
// runShell previously left cmd.Env nil, which inherits os.Environ(); building
// on os.Environ() preserves that inheritance.
func hookEnv() ([]string, error) {
	return AppendConfigDir(appendGolemBin(os.Environ()))
}

// AppendConfigDir exports the host's effective config directory, however it
// was selected (--config, GOLEM_CONFIG_DIR or the platform default).
//
// The directory is made absolute against the host's working directory, because
// runShell runs the hook in the plugin directory and a relative path would
// resolve there instead.
func AppendConfigDir(vars []string) ([]string, error) {
	dir := config.ConfigDir()
	if dir == "" {
		return vars, nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve config directory %q: %w", dir, err)
	}
	return append(vars, config.EnvConfigDir+"="+abs), nil
}

func runCommand(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	return out, toolexec.Explain(name, err)
}

// extractOrgRepo extracts org and repo from a GitHub URL, "" for any other
// URL and for one [githubSource] refuses.
func extractOrgRepo(gitURL string) (string, string) {
	repo, err := githubSource(gitURL)
	if err != nil || repo == "" {
		return "", ""
	}
	org, name, _ := strings.Cut(repo, "/")
	return org, name
}

// releaseAsset is a resolved GitHub release asset. Digest is the digest GitHub
// publishes for the uploaded bytes ("sha256:<hex>"), empty when the release
// does not carry one. Tag is the tag of the release that holds the asset,
// empty when the listing did not report one. Repo is the "<org>/<repo>" whose
// release it is; the asset is downloaded from there with gh, never from URL.
type releaseAsset struct {
	URL    string
	Name   string
	Digest string
	Tag    string
	Repo   string
}

// noDigest stands in for an absent published digest in the asset listing, so
// the fields after it keep their positions.
const noDigest = "-"

// fetchReleaseAsset queries GitHub for a release asset matching the current platform.
// When tag is provided, it fetches that specific release. When tag is empty and
// pluginName is set, it searches releases for the latest tag matching
// "plugins/<pluginName>/*". Otherwise it falls back to the latest release.
// The asset is selected by selectReleaseAsset.
func fetchReleaseAsset(org, repo, tag, pluginName string) (releaseAsset, error) {
	out, err := queryReleaseAssets(org, repo, tag, pluginName)
	if err != nil {
		return releaseAsset{}, asKind(fmt.Errorf("fetching release: %w", err), ErrDownloadFailed)
	}
	// The release list names every matching release, so nothing at all means
	// none matched; a named or latest release was read, however empty.
	if listsReleases(tag, pluginName) && len(bytes.TrimSpace(out)) == 0 {
		return releaseAsset{}, fmt.Errorf("%w: %s/%s has no plugins/%s/ release", ErrNoRelease, org, repo, pluginName)
	}
	asset, err := selectReleaseAsset(out, pluginName, false)
	if err != nil {
		return releaseAsset{}, err
	}
	asset.Repo = org + "/" + repo
	return asset, nil
}

// pluginAssetPrefix and pluginAssetSuffix frame every plugin release asset:
// "golem-plugin-<name>-<os>-<arch>.tar.gz", as `gol build plugin` names it.
const (
	pluginAssetPrefix = "golem-plugin-"
	pluginAssetSuffix = ".tar.gz"
)

// pluginAssetName is the release asset of plugin name for os/arch.
func pluginAssetName(name, goos, goarch string) string {
	return fmt.Sprintf("%s%s-%s-%s%s", pluginAssetPrefix, name, goos, goarch, pluginAssetSuffix)
}

// selectReleaseAsset picks this platform's plugin asset out of a release
// listing.
//
// When the plugin's name is known, its own asset,
// "golem-plugin-<name>-<os>-<arch>.tar.gz", is taken: one release can host
// several plugins (the core release does), and the first plugin asset listed
// may be another plugin's. With strict, nothing else is accepted. Without it a
// release whose only plugin asset for this platform carries another name
// still resolves to that asset, as it always did, but a release with several
// and none named for the plugin is refused rather than guessed at.
//
// When the name is not known (an "org/repo" install, whose manifest is inside
// the asset), the first plugin asset for this platform is taken, as before.
func selectReleaseAsset(listing []byte, pluginName string, strict bool) (releaseAsset, error) {
	return selectAsset(parseReleaseListing(listing), pluginName, strict)
}

// selectAsset is selectReleaseAsset over assets already read.
func selectAsset(assets []releaseAsset, pluginName string, strict bool) (releaseAsset, error) {
	if pluginName != "" {
		asset, err := selectNamedAsset(assets, pluginName, strict)
		return asset, asKind(err, ErrNoAsset)
	}
	if candidates := platformAssets(assets); len(candidates) > 0 {
		return candidates[0], nil
	}
	return releaseAsset{}, fmt.Errorf("no matching release asset found for %s", currentPlatform())
}

// platformAssets returns the plugin assets built for this platform, in listing
// order.
func platformAssets(assets []releaseAsset) []releaseAsset {
	expectedSuffix := fmt.Sprintf("-%s-%s%s", runtime.GOOS, runtime.GOARCH, pluginAssetSuffix)
	var out []releaseAsset
	for _, asset := range assets {
		if strings.HasPrefix(asset.Name, pluginAssetPrefix) && strings.HasSuffix(asset.Name, expectedSuffix) {
			out = append(out, asset)
		}
	}
	return out
}

// selectNamedAsset returns plugin name's asset for this platform (see
// selectReleaseAsset). Without one it names the platforms the release does
// publish the plugin for, so the user learns whether to switch machines or
// build from source.
func selectNamedAsset(assets []releaseAsset, name string, strict bool) (releaseAsset, error) {
	if !strict {
		// A listing can span several releases, newest first; an older
		// release's correctly named asset must not win over the newest
		// release's differently named one.
		assets = newestRelease(assets)
	}
	want := pluginAssetName(name, runtime.GOOS, runtime.GOARCH)
	var platforms []string
	for _, asset := range assets {
		if asset.Name == want {
			return asset, nil
		}
		if p, ok := assetPlatform(asset.Name, name); ok {
			platforms = append(platforms, p)
		}
	}
	candidates := platformAssets(assets)
	// Before the platform error: a release that names the plugin's assets
	// for other platforms only may still hold this platform's under an older
	// name, which a lenient update has always taken.
	if !strict && len(candidates) == 1 {
		return candidates[0], nil
	}
	if len(platforms) > 0 {
		slices.Sort(platforms)
		return releaseAsset{}, asKind(fmt.Errorf("no matching release asset found: plugin %q is published for %s, not %s",
			name, strings.Join(slices.Compact(platforms), ", "), currentPlatform()), ErrIncompatiblePlatform)
	}
	if len(candidates) > 1 {
		return releaseAsset{}, fmt.Errorf("no matching release asset found: the release publishes %d plugin assets for %s "+
			"and none is %s; refusing to guess which one is plugin %q", len(candidates), currentPlatform(), want, name)
	}
	return releaseAsset{}, fmt.Errorf("no matching release asset found: the release publishes no %s asset for plugin %q",
		pluginAssetName(name, "<os>", "<arch>"), name)
}

// newestRelease keeps the assets of the first release listed. A listing can
// span several releases, newest first (the "plugins/<name>/*" query), and
// every release adds another asset for the same plugin; only the newest
// release's assets compete with one another.
func newestRelease(assets []releaseAsset) []releaseAsset {
	if len(assets) == 0 {
		return nil
	}
	tag := assets[0].Tag
	var out []releaseAsset
	for _, asset := range assets {
		if asset.Tag == tag {
			out = append(out, asset)
		}
	}
	return out
}

// assetPlatform returns the "<os>/<arch>" a release asset of plugin name was
// built for. Neither GOOS nor GOARCH contains a hyphen, so the part between
// the name and the suffix must be exactly two hyphen-free fields; that keeps
// plugin "plugin" from claiming "golem-plugin-plugin-manager-linux-amd64".
func assetPlatform(assetName, name string) (string, bool) {
	rest, ok := strings.CutPrefix(assetName, pluginAssetPrefix+name+"-")
	if !ok {
		return "", false
	}
	rest, ok = strings.CutSuffix(rest, pluginAssetSuffix)
	if !ok {
		return "", false
	}
	goos, goarch, ok := strings.Cut(rest, "-")
	if !ok || goos == "" || goarch == "" || strings.Contains(goarch, "-") {
		return "", false
	}
	return goos + "/" + goarch, true
}

// parseReleaseListing reads the "<name> <url> [<digest> [<tag>]]" lines
// queryReleaseAssets produces, skipping lines with fewer than two fields.
func parseReleaseListing(listing []byte) []releaseAsset {
	var assets []releaseAsset
	for _, line := range strings.Split(strings.TrimSpace(string(listing)), "\n") {
		parts := strings.Fields(line)
		// The name becomes a file name under a temp directory: a remote
		// listing must not name a path.
		if len(parts) < 2 || !safeAssetName(parts[0]) {
			continue
		}
		assets = append(assets, parseReleaseAsset(parts))
	}
	return assets
}

// safeAssetName reports whether a release asset name is a plain file name.
func safeAssetName(name string) bool {
	return filepath.IsLocal(name) && !strings.ContainsAny(name, `/\`) && !strings.HasPrefix(name, "-")
}

// parseReleaseAsset reads one "<name> <url> [<digest> [<tag>]]" listing line
// already split into fields; it needs at least the first two.
func parseReleaseAsset(parts []string) releaseAsset {
	asset := releaseAsset{Name: parts[0], URL: parts[1]}
	if len(parts) > 2 && parts[2] != noDigest {
		asset.Digest = parts[2]
	}
	if len(parts) > 3 {
		asset.Tag = parts[3]
	}
	return asset
}

// queryReleaseAssets runs the `gh api` call that lists a release's assets as
// "<name> <browser_download_url> <digest|-> <tag_name>" lines.
func queryReleaseAssets(org, repo, tag, pluginName string) ([]byte, error) {
	const jqTail = `.tag_name as $tag | .assets[] | ` +
		`.name + " " + .browser_download_url + " " + (.digest // "` + noDigest + `") + " " + $tag`

	endpoint, filter := fmt.Sprintf("repos/%s/%s/releases/latest", org, repo), jqTail
	switch {
	case tag != "":
		endpoint = fmt.Sprintf("repos/%s/%s/releases/tags/%s", org, repo, tag)
	case listsReleases(tag, pluginName):
		endpoint = fmt.Sprintf("repos/%s/%s/releases", org, repo)
		// The tag alone on a line, which the listing parser skips, shows a
		// matching release that has no asset.
		filter = fmt.Sprintf(`.[] | select(.tag_name | startswith("plugins/%s/")) | .tag_name, (%s)`, pluginName, jqTail)
	}
	out, err := runCommandFn("gh", "api", endpoint, "--jq", filter)
	return out, withReason(out, err)
}

// listsReleases reports whether the query is for every release of a plugin,
// rather than for one release.
func listsReleases(tag, pluginName string) bool {
	return tag == "" && pluginName != ""
}

// ghMessagePrefix starts the line on which gh says why it failed.
const ghMessagePrefix = "gh: "

// withReason adds to a failed gh run the reason gh printed: the line it
// labels as its own, else the first that is not the API's JSON body.
func withReason(out []byte, err error) error {
	if err == nil {
		return nil
	}
	reason := ""
	for line := range strings.Lines(string(out)) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, ghMessagePrefix) {
			reason = line
			break
		}
		if reason == "" && !strings.HasPrefix(line, "{") {
			reason = line
		}
	}
	if reason == "" {
		return err
	}
	return fmt.Errorf("%w: %s", err, reason)
}

// downloadAsset downloads a release asset to a local file path. It is a
// package var so tests can stub it.
var downloadAsset = downloadReleaseAsset

// globChars are the characters gh release download --pattern treats as glob
// syntax; an asset name holding one would not select exactly that asset.
const globChars = `*?[\`

// downloadReleaseAsset downloads asset to destPath with `gh release download`,
// so the user's gh authentication applies to the download exactly as it does
// to the listing. The asset's browser_download_url is never fetched directly:
// for a repository that is not public, an unauthenticated GET of it answers
// 200 with GitHub's sign-in page instead of the asset.
func downloadReleaseAsset(asset releaseAsset, destPath string) error {
	if asset.Repo == "" || asset.Tag == "" {
		return fmt.Errorf("release asset %q has no repository or release tag to download it from", asset.Name)
	}
	if strings.ContainsAny(asset.Name, globChars) {
		return fmt.Errorf("release asset name %q contains glob characters; refusing to download it", asset.Name)
	}
	// Every value is attached to its flag and the tag follows "--", so a value
	// from the remote listing that starts with "-" cannot be read as a flag.
	out, err := runCommandFn("gh", "release", "download",
		"--repo="+asset.Repo,
		"--pattern="+asset.Name,
		"--output="+destPath,
		"--", asset.Tag)
	if err != nil {
		return fmt.Errorf("gh release download %s --repo %s --pattern %s: %w: %s",
			asset.Tag, asset.Repo, asset.Name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// fetchAsset downloads asset to destPath and refuses a web page delivered in
// its place before anything checks or unpacks it.
func fetchAsset(asset releaseAsset, destPath string) error {
	if err := downloadAsset(asset, destPath); err != nil {
		return err
	}
	return refuseHTMLPayload(destPath, asset)
}

// sniffLen is how much of a download is read to tell what it is; it is all
// http.DetectContentType looks at.
const sniffLen = 512

// refuseHTMLPayload refuses a downloaded release asset that is an HTML page,
// naming the likely cause. A download without the credentials a non-public
// repository requires is answered 200 with GitHub's sign-in page, which the
// integrity check would report only as a digest mismatch and extraction only
// as a gzip error. Any other payload is left to those two checks.
func refuseHTMLPayload(path string, asset releaseAsset) error {
	head, err := readHead(path, sniffLen)
	if err != nil {
		return fmt.Errorf("reading downloaded release asset %q: %w", asset.Name, err)
	}
	if !strings.HasPrefix(http.DetectContentType(head), "text/html") {
		return nil
	}
	return fmt.Errorf("received an HTML page instead of release asset %q; is gh authenticated for %s? "+
		"Check with `gh auth status`; refusing to extract or execute it", asset.Name, assetRepoName(asset))
}

// assetRepoName names the repository asset came from, for messages.
func assetRepoName(asset releaseAsset) string {
	if asset.Repo != "" {
		return asset.Repo
	}
	return "the release's repository"
}

// readHead returns up to n bytes from the start of the file at path.
func readHead(path string, n int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, n)
	read, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return head[:read], nil
}

// extractTarGz extracts a .tar.gz archive to destDir.
func extractTarGz(tarPath, destDir string) error {
	f, err := os.Open(tarPath)
	if err != nil {
		return err
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("creating gzip reader: %w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("reading tar entry: %w", err)
		}

		target := filepath.Join(destDir, header.Name)

		// Security: prevent path traversal
		if !strings.HasPrefix(filepath.Clean(target), filepath.Clean(destDir)+string(os.PathSeparator)) {
			return fmt.Errorf("invalid tar entry path: %s", header.Name)
		}

		if err := extractTarEntry(header, tr, target); err != nil {
			return err
		}
	}
	return nil
}

func extractTarEntry(header *tar.Header, tr *tar.Reader, target string) error {
	switch header.Typeflag {
	case tar.TypeDir:
		return os.MkdirAll(target, os.FileMode(header.Mode))
	case tar.TypeReg:
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		outFile, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(header.Mode))
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(outFile, tr)
		closeErr := outFile.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	default:
		// Skip unsupported entry types (symlinks, etc.)
		return nil
	}
}

// moveDir attempts os.Rename first, falling back to copy+remove when the
// rename fails with EXDEV (cross-device link), which happens when src and
// dst reside on different filesystems (e.g. /tmp → ~/.golem/plugins).
func moveDir(src, dst string) error {
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}
	if !errors.Is(err, syscall.EXDEV) {
		return err
	}
	if cpErr := copyDir(src, dst); cpErr != nil {
		return cpErr
	}
	return osRemoveAll(src)
}

// copyDir recursively copies a directory tree, skipping symlinks.
func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		relPath, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		targetPath := filepath.Join(dst, relPath)
		if info.IsDir() {
			return os.MkdirAll(targetPath, info.Mode())
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		return copyFile(path, targetPath, info.Mode())
	})
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}

	_, cpErr := io.Copy(out, in)
	closeErr := out.Close()
	if cpErr != nil {
		return cpErr
	}
	return closeErr
}
