package chartprofile

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Merge reads files in order beneath repoRoot and returns the values Helm would
// compute for the same `-f` sequence.
//
// It exists so `--plan` can show what a deploy would send to Helm *before* it
// takes effect. It is display-only: the deploy path never calls it and never
// merges anything — Helm receives the ordered `-f` arguments and does all of the
// merging itself.
//
// The semantics mirror Helm's handling of successive `-f` files exactly:
//
//   - maps are merged key by key, recursively;
//   - every other value — scalars, and notably lists — is replaced wholesale by
//     the later file;
//   - a later `key: null` is kept as an explicit null. Helm strips such keys
//     when it coalesces the result with the chart's own values.yaml, so a null
//     here means "this key is deleted from the chart defaults". `--plan` renders
//     it rather than dropping it, because a deletion is precisely what a
//     reviewer needs to see.
//
// An empty file list yields an empty (non-nil) map. Merge only reads.
func Merge(repoRoot string, files []File) (map[string]any, error) {
	merged := map[string]any{}
	for _, f := range files {
		values, err := loadValues(filepath.Join(repoRoot, filepath.FromSlash(f.Path)))
		if err != nil {
			return nil, err
		}
		merged = mergeMaps(merged, values)
	}
	return merged, nil
}

// loadValues parses a single override file into a values map. An empty file (or
// one containing only comments) is a valid empty layer. A document that is not
// a mapping is a hard error naming the file: Helm would reject it too, and
// discovering that at deploy time rather than at plan time defeats the point.
func loadValues(path string) (map[string]any, error) {
	data, err := os.ReadFile(path) //nolint:gosec // path is resolved from the repo's own override tree
	if err != nil {
		return nil, fmt.Errorf("reading override file %s: %w", path, err)
	}

	var doc any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing override file %s: %w", path, err)
	}
	if doc == nil {
		return map[string]any{}, nil
	}

	values, ok := doc.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("override file %s must contain a YAML mapping, got %T", path, doc)
	}
	return values, nil
}

// mergeMaps layers overlay on top of base, recursing only where both sides hold
// a mapping. Anything else in overlay replaces the base value outright, which is
// what makes lists replace rather than concatenate.
func mergeMaps(base, overlay map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(overlay))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range overlay {
		out[k] = mergeValue(out[k], v)
	}
	return out
}

// mergeValue merges a single key's overlay value onto its existing value,
// recursing when both are mappings and replacing otherwise.
func mergeValue(existing, overlay any) any {
	overlayMap, overlayIsMap := overlay.(map[string]any)
	if !overlayIsMap {
		return overlay
	}
	existingMap, existingIsMap := existing.(map[string]any)
	if !existingIsMap {
		return overlay
	}
	return mergeMaps(existingMap, overlayMap)
}

// RenderValues marshals merged values to YAML with two-space indentation and a
// trailing newline. Keys are emitted in sorted order, so the same inputs always
// produce the same plan output and two plans can be diffed against each other.
//
// An empty value set renders as the empty string.
func RenderValues(values map[string]any) (string, error) {
	if len(values) == 0 {
		return "", nil
	}
	var b strings.Builder
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(values); err != nil {
		_ = enc.Close()
		return "", fmt.Errorf("rendering merged values: %w", err)
	}
	if err := enc.Close(); err != nil {
		return "", fmt.Errorf("rendering merged values: %w", err)
	}
	return b.String(), nil
}
