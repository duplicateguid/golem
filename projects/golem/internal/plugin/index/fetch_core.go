package index

import (
	"slices"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/descriptor"
)

// latest is the newest release not marked prerelease.
func (f *fetcher) latest() (ghRelease, bool) {
	for _, r := range f.releases {
		if !r.Prerelease {
			return r, true
		}
	}
	return ghRelease{}, false
}

// coreReleases are the releases a running gol could use: the one tagged
// with its version and the latest (§3.1).
func (f *fetcher) coreReleases() []ghRelease {
	var kept []ghRelease
	if releaseVersionRe.MatchString(CLIVersion) {
		for _, r := range f.releases {
			if tagIsVersion(r.Tag, CLIVersion) {
				kept = append(kept, r)
				break
			}
		}
	}
	if l, ok := f.latest(); ok && !slices.ContainsFunc(kept, func(r ghRelease) bool { return r.Tag == l.Tag }) {
		kept = append(kept, l)
	}
	return kept
}

// core builds a core-track repo's plugins from the kept releases.
func (f *fetcher) core() ([]CachedPlugin, bool, error) {
	kept := f.coreReleases()
	var meta *descriptor.Repo
	if len(kept) > 0 {
		d, err := f.releaseDescriptor(kept[0])
		if err != nil {
			return nil, false, err
		}
		meta = d
	}
	if meta == nil {
		d, err := f.rootDescriptor()
		if err != nil {
			return nil, false, err
		}
		meta = d
	}
	plugins := pluginsFrom(meta, kept)
	for i := range plugins {
		rels, err := f.coreReleaseList(plugins[i].Name, kept)
		if err != nil {
			return nil, false, err
		}
		plugins[i].Releases = rels
	}
	return plugins, meta != nil, nil
}

func (f *fetcher) coreReleaseList(name string, kept []ghRelease) ([]CachedRelease, error) {
	var out []CachedRelease
	for _, r := range kept {
		assets := assetsFor(name, r)
		if len(assets) == 0 {
			continue
		}
		d, err := f.releaseDescriptor(r)
		if err != nil {
			return nil, err
		}
		cr := newRelease(r, "", assets)
		if p, ok := findPlugin(d, name); ok {
			cr.Version, cr.GolemVersion = safeVersion(p.Version), stripControl(p.GolemVersion)
		}
		out = append(out, cr)
	}
	return out, nil
}
