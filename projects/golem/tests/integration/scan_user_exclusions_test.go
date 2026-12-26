//go:build integration && linux

package integration

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"udit.ca/golem/internal/config"
	"udit.ca/golem/internal/layout"
)

// One version per place a go.mod is put, all of them with published advisories.
const (
	userScanGit   = "v0.7.0"
	userScanSBOMs = "v0.8.0"
	userScanSARIF = "v0.10.0"
	userScanLogs  = "v0.11.0"
	userScanAdded = "v0.12.0"
)

const (
	userScanAddedDir = "third_party/samples"
	userScanLogsDir  = "artifacts/logs"
)

// userScanPlaces maps each directory of the fixture, apart from its root, to
// the version its go.mod names: one in every seeded path, and the one a user
// adds.
var userScanPlaces = map[string]string{
	".git/fixture":          userScanGit,
	"artifacts/sboms/old":   userScanSBOMs,
	"artifacts/sarif/old":   userScanSARIF,
	userScanLogsDir + "/go": userScanLogs,
	userScanAddedDir:        userScanAdded,
}

// userScanFixture is a repository with a go.mod at its root and in each of
// places.
func userScanFixture(t *testing.T, places map[string]string) string {
	t.Helper()
	root := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		files:       map[string]string{scanGoMod: scanModFile(scanVersionSource)},
	}.scaffold(t)
	for dir, version := range places {
		writeScanMod(t, root, dir, version, time.Now())
	}
	return root
}

// writeUserScanExcludes writes the user config of the fixture with entries as
// its scan.exclude list.
func writeUserScanExcludes(t *testing.T, root string, entries []string) {
	t.Helper()
	dir := filepath.Join(root, ".golem")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	section, key, _ := strings.Cut(layout.ScanExcludeKey, ".")
	writeFile(t, filepath.Join(dir, config.FileName),
		fmt.Sprintf("auto-update: false\n%s:\n  %s: [%s]\n", section, key, strings.Join(entries, ", ")))
}

// sarifExclusions is the exclusions record of a folder scan's provenance.
type sarifExclusions struct {
	Applied   bool `json:"applied"`
	Count     int  `json:"count"`
	UserAdded int  `json:"userAdded"`
}

func readSARIFExclusions(t *testing.T, data []byte) sarifExclusions {
	t.Helper()
	var report struct {
		Runs []struct {
			Properties struct {
				Provenance struct {
					Exclusions sarifExclusions `json:"exclusions"`
				} `json:"golemScanProvenance"`
			} `json:"properties"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatalf("decoding the report: %v", err)
	}
	if len(report.Runs) != 1 {
		t.Fatalf("want one run in the report, got %d", len(report.Runs))
	}
	return report.Runs[0].Properties.Provenance.Exclusions
}

// userScanCase is a user config, the repository it applies to and what a scan
// of that repository then reads.
type userScanCase struct {
	name string
	// entries is the user's list; without one there is no config file.
	entries []string
	places  map[string]string
	want    []string
	record  sarifExclusions
	// named is whether the added path is reported as skipped.
	named bool
}

// The scan.exclude list of the user config, with its seeded paths and the ones
// a user adds or removes, decides what both ways of scanning read.
func TestScansFollowUserExclusions(t *testing.T) {
	env := scanEnv(t)

	seed := config.DefaultScanExcludes()
	withAdded := append(config.DefaultScanExcludes(), userScanAddedDir)
	withoutLogs := slices.DeleteFunc(slices.Clone(withAdded), func(entry string) bool { return entry == userScanLogsDir })
	withoutAddedDir := maps.Clone(userScanPlaces)
	delete(withoutAddedDir, userScanAddedDir)

	tests := []userScanCase{
		{
			name:   "fresh config skips the seeded paths",
			places: userScanPlaces,
			want:   []string{scanVersionSource, userScanAdded},
			record: sarifExclusions{Applied: true, Count: len(seed)},
		},
		{
			name:    "added entry is left out and counted",
			entries: withAdded,
			places:  userScanPlaces,
			want:    []string{scanVersionSource},
			record:  sarifExclusions{Applied: true, Count: len(withAdded), UserAdded: 1},
			named:   true,
		},
		{
			name:    "repository without the added path is unaffected",
			entries: withAdded,
			places:  withoutAddedDir,
			want:    []string{scanVersionSource},
			record:  sarifExclusions{Applied: true, Count: len(seed)},
		},
		{
			name:    "removed seeded entry puts its path back",
			entries: withoutLogs,
			places:  userScanPlaces,
			want:    []string{scanVersionSource, userScanLogs},
			record:  sarifExclusions{Applied: true, Count: len(withoutLogs), UserAdded: 1},
			named:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { tt.run(t, env) })
	}
}

// run scans the case's repository both ways.
func (tc userScanCase) run(t *testing.T, env []string) {
	t.Helper()
	root := userScanFixture(t, tc.places)
	if tc.entries != nil {
		writeUserScanExcludes(t, root, tc.entries)
	}
	want := slices.Clone(tc.want)
	slices.Sort(want)

	// Control: every go.mod is read when nothing is excluded.
	assertUnfilteredReadsAll(t, root, tc.places)

	// No SBOM exists yet, so this is the folder scan.
	report, out := folderScan(t, root, env)
	if got := sarifModuleVersions(report); !slices.Equal(got, want) {
		t.Errorf("folder scan reports %s %v, want %v\n%s", scanModule, got, want, out)
	}
	if got := readSARIFExclusions(t, report); got != tc.record {
		t.Errorf("exclusions = %+v, want %+v\n%s", got, tc.record, out)
	}
	assertNamesAddedPath(t, out, tc.named)

	// Cleaning would delete the go.mod below artifacts/sboms before syft ran,
	// and its absence from the SBOM would then prove nothing.
	data, out := repoSBOM(t, root, env, "--clean=false")
	assertPlacesKept(t, root, tc.places)
	if got := sbomModuleVersions(t, data); !slices.Equal(got, want) {
		t.Errorf("SBOM lists %s %v, want %v\n%s", scanModule, got, want, out)
	}
	assertNamesAddedPath(t, out, tc.named)
}

// assertUnfilteredReadsAll checks that syft, excluding nothing, lists the
// version of every go.mod in places.
func assertUnfilteredReadsAll(t *testing.T, root string, places map[string]string) {
	t.Helper()
	all := unfilteredModuleVersions(t, root)
	for dir, version := range places {
		if !slices.Contains(all, version) {
			t.Fatalf("an unfiltered scan lists %v, without %s of %s: the fixture proves nothing", all, version, dir)
		}
	}
}

// assertPlacesKept checks that every go.mod in places is still there.
func assertPlacesKept(t *testing.T, root string, places map[string]string) {
	t.Helper()
	for dir := range places {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir), scanGoMod)); err != nil {
			t.Fatalf("the scan removed part of the fixture: %v", err)
		}
	}
}

// assertNamesAddedPath checks that the output of a scan, run without
// --verbose, names the added path only when the user list is why it is skipped.
func assertNamesAddedPath(t *testing.T, out string, want bool) {
	t.Helper()
	if got := strings.Contains(out, userScanAddedDir); got != want {
		t.Errorf("output names %s: %v, want %v\n%s", userScanAddedDir, got, want, out)
	}
}
