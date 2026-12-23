package chartprofile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// maxSuggestionDistance bounds how far a file name may be from a chart name and
// still be offered as "did you mean". A transposed or dropped character is one
// or two edits; beyond three the suggestion stops being a hint and becomes
// noise.
const maxSuggestionDistance = 3

// Validate reports whether the override tree beneath repoRoot is coherent for
// (cluster, profile), given the closed set of charts a deploy would install.
//
// Resolve answers one (cluster, profile, chart) question at a time and is right
// to stay quiet when a chart simply has no override file. Validate makes the
// check that question cannot: it looks at the directories as a whole, so a file
// that belongs to no chart cannot be passed over in silence.
//
// Three faults are hard errors, never a warning and never a skip:
//
//   - A named profile whose directory does not exist. The error names the
//     cluster, the profile and the expected path, and enumerates the profiles
//     that do exist — that enumeration is how anyone discovers what profiles
//     are available, at the one moment they are certainly looking for one.
//   - A named profile whose directory holds no override file for any known
//     chart. Naming a profile is a claim that it does something; a profile that
//     does nothing is a typo.
//   - Any file in a layer directory that resolves to no known chart. This is
//     the one that matters. A single transposed character in a file name makes
//     that file resolve to nothing while the profile still applies to every
//     other chart, so the deploy succeeds with one chart on its own values and
//     exits 0. The check covers the default directory as well, whether or not a
//     profile was named.
//
// The default layer is checked first, then the named profile, and within a
// directory in name order, so the reported fault is deterministic. Callers
// invoke Validate before resolving anything, so a broken tree can never produce
// a deploy that installs some charts and then fails.
//
// An absent tree is not a fault: a cluster with no overrides at all, and no
// profile named, validates cleanly. Validate only reads.
func Validate(repoRoot, cluster, profileName string, charts []string) error {
	if err := validateSegment("cluster", cluster, false); err != nil {
		return err
	}
	if err := validateSegment("profile", profileName, true); err != nil {
		return err
	}

	index := newChartIndex(charts)
	if _, _, err := scanLayer(repoRoot, Dir(cluster, DefaultProfile), index); err != nil {
		return err
	}
	if profileName == "" {
		return nil
	}
	return validateNamedProfile(repoRoot, cluster, profileName, index)
}

// ValidateProfileDir enforces the subset of [Validate]'s faults that can be
// judged without the closed chart set: a named profile's directory must exist,
// and it must contain at least one entry.
//
// It exists for the one deploy path that cannot call Validate. Every surface
// that installs from helm-charts/ — and --plan — calls Validate. But
// 'deploy chart --repo <r> --version <v>' installs a chart fetched from a Helm
// repository, which is not in helm-charts/ at all, so Validate would report its
// override file as belonging to no chart and a working install would
// hard-fail.
//
// Both faults here are chart-set independent, so neither can misfire on that
// path. The chart set is still accepted, and used only to render the
// known-charts enumeration in the empty-profile message, so the two paths
// produce byte-identical errors for the same input rather than two phrasings of
// the same complaint.
//
// An unnamed profile is not a fault: the cluster's default layer always applies
// and needs no directory. ValidateProfileDir only reads.
func ValidateProfileDir(repoRoot, cluster, profileName string, charts []string) error {
	if profileName == "" {
		return nil
	}
	if err := validateSegment("cluster", cluster, false); err != nil {
		return err
	}
	if err := validateSegment("profile", profileName, true); err != nil {
		return err
	}

	dir := Dir(cluster, profileName)
	entries, err := os.ReadDir(filepath.Join(repoRoot, filepath.FromSlash(dir)))
	if errors.Is(err, fs.ErrNotExist) {
		available, listErr := AvailableProfiles(repoRoot, cluster)
		if listErr != nil {
			return listErr
		}
		return unknownProfileError(cluster, profileName, dir, available)
	}
	if err != nil {
		return fmt.Errorf("reading profile directory %s: %w", dir, err)
	}
	if len(entries) == 0 {
		return emptyProfileError(cluster, profileName, dir, newChartIndex(charts))
	}
	return nil
}

// validateNamedProfile enforces the two faults that only apply to a profile the
// caller asked for by name: the directory must exist, and it must contribute at
// least one override file.
func validateNamedProfile(repoRoot, cluster, profileName string, index *chartIndex) error {
	dir := Dir(cluster, profileName)
	exists, matched, err := scanLayer(repoRoot, dir, index)
	if err != nil {
		return err
	}
	if !exists {
		available, listErr := AvailableProfiles(repoRoot, cluster)
		if listErr != nil {
			return listErr
		}
		return unknownProfileError(cluster, profileName, dir, available)
	}
	if matched == 0 {
		return emptyProfileError(cluster, profileName, dir, index)
	}
	return nil
}

// scanLayer reads one layer directory and reports whether it exists and how
// many override files it contributes. Every entry must resolve to a known
// chart; the first that does not is returned as an error. A missing directory
// is absent, not a fault — both layers are individually optional.
func scanLayer(repoRoot, dir string, index *chartIndex) (bool, int, error) {
	entries, err := os.ReadDir(filepath.Join(repoRoot, filepath.FromSlash(dir)))
	if errors.Is(err, fs.ErrNotExist) {
		return false, 0, nil
	}
	if err != nil {
		return false, 0, fmt.Errorf("reading profile directory %s: %w", dir, err)
	}

	matched := 0
	for _, entry := range entries {
		if entryErr := checkEntry(dir, entry, index); entryErr != nil {
			return true, 0, entryErr
		}
		matched++
	}
	return true, matched, nil
}

// checkEntry validates a single directory entry against the known chart set. An
// entry whose name belongs to no chart is the partial-miss defect; an entry that
// owns a chart's file name but is not a regular file is a tree that cannot be
// deployed either way.
func checkEntry(dir string, entry fs.DirEntry, index *chartIndex) error {
	rel := slashPath(dir, entry.Name())
	if _, known := index.byFileName[entry.Name()]; !known {
		return unresolvedOverrideError(rel, entry.Name(), index)
	}
	if !entry.Type().IsRegular() {
		return fmt.Errorf("override file %s is not a regular file", rel)
	}
	return nil
}

// AvailableProfiles lists the profile directory names defined for a cluster,
// with DefaultProfile first and the rest sorted, so the enumeration an error
// prints is stable and leads with the layer that always applies.
//
// A cluster with no profile tree yields no names rather than an error: having
// no overrides is a legitimate state, and the caller renders the absence
// itself.
func AvailableProfiles(repoRoot, cluster string) ([]string, error) {
	if err := validateSegment("cluster", cluster, false); err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(filepath.Join(repoRoot, RootDir, cluster))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("listing profiles under %s: %w", slashPath(RootDir, cluster), err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return hoistDefault(names), nil
}

// hoistDefault moves DefaultProfile to the front of an otherwise sorted list.
func hoistDefault(names []string) []string {
	for i, name := range names {
		if name != DefaultProfile {
			continue
		}
		ordered := make([]string, 0, len(names))
		ordered = append(ordered, DefaultProfile)
		ordered = append(ordered, names[:i]...)
		return append(ordered, names[i+1:]...)
	}
	return names
}

// unknownProfileError reports a profile that does not exist. It names both
// identifiers, the path it looked for, and every profile that does exist for
// that cluster: an error that says you are wrong without saying what is right
// is the failure mode this feature exists to remove.
func unknownProfileError(cluster, profileName, dir string, available []string) error {
	listing := "none — " + slashPath(RootDir, cluster) + "/ has no profile directories"
	if len(available) > 0 {
		listing = strings.Join(available, ", ")
	}
	return fmt.Errorf("profile %q not found for cluster %q\n  expected: %s/\n  available: %s",
		profileName, cluster, dir, listing)
}

// emptyProfileError reports a profile directory that contributes nothing. With
// the unresolvable-file check in force, every file present either belongs to a
// chart or has already failed, so this is reached only for a directory that is
// genuinely empty.
func emptyProfileError(cluster, profileName, dir string, index *chartIndex) error {
	return fmt.Errorf(
		"profile %q for cluster %q contains no override file for any known chart\n"+
			"  directory: %s/\n  expected at least one <chart>-overrides.yaml\n  known charts: %s",
		profileName, cluster, dir, index.list())
}

// unresolvedOverrideError reports a file that belongs to no chart, naming the
// file and, when one is close enough to be useful, the chart it was probably
// meant to be.
func unresolvedOverrideError(relPath, fileName string, index *chartIndex) error {
	suggestion := ""
	if nearest := index.nearest(fileName); nearest != "" {
		suggestion = fmt.Sprintf(" (did you mean %q?)", nearest)
	}
	return fmt.Errorf("override file %q does not match any known chart%s\n  known charts: %s",
		relPath, suggestion, index.list())
}

// chartIndex holds the closed chart set in the two forms the guard needs: the
// override file name each chart owns, and the sorted chart names the errors
// enumerate.
type chartIndex struct {
	byFileName map[string]string
	sorted     []string
}

// newChartIndex builds the index, ignoring empty names.
func newChartIndex(charts []string) *chartIndex {
	index := &chartIndex{byFileName: make(map[string]string, len(charts))}
	for _, chart := range charts {
		if chart == "" {
			continue
		}
		index.byFileName[FileName(chart)] = chart
		index.sorted = append(index.sorted, chart)
	}
	sort.Strings(index.sorted)
	return index
}

// list renders the known charts for an error message.
func (c *chartIndex) list() string {
	if len(c.sorted) == 0 {
		return "none"
	}
	return strings.Join(c.sorted, ", ")
}

// nearest returns the known chart closest to an unresolvable override file
// name, or "" when nothing is close enough to be worth suggesting. Ties break
// towards the alphabetically first chart, so the suggestion is deterministic.
func (c *chartIndex) nearest(fileName string) string {
	candidate := strings.TrimSuffix(fileName, fileSuffix)
	best, bestDistance := "", maxSuggestionDistance+1
	for _, chart := range c.sorted {
		if distance := editDistance(candidate, chart); distance < bestDistance {
			best, bestDistance = chart, distance
		}
	}
	// A short name is close to everything, so the edit must be small relative
	// to the name as well as small in absolute terms.
	if bestDistance > maxSuggestionDistance || bestDistance*2 > len(candidate) {
		return ""
	}
	return best
}

// editDistance returns the Levenshtein distance between a and b, counting a
// single-character insertion, deletion or substitution as one edit.
func editDistance(a, b string) int {
	from, to := []rune(a), []rune(b)
	prev := make([]int, len(to)+1)
	curr := make([]int, len(to)+1)
	for j := range prev {
		prev[j] = j
	}

	for i := 1; i <= len(from); i++ {
		curr[0] = i
		for j := 1; j <= len(to); j++ {
			substitution := prev[j-1]
			if from[i-1] != to[j-1] {
				substitution++
			}
			curr[j] = min(substitution, min(curr[j-1]+1, prev[j]+1))
		}
		prev, curr = curr, prev
	}
	return prev[len(to)]
}
