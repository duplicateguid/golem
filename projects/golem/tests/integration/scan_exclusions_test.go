//go:build integration && linux

package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
	"time"

	"udit.ca/golem/internal/artifactmanifest"
)

// The module the fixture depends on. Every version the fixture names has
// published advisories, so grype reports whichever of them a scan reads.
const scanModule = "golang.org/x/net"

// One version per place a go.mod can be, so what a scan read is visible in what
// it reports.
const (
	scanVersionSource   = "v0.17.0" // the checked-out source
	scanVersionListed   = "v0.18.0" // build output the manifest lists
	scanVersionNewer    = "v0.19.0" // added to the artifact directory after the build
	scanVersionStale    = "v0.7.0"  // left behind by an earlier build
	scanVersionWorktree = "v0.8.0"  // a linked worktree at an older commit
)

const (
	scanGoMod       = "go.mod"
	scanProjectDir  = "artifacts/projects/api"
	scanListedEntry = "current"
	scanWorktreeDir = ".claude/worktrees/old"
)

func scanModFile(version string) string {
	return fmt.Sprintf("module example.com/api\n\ngo 1.25.3\n\nrequire %s %s\n", scanModule, version)
}

// gitInFixture runs git in dir with a test identity and no signing.
func gitInFixture(t *testing.T, dir string, args ...string) {
	t.Helper()
	full := append([]string{"-c", "user.email=test@test.com", "-c", "user.name=test", "-c", "commit.gpgSign=false"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// writeScanMod writes a go.mod naming version at rel below root, and dates it
// and the directory holding it at when.
func writeScanMod(t *testing.T, root, rel, version string, when time.Time) {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, scanGoMod)
	writeFile(t, file, scanModFile(version))
	for _, name := range []string{file, dir} {
		if err := os.Chtimes(name, when, when); err != nil {
			t.Fatal(err)
		}
	}
}

// staleScanFixture is a repository with a linked worktree at an older commit and
// an artifact directory holding current and stale build output.
func staleScanFixture(t *testing.T) string {
	t.Helper()
	root := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		files:       map[string]string{scanGoMod: scanModFile(scanVersionWorktree)},
	}.scaffold(t)
	writeFile(t, filepath.Join(root, scanGoMod), scanModFile(scanVersionSource))
	gitInFixture(t, root, "commit", "-am", "bump")
	gitInFixture(t, root, "worktree", "add", "--detach", filepath.FromSlash(scanWorktreeDir), "HEAD~1")

	built := time.Now().Add(-time.Hour)
	before, after := built.Add(-time.Hour), built.Add(time.Minute)
	writeScanMod(t, root, scanProjectDir+"/"+scanListedEntry, scanVersionListed, before)
	writeScanMod(t, root, scanProjectDir+"/later", scanVersionNewer, after)
	writeScanMod(t, root, scanProjectDir+"/previous", scanVersionStale, before)

	manifest, err := json.Marshal(artifactmanifest.Manifest{
		Version: artifactmanifest.Version,
		Entries: []string{scanListedEntry},
	})
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(root, filepath.FromSlash(scanProjectDir), artifactmanifest.FileName)
	writeFile(t, name, string(manifest))
	if err := os.Chtimes(name, built, built); err != nil {
		t.Fatal(err)
	}
	return root
}

// sbomModuleVersions returns the versions of scanModule in an SPDX JSON SBOM.
func sbomModuleVersions(t *testing.T, data []byte) []string {
	t.Helper()
	var sbom struct {
		Packages []struct {
			Name        string `json:"name"`
			VersionInfo string `json:"versionInfo"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(data, &sbom); err != nil {
		t.Fatalf("decoding the SBOM: %v\n%s", err, data)
	}
	var versions []string
	for _, p := range sbom.Packages {
		if p.Name == scanModule {
			versions = append(versions, p.VersionInfo)
		}
	}
	slices.Sort(versions)
	return slices.Compact(versions)
}

// sarifModuleVersions returns the versions of scanModule a grype SARIF report
// found. The rules of the report name only one version each, so this reads the
// message of every result.
func sarifModuleVersions(data []byte) []string {
	found := regexp.MustCompile(regexp.QuoteMeta(scanModule) + `, version (v[0-9.]+) `)
	var versions []string
	for _, match := range found.FindAllSubmatch(data, -1) {
		versions = append(versions, string(match[1]))
	}
	slices.Sort(versions)
	return slices.Compact(versions)
}

// offlineGrypeDB keeps grype on the vulnerability database already installed:
// downloading one takes longer than a golem command is allowed to run.
var offlineGrypeDB = []string{"GRYPE_DB_AUTO_UPDATE=false", "GRYPE_DB_VALIDATE_AGE=false"}

// requireGrypeDB skips the test when grype has no database to scan with.
func requireGrypeDB(t *testing.T) {
	t.Helper()
	cmd := exec.Command("grype", "db", "status")
	cmd.Env = append(os.Environ(), offlineGrypeDB...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("grype has no vulnerability database: %v\n%s", err, out)
	}
}

// scanEnv skips the test unless syft and grype can scan, and returns the
// environment golem needs to run them.
func scanEnv(t *testing.T) []string {
	t.Helper()
	for _, tool := range []string{"syft", "grype"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed: %v", tool, err)
		}
	}
	requireGrypeDB(t)
	// The tools, their version managers and grype's database live under the
	// caller's HOME. GOLEM_CONFIG_DIR stays in the fixture.
	return append([]string{"HOME=" + os.Getenv("HOME")}, offlineGrypeDB...)
}

// unfilteredModuleVersions returns what syft lists in root without exclusions.
func unfilteredModuleVersions(t *testing.T, root string) []string {
	t.Helper()
	raw, err := exec.Command("syft", "scan", "dir:"+root, "--quiet", "--output", "spdx-json").Output()
	if err != nil {
		t.Fatalf("syft: %v", err)
	}
	return sbomModuleVersions(t, raw)
}

// folderScan runs validate security on a repository without an SBOM and
// returns its report and output.
func folderScan(t *testing.T, root string, env []string) ([]byte, string) {
	t.Helper()
	out, exit := runGolemEnv(t, root, env, "validate", "security")
	if exit != 0 {
		t.Fatalf("validate security: exit %d\n%s", exit, out)
	}
	report, err := os.ReadFile(filepath.Join(root, "artifacts", "sarif", "security", "filesystem.sarif"))
	if err != nil {
		t.Fatalf("no folder scan report: %v\n%s", err, out)
	}
	return report, out
}

// repoSBOM builds the repository SBOM, with any further args, and returns it and
// the output.
func repoSBOM(t *testing.T, root string, env []string, args ...string) ([]byte, string) {
	t.Helper()
	out, exit := runGolemEnv(t, root, env, append([]string{"build", "sbom", "--repo"}, args...)...)
	if exit != 0 {
		t.Fatalf("build sbom: exit %d\n%s", exit, out)
	}
	sbomDir := filepath.Join(root, "artifacts", "sboms")
	sboms, err := filepath.Glob(filepath.Join(sbomDir, "*.spdx.json"))
	if err != nil || len(sboms) != 1 {
		t.Fatalf("want one SBOM in %s, got %v (%v)\n%s", sbomDir, sboms, err, out)
	}
	data, err := os.ReadFile(sboms[0])
	if err != nil {
		t.Fatal(err)
	}
	return data, out
}

// A scan of a repository reads the source and the current build output, not
// what an earlier build or another worktree left in it. Both ways of scanning
// run against the real tools: the SBOM, and grype's own folder scan when there
// is no SBOM.
func TestScansSkipStalePaths(t *testing.T) {
	env := scanEnv(t)
	current := []string{scanVersionSource, scanVersionListed, scanVersionNewer}
	slices.Sort(current)

	root := staleScanFixture(t)

	// Control: without exclusions syft reads the stale go.mod files too, so
	// their absence below is what Golem skipped.
	all := unfilteredModuleVersions(t, root)
	for _, stale := range []string{scanVersionStale, scanVersionWorktree} {
		if !slices.Contains(all, stale) {
			t.Fatalf("an unfiltered scan lists %v, without the stale %s: the fixture proves nothing", all, stale)
		}
	}

	// No SBOM exists yet, so this is the folder scan.
	report, out := folderScan(t, root, env)
	if got := sarifModuleVersions(report); !slices.Equal(got, current) {
		t.Errorf("folder scan reports %s %v, want %v\n%s", scanModule, got, current, out)
	}

	data, out := repoSBOM(t, root, env)
	if got := sbomModuleVersions(t, data); !slices.Equal(got, current) {
		t.Errorf("SBOM lists %s %v, want %v\n%s", scanModule, got, current, out)
	}
}
