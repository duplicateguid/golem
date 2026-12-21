package plugin

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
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

// isStagingDirOf reports whether dir is a staging directory of plugin name in
// the store of pluginDir: where an install or update hook really runs.
func isStagingDirOf(pluginDir, name, dir string) bool {
	return filepath.Dir(dir) == filepath.Join(StoreDirFor(pluginDir), name) &&
		strings.HasPrefix(filepath.Base(dir), ".staging-")
}

// stubHookRelease serves a release of plugin name at version with install and
// update hooks.
func stubHookRelease(t *testing.T, name, version string) {
	t.Helper()
	tarPath := filepath.Join(t.TempDir(), "plugin.tar.gz")
	createTestTarGzWithHook(t, tarPath, name, version, name, "make hook")
	asset := fmt.Sprintf("golem-plugin-%s-%s-%s.tar.gz", name, runtime.GOOS, runtime.GOARCH)
	stubRunCommand(t, func(string, ...string) ([]byte, error) {
		return []byte(asset + " https://example.com/download\n"), nil
	})
	stubDownloadFile(t, copyFileDownloader(tarPath))
}

// promptedDir is the directory the `in:` line of a hook prompt names.
func promptedDir(t *testing.T, prompt string) string {
	t.Helper()
	const marker = "  in:     "
	_, rest, ok := strings.Cut(prompt, marker)
	if !ok {
		t.Fatalf("the prompt has no %q line:\n%s", marker, prompt)
	}
	line, _, _ := strings.Cut(rest, "\n")
	return line
}

// A hook's consent prompt names the directory the hook is then run in: the
// two come from one value, for an install and for an update alike.
func TestHookPromptNamesTheDirectoryTheHookRunsIn(t *testing.T) {
	for _, tt := range hookFlows() {
		t.Run(tt.name, func(t *testing.T) {
			consentEnv(t)
			pluginDir := t.TempDir()
			var prompted, ranIn string
			stubRunShell(t, func(dir, _ string) error { ranIn = dir; return nil })
			policy := HookPolicy{Ask: func(prompt string) (string, error) {
				prompted = promptedDir(t, prompt)
				return answerOnce, nil
			}}

			if err := tt.run(t, pluginDir, policy); err != nil {
				t.Fatal(err)
			}
			if ranIn == "" {
				t.Fatal("the hook did not run")
			}
			if prompted != ranIn {
				t.Errorf("the prompt names %q, the hook ran in %q: they must be one directory", prompted, ranIn)
			}
			if !isStagingDirOf(pluginDir, "hooked", ranIn) {
				t.Errorf("the hook ran in %q, want a staging directory of the plugin", ranIn)
			}
		})
	}
}

// hookFlow is one way a hook that needs consent reaches the prompt.
type hookFlow struct {
	name string
	// fresh is set when the plugin is not installed before the flow.
	fresh bool
	run   func(t *testing.T, pluginDir string, policy HookPolicy) error
}

// hookFlows are the install and update paths that ask for consent.
func hookFlows() []hookFlow {
	return []hookFlow{
		{name: "install from a release", fresh: true, run: func(t *testing.T, pluginDir string, policy HookPolicy) error {
			stubHookRelease(t, "hooked", "1.0.0")
			_, err := Install("myorg/hooked", pluginDir, InstallOpts{Hooks: policy})
			return err
		}},
		{name: "install from a git clone", fresh: true, run: func(t *testing.T, pluginDir string, policy HookPolicy) error {
			stubRunCommandFail(t)
			stubRunGit(t, cloneStub("hooked", "1.0.0"))
			_, err := Install("myorg/hooked", pluginDir, InstallOpts{Hooks: policy})
			return err
		}},
		{name: "update of a release", run: func(t *testing.T, pluginDir string, policy HookPolicy) error {
			installTestPlugin(t, pluginDir, "hooked", "0.9.0")
			setTestSource(t, pluginDir, "hooked", &SourceInfo{Type: sourceTypeRelease, URL: "https://github.com/myorg/hooked.git"})
			stubHookRelease(t, "hooked", "2.0.0")
			_, err := UpdateWithOpts("hooked", pluginDir, UpdateOpts{Hooks: policy})
			return err
		}},
		{name: "update of a git clone", run: func(t *testing.T, pluginDir string, policy HookPolicy) error {
			installTestPlugin(t, pluginDir, "hooked", "0.9.0")
			setTestSource(t, pluginDir, "hooked", &SourceInfo{Type: "git", URL: "https://github.com/myorg/hooked.git"})
			stubRunGit(t, func(args ...string) (string, error) {
				switch {
				case slices.Contains(args, "--show-cdup"):
					return "\n", nil
				case slices.Contains(args, "get-url"):
					return "https://github.com/myorg/hooked.git", nil
				case slices.Contains(args, "pull"):
					writeHookedPlugin(t, args[1], "hooked", "2.0.0")
				}
				return "", nil
			})
			_, err := UpdateWithOpts("hooked", pluginDir, UpdateOpts{Hooks: policy})
			return err
		}},
	}
}

// treeSnapshot maps every path under root to its content ("" for a
// directory), so two snapshots compare a tree byte for byte.
func treeSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	snap := map[string]string{}
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return snap
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			snap[rel] = ""
			return nil
		}
		b, err := os.ReadFile(path)
		snap[rel] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

// requireNoStaging fails when snap holds a staging directory.
func requireNoStaging(t *testing.T, snap map[string]string) {
	t.Helper()
	for path := range snap {
		if strings.Contains(path, ".staging-") {
			t.Errorf("a staging directory exists: %s", path)
		}
	}
}

// requireNoPluginDir fails when the store has a directory for name.
func requireNoPluginDir(t *testing.T, pluginDir, name string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(StoreDirFor(pluginDir), name)); !os.IsNotExist(err) {
		t.Errorf("a refused install left a directory for %s (stat err %v)", name, err)
	}
}

// A refused install or update leaves the store exactly as it was: no
// staging directory, and no empty directory for a plugin never installed.
func TestRefusedHookLeavesTheStoreUntouched(t *testing.T) {
	for _, tt := range hookFlows() {
		t.Run(tt.name, func(t *testing.T) {
			consentEnv(t)
			pluginDir := t.TempDir()
			stubRunShell(t, func(string, string) error {
				t.Error("a hook ran although consent was refused")
				return nil
			})
			// The flow seeds the store it needs, then asks; the store's tree at
			// the question is what a refusal must leave behind. Nothing may
			// have been created by then either.
			var before map[string]string
			prompted := false
			policy := HookPolicy{Ask: func(string) (string, error) {
				prompted = true
				before = snapshotNothingCreated(t, pluginDir, tt.fresh)
				return answerNo, nil
			}}
			if err := tt.run(t, pluginDir, policy); err == nil {
				t.Fatal("the refused hook did not fail the flow")
			}
			if !prompted {
				t.Fatal("the prompt was never shown")
			}
			snapshotNothingCreated(t, pluginDir, tt.fresh)
			if after := treeSnapshot(t, StoreDirFor(pluginDir)); !reflect.DeepEqual(before, after) {
				t.Errorf("a refusal changed the store:\nat the prompt: %v\nafter:         %v", before, after)
			}
		})
	}
}

// snapshotNothingCreated snapshots the store of pluginDir and requires that it
// holds no staging directory and, for a plugin never installed, no directory
// of the plugin.
func snapshotNothingCreated(t *testing.T, pluginDir string, fresh bool) map[string]string {
	t.Helper()
	snap := treeSnapshot(t, StoreDirFor(pluginDir))
	requireNoStaging(t, snap)
	if fresh {
		requireNoPluginDir(t, pluginDir, "hooked")
	}
	return snap
}

// runUpdateChangedWhileAsked runs flow with change made to the plugin from
// inside the question, and requires the update refused with the store left as
// the change made it.
func runUpdateChangedWhileAsked(t *testing.T, flow hookFlow, change func(*testing.T, string)) {
	consentEnv(t)
	pluginDir := t.TempDir()
	stubRunShell(t, func(string, string) error {
		t.Error("the update hook ran for a plugin that changed")
		return nil
	})
	var after map[string]string
	policy := HookPolicy{Ask: func(string) (string, error) {
		change(t, pluginDir)
		after = treeSnapshot(t, StoreDirFor(pluginDir))
		return answerOnce, nil
	}}
	if err := flow.run(t, pluginDir, policy); !errors.Is(err, errChangedWhileAsked) {
		t.Fatalf("error = %v, want %v", err, errChangedWhileAsked)
	}
	if got := treeSnapshot(t, StoreDirFor(pluginDir)); !reflect.DeepEqual(after, got) {
		t.Errorf("the refused update changed the store:\nbefore: %v\nafter:  %v", after, got)
	}
}

// An update does not undo what another gol did to the plugin while the user
// was being asked: it is refused, and nothing is activated or left behind.
func TestUpdateRefusedWhenThePluginChangedWhileAsked(t *testing.T) {
	changes := []struct {
		name   string
		change func(t *testing.T, pluginDir string)
	}{
		{"removed", func(t *testing.T, pluginDir string) {
			if err := Remove("hooked", pluginDir); err != nil {
				t.Fatal(err)
			}
		}},
		{"a newer version installed", func(t *testing.T, pluginDir string) {
			installTestPlugin(t, pluginDir, "hooked", "0.9.5")
		}},
	}
	for _, tt := range hookFlows() {
		if tt.fresh {
			continue
		}
		for _, ch := range changes {
			t.Run(tt.name+"/"+ch.name, func(t *testing.T) {
				runUpdateChangedWhileAsked(t, tt, ch.change)
			})
		}
	}
}

// A migrated plugin's active version is a directory named for the migration
// ("1.0.0+legacy.<digest>"), not for its manifest's version: an update of it
// is not mistaken for a change made while asked.
func TestUpdateOfAMigratedVersion(t *testing.T) {
	consentEnv(t)
	pluginDir := t.TempDir()
	dir := installTestPlugin(t, pluginDir, "hooked", "1.0.0")
	const migrated = "1.0.0+legacy.abcdef"
	if err := os.Rename(dir, filepath.Join(filepath.Dir(dir), migrated)); err != nil {
		t.Fatal(err)
	}
	updateTestState(t, pluginDir, func(st *store.State) {
		p := st.Plugin("hooked")
		p.Versions[migrated] = p.Versions["1.0.0"]
		delete(p.Versions, "1.0.0")
		p.Active = migrated
	})
	sourceDir := t.TempDir()
	writePluginFiles(t, sourceDir, "hooked", "1.1.0", "hooked")
	setTestSource(t, pluginDir, "hooked", &SourceInfo{Type: "local", LocalPath: sourceDir})
	stubRunShell(t, func(string, string) error { return nil })

	res, err := Update("hooked", pluginDir)
	if err != nil {
		t.Fatalf("update of a migrated version: %v", err)
	}
	if res.OldVersion != "1.0.0" || res.NewVersion != "1.1.0" {
		t.Errorf("update %s -> %s, want 1.0.0 -> 1.1.0", res.OldVersion, res.NewVersion)
	}
	if v := activeVersionOf(t, pluginDir, "hooked"); v != "1.1.0" {
		t.Errorf("active version = %s, want 1.1.0", v)
	}
}

// An install over an installed plugin, without --force, is refused before any
// question about its hook is asked.
func TestInstallOverInstalledAsksNothing(t *testing.T) {
	consentEnv(t)
	pluginDir := t.TempDir()
	installHookedPlugin(t, pluginDir, "hooked", "0.9.0")
	stubHookRelease(t, "hooked", "1.0.0")
	policy := HookPolicy{Ask: func(string) (string, error) {
		t.Error("a question was asked for an install that cannot happen")
		return answerNo, nil
	}}
	_, err := Install("myorg/hooked", pluginDir, InstallOpts{Hooks: policy})
	if err == nil || !strings.Contains(err.Error(), "already installed") {
		t.Errorf("error = %v, want already installed", err)
	}
}

// While a hook prompt is open the store is not locked: another gol can read
// and write it.
func TestHookPromptHoldsNoStoreLock(t *testing.T) {
	for _, tt := range hookFlows() {
		t.Run(tt.name, func(t *testing.T) {
			consentEnv(t)
			pluginDir := t.TempDir()
			stubRunShell(t, func(string, string) error { return nil })
			open, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
			policy := HookPolicy{Ask: func(string) (string, error) {
				close(open)
				<-release
				return answerOnce, nil
			}}
			go func() { done <- tt.run(t, pluginDir, policy) }()
			<-open
			// A second flock on the lock file, as another process takes it,
			// must succeed while the prompt is open.
			free := lockFileFree(t, pluginDir)
			close(release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if !free {
				t.Error("the store lock was held while the prompt was open")
			}
		})
	}
}

// lockFileFree reports whether another process could take the store's lock now.
func lockFileFree(t *testing.T, pluginDir string) bool {
	t.Helper()
	if err := os.MkdirAll(StoreDirFor(pluginDir), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(StoreDirFor(pluginDir), ".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	return err == nil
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
				ce.Consent.Repo != "myorg/hooked" || !isStagingDirOf(pluginDir, "hooked", ce.Consent.WorkingDir) {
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
		ce.Consent.Hooks.Update != "make post-update" || !isStagingDirOf(pluginDir, "hook-upd", ce.Consent.WorkingDir) {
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
	if !errors.As(err, &ce) || !isStagingDirOf(pluginDir, "hooked", ce.Consent.WorkingDir) {
		t.Fatalf("error = %v, want a pending consent naming the staging directory", err)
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
