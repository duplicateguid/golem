package build

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/hauler"
)

// TestHaulDefaultClosures_HaulerCommands invokes the DEFAULT sync/add/save
// closures (not the test stubs) against a PATH-stubbed hauler binary, covering
// both success and non-zero-exit failure.
func TestHaulDefaultClosures_HaulerCommands(t *testing.T) {
	tests := []struct {
		name    string
		invoke  func(r *hauler.Runner) error
		wantErr bool
	}{
		{
			name:   "sync-success",
			invoke: func(r *hauler.Runner) error { return haulerSyncManifestFn(r, "m.yaml") },
		},
		{
			name:   "add-chart-success",
			invoke: func(r *hauler.Runner) error { return haulerAddChartFn(r, "c", "https://repo", "1.0.0") },
		},
		{
			name:   "save-success",
			invoke: func(r *hauler.Runner) error { return haulerSaveBundleFn(r, "out.tar.zst") },
		},
		{
			name:    "sync-failure",
			invoke:  func(r *hauler.Runner) error { return haulerSyncManifestFn(r, "m.yaml") },
			wantErr: true,
		},
		{
			name:    "add-chart-failure",
			invoke:  func(r *hauler.Runner) error { return haulerAddChartFn(r, "c", "https://repo", "1.0.0") },
			wantErr: true,
		},
		{
			name:    "save-failure",
			invoke:  func(r *hauler.Runner) error { return haulerSaveBundleFn(r, "out.tar.zst") },
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script := "exit 0"
			if tt.wantErr {
				script = "exit 1"
			}
			withFakeBuildBinDir(t, map[string]string{"hauler": script})
			runner := hauler.NewRunner(t.TempDir())

			err := tt.invoke(runner)
			if tt.wantErr && err == nil {
				t.Fatal("expected error from non-zero hauler exit, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// TestHaulDefaultClosures_OCIIndex drives the DEFAULT readOCIIndexFn /
// writeOCIIndexFn closures against a real store directory.
func TestHaulDefaultClosures_OCIIndex(t *testing.T) {
	t.Run("write-then-read-roundtrip", func(t *testing.T) {
		storeDir := t.TempDir()
		idx := &hauler.OCIIndex{
			SchemaVersion: 2,
			Manifests: []hauler.OCIManifestDescriptor{
				{MediaType: "application/vnd.oci.image.manifest.v1+json", Digest: "sha256:abc123", Size: 42},
			},
		}
		if err := writeOCIIndexFn(storeDir, idx); err != nil {
			t.Fatalf("writeOCIIndexFn error: %v", err)
		}
		if _, err := os.Stat(filepath.Join(storeDir, "index.json")); err != nil {
			t.Fatalf("index.json not written: %v", err)
		}

		got, err := readOCIIndexFn(storeDir)
		if err != nil {
			t.Fatalf("readOCIIndexFn error: %v", err)
		}
		if len(got.Manifests) != 1 || got.Manifests[0].Digest != "sha256:abc123" {
			t.Errorf("round-tripped index = %+v, want single digest sha256:abc123", got.Manifests)
		}
	})

	t.Run("read-missing-returns-empty", func(t *testing.T) {
		got, err := readOCIIndexFn(t.TempDir())
		if err != nil {
			t.Fatalf("readOCIIndexFn on missing index = %v, want nil", err)
		}
		if len(got.Manifests) != 0 {
			t.Errorf("expected empty manifests, got %+v", got.Manifests)
		}
	})

	t.Run("read-malformed-errors", func(t *testing.T) {
		storeDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(storeDir, "index.json"), []byte("{not json"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := readOCIIndexFn(storeDir); err == nil {
			t.Fatal("expected error reading malformed index, got nil")
		}
	})
}

// TestNewHaulCmd_RunE executes the haul command's RunE closure end-to-end with
// all external seams stubbed.
func TestNewHaulCmd_RunE(t *testing.T) {
	stubHaulFns(t)

	saved := false
	haulerSaveBundleFn = func(*hauler.Runner, string) error {
		saved = true
		return nil
	}

	dir := t.TempDir()
	cmd := newTestCmd()
	cmd.SetArgs([]string{
		"haul",
		"--component-file", "app.component.yaml",
		"--store-dir", filepath.Join(dir, "store"),
		"--output", filepath.Join(dir, "out.tar.zst"),
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !saved {
		t.Error("haul command did not reach the save step")
	}
}

// TestExecuteBuildHaul_Errors covers executeBuildHaul's failure branches.
func TestExecuteBuildHaul_Errors(t *testing.T) {
	t.Run("multiple-component-files", func(t *testing.T) {
		stubHaulFns(t)
		dir := t.TempDir()
		for _, n := range []string{"a.component.yaml", "b.component.yaml"} {
			if err := os.WriteFile(filepath.Join(dir, n), []byte("apiVersion: v1"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		orig, _ := os.Getwd()
		if err := os.Chdir(dir); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chdir(orig) })

		err := executeBuildHaul("", filepath.Join(dir, "out.tar.zst"), filepath.Join(dir, "store"))
		if err == nil || !strings.Contains(err.Error(), "multiple component manifests found") {
			t.Fatalf("error = %v, want multiple-manifests failure", err)
		}
	})

	t.Run("read-file-error", func(t *testing.T) {
		stubHaulFns(t)
		readFileFn = func(string) ([]byte, error) { return nil, errors.New("disk gone") }
		dir := t.TempDir()
		err := executeBuildHaul("x.component.yaml", filepath.Join(dir, "o.tar.zst"), filepath.Join(dir, "store"))
		if err == nil || !strings.Contains(err.Error(), "failed to read component manifest") {
			t.Fatalf("error = %v, want read-manifest failure", err)
		}
	})

	t.Run("mkdir-store-error", func(t *testing.T) {
		stubHaulFns(t)
		mkdirAllFn = func(string, os.FileMode) error { return errors.New("mkdir denied") }
		dir := t.TempDir()
		err := executeBuildHaul("x.component.yaml", filepath.Join(dir, "o.tar.zst"), filepath.Join(dir, "store"))
		if err == nil || !strings.Contains(err.Error(), "failed to create store directory") {
			t.Fatalf("error = %v, want store-mkdir failure", err)
		}
	})

	t.Run("write-resolved-error", func(t *testing.T) {
		stubHaulFns(t)
		writeFileFn = func(string, []byte, os.FileMode) error { return errors.New("write denied") }
		dir := t.TempDir()
		err := executeBuildHaul("x.component.yaml", filepath.Join(dir, "o.tar.zst"), filepath.Join(dir, "store"))
		if err == nil || !strings.Contains(err.Error(), "failed to write resolved manifest") {
			t.Fatalf("error = %v, want write-resolved failure", err)
		}
	})

	t.Run("mkdir-output-error", func(t *testing.T) {
		stubHaulFns(t)
		dir := t.TempDir()
		output := filepath.Join(dir, "nested", "o.tar.zst")
		outDir := filepath.Dir(output)
		mkdirAllFn = func(path string, _ os.FileMode) error {
			if path == outDir {
				return errors.New("output mkdir denied")
			}
			return nil
		}
		err := executeBuildHaul("x.component.yaml", output, filepath.Join(dir, "store"))
		if err == nil || !strings.Contains(err.Error(), "failed to create output directory") {
			t.Fatalf("error = %v, want output-mkdir failure", err)
		}
	})

	t.Run("fix-oci-collisions-error", func(t *testing.T) {
		stubHaulFns(t)
		parseHaulerManifestFn = func([]byte) (*hauler.ComponentManifest, error) {
			return &hauler.ComponentManifest{Charts: []hauler.HaulerChart{{Name: "c", Version: "1.0.0"}}}, nil
		}
		readOCIIndexFn = func(string) (*hauler.OCIIndex, error) { return nil, errors.New("index unreadable") }
		dir := t.TempDir()
		err := executeBuildHaul("x.component.yaml", filepath.Join(dir, "o.tar.zst"), filepath.Join(dir, "store"))
		if err == nil || !strings.Contains(err.Error(), "reading OCI index") {
			t.Fatalf("error = %v, want fixOCICollisions failure", err)
		}
	})
}

// TestFixOCICollisions_Errors covers the internal error branches of
// fixOCICollisions in isolation.
func TestFixOCICollisions_Errors(t *testing.T) {
	t.Run("parse-error", func(t *testing.T) {
		stubHaulFns(t)
		parseHaulerManifestFn = func([]byte) (*hauler.ComponentManifest, error) {
			return nil, errors.New("bad yaml")
		}
		runner := hauler.NewRunner(t.TempDir())
		err := fixOCICollisions(runner, t.TempDir(), []byte("x"))
		if err == nil || !strings.Contains(err.Error(), "parsing component manifest") {
			t.Fatalf("error = %v, want parse failure", err)
		}
	})

	t.Run("read-index-error", func(t *testing.T) {
		stubHaulFns(t)
		parseHaulerManifestFn = func([]byte) (*hauler.ComponentManifest, error) {
			return &hauler.ComponentManifest{Charts: []hauler.HaulerChart{{Name: "c", Version: "1"}}}, nil
		}
		readOCIIndexFn = func(string) (*hauler.OCIIndex, error) { return nil, errors.New("nope") }
		runner := hauler.NewRunner(t.TempDir())
		err := fixOCICollisions(runner, t.TempDir(), []byte("x"))
		if err == nil || !strings.Contains(err.Error(), "reading OCI index") {
			t.Fatalf("error = %v, want read-index failure", err)
		}
	})

	t.Run("write-index-error", func(t *testing.T) {
		stubHaulFns(t)
		parseHaulerManifestFn = func([]byte) (*hauler.ComponentManifest, error) {
			return &hauler.ComponentManifest{Charts: []hauler.HaulerChart{{Name: "mychart", Version: "1.0.0"}}}, nil
		}
		// An index holding a stale chart ref so removeStaleChartVersions marks
		// the index modified, forcing the write.
		readOCIIndexFn = func(string) (*hauler.OCIIndex, error) {
			return &hauler.OCIIndex{
				SchemaVersion: 2,
				Manifests: []hauler.OCIManifestDescriptor{
					{Annotations: map[string]string{hauler.OCIRefNameAnnotation: "hauler/mychart:0.9.0"}},
				},
			}, nil
		}
		writeOCIIndexFn = func(string, *hauler.OCIIndex) error { return errors.New("write denied") }
		runner := hauler.NewRunner(t.TempDir())
		err := fixOCICollisions(runner, t.TempDir(), []byte("x"))
		if err == nil || !strings.Contains(err.Error(), "writing updated OCI index") {
			t.Fatalf("error = %v, want write-index failure", err)
		}
	})
}

// TestNormalizeImageRefsInIndex_NoChange covers the false-return path when the
// image list yields no short/full rewrite.
func TestNormalizeImageRefsInIndex_NoChange(t *testing.T) {
	idx := &hauler.OCIIndex{SchemaVersion: 2}
	// A bare image name (no registry host) cannot be normalized, so the helper
	// must report no modification.
	if normalizeImageRefsInIndex(idx, []hauler.HaulerImage{{Name: "plainimage:1.0"}}) {
		t.Error("normalizeImageRefsInIndex = true, want false for un-normalizable image")
	}
}

// TestAddChartsToStore_AddError covers the add-failure branch of addChartsToStore.
func TestAddChartsToStore_AddError(t *testing.T) {
	stubHaulFns(t)
	haulerAddChartFn = func(*hauler.Runner, string, string, string) error {
		return errors.New("registry unreachable")
	}
	runner := hauler.NewRunner(t.TempDir())
	err := addChartsToStore(runner, []hauler.HaulerChart{{Name: "broken", Version: "1.0.0"}})
	if err == nil || !strings.Contains(err.Error(), "adding chart") {
		t.Fatalf("error = %v, want add-chart failure", err)
	}
}
