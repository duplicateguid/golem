package plugin

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// mkfifo creates a named pipe (FIFO) at path.
func mkfifo(t *testing.T, path string) error {
	t.Helper()
	return syscall.Mkfifo(path, 0644)
}

// stubOsRemoveAll swaps the package-level osRemoveAll var for the test.
func stubOsRemoveAll(t *testing.T, fn func(string) error) {
	t.Helper()
	orig := osRemoveAll
	osRemoveAll = fn
	t.Cleanup(func() { osRemoveAll = orig })
}

// badTmpDir points TMPDIR at a regular file so os.MkdirTemp fails with ENOTDIR.
// It must be called AFTER any needed t.TempDir() allocations because t.TempDir
// itself relies on a usable TMPDIR.
func badTmpDir(t *testing.T) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(f, []byte("x"), 0644); err != nil {
		t.Fatalf("writing sentinel file: %v", err)
	}
	// The plugin index is read from the config dir, and the plugin manager's
	// part of it from the plugin dir, both of which the test isolation guard
	// requires inside the temp dir this breaks: pin them first.
	configDir, pluginDir := t.TempDir(), t.TempDir()
	orig, origPlugins := indexConfigDirFn, locatePluginDirFn
	indexConfigDirFn = func() string { return configDir }
	locatePluginDirFn = func() string { return pluginDir }
	t.Cleanup(func() { indexConfigDirFn, locatePluginDirFn = orig, origPlugins })
	t.Setenv("TMPDIR", f)
}

// releaseAssetName returns an asset name matching the current platform suffix.
func releaseAssetName() string {
	return "golem-plugin-x-" + runtime.GOOS + "-" + runtime.GOARCH + ".tar.gz"
}

// stubGhReturnsAsset stubs runCommandFn so fetchReleaseAsset resolves an asset.
func stubGhReturnsAsset(t *testing.T) {
	t.Helper()
	stubRunCommand(t, func(name string, _ ...string) ([]byte, error) {
		if name == "gh" {
			return []byte(releaseAssetName() + " https://example.com/download\n"), nil
		}
		return nil, errors.New("unexpected command")
	})
}

// ---------------------------------------------------------------------------
// expandTilde: os.UserHomeDir failure
// ---------------------------------------------------------------------------

func TestExpandTilde_HomeUnavailable(t *testing.T) {
	// An empty HOME makes os.UserHomeDir return an error on Unix, so
	// expandTilde returns the path unchanged.
	if runtime.GOOS == "windows" {
		t.Skip("HOME-based expansion is Unix-specific")
	}
	t.Setenv("HOME", "")

	for _, in := range []string{"~", "~/foo"} {
		if got := expandTilde(in); got != in {
			t.Errorf("expandTilde(%q) = %q, want unchanged", in, got)
		}
	}
}

// ---------------------------------------------------------------------------
// installFromLocal: copyDir failure
// ---------------------------------------------------------------------------

func TestInstallFromLocal_CopyDirError(t *testing.T) {
	source := t.TempDir()
	writePluginFiles(t, source, "loc", "1.0.0", "loc")

	// pluginDir is a regular file; destDir nested under it forces ENOTDIR
	// when copyDir tries to create the destination.
	pluginFile := filepath.Join(t.TempDir(), "plugins-file")
	if err := os.WriteFile(pluginFile, []byte("x"), 0644); err != nil {
		t.Fatalf("writing plugin file: %v", err)
	}

	_, err := Install(source, pluginFile, InstallOpts{})
	if err == nil {
		t.Fatal("expected copyDir error, got nil")
	}
	if !strings.Contains(err.Error(), "copying plugin") {
		t.Errorf("error %q should contain 'copying plugin'", err.Error())
	}
}

// ---------------------------------------------------------------------------
// installFromSource: parse, clone, prepareDestination, copyDir, MkdirTemp
// ---------------------------------------------------------------------------

func TestInstallFromSource_ParseError(t *testing.T) {
	_, err := Install("plug", t.TempDir(), InstallOpts{FromSource: "not a valid source"})
	if err == nil {
		t.Fatal("expected parse error, got nil")
	}
	if !strings.Contains(err.Error(), "parsing source repo") {
		t.Errorf("error %q should contain 'parsing source repo'", err.Error())
	}
}

func TestInstallFromSource_CloneError(t *testing.T) {
	stubRunGit(t, func(_ ...string) (string, error) {
		return "", errors.New("boom")
	})
	_, err := Install("plug", t.TempDir(), InstallOpts{FromSource: "myorg/myrepo"})
	if err == nil {
		t.Fatal("expected clone error, got nil")
	}
	if !strings.Contains(err.Error(), "cloning") {
		t.Errorf("error %q should contain 'cloning'", err.Error())
	}
}

func TestInstallFromSource_MkdirTempError(t *testing.T) {
	pluginDir := t.TempDir()
	badTmpDir(t)
	_, err := Install("plug", pluginDir, InstallOpts{FromSource: "myorg/myrepo"})
	if err == nil {
		t.Fatal("expected temp dir error, got nil")
	}
	if !strings.Contains(err.Error(), "creating temp dir") {
		t.Errorf("error %q should contain 'creating temp dir'", err.Error())
	}
}

// stubGitCloneSource stubs a source clone that lays out projects/golem-<name>.
func stubGitCloneSource(t *testing.T, pluginName, manifestName string) {
	t.Helper()
	stubRunGit(t, func(args ...string) (string, error) {
		dest := args[len(args)-1]
		projDir := filepath.Join(dest, "projects", "golem-"+pluginName)
		writePluginFiles(t, projDir, manifestName, "1.0.0", manifestName)
		return "", nil
	})
}

func TestInstallFromSource_PrepareDestinationError(t *testing.T) {
	stubGitCloneSource(t, "plug", "plug")

	pluginDir := t.TempDir()
	// Pre-existing destination without --force triggers the guard.
	if err := os.MkdirAll(filepath.Join(pluginDir, "plug"), 0755); err != nil {
		t.Fatalf("creating existing dest: %v", err)
	}

	_, err := Install("plug", pluginDir, InstallOpts{FromSource: "myorg/myrepo"})
	if err == nil {
		t.Fatal("expected prepareDestination error, got nil")
	}
	if !strings.Contains(err.Error(), "already installed") {
		t.Errorf("error %q should contain 'already installed'", err.Error())
	}
}

func TestInstallFromSource_CopyDirError(t *testing.T) {
	stubGitCloneSource(t, "plug", "plug")

	// pluginDir is a regular file so copyDir into pluginFile/plug fails.
	pluginFile := filepath.Join(t.TempDir(), "plugins-file")
	if err := os.WriteFile(pluginFile, []byte("x"), 0644); err != nil {
		t.Fatalf("writing plugin file: %v", err)
	}

	_, err := Install("plug", pluginFile, InstallOpts{FromSource: "myorg/myrepo"})
	if err == nil {
		t.Fatal("expected copyDir error, got nil")
	}
	if !strings.Contains(err.Error(), "copying plugin from source") {
		t.Errorf("error %q should contain 'copying plugin from source'", err.Error())
	}
}

// ---------------------------------------------------------------------------
// downloadAndInstallRelease: MkdirTemp, ParseManifest, prepareDestination, moveDir
// ---------------------------------------------------------------------------

func TestDownloadAndInstallRelease_MkdirTempError(t *testing.T) {
	pluginDir := t.TempDir()
	stubGhReturnsAsset(t)
	badTmpDir(t)

	_, err := Install("myorg/myrepo", pluginDir, InstallOpts{})
	if err == nil {
		t.Fatal("expected temp dir error, got nil")
	}
	if !strings.Contains(err.Error(), "creating temp dir") {
		t.Errorf("error %q should contain 'creating temp dir'", err.Error())
	}
}

func TestDownloadAndInstallRelease_ParseManifestError(t *testing.T) {
	pluginDir := t.TempDir()
	// A valid tar.gz that contains no plugin.yaml.
	tarPath := filepath.Join(t.TempDir(), "asset.tar.gz")
	createSingleFileTarGz(t, tarPath, "not-manifest.txt", []byte("data"), 0644)

	stubGhReturnsAsset(t)
	stubDownloadFile(t, copyFileDownloader(tarPath))

	_, err := Install("myorg/myrepo", pluginDir, InstallOpts{})
	if err == nil {
		t.Fatal("expected manifest error, got nil")
	}
	if !strings.Contains(err.Error(), "reading release manifest") {
		t.Errorf("error %q should contain 'reading release manifest'", err.Error())
	}
}

func TestDownloadAndInstallRelease_PrepareDestinationError(t *testing.T) {
	pluginDir := t.TempDir()
	tarPath := filepath.Join(t.TempDir(), "asset.tar.gz")
	createTestTarGz(t, tarPath, "rel", "1.0.0", "rel")

	if err := os.MkdirAll(filepath.Join(pluginDir, "rel"), 0755); err != nil {
		t.Fatalf("creating existing dest: %v", err)
	}

	stubGhReturnsAsset(t)
	stubDownloadFile(t, copyFileDownloader(tarPath))

	_, err := Install("myorg/myrepo", pluginDir, InstallOpts{})
	if err == nil {
		t.Fatal("expected prepareDestination error, got nil")
	}
	if !strings.Contains(err.Error(), "already installed") {
		t.Errorf("error %q should contain 'already installed'", err.Error())
	}
}

func TestDownloadAndInstallRelease_MoveDirError(t *testing.T) {
	tarPath := filepath.Join(t.TempDir(), "asset.tar.gz")
	createTestTarGz(t, tarPath, "rel", "1.0.0", "rel")

	// pluginDir is a regular file so the final moveDir fails with ENOTDIR.
	pluginFile := filepath.Join(t.TempDir(), "plugins-file")
	if err := os.WriteFile(pluginFile, []byte("x"), 0644); err != nil {
		t.Fatalf("writing plugin file: %v", err)
	}

	stubGhReturnsAsset(t)
	stubDownloadFile(t, copyFileDownloader(tarPath))

	_, err := Install("myorg/myrepo", pluginFile, InstallOpts{})
	if err == nil {
		t.Fatal("expected moveDir error, got nil")
	}
	if !strings.Contains(err.Error(), "moving plugin") {
		t.Errorf("error %q should contain 'moving plugin'", err.Error())
	}
}

// ---------------------------------------------------------------------------
// installFromGitLegacy: moveDir + MkdirTemp
// ---------------------------------------------------------------------------

func TestInstallFromGitLegacy_MoveDirError(t *testing.T) {
	// fetchReleaseAsset fails, forcing the git-clone fallback.
	stubRunCommandFail(t)
	stubRunGit(t, func(args ...string) (string, error) {
		dest := args[len(args)-1]
		writePluginFiles(t, dest, "leg", "1.0.0", "leg")
		return "", nil
	})

	pluginFile := filepath.Join(t.TempDir(), "plugins-file")
	if err := os.WriteFile(pluginFile, []byte("x"), 0644); err != nil {
		t.Fatalf("writing plugin file: %v", err)
	}

	_, err := Install("myorg/myrepo", pluginFile, InstallOpts{})
	if err == nil {
		t.Fatal("expected moveDir error, got nil")
	}
	if !strings.Contains(err.Error(), "moving plugin") {
		t.Errorf("error %q should contain 'moving plugin'", err.Error())
	}
}

func TestInstallFromGitLegacy_MkdirTempError(t *testing.T) {
	pluginDir := t.TempDir()
	stubRunCommandFail(t)
	badTmpDir(t)

	_, err := Install("myorg/myrepo", pluginDir, InstallOpts{})
	if err == nil {
		t.Fatal("expected temp dir error, got nil")
	}
	if !strings.Contains(err.Error(), "creating temp dir") {
		t.Errorf("error %q should contain 'creating temp dir'", err.Error())
	}
}

// ---------------------------------------------------------------------------
// Update: unknown source type default branch
// ---------------------------------------------------------------------------

func TestUpdate_UnknownSourceType(t *testing.T) {
	pluginDir := t.TempDir()
	pluginPath := filepath.Join(pluginDir, "unknown")
	writePluginFiles(t, pluginPath, "unknown", "1.0.0", "unknown")

	manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
	if err != nil {
		t.Fatalf("parsing manifest: %v", err)
	}
	manifest.Source = &SourceInfo{Type: "mercurial"}
	if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}

	result, err := Update("unknown", pluginDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !result.Skipped {
		t.Error("expected Skipped = true for unknown source type")
	}
}

// ---------------------------------------------------------------------------
// updateFromGit: updated manifest is invalid
// ---------------------------------------------------------------------------

func TestUpdateFromGit_InvalidUpdatedManifest(t *testing.T) {
	pluginDir := t.TempDir()
	pluginPath := filepath.Join(pluginDir, "gitbad")
	writePluginFiles(t, pluginPath, "gitbad", "1.0.0", "gitbad")

	manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
	if err != nil {
		t.Fatalf("parsing manifest: %v", err)
	}
	manifest.Source = &SourceInfo{Type: "git", URL: "https://github.com/myorg/gitbad.git"}
	if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}

	stubRunGit(t, func(args ...string) (string, error) {
		if len(args) > 0 && args[len(args)-1] == "--ff-only" {
			// Corrupt the on-disk manifest so the post-pull parse fails.
			bad := "apiVersion: golem.udit.ca/v2\nname: gitbad\n" // missing required fields
			if writeErr := os.WriteFile(filepath.Join(pluginPath, ManifestFileName), []byte(bad), 0644); writeErr != nil {
				return "", writeErr
			}
		}
		return "", nil
	})

	_, err = Update("gitbad", pluginDir)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "updated manifest") {
		t.Errorf("error %q should contain 'updated manifest'", err.Error())
	}
}

// ---------------------------------------------------------------------------
// updateFromRelease: MkdirTemp, download, extract, parse errors
// ---------------------------------------------------------------------------

// installedReleasePlugin sets up an installed release plugin and returns dir+name.
func installedReleasePlugin(t *testing.T, name string) (pluginDir string) {
	t.Helper()
	pluginDir = t.TempDir()
	pluginPath := filepath.Join(pluginDir, name)
	writePluginFiles(t, pluginPath, name, "1.0.0", name)

	manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
	if err != nil {
		t.Fatalf("parsing manifest: %v", err)
	}
	manifest.Source = &SourceInfo{Type: "release", URL: "https://github.com/myorg/" + name + ".git"}
	if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}
	return pluginDir
}

func TestUpdateFromRelease_MkdirTempError(t *testing.T) {
	pluginDir := installedReleasePlugin(t, "relmkdir")
	stubGhReturnsAsset(t)
	badTmpDir(t)

	_, err := Update("relmkdir", pluginDir)
	if err == nil {
		t.Fatal("expected temp dir error, got nil")
	}
	if !strings.Contains(err.Error(), "creating temp dir") {
		t.Errorf("error %q should contain 'creating temp dir'", err.Error())
	}
}

func TestUpdateFromRelease_DownloadError(t *testing.T) {
	pluginDir := installedReleasePlugin(t, "reldl")
	stubGhReturnsAsset(t)
	stubDownloadFile(t, func(_, _ string) error { return errors.New("net down") })

	_, err := Update("reldl", pluginDir)
	if err == nil {
		t.Fatal("expected download error, got nil")
	}
	if !strings.Contains(err.Error(), "downloading release") {
		t.Errorf("error %q should contain 'downloading release'", err.Error())
	}
}

func TestUpdateFromRelease_ExtractError(t *testing.T) {
	pluginDir := installedReleasePlugin(t, "relext")
	stubGhReturnsAsset(t)
	// Write non-gzip garbage as the downloaded asset.
	stubDownloadFile(t, func(_, dest string) error {
		return os.WriteFile(dest, []byte("not gzip"), 0644)
	})

	_, err := Update("relext", pluginDir)
	if err == nil {
		t.Fatal("expected extract error, got nil")
	}
	if !strings.Contains(err.Error(), "extracting release") {
		t.Errorf("error %q should contain 'extracting release'", err.Error())
	}
}

func TestUpdateFromRelease_ParseManifestError(t *testing.T) {
	pluginDir := installedReleasePlugin(t, "relparse")
	tarPath := filepath.Join(t.TempDir(), "asset.tar.gz")
	createSingleFileTarGz(t, tarPath, "not-manifest.txt", []byte("data"), 0644)

	stubGhReturnsAsset(t)
	stubDownloadFile(t, copyFileDownloader(tarPath))

	_, err := Update("relparse", pluginDir)
	if err == nil {
		t.Fatal("expected manifest error, got nil")
	}
	if !strings.Contains(err.Error(), "new release manifest") {
		t.Errorf("error %q should contain 'new release manifest'", err.Error())
	}
}

// ---------------------------------------------------------------------------
// updateFromLocal: removeAll, copyDir, and update-hook errors
// ---------------------------------------------------------------------------

// installedLocalPlugin sets up an installed local plugin (v1.0.0) whose source
// is a newer plugin (v2.0.0), optionally with an update hook.
func installedLocalPlugin(t *testing.T, name, updateHook string) (pluginDir, sourceDir string) {
	t.Helper()
	pluginDir = t.TempDir()
	sourceDir = t.TempDir()

	// Newer source manifest (v2.0.0).
	srcManifest := validManifestYAML(name, "2.0.0", name)
	if updateHook != "" {
		srcManifest += "hooks:\n  update: " + updateHook + "\n"
	}
	if err := os.WriteFile(filepath.Join(sourceDir, ManifestFileName), []byte(srcManifest), 0644); err != nil {
		t.Fatalf("writing source manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceDir, name), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatalf("writing source command: %v", err)
	}

	pluginPath := filepath.Join(pluginDir, name)
	writePluginFiles(t, pluginPath, name, "1.0.0", name)
	manifest, err := ParseManifest(filepath.Join(pluginPath, ManifestFileName))
	if err != nil {
		t.Fatalf("parsing manifest: %v", err)
	}
	manifest.Source = &SourceInfo{Type: "local", LocalPath: sourceDir}
	if err := WriteManifest(filepath.Join(pluginPath, ManifestFileName), manifest); err != nil {
		t.Fatalf("writing manifest: %v", err)
	}
	return pluginDir, sourceDir
}

func TestUpdateFromLocal_RemoveAllError(t *testing.T) {
	pluginDir, _ := installedLocalPlugin(t, "locrm", "")
	stubOsRemoveAll(t, func(string) error { return errors.New("cannot remove") })

	_, err := Update("locrm", pluginDir)
	if err == nil {
		t.Fatal("expected removeAll error, got nil")
	}
	if !strings.Contains(err.Error(), "removing old plugin") {
		t.Errorf("error %q should contain 'removing old plugin'", err.Error())
	}
}

func TestUpdateFromLocal_CopyDirError(t *testing.T) {
	pluginDir, _ := installedLocalPlugin(t, "loccopy", "")
	destDir := filepath.Join(pluginDir, "loccopy")

	// Instead of removing the destination, drop a regular file at its path so
	// the subsequent copyDir MkdirAll(destDir) fails with ENOTDIR.
	stubOsRemoveAll(t, func(path string) error {
		if err := os.RemoveAll(path); err != nil {
			return err
		}
		if path == destDir {
			return os.WriteFile(destDir, []byte("blocker"), 0644)
		}
		return nil
	})

	_, err := Update("loccopy", pluginDir)
	if err == nil {
		t.Fatal("expected copyDir error, got nil")
	}
	if !strings.Contains(err.Error(), "copying updated plugin") {
		t.Errorf("error %q should contain 'copying updated plugin'", err.Error())
	}
}

func TestUpdateFromLocal_UpdateHookError(t *testing.T) {
	pluginDir, _ := installedLocalPlugin(t, "lochook", "make post")
	stubRunShell(t, func(string, string) error { return errors.New("hook failed") })

	_, err := Update("lochook", pluginDir)
	if err == nil {
		t.Fatal("expected update hook error, got nil")
	}
	if !strings.Contains(err.Error(), "update hook") {
		t.Errorf("error %q should contain 'update hook'", err.Error())
	}
}

// ---------------------------------------------------------------------------
// splitURLRef: direct calls for the sparsely-hit branches
// ---------------------------------------------------------------------------

func TestSplitURLRef_EdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantURL string
		wantRef string
	}{
		{"git@ without colon", "git@github.com", "git@github.com", ""},
		{"no scheme", "plainhost", "plainhost", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			url, ref, err := splitURLRef(tc.in)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if url != tc.wantURL || ref != tc.wantRef {
				t.Errorf("got (%q,%q), want (%q,%q)", url, ref, tc.wantURL, tc.wantRef)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// prepareDestination: force falls back to overwriting in place
// ---------------------------------------------------------------------------

// stubOsMkdirTemp swaps the package-level osMkdirTemp var for the test.
func stubOsMkdirTemp(t *testing.T, fn func(string, string) (string, error)) {
	t.Helper()
	orig := osMkdirTemp
	osMkdirTemp = fn
	t.Cleanup(func() { osMkdirTemp = orig })
}

// When the displaced copy cannot be taken, --force overwrites in place as it
// always did; only the ability to roll back is lost. This drives that fallback
// and asserts the removal failure is still surfaced.
func TestPrepareDestination_ForceRemoveAllError(t *testing.T) {
	destDir := t.TempDir() // exists
	stubOsMkdirTemp(t, func(string, string) (string, error) { return "", errors.New("no scratch space") })
	stubOsRemoveAll(t, func(string) error { return errors.New("nope") })

	_, err := prepareDestination(destDir, true)
	if err == nil {
		t.Fatal("expected removeAll error, got nil")
	}
	if !strings.Contains(err.Error(), "removing existing plugin") {
		t.Errorf("error %q should contain 'removing existing plugin'", err.Error())
	}
}

// TestPrepareDestination_ForceFallbackStillOverwrites asserts the fallback does
// not refuse the install the user asked for.
func TestPrepareDestination_ForceFallbackStillOverwrites(t *testing.T) {
	destDir := filepath.Join(t.TempDir(), "existing")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		t.Fatalf("creating destination: %v", err)
	}
	stubOsMkdirTemp(t, func(string, string) (string, error) { return "", errors.New("no scratch space") })

	dest, err := prepareDestination(destDir, true)
	if err != nil {
		t.Fatalf("prepareDestination() error = %v", err)
	}
	if dest.backupDir != "" {
		t.Errorf("backupDir = %q, want empty when no copy could be taken", dest.backupDir)
	}
	if _, statErr := os.Stat(destDir); !os.IsNotExist(statErr) {
		t.Error("the existing plugin was not removed, so the install would fail on a non-empty destination")
	}
}

// ---------------------------------------------------------------------------
// runGit / runCommand: exercise the default os/exec implementations
// ---------------------------------------------------------------------------

func TestRunGit_Direct(t *testing.T) {
	t.Run("error", func(t *testing.T) {
		// A bogus subcommand fails whether or not git is installed.
		if _, err := runGit("this-is-not-a-real-git-subcommand-xyz"); err == nil {
			t.Fatal("expected error from bogus git subcommand, got nil")
		}
	})

	t.Run("success", func(t *testing.T) {
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("git not installed; cannot exercise success path")
		}
		out, err := runGit("version")
		if err != nil {
			t.Fatalf("runGit version failed: %v", err)
		}
		if !strings.Contains(out, "git") {
			t.Errorf("unexpected git version output: %q", out)
		}
	})
}

func TestRunCommand_Direct(t *testing.T) {
	if _, err := exec.LookPath("echo"); err != nil {
		t.Skip("echo not installed")
	}
	out, err := runCommand("echo", "hello")
	if err != nil {
		t.Fatalf("runCommand failed: %v", err)
	}
	if !strings.Contains(string(out), "hello") {
		t.Errorf("unexpected output: %q", string(out))
	}
}

// ---------------------------------------------------------------------------
// extractTarGz / extractTarEntry error branches
// ---------------------------------------------------------------------------

func TestExtractTarGz_CorruptTarStream(t *testing.T) {
	// Valid gzip wrapping bytes that are not a valid tar archive.
	tarPath := filepath.Join(t.TempDir(), "corrupt.tar.gz")
	f, err := os.Create(tarPath)
	if err != nil {
		t.Fatalf("creating file: %v", err)
	}
	gzw := gzip.NewWriter(f)
	if _, err := gzw.Write([]byte(strings.Repeat("garbage-not-tar", 100))); err != nil {
		t.Fatalf("writing gzip body: %v", err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatalf("closing gzip: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("closing file: %v", err)
	}

	err = extractTarGz(tarPath, t.TempDir())
	if err == nil {
		t.Fatal("expected tar read error, got nil")
	}
	if !strings.Contains(err.Error(), "reading tar entry") {
		t.Errorf("error %q should contain 'reading tar entry'", err.Error())
	}
}

func TestExtractTarGz_EntryError(t *testing.T) {
	// A valid single-file archive, but destDir is nested under a regular file
	// so extractTarEntry's MkdirAll fails, propagating out of extractTarGz.
	tarPath := filepath.Join(t.TempDir(), "asset.tar.gz")
	createSingleFileTarGz(t, tarPath, "bin", []byte("data"), 0644)

	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0644); err != nil {
		t.Fatalf("writing blocker: %v", err)
	}
	destDir := filepath.Join(blocker, "sub")

	err := extractTarGz(tarPath, destDir)
	if err == nil {
		t.Fatal("expected entry error, got nil")
	}
}

func TestExtractTarEntry_Errors(t *testing.T) {
	t.Run("mkdirall error", func(t *testing.T) {
		blocker := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(blocker, []byte("x"), 0644); err != nil {
			t.Fatalf("writing blocker: %v", err)
		}
		hdr := &tar.Header{Typeflag: tar.TypeReg, Mode: 0644, Size: 0}
		target := filepath.Join(blocker, "child", "leaf")
		err := extractTarEntry(hdr, tar.NewReader(bytes.NewReader(nil)), target)
		if err == nil {
			t.Fatal("expected MkdirAll error, got nil")
		}
	})

	t.Run("openfile error", func(t *testing.T) {
		destDir := t.TempDir()
		// target is an existing directory, so OpenFile fails.
		target := filepath.Join(destDir, "adir")
		if err := os.MkdirAll(target, 0755); err != nil {
			t.Fatalf("creating dir: %v", err)
		}
		hdr := &tar.Header{Typeflag: tar.TypeReg, Mode: 0644, Size: 0}
		err := extractTarEntry(hdr, tar.NewReader(bytes.NewReader(nil)), target)
		if err == nil {
			t.Fatal("expected OpenFile error, got nil")
		}
	})

	t.Run("copy error truncated", func(t *testing.T) {
		// Build a valid tar with a reg file, then truncate the data so
		// io.Copy hits an unexpected EOF while extracting.
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		if err := tw.WriteHeader(&tar.Header{Name: "f", Mode: 0644, Size: 2000, Typeflag: tar.TypeReg}); err != nil {
			t.Fatalf("writing header: %v", err)
		}
		if _, err := tw.Write(make([]byte, 2000)); err != nil {
			t.Fatalf("writing body: %v", err)
		}
		if err := tw.Close(); err != nil {
			t.Fatalf("closing tar: %v", err)
		}
		raw := buf.Bytes()
		truncated := raw[:512+100] // header block + partial data

		tr := tar.NewReader(bytes.NewReader(truncated))
		hdr, err := tr.Next()
		if err != nil {
			t.Fatalf("reading header: %v", err)
		}
		target := filepath.Join(t.TempDir(), "out")
		err = extractTarEntry(hdr, tr, target)
		if err == nil {
			t.Fatal("expected copy error from truncated data, got nil")
		}
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("expected ErrUnexpectedEOF, got %v", err)
		}
	})
}

// ---------------------------------------------------------------------------
// copyDir / copyFile error branches
// ---------------------------------------------------------------------------

func TestCopyDir_WalkError(t *testing.T) {
	err := copyDir(filepath.Join(t.TempDir(), "does-not-exist"), t.TempDir())
	if err == nil {
		t.Fatal("expected walk error for nonexistent source, got nil")
	}
}

func TestCopyDir_SkipsNonRegularFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("named pipes are Unix-specific")
	}
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "dst")

	// A regular file that should be copied.
	if err := os.WriteFile(filepath.Join(src, "keep.txt"), []byte("hi"), 0644); err != nil {
		t.Fatalf("writing regular file: %v", err)
	}
	// A FIFO (non-regular, non-dir, non-symlink) that should be skipped.
	fifo := filepath.Join(src, "pipe")
	if err := mkfifo(t, fifo); err != nil {
		t.Skipf("mkfifo unsupported: %v", err)
	}

	if err := copyDir(src, dst); err != nil {
		t.Fatalf("copyDir returned error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "keep.txt")); err != nil {
		t.Errorf("regular file was not copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "pipe")); !os.IsNotExist(err) {
		t.Errorf("expected FIFO to be skipped, stat err = %v", err)
	}
}

func TestCopyFile_CopyError(t *testing.T) {
	// Opening a directory as the source succeeds, but io.Copy from it fails.
	srcDir := t.TempDir()
	dst := filepath.Join(t.TempDir(), "out")
	err := copyFile(srcDir, dst, 0644)
	if err == nil {
		t.Fatal("expected copy error when source is a directory, got nil")
	}
}
