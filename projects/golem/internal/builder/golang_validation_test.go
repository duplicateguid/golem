package builder

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalReplacePath(t *testing.T) {
	tests := []struct {
		name string
		line string
		want string
	}{
		{"no replace arrow", "require example.com/x v1.0.0", ""},
		{"arrow with no target", "replace example.com/x =>", ""},
		{"module version replacement is ignored", "replace example.com/x => example.com/y v1.2.3", ""},
		{"absolute path is ignored", "replace example.com/x => /opt/y", ""},
		{"relative sibling is returned", "replace example.com/x => ../y", "../y"},
		{"dot-relative path is returned", "replace example.com/x => ./y", "./y"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := localReplacePath(tt.line); got != tt.want {
				t.Errorf("localReplacePath(%q) = %q, want %q", tt.line, got, tt.want)
			}
		})
	}
}

func TestParseLocalReplaceTargets_ScannerError(t *testing.T) {
	goMod := filepath.Join(t.TempDir(), goModFilename)
	oversized := append([]byte(strings.Repeat("a", bufio.MaxScanTokenSize+1)), '\n')
	if err := os.WriteFile(goMod, oversized, 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}

	if _, err := parseLocalReplaceTargets(goMod); err == nil {
		t.Fatal("parseLocalReplaceTargets() error = nil, want a scanner failure")
	}
}

func TestLocalReplaceMountArgs_ToleratesUnreadableGoMod(t *testing.T) {
	dir := t.TempDir()
	defer stubGuard(&repoRootForDirFn, func(string) (string, bool) { return dir, true })()

	// go.mod is absent, so parsing fails and mounts are skipped with a warning.
	if args := localReplaceMountArgs(dir); args != nil {
		t.Errorf("localReplaceMountArgs() = %v, want nil when go.mod cannot be read", args)
	}
}

func TestBuildGoProject_RejectsInvalidOptions(t *testing.T) {
	// goModProject returns a directory that already satisfies the go.mod
	// precondition, so only the option under test can fail.
	goModProject := func(t *testing.T) string {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, goModFilename), []byte("module example.com/app\n"), 0644); err != nil {
			t.Fatalf("setup: %v", err)
		}
		return dir
	}

	tests := []struct {
		name    string
		mutate  func(opts *GoBuildOptions)
		wantErr string
	}{
		{
			name:    "invalid pull policy",
			mutate:  func(o *GoBuildOptions) { o.PullPolicy = "sometimes" },
			wantErr: "pull policy",
		},
		{
			name:    "invalid environment variable",
			mutate:  func(o *GoBuildOptions) { o.ExtraEnv = []string{"1INVALID-KEY=value"} },
			wantErr: "invalid environment variable",
		},
		{
			name:    "unparseable platform list",
			mutate:  func(o *GoBuildOptions) { o.Platforms = []string{"not-a-platform"} },
			wantErr: "platform",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake, restore := installFakeRunner(nil)
			defer restore()

			opts := GoBuildOptions{
				ProjectDir:  goModProject(t),
				BinaryName:  "app",
				ArtifactDir: t.TempDir(),
			}
			tt.mutate(&opts)

			err := BuildGoProject(opts)
			if err == nil {
				t.Fatalf("BuildGoProject() error = nil, want %q", tt.wantErr)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tt.wantErr)) {
				t.Errorf("BuildGoProject() error = %v, want it to contain %q", err, tt.wantErr)
			}
			if len(fake.Commands) != 0 {
				t.Errorf("recorded commands %v, want validation to fail before running anything", fake.Commands)
			}
		})
	}
}

func TestBuildGoLibraryCI_TestResultsDirFailure(t *testing.T) {
	// A regular file at <projectDir>/artifacts makes the nested
	// test-results MkdirAll fail for root and non-root users alike.
	projectDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projectDir, "artifacts"), []byte("not a dir"), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, goModFilename), []byte("module example.com/lib\n"), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}

	fake, restore := installFakeRunner(nil)
	defer restore()

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:  projectDir,
		BinaryName:  "lib",
		ArtifactDir: t.TempDir(),
		ProjectType: ProjectTypeLibrary,
		IsCI:        true,
	})
	if err == nil {
		t.Fatal("BuildGoProject() error = nil, want a test-results creation failure")
	}
	if !strings.Contains(err.Error(), "test-results") {
		t.Errorf("BuildGoProject() error = %v, want it to mention test-results", err)
	}
	if len(fake.Commands) != 0 {
		t.Errorf("recorded commands %v, want the failure before docker ran", fake.Commands)
	}
}

func TestRelocateArtifacts_CopyFallbackFailure(t *testing.T) {
	srcDir := t.TempDir()
	sub := filepath.Join(srcDir, "sub")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sub, "f.txt"), []byte("x"), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}

	// A path nested under a regular file cannot be renamed to or copied into.
	dstDir := blockedPath(t, "dst")

	err := relocateArtifacts(srcDir, dstDir)
	if err == nil {
		t.Fatal("relocateArtifacts() error = nil, want the copy fallback to fail")
	}
	if !strings.Contains(err.Error(), "moving") {
		t.Errorf("relocateArtifacts() error = %v, want it to mention moving the entry", err)
	}
}

func TestCopyPath_DestinationFileUnwritable(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src.txt")
	if err := os.WriteFile(src, []byte("x"), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}

	if err := copyPath(src, blockedPath(t, "dst.txt")); err == nil {
		t.Error("copyPath() error = nil, want a destination open failure")
	}
}
