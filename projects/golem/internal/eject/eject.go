// This file holds the shared taskfile-mutation helpers used by the `gol eject
// task`/`eject workflow` subcommand engines (unit.go, workflow.go). The inline
// `--eject`/`--force` flag engine that previously lived here was removed
// (major bump, no back-compat): the pipeline commands now only preview via
// `--plan` (see internal/ejectcli), which resolves through the presence-based
// run-time resolver (internal/ejectresolver).
package eject

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// loadOrSkeletonSibling loads the sibling taskfile, or builds an in-memory
// skeleton when it does not yet exist.
func loadOrSkeletonSibling(path string) (*taskfileDoc, error) {
	if _, err := os.Stat(path); err == nil {
		return loadTaskfile(path)
	}
	return skeletonTaskfile(path)
}

// classifyState maps presence flags to a TaskState.
func classifyState(inRoot, inSibling bool) TaskState {
	switch {
	case inRoot && inSibling:
		return StateCollision
	case inRoot:
		return StateRootOnly
	case inSibling:
		return StateMigrated
	default:
		return StateAbsent
	}
}

// removeMappingEntry deletes key from a mapping; returns true when removed.
func removeMappingEntry(mapping *yaml.Node, key string) bool {
	if mapping == nil {
		return false
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content = append(mapping.Content[:i], mapping.Content[i+2:]...)
			return true
		}
	}
	return false
}

// encodeNode marshals a single YAML node to a canonical 2-space string for
// content comparison.
func encodeNode(n *yaml.Node) string {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	_ = enc.Encode(n)
	_ = enc.Close()
	return buf.String()
}

// writeFileAtomic writes data to path via a temp file + rename in the same
// directory, so a crash mid-write cannot leave a truncated taskfile.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".golem-eject-*.tmp")
	if err != nil {
		return fmt.Errorf("creating temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("writing temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("closing temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("renaming temp file: %w", err)
	}
	return nil
}
