package store

// Pins record which version of a plugin each workspace's lock runs (§8.5):
// pins[<workspace root>][<plugin>] = <version>. Pruning keeps a pinned
// version while its pin is live.

// PinLive reports whether the lock of workspace still names version of name.
// The plugin package, which reads locks, sets it; nil counts every pin live.
var PinLive func(workspace, name, version string) bool

// Pin records that workspace is locked to version of name.
func (st *State) Pin(workspace, name, version string) {
	if st.Pins == nil {
		st.Pins = map[string]map[string]string{}
	}
	if st.Pins[workspace] == nil {
		st.Pins[workspace] = map[string]string{}
	}
	st.Pins[workspace][name] = version
}

// Unpin forgets every workspace's pin of name, and the workspaces left with
// none: a plugin that is removed is pinned by nothing.
func (st *State) Unpin(name string) {
	for ws, pins := range st.Pins {
		delete(pins, name)
		if len(pins) == 0 {
			delete(st.Pins, ws)
		}
	}
}

// PinnedBy lists the workspaces whose pin of name is version.
func (st *State) PinnedBy(name, version string) []string {
	var out []string
	for ws, pins := range st.Pins {
		if pins[name] == version {
			out = append(out, ws)
		}
	}
	return out
}

// dropStalePins forgets the pins of name that PinLive says no lock still
// holds, and the workspaces left with none.
func (st *State) dropStalePins(name string) {
	if PinLive == nil {
		return
	}
	for ws, pins := range st.Pins {
		if v, ok := pins[name]; ok && !PinLive(ws, name, v) {
			delete(pins, name)
		}
		if len(pins) == 0 {
			delete(st.Pins, ws)
		}
	}
}
