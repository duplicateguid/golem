package generators

// This file resolves what the repository at a root calls its root taskfile.

import (
	"os"
	"slices"
)

// taskfileNames are the root taskfile names Task accepts, in the order it looks
// for them.
var taskfileNames = []string{"Taskfile.yml", taskfileFile, "Taskfile.yaml", "taskfile.yaml"}

// taskfileName returns the name of the root taskfile of the repository at root,
// or taskfileFile, the name golem creates one under, when it has none. It
// compares directory entries, so the name is the one on disk even on a file
// system that ignores case.
func taskfileName(root string) string {
	// A root that cannot be listed has no known taskfile; whoever reads or
	// writes the default name reports why.
	entries, _ := os.ReadDir(root)
	found := make(map[string]bool, len(entries))
	for _, e := range entries {
		found[e.Name()] = !e.IsDir()
	}
	for _, name := range taskfileNames {
		if found[name] {
			return name
		}
	}
	return taskfileFile
}

// isTaskfileName reports whether name is a name of a root taskfile.
func isTaskfileName(name string) bool {
	return slices.Contains(taskfileNames, name)
}
