package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// The hook call sites: a hook that needs consent and does not get it leaves
// the installed plugin as it was, and its hook does not run.

const hookedManifest = `apiVersion: golem.udit.ca/v2
golemMajor: 1
name: %s
version: %s
shortDescription: Plugin with hooks
command: %s
examples:
  - "gol %s"
hooks:
  install: make install
  update: make update
`

func writeHookedPlugin(t *testing.T, dir, name, version string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := fmt.Sprintf(hookedManifest, name, version, name, name)
	if err := os.WriteFile(filepath.Join(dir, ManifestFileName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// forbidHooks fails the test if any hook runs.
func forbidHooks(t *testing.T) {
	t.Helper()
	stubRunShell(t, func(_, cmd string) error {
		t.Errorf("hook %q ran without consent", cmd)
		return nil
	})
}

func installedVersionIn(t *testing.T, dir string) string {
	t.Helper()
	m, err := ParseManifest(filepath.Join(dir, ManifestFileName))
	if err != nil {
		t.Fatalf("reading the installed manifest: %v", err)
	}
	return m.Version
}

// cloneStub answers `git clone` with a hooked plugin at version.
func cloneStub(name, version string) func(...string) (string, error) {
	return func(args ...string) (string, error) {
		if args[0] != "clone" {
			return "", fmt.Errorf("unexpected git command: %v", args)
		}
		dest := args[len(args)-1]
		if err := os.MkdirAll(dest, 0o755); err != nil {
			return "", err
		}
		content := fmt.Sprintf(hookedManifest, name, version, name, name)
		if err := os.WriteFile(filepath.Join(dest, ManifestFileName), []byte(content), 0o644); err != nil {
			return "", err
		}
		return "", os.WriteFile(filepath.Join(dest, name), []byte("#!/bin/sh\n"), 0o755)
	}
}

func TestInstall_HookNeedsConsent(t *testing.T) {
	tests := []struct {
		name     string
		existing bool
		opts     InstallOpts
	}{
		{name: "new install"},
		{name: "forced reinstall", existing: true, opts: InstallOpts{Force: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			consentEnv(t)
			pluginDir := t.TempDir()
			dest := filepath.Join(pluginDir, "hooked")
			if tt.existing {
				writeHookedPlugin(t, dest, "hooked", "0.9.0")
			}
			stubRunCommandFail(t)
			stubRunGit(t, cloneStub("hooked", "1.0.0"))
			forbidHooks(t)

			_, err := Install("myorg/hooked", pluginDir, tt.opts)
			var ce *ConsentError
			if !errors.As(err, &ce) || ce.Consent == nil || ce.Consent.Kind != HookInstall ||
				ce.Consent.Repo != "myorg/hooked" || ce.Consent.WorkingDir != dest {
				t.Fatalf("error = %v, want a pending install consent", err)
			}
			if !tt.existing {
				if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
					t.Errorf("the plugin directory was created: %v", statErr)
				}
				return
			}
			if v := installedVersionIn(t, dest); v != "0.9.0" {
				t.Errorf("installed version = %s, want 0.9.0 untouched", v)
			}
		})
	}
}

func TestInstallFromSource_HookNeedsConsent(t *testing.T) {
	consentEnv(t)
	pluginDir := t.TempDir()
	stubRunGit(t, func(args ...string) (string, error) {
		dest := filepath.Join(args[len(args)-1], "projects", "golem-hooked")
		writeHookedPlugin(t, dest, "hooked", "1.0.0")
		return "", nil
	})
	forbidHooks(t)
	_, err := Install("hooked", pluginDir, InstallOpts{FromSource: "myorg/mono"})
	if !errors.Is(err, ErrConsentRequired) || !strings.Contains(err.Error(), "myorg/mono") {
		t.Fatalf("error = %v, want consent for myorg/mono", err)
	}
	// From a built-in repo the hook runs as it always did.
	ran := false
	stubRunShell(t, func(string, string) error { ran = true; return nil })
	if _, err := Install("hooked", pluginDir, InstallOpts{FromSource: builtinRepo}); err != nil || !ran {
		t.Fatalf("install from %s: %v, hook ran %v", builtinRepo, err, ran)
	}
}

func TestUpdateFromRelease_HookNeedsConsent(t *testing.T) {
	consentEnv(t)
	pluginDir := t.TempDir()
	pluginPath := filepath.Join(pluginDir, "hook-upd")
	writePluginFiles(t, pluginPath, "hook-upd", "1.0.0", "hook-upd")
	manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
	if err != nil {
		t.Fatal(err)
	}
	manifest.Source = &SourceInfo{Type: sourceTypeRelease, URL: "https://github.com/myorg/hook-upd.git"}
	if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
		t.Fatal(err)
	}
	tarPath := filepath.Join(t.TempDir(), "plugin.tar.gz")
	createTestTarGzWithHook(t, tarPath, "hook-upd", "2.0.0", "hook-upd", "make post-update")
	asset := fmt.Sprintf("golem-plugin-hook-upd-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	stubRunCommand(t, func(string, ...string) ([]byte, error) {
		return []byte(asset + " https://example.com/download\n"), nil
	})
	stubDownloadFile(t, copyFileDownloader(tarPath))
	forbidHooks(t)

	_, err = Update("hook-upd", pluginDir)
	var ce *ConsentError
	if !errors.As(err, &ce) || ce.Consent.Kind != HookUpdate || ce.Consent.Version != "2.0.0" ||
		ce.Consent.Hooks.Update != "make post-update" || ce.Consent.WorkingDir != pluginPath {
		t.Fatalf("error = %v, want a pending update consent", err)
	}
	if v := installedVersionIn(t, pluginPath); v != "1.0.0" {
		t.Errorf("installed version = %s, want 1.0.0 untouched", v)
	}
}

func TestUpdateFromGit_HookNeedsConsent(t *testing.T) {
	tests := []struct {
		name     string
		head     string
		resetErr error
		wantCall bool
	}{
		{name: "returns to the commit it was at", head: "abc123\n", wantCall: true},
		{name: "a failed return is only reported", head: "abc123", resetErr: errors.New("local changes"), wantCall: true},
		{name: "no commit to return to", head: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			consentEnv(t)
			pluginDir := t.TempDir()
			pluginPath := filepath.Join(pluginDir, "hooked")
			writePluginFiles(t, pluginPath, "hooked", "1.0.0", "hooked")
			manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
			if err != nil {
				t.Fatal(err)
			}
			manifest.Source = &SourceInfo{Type: "git", URL: "https://github.com/myorg/hooked.git"}
			if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
				t.Fatal(err)
			}
			var reset []string
			stubRunGit(t, func(args ...string) (string, error) {
				switch {
				case slices.Contains(args, "--show-cdup"):
					return "\n", nil
				case slices.Contains(args, "rev-parse"):
					return tt.head, nil
				case slices.Contains(args, "pull"):
					writeHookedPlugin(t, pluginPath, "hooked", "2.0.0")
					pulled, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
					if err != nil {
						t.Fatal(err)
					}
					pulled.Source = manifest.Source
					return "", WriteManifest(filepath.Join(pluginPath, ManifestFileName), pulled)
				case slices.Contains(args, "reset"):
					reset = args
					return "", tt.resetErr
				}
				return "", nil
			})
			forbidHooks(t)

			if _, err := Update("hooked", pluginDir); !errors.Is(err, ErrConsentRequired) {
				t.Fatalf("error = %v, want %v", err, ErrConsentRequired)
			}
			want := []string{"-C", pluginPath, "reset", "--keep", "abc123"}
			if tt.wantCall != slices.Equal(reset, want) {
				t.Errorf("reset = %v, want called %v", reset, tt.wantCall)
			}
		})
	}
}
