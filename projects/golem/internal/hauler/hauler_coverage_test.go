package hauler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------- Runner: --ignore-errors placement ----------

// TestRunner_IgnoreErrorsIsAGlobalFlag asserts that --ignore-errors is passed
// as a global flag, i.e. *before* the sub-command.
//
// Position matters: `hauler --ignore-errors store add image ...` is accepted,
// whereas `hauler store add image ... --ignore-errors` is not a global flag
// and hauler would reject or ignore it. A test that only checked the flag was
// present somewhere in argv would pass for both.
func TestRunner_IgnoreErrorsIsAGlobalFlag(t *testing.T) {
	storeDir := t.TempDir()

	tests := []struct {
		name   string
		invoke func(r *Runner) error
	}{
		{
			name:   "AddImage",
			invoke: func(r *Runner) error { return r.AddImage("registry.example.com/app:1.0.0") },
		},
		{
			name:   "AddChart",
			invoke: func(r *Runner) error { return r.AddChart("app", "https://charts.example.com", "1.0.0") },
		},
		{
			name:   "AddFile",
			invoke: func(r *Runner) error { return r.AddFile("/tmp/some-file") },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewRunner(storeDir)
			r.IgnoreErrors = true
			capture := stubRunner(r, nil)

			if err := tt.invoke(r); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if capture.cmd == nil {
				t.Fatal("no command captured")
			}

			args := capture.cmd.Args
			if len(args) < 3 {
				t.Fatalf("unexpected argv: %v", args)
			}
			// args[0] is the binary itself.
			if args[1] != "--ignore-errors" {
				t.Errorf("--ignore-errors must be the first argument (a global flag), got argv %v", args)
			}
			if args[2] != subcmdStore {
				t.Errorf("the sub-command must follow the global flag, got argv %v", args)
			}
		})
	}
}

// TestRunner_IgnoreErrorsDisabledByDefault asserts a Runner does not silently
// downgrade hauler failures to warnings unless asked to.
func TestRunner_IgnoreErrorsDisabledByDefault(t *testing.T) {
	r := NewRunner(t.TempDir())
	capture := stubRunner(r, nil)

	if err := r.AddImage("registry.example.com/app:1.0.0"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if capture.cmd.Args[1] != subcmdStore {
		t.Errorf("expected the sub-command first when IgnoreErrors is unset, got argv %v", capture.cmd.Args)
	}
}

// ---------- OCI index: nil annotations ----------

// TestNormalizeImageRefs_NilAnnotations asserts that manifests carrying no
// annotations are skipped without aborting the rest of the index.
//
// hauler writes layers that have no annotations, so such entries appear in
// real indexes interleaved with image entries. The load-bearing property is
// that they are *skipped*, not that they terminate the scan: turning the
// guard's continue into a break leaves later image refs un-normalised, which
// is the exact overwrite bug this function exists to
// prevent.
//
// Note: the nil check itself is defensive only. Reading a missing key from a
// nil map yields "", which is never a key in the short-name map, so deleting
// the guard entirely changes no observable behaviour.
func TestNormalizeImageRefs_NilAnnotations(t *testing.T) {
	const full = "registry.example.com/my-chart:1.0.0"

	tests := []struct {
		name         string
		manifests    []OCIManifestDescriptor
		wantModified bool
		wantRef      string
	}{
		{
			name: "nil annotations are skipped",
			manifests: []OCIManifestDescriptor{
				{Digest: "sha256:aaa", Annotations: nil},
			},
			wantModified: false,
		},
		{
			name: "nil annotations do not stop later entries",
			manifests: []OCIManifestDescriptor{
				{Digest: "sha256:aaa", Annotations: nil},
				{Digest: "sha256:bbb", Annotations: map[string]string{
					OCIRefNameAnnotation: "my-chart:1.0.0",
				}},
			},
			wantModified: true,
			wantRef:      full,
		},
		{
			name: "empty annotation map is harmless",
			manifests: []OCIManifestDescriptor{
				{Digest: "sha256:ccc", Annotations: map[string]string{}},
			},
			wantModified: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idx := &OCIIndex{SchemaVersion: 2, Manifests: tt.manifests}

			modified := NormalizeImageRefs(idx, []string{full})
			if modified != tt.wantModified {
				t.Errorf("NormalizeImageRefs() = %v, want %v", modified, tt.wantModified)
			}
			if tt.wantRef == "" {
				return
			}

			last := idx.Manifests[len(idx.Manifests)-1]
			if got := last.Annotations[OCIRefNameAnnotation]; got != tt.wantRef {
				t.Errorf("annotation = %q, want %q", got, tt.wantRef)
			}
		})
	}
}

// ---------- OCI index: read and write failures ----------

// indexAsDirectory replaces index.json with a directory, so reads and writes
// of it fail with EISDIR without needing permission games or a root check.
func indexAsDirectory(t *testing.T) string {
	t.Helper()
	storeDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(storeDir, ociIndexFilename), 0755); err != nil {
		t.Fatal(err)
	}
	return storeDir
}

// TestReadOCIIndex_UnreadableIndexIsReported asserts an unreadable index is
// reported rather than being mistaken for a missing one.
//
// ReadOCIIndex deliberately treats "not exist" as an empty index. If it
// treated every read failure that way, a corrupt or inaccessible store would
// silently produce an empty index and the subsequent write would erase the
// real one.
func TestReadOCIIndex_UnreadableIndexIsReported(t *testing.T) {
	idx, err := ReadOCIIndex(indexAsDirectory(t))
	if err == nil {
		t.Fatal("expected an unreadable index to be reported, not treated as empty")
	}
	if idx != nil {
		t.Errorf("no index must be returned alongside an error, got %+v", idx)
	}
	if !strings.Contains(err.Error(), "reading OCI index") {
		t.Errorf("unexpected error text: %v", err)
	}
}

// TestWriteOCIIndex_UnwritableIndexIsReported asserts a failed write is
// reported, so a caller cannot believe the bundle index was persisted.
func TestWriteOCIIndex_UnwritableIndexIsReported(t *testing.T) {
	idx := &OCIIndex{SchemaVersion: 2, Manifests: []OCIManifestDescriptor{
		{MediaType: "application/vnd.oci.image.manifest.v1+json", Digest: "sha256:aaa", Size: 1},
	}}

	err := WriteOCIIndex(indexAsDirectory(t), idx)
	if err == nil {
		t.Fatal("expected a failed index write to be reported")
	}
	if !strings.Contains(err.Error(), "writing OCI index") {
		t.Errorf("unexpected error text: %v", err)
	}
}
