// Package chartprofile resolves the ordered Helm override files for a
// (cluster, profile, chart) triple.
//
// # Layout
//
// Override files live in cluster-scoped profile directories. The directory path
// is the schema — there is no manifest, no new file format and no separate
// index:
//
//	chart-overrides/
//	  <cluster>/
//	    default/                      # always applied first
//	      <chart>-overrides.yaml
//	    <profile>/                    # layered on top when a profile is named
//	      <chart>-overrides.yaml
//
// # Ordering
//
// Resolve always returns the default layer first and the profile layer second.
// Each returned file becomes one `-f` argument to Helm, in that order, so a
// profile file is a *delta* over the cluster default rather than a copy of it.
// Both layers are individually optional: a chart with no override file in
// either layer resolves cleanly to an empty slice.
//
// # Golem resolves paths, Helm merges
//
// Nothing on the deploy path merges values. Golem hands Helm an ordered list
// of `-f` arguments and Helm performs 100% of the merging (maps deep-merge,
// lists are replaced, a later `key: null` deletes the key). Merge and
// RenderValues in this package exist purely so `--plan` can *display* the values
// a deploy would produce before it takes effect; they are never consulted when
// deploying.
package chartprofile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// DefaultProfile is the layer applied to every deploy, before any named
// profile. Naming it explicitly (`--profile default`) is legal and resolves to
// the default layer alone.
const DefaultProfile = "default"

// RootDir is the repo-relative directory holding every cluster's profile tree.
const RootDir = "chart-overrides"

// OwnershipHelp tells a command's user who creates the override tree and what
// golem does to one that already exists.
const OwnershipHelp = `Chart value overrides live under chart-overrides/<cluster>/<profile>/. You
create the cluster and profile directories and the files in them: golem writes
none of them and leaves existing override directories untouched.`

// fileSuffix is appended to a chart name to form its override file name.
const fileSuffix = "-overrides.yaml"

// Layer identifies which tier of the profile tree a resolved file came from.
type Layer int

const (
	// LayerDefault is chart-overrides/<cluster>/default/, always applied first.
	LayerDefault Layer = iota
	// LayerProfile is chart-overrides/<cluster>/<profile>/, applied second.
	LayerProfile
)

// String renders the layer name used in `--plan` output.
func (l Layer) String() string {
	switch l {
	case LayerDefault:
		return "default"
	case LayerProfile:
		return "profile"
	default:
		return "unknown"
	}
}

// File is a single resolved override file. Files are returned in the order Helm
// must receive them as `-f` arguments.
type File struct {
	// Layer is the tier the file came from.
	Layer Layer
	// Profile is the directory name the file was found in: DefaultProfile for
	// the default layer, the requested profile name for the profile layer.
	Profile string
	// Path is the repo-relative path, always using forward slashes.
	Path string
}

// Dir returns the repo-relative profile directory for (cluster, profile).
func Dir(cluster, profile string) string {
	return slashPath(RootDir, cluster, profile)
}

// FileName returns the override file name for a chart.
func FileName(chart string) string {
	return chart + fileSuffix
}

// Resolve returns the ordered override files for (cluster, profile, chart),
// resolved beneath repoRoot: the default layer first, then the named profile.
//
// An empty profile, or a profile equal to DefaultProfile, resolves to the
// default layer alone — `--profile default` is idempotent. A missing file in
// either layer is not an error; a chart with no override file at all resolves
// to an empty slice.
//
// Resolve reports an error only when it cannot answer the question honestly:
// when a name is unusable as a single path segment, when an override path
// exists but is not a regular file, or when the filesystem fails for a reason
// other than the file not existing. It never creates or modifies anything.
func Resolve(repoRoot, cluster, profile, chart string) ([]File, error) {
	if err := validateNames(cluster, profile, chart); err != nil {
		return nil, err
	}

	layers := []File{{Layer: LayerDefault, Profile: DefaultProfile}}
	if profile != "" && profile != DefaultProfile {
		layers = append(layers, File{Layer: LayerProfile, Profile: profile})
	}

	resolved := make([]File, 0, len(layers))
	for _, layer := range layers {
		layer.Path = slashPath(RootDir, cluster, layer.Profile, FileName(chart))
		exists, err := overrideFileExists(filepath.Join(repoRoot, filepath.FromSlash(layer.Path)), layer.Path)
		if err != nil {
			return nil, err
		}
		if exists {
			resolved = append(resolved, layer)
		}
	}
	return resolved, nil
}

// overrideFileExists reports whether path holds a usable override file. A
// missing path is absent, not an error. Anything else — a filesystem failure, or
// an entry that exists but is not a regular file — is an error naming the
// repo-relative path, so a misconfigured tree can never be mistaken for an
// empty one.
func overrideFileExists(path, relPath string) (bool, error) {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("resolving override file %s: %w", relPath, err)
	case !info.Mode().IsRegular():
		return false, fmt.Errorf("override file %s is not a regular file", relPath)
	default:
		return true, nil
	}
}

// validateNames rejects cluster, profile and chart values that cannot be used
// as a single path segment. The error names the offending value, because the
// alternative — silently resolving somewhere else in the tree — is exactly the
// silent-green failure this feature exists to prevent.
func validateNames(cluster, profile, chart string) error {
	if err := validateSegment("cluster", cluster, false); err != nil {
		return err
	}
	if err := validateSegment("profile", profile, true); err != nil {
		return err
	}
	return validateSegment("chart", chart, false)
}

// validateSegment checks one name. optional allows the empty string, which for
// a profile means "default layer only".
func validateSegment(kind, value string, optional bool) error {
	if value == "" {
		if optional {
			return nil
		}
		return fmt.Errorf("%s name must not be empty", kind)
	}
	if value == "." || value == ".." || strings.ContainsAny(value, `/\`) {
		return fmt.Errorf("invalid %s name %q: must be a single path segment", kind, value)
	}
	return nil
}

// slashPath joins repo-relative path segments with forward slashes, independent
// of the host separator, so resolved paths render identically everywhere.
func slashPath(segments ...string) string {
	return strings.Join(segments, "/")
}
