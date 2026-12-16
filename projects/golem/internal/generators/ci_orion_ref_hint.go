package generators

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// staleOrionRefHintFmt is the one-line hint printed when a workflow golem will
// not rewrite still calls orion-workflows on a major line older than
// ReusableWorkflowsVersion.
const staleOrionRefHintFmt = "ℹ  %s still call(s) orion-workflows on a major line older than " + ReusableWorkflowsVersion +
	"; golem does not edit workflows you own. See the orion-workflows migration guides: " + orionMigrationGuidesURL + "\n"

// orionMigrationGuidesURL lists the orion-workflows major-to-major migration
// guides on the line golem generates.
const orionMigrationGuidesURL = "https://github.com/duplicateguid/orion-workflows/tree/" + ReusableWorkflowsVersion +
	"/docs/content/docs/migration"

// orionOlderLineRefRe matches a call to an orion-workflows reusable workflow on
// a major line older than ReusableWorkflowsVersion.
var orionOlderLineRefRe = olderOrionLineRefRe(ReusableWorkflowsVersion)

// olderOrionLineRefRe builds a matcher for an orion-workflows reusable workflow
// ref on any major line below current's (a `<major>-latest` tag): the floating
// v<major> or <major>-latest tag, or an exact <major>.x.y release pin. With no
// older line it matches nothing. The at-sign is written \x40 so the orion-pins
// sweep does not mistake this matcher for an untracked literal ref.
func olderOrionLineRefRe(current string) *regexp.Regexp {
	major, err := strconv.Atoi(strings.TrimSuffix(current, "-latest"))
	if err != nil || major < 2 {
		return regexp.MustCompile(`[^\s\S]`)
	}
	older := make([]string, 0, major-1)
	for m := 1; m < major; m++ {
		older = append(older, strconv.Itoa(m))
	}
	lines := "(?:" + strings.Join(older, "|") + ")"
	return regexp.MustCompile(`duplicateguid/orion-workflows/\.github/workflows/[A-Za-z0-9_.-]+\x40(?:v` + lines +
		`|` + lines + `-latest|` + lines + `\.\d+\.\d+)\b`)
}

// HintStaleOrionRefs writes a one-line hint to w naming the workflows under
// .github/workflows that still call orion-workflows on an older major line and
// are not among the paths golem is migrating (skip): they are the user's, so
// golem leaves them alone and points at the migration guides instead.
func HintStaleOrionRefs(w io.Writer, root string, skip []string) {
	if w == nil {
		return
	}
	entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(ghWorkflowsDir)))
	if err != nil {
		return
	}
	var stale []string
	for _, e := range entries {
		rel := ghWorkflowsDir + "/" + e.Name()
		if e.IsDir() || !isWorkflowFileName(e.Name()) || slices.Contains(skip, rel) {
			continue
		}
		content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err == nil && orionOlderLineRefRe.Match(content) {
			stale = append(stale, rel)
		}
	}
	if len(stale) > 0 {
		_, _ = fmt.Fprintf(w, staleOrionRefHintFmt, strings.Join(stale, ", "))
	}
}

// isWorkflowFileName reports whether name is a GitHub workflow file name.
func isWorkflowFileName(name string) bool {
	return strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml")
}
