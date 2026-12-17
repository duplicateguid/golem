package index

import (
	"regexp"
	"slices"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/descriptor"
)

// own builds an own-track repo's plugins: releases matched by tag pattern,
// with §1.8.4's tag listing for a plugin absent from the first page.
func (f *fetcher) own() ([]CachedPlugin, bool, error) {
	meta, err := f.ownDescriptor()
	if err != nil {
		return nil, false, err
	}
	listed := pluginsFrom(meta, nil)
	if meta == nil {
		listed = f.undescribedPlugins()
		if len(listed) == 0 {
			return f.latestFallback(), false, nil
		}
	}
	out := make([]CachedPlugin, 0, len(listed))
	for _, p := range f.addProvided(listed) {
		rels, err := f.ownReleaseList(p)
		if err != nil {
			return nil, false, err
		}
		isListed := slices.ContainsFunc(listed, func(l CachedPlugin) bool { return l.Name == p.Name })
		if len(rels) == 0 && !isListed {
			continue // a provides hint with no release
		}
		p.Releases = rels
		out = append(out, p)
	}
	return out, meta != nil, nil
}

// latestFallback takes plugins from the latest release, for an undescribed
// repo whose tags match no pattern (§2.3). Versions are unknown until install.
func (f *fetcher) latestFallback() []CachedPlugin {
	l, ok := f.latest()
	if !ok {
		return nil
	}
	plugins := pluginsFrom(nil, []ghRelease{l})
	for i := range plugins {
		plugins[i].Releases = []CachedRelease{newRelease(l, "", assetsFor(plugins[i].Name, l))}
	}
	return plugins
}

// ownDescriptor reads the newest release's descriptor, else the committed
// one. A release descriptor whose plugins version independently (they set a
// tagPattern) is a fragment: the committed file lists the plugins (§2.5).
func (f *fetcher) ownDescriptor() (*descriptor.Repo, error) {
	var d *descriptor.Repo
	if len(f.releases) > 0 {
		var err error
		if d, err = f.releaseDescriptor(f.releases[0]); err != nil {
			return nil, err
		}
	}
	if d != nil && !independent(d) {
		return d, nil
	}
	root, err := f.rootDescriptor()
	if err != nil || root == nil {
		return d, err
	}
	return root, nil
}

func independent(d *descriptor.Repo) bool {
	return slices.ContainsFunc(d.Plugins, func(p descriptor.Plugin) bool { return p.TagPattern != "" })
}

// undescribedPlugins takes names from asset names on releases whose tag
// matches the repo's pattern for that name, else from the latest release (§2.3).
func (f *fetcher) undescribedPlugins() []CachedPlugin {
	var names []string
	for _, r := range f.releases {
		for _, a := range r.Assets {
			name, ok := assetPlugin(a.Name)
			if ok && !slices.Contains(names, name) && f.tagMatcher(name, "").MatchString(r.Tag) {
				names = append(names, name)
			}
		}
	}
	if len(names) == 0 {
		return nil
	}
	return namesToPlugins(names)
}

// addProvided adds the index's provides names not yet present, so a plugin
// missing from the first page is still looked up by tag (§3.3 step 3).
func (f *fetcher) addProvided(plugins []CachedPlugin) []CachedPlugin {
	for _, name := range f.entry.Provides {
		if !slices.ContainsFunc(plugins, func(p CachedPlugin) bool { return p.Name == name }) {
			plugins = append(plugins, CachedPlugin{Name: name})
		}
	}
	return plugins
}

func (f *fetcher) ownReleaseList(p CachedPlugin) ([]CachedRelease, error) {
	matcher := f.tagMatcher(p.Name, p.TagPattern)
	var matched []ghRelease
	for _, r := range f.releases {
		if matcher.MatchString(r.Tag) {
			matched = append(matched, r)
		}
	}
	if len(matched) == 0 {
		found, err := f.lookupTags(p.Name, p.TagPattern)
		if err != nil {
			return nil, err
		}
		matched = found
	}
	return f.ownReleases(p.Name, matcher, matched)
}

func (f *fetcher) ownReleases(name string, matcher *regexp.Regexp, rels []ghRelease) ([]CachedRelease, error) {
	sortByTagVersion(rels, matcher)
	if len(rels) > MaxCachedReleases {
		rels = rels[:MaxCachedReleases]
	}
	out := make([]CachedRelease, 0, len(rels))
	for i, r := range rels {
		cr := newRelease(r, tagVersion(matcher, r.Tag), assetsFor(name, r))
		if i == 0 {
			if err := f.applyFragment(&cr, name, r); err != nil {
				return nil, err
			}
		}
		out = append(out, cr)
	}
	return out, nil
}

// applyFragment takes golemVersion from the descriptor on the plugin's newest
// release (§2.5). The version always comes from the tag: every release here
// matched the tag pattern, whose {version} cannot be empty.
func (f *fetcher) applyFragment(cr *CachedRelease, name string, r ghRelease) error {
	d, err := f.releaseDescriptor(r)
	if err != nil {
		return err
	}
	if p, ok := findPlugin(d, name); ok {
		cr.GolemVersion = stripControl(p.GolemVersion)
	}
	return nil
}

// lookupTags lists name's tags by prefix and reads up to MaxTagCandidates of
// their releases, newest version first (§1.8.4). A pattern without a prefix
// has nothing more to list than the releases already read.
func (f *fetcher) lookupTags(name, pattern string) ([]ghRelease, error) {
	pat := f.tagPatternFor(pattern)
	if tagPrefix(pat, name) == "" {
		return nil, nil
	}
	tags, err := CandidateTags(f.ctx, runGHFn, f.entry.Repo, name, pat, nil)
	if err = ignoreNotFound(err); err != nil {
		return nil, err
	}
	var found []ghRelease
	for _, tag := range tags[:min(len(tags), MaxTagCandidates)] {
		r, ok, err := ReleaseByTag(f.ctx, runGHFn, f.entry.Repo, tag)
		if err != nil {
			return nil, err
		}
		if ok {
			found = append(found, r)
		}
	}
	return found, nil
}
