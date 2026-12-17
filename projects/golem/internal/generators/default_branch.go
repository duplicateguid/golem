package generators

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

const (
	// fallbackDefaultBranch is the branch generated workflows trigger on when
	// the repository names no other.
	fallbackDefaultBranch = "main"
	// legacyDefaultBranch is the other conventional default branch name.
	legacyDefaultBranch = "master"
	// originRefPrefix precedes a branch name in a remote-tracking ref of origin.
	originRefPrefix = "refs/remotes/origin/"
	// headRefPrefix precedes a branch name in a local branch ref.
	headRefPrefix = "refs/heads/"
)

// defaultBranch is the branch generated workflows trigger on. fallback is set
// when origin/HEAD did not decide it.
type defaultBranch struct {
	name     string
	fallback bool
}

// defaultBranches caches detection by absolute root, so drift detection and the
// renders of one run ask git once.
var defaultBranches sync.Map

// DetectDefaultBranch returns the default branch of the repository at root: the
// branch origin/HEAD records, if it exists; else the only one of origin/main and
// origin/master; else the only local one of the two; else main. A root that is
// not the top of its own repository gets main. It never contacts the remote.
func DetectDefaultBranch(root string) string {
	return detectDefaultBranch(root).name
}

// reportDefaultBranch tells the user which branch the workflows generated for
// root trigger on when origin/HEAD did not decide it.
func reportDefaultBranch(root string) {
	if branch := detectDefaultBranch(root); branch.fallback {
		PrintWarn(fmt.Sprintf("origin/HEAD names no existing branch here; the workflow triggers on %q", branch.name))
	}
}

func detectDefaultBranch(root string) defaultBranch {
	abs, err := filepath.Abs(root)
	if root == "" || err != nil {
		return defaultBranch{name: fallbackDefaultBranch, fallback: true}
	}
	if cached, ok := defaultBranches.Load(abs); ok {
		return cached.(defaultBranch)
	}
	branch := readDefaultBranch(abs)
	defaultBranches.Store(abs, branch)
	return branch
}

// readDefaultBranch asks git for the default branch of the repository at root.
func readDefaultBranch(root string) defaultBranch {
	fallback := func(name string) defaultBranch { return defaultBranch{name: name, fallback: true} }
	if !isRepositoryTop(root) {
		return fallback(fallbackDefaultBranch)
	}
	if name := originHeadBranch(root); name != "" {
		return defaultBranch{name: name}
	}
	for _, prefix := range []string{originRefPrefix, headRefPrefix} {
		if name, ok := onlyConventionalBranch(root, prefix); ok {
			return fallback(name)
		}
	}
	return fallback(fallbackDefaultBranch)
}

// gitOutput runs git in root and returns its trimmed output.
func gitOutput(root string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", root}, args...)...).Output()
	return strings.TrimSpace(string(out)), err
}

// isRepositoryTop reports whether root is the top of a working tree, rather
// than outside git or inside a parent repository.
func isRepositoryTop(root string) bool {
	top, err := gitOutput(root, "rev-parse", "--show-toplevel")
	if err != nil {
		return false
	}
	resolvedTop, topErr := filepath.EvalSymlinks(top)
	resolvedRoot, rootErr := filepath.EvalSymlinks(root)
	return topErr == nil && rootErr == nil && resolvedTop == resolvedRoot
}

func gitRefExists(root, ref string) bool {
	_, err := gitOutput(root, "rev-parse", "--verify", "--quiet", ref)
	return err == nil
}

// originHeadBranch returns the branch origin/HEAD records, or "" when it records
// none or the remote-tracking branch it names does not exist.
func originHeadBranch(root string) string {
	target, err := gitOutput(root, "symbolic-ref", originRefPrefix+"HEAD")
	if err != nil {
		return ""
	}
	name, ok := strings.CutPrefix(target, originRefPrefix)
	if !ok || !gitRefExists(root, target) {
		return ""
	}
	return name
}

// onlyConventionalBranch returns main or master when exactly one of them exists
// under prefix.
func onlyConventionalBranch(root, prefix string) (string, bool) {
	var found []string
	for _, name := range []string{fallbackDefaultBranch, legacyDefaultBranch} {
		if gitRefExists(root, prefix+name) {
			found = append(found, name)
		}
	}
	if len(found) != 1 {
		return "", false
	}
	return found[0], true
}

// yamlScalar returns s as a one-line YAML scalar, quoted only when YAML would
// otherwise read it as something other than that string.
func yamlScalar(s string) string {
	out, err := yaml.Marshal(s)
	if err != nil {
		return s
	}
	return strings.TrimSuffix(string(out), "\n")
}
