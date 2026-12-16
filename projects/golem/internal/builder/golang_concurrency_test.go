package builder

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// This file covers concurrent builds: two builds of the same project share
// <projectDir>/artifacts, each wipes it on startup, and the loser reports
// success with a platform's binary missing.

// goFixture writes a minimal Go module and returns its directory.
func goFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeGoFixtureFiles(t, dir)
	return dir
}

// writeGoFixtureFiles writes go.mod and main.go into dir.
func writeGoFixtureFiles(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/app\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
}

// slowStubRunner is a fakeRunner that produces the requested output binary and
// then pauses, holding the staging directory open long enough for a peer build
// to reach its own wipe.
//
// The pause is what makes this test able to fail. A race reproduced by "run it
// and hope" proves nothing when it passes; forcing the destructive interleaving
// makes the pre-fix failure deterministic on every run.
type slowStubRunner struct {
	mu    sync.Mutex
	calls int
	pause time.Duration
}

func (r *slowStubRunner) RunCmd(_ string, cmd *exec.Cmd) error {
	r.mu.Lock()
	r.calls++
	r.mu.Unlock()
	createStubOutput(cmd)
	time.Sleep(r.pause)
	return nil
}

// TestBuildGoExecutable_ConcurrentSameProjectKeepsEveryPlatform is the
// reproducer: two builds of one project, addressed to different --artifact-dir
// values, must both deliver every requested platform.
//
// Before the staging lock this fails on the linux/amd64 binary: build B's
// prepareBuildDir wipes the shared staging directory after A has compiled into
// it, and A then relocates whatever survived — which is only the .exe — and
// exits 0.
func TestBuildGoExecutable_ConcurrentSameProjectKeepsEveryPlatform(t *testing.T) {
	project := goFixture(t)
	outA := filepath.Join(t.TempDir(), "out-a")
	outB := filepath.Join(t.TempDir(), "out-b")

	orig := Runner
	t.Cleanup(func() { Runner = orig })
	Runner = &slowStubRunner{pause: 40 * time.Millisecond}

	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, out := range []string{outA, outB} {
		wg.Add(1)
		go func(idx int, artifactDir string) {
			defer wg.Done()
			errs[idx] = BuildGoProject(GoBuildOptions{
				ProjectDir:     project,
				BinaryName:     "app",
				ArtifactDir:    artifactDir,
				SkipValidation: true,
				Semver:         "1.2.3",
			})
		}(i, out)
	}
	wg.Wait()

	// Both signals are reported rather than fataling on the first: the race has
	// two manifestations — a loud relocation error when the wipe lands between
	// read and rename, and the reported symptom of exit 0 with a platform
	// missing — and which one appears is itself a matter of timing.
	for i, err := range errs {
		if err != nil {
			t.Errorf("build %d returned an error: %v", i, err)
		}
	}
	for _, dir := range []string{outA, outB} {
		assertHasBinaries(t, dir, "app", "app.exe")
	}
}

// assertHasBinaries fails when any named file is missing from dir, listing what
// is actually there so a failure names the platform that was lost.
func assertHasBinaries(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s is missing %s; directory contains %v", dir, name, dirNamesFor(t, dir))
		}
	}
}

// dirNamesFor lists a directory's entries for failure messages.
func dirNamesFor(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{"<unreadable: " + err.Error() + ">"}
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// TestBuildDirLock_DifferentProjectsDoNotContend pins the constraint that keeps
// the fix from being a regression: the build pipeline builds distinct projects
// concurrently on purpose, so two different staging directories must take two
// different locks. A lock that serialised the whole builder would fix the race by
// making every parallel build sequential.
func TestBuildDirLock_DifferentProjectsDoNotContend(t *testing.T) {
	dirA := filepath.Join(t.TempDir(), "projects", "alpha", "artifacts")
	dirB := filepath.Join(t.TempDir(), "projects", "beta", "artifacts")

	if buildDirLockPath(dirA) == buildDirLockPath(dirB) {
		t.Fatalf("different projects share a lock path: %s", buildDirLockPath(dirA))
	}

	lockA, err := lockBuildDir(dirA)
	if err != nil {
		t.Fatalf("locking %s: %v", dirA, err)
	}
	defer lockA.release()

	// Holding A's lock must not delay B's. A short timeout makes a regression
	// here a failure rather than a slow pass.
	defer stubGuard(&goBuildLockTimeout, 2*time.Second)()
	lockB, err := lockBuildDir(dirB)
	if err != nil {
		t.Fatalf("a second project could not lock while another was held: %v", err)
	}
	lockB.release()
}

// TestBuildDirLock_SameDirIsExclusive covers the lock's core contract, including
// that the same relative and absolute spelling of one directory map to one lock.
func TestBuildDirLock_SameDirIsExclusive(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "artifacts")

	held, err := lockBuildDir(dir)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}

	defer stubGuard(&goBuildLockTimeout, 150*time.Millisecond)()
	defer stubGuard(&goBuildLockPoll, 10*time.Millisecond)()

	_, err = lockBuildDir(dir)
	if err == nil {
		t.Fatal("second acquire succeeded while the lock was held")
	}
	if !strings.Contains(err.Error(), dir) {
		t.Errorf("timeout error = %v, want it to name %s", err, dir)
	}

	held.release()
	again, err := lockBuildDir(dir)
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	again.release()
}

// TestBuildDirLock_ReclaimsLockOfDeadHolder covers the crash path: a build killed
// mid-flight leaves its lock file behind, and a project must not become
// permanently unbuildable because of it.
func TestBuildDirLock_ReclaimsLockOfDeadHolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "artifacts")

	held, err := lockBuildDir(dir)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	// Deliberately do not release: simulate the holder dying.
	path := held.path

	defer stubGuard(&processAlive, func(int) bool { return false })()
	defer stubGuard(&goBuildLockTimeout, time.Second)()
	defer stubGuard(&goBuildLockPoll, 10*time.Millisecond)()

	reclaimed, err := lockBuildDir(dir)
	if err != nil {
		t.Fatalf("stale lock was not reclaimed: %v", err)
	}
	reclaimed.release()

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("lock file %s still present after release", path)
	}
}

// TestAssertPlatformArtifacts is the post-condition that is the more
// important half: a build that delivers fewer binaries than it was asked for is
// not a success, whatever destroyed them.
func TestAssertPlatformArtifacts(t *testing.T) {
	linux := GoPlatform{OS: goosLinux, Arch: goarchAMD64}
	windows := GoPlatform{OS: goosWindows, Arch: goarchAMD64}
	darwin := GoPlatform{OS: "darwin", Arch: "arm64"}

	tests := []struct {
		name      string
		present   []string
		platforms []GoPlatform
		wantErr   bool
		// wantMentions are substrings the error must contain, so a passing
		// case cannot be satisfied by an error about something else.
		wantMentions []string
	}{
		{
			name:      "every requested platform present",
			present:   []string{"app", "app.exe"},
			platforms: []GoPlatform{linux, windows},
		},
		{
			name:         "the reported failure: linux binary destroyed, exe survives",
			present:      []string{"app.exe"},
			platforms:    []GoPlatform{linux, windows},
			wantErr:      true,
			wantMentions: []string{"1 of 2", "linux/amd64", "app"},
		},
		{
			name:         "nothing produced at all",
			present:      nil,
			platforms:    []GoPlatform{linux, windows},
			wantErr:      true,
			wantMentions: []string{"2 of 2", "linux/amd64", "windows/amd64"},
		},
		{
			name:         "extra platform missing its suffixed binary",
			present:      []string{"app", "app.exe"},
			platforms:    []GoPlatform{linux, windows, darwin},
			wantErr:      true,
			wantMentions: []string{"1 of 3", "darwin/arm64", "app-darwin-arm64"},
		},
		{
			name:      "no platforms requested is vacuously complete",
			present:   nil,
			platforms: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, name := range tt.present {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
					t.Fatalf("write %s: %v", name, err)
				}
			}

			err := assertPlatformArtifacts(dir, "app", tt.platforms)
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			for _, want := range tt.wantMentions {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want it to mention %q", err, want)
				}
			}
		})
	}
}

// TestBuildGoExecutable_IncompleteOutputIsNotSuccess proves the post-condition
// is wired into the build, not merely testable in isolation: a compiler that
// silently produces nothing must not yield exit 0.
func TestBuildGoExecutable_IncompleteOutputIsNotSuccess(t *testing.T) {
	project := goFixture(t)
	out := filepath.Join(t.TempDir(), "out")

	orig := Runner
	t.Cleanup(func() { Runner = orig })
	// A runner that records the command and writes nothing — the shape every
	// Go-build unit test used before, and the reason none of them noticed.
	Runner = &silentRunner{}

	err := BuildGoProject(GoBuildOptions{
		ProjectDir:     project,
		BinaryName:     "app",
		ArtifactDir:    out,
		SkipValidation: true,
		Semver:         "1.2.3",
	})
	if err == nil {
		t.Fatal("a build that produced no binaries reported success")
	}
	if !strings.Contains(err.Error(), "requested platforms") {
		t.Errorf("error = %v, want the incomplete-artifact post-condition", err)
	}
}

// silentRunner accepts every command and produces nothing.
type silentRunner struct{}

func (silentRunner) RunCmd(string, *exec.Cmd) error { return nil }

// TestBuildDirLock_ReleaseOfNilIsSafe covers the deferred-release path taken
// when acquisition itself failed.
func TestBuildDirLock_ReleaseOfNilIsSafe(t *testing.T) {
	var l *buildDirLock
	l.release()
}

// TestBuildDirLock_HolderAliveOnUnreadableLock pins the conservative choice: a
// lock file we cannot account for is treated as held, because waiting is
// cheaper than the corruption stealing it would risk.
func TestBuildDirLock_HolderAliveOnUnreadableLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "garbage.lock")
	if err := os.WriteFile(path, []byte("not-a-pid"), 0o644); err != nil {
		t.Fatalf("write lock: %v", err)
	}
	if !holderAlive(path) {
		t.Error("an unparseable lock file was treated as free")
	}
	if !holderAlive(filepath.Join(dir, "absent.lock")) {
		t.Error("an unreadable lock file was treated as free")
	}
	if !errors.Is(errLockHeld, errLockHeld) {
		t.Error("errLockHeld does not match itself")
	}
}
