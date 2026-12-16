package builder

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// blockedPath returns a path nested under a regular file, so directory and
// file operations against it fail for root and non-root users alike.
func blockedPath(t *testing.T, leaf string) string {
	t.Helper()
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("not a dir"), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}
	return filepath.Join(blocker, leaf)
}

func TestIsWithinRoot(t *testing.T) {
	sep := string(os.PathSeparator)

	tests := []struct {
		name   string
		root   string
		target string
		want   bool
	}{
		{"target is the root itself", "/repo", "/repo", true},
		{"direct child", "/repo", "/repo/pkg", true},
		{"nested child", "/repo", "/repo/a/b/c", true},
		{"parent directory", "/repo", "/", false},
		{"sibling directory", "/repo", "/other", false},
		{"escapes one level", "/repo/pkg", "/repo" + sep + "elsewhere", false},
		{"prefix collision is not containment", "/repo", "/repository", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isWithinRoot(tt.root, tt.target); got != tt.want {
				t.Errorf("isWithinRoot(%q, %q) = %v, want %v", tt.root, tt.target, got, tt.want)
			}
		})
	}
}

func TestResolvedExistingPath(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.MkdirAll(real, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	link := filepath.Join(dir, "link")
	haveSymlink := os.Symlink(real, link) == nil

	tests := []struct {
		name    string
		path    string
		skip    bool
		wantOK  bool
		wantSuf string
	}{
		{name: "existing directory", path: real, wantOK: true, wantSuf: "real"},
		{name: "symlink resolves to target", path: link, skip: !haveSymlink, wantOK: true, wantSuf: "real"},
		{name: "missing path", path: filepath.Join(dir, "absent"), wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.skip {
				t.Skip("symlinks unavailable on this filesystem")
			}

			got, ok := resolvedExistingPath(tt.path, "../rel")
			if ok != tt.wantOK {
				t.Fatalf("resolvedExistingPath() ok = %v, want %v", ok, tt.wantOK)
			}
			if tt.wantOK && !strings.HasSuffix(got, tt.wantSuf) {
				t.Errorf("resolvedExistingPath() = %q, want it to end with %q", got, tt.wantSuf)
			}
		})
	}
}

func TestGitRepoRootForDir(t *testing.T) {
	t.Run("resolves the root of a git repository", func(t *testing.T) {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skipf("git unavailable: %v", err)
		}
		dir := t.TempDir()
		sub := filepath.Join(dir, "nested", "pkg")
		if err := os.MkdirAll(sub, 0755); err != nil {
			t.Fatalf("setup: %v", err)
		}
		cmd := exec.Command("git", "init", dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git init failed: %v\n%s", err, out)
		}

		root, ok := gitRepoRootForDir(sub)
		if !ok {
			t.Fatal("gitRepoRootForDir() ok = false, want true inside a git repository")
		}
		resolvedDir, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatalf("resolving temp dir: %v", err)
		}
		if root != filepath.Clean(resolvedDir) {
			t.Errorf("gitRepoRootForDir() = %q, want %q", root, filepath.Clean(resolvedDir))
		}
	})

	t.Run("reports failure outside a git repository", func(t *testing.T) {
		// PATH is emptied so git cannot be found, which is the same
		// outcome the caller must handle as "not a repository".
		t.Setenv("PATH", t.TempDir())

		if root, ok := gitRepoRootForDir(t.TempDir()); ok {
			t.Errorf("gitRepoRootForDir() = (%q, true), want ok = false", root)
		}
	})
}

// relTo computes a relative path from base to target for table construction.

func TestGoCacheMountArgs_SkipsUncreatableDirs(t *testing.T) {
	tests := []struct {
		name string
		opts GoBuildOptions
	}{
		{"build cache dir cannot be created", GoBuildOptions{GoCacheDir: blockedPath(t, "gocache")}},
		{"module cache dir cannot be created", GoBuildOptions{GoModCacheDir: blockedPath(t, "gomodcache")}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if args := goCacheMountArgs(tt.opts); args != nil {
				t.Errorf("goCacheMountArgs() = %v, want nil when the cache dir cannot be created", args)
			}
		})
	}
}

func TestRelocateToFinalDir_ArtifactDirFailure(t *testing.T) {
	err := relocateToFinalDir(t.TempDir(), blockedPath(t, "artifacts"), false)
	if err == nil {
		t.Fatal("relocateToFinalDir() error = nil, want an artifact-dir failure")
	}
	if !strings.Contains(err.Error(), "creating artifact directory") {
		t.Errorf("relocateToFinalDir() error = %v, want it to mention creating artifact directory", err)
	}
}

func TestRelocateArtifacts_MissingSourceDir(t *testing.T) {
	err := relocateArtifacts(filepath.Join(t.TempDir(), "absent"), t.TempDir())
	if err == nil {
		t.Fatal("relocateArtifacts() error = nil, want a read failure")
	}
	if !strings.Contains(err.Error(), "reading source directory") {
		t.Errorf("relocateArtifacts() error = %v, want it to mention reading source directory", err)
	}
}
