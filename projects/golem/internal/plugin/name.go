package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
)

// A plugin name a command is given is checked before any path is built from it
// (plugin spec §4.9): `remove ..` would otherwise delete the config directory.

// ErrInvalidName: the text given as a plugin name is not one.
var ErrInvalidName = errors.New("invalid plugin name")

// commandNameRe is what a plugin name given to a command may be.
var commandNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// ValidateName refuses a name that is not lower-case letters, digits and '-'.
func ValidateName(name string) error {
	if commandNameRe.MatchString(name) {
		return nil
	}
	return fmt.Errorf("%w %q: a name is lower-case letters, digits and '-'", ErrInvalidName, name)
}

// ValidateInstalledName is what remove, disable and info may act on: a name
// [ValidateName] accepts, or the exact name, case included, of a directory
// directly inside pluginDir, so that a plugin installed under another name can
// still be looked at, switched off and removed.
func ValidateInstalledName(pluginDir, name string) error {
	err := ValidateName(name)
	if err == nil || hasPluginDir(pluginDir, name) {
		return nil
	}
	return err
}

// ValidateRunnableName is [ValidateName] for what runs or replaces a plugin's
// code: enable, update and rollback. An installed plugin with another name is
// told how to get a valid one.
func ValidateRunnableName(pluginDir, name string) error {
	err := ValidateName(name)
	if err == nil || !hasPluginDir(pluginDir, name) {
		return err
	}
	return fmt.Errorf("%w; remove it with `gol plugin remove %s` and reinstall it under a valid name", err, name)
}

// hasPluginDir reports whether a plugin spelled exactly name is installed: a
// directory of pluginDir, or one its store's state lists, which may have no
// legacy directory left. Neither holds "", ".", ".." or a path, so none of
// those ever matches.
func hasPluginDir(pluginDir, name string) bool {
	if storeLists(pluginDir, name) {
		return true
	}
	entries, err := os.ReadDir(pluginDir)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.IsDir() && e.Name() == name })
}

// storeLists reports whether the state of pluginDir's store lists name. It
// only reads.
func storeLists(pluginDir, name string) bool {
	if pluginDir == "" {
		return false
	}
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		return false
	}
	st, err := s.State()
	return err == nil && st.Plugin(name) != nil
}

// ValidateSource applies [ValidateName] to the plugin name part of an install
// source: the whole of a bare name, what precedes "@" in "name@range" (whose
// range must parse), or what follows "owner/name:". A path, URL or
// "owner/name" source names no plugin, and passes.
func ValidateSource(source string, opts InstallOpts) error {
	if source == "" || opts.FromSource != "" {
		return ValidateName(source)
	}
	if m := explicitSourceRe.FindStringSubmatch(source); m != nil {
		return ValidateName(m[2])
	}
	if isLocalPath(source) || strings.ContainsAny(source, `/\:`) {
		return nil
	}
	if name, text, ok := strings.Cut(source, "@"); ok {
		if err := ValidateName(name); err != nil {
			return err
		}
		if _, err := vrange.Parse(text); err != nil {
			return fmt.Errorf("%w: %s: %w", ErrInvalidVersion, source, err)
		}
		return nil
	}
	return ValidateName(source)
}

// ChildDir is the directory of plugin name under pluginDir. It refuses a name
// whose path is not a direct child of pluginDir, such as "", "." or "..".
func ChildDir(pluginDir, name string) (string, error) {
	dir := filepath.Join(pluginDir, name)
	if filepath.Dir(dir) != filepath.Clean(pluginDir) || filepath.Base(dir) != name || name == "." || name == ".." {
		return "", fmt.Errorf("%w %q: it does not name a directory inside the plugin directory", ErrInvalidName, name)
	}
	return dir, nil
}
