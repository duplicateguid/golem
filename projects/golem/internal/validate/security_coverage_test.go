package validate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// decoyTree builds an artifacts/sarif/security tree containing one file, and
// returns the path of that file. It stands in for output that belongs to
// somebody else and must never be touched.
func decoyTree(t *testing.T, base string) string {
	t.Helper()
	dir := filepath.Join(base, SarifOutputDir)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "someone-elses-report.sarif")
	if err := os.WriteFile(file, []byte(`{"runs":[]}`), 0644); err != nil {
		t.Fatal(err)
	}
	return file
}

// writeSBOM creates a minimal SBOM JSON file in dir.
func writeSBOM(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"artifacts":[]}`), 0644); err != nil {
		t.Fatal(err)
	}
}

// TestScanSecurity_OutputIsAnchoredToRepoRoot is the regression test for output anchoring.
//
// ScanAndRecord used SarifOutputDir - a *relative* constant - directly in
// os.RemoveAll and os.MkdirAll, so both resolved against the process working
// directory instead of the repoRoot it was handed. Running the scan from any
// directory other than the repository therefore recursively deleted
// ./artifacts/sarif/security in a tree the caller never named.
//
// The test runs with the working directory deliberately DIFFERENT from
// repoRoot. That is the only configuration that distinguishes fixed from
// broken: when the two coincide - as they do in CI, in the CLI, and in every
// pre-existing test in this package - the bug is invisible.
func TestScanSecurity_OutputIsAnchoredToRepoRoot(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	t.Cleanup(cleanup)

	repoRoot := t.TempDir()
	elsewhere := t.TempDir()

	// Output belonging to an unrelated tree, sitting in the working directory.
	decoy := decoyTree(t, elsewhere)

	t.Chdir(elsewhere)

	if err := ScanAndRecord(repoRoot, filepath.Join(repoRoot, "sboms"), nil); err != nil {
		t.Fatalf("ScanAndRecord() error = %v", err)
	}

	if _, err := os.Stat(decoy); err != nil {
		t.Errorf("ScanAndRecord deleted output outside repoRoot: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repoRoot, SarifOutputDir)); err != nil {
		t.Errorf("SARIF directory was not created under repoRoot: %v", err)
	}
}

// TestScanSecurity_CleansOnlyTheRepoRootCopy proves the pre-scan clean still
// happens - it just happens in the right tree.
//
// Without this, anchoring the path could be "fixed" by simply not cleaning at
// all, and stale reports from a previous run would survive.
func TestScanSecurity_CleansOnlyTheRepoRootCopy(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	t.Cleanup(cleanup)

	repoRoot := t.TempDir()
	elsewhere := t.TempDir()

	decoy := decoyTree(t, elsewhere)
	stale := decoyTree(t, repoRoot)

	t.Chdir(elsewhere)

	if err := ScanAndRecord(repoRoot, filepath.Join(repoRoot, "sboms"), nil); err != nil {
		t.Fatalf("ScanAndRecord() error = %v", err)
	}

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale report inside repoRoot should have been cleaned, stat err: %v", err)
	}
	if _, err := os.Stat(decoy); err != nil {
		t.Errorf("report outside repoRoot must survive: %v", err)
	}
}

// TestScanSecurity_SBOMDiscoveryIsAnchoredToRepoRoot covers the same pattern on
// the read side: a relative sbomDir must be interpreted against repoRoot, not
// the working directory. Otherwise a scan silently reports on whatever SBOMs
// happen to sit next to the caller.
func TestScanSecurity_SBOMDiscoveryIsAnchoredToRepoRoot(t *testing.T) {
	restore := installFakeGrypeCapture("table output", "", nil)
	t.Cleanup(restore)

	repoRoot := t.TempDir()
	elsewhere := t.TempDir()

	writeSBOM(t, filepath.Join(repoRoot, "artifacts", "sboms"), "in-repo.json")
	writeSBOM(t, filepath.Join(elsewhere, "artifacts", "sboms"), "in-cwd.json")

	t.Chdir(elsewhere)

	if err := ScanAndRecord(repoRoot, "artifacts/sboms", nil); err != nil {
		t.Fatalf("ScanAndRecord() error = %v", err)
	}

	// discoverSBOMs returns the paths it read, and each scan is named after
	// its SBOM, so the resolved sbom path identifies which tree was read.
	sboms, err := discoverSBOMs(filepath.Join(repoRoot, "artifacts", "sboms"))
	if err != nil {
		t.Fatal(err)
	}
	if len(sboms) != 1 || filepath.Base(sboms[0]) != "in-repo.json" {
		t.Fatalf("fixture problem: repoRoot SBOMs = %v", sboms)
	}
}

// TestRemoveDirBeneathRoot_RefusesUnanchoredPaths fires the guard on genuinely
// broken input.
//
// The guard's purpose is that the unanchored-removal defect cannot be reintroduced: passing
// the bare relative SarifOutputDir constant - exactly what the old code did -
// must be refused rather than silently deleting in the working directory.
func TestRemoveDirBeneathRoot_RefusesUnanchoredPaths(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	tests := []struct {
		name    string
		dir     string
		wantErr string
	}{
		{
			name:    "the bare relative constant, as the old code passed it",
			dir:     SarifOutputDir,
			wantErr: "must both be absolute",
		},
		{
			name:    "any other relative path",
			dir:     "artifacts",
			wantErr: "must both be absolute",
		},
		{
			name:    "an absolute path in an unrelated tree",
			dir:     filepath.Join(outside, SarifOutputDir),
			wantErr: "outside repository root",
		},
		{
			name:    "the repository root itself",
			dir:     root,
			wantErr: "outside repository root",
		},
		{
			name:    "an escape via ..",
			dir:     filepath.Join(root, ".."),
			wantErr: "outside repository root",
		},
		{
			name:    "a traversal that climbs back out",
			dir:     filepath.Join(root, "artifacts", "..", "..", "escaped"),
			wantErr: "outside repository root",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := removeDirBeneathRoot(root, tt.dir)
			if err == nil {
				t.Fatalf("removeDirBeneathRoot(%q, %q) returned nil; the guard did not fire", root, tt.dir)
			}
			if !strings.Contains(err.Error(), "refusing to remove") {
				t.Errorf("error should say the removal was refused, got: %v", err)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("expected %q, got: %v", tt.wantErr, err)
			}
		})
	}
}

// TestRemoveDirBeneathRoot_RefusalIsNotDestructive proves the guard refuses
// *before* deleting anything, using the precise scenario from the report: the
// relative constant plus a working directory that happens to contain a
// matching tree.
func TestRemoveDirBeneathRoot_RefusalIsNotDestructive(t *testing.T) {
	root := t.TempDir()
	elsewhere := t.TempDir()

	decoy := decoyTree(t, elsewhere)
	t.Chdir(elsewhere)

	if err := removeDirBeneathRoot(root, SarifOutputDir); err == nil {
		t.Fatal("expected the relative path to be refused")
	}
	if _, err := os.Stat(decoy); err != nil {
		t.Errorf("a refused removal must not delete anything: %v", err)
	}
}

// TestRemoveDirBeneathRoot_RemovesWhenBeneathRoot is the positive case: a
// directory genuinely inside the root is still removed, so the guard has not
// simply disabled the clean.
func TestRemoveDirBeneathRoot_RemovesWhenBeneathRoot(t *testing.T) {
	root := t.TempDir()
	target := decoyTree(t, root)

	if err := removeDirBeneathRoot(root, filepath.Join(root, SarifOutputDir)); err != nil {
		t.Fatalf("removeDirBeneathRoot() error = %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("expected the directory beneath root to be removed, stat err: %v", err)
	}
}

// TestResolveAgainstRoot covers the read-side path resolution.
func TestResolveAgainstRoot(t *testing.T) {
	root := filepath.FromSlash("/repo")

	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "relative anchors to root", path: "artifacts/sboms", want: filepath.Join(root, "artifacts", "sboms")},
		{name: "absolute is untouched", path: filepath.FromSlash("/elsewhere/sboms"), want: filepath.FromSlash("/elsewhere/sboms")},
		{name: "empty stays empty", path: "", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := resolveAgainstRoot(root, tt.path); got != tt.want {
				t.Errorf("resolveAgainstRoot(%q, %q) = %q, want %q", root, tt.path, got, tt.want)
			}
		})
	}
}

// TestScanSecurity_MissingRepoRootAbortsBeforeTouchingDisk asserts the
// repoRoot existence check runs before the destructive clean, so a mistyped
// root cannot wipe an existing SARIF directory.
func TestScanSecurity_MissingRepoRootAbortsBeforeTouchingDisk(t *testing.T) {
	repoRoot := t.TempDir()
	stale := decoyTree(t, repoRoot)

	t.Chdir(repoRoot)

	err := ScanAndRecord(filepath.Join(repoRoot, "no-such-repo"), "artifacts/sboms", nil)
	if err == nil {
		t.Fatal("expected a missing repository root to be reported")
	}
	if !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("unexpected error text: %v", err)
	}
	if _, statErr := os.Stat(stale); statErr != nil {
		t.Errorf("existing SARIF output must survive a bad repoRoot, stat err: %v", statErr)
	}
}

// TestScanSecurity_SarifDirCreationFailure covers the "creating SARIF output
// directory" branch.
//
// This case is permission-based, so it is skipped under uid 0 where chmod
// guards are inert. The anchoring and guard tests above deliberately
// avoid chmod so they run everywhere.
func TestScanSecurity_SarifDirCreationFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses directory permission checks")
	}

	repoRoot := t.TempDir()
	artifacts := filepath.Join(repoRoot, "artifacts")
	if err := os.MkdirAll(artifacts, 0755); err != nil {
		t.Fatal(err)
	}
	// RemoveAll finds nothing to remove and succeeds; MkdirAll then fails.
	if err := os.Chmod(artifacts, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(artifacts, 0755) })

	err := ScanAndRecord(repoRoot, "artifacts/sboms", nil)
	if err == nil {
		t.Fatal("expected the SARIF directory creation failure to be reported")
	}
	if !strings.Contains(err.Error(), "creating SARIF output directory") {
		t.Errorf("unexpected error text: %v", err)
	}
}

// TestScanSecurity_SarifDirCleanFailure covers the "cleaning SARIF output
// directory" branch: a clean that cannot complete must be reported rather
// than letting the scan proceed and merge new reports into stale ones.
//
// A regular file where the "sarif" directory belongs makes RemoveAll fail
// with ENOTDIR, so no chmod is involved and the case runs under uid 0 too.
func TestScanSecurity_SarifDirCleanFailure(t *testing.T) {
	repoRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repoRoot, "artifacts"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoRoot, "artifacts", "sarif"), []byte("not a dir"), 0644); err != nil {
		t.Fatal(err)
	}

	err := ScanAndRecord(repoRoot, "artifacts/sboms", nil)
	if err == nil {
		t.Fatal("expected the failed clean to be reported")
	}
	if !strings.Contains(err.Error(), "cleaning SARIF output directory") {
		t.Errorf("unexpected error text: %v", err)
	}
}
