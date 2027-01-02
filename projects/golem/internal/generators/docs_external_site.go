package generators

// This file finds a Hugo site the repository keeps somewhere else than docs/.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// externalHugoConfigs are the site configurations that, beside a content/
// directory, mark a top-level directory as a Hugo site.
var externalHugoConfigs = []string{hugoTomlFile, "hugo.yaml", "config.toml"}

// externalDocsSite returns the top-level directory holding the Hugo site of the
// repository at root, or "" when it has none outside docs/ or also has one in
// docs/, which golem goes on handling.
func externalDocsSite(root string) string {
	if root == "" || docsSiteExists(root) {
		return ""
	}
	// A root that cannot be listed shows no site.
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() && name != docsDirName && !strings.HasPrefix(name, ".") &&
			isHugoSite(filepath.Join(root, name)) {
			return name
		}
	}
	return ""
}

// isHugoSite reports whether dir has a Hugo configuration and a content tree.
func isHugoSite(dir string) bool {
	return DirExists(filepath.Join(dir, dirContent)) &&
		slices.ContainsFunc(externalHugoConfigs, func(name string) bool {
			return FileExists(filepath.Join(dir, name))
		})
}

// reportExternalDocsSite says why golem plans no docs scaffold for a repository
// whose site is in dir.
func reportExternalDocsSite(dir string) {
	PrintSkip("the Hugo site is in " + dir + "/ — no docs/ scaffold")
}
