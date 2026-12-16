package chartprofile

import (
	"path/filepath"
	"sort"
	"strings"
)

// CancelledNull is a `key: null` in one override layer that a later layer
// cancels by setting the same key, or anything beneath it, to a non-null
// value.
//
// Helm merges the `-f` files before it coalesces the chart's own values.yaml,
// so the later value replaces the null and no deletion instruction ever
// reaches the chart. When that later value is a map, Helm then merges the
// chart's own defaults for the key back in, including keys that no override
// file mentions. A later scalar or list simply replaces the key, so
// nothing beneath it returns. The configuration is legal and may be intended,
// so this is reported as a warning, never an error.
type CancelledNull struct {
	// Path is the dotted key path the null was set at, e.g. "ingress.tls".
	Path string
	// NullFile is the repo-relative override file that sets the null.
	NullFile string
	// OverrideFile is the later repo-relative override file that sets the key
	// again, cancelling the deletion.
	OverrideFile string
	// RestoresDefaults reports whether the cancelling value at Path is a map,
	// which is the case where Helm merges the chart's own defaults for the key
	// back in. A scalar or list replaces the key without restoring anything.
	RestoresDefaults bool
}

// CancelledNulls reports every null in files that a later file cancels, in
// file order and then key order, so the same inputs always produce the same
// report. files must be in Helm `-f` order, as Resolve returns them.
//
// It reads the layers exactly as Merge does and never consults the chart's
// values.yaml: whether the chart has defaults under the key is outside what
// --plan resolves, and guessing would make the preview lie in a new way.
// CancelledNulls only reads.
func CancelledNulls(repoRoot string, files []File) ([]CancelledNull, error) {
	layers := make([]map[string]any, len(files))
	for i, f := range files {
		values, err := loadValues(filepath.Join(repoRoot, filepath.FromSlash(f.Path)))
		if err != nil {
			return nil, err
		}
		layers[i] = values
	}

	var cancelled []CancelledNull
	for i := range layers {
		for _, path := range nullPaths(layers[i], nil) {
			if j := cancellingLayer(layers, i, path); j >= 0 {
				value, _ := lookupPath(layers[j], path)
				_, isMap := value.(map[string]any)
				cancelled = append(cancelled, CancelledNull{
					Path:             strings.Join(path, "."),
					NullFile:         files[i].Path,
					OverrideFile:     files[j].Path,
					RestoresDefaults: isMap,
				})
			}
		}
	}
	return cancelled, nil
}

// nullPaths returns the key path of every explicit null in values, recursing
// through nested maps, in sorted key order.
func nullPaths(values map[string]any, prefix []string) [][]string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var paths [][]string
	for _, k := range keys {
		path := append(append([]string{}, prefix...), k)
		switch v := values[k].(type) {
		case nil:
			paths = append(paths, path)
		case map[string]any:
			paths = append(paths, nullPaths(v, path)...)
		}
	}
	return paths
}

// cancellingLayer returns the index of the layer after nullLayer whose value
// at path survives the merge as a non-null — the layer that cancels the
// deletion — or -1 when the null still takes effect. A later layer that nulls
// the same path again restores the deletion, so only the last layer to touch
// the path decides.
func cancellingLayer(layers []map[string]any, nullLayer int, path []string) int {
	cancelling := -1
	for j := nullLayer + 1; j < len(layers); j++ {
		value, found := lookupPath(layers[j], path)
		if !found {
			continue
		}
		cancelling = -1
		if value != nil {
			cancelling = j
		}
	}
	return cancelling
}

// lookupPath returns the value at path in values and whether every key along
// the way was present.
func lookupPath(values map[string]any, path []string) (any, bool) {
	var current any = values
	for _, key := range path {
		m, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		if current, ok = m[key]; !ok {
			return nil, false
		}
	}
	return current, true
}
