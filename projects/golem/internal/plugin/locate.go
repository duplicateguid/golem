package plugin

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

// Located is the copy of a plugin that runs here (spec §13.2). Every reader
// of an installed plugin goes through Locate, so the versioned store and a
// workspace lock change one implementation, not every caller.
type Located struct {
	Name     string
	Version  string // version that runs here
	Dir      string // absolute directory of that version
	Repo     string // "owner/name", "" for local/git/unknown
	Locked   bool   // chosen by a workspace lock
	LockFile string
}

// ErrNotInstalled is returned (wrapped) by Locate when no copy of the plugin
// is installed.
var ErrNotInstalled = errors.New("plugin is not installed")

// ErrUnloadable is returned (wrapped) by Locate when the plugin's directory
// exists but cannot be loaded; the Located still names the directory.
var ErrUnloadable = errors.New("plugin cannot be loaded")

// locatePluginDirFn is the plugin directory Locate reads; a seam for tests.
var locatePluginDirFn = config.PluginDir

// Locate returns the copy of plugin name that runs here. Until the versioned
// store lands it is the flat <plugin dir>/<name> install, never locked.
func Locate(name string) (Located, error) {
	return LocateIn(locatePluginDirFn(), name)
}

// LocateAll returns every installed plugin that loads, and the directories
// that do not, sorted by name.
func LocateAll() ([]Located, []UnloadablePlugin, error) {
	return LocateAllIn(locatePluginDirFn())
}

// LocateIn is Locate over pluginDir, for callers and tests that hold a plugin
// directory of their own.
func LocateIn(pluginDir, name string) (Located, error) {
	notInstalled := fmt.Errorf("%s: %w", name, ErrNotInstalled)
	// A plugin installed under a name no install accepts today is still found.
	if pluginDir == "" || !filepath.IsLocal(name) ||
		(!pluginNameRe.MatchString(name) && !hasPluginDir(pluginDir, name)) {
		return Located{Name: name}, notInstalled
	}
	dir, err := ChildDir(pluginDir, name)
	if err != nil {
		return Located{Name: name}, notInstalled
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return Located{Name: name}, notInstalled
	}
	p, err := DiscoverOne(dir)
	if err != nil {
		return Located{Name: name, Dir: dir}, fmt.Errorf("%w: %s (%w)", ErrUnloadable, dir, err)
	}
	return located(p), nil
}

// LocateAllIn is LocateAll over pluginDir.
func LocateAllIn(pluginDir string) ([]Located, []UnloadablePlugin, error) {
	plugins, unloadable, err := DiscoverAll(pluginDir)
	if err != nil {
		return nil, nil, err
	}
	out := make([]Located, 0, len(plugins))
	for _, p := range plugins {
		out = append(out, located(p))
	}
	return out, unloadable, nil
}

// DiscoverLocated loads the copy of each plugin that runs here, as
// [LocateAllIn] chooses it, so the versioned store and a workspace lock decide
// what is registered and checked in one place (spec §13.2).
func DiscoverLocated(pluginDir string) ([]*DiscoveredPlugin, error) {
	all, _, err := LocateAllIn(pluginDir)
	if err != nil {
		return nil, err
	}
	out := make([]*DiscoveredPlugin, 0, len(all))
	for _, l := range all {
		p, err := DiscoverOne(l.Dir)
		if err != nil {
			continue // it changed since it was located: as if never found
		}
		out = append(out, p)
	}
	return out, nil
}

// located describes a discovered plugin.
func located(p *DiscoveredPlugin) Located {
	l := Located{Name: p.Manifest.Name, Version: p.Manifest.Version, Dir: p.Dir}
	if src := p.Manifest.Source; src != nil && src.Type == sourceTypeRelease {
		l.Repo = recordedRepo(src)
	}
	return l
}
