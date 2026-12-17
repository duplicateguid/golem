package builder

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestCleanArtifactBinaries_RefusesUnsafeDir covers the second fix site of the unsafe-destination defect.
//
// cleanArtifactBinaries removed artifactDir/<child> rather than artifactDir, so
// its argument was never ".", ".." or $HOME and no clause of the shared guard
// could ever fire — a different escape route from the one in copyBuildArtifacts,
// and the reason a fix to that function alone left "gol build plugin
// --artifact-dir ." destroying repositories.
func TestCleanArtifactBinaries_RefusesUnsafeDir(t *testing.T) {
	tests := []struct {
		name string
		dir  func(t *testing.T, workDir string) string
	}{
		{name: "dot", dir: func(*testing.T, string) string { return "." }},
		{name: "dot with trailing separator", dir: func(*testing.T, string) string { return "./" }},
		{name: "dotdot", dir: func(*testing.T, string) string { return ".." }},
		{name: "working directory named absolutely", dir: func(_ *testing.T, wd string) string { return wd }},
		{name: "repository root", dir: func(t *testing.T, _ string) string { return repositoryRootFixture(t) }},
		{name: "home directory", dir: func(t *testing.T, _ string) string { return fakeHomeDir(t) }},
		{
			name: "symlink to the working directory",
			dir: func(t *testing.T, wd string) string {
				return mustSymlink(t, wd, filepath.Join(t.TempDir(), "cwd-link"))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			workDir := t.TempDir()
			sentinel := filepath.Join(workDir, "important.txt")
			writeFixtureFile(t, sentinel, "irreplaceable")
			t.Chdir(workDir)

			dir := tt.dir(t, workDir)
			assertDisposableTarget(t, dir)

			err := cleanArtifactBinaries(dir)

			if err == nil {
				t.Fatalf("cleanArtifactBinaries(%q) error = nil, want a refusal", tt.name)
			}
			if !errors.Is(err, ErrUnsafeCleanTarget) {
				t.Errorf("cleanArtifactBinaries() error = %v, want it to wrap ErrUnsafeCleanTarget", err)
			}
			if _, statErr := os.Stat(sentinel); statErr != nil {
				t.Fatalf("the working directory's contents were destroyed: %v", statErr)
			}
		})
	}
}

// TestCleanArtifactBinaries_Ownership covers what the function is documented to
// do — remove the raw binaries a preceding "gol build go" left — against what
// it used to do, which was remove every entry except test-results.
func TestCleanArtifactBinaries_Ownership(t *testing.T) {
	tests := []struct {
		name        string
		existing    []string
		recorded    []string
		wantRemoved []string
		wantKept    []string
	}{
		{
			name:        "recorded binaries are removed",
			existing:    []string{"golem-plugin-demo", "golem-plugin-demo.exe"},
			recorded:    []string{"golem-plugin-demo", "golem-plugin-demo.exe"},
			wantRemoved: []string{"golem-plugin-demo", "golem-plugin-demo.exe"},
		},
		{
			name:     "test-results is preserved even when recorded",
			existing: []string{"golem-plugin-demo", dirTestResults},
			recorded: []string{"golem-plugin-demo", dirTestResults},
			wantKept: []string{dirTestResults},
		},
		{
			name:     "unrecorded user content is preserved",
			existing: []string{"important.txt", "golem-plugin-demo"},
			recorded: []string{"golem-plugin-demo"},
			wantKept: []string{"important.txt"},
		},
		{
			name:     "nothing recorded means nothing removed",
			existing: []string{"important.txt", "notes"},
			wantKept: []string{"important.txt", "notes"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range tt.existing {
				writeFixtureFile(t, filepath.Join(dir, name, "content"), "x")
			}
			if tt.recorded != nil {
				if err := writeArtifactManifest(dir, tt.recorded); err != nil {
					t.Fatalf("setup: %v", err)
				}
			}

			if err := cleanArtifactBinaries(dir); err != nil {
				t.Fatalf("cleanArtifactBinaries() error = %v", err)
			}

			for _, name := range tt.wantRemoved {
				if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
					t.Errorf("%s survived, want it removed", name)
				}
			}
			for _, name := range tt.wantKept {
				if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
					t.Errorf("%s was removed, want it preserved: %v", name, err)
				}
			}
		})
	}
}

func TestCleanArtifactBinaries_AbsentDir(t *testing.T) {
	if err := cleanArtifactBinaries(filepath.Join(t.TempDir(), "absent")); err != nil {
		t.Errorf("cleanArtifactBinaries() error = %v, want nil for an absent directory", err)
	}
}

// TestCleanArtifactBinaries_HomeDirectoryContentsSurvive pins the blast radius
// this function actually had.
//
// Because it removes artifactDir/<child> rather than artifactDir, the $HOME
// clause of the shared guard — the one clause still alive at the other fix site
// — could not fire either. "gol build plugin --artifact-dir $HOME" therefore
// deleted the home directory's contents entry by entry, with the error
// discarded. This was demonstrated involuntarily against unfixed code; the
// fixture is disposable so it can never be demonstrated again.
func TestCleanArtifactBinaries_HomeDirectoryContentsSurvive(t *testing.T) {
	home := fakeHomeDir(t)
	assertDisposableTarget(t, home)

	sentinels := []string{".bashrc", ".bash_history", "Documents", "source"}
	for _, name := range sentinels {
		writeFixtureFile(t, filepath.Join(home, name, "content"), "irreplaceable")
	}
	// Even a manifest cannot make the home directory removable.
	if err := writeArtifactManifest(home, sentinels); err != nil {
		t.Fatalf("setup: %v", err)
	}

	err := cleanArtifactBinaries(home)

	if err == nil {
		t.Fatal("cleanArtifactBinaries($HOME) error = nil, want a refusal")
	}
	if !errors.Is(err, ErrUnsafeCleanTarget) {
		t.Errorf("cleanArtifactBinaries() error = %v, want it to wrap ErrUnsafeCleanTarget", err)
	}
	for _, name := range sentinels {
		if _, statErr := os.Stat(filepath.Join(home, name)); statErr != nil {
			t.Errorf("the home directory entry %q was removed: %v", name, statErr)
		}
	}
}

// TestBuildPlugin_RefusesUnsafeArtifactDir checks the refusal happens up front,
// before the plugin build task runs and before anything is removed.
func TestBuildPlugin_RefusesUnsafeArtifactDir(t *testing.T) {
	for _, dir := range []string{".", "..", "./"} {
		t.Run(dir, func(t *testing.T) {
			workDir := t.TempDir()
			sentinel := filepath.Join(workDir, "important.txt")
			writeFixtureFile(t, sentinel, "irreplaceable")
			t.Chdir(workDir)

			buildRan := false
			stubRunPluginBuildTask(t, func(string, bool) error {
				buildRan = true
				return nil
			})

			err := BuildPlugin(PluginBuildOptions{
				ProjectDir:  workDir,
				PluginName:  "demo",
				ArtifactDir: dir,
			})
			if err == nil {
				t.Fatalf("BuildPlugin(--artifact-dir %q) error = nil, want a refusal", dir)
			}
			// The error must be the artifact-directory refusal. Without this
			// the case passes for the wrong reason: BuildPlugin also fails on
			// the missing version.yaml, which says nothing about the flag.
			if !errors.Is(err, ErrUnsafeCleanTarget) {
				t.Errorf("BuildPlugin() error = %v, want it to wrap ErrUnsafeCleanTarget", err)
			}
			if buildRan {
				t.Error("the plugin build task ran despite an unusable artifact directory")
			}
			if _, statErr := os.Stat(sentinel); statErr != nil {
				t.Fatalf("the working directory's contents were destroyed: %v", statErr)
			}
		})
	}
}

// TestRecordPluginArtifacts records the tar.gz and, when present, test-results.
func TestRecordPluginArtifacts(t *testing.T) {
	tests := []struct {
		name           string
		withTestResult bool
		want           int
	}{
		{name: "tar only", want: 1},
		{name: "tar and test-results", withTestResult: true, want: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.withTestResult {
				if err := os.MkdirAll(filepath.Join(dir, dirTestResults), 0755); err != nil {
					t.Fatalf("setup: %v", err)
				}
			}

			if err := recordPluginArtifacts(dir, []string{"golem-plugin-demo.tar.gz"}); err != nil {
				t.Fatalf("recordPluginArtifacts() error = %v", err)
			}

			if got := readArtifactManifest(dir); len(got) != tt.want {
				t.Errorf("manifest = %v, want %d entries", got, tt.want)
			}
		})
	}
}
