package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/workspace"
)

// `gol plugin sync --update` (§8.3): resolve the declaration with fresh data
// and write the lock.

// ErrLockUnresolvable is a declared plugin with no release asset to lock.
var ErrLockUnresolvable = errors.New("no release to lock")

// lockRefreshFn refreshes repo's cache whatever its age: --update resolves
// with fresh data (§8.3). A seam: it reaches the network.
var lockRefreshFn = func(ix *index.Index, c *index.Cache, repo string) []index.RefreshResult {
	return index.Refresh(context.Background(), ix, c, []string{repo}, false)
}

// ErrNotDeclared is `--update` naming a plugin the declaration does not
// declare: a usage error, not an integrity failure.
var ErrNotDeclared = errors.New("plugin is not declared")

// generatedByRe is what the lock's generatedBy may hold.
var generatedByRe = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,64}$`)

// unknownVersion stands in for a gol version the lock cannot hold.
const unknownVersion = "unknown"

// updateLock re-resolves the declared plugins, or only those named, and
// writes the lock of w.
func updateLock(w workspace.Workspace, decl *workspace.Declaration, opts SyncOpts) error {
	for _, name := range opts.Names {
		if _, ok := decl.Plugins[name]; !ok {
			return fmt.Errorf("%w: %s is not declared in %s", ErrNotDeclared, name, w.DeclarationPath())
		}
	}
	prev := previousLock(w)
	l := workspace.NewLock(decl.SHA256, generatedBy(opts.CLIVersion))
	for _, name := range decl.Names() {
		d := decl.Plugins[name]
		if lp, ok := keptEntry(prev, d, opts.Names); ok {
			l.Plugins[name] = lp
			continue
		}
		lp, err := resolveLocked(d, decl.Repos, opts.CLIVersion)
		if err != nil {
			return fmt.Errorf("resolving %s: %w", name, err)
		}
		l.Plugins[name] = lp
	}
	return workspace.WriteLock(w, l)
}

// previousLock is the lock --update replaces, nil when there is none that
// can be read.
func previousLock(w workspace.Workspace) *workspace.Lock {
	l, err := workspace.ReadLock(w)
	if err != nil {
		return nil
	}
	return l
}

// keptEntry is the locked entry of d that an --update naming other plugins
// keeps: one still in the declared range and from the declared repo.
func keptEntry(prev *workspace.Lock, d workspace.Declared, names []string) (workspace.LockedPlugin, bool) {
	if prev == nil || len(names) == 0 || slices.Contains(names, d.Name) {
		return workspace.LockedPlugin{}, false
	}
	lp, ok := prev.Plugins[d.Name]
	if !ok || lockedInRange(d, lp.Version) != nil {
		return workspace.LockedPlugin{}, false
	}
	if d.Repo != "" && !strings.EqualFold(d.Repo, lp.Repo) {
		return workspace.LockedPlugin{}, false
	}
	return lp, true
}

// generatedBy is the gol version recorded in the lock.
func generatedBy(cliVersion string) string {
	if generatedByRe.MatchString(cliVersion) {
		return cliVersion
	}
	return unknownVersion
}

// resolveLocked finds the release d resolves to and the package of every
// platform it publishes.
func resolveLocked(d workspace.Declared, repos []string, cliVersion string) (workspace.LockedPlugin, error) {
	r, err := declaredRange(d)
	if err != nil {
		return workspace.LockedPlugin{}, err
	}
	p, err := resolveDeclared(d, repos)
	if err != nil {
		return workspace.LockedPlugin{}, err
	}
	tag, assets, err := lockRelease(p, r, cliVersion)
	if err != nil {
		return workspace.LockedPlugin{}, err
	}
	return lockEntry(p, r, tag, assets)
}

// resolveDeclared resolves d to its repo, refreshed first, as an install by
// name or by owner/name:plugin would.
func resolveDeclared(d workspace.Declared, repos []string) (*indexedPlugin, error) {
	ix, c := LoadIndex()
	// The declaration's repos are one more layer, for this resolution only.
	ix = ix.WithWorkspaceRepos(repos)
	opts := index.ResolveOpts{Repo: d.Repo, Offers: c.Offers}
	e, err := ix.Resolve(d.Name, opts)
	if refresh := refreshFor(err); refresh != nil {
		refresh(ix, c)
		e, err = ix.Resolve(d.Name, opts)
	}
	if err != nil {
		return nil, err
	}
	current, _ := ix.CurrentRepo(e.Repo)
	if ix.Reserved(d.Name) && !ix.Trusted(current) {
		return nil, fmt.Errorf(errFmtReservedInWorkspace, index.ErrReservedName, d.Name, e.Repo)
	}
	if _, indexed := ix.Repo(e.Repo); indexed {
		for _, res := range lockRefreshFn(ix, c, e.Repo) {
			if res.Err != nil {
				_, _ = fmt.Fprintf(indexStderr, "warning: could not refresh the plugin cache of %s: %s\n",
					res.Repo, index.CleanLine(res.Err.Error()))
			}
		}
	}
	return newIndexedPlugin(ix, c, d.Name, e, ""), nil
}

// lockRelease is the release p resolves to within r and its packages of p by
// platform: for a core-track repo the release of the running gol, for an
// own-track repo the newest published release in range with a package.
func lockRelease(p *indexedPlugin, r vrange.Range, cliVersion string) (string, map[string]releaseAsset, error) {
	if p.entry.Track == index.TrackCore {
		return lockCoreRelease(p, cliVersion)
	}
	return lockOwnRelease(p, r)
}

func lockCoreRelease(p *indexedPlugin, cliVersion string) (string, map[string]releaseAsset, error) {
	org, short, _ := strings.Cut(p.entry.Repo, "/")
	tag := releaseTagForVersion(cliVersion)
	out, err := queryReleaseAssets(org, short, tag, "")
	if err != nil {
		return "", nil, asKind(fmt.Errorf("fetching %s release %s: %w", p.entry.Repo, displayTag(tag), err),
			ErrDownloadFailed)
	}
	assets := lockAssets(parseReleaseListing(out), p.name, p.entry.Repo)
	if len(assets) == 0 {
		return "", nil, fmt.Errorf("%w: the %s release %s has no package of %s",
			ErrLockUnresolvable, p.entry.Repo, displayTag(tag), p.name)
	}
	return firstTag(assets), assets, nil
}

func lockOwnRelease(p *indexedPlugin, r vrange.Range) (string, map[string]releaseAsset, error) {
	ctx := context.Background()
	keep := func(v string) bool { ok, err := r.Contains(v); return err == nil && ok }
	tags, err := index.CandidateTags(ctx, ownGH, p.entry.Repo, p.name,
		index.TagPattern(p.entry.TagPattern, p.tagPattern), keep)
	if err != nil {
		return "", nil, asKind(fmt.Errorf("listing %s releases of %s: %w", p.entry.Repo, p.name, err),
			ErrDownloadFailed)
	}
	for _, tag := range tags[:min(len(tags), index.MaxTagCandidates)] {
		release, ok, err := index.ReleaseByTag(ctx, ownGH, p.entry.Repo, tag)
		if err != nil {
			return "", nil, asKind(fmt.Errorf("fetching %s release %s: %w", p.entry.Repo, tag, err),
				ErrDownloadFailed)
		}
		if !ok || release.Prerelease {
			continue
		}
		if assets := lockAssets(releaseAssets(release), p.name, p.entry.Repo); len(assets) > 0 {
			return tag, assets, nil
		}
	}
	return "", nil, fmt.Errorf("%w: %s has no published release of %s in %s with a package%s",
		ErrLockUnresolvable, p.entry.Repo, p.name, r, newestTried(tags))
}

// lockAssets are the packages of name among assets, by platform.
func lockAssets(assets []releaseAsset, name, repo string) map[string]releaseAsset {
	out := map[string]releaseAsset{}
	for _, a := range assets {
		platform, ok := assetPlatform(a.Name, name)
		if !ok || a.Name != workspace.AssetName(name, platform) || a.Tag == "" {
			continue
		}
		a.Repo = repo
		out[platform] = a
	}
	return out
}

func firstTag(assets map[string]releaseAsset) string {
	for _, platform := range sortedPlatforms(assets) {
		return assets[platform].Tag
	}
	return ""
}

func sortedPlatforms(assets map[string]releaseAsset) []string {
	out := make([]string, 0, len(assets))
	for platform := range assets {
		out = append(out, platform)
	}
	sort.Strings(out)
	return out
}

// lockEntry reads the version from one package, preferably this platform's,
// and the sha256 of every platform's package: the published digest, or the
// hash of a download when none is published.
func lockEntry(p *indexedPlugin, r vrange.Range, tag string, assets map[string]releaseAsset) (workspace.LockedPlugin, error) {
	tmpDir, err := os.MkdirTemp("", "golem-plugin-lock-*")
	if err != nil {
		return workspace.LockedPlugin{}, fmt.Errorf(errFmtCreatingTempDir, err)
	}
	defer func() { _ = osRemoveAll(tmpDir) }()
	platforms := sortedPlatforms(assets)
	probe := platforms[0]
	if _, ok := assets[currentPlatform()]; ok {
		probe = currentPlatform()
	}
	m, _, sha, err := unpackReleaseAsset(assets[probe], tmpDir, "", p.name)
	if err != nil {
		return workspace.LockedPlugin{}, err
	}
	if err := lockableManifest(m, p, r); err != nil {
		return workspace.LockedPlugin{}, err
	}
	lp := workspace.LockedPlugin{
		Version: m.Version, Repo: p.entry.Repo, ReleaseTag: tag,
		Assets: map[string]workspace.LockedAsset{probe: {Name: assets[probe].Name, SHA256: sha}},
	}
	for _, platform := range platforms {
		if platform == probe {
			continue
		}
		digest, err := assetDigest(assets[platform], tmpDir)
		if err != nil {
			return workspace.LockedPlugin{}, err
		}
		lp.Assets[platform] = workspace.LockedAsset{Name: assets[platform].Name, SHA256: digest}
	}
	return lp, nil
}

// lockableManifest refuses a package whose version is out of range, or that
// is not prebuilt.
func lockableManifest(m *PluginManifest, p *indexedPlugin, r vrange.Range) error {
	if ok, err := r.Contains(m.Version); err != nil || !ok {
		return fmt.Errorf("%w: %s's release of %s holds %s, which is not in %s",
			ErrLockUnresolvable, p.entry.Repo, p.name, m.Version, r)
	}
	if !m.Prebuilt {
		return fmt.Errorf("%w: %s %s from %s is not packaged prebuilt; only prebuilt packages can be locked",
			ErrNotPrebuilt, p.name, m.Version, p.entry.Repo)
	}
	return nil
}

// assetDigest is the sha256 of asset: the one published with it, or the
// hash of a download.
func assetDigest(asset releaseAsset, tmpDir string) (string, error) {
	if asset.Digest != "" {
		if d, err := normalizeSHA256(asset.Digest); err == nil {
			return d, nil
		}
	}
	path := filepath.Join(tmpDir, asset.Name)
	if err := fetchAsset(asset, path); err != nil {
		return "", asKind(fmt.Errorf("downloading %s to hash it: %w", asset.Name, err), ErrDownloadFailed)
	}
	defer func() { _ = os.Remove(path) }()
	return fileSHA256(path)
}
