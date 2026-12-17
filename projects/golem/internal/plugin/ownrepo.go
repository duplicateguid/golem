package plugin

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Some plugins golem knows by name are developed and released in a repository
// of their own rather than on the golem release. Such a plugin has its own
// version line, so a bare-name install or an update takes that repository's
// newest stable release of the MAJOR this golem is built against, whatever the
// CLI's version is. The repository is under firstPartyOrg, holds the plugin in
// projects/golem-<name>/, and its release carries the asset under the name
// `gol build plugin` gives it.

// SemverCompatibleMajor is the MAJOR of the semver plugin this golem is built
// against: it consumes `repo-version --json` at that major's contract.
const SemverCompatibleMajor = 1

// ownRepo is where a plugin with a repository of its own is released.
type ownRepo struct {
	repo string
	// major is the plugin MAJOR golem installs from that repository.
	major int
}

var ownRepoPlugins = map[string]ownRepo{
	"semver": {repo: "golem-semver", major: SemverCompatibleMajor},
}

// releaseListFilter prints "<tag> <draft> <prerelease>" for each release.
const releaseListFilter = `.[] | .tag_name + " " + (.draft | tostring) + " " + (.prerelease | tostring)`

// releaseRepo returns the repository under firstPartyOrg whose releases carry
// the plugin golem knows as name, and false for a name it does not know.
func releaseRepo(name string) (string, bool) {
	if IsFirstParty(name) {
		return firstPartyRepo, true
	}
	own, ok := ownRepoPlugins[name]
	return own.repo, ok
}

// ownRepoFullName is the "org/repo" of a plugin with a repository of its own.
func ownRepoFullName(name string) string {
	return firstPartyOrg + "/" + ownRepoPlugins[name].repo
}

// installFromOwnRepo installs name from the newest compatible release of its
// repository. Like a golem release install it never falls back to a git clone:
// the repository root is not a plugin.
func installFromOwnRepo(name, pluginDir string, opts InstallOpts) (InstallResult, error) {
	asset, err := fetchOwnRepoAsset(name)
	if err != nil {
		return InstallResult{}, err
	}
	url := fmt.Sprintf("https://github.com/%s.git", ownRepoFullName(name))
	return downloadAndInstallRelease(asset, url, "", pluginDir, opts, name)
}

// fetchOwnRepoAsset resolves the asset of name on the newest compatible release
// of its repository.
func fetchOwnRepoAsset(name string) (releaseAsset, error) {
	tag, err := newestCompatibleTag(name)
	if err != nil {
		return releaseAsset{}, fmt.Errorf("%w; %s", err, ownRepoHint(name))
	}
	out, err := queryReleaseAssets(firstPartyOrg, ownRepoPlugins[name].repo, tag, "")
	if err != nil {
		return releaseAsset{}, fmt.Errorf("fetching %s release %s: %w; %s",
			ownRepoFullName(name), tag, err, ownRepoHint(name))
	}
	asset, err := selectReleaseAsset(out, name, true)
	if err != nil {
		return releaseAsset{}, fmt.Errorf("%w; %s", err, ownRepoHint(name))
	}
	asset.Repo = ownRepoFullName(name)
	return asset, nil
}

// newestCompatibleTag returns the tag of the highest-versioned release of name's
// repository that is neither a draft nor a prerelease and has the compatible
// MAJOR. The repository's "latest" release is not asked for: it may be of
// another major.
func newestCompatibleTag(name string) (string, error) {
	own := ownRepoPlugins[name]
	endpoint := fmt.Sprintf("repos/%s/%s/releases", firstPartyOrg, own.repo)
	out, err := runCommandFn("gh", "api", endpoint, "--paginate", "--jq", releaseListFilter)
	if err != nil {
		return "", fmt.Errorf("listing %s releases: %w", ownRepoFullName(name), err)
	}
	tag := highestStableTag(string(out), own.major)
	if tag == "" {
		return "", fmt.Errorf("%s has no %d.x release", ownRepoFullName(name), own.major)
	}
	return tag, nil
}

// highestStableTag picks, from releaseListFilter's lines, the highest x.y.z tag
// of major that is neither a draft nor a prerelease, or "" when there is none.
func highestStableTag(listing string, major int) string {
	var best string
	var bestVersion []int
	for _, line := range strings.Split(listing, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[1] != "false" || fields[2] != "false" {
			continue
		}
		v, ok := tagVersion(fields[0])
		if ok && v[0] == major && slices.Compare(v, bestVersion) > 0 {
			best, bestVersion = fields[0], v
		}
	}
	return best
}

// tagVersion splits a release tag of the form [v]x.y.z into its numbers.
func tagVersion(tag string) ([]int, bool) {
	if !releaseVersionRe.MatchString(tag) {
		return nil, false
	}
	var out []int
	for _, part := range strings.Split(strings.TrimPrefix(tag, "v"), ".") {
		n, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

// ownRepoHint says how to get name when no release can be installed.
func ownRepoHint(name string) string {
	return fmt.Sprintf("install it from a checkout with `gol plugin install <%s checkout>/projects/golem-%s`, "+
		"or build it from source with `gol plugin install %s --from-source %s` (needs Go and task)",
		ownRepoPlugins[name].repo, name, name, ownRepoFullName(name))
}

// fetchKnownAsset resolves the release asset of a plugin golem knows by name:
// from its own repository, or from the golem release matching cliVersion.
func fetchKnownAsset(name, cliVersion string) (releaseAsset, error) {
	if _, own := ownRepoPlugins[name]; own {
		return fetchOwnRepoAsset(name)
	}
	return fetchFirstPartyAsset(name, releaseTagForVersion(cliVersion))
}

// offeredBy says where the version an install of name would take comes from.
func offeredBy(name string) string {
	if own, ok := ownRepoPlugins[name]; ok {
		return fmt.Sprintf("the newest %d.x %s release holds", own.major, ownRepoFullName(name))
	}
	return "this golem would install"
}
