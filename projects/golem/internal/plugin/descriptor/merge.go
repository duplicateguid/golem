package descriptor

import (
	"errors"
	"fmt"
	"slices"
)

// Merge builds a release descriptor from the root descriptor and the fragments
// written by the builds of one release. Each entry is the root's, with the
// version, Golem range and platforms of its fragments; platforms are unioned.
// Root entries with no fragment are dropped.
//
// It fails on a fragment plugin the root does not list, on a fragment with no
// version, and on two fragments that disagree about a plugin's version or Golem
// range.
func Merge(root *Repo, fragments ...*Repo) (*Repo, error) {
	if root == nil {
		return nil, errors.New("merging plugin descriptors: there is no root descriptor")
	}
	built, err := builtPlugins(root, fragments)
	if err != nil {
		return nil, fmt.Errorf("merging plugin descriptors: %w", err)
	}

	merged := &Repo{APIVersion: root.APIVersion, Kind: root.Kind}
	for _, entry := range root.Plugins {
		release, ok := built[entry.Name]
		if !ok {
			continue
		}
		entry.Version = release.Version
		entry.GolemVersion = release.GolemVersion
		entry.Platforms = slices.Compact(slices.Sorted(slices.Values(release.Platforms)))
		merged.Plugins = append(merged.Plugins, entry)
	}
	return merged, nil
}

// builtPlugins combines the fragments' entries by plugin name.
func builtPlugins(root *Repo, fragments []*Repo) (map[string]Plugin, error) {
	built := map[string]Plugin{}
	for _, fragment := range fragments {
		for _, p := range fragment.Plugins {
			if _, ok := root.Find(p.Name); !ok {
				return nil, fmt.Errorf("plugin %q was built but the root descriptor does not list it", p.Name)
			}
			combined, err := combine(built, p)
			if err != nil {
				return nil, err
			}
			built[p.Name] = combined
		}
	}
	return built, nil
}

// combine adds the fragment entry p to what is already known of its plugin.
func combine(built map[string]Plugin, p Plugin) (Plugin, error) {
	if p.Version == "" {
		return Plugin{}, fmt.Errorf("a fragment of plugin %q has no version", p.Name)
	}
	known, ok := built[p.Name]
	if !ok {
		return p, nil
	}
	if known.Version != p.Version {
		return Plugin{}, fmt.Errorf("plugin %q was built at two versions, %s and %s", p.Name, known.Version, p.Version)
	}
	if known.GolemVersion != p.GolemVersion {
		return Plugin{}, fmt.Errorf("plugin %q %s was built with two golemVersion ranges, %q and %q",
			p.Name, p.Version, known.GolemVersion, p.GolemVersion)
	}
	known.Platforms = append(slices.Clone(known.Platforms), p.Platforms...)
	return known, nil
}
