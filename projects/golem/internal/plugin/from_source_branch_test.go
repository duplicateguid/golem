package plugin

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestInstallFromSource_Branch clones a real repository whose default branch is
// neither main nor master: without --branch the default branch is installed,
// and with it the named one.
func TestInstallFromSource_Branch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git not available: %v", err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		identity := []string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com"}
		if out, err := exec.Command("git", append(identity, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	commit := func(version string) {
		t.Helper()
		writePluginFiles(t, filepath.Join(repo, "projects", "golem-branchy"), "branchy", version, "branchy")
		git("add", ".")
		git("commit", "-m", version)
	}
	git("init", "--initial-branch=trunk")
	commit("1.0.0")
	git("checkout", "-b", "other")
	commit("2.0.0")
	git("checkout", "trunk")

	tests := []struct {
		name, branch, wantVersion string
	}{
		{name: "no branch", wantVersion: "1.0.0"},
		{name: "named branch", branch: "other", wantVersion: "2.0.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manifest, err := Install("branchy", t.TempDir(), InstallOpts{
				FromSource: "file://" + filepath.ToSlash(repo),
				Branch:     tt.branch,
			})
			if err != nil {
				t.Fatalf("Install: %v", err)
			}
			if manifest.Version != tt.wantVersion {
				t.Errorf("installed version = %s, want %s", manifest.Version, tt.wantVersion)
			}
			if manifest.Source.Ref != tt.branch {
				t.Errorf("recorded ref = %q, want %q", manifest.Source.Ref, tt.branch)
			}
		})
	}
}
