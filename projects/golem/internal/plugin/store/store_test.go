package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const testManifest = "name: " + pluginA + "\nversion: " + version1 + "\ncommand: ./bin/run\n"

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), storeDirName))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestValidateNameAndVersion(t *testing.T) {
	tests := []struct {
		value       string
		nameOK      bool
		versionOK   bool
		description string
	}{
		{"tools", true, true, "plain"},
		{"My_Tool", true, true, "an older, looser name"},
		{"1.2.3+build", false, true, "plus only in a version"},
		{"..", false, false, "parent"},
		{"a/b", false, false, "separator"},
		{".hidden", false, false, "leading dot"},
		{"", false, false, "empty"},
		{"x.", false, false, "trailing dot"},
		{"state.json", false, true, "the store's own file"},
	}
	for _, tt := range tests {
		t.Run(tt.description, func(t *testing.T) {
			if err := ValidateName(tt.value); (err == nil) != tt.nameOK || (err != nil && !errors.Is(err, ErrInvalidName)) {
				t.Errorf("ValidateName(%q) = %v", tt.value, err)
			}
			if err := ValidateVersion(tt.value); (err == nil) != tt.versionOK || (err != nil && !errors.Is(err, ErrInvalidVersion)) {
				t.Errorf("ValidateVersion(%q) = %v", tt.value, err)
			}
		})
	}
}

func TestOpen_EmptyDir(t *testing.T) {
	if _, err := Open(""); err == nil {
		t.Error("Open(\"\") succeeded")
	}
}

// TestState_RefusesWhatCouldEscape: a state whose names or versions could
// name a directory outside the store is refused as a whole.
func TestState_RefusesWhatCouldEscape(t *testing.T) {
	tests := []struct {
		name, state, want string
	}{
		{"bad_name", `{"plugins":{"../x":{"active":"1","versions":{"1":{}}}}}`, "invalid plugin name"},
		{"bad_version", `{"plugins":{"a":{"active":"../1","versions":{"../1":{}}}}}`, "invalid plugin version"},
		{"active_not_installed", `{"plugins":{"a":{"active":"2","versions":{"1":{}}}}}`, "not installed"},
		{"no_active", `{"plugins":{"a":{"versions":{"1":{}}}}}`, "no active version"},
		{"not_json", `{`, "reading the plugin state"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openTestStore(t)
			writeFiles(t, s.Dir(), map[string]string{StateFileName: tt.state})
			if _, err := s.State(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("State() = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestState_NullEntriesAreDropped(t *testing.T) {
	s := openTestStore(t)
	writeFiles(t, s.Dir(), map[string]string{StateFileName: `{"plugins":{"a":null,"b":{"active":"1","versions":{"1":null}}}}`})
	st, err := s.State()
	if err != nil {
		t.Fatal(err)
	}
	if st.Plugin("a") != nil || st.Plugin("b").ActiveVersion() == nil || !slices.Equal(st.Names(), []string{"b"}) {
		t.Errorf("state = %+v", st)
	}
}

func TestUpdate_WritesAtomicallyAndCounts(t *testing.T) {
	s := openTestStore(t)
	if s.HasState() {
		t.Fatal("a new store has a state")
	}
	for i := 1; i <= 2; i++ {
		if err := s.Update(func(st *State) error {
			st.Install(pluginA, version1, "", &Version{})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		st, _ := s.State()
		if st.Generation != int64(i) {
			t.Errorf("generation = %d, want %d", st.Generation, i)
		}
	}
	assertPrivate(t, s.statePath())
	errStop := errors.New("stop")
	if err := s.Update(func(st *State) error { return errStop }); !errors.Is(err, errStop) {
		t.Errorf("Update = %v", err)
	}
	if st, _ := s.State(); st.Generation != 2 {
		t.Errorf("a failed update wrote the state: generation %d", st.Generation)
	}
	// A state that would not read back is never written.
	err := s.Update(func(st *State) error {
		st.Plugins["x"] = &Plugin{}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Errorf("Update wrote a state with no active version: %v", err)
	}
}

func TestStage(t *testing.T) {
	s := openTestStore(t)
	staging, commit, abort, err := s.Stage(pluginA)
	if err != nil {
		t.Fatal(err)
	}
	if !inFlight.has(staging) || !strings.HasPrefix(filepath.Base(staging), stagingPrefix) {
		t.Errorf("staging %s is not in flight", staging)
	}
	writeFiles(t, staging, map[string]string{manifestName: testManifest})
	if err := commit("../escape"); !errors.Is(err, ErrInvalidVersion) {
		t.Errorf("commit escaped the store: %v", err)
	}
	if err := commit(version1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.VersionDir(pluginA, version1), manifestName)); err != nil || inFlight.has(staging) {
		t.Errorf("commit did not place the version: %v", err)
	}

	staging2, commit2, abort2, err := s.Stage(pluginA)
	if err != nil {
		t.Fatal(err)
	}
	if err := commit2(version1); !errors.Is(err, ErrVersionExists) {
		t.Errorf("commit over an existing version = %v", err)
	}
	abort2()
	abort()
	if _, err := os.Stat(staging2); !os.IsNotExist(err) {
		t.Errorf("abort left %s", staging2)
	}
	if _, _, _, err := s.Stage("../x"); !errors.Is(err, ErrInvalidName) {
		t.Errorf("Stage escaped the store: %v", err)
	}
}

func TestReserveStagingAndStageAt(t *testing.T) {
	s := openTestStore(t)
	staging, err := s.ReserveStaging(pluginA)
	if err != nil {
		t.Fatal(err)
	}
	// Reserving creates nothing: not the staging directory, not the plugin's.
	if _, err := os.Stat(filepath.Dir(staging)); !os.IsNotExist(err) {
		t.Fatalf("ReserveStaging created %s (stat err %v)", filepath.Dir(staging), err)
	}
	other, err := s.ReserveStaging(pluginA)
	if err != nil || other == staging {
		t.Errorf("two reservations gave %q and %q (%v)", staging, other, err)
	}

	commit, abort, err := s.StageAt(pluginA, staging)
	if err != nil {
		t.Fatal(err)
	}
	if !inFlight.has(staging) {
		t.Errorf("%s is not in flight", staging)
	}
	if _, _, err := s.StageAt(pluginA, staging); err == nil {
		t.Error("StageAt reused a directory that exists")
	}
	writeFiles(t, staging, map[string]string{manifestName: testManifest})
	if err := commit(version1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.VersionDir(pluginA, version1), manifestName)); err != nil || inFlight.has(staging) {
		t.Errorf("commit did not place the version: %v", err)
	}
	abort()

	for name, bad := range map[string]string{
		"another plugin's directory": filepath.Join(filepath.Dir(staging), "..", "other", stagingPrefix+"x"),
		"not a staging name":         filepath.Join(filepath.Dir(staging), "1.0.0"),
		"nested":                     filepath.Join(filepath.Dir(staging), "a", stagingPrefix+"x"),
	} {
		if _, _, err := s.StageAt(pluginA, bad); err == nil {
			t.Errorf("StageAt accepted %s: %s", name, bad)
		}
	}
	if _, err := s.ReserveStaging("../x"); !errors.Is(err, ErrInvalidName) {
		t.Errorf("ReserveStaging escaped the store: %v", err)
	}
	if _, _, err := s.StageAt("../x", staging); !errors.Is(err, ErrInvalidName) {
		t.Errorf("StageAt escaped the store: %v", err)
	}
}

func TestDisplace(t *testing.T) {
	s := openTestStore(t)
	if err := InstallForTest(s.Dir(), testManifest, nil); err != nil {
		t.Fatal(err)
	}
	dir := s.VersionDir(pluginA, version1)
	restore, discard, err := s.Displace(pluginA, version1)
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{"new": "x"})
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, manifestName)); err != nil {
		t.Errorf("restore did not bring the version back: %v", err)
	}
	discard()

	restore, discard, err = s.Displace(pluginA, version1)
	if err != nil {
		t.Fatal(err)
	}
	discard()
	_ = restore
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the displaced version is still in place: %v", err)
	}
	if _, _, err := s.Displace(pluginA, "9.9.9"); err == nil {
		t.Error("Displace of a missing version succeeded")
	}
	if _, _, err := s.Displace(pluginA, ".."); !errors.Is(err, ErrInvalidVersion) {
		t.Errorf("Displace escaped the store: %v", err)
	}
}

func TestRemovePlugin(t *testing.T) {
	s := openTestStore(t)
	if err := InstallForTest(s.Dir(), testManifest, map[string]string{"bin/run": "x"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(st *State) error {
		st.Pins = map[string]map[string]string{"/ws": {pluginA: version1}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RemovePlugin(pluginA); err != nil {
		t.Fatal(err)
	}
	st, _ := s.State()
	if st.Plugin(pluginA) != nil || len(st.Pins["/ws"]) != 0 {
		t.Errorf("state after remove = %+v", st)
	}
	if _, err := os.Stat(filepath.Join(s.Dir(), pluginA)); !os.IsNotExist(err) {
		t.Errorf("the plugin's directory is still there: %v", err)
	}
	if err := s.RemovePlugin(pluginA); !errors.Is(err, ErrNotInStore) {
		t.Errorf("second remove = %v", err)
	}
	if err := s.RemovePlugin("../x"); !errors.Is(err, ErrInvalidName) {
		t.Errorf("remove escaped the store: %v", err)
	}
}

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.10.0", "1.9.0", 1},
		{"1.0.0", "1.0.0", 0},
		{"v1.0.0", "1.0.1", -1},
		{"1.0", "1.0.0", -1},
		{"1.0.0-alpha", "1.0.0-beta", -1},
		{"1.x", "1.y", -1},
	}
	for _, tt := range tests {
		got := CompareVersions(tt.a, tt.b)
		if (got > 0) != (tt.want > 0) || (got < 0) != (tt.want < 0) {
			t.Errorf("CompareVersions(%q, %q) = %d, want sign of %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestInstallForTest_RefusesOutsideFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), storeDirName)
	if err := InstallForTest(dir, testManifest, map[string]string{"../x": ""}); err == nil {
		t.Error("InstallForTest wrote outside the plugin")
	}
	if err := InstallForTest(dir, "name: [", nil); err == nil {
		t.Error("InstallForTest accepted a manifest that does not parse")
	}
}

// TestLock_Reentrant: the process that holds the lock takes it again; the
// file lock is given up with the last hold.
func TestLock_Reentrant(t *testing.T) {
	s := openTestStore(t)
	unlock1, err := s.Lock()
	if err != nil {
		t.Fatal(err)
	}
	unlock2, err := s.Lock()
	if err != nil {
		t.Fatal(err)
	}
	unlock2()
	unlock2() // a second call of the same release is a no-op
	if held.m[s.Dir()] == nil {
		t.Fatal("the lock was given up while still held")
	}
	unlock1()
	if held.m[s.Dir()] != nil {
		t.Error("the lock is still held")
	}
}

// TestLock_Busy: another holder of the file lock makes a writer give up
// after the wait, naming the holder's pid.
func TestLock_Busy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the store does not lock on this platform")
	}
	s := openTestStore(t)
	writeFiles(t, s.Dir(), map[string]string{lockFileName: "4242\n"})
	other, err := os.OpenFile(filepath.Join(s.Dir(), lockFileName), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	if ok, err := tryLock(other); !ok || err != nil {
		t.Fatalf("tryLock = %v, %v", ok, err)
	}
	origWait, origPoll := lockWait, lockPoll
	lockWait, lockPoll = 20*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { lockWait, lockPoll = origWait, origPoll })

	err = s.Update(func(*State) error { return nil })
	if !errors.Is(err, ErrBusy) || !strings.Contains(err.Error(), "4242") {
		t.Errorf("Update = %v, want busy naming pid 4242", err)
	}
	if s.SetVerified(pluginA, version1) {
		t.Error("SetVerified reported success while the store was busy")
	}
}

func TestHolder_Unknown(t *testing.T) {
	if got := holder(filepath.Join(t.TempDir(), "missing")); got != "unknown" {
		t.Errorf("holder = %q", got)
	}
}
