package updater

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// ---------- helpers ----------

// stubOSExecutable replaces the osExecutable seam for the duration of a test.
func stubOSExecutable(t *testing.T, path string) {
	t.Helper()
	orig := osExecutable
	osExecutable = func() (string, error) { return path, nil }
	t.Cleanup(func() { osExecutable = orig })
}

// fakeInstall creates a stand-in for the running binary inside dir and points
// the osExecutable seam at it. The file must really exist because
// resolveExecutable resolves it with filepath.EvalSymlinks.
func fakeInstall(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "gol")
	if err := os.WriteFile(path, []byte("original binary"), 0755); err != nil {
		t.Fatal(err)
	}
	stubOSExecutable(t, path)
	return path
}

// stubOSExecutableErr makes the osExecutable seam fail.
func stubOSExecutableErr(t *testing.T, err error) {
	t.Helper()
	orig := osExecutable
	osExecutable = func() (string, error) { return "", err }
	t.Cleanup(func() { osExecutable = orig })
}

// callRecorder records the ordered sequence of side effects performed by
// downloadRelease, so tests can assert *what* happened and in *what order*.
type callRecorder struct {
	seq  []string
	argv [][]string
}

// recordPassthrough stubs runCommandPassthrough, capturing name and argv.
func (c *callRecorder) recordPassthrough(t *testing.T, err error) {
	t.Helper()
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		c.seq = append(c.seq, name+" "+strings.Join(args, " "))
		c.argv = append(c.argv, append([]string{name}, args...))
		return err
	})
}

// stagedDownload stubs runCommandPassthrough with a faithful stand-in for
// `gh release download`: it writes the requested asset into the directory
// named by -D, exactly as gh would, so the caller's staging and rename logic
// operates on a file that really exists.
func stagedDownload(t *testing.T, content string) *callRecorder {
	t.Helper()
	rec := &callRecorder{}
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		rec.seq = append(rec.seq, name+" "+strings.Join(args, " "))
		rec.argv = append(rec.argv, append([]string{name}, args...))
		dir := argValue(args, "-D")
		if dir == "" {
			return nil
		}
		return os.WriteFile(filepath.Join(dir, binaryPattern()), []byte(content), 0600)
	})
	return rec
}

// argValue returns the value following flag in args, or "" when absent.
func argValue(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// systemExecutablePath returns an existing path under /usr/ so that
// resolveExecutable (which calls filepath.EvalSymlinks) succeeds and
// needsSudo reports true. Nothing is ever written to it.
func systemExecutablePath(t *testing.T) string {
	t.Helper()
	for _, p := range []string{"/usr/bin/env", "/usr/bin/true", "/usr/local/bin/env"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	t.Skip("no existing executable under /usr/ to stand in for a system install")
	return ""
}

// ---------- downloadRelease: gh argv ----------

// TestDownloadRelease_GhArgvIsExact pins the full argument vector handed to
// `gh release download`.
//
// The pre-existing suite stubbed runCommandPassthrough with a function that
// discarded its arguments, so the download flags were executed but never
// asserted: dropping --clobber, widening -p to "*", or pointing -D somewhere
// else all passed. This asserts the vector exactly.
func TestDownloadRelease_GhArgvIsExact(t *testing.T) {
	attestEverything(t)
	if runtime.GOOS == osWindows {
		t.Skip("argv differs on windows")
	}

	tests := []struct {
		name string
		tag  string
	}{
		{name: "release tag", tag: "v3.2.0"},
		{name: "prerelease tag", tag: "4.2.0-alpha.5"},
		{name: "downgrade tag", tag: "3.0.0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			fakeInstall(t, dir)

			staging := filepath.Join(dir, "staging")
			if err := os.Mkdir(staging, 0755); err != nil {
				t.Fatal(err)
			}
			stubMkdirTemp(t, staging)
			noopChmodFile(t)

			rec := stagedDownload(t, "new binary")

			if err := downloadRelease(tt.tag); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(rec.argv) != 1 {
				t.Fatalf("expected exactly 1 command, got %d: %v", len(rec.argv), rec.seq)
			}

			// -D names the staging directory, never the install directory.
			// Downloading straight into the install directory is what made a
			// failed transfer destructive.
			want := []string{
				"gh", "release", "download", tt.tag,
				"--repo", repo,
				"-p", binaryPattern(),
				"-D", staging,
				"--clobber",
			}
			if !reflect.DeepEqual(rec.argv[0], want) {
				t.Errorf("gh argv mismatch\n got: %v\nwant: %v", rec.argv[0], want)
			}
		})
	}
}

// ---------- downloadRelease: ordering and the survival guarantee ----------

// TestDownloadRelease_ReplacesBinaryWithoutEverRemovingIt pins the ordering of
// the side effects on the non-sudo path.
//
// The binary is staged and moved into place with a single rename, so the
// install path is only ever written by that rename. Nothing unlinks the
// running binary, which is what previously opened a window with no binary at
// all. This asserts the end state a user cares about: the new contents are in
// place, executable, and no staging debris is left behind.
func TestDownloadRelease_ReplacesBinaryWithoutEverRemovingIt(t *testing.T) {
	attestEverything(t)
	if runtime.GOOS == osWindows {
		t.Skip("permissions are not asserted on windows")
	}

	dir := t.TempDir()
	execPath := fakeInstall(t, dir)

	stagedDownload(t, "new binary")

	if err := downloadRelease("v3.2.0"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got, err := os.ReadFile(execPath)
	if err != nil {
		t.Fatalf("the installed binary must exist after a successful update: %v", err)
	}
	if string(got) != "new binary" {
		t.Errorf("installed binary content = %q, want %q", got, "new binary")
	}

	info, err := os.Stat(execPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	// The chmod happens while staged, so the file is executable at the instant
	// it becomes visible at its final path -- never present-but-unusable.
	if info.Mode().Perm() != 0755 {
		t.Errorf("installed binary mode = %04o, want 0755", info.Mode().Perm())
	}

	assertNoStagingLeftovers(t, dir)
}

// assertNoStagingLeftovers fails when a staging directory survives the call.
func assertNoStagingLeftovers(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), stagingPrefix) {
			t.Errorf("staging directory %q was left behind in %s", e.Name(), dir)
		}
	}
}

// TestDownloadRelease_FailureLeavesOriginalBinaryIntact proves the guarantee
// that replaced the brick window.
//
// This is the fault-injection test the fix exists for. Each case fails the
// update at a different point *after* the old code would already have unlinked
// the running binary, and asserts the original is still present, unmodified
// and executable. A rollback path that has never run is indistinguishable from
// one that cannot run, so every stage that can fail is failed here on purpose.
//
// It supersedes a characterisation test that asserted the opposite -- that the
// binary was gone -- which existed to make this change deliberate and visible
// rather than silent.
func TestDownloadRelease_FailureLeavesOriginalBinaryIntact(t *testing.T) {
	attestEverything(t)
	if runtime.GOOS == osWindows {
		t.Skip("permissions are not asserted on windows")
	}

	tests := []struct {
		name    string
		inject  func(t *testing.T, dir string)
		wantErr string
	}{
		{
			name: "staging directory cannot be created",
			inject: func(t *testing.T, _ string) {
				stubMkdirTempErr(t, fmt.Errorf("no space left on device"))
				stagedDownload(t, "new binary")
			},
			wantErr: "could not create a staging directory",
		},
		{
			name: "download fails midway",
			inject: func(t *testing.T, _ string) {
				stubRunCommandPassthrough(t, func(string, ...string) error {
					return fmt.Errorf("gh: network unreachable")
				})
			},
			wantErr: "network unreachable",
		},
		{
			name: "downloaded asset is missing",
			inject: func(t *testing.T, _ string) {
				// gh "succeeds" but writes nothing, the shape of a truncated
				// or empty transfer. The chmod of the staged file catches it
				// first, which is the point: it is caught while still in
				// staging, so the move is never reached.
				stubRunCommandPassthrough(t, func(string, ...string) error { return nil })
			},
			wantErr: "could not set executable permission",
		},
		{
			name: "chmod of the staged binary fails",
			inject: func(t *testing.T, _ string) {
				stagedDownload(t, "new binary")
				stubChmodFile(t, func(string, os.FileMode) error {
					return fmt.Errorf("operation not permitted")
				})
			},
			wantErr: "could not set executable permission",
		},
		{
			name: "the final rename fails",
			inject: func(t *testing.T, _ string) {
				stagedDownload(t, "new binary")
				stubRename(t, func(string, string) error {
					return fmt.Errorf("invalid cross-device link")
				})
			},
			wantErr: "could not move the downloaded binary into place",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			execPath := fakeInstall(t, dir)
			tt.inject(t, dir)

			err := downloadRelease("v3.2.0")
			if err == nil {
				t.Fatal("expected the failure to be reported")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q does not contain %q", err, tt.wantErr)
			}
			// The whole point of the fix: the user is told they can re-run.
			if !strings.Contains(err.Error(), "still runnable") {
				t.Errorf("failure message must state that the existing binary survives, got: %v", err)
			}

			got, readErr := os.ReadFile(execPath)
			if readErr != nil {
				t.Fatalf("the original binary must survive a failed update, but it is gone: %v", readErr)
			}
			if string(got) != "original binary" {
				t.Errorf("original binary was modified: content = %q", got)
			}
			info, statErr := os.Stat(execPath)
			if statErr != nil {
				t.Fatalf("stat: %v", statErr)
			}
			if info.Mode().Perm()&0111 == 0 {
				t.Errorf("original binary is no longer executable: mode %04o", info.Mode().Perm())
			}

			assertNoStagingLeftovers(t, dir)
		})
	}
}

// ---------- downloadRelease: install-strategy dispatch ----------

// TestDownloadRelease_DispatchesOnInstallDir asserts which of the two install
// strategies downloadRelease picks.
//
// This is the safety-critical branch: a system install must take the
// temp-download + `sudo install` path, which replaces the binary atomically
// and never leaves the user without one. A user-owned install takes the
// unlink-then-download path. needsSudo was unit-tested in isolation, but
// nothing proved downloadRelease actually dispatched on it.
func TestDownloadRelease_DispatchesOnInstallDir(t *testing.T) {
	attestEverything(t)
	if runtime.GOOS == osWindows {
		t.Skip("sudo dispatch does not apply on windows")
	}

	t.Run("system dir uses sudo and never writes directly", func(t *testing.T) {
		sysPath := systemExecutablePath(t)

		stubOSExecutable(t, sysPath)
		noopChmodFile(t)
		stubMkdirTemp(t, t.TempDir())
		t.Setenv("USER", "testuser")

		var rec callRecorder
		rec.recordPassthrough(t, nil)

		if err := downloadRelease("v3.2.0"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if len(rec.seq) != 3 {
			t.Fatalf("expected download + install + move, got %v", rec.seq)
		}
		if !strings.HasPrefix(rec.seq[0], "gh release download") {
			t.Errorf("first effect should be the download, got %q", rec.seq[0])
		}
		if !strings.HasPrefix(rec.seq[1], "sudo install ") {
			t.Errorf("a system install must be staged with `sudo install`, got %q", rec.seq[1])
		}
		if !strings.HasPrefix(rec.seq[2], "sudo mv -f ") {
			t.Errorf("a system install must be placed with an atomic move, got %q", rec.seq[2])
		}
	})

	t.Run("user dir stages and renames without escalating", func(t *testing.T) {
		dir := t.TempDir()
		fakeInstall(t, dir)

		rec := stagedDownload(t, "new binary")

		if err := downloadRelease("v3.2.0"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if len(rec.seq) != 1 {
			t.Fatalf("expected exactly the download, got %v", rec.seq)
		}
		for _, c := range rec.seq {
			if strings.HasPrefix(c, "sudo ") {
				t.Errorf("a user-owned install must not escalate, saw %q", c)
			}
		}
	})
}

// TestDownloadRelease_ExecutablePathError covers the error path unlocked by
// the osExecutable seam: if we cannot determine where we are installed, the
// update must abort before anything is unlinked or downloaded.
func TestDownloadRelease_ExecutablePathError(t *testing.T) {
	stubOSExecutableErr(t, fmt.Errorf("readlink /proc/self/exe: permission denied"))

	var rec callRecorder
	rec.recordPassthrough(t, nil)

	err := downloadRelease("v3.2.0")
	if err == nil {
		t.Fatal("expected an error when the executable path cannot be resolved")
	}
	if !strings.Contains(err.Error(), "could not determine executable path") {
		t.Errorf("unexpected error text: %v", err)
	}
	if len(rec.seq) != 0 {
		t.Errorf("nothing must be staged or downloaded when the path is unknown, got %v", rec.seq)
	}
}

// ---------- downloadReleaseWithSudo: ownership ----------

// stubMkdirTemp replaces the osMkdirTemp seam, returning a fixed directory.
func stubMkdirTemp(t *testing.T, dir string) {
	t.Helper()
	orig := osMkdirTemp
	osMkdirTemp = func(string, string) (string, error) { return dir, nil }
	t.Cleanup(func() { osMkdirTemp = orig })
}

// stubMkdirTempErr makes staging-directory creation fail.
func stubMkdirTempErr(t *testing.T, err error) {
	t.Helper()
	orig := osMkdirTemp
	osMkdirTemp = func(string, string) (string, error) { return "", err }
	t.Cleanup(func() { osMkdirTemp = orig })
}

// TestDownloadReleaseWithSudo_InstallOwnership pins who ends up owning the
// installed binary, and that the destination is only ever changed by a move.
//
// When USER is empty the updater falls back to "root", which makes the
// installed binary root-owned. That fallback was uncovered, and it is a
// privilege decision rather than an incidental default, so it is asserted
// explicitly. Both cases assert the *effective* -o/-g values.
//
// The install writes to a sibling temporary name rather than to the real path:
// `install` truncates and copies, so installing straight over the destination
// could leave a partial binary if the copy failed. The rename that follows
// cannot be observed half-done.
func TestDownloadReleaseWithSudo_InstallOwnership(t *testing.T) {
	attestEverything(t)
	if runtime.GOOS == osWindows {
		t.Skip("sudo install does not apply on windows")
	}

	tests := []struct {
		name      string
		user      string
		wantOwner string
	}{
		{name: "USER set installs as that user", user: "testuser", wantOwner: "testuser"},
		{name: "USER empty falls back to root", user: "", wantOwner: "root"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			stubMkdirTemp(t, tmpDir)
			t.Setenv("USER", tt.user)

			var rec callRecorder
			rec.recordPassthrough(t, nil)

			err := downloadReleaseWithSudo("v3.2.0", "/usr/bin/gol", "/usr/bin", "gol")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(rec.argv) != 3 {
				t.Fatalf("expected download + install + move, got %v", rec.seq)
			}

			staged := filepath.Join("/usr/bin", ".gol.new")
			dst := filepath.Join("/usr/bin", "gol")

			wantInstall := []string{
				"sudo", "install", "-m", "755",
				"-o", tt.wantOwner, "-g", tt.wantOwner,
				filepath.Join(tmpDir, "gol"),
				staged,
			}
			if !reflect.DeepEqual(rec.argv[1], wantInstall) {
				t.Errorf("sudo install argv mismatch\n got: %v\nwant: %v", rec.argv[1], wantInstall)
			}

			wantMove := []string{"sudo", "mv", "-f", staged, dst}
			if !reflect.DeepEqual(rec.argv[2], wantMove) {
				t.Errorf("sudo mv argv mismatch\n got: %v\nwant: %v", rec.argv[2], wantMove)
			}
		})
	}
}

// TestDownloadReleaseWithSudo_StagingFailureReportsSurvival asserts that when
// the privileged staging step fails, the message says the install survived.
// The staged name is a sibling of the destination, so a reader needs telling
// which of the two paths the error refers to.
func TestDownloadReleaseWithSudo_StagingFailureReportsSurvival(t *testing.T) {
	attestEverything(t)
	if runtime.GOOS == osWindows {
		t.Skip("sudo install does not apply on windows")
	}

	stubMkdirTemp(t, t.TempDir())
	t.Setenv("USER", "testuser")

	calls := 0
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		calls++
		if name == "sudo" {
			return fmt.Errorf("sudo: a password is required")
		}
		return nil
	})

	err := downloadReleaseWithSudo("v3.2.0", "/usr/bin/gol", "/usr/bin", "gol")
	if err == nil {
		t.Fatal("expected the staging failure to be reported")
	}
	if !strings.Contains(err.Error(), "still runnable") {
		t.Errorf("failure message must state that the existing binary survives, got: %v", err)
	}
	// The move must not be attempted once staging failed.
	if calls != 2 {
		t.Errorf("expected download + failed install only, got %d commands", calls)
	}
}

// TestDownloadReleaseWithSudo_MoveFailureNamesTheLeftoverCopy covers the last
// failure point on the privileged path: staging succeeded, so a fully-formed
// binary exists under a dotted sibling name, and only the rename into place
// failed.
//
// This is the one failure whose message has to carry two paths. The install
// is intact at its old path, but a complete copy is also sitting in a system
// directory under a name the user never chose and will not find by accident.
// Reporting only the destination would leave that copy stranded, so the test
// asserts both paths appear rather than merely asserting an error occurred.
func TestDownloadReleaseWithSudo_MoveFailureNamesTheLeftoverCopy(t *testing.T) {
	attestEverything(t)
	if runtime.GOOS == osWindows {
		t.Skip("sudo install does not apply on windows")
	}

	stubMkdirTemp(t, t.TempDir())
	t.Setenv("USER", "testuser")

	targetDir := "/usr/bin"
	dst := filepath.Join(targetDir, "gol")
	staged := filepath.Join(targetDir, ".gol.new")

	calls := 0
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		calls++
		if name == "sudo" && len(args) > 0 && args[0] == "mv" {
			return fmt.Errorf("mv: cannot move: Read-only file system")
		}
		return nil
	})

	err := downloadReleaseWithSudo("v3.2.0", dst, targetDir, "gol")
	if err == nil {
		t.Fatal("expected the failed move to be reported")
	}
	if calls != 3 {
		t.Fatalf("expected download, install and the failing move, got %d commands", calls)
	}
	for _, want := range []string{dst, staged, "still runnable"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("move failure must mention %q so the user can recover, got: %v", want, err)
		}
	}
}

// ---------- abort-before-side-effects paths ----------

// TestDownloadReleaseWithSudo_TempDirError asserts that when the staging
// directory cannot be created the update aborts *before* running anything.
// The system path's whole safety property is that the installed binary is
// only touched by the final `sudo install`, so a failure this early must
// leave no trace.
func TestDownloadReleaseWithSudo_TempDirError(t *testing.T) {
	if runtime.GOOS == osWindows {
		t.Skip("sudo install does not apply on windows")
	}

	orig := osMkdirTemp
	osMkdirTemp = func(string, string) (string, error) {
		return "", fmt.Errorf("no space left on device")
	}
	t.Cleanup(func() { osMkdirTemp = orig })

	var rec callRecorder
	rec.recordPassthrough(t, nil)

	err := downloadReleaseWithSudo("v3.2.0", "/usr/bin/gol", "/usr/bin", "gol")
	if err == nil {
		t.Fatal("expected an error when the staging directory cannot be created")
	}
	if !strings.Contains(err.Error(), "could not create temp directory") {
		t.Errorf("unexpected error text: %v", err)
	}
	if len(rec.seq) != 0 {
		t.Errorf("nothing must run when staging fails, got %v", rec.seq)
	}
}

// TestRegenerateCompletion_UnresolvableExecutableWritesNothing covers the
// path unlocked by the osExecutable seam.
//
// Completion regeneration runs after the binary has already been replaced, so
// it must degrade quietly: if the executable cannot be resolved it must skip
// without invoking anything and without leaving a truncated or empty
// completion file that would break the user's shell.
func TestRegenerateCompletion_UnresolvableExecutableWritesNothing(t *testing.T) {
	resetConfig(t)

	dest := filepath.Join(t.TempDir(), "comp", "gol.bash")
	viper.Set("completion-file", dest)

	stubOSExecutableErr(t, fmt.Errorf("readlink /proc/self/exe: permission denied"))

	called := false
	orig := runCompletionCommand
	runCompletionCommand = func(string, ...string) ([]byte, error) {
		called = true
		return []byte(testCompletion), nil
	}
	t.Cleanup(func() { runCompletionCommand = orig })

	regenerateCompletion()

	if called {
		t.Error("completion generation must not run when the executable is unresolvable")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Errorf("expected no completion file at %q, stat err: %v", dest, err)
	}
}
