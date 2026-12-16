package generators

import (
	"fmt"
	"os"
	"path/filepath"
)

// This file defines the write half of the render/write split introduced with
// the read-only RenderPlan API (render_plan.go). RenderPlan renders every
// applicable generator to memory; WritePlan is the thin, deterministic consumer
// that reconciles those RenderedFile values onto disk. Keeping the two halves
// separate lets `gol generate all` produce its batch output without
// re-rendering or forking any generator: it is exactly RenderPlan followed by
// WritePlan.
//
// Reconciliation is driven entirely by each file's WriteMode:
//
//   - WriteModeCreate: user-owned scaffold seeds are written once and never
//     touched again, so an existing file that holds content is left in place.
//     The test is on CONTENT, not on mere existence: a seed truncated to zero
//     bytes exists but holds nothing, and deciding on existence alone left such
//     a file unrepairable by any CLI path — an empty docs/go.mod breaks every
//     Hugo module build. See seed_contract.go.
//   - WriteModeMerge: RenderedFile.Content already is the full merge result
//     (existing content plus anything missing), so it is written verbatim.
//   - WriteModeOverwriteGuarded: the file is refreshed from the current
//     template unless it is user-owned (golem:keep) or — absent --update — it
//     already exists, in which case it is preserved.
//
// The golem:keep guard is honoured via RenderedFile.Owned, which RenderPlan
// populates against the target repo. WritePlan performs no rendering and reads
// the filesystem only to test for a file's existence.

// WritePlanResult reports the outcome of applying a render plan to disk.
type WritePlanResult struct {
	// Created holds the repo-relative paths that were written (created or
	// refreshed), in plan order.
	Created []string
	// Skipped holds the repo-relative paths that were left untouched (owned by
	// the user, or an existing create-only/guarded file), in plan order.
	Skipped []string
}

// WritePlan applies a render plan to the repo rooted at root, writing each
// RenderedFile per its WriteMode. When update is false, overwrite-guarded files
// that already exist are preserved; when update is true they are refreshed from
// the plan (still never overwriting a golem:keep file). It returns the outcome
// and the first write error encountered, wrapped with the offending path.
func WritePlan(root string, plan []RenderedFile, update bool) (WritePlanResult, error) {
	var res WritePlanResult
	for _, f := range plan {
		written, err := applyRenderedFile(root, f, update)
		if err != nil {
			return res, fmt.Errorf("writing %s: %w", f.Path, err)
		}
		if written {
			res.Created = append(res.Created, f.Path)
		} else {
			res.Skipped = append(res.Skipped, f.Path)
		}
	}
	return res, nil
}

// applyRenderedFile reconciles a single RenderedFile onto disk, returning
// whether the file was written. The switch is exhaustive over WriteMode.
func applyRenderedFile(root string, f RenderedFile, update bool) (bool, error) {
	path := filepath.Join(root, f.Path)
	switch f.Mode {
	case WriteModeCreate:
		if createSeedWriteSkipped(path) {
			return false, nil
		}
		return true, writePlanFile(path, f.Content)
	case WriteModeMerge:
		return true, writePlanFile(path, f.Content)
	case WriteModeOverwriteGuarded:
		skipped, err := guardedWriteSkipped(path, f.Owned, update)
		if err != nil || skipped {
			return false, err
		}
		return true, writePlanFile(path, f.Content)
	default:
		return false, fmt.Errorf("unknown write mode %q for %s", f.Mode, f.Path)
	}
}

// guardedWriteSkipped reports whether an overwrite-guarded write must be
// skipped: a user-owned (golem:keep) file is always preserved, and — without
// --update — an existing file is left untouched so a batch run never clobbers
// prior output.
//
// A path whose state cannot be determined is an error, never a skip: reporting
// it as preserved would claim protection for content that was never observed.
func guardedWriteSkipped(path string, owned, update bool) (bool, error) {
	if owned || update {
		return owned, nil
	}
	return PathExists(path)
}

// writePlanFile writes content to path, creating parent directories as needed.
func writePlanFile(path string, content []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("creating directory %s: %w", dir, err)
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}
