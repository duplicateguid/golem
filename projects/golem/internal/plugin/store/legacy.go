package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ErrLegacyInUse is a refusal to remove the legacy directory (§7.7).
var ErrLegacyInUse = errors.New("the old plugin directory is still needed")

// RemoveLegacyOpts says what `gol plugin migrate --remove-legacy` may do.
type RemoveLegacyOpts struct {
	Legacy string
	// IncludeFailed lets the plugins the migration could not take in be
	// removed with the directory.
	IncludeFailed bool
	// DryRun checks and reports without removing anything.
	DryRun bool
}

// RemoveLegacy deletes the legacy directory when every condition of §7.7
// holds, and returns its path and the plugins it held. It is renamed first
// and deleted after, so an interruption never leaves a half-deleted tree an
// older gol would load.
func (s *Store) RemoveLegacy(opts RemoveLegacyOpts) (string, []string, error) {
	legacy, err := filepath.Abs(opts.Legacy)
	if err != nil {
		return "", nil, err
	}
	// A dry run only reads: taking the lock would create the store.
	if !opts.DryRun {
		unlock, err := s.Lock()
		if err != nil {
			return "", nil, err
		}
		defer unlock()
	}
	names, err := s.legacyRemovable(legacy, opts.IncludeFailed)
	if err != nil || opts.DryRun {
		return legacy, names, err
	}
	removed := legacy + ".removed-" + strconv.FormatInt(nowFn().Unix(), 10)
	if err := os.Rename(legacy, removed); err != nil {
		return legacy, names, fmt.Errorf("moving %s aside: %w", legacy, err)
	}
	if err := os.RemoveAll(removed); err != nil {
		return legacy, names, fmt.Errorf("deleting %s: %w", removed, err)
	}
	return legacy, names, nil
}

// legacyRemovable checks §7.7 and lists the legacy plugins.
func (s *Store) legacyRemovable(legacy string, includeFailed bool) ([]string, error) {
	if _, err := os.Stat(legacy); err != nil {
		return nil, fmt.Errorf("%w: %s cannot be read: %w", ErrLegacyInUse, legacy, err)
	}
	if _, err := os.Stat(s.journalPath()); err == nil {
		return nil, fmt.Errorf("%w: a migration is unfinished; run `gol plugin migrate`", ErrLegacyInUse)
	}
	st, err := s.State()
	if err != nil {
		return nil, err
	}
	mf := st.MigratedFrom
	if mf == nil || mf.Dir != legacy {
		return nil, fmt.Errorf("%w: %s was never migrated; run `gol plugin migrate`", ErrLegacyInUse, legacy)
	}
	names := legacyPlugins(legacy)
	var problems []string
	for _, name := range names {
		if _, removed := st.Removed[name]; removed {
			continue // the user removed it: nothing is left to take in
		}
		if p := legacyProblem(legacy, name, mf, includeFailed); p != "" {
			problems = append(problems, p)
		}
	}
	if len(problems) > 0 {
		return names, fmt.Errorf("%w: %s", ErrLegacyInUse, strings.Join(problems, "; "))
	}
	return names, nil
}

// legacyProblem says why legacy plugin name stops the removal, "" when it
// does not.
func legacyProblem(legacy, name string, mf *MigratedFrom, includeFailed bool) string {
	if reason, failed := mf.Failed[name]; failed {
		if includeFailed {
			return ""
		}
		return fmt.Sprintf("%s was not migrated (%s); pass --include-failed to lose it", name, reason)
	}
	want, migrated := mf.Digests[name]
	if !migrated {
		return fmt.Sprintf("%s was added after the migration; run `gol plugin migrate`", name)
	}
	got, err := fileDigest(filepath.Join(legacy, name, manifestName))
	if err != nil || got != want {
		return fmt.Sprintf("%s changed since it was migrated; run `gol plugin migrate` again", name)
	}
	return ""
}
