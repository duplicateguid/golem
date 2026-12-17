package main

import (
	"sort"
	"strconv"
	"strings"
)

// InstalledPlugin is an entry of `gol plugin list --json`.
type InstalledPlugin struct {
	Name             string `json:"name"`
	Version          string `json:"version"`
	ShortDescription string `json:"shortDescription"`
	Enabled          bool   `json:"enabled"`
	Path             string `json:"path"`
	Source           string `json:"source"`
	SourceType       string `json:"sourceType"`
	Parent           string `json:"parent,omitempty"`
	Command          string `json:"command"`
	UpdateAvailable  bool   `json:"updateAvailable"`
	Facts
}

// PluginItem is a plugin as a list row and the detail pane show it.
type PluginItem struct {
	Name             string
	Desc             string
	InstalledVersion string
	AvailableVersion string
	Installed        bool
	Enabled          bool
	Source           string
	SourceType       string
	FromSource       bool
	Author           string
	UpdateAvailable  bool
	Parent           string
	Command          string
	Facts
}

// FilterValue is what the filter matches: the name and the description.
func (p PluginItem) FilterValue() string { return strings.TrimSpace(p.Name + " " + p.Desc) }

// commandWords is what the user types after "gol" to reach the plugin.
func (p PluginItem) commandWords() string {
	if p.Command == "" || p.Command == "-" {
		return p.Name
	}
	return p.Command
}

// broken reports a plugin that is there and cannot be used.
func (p PluginItem) broken() bool {
	return p.Health == healthBroken || p.Status == statusInvalid
}

// MergeState creates a unified list from the list entries, sorted by name. A
// "missing" entry is a required plugin that is not installed.
func MergeState(installed []InstalledPlugin) []PluginItem {
	sort.Slice(installed, func(i, j int) bool {
		return installed[i].Name < installed[j].Name
	})

	items := make([]PluginItem, 0, len(installed))
	for _, ip := range installed {
		available := ""
		if ip.Available != nil {
			available = ip.Available.Version
		}
		items = append(items, PluginItem{
			Name:             ip.Name,
			Desc:             ip.ShortDescription,
			InstalledVersion: ip.Version,
			AvailableVersion: available,
			Installed:        ip.Status != statusMissing,
			Enabled:          ip.Enabled,
			Source:           ip.Source,
			SourceType:       ip.SourceType,
			UpdateAvailable:  ip.UpdateAvailable,
			Parent:           ip.Parent,
			Command:          ip.Command,
			Facts:            ip.Facts,
		})
	}
	return items
}

// compareSemver returns true if a is greater than b using semantic versioning.
// Both versions may optionally have a "v" prefix.
func compareSemver(a, b string) bool {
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
			// Strip any pre-release suffix (e.g., "1-alpha")
			patchStr := strings.SplitN(parts[2], "-", 2)[0]
			patch, _ = strconv.Atoi(patchStr)
		}
		return
	}
	aMaj, aMin, aPat := parseVer(a)
	bMaj, bMin, bPat := parseVer(b)
	if aMaj != bMaj {
		return aMaj > bMaj
	}
	if aMin != bMin {
		return aMin > bMin
	}
	return aPat > bPat
}
