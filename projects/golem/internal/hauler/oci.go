package hauler

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	ociIndexFilename = "index.json"
	// OCIRefNameAnnotation is the OCI annotation key for the human-readable
	// reference name stored per manifest entry.
	OCIRefNameAnnotation = "org.opencontainers.image.ref.name"
)

// OCIIndex is the top-level OCI image index (OCI spec: image-index.md).
type OCIIndex struct {
	SchemaVersion int                     `json:"schemaVersion"`
	MediaType     string                  `json:"mediaType,omitempty"`
	Manifests     []OCIManifestDescriptor `json:"manifests"`
}

// OCIManifestDescriptor is a single manifest entry inside the OCI index.
type OCIManifestDescriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Size        int64             `json:"size"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// ReadOCIIndex reads the OCI index.json from the hauler store directory.
// Returns an empty index if the file does not exist.
func ReadOCIIndex(storeDir string) (*OCIIndex, error) {
	path := filepath.Join(storeDir, ociIndexFilename)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &OCIIndex{SchemaVersion: 2, Manifests: []OCIManifestDescriptor{}}, nil
		}
		return nil, fmt.Errorf("reading OCI index: %w", err)
	}
	var idx OCIIndex
	if err := json.Unmarshal(data, &idx); err != nil {
		return nil, fmt.Errorf("parsing OCI index: %w", err)
	}
	if idx.Manifests == nil {
		idx.Manifests = []OCIManifestDescriptor{}
	}
	if idx.SchemaVersion == 0 {
		idx.SchemaVersion = 2
	}
	return &idx, nil
}

// WriteOCIIndex writes an OCI index back to the hauler store directory.
// Returns an error if idx is nil to prevent writing a corrupt "null" index.
func WriteOCIIndex(storeDir string, idx *OCIIndex) error {
	if idx == nil {
		return fmt.Errorf("refusing to write nil OCI index")
	}
	if idx.Manifests == nil {
		idx.Manifests = []OCIManifestDescriptor{}
	}
	path := filepath.Join(storeDir, ociIndexFilename)
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return fmt.Errorf("marshaling OCI index: %w", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0644); err != nil {
		return fmt.Errorf("writing OCI index: %w", err)
	}
	return nil
}

// NormalizeImageRefs updates the OCI index so that image entries stored with
// short names (registry host stripped by hauler) are replaced with the full
// registry-qualified names from the manifest image list.
//
// Context: hauler store sync stores image refs without the registry host prefix,
// e.g. "my-chart:1.0.0" instead of "registry.example.com/my-chart:1.0.0".
// When a Helm chart shares the same name and version (stored as
// "hauler/my-chart:1.0.0"), hauler normalises both to the same key and one
// silently overwrites the other. Restoring the full
// registry host makes the two refs distinct, so both can coexist in the index.
//
// Returns true if any entries were modified.
func NormalizeImageRefs(idx *OCIIndex, imageNames []string) bool {
	// Build a map: short-name → full-registry-name for every image whose
	// full name actually differs from its short name.
	shortToFull := make(map[string]string, len(imageNames))
	for _, img := range imageNames {
		if short := StripRegistryHost(img); short != img {
			shortToFull[short] = img
		}
	}
	if len(shortToFull) == 0 {
		return false
	}

	modified := false
	for i, m := range idx.Manifests {
		if m.Annotations == nil {
			continue
		}
		ref := m.Annotations[OCIRefNameAnnotation]
		if full, ok := shortToFull[ref]; ok {
			idx.Manifests[i].Annotations[OCIRefNameAnnotation] = full
			modified = true
		}
	}
	return modified
}

// RemoveChartRefs removes all entries for the named chart from the OCI index.
// Chart entries use the ref format "hauler/<chartName>:<version>".
//
// The hauler store is intentionally kept between deploys to reuse cached image
// blobs. This causes chart entries to accumulate across versions (e.g. .89,
// .90, .91 all in the same store). Clearing old refs before re-adding the
// current version ensures only one version appears in the saved bundle.
//
// Returns true if any entries were removed.
func RemoveChartRefs(idx *OCIIndex, chartName string) bool {
	prefix := "hauler/" + chartName + ":"
	if idx.Manifests == nil {
		return false
	}
	kept := idx.Manifests[:0]
	removed := false
	for _, m := range idx.Manifests {
		if m.Annotations != nil {
			if strings.HasPrefix(m.Annotations[OCIRefNameAnnotation], prefix) {
				removed = true
				continue
			}
		}
		kept = append(kept, m)
	}
	if removed {
		idx.Manifests = kept
	}
	return removed
}

// StripRegistryHost removes the registry host from a fully-qualified image
// reference, leaving only the repository path and tag/digest.
//
// A registry host is the first path segment when it contains '.' or ':' (port)
// or equals "localhost". Examples:
//
//	"registry.example.com/my-chart:1.0.0"  → "my-chart:1.0.0"
//	"localhost:5000/my-image:tag"              → "my-image:tag"
//	"gcr.io/project/image:tag"                → "project/image:tag"
//	"my-chart:1.0.0"                       → "my-chart:1.0.0" (unchanged)
func StripRegistryHost(img string) string {
	idx := strings.Index(img, "/")
	if idx == -1 {
		return img
	}
	host := img[:idx]
	if strings.ContainsAny(host, ".:") || host == "localhost" {
		return img[idx+1:]
	}
	return img
}
