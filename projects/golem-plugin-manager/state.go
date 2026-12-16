package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

// InstalledPlugin matches the JSON output of `gol plugin list --json`.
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
}

// PluginItem is the unified view shown in the TUI list.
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
}

// Title implements list.Item.
func (p PluginItem) Title() string { return p.Name }

// Description implements list.Item.
func (p PluginItem) Description() string {
	var parts []string
	parts = append(parts, p.Desc)

	if p.Installed {
		status := "installed v" + p.InstalledVersion
		if !p.Enabled {
			status += " (disabled)"
		}
		if p.SourceType == "release" {
			status += " (release)"
		}
		parts = append(parts, status)
	}

	return strings.Join(parts, " · ")
}

// FilterValue implements list.Item.
func (p PluginItem) FilterValue() string { return p.Name }

// golemBin returns the golem binary this plugin should shell out to.
//
// The host exports GOLEM_BIN with the path of the binary that launched us
// (internal/plugin/executor.go). Preferring it is what keeps plugin-manager
// reporting and mutating state through the *same* CLI the user invoked. A bare
// "gol" resolves through PATH, which on a developer machine is routinely a
// different build — so this tool, whose entire purpose is an authoritative view
// of plugin state, could report on one installation while the user was running
// another.
//
// The fallback is retained for a plugin run outside a golem host, e.g. by a
// developer invoking bin/golem-plugin-manager directly.
func golemBin() string {
	if bin := os.Getenv("GOLEM_BIN"); bin != "" {
		return bin
	}
	return "gol"
}

// execCommandFn creates the exec.Cmd for FetchInstalled. Injectable for testing.
var execCommandFn = func() *exec.Cmd {
	return exec.Command(golemBin(), "plugin", "list", "--json")
}

// FetchInstalled runs `gol plugin list --json` and returns the result.
func FetchInstalled() ([]InstalledPlugin, error) {
	cmd := execCommandFn()

	// Output(), not CombinedOutput(): stdout here is a machine-readable
	// document, and the CLI writes diagnostics to stderr routinely — the
	// workspace-drift notice, preflight warnings, the version banner. Merging
	// them prepends an ANSI-coloured line to the JSON and every parse fails
	// with `invalid character '\x1b'`. The CLI is behaving
	// correctly by separating the two; the defect was reading them as one.
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, nil // golem not installed — empty list is valid
		}
		return nil, fmt.Errorf("running gol plugin list: %s: %w", capturedStderr(err), err)
	}

	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" || trimmed == "[]" || trimmed == "null" {
		return nil, nil
	}

	var plugins []InstalledPlugin
	if err := json.Unmarshal([]byte(trimmed), &plugins); err != nil {
		return nil, fmt.Errorf("parse installed plugins: %w", err)
	}
	return plugins, nil
}

// capturedStderr returns the failed command's stderr, which Output() records on
// the ExitError. Separating the streams must not cost the diagnostic: the
// reason a command failed is on stderr, and it is the only useful thing to show
// the user when it does.
func capturedStderr(err error) string {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if msg := strings.TrimSpace(string(exitErr.Stderr)); msg != "" {
			return msg
		}
	}
	return "(no stderr)"
}

// MergeState creates a unified list from installed plugins, sorted alphabetically.
func MergeState(installed []InstalledPlugin) []PluginItem {
	sort.Slice(installed, func(i, j int) bool {
		return installed[i].Name < installed[j].Name
	})

	items := make([]PluginItem, 0, len(installed))
	for _, ip := range installed {
		items = append(items, PluginItem{
			Name:             ip.Name,
			Desc:             ip.ShortDescription,
			InstalledVersion: ip.Version,
			Installed:        true,
			Enabled:          ip.Enabled,
			Source:           ip.Source,
			SourceType:       ip.SourceType,
			Parent:           ip.Parent,
			Command:          ip.Command,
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
