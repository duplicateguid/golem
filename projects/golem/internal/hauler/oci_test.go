package hauler

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeImageRefs_RenamesShortRefs(t *testing.T) {
	idx := &OCIIndex{
		SchemaVersion: 2,
		Manifests: []OCIManifestDescriptor{
			{Digest: "sha256:img1", Annotations: map[string]string{OCIRefNameAnnotation: "my-chart:1.0.0"}},
			{Digest: "sha256:other", Annotations: map[string]string{OCIRefNameAnnotation: "hauler/my-chart:1.0.0"}},
		},
	}
	images := []string{"registry.example.com/my-chart:1.0.0"}

	modified := NormalizeImageRefs(idx, images)

	if !modified {
		t.Fatal("expected NormalizeImageRefs to return true")
	}
	got := idx.Manifests[0].Annotations[OCIRefNameAnnotation]
	if got != "registry.example.com/my-chart:1.0.0" {
		t.Errorf("normalized ref = %q, want registry.example.com/my-chart:1.0.0", got)
	}
	// Chart entry should remain unchanged.
	if idx.Manifests[1].Annotations[OCIRefNameAnnotation] != "hauler/my-chart:1.0.0" {
		t.Errorf("chart ref should not be changed")
	}
}

func TestNormalizeImageRefs_ReturnsFalseWhenNoShortNames(t *testing.T) {
	idx := &OCIIndex{
		Manifests: []OCIManifestDescriptor{
			{Annotations: map[string]string{OCIRefNameAnnotation: "registry.example.com/my-image:1.0.0"}},
		},
	}
	// The image name and its short form are the same — nothing to patch.
	images := []string{"my-image:1.0.0"}

	if NormalizeImageRefs(idx, images) {
		t.Error("expected false when image names have no registry host to strip")
	}
}

func TestNormalizeImageRefs_SkipsNonMatchingRefs(t *testing.T) {
	idx := &OCIIndex{
		Manifests: []OCIManifestDescriptor{
			{Annotations: map[string]string{OCIRefNameAnnotation: "other-image:2.0.0"}},
		},
	}
	images := []string{"registry.example.com/my-chart:1.0.0"}

	if NormalizeImageRefs(idx, images) {
		t.Error("expected false when no index refs match the image short names")
	}
	if idx.Manifests[0].Annotations[OCIRefNameAnnotation] != "other-image:2.0.0" {
		t.Error("non-matching ref should not be modified")
	}
}

func TestNormalizeImageRefs_EmptyImages(t *testing.T) {
	idx := &OCIIndex{
		Manifests: []OCIManifestDescriptor{
			{Annotations: map[string]string{OCIRefNameAnnotation: "my-chart:1.0.0"}},
		},
	}
	if NormalizeImageRefs(idx, nil) {
		t.Error("expected false for empty image list")
	}
}

func TestRemoveChartRefs_RemovesMatchingChartVersions(t *testing.T) {
	idx := &OCIIndex{
		Manifests: []OCIManifestDescriptor{
			{Digest: "sha256:c1", Annotations: map[string]string{OCIRefNameAnnotation: "hauler/my-chart:1.0.0"}},
			{Digest: "sha256:c2", Annotations: map[string]string{OCIRefNameAnnotation: "hauler/my-chart:1.1.0"}},
			{Digest: "sha256:img", Annotations: map[string]string{OCIRefNameAnnotation: "registry.io/my-app:1.0.0"}},
			{Digest: "sha256:other", Annotations: map[string]string{OCIRefNameAnnotation: "hauler/other-chart:1.0.0"}},
		},
	}

	removed := RemoveChartRefs(idx, "my-chart")

	if !removed {
		t.Fatal("expected RemoveChartRefs to return true")
	}
	if len(idx.Manifests) != 2 {
		t.Fatalf("expected 2 manifests after removal, got %d: %+v", len(idx.Manifests), idx.Manifests)
	}
	for _, m := range idx.Manifests {
		if strings.HasPrefix(m.Annotations[OCIRefNameAnnotation], "hauler/my-chart:") {
			t.Errorf("removed chart entry still present: %q", m.Annotations[OCIRefNameAnnotation])
		}
	}
}

func TestRemoveChartRefs_ReturnsFalseWhenNoneMatch(t *testing.T) {
	idx := &OCIIndex{
		Manifests: []OCIManifestDescriptor{
			{Annotations: map[string]string{OCIRefNameAnnotation: "hauler/other-chart:1.0.0"}},
		},
	}
	if RemoveChartRefs(idx, "my-chart") {
		t.Error("expected false when no entries match the chart name")
	}
}

func TestStripRegistryHost(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"registry.example.com/my-chart:1.0.0", "my-chart:1.0.0"},
		{"gcr.io/project/image:tag", "project/image:tag"},
		{"localhost:5000/my-image:tag", "my-image:tag"},
		{"my-chart:1.0.0", "my-chart:1.0.0"},             // no registry host
		{"library/ubuntu:20.04", "library/ubuntu:20.04"}, // no dots/colons in first segment
	}
	for _, tt := range tests {
		got := StripRegistryHost(tt.input)
		if got != tt.want {
			t.Errorf("StripRegistryHost(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestReadWriteOCIIndex_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	idx := &OCIIndex{
		SchemaVersion: 2,
		MediaType:     "application/vnd.oci.image.index.v1+json",
		Manifests: []OCIManifestDescriptor{
			{
				MediaType: "application/vnd.oci.image.manifest.v1+json",
				Digest:    "sha256:abc123",
				Size:      512,
				Annotations: map[string]string{
					OCIRefNameAnnotation: "my-image:1.0.0",
				},
			},
		},
	}

	if err := WriteOCIIndex(dir, idx); err != nil {
		t.Fatalf("WriteOCIIndex: %v", err)
	}

	got, err := ReadOCIIndex(dir)
	if err != nil {
		t.Fatalf("ReadOCIIndex: %v", err)
	}

	if got.SchemaVersion != idx.SchemaVersion {
		t.Errorf("SchemaVersion = %d, want %d", got.SchemaVersion, idx.SchemaVersion)
	}
	if len(got.Manifests) != 1 {
		t.Fatalf("Manifests count = %d, want 1", len(got.Manifests))
	}
	if got.Manifests[0].Digest != "sha256:abc123" {
		t.Errorf("Digest = %q, want sha256:abc123", got.Manifests[0].Digest)
	}
}

func TestReadOCIIndex_MissingFileReturnsEmpty(t *testing.T) {
	dir := t.TempDir()
	idx, err := ReadOCIIndex(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if idx.SchemaVersion != 2 {
		t.Errorf("SchemaVersion = %d, want 2", idx.SchemaVersion)
	}
	if len(idx.Manifests) != 0 {
		t.Errorf("expected empty manifests, got %d", len(idx.Manifests))
	}
}

func TestReadOCIIndex_InvalidJSON(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.json"), []byte("{not valid json"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadOCIIndex(dir); err == nil {
		t.Error("expected error for invalid JSON, got nil")
	}
}

func TestWriteOCIIndex_ProducesValidJSON(t *testing.T) {
	dir := t.TempDir()
	idx := &OCIIndex{SchemaVersion: 2, Manifests: []OCIManifestDescriptor{}}
	if err := WriteOCIIndex(dir, idx); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var check map[string]any
	if err := json.Unmarshal(data, &check); err != nil {
		t.Errorf("written index is not valid JSON: %v\ncontent: %s", err, data)
	}
}

func TestWriteOCIIndex_NilIndexReturnsError(t *testing.T) {
	dir := t.TempDir()
	err := WriteOCIIndex(dir, nil)
	if err == nil {
		t.Fatal("expected error for nil index, got nil")
	}
	if !strings.Contains(err.Error(), "nil OCI index") {
		t.Errorf("error = %q, want it to contain 'nil OCI index'", err)
	}
}

func TestWriteOCIIndex_NilManifestsNormalized(t *testing.T) {
	dir := t.TempDir()
	idx := &OCIIndex{SchemaVersion: 2}
	if err := WriteOCIIndex(dir, idx); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		t.Fatal(err)
	}

	var written OCIIndex
	if err := json.Unmarshal(data, &written); err != nil {
		t.Fatalf("written index is not valid JSON: %v\ncontent: %s", err, data)
	}
	if written.Manifests == nil {
		t.Errorf("written index has nil manifests; want empty slice.\ncontent: %s", data)
	}
	if len(written.Manifests) != 0 {
		t.Errorf("written index manifests length = %d, want 0.\ncontent: %s", len(written.Manifests), data)
	}
}

func TestReadOCIIndex_NullManifestsNormalized(t *testing.T) {
	dir := t.TempDir()
	// Write an index.json with "manifests": null
	if err := os.WriteFile(filepath.Join(dir, "index.json"), []byte(`{"schemaVersion":2,"manifests":null}`), 0644); err != nil {
		t.Fatal(err)
	}
	idx, err := ReadOCIIndex(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if idx.Manifests == nil {
		t.Error("expected non-nil Manifests after reading null manifests from disk")
	}
	if len(idx.Manifests) != 0 {
		t.Errorf("expected empty manifests, got %d", len(idx.Manifests))
	}
}

func TestReadOCIIndex_MissingSchemaVersionDefaultsTo2(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.json"), []byte(`{"manifests":[]}`), 0644); err != nil {
		t.Fatal(err)
	}
	idx, err := ReadOCIIndex(dir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if idx.SchemaVersion != 2 {
		t.Errorf("SchemaVersion = %d, want 2", idx.SchemaVersion)
	}
}

func TestRemoveChartRefs_NilManifestsReturnsFalse(t *testing.T) {
	idx := &OCIIndex{SchemaVersion: 2, Manifests: nil}
	if RemoveChartRefs(idx, "my-chart") {
		t.Error("expected false for nil manifests")
	}
}
