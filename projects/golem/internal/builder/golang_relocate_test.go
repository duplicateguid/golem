package builder

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// TestRelocateArtifacts_RefusesDestinationInsideSource covers a destination inside the source.
//
// With --artifact-dir ./myapp/artifacts/out the source is myapp/artifacts and
// the destination is one of its own entries. os.Rename then fails EINVAL, which
// the old code treated as the cross-filesystem case and answered with a
// recursive copy, so the source grew as it was read: several hundred levels and
// 3.5 GB before the kernel's path limit stopped it.
func TestRelocateArtifacts_RefusesDestinationInsideSource(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := filepath.Join(srcDir, "out")
	if err := os.MkdirAll(dstDir, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	writeFixtureFile(t, filepath.Join(srcDir, "app"), "binary")

	err := relocateArtifacts(srcDir, dstDir)

	if err == nil {
		t.Fatal("relocateArtifacts() error = nil, want a refusal")
	}
	if !strings.Contains(err.Error(), "destination is inside the source") {
		t.Errorf("relocateArtifacts() error = %v, want it to name the containment", err)
	}
	// The runaway is the real defect: an error alone is not enough, because
	// the old code also ended in an error — "file name too long", after
	// writing the tree below.
	if _, statErr := os.Stat(filepath.Join(dstDir, "out", "out")); statErr == nil {
		t.Error("relocateArtifacts() copied the source into its own subtree")
	}
}

// TestRelocateArtifacts_Containment walks the containment neighbourhood: the
// source and destination can be equal, nested either way, siblings, or reached
// through a symlink.
func TestRelocateArtifacts_Containment(t *testing.T) {
	tests := []struct {
		name    string
		dirs    func(t *testing.T) (src, dst string)
		wantErr bool
	}{
		{
			name: "destination inside source",
			dirs: func(t *testing.T) (string, string) {
				src := t.TempDir()
				dst := filepath.Join(src, "out")
				if err := os.MkdirAll(dst, 0755); err != nil {
					t.Fatalf("setup: %v", err)
				}
				return src, dst
			},
			wantErr: true,
		},
		{
			name: "destination deeply inside source",
			dirs: func(t *testing.T) (string, string) {
				src := t.TempDir()
				return src, filepath.Join(src, "a", "b", "c")
			},
			wantErr: true,
		},
		{
			name: "destination reached by a symlink into the source",
			dirs: func(t *testing.T) (string, string) {
				src := t.TempDir()
				inner := filepath.Join(src, "out")
				if err := os.MkdirAll(inner, 0755); err != nil {
					t.Fatalf("setup: %v", err)
				}
				return src, mustSymlink(t, inner, filepath.Join(t.TempDir(), "link"))
			},
			wantErr: true,
		},
		{
			name: "destination equal to source is a no-op",
			dirs: func(t *testing.T) (string, string) {
				src := t.TempDir()
				return src, src
			},
			wantErr: false,
		},
		{
			name: "source inside destination is allowed",
			dirs: func(t *testing.T) (string, string) {
				dst := t.TempDir()
				src := filepath.Join(dst, "artifacts")
				if err := os.MkdirAll(src, 0755); err != nil {
					t.Fatalf("setup: %v", err)
				}
				return src, dst
			},
			wantErr: false,
		},
		{
			name: "siblings are allowed",
			dirs: func(t *testing.T) (string, string) {
				base := t.TempDir()
				src := filepath.Join(base, "build")
				dst := filepath.Join(base, "out")
				for _, dir := range []string{src, dst} {
					if err := os.MkdirAll(dir, 0755); err != nil {
						t.Fatalf("setup: %v", err)
					}
				}
				return src, dst
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src, dst := tt.dirs(t)
			writeFixtureFile(t, filepath.Join(src, "app"), "binary")

			err := relocateArtifacts(src, dst)

			if tt.wantErr {
				if err == nil {
					t.Fatal("relocateArtifacts() error = nil, want a containment refusal")
				}
				if !errors.Is(err, errDestinationInsideSource) {
					t.Errorf("relocateArtifacts() error = %v, want errDestinationInsideSource", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("relocateArtifacts() error = %v, want nil", err)
			}
		})
	}
}

// TestRelocateArtifacts_RemovesOwnedStaleOutput covers stale output: a Windows
// binary from a previous build survived a Linux-only rebuild, so one artifact
// directory held binaries compiled from two different source revisions.
func TestRelocateArtifacts_RemovesOwnedStaleOutput(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "out")
	if err := os.MkdirAll(dst, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}

	first := t.TempDir()
	writeFixtureFile(t, filepath.Join(first, "myapp"), "VERSION-ONE")
	writeFixtureFile(t, filepath.Join(first, "myapp.exe"), "VERSION-ONE")
	if err := relocateArtifacts(first, dst); err != nil {
		t.Fatalf("first relocateArtifacts() error = %v", err)
	}

	second := t.TempDir()
	writeFixtureFile(t, filepath.Join(second, "myapp"), "VERSION-TWO")
	if err := relocateArtifacts(second, dst); err != nil {
		t.Fatalf("second relocateArtifacts() error = %v", err)
	}

	if _, err := os.Stat(filepath.Join(dst, "myapp.exe")); !os.IsNotExist(err) {
		t.Error("myapp.exe from the previous build survived a build that never produced it")
	}
	data, err := os.ReadFile(filepath.Join(dst, "myapp"))
	if err != nil {
		t.Fatalf("current output missing: %v", err)
	}
	if string(data) != "VERSION-TWO" {
		t.Errorf("myapp content = %q, want VERSION-TWO", string(data))
	}
}

// TestRelocateArtifacts_StaleNeighbourhood covers the shapes the stale-artifact
// defect takes: a dropped platform, a renamed binary, and test-results, which
// the plugin path deliberately preserves.
func TestRelocateArtifacts_StaleNeighbourhood(t *testing.T) {
	tests := []struct {
		name        string
		first       []string
		second      []string
		wantRemoved []string
		wantPresent []string
	}{
		{
			name:        "a dropped platform leaves no binary behind",
			first:       []string{"myapp", "myapp.exe"},
			second:      []string{"myapp"},
			wantRemoved: []string{"myapp.exe"},
			wantPresent: []string{"myapp"},
		},
		{
			name:        "a renamed binary leaves no orphan",
			first:       []string{"foo"},
			second:      []string{"bar"},
			wantRemoved: []string{"foo"},
			wantPresent: []string{"bar"},
		},
		{
			name:        "test-results is refreshed, not orphaned",
			first:       []string{"myapp", filepath.Join(dirTestResults, "coverage.out")},
			second:      []string{"myapp", filepath.Join(dirTestResults, "coverage.out")},
			wantPresent: []string{"myapp", filepath.Join(dirTestResults, "coverage.out")},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "out")
			if err := os.MkdirAll(dst, 0755); err != nil {
				t.Fatalf("setup: %v", err)
			}

			for _, build := range [][]string{tt.first, tt.second} {
				src := t.TempDir()
				for _, name := range build {
					writeFixtureFile(t, filepath.Join(src, name), "content")
				}
				if err := relocateArtifacts(src, dst); err != nil {
					t.Fatalf("relocateArtifacts() error = %v", err)
				}
			}

			for _, name := range tt.wantRemoved {
				if _, err := os.Stat(filepath.Join(dst, name)); !os.IsNotExist(err) {
					t.Errorf("%s survived, want it removed", name)
				}
			}
			for _, name := range tt.wantPresent {
				if _, err := os.Stat(filepath.Join(dst, name)); err != nil {
					t.Errorf("%s is missing: %v", name, err)
				}
			}
		})
	}
}

// TestRelocateArtifacts_PreservesUnownedContent keeps the stale-output fix from
// wiping unowned files: the destination is a user-named directory and golem must not
// remove what it did not produce.
func TestRelocateArtifacts_PreservesUnownedContent(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "out")
	writeFixtureFile(t, filepath.Join(dst, "important.txt"), "irreplaceable")

	src := t.TempDir()
	writeFixtureFile(t, filepath.Join(src, "myapp"), "binary")

	if err := relocateArtifacts(src, dst); err != nil {
		t.Fatalf("relocateArtifacts() error = %v", err)
	}

	if _, err := os.Stat(filepath.Join(dst, "important.txt")); err != nil {
		t.Errorf("unowned content was destroyed: %v", err)
	}
}

// TestIsCrossDeviceError pins the distinction the copy fallback depends on.
// Treating every rename failure as cross-device is what turned an EINVAL
// into an unbounded recursive copy.
func TestIsCrossDeviceError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "cross-device link", err: syscall.EXDEV, want: true},
		{
			name: "cross-device link wrapped by os.Rename",
			err:  &os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.EXDEV},
			want: true,
		},
		{
			name: "destination inside source",
			err:  &os.LinkError{Op: "rename", Old: "a", New: "a/b", Err: syscall.EINVAL},
			want: false,
		},
		{
			name: "permission denied",
			err:  &os.LinkError{Op: "rename", Old: "a", New: "b", Err: syscall.EACCES},
			want: false,
		},
		{name: "not exist", err: os.ErrNotExist, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isCrossDeviceError(tt.err); got != tt.want {
				t.Errorf("isCrossDeviceError(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

// TestCopyPath_RefusesDestinationInsideSource covers the second half of the containment defect:
// copyPath had no containment check, so once the fallback was entered nothing
// stopped the descent.
func TestCopyPath_RefusesDestinationInsideSource(t *testing.T) {
	src := t.TempDir()
	writeFixtureFile(t, filepath.Join(src, "app"), "binary")
	dst := filepath.Join(src, "out")

	err := copyPath(src, dst)

	if err == nil {
		t.Fatal("copyPath() error = nil, want a refusal")
	}
	if !errors.Is(err, errDestinationInsideSource) {
		t.Errorf("copyPath() error = %v, want errDestinationInsideSource", err)
	}
	if _, statErr := os.Stat(filepath.Join(dst, "out")); statErr == nil {
		t.Error("copyPath() descended into its own destination")
	}
}

// TestRelocateToFinalDir_RefusesArtifactDirInsideBuildDir checks the refusal
// happens before the destination is created, so a failed build does not leave
// the directory it refused to fill.
func TestRelocateToFinalDir_RefusesArtifactDirInsideBuildDir(t *testing.T) {
	buildDir := t.TempDir()
	artifactDir := filepath.Join(buildDir, "out")

	err := relocateToFinalDir(buildDir, artifactDir, false)

	if err == nil {
		t.Fatal("relocateToFinalDir() error = nil, want a refusal")
	}
	if !strings.Contains(err.Error(), "destination is inside the source") {
		t.Errorf("relocateToFinalDir() error = %v, want it to name the containment", err)
	}
	if _, statErr := os.Stat(artifactDir); statErr == nil {
		t.Error("relocateToFinalDir() created the destination it refused to use")
	}
}
