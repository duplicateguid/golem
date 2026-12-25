// Package generators — ci_migration.go implements the fat→thin CI migration
// recognizer for `gol update workspace` (F7). It answers
// one question — "does this repo carry a LEGACY (pre-thin) ci.yaml that should
// be migrated to the single-entry thin template?" — and, when so, produces the
// SUGGESTED change that rewrites the fat entry workflow with the freshly
// rendered thin one (stamped with the current schema). A thin file of an
// older schema is never replaced: its triggers and inputs are the user's. The
// name migration moves its calls in place (name_migration_ci.go), and only the
// paths filter golem generated is offered for removal (ci_triggers.go).
//
// The recognizer is deliberately separate from ordinary drift detection
// (drift.go): a fat ci.yaml is `golem:keep`-marked, so DetectDrift
// classifies it DriftOwned and never surfaces it. This migration is the ONE
// sanctioned path that rewrites a keep-marked CI file, and only ever as an
// explicit, user-approved suggested change — the recognizer itself performs no
// writes. Declining leaves the fat file untouched, so the recognizer re-detects
// and re-offers it on the next run (stateless, no dismissed state persisted).
package generators

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// CIWorkflowPath is the repo-relative path of the golem-generated CI entry
// workflow — the single artifact the fat→thin recognizer inspects and, on
// acceptance, rewrites.
const CIWorkflowPath = ".github/workflows/ci.yaml"

// CIMigrationReason is the human-readable justification shown for the fat→thin
// CI migration in the suggested-change nag and the diff TUI.
const CIMigrationReason = "migrate to single-entry CI"

// orphanedWorkflowsNote prefixes the list of repo-local workflows a legacy
// ci.yaml called that the thin template no longer runs.
const orphanedWorkflowsNote = "; no longer called after migration (their repo-specific steps stop running in CI): "

// localWorkflowRefRe matches a call to a repo-local reusable workflow,
// capturing its file name.
var localWorkflowRefRe = regexp.MustCompile(`uses:\s*\./\.github/workflows/([A-Za-z0-9_.-]+\.ya?ml)`)

// IsLegacyCIWorkflow reports whether an on-disk CI workflow with the given
// ci-schema (from ExtractCISchema) and content should be offered the migration:
// a fat file.
//
// A file stamped with a thin schema is authoritative. An unstamped file is the user's and is never migrated. Nor is
// a file written by `gol eject ci` (IsEjectedCIWorkflow), whatever its schema:
// migrating it would undo the eject.
func IsLegacyCIWorkflow(schema int, content []byte) bool {
	return schema == CISchemaFat && !IsEjectedCIWorkflow(content)
}

// orphanedLocalWorkflows lists the repo-local reusable workflows a legacy
// ci.yaml calls that still exist on disk. The thin template calls none of
// them, so any repo-specific step they carry stops running after migration.
func orphanedLocalWorkflows(root string, content []byte) []string {
	var paths []string
	seen := map[string]bool{}
	for _, m := range localWorkflowRefRe.FindAllSubmatch(content, -1) {
		rel := ".github/workflows/" + string(m[1])
		if seen[rel] || !FileExists(filepath.Join(root, filepath.FromSlash(rel))) {
			continue
		}
		seen[rel] = true
		paths = append(paths, rel)
	}
	return paths
}

// WarnOrphanedCIWorkflows writes a warning to w naming the repo-local workflows
// the legacy ci.yaml content calls that the thin template will not run. A
// repo-specific step in one of them (a custom test task, say) silently stops
// running in CI once the migration is accepted, so the user must move it into
// the repo's build-projects task first.
func WarnOrphanedCIWorkflows(w io.Writer, root string, content []byte) {
	orphaned := orphanedLocalWorkflows(root, content)
	if w == nil || len(orphaned) == 0 {
		return
	}
	_, _ = fmt.Fprintf(w, "⚠  %s: migrating to single-entry CI stops calling %s. "+
		"Their repo-specific steps stop running in CI: move them into the build-projects task "+
		"in taskfile.yml (gol build projects runs it in CI), then delete them.\n",
		CIWorkflowPath, strings.Join(orphaned, ", "))
}

// ciMigrationReason returns the reason shown for a migration, naming any
// repo-local workflows the migration leaves uncalled.
func ciMigrationReason(root string, content []byte) string {
	orphaned := orphanedLocalWorkflows(root, content)
	if len(orphaned) == 0 {
		return CIMigrationReason
	}
	return CIMigrationReason + orphanedWorkflowsNote + strings.Join(orphaned, ", ")
}

// DetectCIMigration inspects the CI workflow at root and, when it is a legacy
// CI file, returns the suggested change that rewrites it with the current thin
// single-entry template. The bool is false when no migration is available: the
// CI workflow is absent, is at the current schema, carries no schema stamp, or
// was ejected with `gol eject ci`.
//
// It performs zero writes — the returned change is applied only if the caller's
// review engine records an explicit acceptance.
func DetectCIMigration(root string) (SuggestedChange, bool, error) {
	path := filepath.Join(root, filepath.FromSlash(CIWorkflowPath))
	content, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return SuggestedChange{}, false, nil
		}
		return SuggestedChange{}, false, err
	}
	if !IsLegacyCIWorkflow(ExtractCISchema(path), content) {
		return SuggestedChange{}, false, nil
	}
	thin, err := RenderThinCIWorkflowFor(root)
	if err != nil {
		return SuggestedChange{}, false, err
	}
	return SuggestedChange{
		Path:     CIWorkflowPath,
		State:    DriftModified,
		Expected: []byte(thin),
		Actual:   content,
		Reason:   ciMigrationReason(root, content),
	}, true, nil
}
