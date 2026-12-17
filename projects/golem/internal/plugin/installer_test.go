package plugin

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// stubRunGit replaces runGitFn for the duration of the test.
func stubRunGit(t *testing.T, fn func(...string) (string, error)) {
	t.Helper()
	orig := runGitFn
	runGitFn = fn
	t.Cleanup(func() { runGitFn = orig })
}

// stubRunShell replaces runShellFn for the duration of the test.
func stubRunShell(t *testing.T, fn func(string, string) error) {
	t.Helper()
	orig := runShellFn
	runShellFn = fn
	t.Cleanup(func() { runShellFn = orig })
}

// stubRunCommand replaces runCommandFn for the duration of the test.
func stubRunCommand(t *testing.T, fn func(string, ...string) ([]byte, error)) {
	t.Helper()
	orig := runCommandFn
	runCommandFn = fn
	t.Cleanup(func() { runCommandFn = orig })
}

// stubDownloadFile replaces the downloadAsset var for the duration of the
// test with fn, which is handed the asset's URL.
func stubDownloadFile(t *testing.T, fn func(url, destPath string) error) {
	t.Helper()
	orig := downloadAsset
	downloadAsset = func(asset releaseAsset, destPath string) error { return fn(asset.URL, destPath) }
	t.Cleanup(func() { downloadAsset = orig })
}

// copyFileDownloader returns a stubDownloadFile function that copies srcPath to the
// requested destination, simulating a successful download.
func copyFileDownloader(srcPath string) func(string, string) error {
	return func(_ /*url*/, destPath string) error {
		data, err := os.ReadFile(srcPath)
		if err != nil {
			return err
		}
		return os.WriteFile(destPath, data, 0644)
	}
}

// stubRunCommandFail stubs runCommandFn to always return an error.
// This ensures fetchReleaseAsset fails and Install falls back to git clone.
func stubRunCommandFail(t *testing.T) {
	t.Helper()
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return nil, fmt.Errorf("command not available in test")
	})
}

// validManifestYAML returns a minimal valid plugin.yaml content.
func validManifestYAML(name, version, command string) string {
	return fmt.Sprintf(`apiVersion: golem.udit.ca/v2
golemMajor: 1
name: %s
version: %s
shortDescription: A test plugin
command: %s
examples:
  - "gol %s"
`, name, version, command, name)
}

// gitSourceYAML is the install record golem wrote into a clone's plugin.yaml,
// which a pull leaves in place.
func gitSourceYAML(name string) string {
	return "source:\n  type: git\n  url: https://github.com/myorg/" + name + ".git\n"
}

// writePluginFiles creates a plugin.yaml and a dummy executable in dir.
func writePluginFiles(t *testing.T, dir, name, version, command string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("creating plugin dir: %v", err)
	}
	content := validManifestYAML(name, version, command)
	if err := os.WriteFile(filepath.Join(dir, ManifestFileName), []byte(content), 0644); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, command), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatalf("writing command: %v", err)
	}
}

func TestParseSource(t *testing.T) {
	tests := []struct {
		name    string
		source  string
		wantURL string
		wantRef string
		wantErr bool
	}{
		{
			name:    "github_shorthand",
			source:  "myorg/golem-scan",
			wantURL: "https://github.com/myorg/golem-scan.git",
			wantRef: "",
		},
		{
			name:    "github_shorthand_with_ref",
			source:  "myorg/golem-scan@v1.2.0",
			wantURL: "https://github.com/myorg/golem-scan.git",
			wantRef: "v1.2.0",
		},
		{
			name:    "https_url",
			source:  "https://github.com/myorg/repo.git",
			wantURL: "https://github.com/myorg/repo.git",
			wantRef: "",
		},
		{
			name:    "https_url_with_ref",
			source:  "https://github.com/myorg/repo.git@v1.0",
			wantURL: "https://github.com/myorg/repo.git",
			wantRef: "v1.0",
		},
		{
			name:    "ssh_url",
			source:  "git@github.com:myorg/repo.git",
			wantURL: "git@github.com:myorg/repo.git",
			wantRef: "",
		},
		{
			name:    "ssh_url_with_ref",
			source:  "git@github.com:myorg/repo.git@v2.0",
			wantURL: "git@github.com:myorg/repo.git",
			wantRef: "v2.0",
		},
		{
			name:    "empty_source",
			source:  "",
			wantErr: true,
		},
		{
			name:    "single_segment",
			source:  "invalid",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			url, ref, err := parseSource(tc.source)

			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if url != tc.wantURL {
				t.Errorf("url = %q, want %q", url, tc.wantURL)
			}
			if ref != tc.wantRef {
				t.Errorf("ref = %q, want %q", ref, tc.wantRef)
			}
		})
	}
}

func TestInstall(t *testing.T) {
	t.Run("successful_install", func(t *testing.T) {
		pluginDir := t.TempDir()
		hookCalled := false

		stubRunCommandFail(t)
		stubRunGit(t, func(args ...string) (string, error) {
			if args[0] == "clone" {
				dest := args[len(args)-1]
				writePluginFiles(t, dest, "test-plugin", "1.0.0", "test-plugin")
				return "", nil
			}
			return "", fmt.Errorf("unexpected git command: %v", args)
		})
		stubRunShell(t, func(dir, cmd string) error {
			hookCalled = true
			return nil
		})

		manifest, err := Install("myorg/test-plugin", pluginDir, InstallOpts{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if manifest == nil {
			t.Fatal("expected manifest, got nil")
		}
		if manifest.Name != "test-plugin" {
			t.Errorf("name = %q, want %q", manifest.Name, "test-plugin")
		}
		if manifest.Source == nil {
			t.Fatal("expected source info, got nil")
		}
		if manifest.Source.Type != "git" {
			t.Errorf("source type = %q, want %q", manifest.Source.Type, "git")
		}
		if manifest.Source.URL != "https://github.com/myorg/test-plugin.git" {
			t.Errorf("source url = %q, want %q", manifest.Source.URL, "https://github.com/myorg/test-plugin.git")
		}

		// No hooks in the test manifest, so hookCalled should be false.
		if hookCalled {
			t.Error("hook should not have been called for manifest without hooks")
		}

		// Verify plugin dir exists.
		destDir := filepath.Join(pluginDir, "test-plugin")
		if _, err := os.Stat(destDir); err != nil {
			t.Errorf("plugin directory not created: %v", err)
		}
	})

	t.Run("successful_install_with_hook", func(t *testing.T) {
		pluginDir := t.TempDir()
		hookCalled := false

		stubRunCommandFail(t)
		stubRunGit(t, func(args ...string) (string, error) {
			if args[0] == "clone" {
				dest := args[len(args)-1]
				if err := os.MkdirAll(dest, 0755); err != nil {
					return "", err
				}
				content := `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: hooked-plugin
version: 1.0.0
shortDescription: Plugin with hooks
command: hooked-plugin
examples:
  - "golem hooked-plugin"
hooks:
  install: make install
`
				if err := os.WriteFile(filepath.Join(dest, ManifestFileName), []byte(content), 0644); err != nil {
					return "", err
				}
				if err := os.WriteFile(filepath.Join(dest, "hooked-plugin"), []byte("#!/bin/sh\n"), 0755); err != nil {
					return "", err
				}
				return "", nil
			}
			return "", fmt.Errorf("unexpected git command: %v", args)
		})
		stubRunShell(t, func(dir, cmd string) error {
			hookCalled = true
			if cmd != "make install" {
				t.Errorf("hook command = %q, want %q", cmd, "make install")
			}
			return nil
		})

		manifest, err := Install("myorg/hooked-plugin", pluginDir, InstallOpts{Hooks: allowHooks})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if manifest == nil {
			t.Fatal("expected manifest, got nil")
		}
		if !hookCalled {
			t.Error("install hook should have been called")
		}
	})

	t.Run("already_exists_without_force", func(t *testing.T) {
		pluginDir := t.TempDir()
		writePluginFiles(t, filepath.Join(pluginDir, "existing-plugin"), "existing-plugin", "1.0.0", "existing-plugin")

		stubRunCommandFail(t)
		stubRunGit(t, func(args ...string) (string, error) {
			if args[0] == "clone" {
				dest := args[len(args)-1]
				writePluginFiles(t, dest, "existing-plugin", "2.0.0", "existing-plugin")
				return "", nil
			}
			return "", fmt.Errorf("unexpected git command: %v", args)
		})
		stubRunShell(t, func(string, string) error { return nil })

		_, err := Install("myorg/existing-plugin", pluginDir, InstallOpts{Force: false})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "already installed") {
			t.Errorf("error %q should contain 'already installed'", err.Error())
		}
	})

	t.Run("already_exists_with_force", func(t *testing.T) {
		pluginDir := t.TempDir()
		writePluginFiles(t, filepath.Join(pluginDir, "force-plugin"), "force-plugin", "1.0.0", "force-plugin")

		stubRunCommandFail(t)
		stubRunGit(t, func(args ...string) (string, error) {
			if args[0] == "clone" {
				dest := args[len(args)-1]
				writePluginFiles(t, dest, "force-plugin", "2.0.0", "force-plugin")
				return "", nil
			}
			return "", fmt.Errorf("unexpected git command: %v", args)
		})
		stubRunShell(t, func(string, string) error { return nil })

		manifest, err := Install("myorg/force-plugin", pluginDir, InstallOpts{Force: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if manifest == nil {
			t.Fatal("expected manifest, got nil")
		}
		if manifest.Version != "2.0.0" {
			t.Errorf("version = %q, want %q", manifest.Version, "2.0.0")
		}
	})

	t.Run("clone_failure", func(t *testing.T) {
		pluginDir := t.TempDir()

		stubRunCommandFail(t)
		stubRunGit(t, func(args ...string) (string, error) {
			return "fatal: repo not found", fmt.Errorf("git clone: repo not found: exit status 128")
		})
		stubRunShell(t, func(string, string) error { return nil })

		_, err := Install("myorg/bad-repo", pluginDir, InstallOpts{})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "cloning") {
			t.Errorf("error %q should contain 'cloning'", err.Error())
		}
	})

	t.Run("invalid_source", func(t *testing.T) {
		pluginDir := t.TempDir()

		_, err := Install("", pluginDir, InstallOpts{})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
	})

	t.Run("install_hook_failure", func(t *testing.T) {
		pluginDir := t.TempDir()

		stubRunCommandFail(t)
		stubRunGit(t, func(args ...string) (string, error) {
			if args[0] == "clone" {
				dest := args[len(args)-1]
				if err := os.MkdirAll(dest, 0755); err != nil {
					return "", err
				}
				content := `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: hook-fail
version: 1.0.0
shortDescription: Plugin with failing hook
command: hook-fail
examples:
  - "golem hook-fail"
hooks:
  install: make install
`
				if err := os.WriteFile(filepath.Join(dest, ManifestFileName), []byte(content), 0644); err != nil {
					return "", err
				}
				if err := os.WriteFile(filepath.Join(dest, "hook-fail"), []byte("#!/bin/sh\n"), 0755); err != nil {
					return "", err
				}
				return "", nil
			}
			return "", fmt.Errorf("unexpected git command: %v", args)
		})
		stubRunShell(t, func(dir, cmd string) error {
			return fmt.Errorf("hook execution failed")
		})

		_, err := Install("myorg/hook-fail", pluginDir, InstallOpts{Hooks: allowHooks})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "install hook") {
			t.Errorf("error %q should contain 'install hook'", err.Error())
		}
	})

	t.Run("invalid_manifest_after_clone", func(t *testing.T) {
		pluginDir := t.TempDir()

		stubRunCommandFail(t)
		stubRunGit(t, func(args ...string) (string, error) {
			if args[0] == "clone" {
				dest := args[len(args)-1]
				if err := os.MkdirAll(dest, 0755); err != nil {
					return "", err
				}
				// Write an invalid manifest (missing required fields).
				content := `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: bad-manifest
`
				if err := os.WriteFile(filepath.Join(dest, ManifestFileName), []byte(content), 0644); err != nil {
					return "", err
				}
				return "", nil
			}
			return "", fmt.Errorf("unexpected git command: %v", args)
		})
		stubRunShell(t, func(string, string) error { return nil })

		_, err := Install("myorg/bad-manifest", pluginDir, InstallOpts{})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "cloned manifest") {
			t.Errorf("error %q should contain 'cloned manifest'", err.Error())
		}
	})
}

func TestUpdate(t *testing.T) {
	t.Run("update_with_git_source", func(t *testing.T) {
		pluginDir := t.TempDir()
		pluginPath := filepath.Join(pluginDir, "update-plugin")
		writePluginFiles(t, pluginPath, "update-plugin", "1.0.0", "update-plugin")

		// Write source info into the manifest.
		manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
		if err != nil {
			t.Fatalf("parsing manifest: %v", err)
		}
		manifest.Source = &SourceInfo{Type: "git", URL: "https://github.com/myorg/update-plugin.git"}
		if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}

		gitCallCount := 0
		stubRunGit(t, func(args ...string) (string, error) {
			gitCallCount++
			// On pull, update the manifest version to simulate an update.
			if args[len(args)-1] == "--ff-only" {
				content := validManifestYAML("update-plugin", "1.1.0", "update-plugin") + gitSourceYAML("update-plugin")
				if err := os.WriteFile(filepath.Join(pluginPath, ManifestFileName), []byte(content), 0644); err != nil {
					return "", err
				}
			}
			return "", nil
		})
		stubRunShell(t, func(string, string) error { return nil })

		result, err := Update("update-plugin", pluginDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result == nil {
			t.Fatal("expected result, got nil")
		}
		if result.OldVersion != "1.0.0" {
			t.Errorf("old version = %q, want %q", result.OldVersion, "1.0.0")
		}
		if result.NewVersion != "1.1.0" {
			t.Errorf("new version = %q, want %q", result.NewVersion, "1.1.0")
		}
		if result.UpToDate {
			t.Error("expected UpToDate = false")
		}
		if result.Skipped {
			t.Error("expected Skipped = false")
		}
		if gitCallCount != 5 {
			t.Errorf("expected 5 git calls (show-cdup, config, fetch, rev-parse, pull), got %d", gitCallCount)
		}
	})

	t.Run("update_no_source_skipped", func(t *testing.T) {
		pluginDir := t.TempDir()
		pluginPath := filepath.Join(pluginDir, "local-plugin")
		writePluginFiles(t, pluginPath, "local-plugin", "1.0.0", "local-plugin")

		result, err := Update("local-plugin", pluginDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result == nil {
			t.Fatal("expected result, got nil")
		}
		if !result.Skipped {
			t.Error("expected Skipped = true for plugin without git source")
		}
	})

	t.Run("update_non_git_source_skipped", func(t *testing.T) {
		pluginDir := t.TempDir()
		pluginPath := filepath.Join(pluginDir, "local-plugin2")
		writePluginFiles(t, pluginPath, "local-plugin2", "1.0.0", "local-plugin2")

		manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
		if err != nil {
			t.Fatalf("parsing manifest: %v", err)
		}
		manifest.Source = &SourceInfo{Type: "local", URL: "/some/path"}
		if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}

		result, err := Update("local-plugin2", pluginDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !result.Skipped {
			t.Error("expected Skipped = true for non-git source")
		}
	})

	t.Run("fetch_failure", func(t *testing.T) {
		pluginDir := t.TempDir()
		pluginPath := filepath.Join(pluginDir, "fail-plugin")
		writePluginFiles(t, pluginPath, "fail-plugin", "1.0.0", "fail-plugin")

		manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
		if err != nil {
			t.Fatalf("parsing manifest: %v", err)
		}
		manifest.Source = &SourceInfo{Type: "git", URL: "https://github.com/myorg/fail-plugin.git"}
		if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}

		stubRunGit(t, func(args ...string) (string, error) {
			if slices.Contains(args, "fetch") {
				return "", fmt.Errorf("git fetch: network error: exit status 1")
			}
			return "", nil
		})

		_, err = Update("fail-plugin", pluginDir)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "fetching") {
			t.Errorf("error %q should contain 'fetching'", err.Error())
		}
	})

	t.Run("update_with_update_hook", func(t *testing.T) {
		pluginDir := t.TempDir()
		pluginPath := filepath.Join(pluginDir, "hooked-update")
		writePluginFiles(t, pluginPath, "hooked-update", "1.0.0", "hooked-update")

		manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
		if err != nil {
			t.Fatalf("parsing manifest: %v", err)
		}
		manifest.Source = &SourceInfo{Type: "git", URL: "https://github.com/myorg/hooked-update.git"}
		if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}

		hookCalled := false
		stubRunGit(t, func(args ...string) (string, error) {
			if args[len(args)-1] == "--ff-only" {
				// Simulate update: write manifest with update hook.
				content := `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: hooked-update
version: 2.0.0
shortDescription: A test plugin
command: hooked-update
examples:
  - "golem hooked-update"
hooks:
  update: make post-update
` + gitSourceYAML("hooked-update")
				if writeErr := os.WriteFile(filepath.Join(pluginPath, ManifestFileName), []byte(content), 0644); writeErr != nil {
					return "", writeErr
				}
			}
			return "", nil
		})
		stubRunShell(t, func(dir, cmd string) error {
			hookCalled = true
			if cmd != "make post-update" {
				t.Errorf("update hook command = %q, want %q", cmd, "make post-update")
			}
			return nil
		})

		result, err := UpdateWithOpts("hooked-update", pluginDir, UpdateOpts{Hooks: allowHooks})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result == nil {
			t.Fatal("expected result, got nil")
		}
		if !hookCalled {
			t.Error("update hook should have been called")
		}
		if result.NewVersion != "2.0.0" {
			t.Errorf("new version = %q, want %q", result.NewVersion, "2.0.0")
		}
	})

	t.Run("plugin_not_found", func(t *testing.T) {
		pluginDir := t.TempDir()

		_, err := Update("nonexistent", pluginDir)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
	})
}

func TestRunInstallHook(t *testing.T) {
	tests := []struct {
		name     string
		manifest *PluginManifest
		shellErr error
		wantErr  bool
	}{
		{
			name:     "no_hooks",
			manifest: &PluginManifest{},
			wantErr:  false,
		},
		{
			name:     "empty_install_hook",
			manifest: &PluginManifest{Hooks: &Hooks{Install: ""}},
			wantErr:  false,
		},
		{
			name:     "successful_hook",
			manifest: &PluginManifest{Hooks: &Hooks{Install: "make build"}},
			shellErr: nil,
			wantErr:  false,
		},
		{
			name:     "hook_failure",
			manifest: &PluginManifest{Hooks: &Hooks{Install: "make build"}},
			shellErr: fmt.Errorf("command failed"),
			wantErr:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubRunShell(t, func(dir, cmd string) error {
				return tc.shellErr
			})

			err := runInstallHook(tc.manifest, t.TempDir())
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestRemove(t *testing.T) {
	t.Run("successful_remove", func(t *testing.T) {
		pluginDir := t.TempDir()
		pluginPath := filepath.Join(pluginDir, "removable")
		writePluginFiles(t, pluginPath, "removable", "1.0.0", "removable")

		err := Remove("removable", pluginDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if _, err := os.Stat(pluginPath); !os.IsNotExist(err) {
			t.Error("plugin directory should have been removed")
		}
	})

	t.Run("remove_nonexistent", func(t *testing.T) {
		pluginDir := t.TempDir()

		err := Remove("nonexistent", pluginDir)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "not found") {
			t.Errorf("error %q should contain 'not found'", err.Error())
		}
	})

	t.Run("os_remove_all_error", func(t *testing.T) {
		pluginDir := t.TempDir()
		pluginPath := filepath.Join(pluginDir, "fail-remove")
		writePluginFiles(t, pluginPath, "fail-remove", "1.0.0", "fail-remove")

		orig := osRemoveAll
		osRemoveAll = func(path string) error {
			return fmt.Errorf("simulated removal failure")
		}
		t.Cleanup(func() { osRemoveAll = orig })

		err := Remove("fail-remove", pluginDir)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "removing plugin") {
			t.Errorf("error %q should contain 'removing plugin'", err.Error())
		}
	})
}

func TestIsLocalPath(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   bool
	}{
		{name: "dot_relative", source: "./my-plugin", want: true},
		{name: "dotdot_relative", source: "../plugins/foo", want: true},
		{name: "absolute_path", source: "/opt/plugins/foo", want: true},
		{name: "tilde_path", source: "~/plugins/foo", want: true},
		{name: "github_shorthand", source: "myorg/my-plugin", want: false},
		{name: "url", source: "https://github.com/myorg/repo.git", want: false},
		{name: "empty", source: "", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := isLocalPath(tc.source)
			if got != tc.want {
				t.Errorf("isLocalPath(%q) = %v, want %v", tc.source, got, tc.want)
			}
		})
	}
}

func TestExpandTilde(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("cannot determine home dir: %v", err)
	}
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "bare_tilde", path: "~", want: home},
		{name: "tilde_slash", path: "~/foo/bar", want: filepath.Join(home, "foo/bar")},
		{name: "absolute", path: "/usr/bin", want: "/usr/bin"},
		{name: "relative", path: "./foo", want: "./foo"},
		{name: "tilde_no_slash", path: "~user", want: "~user"},
		{name: "empty", path: "", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := expandTilde(tc.path)
			if got != tc.want {
				t.Errorf("expandTilde(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}

func TestCompareSemver(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want int
	}{
		{name: "equal", a: "1.0.0", b: "1.0.0", want: 0},
		{name: "a_major_greater", a: "2.0.0", b: "1.0.0", want: 1},
		{name: "b_major_greater", a: "1.0.0", b: "2.0.0", want: -1},
		{name: "a_minor_greater", a: "1.2.0", b: "1.1.0", want: 1},
		{name: "b_minor_greater", a: "1.1.0", b: "1.2.0", want: -1},
		{name: "a_patch_greater", a: "1.0.2", b: "1.0.1", want: 1},
		{name: "b_patch_greater", a: "1.0.1", b: "1.0.2", want: -1},
		{name: "v_prefix_equal", a: "v1.2.3", b: "1.2.3", want: 0},
		{name: "v_prefix_greater", a: "v2.0.0", b: "v1.9.9", want: 1},
		{name: "prerelease_stripped", a: "1.0.1-beta", b: "1.0.0", want: 1},
		{name: "major_only", a: "2", b: "1", want: 1},
		{name: "major_minor_only", a: "1.1", b: "1.0", want: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := compareSemver(tc.a, tc.b)
			if got != tc.want {
				t.Errorf("compareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestExtractOrgRepo(t *testing.T) {
	tests := []struct {
		name     string
		gitURL   string
		wantOrg  string
		wantRepo string
	}{
		{
			name:     "https_url",
			gitURL:   "https://github.com/myorg/my-plugin.git",
			wantOrg:  "myorg",
			wantRepo: "my-plugin",
		},
		{
			name:     "https_url_no_git_suffix",
			gitURL:   "https://github.com/myorg/my-plugin",
			wantOrg:  "myorg",
			wantRepo: "my-plugin",
		},
		{
			name:     "ssh_url",
			gitURL:   "git@github.com:myorg/my-plugin.git",
			wantOrg:  "myorg",
			wantRepo: "my-plugin",
		},
		{
			name:     "empty_url",
			gitURL:   "",
			wantOrg:  "",
			wantRepo: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			org, repo := extractOrgRepo(tc.gitURL)
			if org != tc.wantOrg {
				t.Errorf("org = %q, want %q", org, tc.wantOrg)
			}
			if repo != tc.wantRepo {
				t.Errorf("repo = %q, want %q", repo, tc.wantRepo)
			}
		})
	}
}

func TestInstallFromLocal(t *testing.T) {
	t.Run("successful_local_install", func(t *testing.T) {
		sourceDir := t.TempDir()
		pluginDir := t.TempDir()

		writePluginFiles(t, sourceDir, "local-plugin", "1.0.0", "local-plugin")
		stubRunShell(t, func(string, string) error { return nil })

		manifest, err := Install(sourceDir, pluginDir, InstallOpts{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if manifest == nil {
			t.Fatal("expected manifest, got nil")
		}
		if manifest.Name != "local-plugin" {
			t.Errorf("name = %q, want %q", manifest.Name, "local-plugin")
		}
		if manifest.Source == nil {
			t.Fatal("expected source info, got nil")
		}
		if manifest.Source.Type != "local" {
			t.Errorf("source type = %q, want %q", manifest.Source.Type, "local")
		}
		if manifest.Source.LocalPath == "" {
			t.Error("expected non-empty LocalPath")
		}

		destDir := filepath.Join(pluginDir, "local-plugin")
		if _, err := os.Stat(destDir); err != nil {
			t.Errorf("plugin directory not created: %v", err)
		}
	})

	t.Run("local_install_missing_manifest", func(t *testing.T) {
		sourceDir := t.TempDir()
		pluginDir := t.TempDir()
		// sourceDir has no plugin.yaml

		_, err := Install(sourceDir, pluginDir, InstallOpts{})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "local manifest") {
			t.Errorf("error %q should contain 'local manifest'", err.Error())
		}
	})

	t.Run("local_install_already_exists_without_force", func(t *testing.T) {
		sourceDir := t.TempDir()
		pluginDir := t.TempDir()

		writePluginFiles(t, sourceDir, "dup-plugin", "1.0.0", "dup-plugin")
		writePluginFiles(t, filepath.Join(pluginDir, "dup-plugin"), "dup-plugin", "1.0.0", "dup-plugin")
		stubRunShell(t, func(string, string) error { return nil })

		_, err := Install(sourceDir, pluginDir, InstallOpts{Force: false})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "already installed") {
			t.Errorf("error %q should contain 'already installed'", err.Error())
		}
	})

	t.Run("local_install_force_overwrite", func(t *testing.T) {
		sourceDir := t.TempDir()
		pluginDir := t.TempDir()

		writePluginFiles(t, sourceDir, "force-local", "2.0.0", "force-local")
		writePluginFiles(t, filepath.Join(pluginDir, "force-local"), "force-local", "1.0.0", "force-local")
		stubRunShell(t, func(string, string) error { return nil })

		manifest, err := Install(sourceDir, pluginDir, InstallOpts{Force: true})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if manifest == nil {
			t.Fatal("expected manifest, got nil")
		}
		if manifest.Version != "2.0.0" {
			t.Errorf("version = %q, want %q", manifest.Version, "2.0.0")
		}
	})
}

func TestInstallFromSource(t *testing.T) {
	t.Run("successful_from_source_install", func(t *testing.T) {
		pluginDir := t.TempDir()

		stubRunGit(t, func(args ...string) (string, error) {
			if args[0] == "clone" {
				dest := args[len(args)-1]
				// Create projects/golem-scanner/ subdir with plugin files
				projectDir := filepath.Join(dest, "projects", "golem-scanner")
				writePluginFiles(t, projectDir, "scanner", "1.0.0", "scanner")
				return "", nil
			}
			return "", fmt.Errorf("unexpected git command: %v", args)
		})
		stubRunShell(t, func(string, string) error { return nil })

		manifest, err := Install("scanner", pluginDir, InstallOpts{
			FromSource: "myorg/golem",
			Branch:     "main",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if manifest == nil {
			t.Fatal("expected manifest, got nil")
		}
		if manifest.Name != "scanner" {
			t.Errorf("name = %q, want %q", manifest.Name, "scanner")
		}
		if manifest.Source == nil {
			t.Fatal("expected source info, got nil")
		}
		if manifest.Source.Type != "git" {
			t.Errorf("source type = %q, want %q", manifest.Source.Type, "git")
		}
		if manifest.Source.Ref != "main" {
			t.Errorf("source ref = %q, want %q", manifest.Source.Ref, "main")
		}
	})

	t.Run("from_source_default_branch", func(t *testing.T) {
		pluginDir := t.TempDir()
		clonedBranch := ""

		stubRunGit(t, func(args ...string) (string, error) {
			if args[0] == "clone" {
				for i, arg := range args {
					if arg == "--branch" && i+1 < len(args) {
						clonedBranch = args[i+1]
					}
				}
				dest := args[len(args)-1]
				projectDir := filepath.Join(dest, "projects", "golem-myplugin")
				writePluginFiles(t, projectDir, "myplugin", "1.0.0", "myplugin")
				return "", nil
			}
			return "", fmt.Errorf("unexpected git command: %v", args)
		})
		stubRunShell(t, func(string, string) error { return nil })

		_, err := Install("myplugin", pluginDir, InstallOpts{
			FromSource: "myorg/golem",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if clonedBranch != "" {
			t.Errorf("cloned branch = %q, want no --branch", clonedBranch)
		}
	})

	t.Run("from_source_plugin_not_found", func(t *testing.T) {
		pluginDir := t.TempDir()

		stubRunGit(t, func(args ...string) (string, error) {
			if args[0] == "clone" {
				dest := args[len(args)-1]
				// Create dest dir but no projects/golem-missing/ subdir
				if err := os.MkdirAll(dest, 0755); err != nil {
					return "", err
				}
				return "", nil
			}
			return "", fmt.Errorf("unexpected git command: %v", args)
		})

		_, err := Install("missing", pluginDir, InstallOpts{
			FromSource: "myorg/golem",
		})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "not found in repository") {
			t.Errorf("error %q should contain 'not found in repository'", err.Error())
		}
	})
}

func TestUpdateFromLocal(t *testing.T) {
	t.Run("update_with_newer_version", func(t *testing.T) {
		sourceDir := t.TempDir()
		pluginDir := t.TempDir()

		// Set up source at v2.0.0
		writePluginFiles(t, sourceDir, "local-upd", "2.0.0", "local-upd")

		// Set up installed plugin at v1.0.0
		pluginPath := filepath.Join(pluginDir, "local-upd")
		writePluginFiles(t, pluginPath, "local-upd", "1.0.0", "local-upd")

		manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
		if err != nil {
			t.Fatalf("parsing manifest: %v", err)
		}
		manifest.Source = &SourceInfo{Type: "local", LocalPath: sourceDir}
		if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}

		stubRunShell(t, func(string, string) error { return nil })

		result, err := Update("local-upd", pluginDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result == nil {
			t.Fatal("expected result, got nil")
		}
		if result.OldVersion != "1.0.0" {
			t.Errorf("old version = %q, want %q", result.OldVersion, "1.0.0")
		}
		if result.NewVersion != "2.0.0" {
			t.Errorf("new version = %q, want %q", result.NewVersion, "2.0.0")
		}
		if result.UpToDate {
			t.Error("expected UpToDate = false")
		}
	})

	t.Run("update_local_already_up_to_date", func(t *testing.T) {
		sourceDir := t.TempDir()
		pluginDir := t.TempDir()

		writePluginFiles(t, sourceDir, "local-same", "1.0.0", "local-same")

		pluginPath := filepath.Join(pluginDir, "local-same")
		writePluginFiles(t, pluginPath, "local-same", "1.0.0", "local-same")

		manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
		if err != nil {
			t.Fatalf("parsing manifest: %v", err)
		}
		manifest.Source = &SourceInfo{Type: "local", LocalPath: sourceDir}
		if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}

		result, err := Update("local-same", pluginDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result == nil {
			t.Fatal("expected result, got nil")
		}
		if !result.UpToDate {
			t.Error("expected UpToDate = true")
		}
	})

	t.Run("update_local_source_gone_skipped", func(t *testing.T) {
		pluginDir := t.TempDir()
		pluginPath := filepath.Join(pluginDir, "gone-plugin")
		writePluginFiles(t, pluginPath, "gone-plugin", "1.0.0", "gone-plugin")

		manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
		if err != nil {
			t.Fatalf("parsing manifest: %v", err)
		}
		manifest.Source = &SourceInfo{Type: "local", LocalPath: "/nonexistent/path/that/does/not/exist"}
		if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}

		result, err := Update("gone-plugin", pluginDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !result.Skipped {
			t.Error("expected Skipped = true when source path is gone")
		}
	})

	t.Run("update_local_empty_path_skipped", func(t *testing.T) {
		pluginDir := t.TempDir()
		pluginPath := filepath.Join(pluginDir, "empty-local")
		writePluginFiles(t, pluginPath, "empty-local", "1.0.0", "empty-local")

		manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
		if err != nil {
			t.Fatalf("parsing manifest: %v", err)
		}
		manifest.Source = &SourceInfo{Type: "local"}
		if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}

		result, err := Update("empty-local", pluginDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !result.Skipped {
			t.Error("expected Skipped = true when LocalPath is empty")
		}
	})

	t.Run("update_local_older_source_stays_up_to_date", func(t *testing.T) {
		sourceDir := t.TempDir()
		pluginDir := t.TempDir()

		// Source is older (0.9.0) than installed (1.0.0)
		writePluginFiles(t, sourceDir, "local-old", "0.9.0", "local-old")

		pluginPath := filepath.Join(pluginDir, "local-old")
		writePluginFiles(t, pluginPath, "local-old", "1.0.0", "local-old")

		manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
		if err != nil {
			t.Fatalf("parsing manifest: %v", err)
		}
		manifest.Source = &SourceInfo{Type: "local", LocalPath: sourceDir}
		if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}

		result, err := Update("local-old", pluginDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result == nil {
			t.Fatal("expected result, got nil")
		}
		if !result.UpToDate {
			t.Error("expected UpToDate = true when source is older")
		}
	})
}

func TestUpdateFromRelease(t *testing.T) {
	t.Run("update_release_newer_version", func(t *testing.T) {
		pluginDir := t.TempDir()
		pluginPath := filepath.Join(pluginDir, "rel-plugin")
		writePluginFiles(t, pluginPath, "rel-plugin", "1.0.0", "rel-plugin")

		manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
		if err != nil {
			t.Fatalf("parsing manifest: %v", err)
		}
		manifest.Source = &SourceInfo{
			Type: "release",
			URL:  "https://github.com/myorg/rel-plugin.git",
		}
		if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}

		// Create a tarball with v2.0.0
		tarDir := t.TempDir()
		tarPath := filepath.Join(tarDir, "plugin.tar.gz")
		createTestTarGz(t, tarPath, "rel-plugin", "2.0.0", "rel-plugin")

		stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
			if name == "gh" {
				assetLine := fmt.Sprintf("golem-plugin-rel-linux-amd64.tar.gz file://%s", tarPath)
				return []byte(assetLine), nil
			}
			return nil, fmt.Errorf("unexpected command: %s", name)
		})
		stubDownloadFile(t, copyFileDownloader(tarPath))
		stubRunShell(t, func(string, string) error { return nil })

		result, err := Update("rel-plugin", pluginDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result == nil {
			t.Fatal("expected result, got nil")
		}
		if result.OldVersion != "1.0.0" {
			t.Errorf("old version = %q, want %q", result.OldVersion, "1.0.0")
		}
		if result.NewVersion != "2.0.0" {
			t.Errorf("new version = %q, want %q", result.NewVersion, "2.0.0")
		}
		if result.UpToDate {
			t.Error("expected UpToDate = false")
		}
	})

	t.Run("update_release_fetch_failure_fails", func(t *testing.T) {
		pluginDir := t.TempDir()
		pluginPath := filepath.Join(pluginDir, "norel-plugin")
		writePluginFiles(t, pluginPath, "norel-plugin", "1.0.0", "norel-plugin")

		manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
		if err != nil {
			t.Fatalf("parsing manifest: %v", err)
		}
		manifest.Source = &SourceInfo{
			Type: "release",
			URL:  "https://github.com/myorg/norel-plugin.git",
		}
		if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}

		stubRunCommandFail(t)

		result, err := Update("norel-plugin", pluginDir)
		if result != nil || !errors.Is(err, ErrDownloadFailed) {
			t.Fatalf("Update = %+v, %v, want ErrDownloadFailed", result, err)
		}
	})

	t.Run("update_release_skips", func(t *testing.T) {
		tests := []struct {
			name, listing string
			want          error
		}{
			{name: "no matching release", listing: "", want: ErrNoRelease},
			{name: "release with no asset", listing: "plugins/noasset/1.1.0\n", want: ErrNoAsset},
			{name: "release with another file", want: ErrNoAsset,
				listing: "plugins/noasset/1.1.0\nnotes.txt https://example.com/notes - plugins/noasset/1.1.0\n"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				pluginDir := t.TempDir()
				pluginPath := filepath.Join(pluginDir, "noasset")
				writePluginFiles(t, pluginPath, "noasset", "1.0.0", "noasset")
				manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
				if err != nil {
					t.Fatalf("parsing manifest: %v", err)
				}
				manifest.Source = &SourceInfo{Type: "release", URL: "https://github.com/myorg/noasset.git"}
				if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
					t.Fatalf("writing manifest: %v", err)
				}
				stubRunCommand(t, func(string, ...string) ([]byte, error) { return []byte(tt.listing), nil })

				result, err := Update("noasset", pluginDir)
				if err != nil || !result.Skipped || !errors.Is(result.Error, tt.want) {
					t.Fatalf("Update = %+v, %v, want skipped with %v", result, err, tt.want)
				}
				if tt.want == ErrNoRelease && errors.Is(result.Error, ErrNoAsset) {
					t.Errorf("error = %v, want no ErrNoAsset", result.Error)
				}
			})
		}
	})
}

func TestCopyDir(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := filepath.Join(t.TempDir(), "dest")

	// Create source structure
	subDir := filepath.Join(srcDir, "sub")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatalf("creating subdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "file.txt"), []byte("hello"), 0644); err != nil {
		t.Fatalf("writing file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "nested.txt"), []byte("world"), 0644); err != nil {
		t.Fatalf("writing nested file: %v", err)
	}

	if err := copyDir(srcDir, dstDir); err != nil {
		t.Fatalf("copyDir failed: %v", err)
	}

	// Verify files were copied
	data, err := os.ReadFile(filepath.Join(dstDir, "file.txt"))
	if err != nil {
		t.Fatalf("reading copied file: %v", err)
	}
	if string(data) != "hello" {
		t.Errorf("file content = %q, want %q", string(data), "hello")
	}

	data, err = os.ReadFile(filepath.Join(dstDir, "sub", "nested.txt"))
	if err != nil {
		t.Fatalf("reading copied nested file: %v", err)
	}
	if string(data) != "world" {
		t.Errorf("nested file content = %q, want %q", string(data), "world")
	}
}

func TestMoveDir(t *testing.T) {
	t.Run("same_filesystem", func(t *testing.T) {
		parent := t.TempDir()
		srcDir := filepath.Join(parent, "src")
		dstDir := filepath.Join(parent, "dst")

		if err := os.MkdirAll(srcDir, 0755); err != nil {
			t.Fatalf("creating src dir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(srcDir, "file.txt"), []byte("hello"), 0644); err != nil {
			t.Fatalf("writing file: %v", err)
		}

		if err := moveDir(srcDir, dstDir); err != nil {
			t.Fatalf("moveDir failed: %v", err)
		}

		data, err := os.ReadFile(filepath.Join(dstDir, "file.txt"))
		if err != nil {
			t.Fatalf("reading moved file: %v", err)
		}
		if string(data) != "hello" {
			t.Errorf("content = %q, want %q", string(data), "hello")
		}

		if _, err := os.Stat(srcDir); !os.IsNotExist(err) {
			t.Error("source directory should not exist after move")
		}
	})
}

func TestCopyDir_SkipsSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks may require elevated privileges on Windows")
	}

	srcDir := t.TempDir()
	dstDir := filepath.Join(t.TempDir(), "dest")

	if err := os.WriteFile(filepath.Join(srcDir, "real.txt"), []byte("content"), 0644); err != nil {
		t.Fatalf("writing file: %v", err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(srcDir, "dangerous-link")); err != nil {
		t.Fatalf("creating symlink: %v", err)
	}

	if err := copyDir(srcDir, dstDir); err != nil {
		t.Fatalf("copyDir failed: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dstDir, "real.txt")); err != nil {
		t.Error("regular file should have been copied")
	}
	if _, err := os.Lstat(filepath.Join(dstDir, "dangerous-link")); !os.IsNotExist(err) {
		t.Error("symlink should have been skipped")
	}
}

func TestExtractTarGz(t *testing.T) {
	t.Run("valid_tar_gz", func(t *testing.T) {
		tmpDir := t.TempDir()
		tarPath := filepath.Join(tmpDir, "test.tar.gz")
		createTestTarGz(t, tarPath, "test-plugin", "1.0.0", "test-plugin")

		extractDir := filepath.Join(tmpDir, "extracted")
		if err := extractTarGz(tarPath, extractDir); err != nil {
			t.Fatalf("extractTarGz failed: %v", err)
		}

		manifest, err := ParseManifest(filepath.Join(extractDir, ManifestFileName))
		if err != nil {
			t.Fatalf("reading extracted manifest: %v", err)
		}
		if manifest.Name != "test-plugin" {
			t.Errorf("name = %q, want %q", manifest.Name, "test-plugin")
		}
	})

	t.Run("path_traversal_rejected", func(t *testing.T) {
		tmpDir := t.TempDir()
		tarPath := filepath.Join(tmpDir, "evil.tar.gz")
		createTraversalTarGz(t, tarPath)

		extractDir := filepath.Join(tmpDir, "extracted")
		err := extractTarGz(tarPath, extractDir)
		if err == nil {
			t.Fatal("expected error for path traversal, got nil")
		}
		// Go 1.24+ stdlib rejects traversal paths in tar.Reader.Next() with
		// "insecure file path"; older versions fall through to our manual check
		// which returns "invalid tar entry path". Accept either.
		errMsg := err.Error()
		if !strings.Contains(errMsg, "invalid tar entry path") && !strings.Contains(errMsg, "insecure file path") {
			t.Errorf("error %q should indicate path traversal rejection", errMsg)
		}
	})
}

func TestFetchReleaseAsset(t *testing.T) {
	t.Run("matching_asset_found", func(t *testing.T) {
		stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
			output := "golem-plugin-scanner-linux-amd64.tar.gz https://example.com/download\n"
			return []byte(output), nil
		})

		asset, err := fetchReleaseAsset("myorg", "scanner", "", "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if asset.URL != "https://example.com/download" {
			t.Errorf("asset.URL = %q, want %q", asset.URL, "https://example.com/download")
		}
		if asset.Name == "" {
			t.Error("expected non-empty asset.Name")
		}
	})

	t.Run("no_matching_asset", func(t *testing.T) {
		stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
			return []byte("other-asset.zip https://example.com/other\n"), nil
		})

		_, err := fetchReleaseAsset("myorg", "scanner", "", "")
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "no matching release asset") {
			t.Errorf("error %q should contain 'no matching release asset'", err.Error())
		}
	})

	t.Run("gh_api_failure", func(t *testing.T) {
		stubRunCommandFail(t)

		_, err := fetchReleaseAsset("myorg", "scanner", "v1.0", "")
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "fetching release") {
			t.Errorf("error %q should contain 'fetching release'", err.Error())
		}
	})
}

func TestInstallFromRelease(t *testing.T) {
	t.Run("success_via_release_asset", func(t *testing.T) {
		pluginDir := t.TempDir()

		// Pre-create tarball with v1.0.0 plugin
		tarDir := t.TempDir()
		tarPath := filepath.Join(tarDir, "plugin.tar.gz")
		createTestTarGz(t, tarPath, "rel-install", "1.0.0", "rel-install")

		expectedSuffix := fmt.Sprintf("-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
		assetName := "golem-plugin-rel" + expectedSuffix

		stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
			if name == "gh" {
				return []byte(assetName + " https://example.com/download\n"), nil
			}
			return nil, fmt.Errorf("unexpected command: %s", name)
		})
		stubDownloadFile(t, copyFileDownloader(tarPath))
		stubRunShell(t, func(string, string) error { return nil })

		manifest, err := Install("myorg/rel-install", pluginDir, InstallOpts{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if manifest == nil {
			t.Fatal("expected manifest, got nil")
		}
		if manifest.Name != "rel-install" {
			t.Errorf("name = %q, want %q", manifest.Name, "rel-install")
		}
		if manifest.Source == nil {
			t.Fatal("expected source info, got nil")
		}
		if manifest.Source.Type != "release" {
			t.Errorf("source type = %q, want %q", manifest.Source.Type, "release")
		}
		if manifest.Source.AssetName != assetName {
			t.Errorf("asset name = %q, want %q", manifest.Source.AssetName, assetName)
		}
	})

	t.Run("fallback_to_git_clone", func(t *testing.T) {
		pluginDir := t.TempDir()

		stubRunCommandFail(t)
		stubRunGit(t, func(args ...string) (string, error) {
			if args[0] == "clone" {
				dest := args[len(args)-1]
				writePluginFiles(t, dest, "fallback-plugin", "1.0.0", "fallback-plugin")
				return "", nil
			}
			return "", fmt.Errorf("unexpected git command: %v", args)
		})
		stubRunShell(t, func(string, string) error { return nil })

		manifest, err := Install("myorg/fallback-plugin", pluginDir, InstallOpts{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if manifest == nil {
			t.Fatal("expected manifest, got nil")
		}
		if manifest.Source == nil {
			t.Fatal("expected source info, got nil")
		}
		if manifest.Source.Type != "git" {
			t.Errorf("source type = %q, want %q (fallback)", manifest.Source.Type, "git")
		}
	})

	t.Run("download_failure", func(t *testing.T) {
		pluginDir := t.TempDir()

		expectedSuffix := fmt.Sprintf("-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
		assetName := "golem-plugin-dl" + expectedSuffix

		stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
			if name == "gh" {
				return []byte(assetName + " https://example.com/download\n"), nil
			}
			return nil, fmt.Errorf("unexpected command: %s", name)
		})
		stubDownloadFile(t, func(string, string) error {
			return fmt.Errorf("connection refused")
		})

		_, err := Install("myorg/dl-fail", pluginDir, InstallOpts{})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "downloading") {
			t.Errorf("error %q should contain 'downloading'", err.Error())
		}
	})

	t.Run("invalid_tarball", func(t *testing.T) {
		pluginDir := t.TempDir()

		expectedSuffix := fmt.Sprintf("-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
		assetName := "golem-plugin-bad" + expectedSuffix

		stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
			if name == "gh" {
				return []byte(assetName + " https://example.com/download\n"), nil
			}
			return nil, fmt.Errorf("unexpected command: %s", name)
		})
		stubDownloadFile(t, func(_, destPath string) error {
			return os.WriteFile(destPath, []byte("not a tarball"), 0644)
		})

		_, err := Install("myorg/bad-tar", pluginDir, InstallOpts{})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "extracting") {
			t.Errorf("error %q should contain 'extracting'", err.Error())
		}
	})

	t.Run("release_install_with_hook", func(t *testing.T) {
		pluginDir := t.TempDir()

		tarDir := t.TempDir()
		tarPath := filepath.Join(tarDir, "plugin.tar.gz")
		createTestTarGzWithHook(t, tarPath, "hooked-rel", "1.0.0", "hooked-rel", "make setup")

		expectedSuffix := fmt.Sprintf("-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
		assetName := "golem-plugin-rel" + expectedSuffix

		hookCalled := false
		stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
			if name == "gh" {
				return []byte(assetName + " https://example.com/download\n"), nil
			}
			return nil, fmt.Errorf("unexpected command: %s", name)
		})
		stubDownloadFile(t, copyFileDownloader(tarPath))
		stubRunShell(t, func(dir, cmd string) error {
			hookCalled = true
			if cmd != "make setup" {
				t.Errorf("hook command = %q, want %q", cmd, "make setup")
			}
			return nil
		})

		manifest, err := Install("myorg/hooked-rel", pluginDir, InstallOpts{Hooks: allowHooks})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if manifest == nil {
			t.Fatal("expected manifest, got nil")
		}
		if !hookCalled {
			t.Error("install hook should have been called")
		}
	})
}

func TestInstallFromSourceInvalidManifest(t *testing.T) {
	pluginDir := t.TempDir()

	stubRunGit(t, func(args ...string) (string, error) {
		if args[0] == "clone" {
			dest := args[len(args)-1]
			projectDir := filepath.Join(dest, "projects", "golem-badmanifest")
			if err := os.MkdirAll(projectDir, 0755); err != nil {
				return "", err
			}
			// Write invalid manifest (missing required fields)
			content := "apiVersion: golem.udit.ca/v2\nname: badmanifest\n"
			if err := os.WriteFile(filepath.Join(projectDir, ManifestFileName), []byte(content), 0644); err != nil {
				return "", err
			}
			return "", nil
		}
		return "", fmt.Errorf("unexpected git command: %v", args)
	})

	_, err := Install("badmanifest", pluginDir, InstallOpts{
		FromSource: "myorg/golem",
	})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "invalid plugin manifest") {
		t.Errorf("error %q should contain 'invalid plugin manifest'", err.Error())
	}
}

func TestInstallFromLocalWithHook(t *testing.T) {
	sourceDir := t.TempDir()
	pluginDir := t.TempDir()

	// Write manifest with install hook
	if err := os.MkdirAll(sourceDir, 0755); err != nil {
		t.Fatalf("creating dir: %v", err)
	}
	content := `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: local-hooked
version: 1.0.0
shortDescription: Plugin with hook
command: local-hooked
examples:
  - "golem local-hooked"
hooks:
  install: make build
`
	if err := os.WriteFile(filepath.Join(sourceDir, ManifestFileName), []byte(content), 0644); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, "local-hooked"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatalf("writing command: %v", err)
	}

	hookCalled := false
	stubRunShell(t, func(dir, cmd string) error {
		hookCalled = true
		if cmd != "make build" {
			t.Errorf("hook command = %q, want %q", cmd, "make build")
		}
		return nil
	})

	manifest, err := Install(sourceDir, pluginDir, InstallOpts{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if manifest == nil {
		t.Fatal("expected manifest, got nil")
	}
	if !hookCalled {
		t.Error("install hook should have been called")
	}
	if manifest.Source == nil {
		t.Fatal("expected source info, got nil")
	}
	if manifest.Source.Type != "local" {
		t.Errorf("source type = %q, want %q", manifest.Source.Type, "local")
	}
}

func TestUpdateFromGitAdditional(t *testing.T) {
	t.Run("pull_failure", func(t *testing.T) {
		pluginDir := t.TempDir()
		pluginPath := filepath.Join(pluginDir, "pull-fail")
		writePluginFiles(t, pluginPath, "pull-fail", "1.0.0", "pull-fail")

		manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
		if err != nil {
			t.Fatalf("parsing manifest: %v", err)
		}
		manifest.Source = &SourceInfo{Type: "git", URL: "https://github.com/myorg/pull-fail.git"}
		if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}

		stubRunGit(t, func(args ...string) (string, error) {
			// fetch succeeds
			if len(args) > 0 && args[len(args)-1] == "origin" {
				return "", nil
			}
			// pull fails
			if len(args) > 0 && args[len(args)-1] == "--ff-only" {
				return "", fmt.Errorf("git pull: merge conflict: exit status 1")
			}
			return "", nil
		})

		_, err = Update("pull-fail", pluginDir)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "pulling") {
			t.Errorf("error %q should contain 'pulling'", err.Error())
		}
	})

	t.Run("up_to_date", func(t *testing.T) {
		pluginDir := t.TempDir()
		pluginPath := filepath.Join(pluginDir, "uptodate")
		writePluginFiles(t, pluginPath, "uptodate", "1.0.0", "uptodate")

		manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
		if err != nil {
			t.Fatalf("parsing manifest: %v", err)
		}
		manifest.Source = &SourceInfo{Type: "git", URL: "https://github.com/myorg/uptodate.git"}
		if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}

		stubRunGit(t, func(args ...string) (string, error) {
			return "", nil // fetch+pull succeed, no version change
		})
		stubRunShell(t, func(string, string) error { return nil })

		result, err := Update("uptodate", pluginDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if result == nil {
			t.Fatal("expected result, got nil")
		}
		if !result.UpToDate {
			t.Error("expected UpToDate = true")
		}
		if result.OldVersion != "1.0.0" {
			t.Errorf("old version = %q, want %q", result.OldVersion, "1.0.0")
		}
	})

	t.Run("update_hook_failure", func(t *testing.T) {
		pluginDir := t.TempDir()
		pluginPath := filepath.Join(pluginDir, "hook-fail")
		writePluginFiles(t, pluginPath, "hook-fail", "1.0.0", "hook-fail")

		manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
		if err != nil {
			t.Fatalf("parsing manifest: %v", err)
		}
		manifest.Source = &SourceInfo{Type: "git", URL: "https://github.com/myorg/hook-fail.git"}
		if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}

		stubRunGit(t, func(args ...string) (string, error) {
			if len(args) > 0 && args[len(args)-1] == "--ff-only" {
				content := `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: hook-fail
version: 2.0.0
shortDescription: A test plugin
command: hook-fail
examples:
  - "golem hook-fail"
hooks:
  update: make post-update
` + gitSourceYAML("hook-fail")
				if writeErr := os.WriteFile(filepath.Join(pluginPath, ManifestFileName), []byte(content), 0644); writeErr != nil {
					return "", writeErr
				}
			}
			return "", nil
		})
		stubRunShell(t, func(dir, cmd string) error {
			return fmt.Errorf("hook execution failed")
		})

		_, err = UpdateWithOpts("hook-fail", pluginDir, UpdateOpts{Hooks: allowHooks})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "update hook") {
			t.Errorf("error %q should contain 'update hook'", err.Error())
		}
	})
}

func TestUpdateFromReleaseSameVersion(t *testing.T) {
	pluginDir := t.TempDir()
	pluginPath := filepath.Join(pluginDir, "same-ver")
	writePluginFiles(t, pluginPath, "same-ver", "1.0.0", "same-ver")

	manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
	if err != nil {
		t.Fatalf("parsing manifest: %v", err)
	}
	manifest.Source = &SourceInfo{
		Type: "release",
		URL:  "https://github.com/myorg/same-ver.git",
	}
	if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}

	// Create tarball with same version 1.0.0
	tarDir := t.TempDir()
	tarPath := filepath.Join(tarDir, "plugin.tar.gz")
	createTestTarGz(t, tarPath, "same-ver", "1.0.0", "same-ver")

	expectedSuffix := fmt.Sprintf("-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	assetName := "golem-plugin-same" + expectedSuffix

	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		if name == "gh" {
			return []byte(assetName + " https://example.com/download\n"), nil
		}
		return nil, fmt.Errorf("unexpected command: %s", name)
	})
	stubDownloadFile(t, copyFileDownloader(tarPath))

	result, err := Update("same-ver", pluginDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result, got nil")
	}
	if !result.UpToDate {
		t.Error("expected UpToDate = true")
	}
	if result.NewVersion != "1.0.0" {
		t.Errorf("new version = %q, want %q", result.NewVersion, "1.0.0")
	}
}

func TestUpdateFromReleaseCantExtract(t *testing.T) {
	pluginDir := t.TempDir()
	pluginPath := filepath.Join(pluginDir, "nourl")
	writePluginFiles(t, pluginPath, "nourl", "1.0.0", "nourl")

	manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
	if err != nil {
		t.Fatalf("parsing manifest: %v", err)
	}
	manifest.Source = &SourceInfo{
		Type: "release",
		URL:  "invalid-url",
	}
	if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}

	result, err := Update("nourl", pluginDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.Skipped {
		t.Error("expected Skipped = true when org/repo can't be extracted")
	}
}

func TestUpdateFromLocalInvalidSourceManifest(t *testing.T) {
	sourceDir := t.TempDir()
	pluginDir := t.TempDir()

	// Write an invalid manifest in source
	if err := os.WriteFile(filepath.Join(sourceDir, ManifestFileName), []byte("apiVersion: golem.udit.ca/v2\nname: bad\n"), 0644); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}

	pluginPath := filepath.Join(pluginDir, "bad-source")
	writePluginFiles(t, pluginPath, "bad-source", "1.0.0", "bad-source")

	manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
	if err != nil {
		t.Fatalf("parsing manifest: %v", err)
	}
	manifest.Source = &SourceInfo{Type: "local", LocalPath: sourceDir}
	if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}

	_, err = Update("bad-source", pluginDir)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "source manifest") {
		t.Errorf("error %q should contain 'source manifest'", err.Error())
	}
}

func TestExtractTarGzAdditional(t *testing.T) {
	t.Run("corrupted_gzip", func(t *testing.T) {
		tmpDir := t.TempDir()
		tarPath := filepath.Join(tmpDir, "bad.tar.gz")
		if err := os.WriteFile(tarPath, []byte("this is not gzip data"), 0644); err != nil {
			t.Fatalf("writing bad file: %v", err)
		}

		extractDir := filepath.Join(tmpDir, "extracted")
		err := extractTarGz(tarPath, extractDir)
		if err == nil {
			t.Fatal("expected error for corrupted gzip, got nil")
		}
		if !strings.Contains(err.Error(), "gzip") {
			t.Errorf("error %q should contain 'gzip'", err.Error())
		}
	})

	t.Run("with_directories", func(t *testing.T) {
		tmpDir := t.TempDir()
		tarPath := filepath.Join(tmpDir, "dirs.tar.gz")
		createTarGzWithDirs(t, tarPath)

		extractDir := filepath.Join(tmpDir, "extracted")
		if err := extractTarGz(tarPath, extractDir); err != nil {
			t.Fatalf("extractTarGz failed: %v", err)
		}

		// Verify directory was created
		info, err := os.Stat(filepath.Join(extractDir, "subdir"))
		if err != nil {
			t.Fatalf("directory not extracted: %v", err)
		}
		if !info.IsDir() {
			t.Error("expected subdir to be a directory")
		}

		// Verify nested file
		data, err := os.ReadFile(filepath.Join(extractDir, "subdir", "nested.txt"))
		if err != nil {
			t.Fatalf("reading nested file: %v", err)
		}
		if string(data) != "nested content" {
			t.Errorf("nested content = %q, want %q", string(data), "nested content")
		}
	})

	t.Run("nonexistent_file", func(t *testing.T) {
		err := extractTarGz("/nonexistent/path/file.tar.gz", t.TempDir())
		if err == nil {
			t.Fatal("expected error for nonexistent file, got nil")
		}
	})
}

func TestCopyDirPreservesPermissions(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := filepath.Join(t.TempDir(), "dest")

	// Create file with executable permission
	if err := os.WriteFile(filepath.Join(srcDir, "script.sh"), []byte("#!/bin/sh\necho hi"), 0755); err != nil {
		t.Fatalf("writing file: %v", err)
	}
	// Create file with read-only permission
	if err := os.WriteFile(filepath.Join(srcDir, "readme.txt"), []byte("read me"), 0644); err != nil {
		t.Fatalf("writing file: %v", err)
	}

	if err := copyDir(srcDir, dstDir); err != nil {
		t.Fatalf("copyDir failed: %v", err)
	}

	// Verify executable bit preserved
	info, err := os.Stat(filepath.Join(dstDir, "script.sh"))
	if err != nil {
		t.Fatalf("stat script: %v", err)
	}
	if info.Mode()&0111 == 0 {
		t.Error("expected executable bit to be preserved on script.sh")
	}

	// Verify non-executable file doesn't have execute bit
	info, err = os.Stat(filepath.Join(dstDir, "readme.txt"))
	if err != nil {
		t.Fatalf("stat readme: %v", err)
	}
	if info.Mode()&0111 != 0 {
		t.Error("readme.txt should not have executable bit")
	}
}

func TestFetchReleaseAssetWithTag(t *testing.T) {
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		// Verify the endpoint uses tags format
		for _, a := range args {
			if strings.Contains(a, "releases/tags/v2.0") {
				expectedSuffix := fmt.Sprintf("-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
				return []byte("golem-plugin-tagged" + expectedSuffix + " https://example.com/tagged\n"), nil
			}
		}
		return nil, fmt.Errorf("unexpected endpoint")
	})

	asset, err := fetchReleaseAsset("myorg", "tagged", "v2.0", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if asset.URL != "https://example.com/tagged" {
		t.Errorf("asset.URL = %q, want %q", asset.URL, "https://example.com/tagged")
	}
}

func TestFetchReleaseAssetWithPluginName(t *testing.T) {
	t.Run("finds_latest_plugin_release", func(t *testing.T) {
		stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
			for _, a := range args {
				if strings.Contains(a, "/releases") && !strings.Contains(a, "releases/tags") && !strings.Contains(a, "releases/latest") {
					expectedSuffix := fmt.Sprintf("-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
					return []byte("golem-plugin-setup-dev" + expectedSuffix + " https://example.com/setup-dev\n"), nil
				}
			}
			return nil, fmt.Errorf("unexpected endpoint")
		})

		asset, err := fetchReleaseAsset("myorg", "repo", "", "setup-dev")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if asset.URL != "https://example.com/setup-dev" {
			t.Errorf("asset.URL = %q, want %q", asset.URL, "https://example.com/setup-dev")
		}
	})

	t.Run("jq_filter_contains_plugin_prefix", func(t *testing.T) {
		var capturedArgs []string
		stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
			capturedArgs = args
			expectedSuffix := fmt.Sprintf("-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
			return []byte("golem-plugin-scanner" + expectedSuffix + " https://example.com/dl\n"), nil
		})

		_, err := fetchReleaseAsset("myorg", "repo", "", "scanner")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		found := false
		for _, a := range capturedArgs {
			if strings.Contains(a, `startswith("plugins/scanner/")`) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected jq filter with plugins/scanner/ prefix, got args: %v", capturedArgs)
		}
	})

	t.Run("no_matching_plugin_release", func(t *testing.T) {
		stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
			return []byte(""), nil
		})

		_, err := fetchReleaseAsset("myorg", "repo", "", "nonexistent")
		if !errors.Is(err, ErrNoRelease) {
			t.Fatalf("error = %v, want ErrNoRelease", err)
		}
	})
}

func TestUpdateFromReleaseWithUpdateHook(t *testing.T) {
	pluginDir := t.TempDir()
	pluginPath := filepath.Join(pluginDir, "hook-upd")
	writePluginFiles(t, pluginPath, "hook-upd", "1.0.0", "hook-upd")

	manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
	if err != nil {
		t.Fatalf("parsing manifest: %v", err)
	}
	manifest.Source = &SourceInfo{
		Type: "release",
		URL:  "https://github.com/myorg/hook-upd.git",
	}
	if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}

	tarDir := t.TempDir()
	tarPath := filepath.Join(tarDir, "plugin.tar.gz")
	createTestTarGzWithHook(t, tarPath, "hook-upd", "2.0.0", "hook-upd", "make post-update")

	expectedSuffix := fmt.Sprintf("-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	assetName := "golem-plugin-hook" + expectedSuffix

	hookCalled := false
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		if name == "gh" {
			return []byte(assetName + " https://example.com/download\n"), nil
		}
		return nil, fmt.Errorf("unexpected command: %s", name)
	})
	stubDownloadFile(t, copyFileDownloader(tarPath))
	stubRunShell(t, func(dir, cmd string) error {
		hookCalled = true
		if cmd != "make post-update" {
			t.Errorf("hook command = %q, want %q", cmd, "make post-update")
		}
		return nil
	})

	result, err := UpdateWithOpts("hook-upd", pluginDir, UpdateOpts{Hooks: allowHooks})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected result, got nil")
	}
	if result.NewVersion != "2.0.0" {
		t.Errorf("new version = %q, want %q", result.NewVersion, "2.0.0")
	}
	if !hookCalled {
		t.Error("update hook should have been called")
	}
}

func TestInstallFromSourceWithCustomBranch(t *testing.T) {
	pluginDir := t.TempDir()
	clonedBranch := ""

	stubRunGit(t, func(args ...string) (string, error) {
		if args[0] == "clone" {
			for i, arg := range args {
				if arg == "--branch" && i+1 < len(args) {
					clonedBranch = args[i+1]
				}
			}
			dest := args[len(args)-1]
			projectDir := filepath.Join(dest, "projects", "golem-mybranch")
			writePluginFiles(t, projectDir, "mybranch", "1.0.0", "mybranch")
			return "", nil
		}
		return "", fmt.Errorf("unexpected git command: %v", args)
	})
	stubRunShell(t, func(string, string) error { return nil })

	_, err := Install("mybranch", pluginDir, InstallOpts{
		FromSource: "myorg/golem",
		Branch:     "develop",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if clonedBranch != "develop" {
		t.Errorf("cloned branch = %q, want %q", clonedBranch, "develop")
	}
}

// createTestTarGzWithHook creates a tarball with a plugin manifest that includes hooks.
func createTestTarGzWithHook(t *testing.T, tarPath, name, version, command, installHook string) {
	t.Helper()
	f, err := os.Create(tarPath)
	if err != nil {
		t.Fatalf("creating tar file: %v", err)
	}
	defer f.Close()

	gzw := gzip.NewWriter(f)
	defer gzw.Close()
	tw := tar.NewWriter(gzw)
	defer tw.Close()

	manifestContent := []byte(fmt.Sprintf(`apiVersion: golem.udit.ca/v2
golemMajor: 1
name: %s
version: %s
shortDescription: A test plugin
command: %s
examples:
  - "gol %s"
hooks:
  install: %s
  update: %s
`, name, version, command, name, installHook, installHook))
	if err := tw.WriteHeader(&tar.Header{
		Name: ManifestFileName,
		Mode: 0644,
		Size: int64(len(manifestContent)),
	}); err != nil {
		t.Fatalf("writing tar header: %v", err)
	}
	if _, err := tw.Write(manifestContent); err != nil {
		t.Fatalf("writing tar content: %v", err)
	}

	cmdContent := []byte("#!/bin/sh\n")
	if err := tw.WriteHeader(&tar.Header{
		Name: command,
		Mode: 0755,
		Size: int64(len(cmdContent)),
	}); err != nil {
		t.Fatalf("writing command tar header: %v", err)
	}
	if _, err := tw.Write(cmdContent); err != nil {
		t.Fatalf("writing command tar content: %v", err)
	}
}

// createTarGzWithDirs creates a tarball with directory entries and nested files.
func createTarGzWithDirs(t *testing.T, tarPath string) {
	t.Helper()
	f, err := os.Create(tarPath)
	if err != nil {
		t.Fatalf("creating tar file: %v", err)
	}
	defer f.Close()

	gzw := gzip.NewWriter(f)
	defer gzw.Close()
	tw := tar.NewWriter(gzw)
	defer tw.Close()

	// Add directory entry
	if err := tw.WriteHeader(&tar.Header{
		Typeflag: tar.TypeDir,
		Name:     "subdir/",
		Mode:     0755,
	}); err != nil {
		t.Fatalf("writing dir header: %v", err)
	}

	// Add nested file
	content := []byte("nested content")
	if err := tw.WriteHeader(&tar.Header{
		Name: "subdir/nested.txt",
		Mode: 0644,
		Size: int64(len(content)),
	}); err != nil {
		t.Fatalf("writing nested header: %v", err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatalf("writing nested content: %v", err)
	}

	// Add a root-level file
	rootContent := []byte("root file")
	if err := tw.WriteHeader(&tar.Header{
		Name: "root.txt",
		Mode: 0644,
		Size: int64(len(rootContent)),
	}); err != nil {
		t.Fatalf("writing root header: %v", err)
	}
	if _, err := tw.Write(rootContent); err != nil {
		t.Fatalf("writing root content: %v", err)
	}
}

// createTestTarGz creates a .tar.gz archive containing a valid plugin.
func createTestTarGz(t *testing.T, tarPath, name, version, command string) {
	t.Helper()
	f, err := os.Create(tarPath)
	if err != nil {
		t.Fatalf("creating tar file: %v", err)
	}
	defer f.Close()

	gzw := gzip.NewWriter(f)
	defer gzw.Close()
	tw := tar.NewWriter(gzw)
	defer tw.Close()

	manifestContent := []byte(validManifestYAML(name, version, command))
	if err := tw.WriteHeader(&tar.Header{
		Name: ManifestFileName,
		Mode: 0644,
		Size: int64(len(manifestContent)),
	}); err != nil {
		t.Fatalf("writing tar header: %v", err)
	}
	if _, err := tw.Write(manifestContent); err != nil {
		t.Fatalf("writing tar content: %v", err)
	}

	cmdContent := []byte("#!/bin/sh\n")
	if err := tw.WriteHeader(&tar.Header{
		Name: command,
		Mode: 0755,
		Size: int64(len(cmdContent)),
	}); err != nil {
		t.Fatalf("writing command tar header: %v", err)
	}
	if _, err := tw.Write(cmdContent); err != nil {
		t.Fatalf("writing command tar content: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Additional coverage tests
// ---------------------------------------------------------------------------

func TestFinalizeInstall(t *testing.T) {
	t.Run("success_with_command_found", func(t *testing.T) {
		destDir := t.TempDir()
		writePluginFiles(t, destDir, "fin-ok", "1.0.0", "fin-ok")

		manifest := &PluginManifest{
			APIVersion:       SupportedAPIVersion,
			Name:             "fin-ok",
			Version:          "1.0.0",
			ShortDescription: "test",
			Command:          "fin-ok",
			Examples:         []string{"golem fin-ok"},
		}
		stubRunShell(t, func(string, string) error { return nil })

		got, err := finalizeInstall(manifest, destDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Name != "fin-ok" {
			t.Errorf("name = %q, want %q", got.Name, "fin-ok")
		}
	})

	t.Run("success_with_command_not_found_warning", func(t *testing.T) {
		destDir := t.TempDir()

		manifest := &PluginManifest{
			APIVersion:       SupportedAPIVersion,
			Name:             "fin-warn",
			Version:          "1.0.0",
			ShortDescription: "test",
			Command:          "nonexistent-binary",
			Examples:         []string{"golem fin-warn"},
		}
		stubRunShell(t, func(string, string) error { return nil })

		// Should succeed (warning logged, not returned as error)
		got, err := finalizeInstall(manifest, destDir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got == nil {
			t.Fatal("expected manifest, got nil")
		}
	})

	t.Run("write_manifest_error", func(t *testing.T) {
		// destDir does not exist → WriteManifest will fail
		destDir := filepath.Join(t.TempDir(), "no", "such", "dir")

		manifest := &PluginManifest{
			APIVersion:       SupportedAPIVersion,
			Name:             "fin-wm",
			Version:          "1.0.0",
			ShortDescription: "test",
			Command:          "fin-wm",
			Examples:         []string{"golem fin-wm"},
		}

		_, err := finalizeInstall(manifest, destDir)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "writing updated manifest") {
			t.Errorf("error %q should contain 'writing updated manifest'", err.Error())
		}
	})

	t.Run("install_hook_error", func(t *testing.T) {
		destDir := t.TempDir()

		manifest := &PluginManifest{
			APIVersion:       SupportedAPIVersion,
			Name:             "fin-hook",
			Version:          "1.0.0",
			ShortDescription: "test",
			Command:          "fin-hook",
			Examples:         []string{"golem fin-hook"},
			Hooks:            &Hooks{Install: "make build"},
		}
		stubRunShell(t, func(string, string) error {
			return fmt.Errorf("hook failed")
		})

		_, err := finalizeInstall(manifest, destDir)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "running install hook") {
			t.Errorf("error %q should contain 'running install hook'", err.Error())
		}
	})
}

func TestApplyReleaseUpdate(t *testing.T) {
	t.Run("success_without_hooks", func(t *testing.T) {
		pluginDir := t.TempDir()
		name := "apply-ok"
		destDir := filepath.Join(pluginDir, name)
		writePluginFiles(t, destDir, name, "1.0.0", name)

		extractDir := filepath.Join(t.TempDir(), "extract")
		writePluginFiles(t, extractDir, name, "2.0.0", name)

		manifest := &PluginManifest{
			Name:    name,
			Version: "1.0.0",
			Source:  &SourceInfo{Type: "release", URL: "https://example.com/repo"},
		}
		updated := &PluginManifest{
			APIVersion:       SupportedAPIVersion,
			Name:             name,
			Version:          "2.0.0",
			ShortDescription: "test",
			Command:          name,
			Examples:         []string{"gol " + name},
		}
		result := &UpdateResult{Name: name, OldVersion: "1.0.0", NewVersion: "2.0.0"}

		got, err := applyReleaseUpdate(name, pluginDir, manifest, updated, extractDir, &SourceInfo{Type: "release", AssetName: "asset.tar.gz"}, result)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.NewVersion != "2.0.0" {
			t.Errorf("NewVersion = %q, want %q", got.NewVersion, "2.0.0")
		}
	})

	t.Run("osRemoveAll_error", func(t *testing.T) {
		pluginDir := t.TempDir()
		name := "apply-rm"

		orig := osRemoveAll
		osRemoveAll = func(string) error {
			return fmt.Errorf("simulated remove failure")
		}
		t.Cleanup(func() { osRemoveAll = orig })

		manifest := &PluginManifest{
			Name:   name,
			Source: &SourceInfo{Type: "release", URL: "https://example.com"},
		}
		updated := &PluginManifest{Name: name, Version: "2.0.0"}
		result := &UpdateResult{Name: name}

		_, err := applyReleaseUpdate(name, pluginDir, manifest, updated, "/tmp/x", &SourceInfo{Type: "release", AssetName: "a.tar.gz"}, result)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "removing old plugin") {
			t.Errorf("error %q should contain 'removing old plugin'", err.Error())
		}
	})

	t.Run("moveDir_error", func(t *testing.T) {
		pluginDir := t.TempDir()
		name := "apply-mv"

		manifest := &PluginManifest{
			Name:   name,
			Source: &SourceInfo{Type: "release", URL: "https://example.com"},
		}
		updated := &PluginManifest{Name: name, Version: "2.0.0"}
		result := &UpdateResult{Name: name}

		// extractDir does not exist → moveDir (os.Rename) will fail
		_, err := applyReleaseUpdate(name, pluginDir, manifest, updated, "/nonexistent/extract", &SourceInfo{Type: "release", AssetName: "a.tar.gz"}, result)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "installing update") {
			t.Errorf("error %q should contain 'installing update'", err.Error())
		}
	})

	t.Run("writeManifest_error", func(t *testing.T) {
		pluginDir := t.TempDir()
		name := "apply-wm"

		// Create extractDir with a *directory* named plugin.yaml instead of a file.
		// After moveDir renames extractDir→destDir, WriteManifest's os.WriteFile
		// will fail because plugin.yaml is a directory.
		extractDir := filepath.Join(t.TempDir(), "extract")
		if err := os.MkdirAll(extractDir, 0755); err != nil {
			t.Fatalf("mkdir extractDir: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(extractDir, ManifestFileName), 0755); err != nil {
			t.Fatalf("mkdir fake manifest: %v", err)
		}

		manifest := &PluginManifest{
			Name:   name,
			Source: &SourceInfo{Type: "release", URL: "https://example.com"},
		}
		updated := &PluginManifest{
			APIVersion:       SupportedAPIVersion,
			Name:             name,
			Version:          "2.0.0",
			ShortDescription: "test",
			Command:          name,
			Examples:         []string{"gol " + name},
		}
		result := &UpdateResult{Name: name}

		_, err := applyReleaseUpdate(name, pluginDir, manifest, updated, extractDir, &SourceInfo{Type: "release", AssetName: "asset.tar.gz"}, result)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "writing manifest") {
			t.Errorf("error %q should contain 'writing manifest'", err.Error())
		}
	})

	t.Run("update_hook_error", func(t *testing.T) {
		pluginDir := t.TempDir()
		name := "apply-hook"

		extractDir := filepath.Join(t.TempDir(), "extract")
		writePluginFiles(t, extractDir, name, "2.0.0", name)

		manifest := &PluginManifest{
			Name:   name,
			Source: &SourceInfo{Type: "release", URL: "https://example.com"},
		}
		updated := &PluginManifest{
			APIVersion:       SupportedAPIVersion,
			Name:             name,
			Version:          "2.0.0",
			ShortDescription: "test",
			Command:          name,
			Examples:         []string{"gol " + name},
			Hooks:            &Hooks{Update: "make migrate"},
		}
		result := &UpdateResult{Name: name}

		stubRunShell(t, func(dir, cmd string) error {
			return fmt.Errorf("hook exploded")
		})

		_, err := applyReleaseUpdate(name, pluginDir, manifest, updated, extractDir, &SourceInfo{Type: "release", AssetName: "asset.tar.gz"}, result)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "running update hook") {
			t.Errorf("error %q should contain 'running update hook'", err.Error())
		}
	})
}

func TestMoveDirCrossDevice(t *testing.T) {
	t.Run("rename_non_exdev_error", func(t *testing.T) {
		// src does not exist → os.Rename returns a non-EXDEV error
		dst := filepath.Join(t.TempDir(), "dst")
		err := moveDir("/nonexistent/path/src", dst)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
	})

	t.Run("copyDir_fallback_error", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("EXDEV simulation not applicable on Windows")
		}
		// We can't easily force EXDEV in a unit test without cross-device mounts.
		// However, we can test the copyDir+remove path by calling copyDir
		// directly with a bad source to ensure error propagation.
		dst := filepath.Join(t.TempDir(), "dst")
		err := copyDir("/nonexistent/src", dst)
		if err == nil {
			t.Fatal("expected error from copyDir with nonexistent src")
		}
	})
}

func TestCopyFileErrorPaths(t *testing.T) {
	t.Run("source_not_found", func(t *testing.T) {
		dst := filepath.Join(t.TempDir(), "dst.txt")
		err := copyFile("/nonexistent/file.txt", dst, 0644)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
	})

	t.Run("dest_parent_not_found", func(t *testing.T) {
		srcDir := t.TempDir()
		srcFile := filepath.Join(srcDir, "src.txt")
		if err := os.WriteFile(srcFile, []byte("hello"), 0644); err != nil {
			t.Fatalf("writing src: %v", err)
		}

		dst := filepath.Join(t.TempDir(), "no", "such", "dir", "dst.txt")
		err := copyFile(srcFile, dst, 0644)
		if err == nil {
			t.Fatal("expected error, got nil")
		}
	})

	t.Run("success", func(t *testing.T) {
		srcDir := t.TempDir()
		srcFile := filepath.Join(srcDir, "src.txt")
		if err := os.WriteFile(srcFile, []byte("data"), 0644); err != nil {
			t.Fatalf("writing src: %v", err)
		}

		dst := filepath.Join(t.TempDir(), "dst.txt")
		if err := copyFile(srcFile, dst, 0644); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		got, err := os.ReadFile(dst)
		if err != nil {
			t.Fatalf("reading dst: %v", err)
		}
		if string(got) != "data" {
			t.Errorf("content = %q, want %q", string(got), "data")
		}
	})
}

func TestExtractTarEntryTypes(t *testing.T) {
	t.Run("directory_entry", func(t *testing.T) {
		destDir := t.TempDir()
		target := filepath.Join(destDir, "mydir")

		header := &tar.Header{
			Typeflag: tar.TypeDir,
			Name:     "mydir",
			Mode:     0755,
		}
		if err := extractTarEntry(header, nil, target); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		info, err := os.Stat(target)
		if err != nil {
			t.Fatalf("directory not created: %v", err)
		}
		if !info.IsDir() {
			t.Error("expected directory")
		}
	})

	t.Run("regular_file_with_parent_creation", func(t *testing.T) {
		content := []byte("file content")

		tmpDir := t.TempDir()
		tarPath := filepath.Join(tmpDir, "test.tar.gz")
		createSingleFileTarGz(t, tarPath, "sub/deep/file.txt", content, 0644)

		extractDir := filepath.Join(tmpDir, "out")
		if err := extractTarGz(tarPath, extractDir); err != nil {
			t.Fatalf("extractTarGz failed: %v", err)
		}

		got, err := os.ReadFile(filepath.Join(extractDir, "sub", "deep", "file.txt"))
		if err != nil {
			t.Fatalf("reading file: %v", err)
		}
		if string(got) != "file content" {
			t.Errorf("content = %q, want %q", string(got), "file content")
		}

		// Verify parent dirs were created
		info, err := os.Stat(filepath.Join(extractDir, "sub", "deep"))
		if err != nil {
			t.Fatalf("parent dir not created: %v", err)
		}
		if !info.IsDir() {
			t.Error("expected directory for parent")
		}
	})

	t.Run("symlink_skipped", func(t *testing.T) {
		destDir := t.TempDir()
		target := filepath.Join(destDir, "link")

		header := &tar.Header{
			Typeflag: tar.TypeSymlink,
			Name:     "link",
			Linkname: "/etc/passwd",
		}
		if err := extractTarEntry(header, nil, target); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		// Symlink should not have been created
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Error("symlink entry should have been skipped")
		}
	})

	t.Run("file_permissions_preserved", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("file permissions not fully supported on Windows")
		}
		tmpDir := t.TempDir()
		tarPath := filepath.Join(tmpDir, "perm.tar.gz")
		createSingleFileTarGz(t, tarPath, "script.sh", []byte("#!/bin/sh\n"), 0755)

		extractDir := filepath.Join(tmpDir, "out")
		if err := extractTarGz(tarPath, extractDir); err != nil {
			t.Fatalf("extractTarGz failed: %v", err)
		}

		info, err := os.Stat(filepath.Join(extractDir, "script.sh"))
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if info.Mode()&0111 == 0 {
			t.Errorf("expected executable permission, got %v", info.Mode())
		}
	})
}

func TestCopyDirWalkError(t *testing.T) {
	// Source does not exist → Walk returns error immediately
	dst := filepath.Join(t.TempDir(), "dst")
	err := copyDir("/nonexistent/src/dir", dst)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestInstallFromSourceDefaultBranchAndNotFound(t *testing.T) {
	t.Run("no_branch_clones_the_default_branch", func(t *testing.T) {
		pluginDir := t.TempDir()
		clonedBranch := ""

		stubRunGit(t, func(args ...string) (string, error) {
			if args[0] == "clone" {
				for i, arg := range args {
					if arg == "--branch" && i+1 < len(args) {
						clonedBranch = args[i+1]
					}
				}
				dest := args[len(args)-1]
				projectDir := filepath.Join(dest, "projects", "golem-defbranch")
				writePluginFiles(t, projectDir, "defbranch", "1.0.0", "defbranch")
				return "", nil
			}
			return "", fmt.Errorf("unexpected git command: %v", args)
		})
		stubRunShell(t, func(string, string) error { return nil })

		_, err := Install("defbranch", pluginDir, InstallOpts{
			FromSource: "myorg/golem",
			// Branch intentionally empty: the repository's default is cloned.
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if clonedBranch != "" {
			t.Errorf("cloned branch = %q, want no --branch", clonedBranch)
		}
	})

	t.Run("project_dir_not_found", func(t *testing.T) {
		pluginDir := t.TempDir()

		stubRunGit(t, func(args ...string) (string, error) {
			if args[0] == "clone" {
				dest := args[len(args)-1]
				// Create the repo root but NOT the expected projects/golem-<name>/ dir
				if err := os.MkdirAll(filepath.Join(dest, "projects"), 0755); err != nil {
					return "", err
				}
				return "", nil
			}
			return "", fmt.Errorf("unexpected git command: %v", args)
		})

		_, err := Install("absent", pluginDir, InstallOpts{
			FromSource: "myorg/golem",
		})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "not found in repository") {
			t.Errorf("error %q should contain 'not found in repository'", err.Error())
		}
	})
}

// createSingleFileTarGz creates a .tar.gz containing exactly one regular file.
func createSingleFileTarGz(t *testing.T, tarPath, name string, content []byte, mode int64) {
	t.Helper()
	f, err := os.Create(tarPath)
	if err != nil {
		t.Fatalf("creating tar file: %v", err)
	}
	defer f.Close()

	gzw := gzip.NewWriter(f)
	defer gzw.Close()
	tw := tar.NewWriter(gzw)
	defer tw.Close()

	if err := tw.WriteHeader(&tar.Header{
		Name: name,
		Mode: mode,
		Size: int64(len(content)),
	}); err != nil {
		t.Fatalf("writing tar header: %v", err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatalf("writing tar content: %v", err)
	}
}

// TestRunShell_UsesCorrectInterpreter verifies that runShell executes the
// given command via the correct shell for the current platform.
// On Linux it uses "sh -c"; on Windows it would use "cmd.exe /C".
// The test only runs on non-Windows platforms because actual shell behaviour
// differs and CI runs on Linux.
func TestRunShell_UsesCorrectInterpreter(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("this test exercises the sh -c code path; Windows uses cmd.exe")
	}

	tests := []struct {
		name    string
		command string
		wantErr bool
	}{
		{"echo succeeds", "echo hello", false},
		{"exit 0 succeeds", "exit 0", false},
		{"exit 1 fails", "exit 1", true},
		{"empty command succeeds", "", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := runShell(t.TempDir(), tc.command)
			if tc.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// TestRunHook_InvokesRunShellFnWithArgs verifies that runHook forwards the
// plugin directory and the hook command string to runShellFn unchanged.
func TestRunHook_InvokesRunShellFnWithArgs(t *testing.T) {
	var capturedDir, capturedCmd string
	stubRunShell(t, func(dir, cmd string) error {
		capturedDir = dir
		capturedCmd = cmd
		return nil
	})

	pluginPath := t.TempDir()
	hookCmd := "make install"

	if err := runHook(pluginPath, hookCmd); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if capturedDir != pluginPath {
		t.Errorf("runShellFn dir = %q, want %q", capturedDir, pluginPath)
	}
	if capturedCmd != hookCmd {
		t.Errorf("runShellFn cmd = %q, want %q", capturedCmd, hookCmd)
	}
}

// createTraversalTarGz creates a tar.gz with a path-traversal entry.
func createTraversalTarGz(t *testing.T, tarPath string) {
	t.Helper()
	f, err := os.Create(tarPath)
	if err != nil {
		t.Fatalf("creating tar file: %v", err)
	}
	defer f.Close()

	gzw := gzip.NewWriter(f)
	defer gzw.Close()
	tw := tar.NewWriter(gzw)
	defer tw.Close()

	content := []byte("evil")
	if err := tw.WriteHeader(&tar.Header{
		Name: "../../../etc/evil",
		Mode: 0644,
		Size: int64(len(content)),
	}); err != nil {
		t.Fatalf("writing tar header: %v", err)
	}
	if _, err := tw.Write(content); err != nil {
		t.Fatalf("writing tar content: %v", err)
	}
}
