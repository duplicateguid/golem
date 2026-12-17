//go:build unix

package config

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/spf13/viper"
)

var lastCheck = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// pluginLockName is spelled out rather than built from the constants: it is what
// the golem-cluster plugin locks, so the two cannot drift apart unnoticed.
const pluginLockName = "config.yaml.lock"

// holdPluginLock takes dir's config lock the way the plugin does.
func holdPluginLock(t *testing.T, dir string) (release func()) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, pluginLockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	release = sync.OnceFunc(func() { _ = f.Close() })
	t.Cleanup(release)
	return release
}

// Every writer of config.yaml must wait for a holder of the lock.
func TestWritersWaitForThePluginLock(t *testing.T) {
	writers := map[string]func() error{
		"add helm":      addRemote,
		"add docker":    func() error { return AddDockerRemote("d", DockerRemoteConfig{URL: remoteURL}) },
		"remove helm":   func() error { return RemoveHelmRemote("old") },
		"remove docker": func() error { return RemoveDockerRemote("old") },
		"update check":  func() error { SetLastUpdateCheck(lastCheck); return nil },
		"migration": func() error {
			persistMigratedCompletionFile(filepath.Join(configDir, "moved"))
			return nil
		},
	}
	const before = "remotes:\n  helm:\n    old:\n      url: u\n  docker:\n    old:\n      url: u\n"
	for name, write := range writers {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeRaw(t, dir, before, 0o644)
			loadDir(t, dir)
			release := holdPluginLock(t, dir)
			busy := observeBusy(t)

			done := make(chan error, 1)
			go func() { done <- write() }()
			select {
			case <-busy:
			case err := <-done:
				t.Fatalf("the write did not wait for the lock: %v", err)
			}
			if got := readRaw(t, path); got != before {
				t.Errorf("written while the lock was held:\n%s", got)
			}
			release()
			if err := <-done; err != nil {
				t.Fatalf("write after release = %v", err)
			}
			if readRaw(t, path) == before {
				t.Error("nothing was written after the release")
			}
		})
	}
}

// observeBusy returns a channel closed the first time the lock is found taken.
func observeBusy(t *testing.T) <-chan struct{} {
	t.Helper()
	busy := make(chan struct{})
	signal := sync.OnceFunc(func() { close(busy) })
	orig := tryLockFn
	t.Cleanup(func() { tryLockFn = orig })
	tryLockFn = func(f *os.File) (bool, error) {
		locked, err := orig(f)
		if !locked {
			signal()
		}
		return locked, err
	}
	return busy
}

func TestWriteGivesUpOnAHeldLock(t *testing.T) {
	dir := t.TempDir()
	path := writeRaw(t, dir, handWritten, 0o644)
	loadDir(t, dir)
	holdPluginLock(t, dir)
	orig := lockWait
	t.Cleanup(func() { lockWait = orig })
	lockWait = 2 * lockPoll

	if err := addRemote(); !errors.Is(err, errLockBusy) {
		t.Fatalf("AddHelmRemote() = %v, want errLockBusy", err)
	}
	if got := readRaw(t, path); got != handWritten {
		t.Errorf("written without the lock:\n%s", got)
	}
}

// A file that appears while a new one is being staged, from a writer that takes
// no lock, is kept. Changing ownership happens between the two, so it is where
// the test slips the file in.
func TestWrite_DoesNotReplaceAFileThatAppeared(t *testing.T) {
	dir := t.TempDir()
	loadDir(t, dir)
	path := filepath.Join(dir, configFileName)
	orig := chownFn
	t.Cleanup(func() { chownFn = orig })
	chownFn = func(name string, _, _ int) error {
		if filepath.Base(name) != pluginLockName {
			writeRaw(t, dir, handWritten, 0o644)
		}
		return nil
	}

	if err := EnsureConfigFile(); !errors.Is(err, os.ErrExist) {
		t.Fatalf("EnsureConfigFile() = %v, want os.ErrExist", err)
	}
	if got := readRaw(t, path); got != handWritten {
		t.Errorf("the other writer's file was replaced:\n%s", got)
	}
	assertOnly(t, dir, configFileName, pluginLockName)
}

func TestWriteKeepsTheOwner(t *testing.T) {
	dir := t.TempDir()
	writeRaw(t, dir, handWritten, 0o644)
	loadDir(t, dir)
	owners := map[string]int{}
	orig := chownFn
	t.Cleanup(func() { chownFn = orig })
	chownFn = func(name string, uid, _ int) error {
		owners[filepath.Ext(name)] = uid
		return nil
	}

	if err := addRemote(); err != nil {
		t.Fatalf("AddHelmRemote() = %v", err)
	}
	for _, ext := range []string{".lock", ".yaml"} {
		if uid, ok := owners[ext]; !ok || uid != os.Getuid() {
			t.Errorf("owner of the %s file = %d, %v, want %d", ext, uid, ok, os.Getuid())
		}
	}
	keepOwner(dir, filepath.Join(dir, "missing")) // nothing to copy from
	if viper.ConfigFileUsed() == "" {
		t.Error("viper lost its file")
	}
}
