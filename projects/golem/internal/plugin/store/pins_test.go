package store

import (
	"slices"
	"testing"
)

func TestPinAndPinnedBy(t *testing.T) {
	st := &State{}
	st.Pin("/ws/a", pluginA, version1)
	st.Pin("/ws/b", pluginA, version1)
	st.Pin("/ws/b", "other", version2)
	st.Pin("/ws/c", pluginA, version2)
	got := st.PinnedBy(pluginA, version1)
	slices.Sort(got)
	if !slices.Equal(got, []string{"/ws/a", "/ws/b"}) {
		t.Errorf("PinnedBy = %v", got)
	}
	if got := st.PinnedBy(pluginA, version3); len(got) != 0 {
		t.Errorf("PinnedBy of an unpinned version = %v", got)
	}
}

// TestPrune_DropsStalePins checks that pruning keeps a pinned version only
// while PinLive says the workspace's lock still names it (§8.5).
func TestPrune_DropsStalePins(t *testing.T) {
	live := map[string]bool{"/ws/live": true}
	orig := PinLive
	PinLive = func(ws, _, _ string) bool { return live[ws] }
	t.Cleanup(func() { PinLive = orig })

	s := threeVersions(t)
	if err := s.Update(func(st *State) error {
		st.Pin("/ws/live", pluginA, version1)
		st.Pin("/ws/stale", pluginA, version1)
		st.Pin("/ws/gone", pluginA, version1)
		st.Pin("/ws/gone-other", "other", version1)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Prune(pluginA); err != nil {
		t.Fatal(err)
	}
	st := stateOf(t, s)
	if st.Plugin(pluginA).Versions[version1] == nil {
		t.Error("a version a live pin holds was pruned")
	}
	if _, ok := st.Pins["/ws/stale"]; ok {
		t.Errorf("a stale pin was kept: %v", st.Pins)
	}
	if st.Pins["/ws/gone-other"]["other"] != version1 {
		t.Errorf("pruning %s must leave the pins of other plugins: %v", pluginA, st.Pins)
	}

	// Once no lock holds it, the version goes too.
	delete(live, "/ws/live")
	if err := s.Prune(pluginA); err != nil {
		t.Fatal(err)
	}
	if stateOf(t, s).Plugin(pluginA).Versions[version1] != nil {
		t.Error("a version no live pin holds was kept")
	}
}

func TestUnpin_ForgetsAPluginAndEmptyWorkspaces(t *testing.T) {
	st := &State{}
	st.Pin("/ws/a", pluginA, version1)
	st.Pin("/ws/b", pluginA, version1)
	st.Pin("/ws/b", "other", version2)
	st.Unpin(pluginA)
	if _, ok := st.Pins["/ws/a"]; ok {
		t.Errorf("a workspace left with no pin stays: %v", st.Pins)
	}
	if len(st.Pins["/ws/b"]) != 1 || st.Pins["/ws/b"]["other"] != version2 {
		t.Errorf("other plugins keep their pins: %v", st.Pins)
	}
	if got := st.PinnedBy(pluginA, version1); len(got) != 0 {
		t.Errorf("a removed plugin is pinned by %v", got)
	}
}

func TestRemovePlugin_DropsItsPins(t *testing.T) {
	s := threeVersions(t)
	if err := s.Update(func(st *State) error {
		st.Pin("/ws/only", pluginA, version1)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RemovePlugin(pluginA); err != nil {
		t.Fatal(err)
	}
	if st := stateOf(t, s); len(st.Pins) != 0 {
		t.Errorf("pins of a removed plugin stay: %v", st.Pins)
	}
}

func TestDropStalePins_NoHookKeepsAll(t *testing.T) {
	orig := PinLive
	PinLive = nil
	t.Cleanup(func() { PinLive = orig })
	st := &State{}
	st.Pin("/ws", pluginA, version1)
	st.dropStalePins(pluginA)
	if st.Pins["/ws"][pluginA] != version1 {
		t.Error("without PinLive every pin is live")
	}
}
