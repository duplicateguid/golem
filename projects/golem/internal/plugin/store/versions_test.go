package store

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const version3 = "3.0.0"

// threeVersions is a plugin with versions 1, 2 and 3 installed in that order.
func threeVersions(t *testing.T) *Store {
	t.Helper()
	s := openTestStore(t)
	for _, v := range []string{version1, version2, version3} {
		manifest := "name: " + pluginA + "\nversion: " + v + "\n"
		if err := InstallForTest(s.Dir(), manifest, nil); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func TestInstall_KeepsTheUsersChoice(t *testing.T) {
	st := newState()
	p := st.Install(pluginA, version1, "acme/a", &Version{})
	if !p.Enabled || p.Active != version1 || p.Previous != "" {
		t.Fatalf("first install = %+v", p)
	}
	p.Enabled = false
	p = st.Install(pluginA, version2, "acme/a", &Version{})
	if p.Enabled || p.Active != version2 || p.Previous != version1 {
		t.Errorf("update = %+v", p)
	}
	// Reinstalling the active version does not make it its own previous.
	p = st.Install(pluginA, version2, "acme/a", &Version{})
	if p.Previous != version1 {
		t.Errorf("reinstall = %+v", p)
	}
}

func TestRollback(t *testing.T) {
	tests := []struct {
		name       string
		to         string
		wantErr    error
		wantActive string
	}{
		{name: "to_previous", wantActive: version2},
		{name: "to_named", to: version1, wantActive: version1},
		{name: "to_active", to: version3, wantErr: ErrNoPreviousVersion},
		{name: "not_installed", to: "9.0.0", wantErr: ErrNotInStore},
		{name: "escaping", to: "../x", wantErr: ErrInvalidVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := threeVersions(t)
			var from string
			err := s.Update(func(st *State) error {
				var err error
				from, err = st.Rollback(pluginA, tt.to)
				return err
			})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Rollback = %v, want %v", err, tt.wantErr)
			}
			st, _ := s.State()
			p := st.Plugin(pluginA)
			if tt.wantErr != nil {
				if p.Active != version3 {
					t.Errorf("a refused rollback changed the active version to %s", p.Active)
				}
				return
			}
			if from != version3 || p.Active != tt.wantActive || p.Previous != version3 {
				t.Errorf("rollback from %s: %+v", from, p)
			}
		})
	}
}

func TestRollback_NothingToGoBackTo(t *testing.T) {
	st := newState()
	if _, err := st.Rollback(pluginA, ""); !errors.Is(err, ErrNotInStore) {
		t.Errorf("rollback of a missing plugin = %v", err)
	}
	st.Install(pluginA, version1, "", &Version{})
	if _, err := st.Rollback(pluginA, ""); !errors.Is(err, ErrNoPreviousVersion) {
		t.Errorf("rollback with no previous = %v", err)
	}
}

// TestPrune keeps the active, previous, pinned and, while the active one has
// not run, the newest verified version; and sweeps leftovers.
func TestPrune(t *testing.T) {
	tests := []struct {
		name   string
		modify func(st *State)
		want   []string
	}{
		{name: "active_and_previous", want: []string{version2, version3}},
		{name: "pinned", modify: func(st *State) {
			st.Pins = map[string]map[string]string{"/ws": {pluginA: version1}}
		}, want: []string{version1, version2, version3}},
		{name: "newest_verified_while_active_unverified", modify: func(st *State) {
			p := st.Plugin(pluginA)
			p.Previous = ""
			p.Versions[version3].Verified = false
			p.Versions[version2].Verified = false
		}, want: []string{version1, version3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := threeVersions(t)
			if tt.modify != nil {
				if err := s.Update(func(st *State) error { tt.modify(st); return nil }); err != nil {
					t.Fatal(err)
				}
			}
			pdir := filepath.Join(s.Dir(), pluginA)
			for _, leftover := range []string{stagingPrefix + "old", trashPrefix + "old", "0.0.9"} {
				writeFiles(t, filepath.Join(pdir, leftover), map[string]string{"f": "x"})
			}
			if err := s.Prune(pluginA); err != nil {
				t.Fatal(err)
			}
			st, _ := s.State()
			if got := st.Plugin(pluginA).InstalledVersions(); !slices.Equal(got, tt.want) {
				t.Errorf("kept %v, want %v", got, tt.want)
			}
			assertEntries(t, pdir, tt.want)
		})
	}
}

func assertEntries(t *testing.T, dir string, want []string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s holds %v, want %v", dir, got, want)
	}
}

func TestPrune_KeepsStagingInFlight(t *testing.T) {
	s := threeVersions(t)
	staging, _, abort, err := s.Stage(pluginA)
	if err != nil {
		t.Fatal(err)
	}
	defer abort()
	if err := s.Prune(pluginA); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(staging); err != nil {
		t.Errorf("Prune removed a staging directory being filled: %v", err)
	}
	if err := s.Prune("missing"); err != nil {
		t.Errorf("Prune of a missing plugin = %v", err)
	}
}

func TestSetVerified(t *testing.T) {
	s := openTestStore(t)
	if err := s.Update(func(st *State) error {
		st.Install(pluginA, version1, "", &Version{})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !s.SetVerified(pluginA, version1) {
		t.Fatal("SetVerified failed")
	}
	st, _ := s.State()
	gen := st.Generation
	if !st.Plugin(pluginA).ActiveVersion().Verified {
		t.Error("the version is not verified")
	}
	// Already verified: nothing is written.
	if !s.SetVerified(pluginA, version1) {
		t.Error("SetVerified of a verified version failed")
	}
	if st, _ := s.State(); st.Generation != gen {
		t.Error("SetVerified rewrote the state for nothing")
	}
	if s.SetVerified(pluginA, "9.9.9") {
		t.Error("SetVerified of a missing version succeeded")
	}
}
