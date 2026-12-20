package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrNoPreviousVersion is a rollback with nothing to go back to.
var ErrNoPreviousVersion = errors.New("there is no previous version to roll back to")

// nowFn is the clock install times are read from; a variable for tests.
var nowFn = time.Now

// Now is the current time as the state records it.
func Now() string { return nowFn().UTC().Format(time.RFC3339) }

// Install records version of name, whose directory is in place, as active:
// the active version before it becomes previous. A new plugin is enabled; an
// installed one keeps the user's choice.
func (st *State) Install(name, version, repo string, rec *Version) *Plugin {
	p := st.Plugins[name]
	if p == nil {
		p = &Plugin{Enabled: true, Versions: map[string]*Version{}}
		st.Plugins[name] = p
	}
	if p.Versions == nil {
		p.Versions = map[string]*Version{}
	}
	p.Versions[version] = rec
	if p.Active != "" && p.Active != version {
		p.Previous = p.Active
	}
	p.Active, p.Repo = version, repo
	delete(st.Removed, name)
	return p
}

// Rollback makes to, or the previous version when to is "", the active
// version of name, and the active one previous. It returns the version that
// was active.
func (st *State) Rollback(name, to string) (string, error) {
	p := st.Plugin(name)
	if p == nil {
		return "", fmt.Errorf("plugin %q: %w", name, ErrNotInStore)
	}
	target := to
	if target == "" {
		target = p.Previous
	}
	if target == "" || target == p.Active {
		return "", fmt.Errorf("%s %s: %w", name, p.Active, ErrNoPreviousVersion)
	}
	if err := ValidateVersion(target); err != nil {
		return "", err
	}
	if _, ok := p.Versions[target]; !ok {
		return "", fmt.Errorf("%s %s: %w; installed: %s", name, target, ErrNotInStore,
			strings.Join(p.InstalledVersions(), ", "))
	}
	from := p.Active
	p.Active, p.Previous = target, from
	return from, nil
}

// Prune deletes the versions of name that nothing keeps (§7.4): every one
// that is not active, not previous, not pinned by a workspace, not imported
// from the old layout, and not the newest verified version while the active
// one is unverified. It also clears staging and trash directories left by
// interrupted runs. Files are deleted only once the state no longer lists
// them.
func (s *Store) Prune(name string) error {
	unlock, err := s.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	var pruned *Plugin
	if err := s.Update(func(st *State) error {
		if pruned = st.Plugin(name); pruned == nil {
			return nil
		}
		st.dropStalePins(name)
		keep := keptVersions(st, name, pruned)
		for v := range pruned.Versions {
			if !keep[v] {
				delete(pruned.Versions, v)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if pruned != nil {
		s.sweep(name, pruned)
	}
	return nil
}

// keptVersions are the versions of name Prune must leave.
func keptVersions(st *State, name string, p *Plugin) map[string]bool {
	keep := map[string]bool{p.Active: true}
	for v, rec := range p.Versions {
		if rec.Imported {
			keep[v] = true
		}
	}
	if p.Previous != "" {
		keep[p.Previous] = true
	}
	for _, pins := range st.Pins {
		if v, ok := pins[name]; ok {
			keep[v] = true
		}
	}
	if active := p.ActiveVersion(); active != nil && !active.Verified {
		if v := newestVerified(p); v != "" {
			keep[v] = true
		}
	}
	return keep
}

// newestVerified is the newest version of p that has run, "" for none.
func newestVerified(p *Plugin) string {
	newest := ""
	for _, v := range p.InstalledVersions() {
		if p.Versions[v].Verified {
			newest = v
		}
	}
	return newest
}

// sweep removes what interrupted runs left under name: staging directories
// no one in this process is filling, trash, and version directories the
// state does not list.
func (s *Store) sweep(name string, p *Plugin) {
	pdir, err := s.PluginDir(name)
	if err != nil {
		return
	}
	entries, err := os.ReadDir(pdir)
	if err != nil {
		return
	}
	for _, e := range entries {
		path := filepath.Join(pdir, e.Name())
		if e.IsDir() && isLeftover(e.Name(), path, p) {
			_ = os.RemoveAll(path)
		}
		if !e.IsDir() && isStaleDescribe(e.Name(), p) {
			_ = os.Remove(path)
		}
	}
}

// isStaleDescribe reports a describe cache whose version the state does not
// list (§9.2): its version was pruned or removed.
func isStaleDescribe(entry string, p *Plugin) bool {
	version, ok := strings.CutSuffix(entry, DescribeSuffix)
	if !ok || ValidateVersion(version) != nil {
		return false
	}
	_, listed := p.Versions[version]
	return !listed
}

func isLeftover(entry, path string, p *Plugin) bool {
	switch {
	case strings.HasPrefix(entry, trashPrefix):
		return true
	case strings.HasPrefix(entry, stagingPrefix):
		return !inFlight.has(path)
	case ValidateVersion(entry) == nil:
		_, listed := p.Versions[entry]
		return !listed
	default:
		return false
	}
}

// SetVerified records that version of name ran successfully. It never waits:
// when another gol holds the lock it reports false and the next run tries
// again (§7.4).
func (s *Store) SetVerified(name, version string) bool {
	if st, err := s.State(); err != nil || st.Plugin(name).versionVerified(version) {
		return err == nil
	}
	err := s.update(0, func(st *State) error {
		p := st.Plugin(name)
		if p == nil || p.Versions[version] == nil {
			return ErrNotInStore
		}
		p.Versions[version].Verified = true
		return nil
	})
	return err == nil
}

func (p *Plugin) versionVerified(version string) bool {
	if p == nil || p.Versions[version] == nil {
		return false
	}
	return p.Versions[version].Verified
}
