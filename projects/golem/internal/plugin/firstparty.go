package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/charmbracelet/log"
)

// First-party plugins are published as assets of the golem core release, so
// `gol plugin install <name>` can install them by bare name.
const (
	firstPartyOrg  = "duplicateguid"
	firstPartyRepo = "golem"
)

// firstPartyRepoURL is the repository a first-party plugin install records as
// its source, in the form parseSource produces for "org/repo".
var firstPartyRepoURL = fmt.Sprintf("https://github.com/%s/%s.git", firstPartyOrg, firstPartyRepo)

// firstPartyPlugins are the plugins whose prebuilt tarballs the core release
// publishes. Adding one is a single entry here plus its asset in
// .github/workflows/publish_release.yml.
var firstPartyPlugins = []string{
	"cluster",
	"plugin-manager",
	"repo-health",
	"report",
	"setup-dev",
	"tools",
	"update-branches",
}

// releaseVersionRe matches a CLI version that is also a core release tag. The
// release tag and the binary's `gol version` are the same string (see
// TestReleaseTagIsTheBinarysVersion), so a matching version is used verbatim.
var releaseVersionRe = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)

// IsFirstParty reports whether name is a first-party plugin published on the
// core release.
func IsFirstParty(name string) bool {
	return slices.Contains(firstPartyPlugins, name)
}

// FirstPartyPlugins returns the first-party plugin names.
func FirstPartyPlugins() []string {
	return slices.Clone(firstPartyPlugins)
}

// releaseTagForVersion returns the core release tag for a CLI version, or ""
// when the version is not a release (a "dev" build, a prerelease, or anything
// unparsable), in which case the latest release is used.
func releaseTagForVersion(cliVersion string) string {
	if releaseVersionRe.MatchString(cliVersion) {
		return cliVersion
	}
	return ""
}

// isFirstPartySource reports whether source is the bare name of a plugin golem
// knows: a first-party plugin of the golem release, or one with a repository of
// its own. A directory of that name holding a plugin manifest is still a local
// install, as it always was; any other directory of that name is not a plugin
// and does not shadow the named one.
func isFirstPartySource(source string) bool {
	if _, known := releaseRepo(source); !known {
		return false
	}
	if _, err := osStat(filepath.Join(source, ManifestFileName)); err == nil {
		return false
	}
	return true
}

// installFirstParty installs a first-party plugin from the core release that
// matches the running CLI, or from the latest release when the CLI is not a
// release build. It never falls back to a git clone: the repository root is
// not a plugin, so a clone could only fail later and less clearly. A plugin
// with a repository of its own comes from there instead.
func installFirstParty(name, pluginDir string, opts InstallOpts) (InstallResult, error) {
	if _, own := ownRepoPlugins[name]; own {
		return installFromOwnRepo(name, pluginDir, opts)
	}
	tag := releaseTagForVersion(opts.CLIVersion)
	if tag == "" {
		log.Warn("this golem is not a release build, so the plugin comes from the latest golem release; "+
			"to build it from source instead, run "+fromSourceHint(name, ""),
			"plugin", name, "version", displayVersion(opts.CLIVersion))
	}

	asset, err := fetchFirstPartyAsset(name, tag)
	if err != nil {
		return InstallResult{}, err
	}
	return downloadAndInstallRelease(asset, firstPartyRepoURL, tag, pluginDir, opts, name)
}

// keepFirstPartyInstall settles a first-party install, without --force, of a
// plugin already installed at destDir. It runs after the release has been
// downloaded, verified and read, and before anything at destDir is touched.
//
// A healthy first-party install of the version the release holds is kept as
// it is, so `gol plugin install tools && gol tools ...` can be run
// again. The same version disabled, or another version, is refused with the
// command that resolves it, and so is a copy whose recorded asset is not the
// one just verified when that difference matters (see keptAssetMismatch).
// done reports that the install is settled; when it is false and there is no
// error, the copy at destDir is not one this install can vouch for, and the
// general refusal of an existing install applies.
func keepFirstPartyInstall(name, destDir string, release *PluginManifest, asset releaseAsset, sha, checksum string) (res InstallResult, done bool, err error) {
	installed, ok := healthyFirstPartyInstall(name, destDir)
	if !ok {
		return InstallResult{}, false, nil
	}
	if installed.Version != release.Version {
		return InstallResult{}, false, fmt.Errorf(
			"plugin %q v%s is already installed at %s, and %s v%s; "+
				"update it with `gol plugin update %s`, or reinstall it with `gol plugin install %s --force`",
			name, installed.Version, destDir, offeredBy(name), release.Version, name, name)
	}
	if !installed.IsEnabled() {
		return InstallResult{}, false, fmt.Errorf(
			"plugin %q (v%s) is already installed at %s but disabled; enable it with `gol plugin enable %s`",
			name, installed.Version, destDir, name)
	}
	if err := keptAssetMismatch(name, destDir, installed, asset, sha, checksum); err != nil {
		return InstallResult{}, false, err
	}

	res = InstallResult{Manifest: installed, AlreadyInstalled: true}
	res.ReleasedBy, _ = releaseRepo(name)
	res.InstalledRelease, res.ResolvedRelease = releaseDrift(installed.Source, asset)
	return res, true, nil
}

// keptAssetMismatch refuses to report an existing install as installed when
// the asset it records is not the one this install just verified, in the two
// cases where that is not an ordinary move to another core release: the user
// pinned the new asset with --checksum, so a success about other bytes would
// misreport the pin; or the same release and platform now serve other bytes,
// which `gol plugin update` would refuse as a changed asset.
func keptAssetMismatch(name, destDir string, installed *PluginManifest, asset releaseAsset, sha, checksum string) error {
	recorded := installed.Source.SHA256
	if recorded == sha {
		return nil
	}
	if checksum != "" {
		return fmt.Errorf(
			"plugin %q (v%s) is already installed at %s, but not from the asset pinned with --checksum "+
				"(installed sha256 %s); reinstall it with `gol plugin install %s --force --checksum <sha256>`",
			name, installed.Version, destDir, displayDigest(recorded), name)
	}
	if recorded == "" || !isAssetChange(installed.Source, asset, sha) {
		return nil
	}
	return fmt.Errorf(
		"%w: plugin %q (v%s) is installed at %s from %s with sha256 %s, which now serves sha256 %s; "+
			"nothing was changed. Review it with `gol plugin update %s`",
		ErrAssetChanged, name, installed.Version, destDir, describeSlot(asset), recorded, sha, name)
}

// displayDigest renders a recorded digest for a message, naming its absence.
func displayDigest(sha string) string {
	if sha == "" {
		return "not recorded"
	}
	return sha
}

// healthyFirstPartyInstall reads the plugin installed at destDir and reports
// whether it is plugin name installed from a core release with a usable
// command. A missing or unreadable manifest, an install from anywhere else
// (a local path, --from-source, another repository) or a broken command is
// not, and neither is a destDir that is not a real directory: discovery skips
// symlinked plugin dirs, so the plugin would not load.
func healthyFirstPartyInstall(name, destDir string) (*PluginManifest, bool) {
	if info, err := os.Lstat(destDir); err != nil || !info.IsDir() {
		return nil, false
	}
	installed, err := ParseManifest(filepath.Join(destDir, ManifestFileName))
	if err != nil || installed.Name != name {
		return nil, false
	}
	if installed.Source == nil || installed.Source.Type != "release" || !isFirstPartyRelease(name, installed.Source) {
		return nil, false
	}
	if requirePrebuiltCommand(installed, destDir) != nil {
		return nil, false
	}
	if _, err := installed.ResolveCommand(destDir); err != nil {
		return nil, false
	}
	return installed, true
}

// releaseDrift returns the release tags an existing install came from and the
// install resolved, when both are known and differ. A plugin's version can stay
// the same across releases, so the same version may still be another release's
// package.
func releaseDrift(installed *SourceInfo, asset releaseAsset) (was, now string) {
	wasSlot, wasKnown := installedSlot(installed)
	nowSlot, nowKnown := resolvedSlot(asset)
	if !wasKnown || !nowKnown || wasSlot.tag == nowSlot.tag {
		return "", ""
	}
	return wasSlot.tag, nowSlot.tag
}

// fetchFirstPartyAsset resolves the asset of first-party plugin name on the
// core release tagged tag, or on the latest release when tag is empty.
func fetchFirstPartyAsset(name, tag string) (releaseAsset, error) {
	out, err := queryReleaseAssets(firstPartyOrg, firstPartyRepo, tag, "")
	if err != nil {
		return releaseAsset{}, fmt.Errorf("fetching %s release %s: %w", firstPartyFullName(), displayTag(tag), err)
	}
	asset, err := selectReleaseAsset(out, name, true)
	if err != nil {
		return releaseAsset{}, fmt.Errorf("%w; to build it from source instead, run %s", err, fromSourceHint(name, tag))
	}
	asset.Repo = firstPartyOrg + "/" + firstPartyRepo
	return asset, nil
}

// isFirstPartyRelease reports whether an installed plugin was installed from
// the release golem resolves its name to, and so updates from there: the golem
// release matching the running CLI, or the latest release of its own
// repository.
func isFirstPartyRelease(name string, source *SourceInfo) bool {
	want, known := releaseRepo(name)
	if source == nil || !known {
		return false
	}
	org, repo := extractOrgRepo(source.URL)
	return org == firstPartyOrg && repo == want
}

// fromSourceHint is the command that builds a first-party plugin from source.
func fromSourceHint(name, tag string) string {
	hint := fmt.Sprintf("`gol plugin install %s --from-source %s", name, firstPartyFullName())
	if tag != "" {
		hint += " --branch " + tag
	}
	return hint + "` (needs Go and task)"
}

func firstPartyFullName() string {
	return firstPartyOrg + "/" + firstPartyRepo
}

func displayTag(tag string) string {
	if tag == "" {
		return "(latest)"
	}
	return tag
}

func displayVersion(v string) string {
	if strings.TrimSpace(v) == "" {
		return "(unknown)"
	}
	return v
}
