package build

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/hauler"
)

// stubHaulFns replaces the haul package-level function variables with no-ops
// and restores them via t.Cleanup.
func stubHaulFns(t *testing.T) {
	t.Helper()

	origSync := haulerSyncManifestFn
	origAddChart := haulerAddChartFn
	origSave := haulerSaveBundleFn
	origParse := parseHaulerManifestFn
	origReadIdx := readOCIIndexFn
	origWriteIdx := writeOCIIndexFn
	origMkdir := mkdirAllFn
	origRead := readFileFn
	origWrite := writeFileFn

	haulerSyncManifestFn = func(*hauler.Runner, string) error { return nil }
	haulerAddChartFn = func(*hauler.Runner, string, string, string) error { return nil }
	haulerSaveBundleFn = func(*hauler.Runner, string) error { return nil }
	parseHaulerManifestFn = func([]byte) (*hauler.ComponentManifest, error) {
		return &hauler.ComponentManifest{}, nil
	}
	readOCIIndexFn = func(string) (*hauler.OCIIndex, error) {
		return &hauler.OCIIndex{SchemaVersion: 2}, nil
	}
	writeOCIIndexFn = func(string, *hauler.OCIIndex) error { return nil }
	mkdirAllFn = func(string, os.FileMode) error { return nil }
	readFileFn = func(string) ([]byte, error) { return []byte("apiVersion: v1"), nil }
	writeFileFn = func(string, []byte, os.FileMode) error { return nil }

	t.Cleanup(func() {
		haulerSyncManifestFn = origSync
		haulerAddChartFn = origAddChart
		haulerSaveBundleFn = origSave
		parseHaulerManifestFn = origParse
		readOCIIndexFn = origReadIdx
		writeOCIIndexFn = origWriteIdx
		mkdirAllFn = origMkdir
		readFileFn = origRead
		writeFileFn = origWrite
	})
}

func TestBuildHaulCmd_Exists(t *testing.T) {
	cmd := findSubCmd(newTestCmd(), "haul")
	if cmd == nil {
		t.Error("haul sub-command should exist")
	}
}

func TestBuildHaulCmd_HasFlags(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "haul")
	for _, name := range []string{"component-file", "output", "store-dir"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("expected flag --%s to be defined", name)
		}
	}
}

func TestBuildHaulCmd_DefaultFlagValues(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "haul")

	tests := []struct {
		flag    string
		wantDef string
	}{
		{"component-file", ""},
		{"output", "./artifacts/haul/bundle.tar.zst"},
		{"store-dir", "./artifacts/haul/store"},
	}
	for _, tt := range tests {
		f := cmd.Flags().Lookup(tt.flag)
		if f == nil {
			t.Fatalf("flag --%s not found", tt.flag)
		}
		if f.DefValue != tt.wantDef {
			t.Errorf("--%s default = %q, want %q", tt.flag, f.DefValue, tt.wantDef)
		}
	}
}

func TestExecuteBuildHaul_AutoDetectsComponentFile(t *testing.T) {
	stubHaulFns(t)

	dir := t.TempDir()
	manifest := filepath.Join(dir, "spark-kubernetes-operator.component.yaml")
	if err := os.WriteFile(manifest, []byte("apiVersion: v1"), 0644); err != nil {
		t.Fatal(err)
	}

	origDir, _ := os.Getwd()
	os.Chdir(dir)
	t.Cleanup(func() { os.Chdir(origDir) })

	if err := executeBuildHaul("", filepath.Join(dir, "out.tar.zst"), filepath.Join(dir, "store")); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteBuildHaul_SyncManifestCalled(t *testing.T) {
	stubHaulFns(t)

	called := false
	haulerSyncManifestFn = func(_ *hauler.Runner, manifest string) error {
		called = true
		// Manifest should be the resolved file (in store-dir), not the original.
		if !strings.Contains(manifest, "resolved-manifest.yaml") {
			t.Errorf("sync manifest = %q, want it to contain 'resolved-manifest.yaml'", manifest)
		}
		return nil
	}

	dir := t.TempDir()
	err := executeBuildHaul("my.component.yaml", filepath.Join(dir, "out.tar.zst"), filepath.Join(dir, "store"))
	if err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Error("expected haulerSyncManifestFn to be called")
	}
}

func TestExecuteBuildHaul_SaveCalled(t *testing.T) {
	stubHaulFns(t)

	called := false
	outPath := "/tmp/test-out/bundle.tar.zst"
	haulerSaveBundleFn = func(_ *hauler.Runner, dest string) error {
		called = true
		if dest != outPath {
			t.Errorf("save dest = %q, want %q", dest, outPath)
		}
		return nil
	}

	dir := t.TempDir()
	err := executeBuildHaul("comp.component.yaml", outPath, filepath.Join(dir, "store"))
	if err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Error("expected haulerSaveBundleFn to be called")
	}
}

func TestExecuteBuildHaul_SyncError(t *testing.T) {
	stubHaulFns(t)

	haulerSyncManifestFn = func(*hauler.Runner, string) error {
		return fmt.Errorf("sync boom")
	}

	dir := t.TempDir()
	err := executeBuildHaul("comp.yaml", filepath.Join(dir, "out.tar.zst"), filepath.Join(dir, "store"))
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "hauler store sync failed") {
		t.Errorf("error = %q, want it to contain 'hauler store sync failed'", err)
	}
}

func TestExecuteBuildHaul_SaveError(t *testing.T) {
	stubHaulFns(t)

	haulerSaveBundleFn = func(*hauler.Runner, string) error {
		return fmt.Errorf("save boom")
	}

	dir := t.TempDir()
	err := executeBuildHaul("comp.yaml", filepath.Join(dir, "out.tar.zst"), filepath.Join(dir, "store"))
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "hauler store save failed") {
		t.Errorf("error = %q, want it to contain 'hauler store save failed'", err)
	}
}

func TestExecuteBuildHaul_NoComponentFile(t *testing.T) {
	stubHaulFns(t)

	dir := t.TempDir()
	origDir, _ := os.Getwd()
	os.Chdir(dir)
	t.Cleanup(func() { os.Chdir(origDir) })

	err := executeBuildHaul("", filepath.Join(dir, "out.tar.zst"), filepath.Join(dir, "store"))
	if err == nil {
		t.Fatal("expected error when no component file found")
	}
	if !strings.Contains(err.Error(), "no *.component.yaml found") {
		t.Errorf("error = %q, want it to contain 'no *.component.yaml found'", err)
	}
}

func TestExecuteBuildHaul_EnvVarExpansion(t *testing.T) {
	stubHaulFns(t)

	t.Setenv("TEST_HELM_REPO", "https://repo.example.com")
	t.Setenv("TEST_VERSION", "1.2.3")

	var writtenContent []byte
	readFileFn = func(string) ([]byte, error) {
		return []byte("repoURL: ${TEST_HELM_REPO}\nversion: ${TEST_VERSION}"), nil
	}
	writeFileFn = func(_ string, data []byte, _ os.FileMode) error {
		writtenContent = data
		return nil
	}

	dir := t.TempDir()
	err := executeBuildHaul("test.component.yaml", filepath.Join(dir, "out.tar.zst"), filepath.Join(dir, "store"))
	if err != nil {
		t.Fatal(err)
	}

	got := string(writtenContent)
	if !strings.Contains(got, "https://repo.example.com") {
		t.Errorf("resolved manifest missing HELM_REPO expansion: %s", got)
	}
	if !strings.Contains(got, "1.2.3") {
		t.Errorf("resolved manifest missing VERSION expansion: %s", got)
	}
	if strings.Contains(got, "${TEST_HELM_REPO}") {
		t.Error("resolved manifest still contains unexpanded ${TEST_HELM_REPO}")
	}
}

// TestExecuteBuildHaul_ChartReAddCalledForEachChart verifies that
// haulerAddChartFn is called once per chart declared in the manifest.
// This is the fix for part (a) of the hauler OCI name-collision bug:
// charts dropped by same-named images during sync
// are restored by an explicit re-add.
func TestExecuteBuildHaul_ChartReAddCalledForEachChart(t *testing.T) {
	stubHaulFns(t)

	parseHaulerManifestFn = func([]byte) (*hauler.ComponentManifest, error) {
		return &hauler.ComponentManifest{
			Charts: []hauler.HaulerChart{
				{Name: "my-chart", RepoURL: "https://charts.example.com", Version: "1.0.0"},
				{Name: "other-chart", RepoURL: "https://charts.example.com", Version: "2.0.0"},
			},
		}, nil
	}

	var addedCharts []string
	haulerAddChartFn = func(_ *hauler.Runner, name, _, _ string) error {
		addedCharts = append(addedCharts, name)
		return nil
	}

	dir := t.TempDir()
	if err := executeBuildHaul("comp.yaml", filepath.Join(dir, "out.tar.zst"), filepath.Join(dir, "store")); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(addedCharts) != 2 {
		t.Fatalf("expected 2 chart re-adds, got %d: %v", len(addedCharts), addedCharts)
	}
	if addedCharts[0] != "my-chart" || addedCharts[1] != "other-chart" {
		t.Errorf("chart re-adds = %v, want [my-chart other-chart]", addedCharts)
	}
}

// TestExecuteBuildHaul_ImageRefsNormalizedBeforeChartAdd verifies that when the
// manifest has both images and charts, image refs are normalized to full-registry
// names BEFORE charts are added. This is the fix for hauler's OCI name-collision
// bug: after hauler store sync, image refs use short
// names (e.g. "my-chart:1.0.0") that collide with chart refs of the same
// name:version (e.g. "hauler/my-chart:1.0.0"). Normalization makes them
// distinct so both can coexist in the index.
func TestExecuteBuildHaul_ImageRefsNormalizedBeforeChartAdd(t *testing.T) {
	stubHaulFns(t)

	parseHaulerManifestFn = func([]byte) (*hauler.ComponentManifest, error) {
		return &hauler.ComponentManifest{
			Charts: []hauler.HaulerChart{
				{Name: "my-chart", RepoURL: "https://charts.example.com", Version: "1.0.0"},
			},
			Images: []hauler.HaulerImage{
				{Name: "registry.example.com/my-chart:1.0.0"},
			},
		}, nil
	}

	// After sync, the image ref in index.json is the short form (collision risk).
	idx := &hauler.OCIIndex{
		SchemaVersion: 2,
		Manifests: []hauler.OCIManifestDescriptor{
			{
				Digest:      "sha256:img001",
				Annotations: map[string]string{hauler.OCIRefNameAnnotation: "my-chart:1.0.0"},
			},
		},
	}
	readOCIIndexFn = func(string) (*hauler.OCIIndex, error) { return idx, nil }

	var writtenIdx *hauler.OCIIndex
	var order []string
	writeOCIIndexFn = func(_ string, i *hauler.OCIIndex) error {
		writtenIdx = i
		order = append(order, "normalize")
		return nil
	}
	haulerAddChartFn = func(*hauler.Runner, string, string, string) error {
		order = append(order, "chart")
		return nil
	}

	dir := t.TempDir()
	if err := executeBuildHaul("comp.yaml", filepath.Join(dir, "out.tar.zst"), filepath.Join(dir, "store")); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if writtenIdx == nil {
		t.Fatal("expected writeOCIIndexFn to be called for normalization")
	}

	// The written index should carry the full-registry ref.
	found := false
	for _, m := range writtenIdx.Manifests {
		if m.Annotations[hauler.OCIRefNameAnnotation] == "registry.example.com/my-chart:1.0.0" {
			found = true
		}
	}
	if !found {
		t.Errorf("normalized index missing full-registry ref; manifests = %+v", writtenIdx.Manifests)
	}

	// Normalization must happen before chart add.
	if len(order) < 2 || order[0] != "normalize" || order[1] != "chart" {
		t.Errorf("operation order = %v, want [normalize chart]", order)
	}
}

// TestExecuteBuildHaul_OldChartVersionsCleaned verifies that old chart versions
// are removed from the OCI index before the current chart is added. This keeps a
// long-lived store that has accumulated multiple versions of a chart from
// producing a bundle that contains all of them.
func TestExecuteBuildHaul_OldChartVersionsCleaned(t *testing.T) {
	stubHaulFns(t)

	parseHaulerManifestFn = func([]byte) (*hauler.ComponentManifest, error) {
		return &hauler.ComponentManifest{
			Charts: []hauler.HaulerChart{
				{Name: "my-chart", RepoURL: "https://charts.example.com", Version: "1.2.0"},
			},
		}, nil
	}

	// Store has two old chart versions plus an image.
	idx := &hauler.OCIIndex{
		SchemaVersion: 2,
		Manifests: []hauler.OCIManifestDescriptor{
			{Digest: "sha256:old1", Annotations: map[string]string{hauler.OCIRefNameAnnotation: "hauler/my-chart:1.0.0"}},
			{Digest: "sha256:old2", Annotations: map[string]string{hauler.OCIRefNameAnnotation: "hauler/my-chart:1.1.0"}},
			{Digest: "sha256:img1", Annotations: map[string]string{hauler.OCIRefNameAnnotation: "some-image:1.2.0"}},
		},
	}
	readOCIIndexFn = func(string) (*hauler.OCIIndex, error) { return idx, nil }

	var writtenIdx *hauler.OCIIndex
	writeOCIIndexFn = func(_ string, i *hauler.OCIIndex) error {
		writtenIdx = i
		return nil
	}

	dir := t.TempDir()
	if err := executeBuildHaul("comp.yaml", filepath.Join(dir, "out.tar.zst"), filepath.Join(dir, "store")); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if writtenIdx == nil {
		t.Fatal("expected writeOCIIndexFn to be called to remove old chart versions")
	}
	for _, m := range writtenIdx.Manifests {
		ref := m.Annotations[hauler.OCIRefNameAnnotation]
		if strings.HasPrefix(ref, "hauler/my-chart:") {
			t.Errorf("old chart ref %q should have been removed", ref)
		}
	}
	// The image entry should remain.
	imageKept := false
	for _, m := range writtenIdx.Manifests {
		if m.Digest == "sha256:img1" {
			imageKept = true
		}
	}
	if !imageKept {
		t.Error("non-chart image entry should be preserved")
	}
}

// TestExecuteBuildHaul_NoChartsSkipsNormalization verifies that readOCIIndexFn
// and writeOCIIndexFn are NOT called when the manifest has no charts (no chart
// adds means no collision risk, so normalization is unnecessary).
func TestExecuteBuildHaul_NoChartsSkipsNormalization(t *testing.T) {
	stubHaulFns(t)

	parseHaulerManifestFn = func([]byte) (*hauler.ComponentManifest, error) {
		return &hauler.ComponentManifest{Charts: nil}, nil
	}

	readCalled := false
	readOCIIndexFn = func(string) (*hauler.OCIIndex, error) {
		readCalled = true
		return &hauler.OCIIndex{SchemaVersion: 2}, nil
	}
	writeCalled := false
	writeOCIIndexFn = func(string, *hauler.OCIIndex) error {
		writeCalled = true
		return nil
	}

	dir := t.TempDir()
	if err := executeBuildHaul("comp.yaml", filepath.Join(dir, "out.tar.zst"), filepath.Join(dir, "store")); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if readCalled {
		t.Error("readOCIIndexFn should not be called when manifest has no charts")
	}
	if writeCalled {
		t.Error("writeOCIIndexFn should not be called when manifest has no charts")
	}
}
