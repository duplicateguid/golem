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
			dest := filepath.Join(StoreDirFor(pluginDir), "hooked", "1.0.0")
			if tt.existing {
				installHookedPlugin(t, pluginDir, "hooked", "0.9.0")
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
			if _, statErr := os.Stat(dest); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("the version directory was created: %v", statErr)
			}
			if !tt.existing {
				return
			}
			if v := activeVersionOf(t, pluginDir, "hooked"); v != "0.9.0" {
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
	installTestPlugin(t, pluginDir, "hook-upd", "1.0.0")
	setTestSource(t, pluginDir, "hook-upd", &SourceInfo{Type: sourceTypeRelease, URL: "https://github.com/myorg/hook-upd.git"})
	pluginPath := filepath.Join(StoreDirFor(pluginDir), "hook-upd", "2.0.0")
	tarPath := filepath.Join(t.TempDir(), "plugin.tar.gz")
	createTestTarGzWithHook(t, tarPath, "hook-upd", "2.0.0", "hook-upd", "make post-update")
	asset := fmt.Sprintf("golem-plugin-hook-upd-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	stubRunCommand(t, func(string, ...string) ([]byte, error) {
		return []byte(asset + " https://example.com/download\n"), nil
	})
	stubDownloadFile(t, copyFileDownloader(tarPath))
	forbidHooks(t)

	_, err := Update("hook-upd", pluginDir)
	var ce *ConsentError
	if !errors.As(err, &ce) || ce.Consent.Kind != HookUpdate || ce.Consent.Version != "2.0.0" ||
		ce.Consent.Hooks.Update != "make post-update" || ce.Consent.WorkingDir != pluginPath {
		t.Fatalf("error = %v, want a pending update consent", err)
	}
	if v := activeVersionOf(t, pluginDir, "hook-upd"); v != "1.0.0" {
		t.Errorf("installed version = %s, want 1.0.0 untouched", v)
	}
	if _, statErr := os.Stat(pluginPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the refused version was placed: %v", statErr)
	}
}

// The pull happens in a staged copy, so a refused hook leaves the installed
// clone as it was with nothing to reset, and places no new version.
func TestUpdateFromGit_HookNeedsConsent(t *testing.T) {
	consentEnv(t)
	pluginDir := t.TempDir()
	installed := installTestPlugin(t, pluginDir, "hooked", "1.0.0")
	setTestSource(t, pluginDir, "hooked", &SourceInfo{Type: "git", URL: "https://github.com/myorg/hooked.git"})
	var pulledIn string
	stubRunGit(t, func(args ...string) (string, error) {
		switch {
		case slices.Contains(args, "--show-cdup"):
			return "\n", nil
		case slices.Contains(args, "get-url"):
			return "https://github.com/myorg/hooked.git", nil
		case slices.Contains(args, "pull"):
			pulledIn = args[1]
			writeHookedPlugin(t, args[1], "hooked", "2.0.0")
		case slices.Contains(args, "reset"):
			t.Errorf("git reset ran: %v", args)
		}
		return "", nil
	})
	forbidHooks(t)

	_, err := Update("hooked", pluginDir)
	var ce *ConsentError
	if !errors.As(err, &ce) || ce.Consent.WorkingDir != filepath.Join(StoreDirFor(pluginDir), "hooked", "2.0.0") {
		t.Fatalf("error = %v, want a pending consent for the 2.0.0 version directory", err)
	}
	if pulledIn == installed {
		t.Error("the installed clone was pulled")
	}
	if v := activeVersionOf(t, pluginDir, "hooked"); v != "1.0.0" {
		t.Errorf("installed version = %s, want 1.0.0 untouched", v)
	}
	if m, err := parseManifestFile(filepath.Join(installed, ManifestFileName)); err != nil || m.Version != "1.0.0" {
		t.Errorf("installed plugin.yaml = %+v, %v; want 1.0.0 untouched", m, err)
	}
	if _, statErr := os.Stat(filepath.Join(StoreDirFor(pluginDir), "hooked", "2.0.0")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the refused version was placed: %v", statErr)
	}
}
