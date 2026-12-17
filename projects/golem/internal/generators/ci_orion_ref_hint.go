package generators

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ciDocsPageURL is the Golem page describing the generated CI and how to move
// to it.
const ciDocsPageURL = "https://github.com/" + sharedRepo + "/blob/main/docs/content/docs/ci-cd/single-entry-ci.md"

// oldSharedRefHintFmt is the one-line hint printed when a file under .github
// still refers to a shared repository golem's CI no longer uses.
const oldSharedRefHintFmt = "ℹ  %s still refer(s) to the old shared repositories (orion-actions, orion-workflows " +
	"or org-actions); move what is left to the Golem reusable workflows: " + ciDocsPageURL + "\n"

// githubDir holds a repository's workflows and local actions.
const githubDir = ".github"

// HintOldSharedRefs writes a one-line hint to w naming the workflows and actions
// under .github that still refer to an old shared repository and are not among
// the paths golem is about to replace (skip).
func HintOldSharedRefs(w io.Writer, root string, skip []string) {
	if w == nil {
		return
	}
	var found []string
	// A directory that cannot be read only shortens the hint.
	_ = filepath.WalkDir(filepath.Join(root, githubDir), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !isWorkflowFileName(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel = filepath.ToSlash(rel); !slices.Contains(skip, rel) && refersToOldShared(path) {
			found = append(found, rel)
		}
		return nil
	})
	if len(found) > 0 {
		_, _ = fmt.Fprintf(w, oldSharedRefHintFmt, strings.Join(found, ", "))
	}
}

// refersToOldShared reports whether the file at path names an old shared
// repository outside its comments.
func refersToOldShared(path string) bool {
	content, err := os.ReadFile(path)
	return err == nil && slices.ContainsFunc(splitKeepNewlines(string(content)), namesOldShared)
}

// isWorkflowFileName reports whether name is a GitHub workflow file name.
func isWorkflowFileName(name string) bool {
	return strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")
}
