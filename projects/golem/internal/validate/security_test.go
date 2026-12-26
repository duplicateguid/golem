package validate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"udit.ca/golem/internal/taskrunner"
)

// ---------------------------------------------------------------------------
// discoverSBOMs tests
// ---------------------------------------------------------------------------

func TestDiscoverSBOMs_FindsJSONFiles(t *testing.T) {
	tmp := t.TempDir()

	for _, name := range []string{"app-one.json", "app-two.json"} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte("{}"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	// Non-JSON file should be skipped
	if err := os.WriteFile(filepath.Join(tmp, "readme.txt"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}

	sboms, err := discoverSBOMs(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(sboms) != 2 {
		t.Fatalf("expected 2 SBOMs, got %d", len(sboms))
	}

	names := map[string]bool{}
	for _, s := range sboms {
		names[filepath.Base(s)] = true
	}
	if !names["app-one.json"] {
		t.Error("expected to find app-one.json")
	}
	if !names["app-two.json"] {
		t.Error("expected to find app-two.json")
	}
}

func TestDiscoverSBOMs_SkipsDirectories(t *testing.T) {
	tmp := t.TempDir()

	if err := os.MkdirAll(filepath.Join(tmp, "subdir"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "sbom.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}

	sboms, err := discoverSBOMs(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sboms) != 1 {
		t.Fatalf("expected 1 SBOM, got %d", len(sboms))
	}
}

func TestDiscoverSBOMs_EmptyDir(t *testing.T) {
	tmp := t.TempDir()

	sboms, err := discoverSBOMs(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sboms) != 0 {
		t.Errorf("expected 0 SBOMs in empty dir, got %d", len(sboms))
	}
}

func TestDiscoverSBOMs_MissingDir(t *testing.T) {
	_, err := discoverSBOMs("/nonexistent/sbom/dir")
	if err == nil {
		t.Error("expected error for missing directory, got nil")
	}
}

func TestDiscoverSBOMs_ReturnsFullPaths(t *testing.T) {
	tmp := t.TempDir()

	if err := os.WriteFile(filepath.Join(tmp, "test.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}

	sboms, err := discoverSBOMs(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sboms) != 1 {
		t.Fatalf("expected 1 SBOM, got %d", len(sboms))
	}

	expected := filepath.Join(tmp, "test.json")
	if sboms[0] != expected {
		t.Errorf("expected full path %q, got %q", expected, sboms[0])
	}
}

func TestDiscoverSBOMs_MixedFileTypes(t *testing.T) {
	tmp := t.TempDir()

	files := map[string]bool{
		"a.json":  true,
		"b.json":  true,
		"c.xml":   false,
		"d.sarif": false,
		"e.txt":   false,
		"f.jsonl": false,
		"g.JSON":  false, // case-sensitive — shouldn't match
		"h.json":  true,
	}

	for name := range files {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte("{}"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	sboms, err := discoverSBOMs(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expectedCount := 0
	for _, isJSON := range files {
		if isJSON {
			expectedCount++
		}
	}
	if len(sboms) != expectedCount {
		t.Errorf("expected %d SBOMs, got %d", expectedCount, len(sboms))
	}
}

func TestDiscoverSBOMs_SingleFile(t *testing.T) {
	tmp := t.TempDir()

	if err := os.WriteFile(filepath.Join(tmp, "only.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}

	sboms, err := discoverSBOMs(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sboms) != 1 {
		t.Fatalf("expected 1 SBOM, got %d", len(sboms))
	}
	if filepath.Base(sboms[0]) != "only.json" {
		t.Errorf("expected only.json, got %q", filepath.Base(sboms[0]))
	}
}

func TestDiscoverSBOMs_SkipsSubdirWithJSON(t *testing.T) {
	tmp := t.TempDir()

	// JSON file inside a subdirectory should NOT be found (non-recursive)
	subdir := filepath.Join(tmp, "nested")
	if err := os.MkdirAll(subdir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subdir, "deep.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}

	sboms, err := discoverSBOMs(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sboms) != 0 {
		t.Errorf("expected 0 SBOMs (nested files should be skipped), got %d", len(sboms))
	}
}

// ---------------------------------------------------------------------------
// ScanAndRecord tests
// ---------------------------------------------------------------------------

func TestScanSecurity_NonExistentRepoRoot(t *testing.T) {
	err := ScanAndRecord("/nonexistent/repo/root", "sboms", nil)
	if err == nil {
		t.Error("expected error for non-existent repo root, got nil")
	}
	if !strings.Contains(err.Error(), "does not exist") {
		t.Errorf("error should mention 'does not exist', got: %v", err)
	}
}

func TestScanSecurity_NoSBOMs_FallbackFilesystemScan(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()

	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	// Create an empty sbom dir so discoverSBOMs returns 0
	sbomDir := filepath.Join(tmp, "sboms")
	if err := os.MkdirAll(sbomDir, 0755); err != nil {
		t.Fatal(err)
	}

	err = ScanAndRecord(tmp, sbomDir, nil)
	if err != nil {
		t.Fatalf("expected nil error with fake runner, got %v", err)
	}

	_ = os.RemoveAll(filepath.Join(tmp, "artifacts"))
}

func TestScanSecurity_WithSBOMs_FailsOnGrypeError(t *testing.T) {
	cleanupCapture := installFakeGrypeCapture("", "1 vulnerability found", errors.New("exit status 1"))
	defer cleanupCapture()

	tmp := t.TempDir()

	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	sbomDir := filepath.Join(tmp, "sboms")
	if err := os.MkdirAll(sbomDir, 0755); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"app-a.json", "app-b.json"} {
		if err := os.WriteFile(filepath.Join(sbomDir, name), []byte("{}"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	err = ScanAndRecord(tmp, sbomDir, nil)
	if err == nil {
		t.Fatal("expected error from fake grype capture, got nil")
	}
	if !strings.Contains(err.Error(), "failed") {
		t.Errorf("expected error containing 'failed', got: %v", err)
	}

	_ = os.RemoveAll(filepath.Join(tmp, "artifacts"))
}

func TestScanSecurity_WithSBOMs_Succeeds(t *testing.T) {
	cleanupCapture := installFakeGrypeCapture("scan output", "", nil)
	defer cleanupCapture()

	tmp := t.TempDir()

	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	sbomDir := filepath.Join(tmp, "sboms")
	if err := os.MkdirAll(sbomDir, 0755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(sbomDir, "app.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}

	err = ScanAndRecord(tmp, sbomDir, nil)
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}

	_ = os.RemoveAll(filepath.Join(tmp, "artifacts"))
}

func TestScanSecurity_MissingSBOMDir_FallsBack(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()

	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	// Non-existent SBOM dir — discoverSBOMs returns error, len(sboms) == 0
	err = ScanAndRecord(tmp, "/nonexistent/sbom/dir", nil)
	if err != nil {
		t.Fatalf("expected nil error with fake runner fallback, got %v", err)
	}

	_ = os.RemoveAll(filepath.Join(tmp, "artifacts"))
}

func TestScanSecurity_CleansSarifDir(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()

	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	sbomDir := filepath.Join(tmp, "sboms")
	if err := os.MkdirAll(sbomDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Pre-create SARIF dir with a stale file
	if err := os.MkdirAll(SarifOutputDir, 0755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(SarifOutputDir, "old-report.sarif")
	if err := os.WriteFile(stale, []byte("stale"), 0644); err != nil {
		t.Fatal(err)
	}

	// Run ScanAndRecord — it should clean the SARIF dir first
	_ = ScanAndRecord(tmp, sbomDir, nil)

	// The stale file should have been removed
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("expected stale SARIF file to be removed, but it still exists")
	}

	_ = os.RemoveAll(filepath.Join(tmp, "artifacts"))
}

func TestScanSecurity_CreatesSarifDir(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()

	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	// Remove SARIF dir if it exists from previous tests
	_ = os.RemoveAll(SarifOutputDir)

	sbomDir := filepath.Join(tmp, "sboms")
	if err := os.MkdirAll(sbomDir, 0755); err != nil {
		t.Fatal(err)
	}

	_ = ScanAndRecord(tmp, sbomDir, nil)

	if _, err := os.Stat(SarifOutputDir); os.IsNotExist(err) {
		t.Errorf("expected SARIF output directory %q to be created", SarifOutputDir)
	}

	_ = os.RemoveAll(filepath.Join(tmp, "artifacts"))
}

// ---------------------------------------------------------------------------
// ScanFilesystem tests
// ---------------------------------------------------------------------------

func TestScanFilesystem_NonExistentRoot(t *testing.T) {
	err := ScanFilesystem("/nonexistent/path")
	if err == nil {
		t.Error("expected error for non-existent root")
	}
}

func TestScanFilesystem_DelegatesToScanAndRecord(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()

	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	// ScanFilesystem delegates to ScanAndRecord with "artifacts/sboms" as SBOM dir.
	err = ScanFilesystem(tmp)
	if err != nil {
		t.Fatalf("expected nil error with fake runner, got %v", err)
	}

	_ = os.RemoveAll(filepath.Join(tmp, "artifacts"))
}

// ---------------------------------------------------------------------------
// Parallel scanning tests
// ---------------------------------------------------------------------------

func TestScanSecurity_MultipleSBOMs_ParallelSuccess(t *testing.T) {
	var mu sync.Mutex
	callCount := 0
	cleanup := installFakeGrypeCapture("scan ok", "", nil)
	// Wrap capture to count calls
	origCapture := RunGrypeCapture
	RunGrypeCapture = func(args ...string) (string, string, error) {
		mu.Lock()
		callCount++
		mu.Unlock()
		return origCapture(args...)
	}
	defer cleanup()

	tmp := t.TempDir()

	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	sbomDir := filepath.Join(tmp, "sboms")
	if err := os.MkdirAll(sbomDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Create 5 SBOM files to test parallel scanning
	for i := 0; i < 5; i++ {
		name := filepath.Join(sbomDir, fmt.Sprintf("app-%d.json", i))
		if err := os.WriteFile(name, []byte("{}"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	err = ScanAndRecord(tmp, sbomDir, nil)
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}

	mu.Lock()
	if callCount != 5 {
		t.Errorf("expected 5 grype calls (one per SBOM), got %d", callCount)
	}
	mu.Unlock()

	_ = os.RemoveAll(filepath.Join(tmp, "artifacts"))
}

func TestScanSBOMs_WarmsDBOnceBeforeFanOut(t *testing.T) {
	var mu sync.Mutex
	warmed := false
	warmCount := 0
	captureCount := 0

	origUpdate := grypeDBUpdate
	grypeDBUpdate = func() error {
		mu.Lock()
		defer mu.Unlock()
		warmCount++
		warmed = true
		return nil
	}
	defer func() { grypeDBUpdate = origUpdate }()

	origCapture := RunGrypeCapture
	RunGrypeCapture = func(args ...string) (string, string, error) {
		mu.Lock()
		defer mu.Unlock()
		captureCount++
		if !warmed {
			t.Errorf("expected grype DB warm-up before scan fan-out")
		}
		return "scan ok", "", emitFakeSARIF(args)
	}
	defer func() { RunGrypeCapture = origCapture }()

	tmp := t.TempDir()
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	sbomDir := filepath.Join(tmp, "sboms")
	if err := os.MkdirAll(sbomDir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.json", "b.json", "c.json"} {
		if err := os.WriteFile(filepath.Join(sbomDir, name), []byte("{}"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	if err := ScanAndRecord(tmp, sbomDir, nil); err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if warmCount != 1 {
		t.Errorf("expected grype DB warm-up once, got %d", warmCount)
	}
	if captureCount != 3 {
		t.Errorf("expected 3 grype scans, got %d", captureCount)
	}
}

func TestScanSecurity_PartialFailure_ReportsAllErrors(t *testing.T) {
	callNum := 0
	var mu sync.Mutex
	orig := RunGrypeCapture
	RunGrypeCapture = func(args ...string) (string, string, error) {
		mu.Lock()
		callNum++
		n := callNum
		mu.Unlock()
		if n%2 == 0 {
			return "", "critical vuln found", errors.New("exit status 1")
		}
		return "clean", "", emitFakeSARIF(args)
	}
	defer func() { RunGrypeCapture = orig }()

	tmp := t.TempDir()

	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	sbomDir := filepath.Join(tmp, "sboms")
	if err := os.MkdirAll(sbomDir, 0755); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"a.json", "b.json", "c.json", "d.json"} {
		if err := os.WriteFile(filepath.Join(sbomDir, name), []byte("{}"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	err = ScanAndRecord(tmp, sbomDir, nil)
	if err == nil {
		t.Fatal("expected error when some scans fail, got nil")
	}
	if !strings.Contains(err.Error(), "failed") {
		t.Errorf("error should mention 'failed', got: %v", err)
	}

	_ = os.RemoveAll(filepath.Join(tmp, "artifacts"))
}

func TestScanSecurity_SarifDirCreatedForSBOMScan(t *testing.T) {
	cleanupCapture := installFakeGrypeCapture("output", "", nil)
	defer cleanupCapture()

	tmp := t.TempDir()

	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	// Ensure SARIF dir does not exist beforehand
	_ = os.RemoveAll(SarifOutputDir)

	sbomDir := filepath.Join(tmp, "sboms")
	if err := os.MkdirAll(sbomDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sbomDir, "app.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}

	err = ScanAndRecord(tmp, sbomDir, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, statErr := os.Stat(SarifOutputDir); os.IsNotExist(statErr) {
		t.Errorf("expected SARIF output dir %q to exist after scan", SarifOutputDir)
	}

	_ = os.RemoveAll(filepath.Join(tmp, "artifacts"))
}

// ---------------------------------------------------------------------------
// defaultRunGrypeCapture tests
// ---------------------------------------------------------------------------

func TestDefaultRunGrypeCapture(t *testing.T) {
	tests := []struct {
		name     string
		verbose  bool
		exitCode int
		stderr   string
		wantErr  bool
	}{
		{name: "success", exitCode: 0, wantErr: false},
		{name: "success verbose", verbose: true, exitCode: 0, wantErr: false},
		{name: "failure", exitCode: 1, stderr: "boom", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cleanup := installFakeExec(tt.exitCode, tt.stderr)
			defer cleanup()
			if tt.verbose {
				orig := taskrunner.IsVerbose()
				taskrunner.SetVerbose(true)
				defer taskrunner.SetVerbose(orig)
			}

			_, _, err := defaultRunGrypeCapture("sbom:x", "-o", "table")
			if (err != nil) != tt.wantErr {
				t.Fatalf("defaultRunGrypeCapture() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestScanSecurity_FilesystemFallback_RunnerError(t *testing.T) {
	_, cleanup := installFakeRunner(fmt.Errorf("grype not found"))
	defer cleanup()

	tmp := t.TempDir()

	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	sbomDir := filepath.Join(tmp, "empty-sboms")
	if err := os.MkdirAll(sbomDir, 0755); err != nil {
		t.Fatal(err)
	}

	err = ScanAndRecord(tmp, sbomDir, nil)
	if err == nil {
		t.Error("expected error when runner fails, got nil")
	}

	_ = os.RemoveAll(filepath.Join(tmp, "artifacts"))
}

// ---------------------------------------------------------------------------
// Native grype argument tests
// ---------------------------------------------------------------------------

// TestRunGrypeSBOM_NativeArgs verifies runGrypeSBOM invokes grype natively
// with an `sbom:` target plus table + SARIF outputs, and no Docker artefacts.
func TestRunGrypeSBOM_NativeArgs(t *testing.T) {
	var capturedArgs []string
	orig := RunGrypeCapture
	RunGrypeCapture = func(args ...string) (string, string, error) {
		capturedArgs = args
		return "", "", emitFakeSARIF(args)
	}
	defer func() { RunGrypeCapture = orig }()

	tmp := t.TempDir()
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	sbomDir := filepath.Join(tmp, "sboms")
	if err := os.MkdirAll(sbomDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sbomDir, "app.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := ScanAndRecord(tmp, sbomDir, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(capturedArgs) == 0 {
		t.Fatal("expected RunGrypeCapture to be called with args")
	}

	joined := strings.Join(capturedArgs, " ")
	assertNativeGrypeArgs(t, capturedArgs)
	if !strings.Contains(joined, "sbom:") {
		t.Errorf("expected an sbom: target, got args %v", capturedArgs)
	}
	if !strings.HasSuffix(capturedArgs[0], "app.json") || !strings.HasPrefix(capturedArgs[0], "sbom:") {
		t.Errorf("expected first arg to be sbom:<abs app.json>, got %q", capturedArgs[0])
	}

	_ = os.RemoveAll(filepath.Join(tmp, "artifacts"))
}

// TestRunGrypeFilesystem_NativeArgs verifies the filesystem fallback runs grype
// natively with a `dir:` target plus table + SARIF outputs, and no Docker flags.
func TestRunGrypeFilesystem_NativeArgs(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	// Empty SBOM dir forces the filesystem-scan code path.
	sbomDir := filepath.Join(tmp, "sboms")
	if err := os.MkdirAll(sbomDir, 0755); err != nil {
		t.Fatal(err)
	}

	if err := ScanAndRecord(tmp, sbomDir, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Args) == 0 {
		t.Fatal("expected at least one command to be recorded")
	}

	args := fake.Args[0]
	if len(args) == 0 || args[0] != "grype" {
		t.Fatalf("expected grype to be invoked, got args %v", args)
	}
	// Drop argv[0] ("grype") before asserting the grype arguments.
	assertNativeGrypeArgs(t, args[1:])
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "dir:") {
		t.Errorf("expected a dir: target, got args %v", args)
	}
}

// assertNativeGrypeArgs checks that a grype argument list uses the native CLI
// shape (table + SARIF outputs) and carries no Docker-era artefacts.
func assertNativeGrypeArgs(t *testing.T, args []string) {
	t.Helper()
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-o table") {
		t.Errorf("expected `-o table`, got args %v", args)
	}
	if !strings.Contains(joined, "-o sarif=") {
		t.Errorf("expected `-o sarif=<file>`, got args %v", args)
	}
	for _, arg := range args {
		if isDockerEraGrypeArg(arg) {
			t.Errorf("native grype args must not contain Docker-era arg %q, got %v", arg, args)
		}
	}
}

func isDockerEraGrypeArg(arg string) bool {
	switch arg {
	case "docker", "--mount", "--rm", "--pull", "type=bind":
		return true
	default:
		return strings.HasPrefix(arg, "type=bind,")
	}
}

// ---------------------------------------------------------------------------
// grype DB warm-up tests
// ---------------------------------------------------------------------------

// TestHelperProcess is not a real test. It is re-executed as a fake grype
// subprocess by installFakeExec: it writes HELPER_STDERR to stderr and exits
// with HELPER_EXIT.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	if msg := os.Getenv("HELPER_STDERR"); msg != "" {
		_, _ = fmt.Fprint(os.Stderr, msg)
	}
	code := 0
	if _, err := fmt.Sscanf(os.Getenv("HELPER_EXIT"), "%d", &code); err != nil {
		code = 0
	}
	os.Exit(code)
}

func TestDefaultGrypeDBUpdate(t *testing.T) {
	tests := []struct {
		name      string
		exitCode  int
		stderr    string
		verbose   bool
		wantErr   bool
		wantInErr string
	}{
		{name: "success", exitCode: 0, wantErr: false},
		{name: "success verbose", exitCode: 0, verbose: true, wantErr: false},
		{name: "failure with output", exitCode: 1, stderr: "db download failed", wantErr: true, wantInErr: "db download failed"},
		{name: "failure without output", exitCode: 1, stderr: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cleanup := installFakeExec(tt.exitCode, tt.stderr)
			defer cleanup()
			if tt.verbose {
				orig := taskrunner.IsVerbose()
				taskrunner.SetVerbose(true)
				defer taskrunner.SetVerbose(orig)
			}

			err := defaultGrypeDBUpdate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("defaultGrypeDBUpdate() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantInErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantInErr)) {
				t.Errorf("expected error to contain %q, got %v", tt.wantInErr, err)
			}
		})
	}
}

// TestScanSBOMs_WarmupErrorIsNonFatal verifies a failing DB warm-up does not
// abort the scan: ScanAndRecord still proceeds and succeeds.
func TestScanSBOMs_WarmupErrorIsNonFatal(t *testing.T) {
	origUpdate := grypeDBUpdate
	grypeDBUpdate = func() error { return errors.New("db locked") }
	defer func() { grypeDBUpdate = origUpdate }()

	cleanupCapture := installFakeGrypeCapture("scan ok", "", nil)
	defer cleanupCapture()

	tmp := t.TempDir()
	oldWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWd) }()

	sbomDir := filepath.Join(tmp, "sboms")
	if err := os.MkdirAll(sbomDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sbomDir, "app.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := ScanAndRecord(tmp, sbomDir, nil); err != nil {
		t.Fatalf("expected scan to succeed despite warm-up error, got %v", err)
	}

	_ = os.RemoveAll(filepath.Join(tmp, "artifacts"))
}
