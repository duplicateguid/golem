package plugin

import "github.com/duplicateguid/golem/projects/golem/internal/plugin/index"

// compat.go implements the report-only plugin/CLI compatibility signal: each
// installed plugin declares the golem versions it supports, as a range in
// `golemVersion` or as a major in `golemMajor` (§9.4), and golem checks its
// own version against it. A plugin outside its range is *reported*, never
// enforced — consistent with the report-only policy — so it is still
// installed, registered and run, with a warning.

// Compatibility statuses (§4.6, §4.7).
const (
	CompatCompatible   = "compatible"
	CompatIncompatible = "incompatible"
	CompatUnknown      = "unknown"
)

// Compatibility is how the plugin of m stands against golem cliVersion, and
// the range it was judged by ("" when the manifest gives none). A build that
// is not a release (such as "dev") is always unknown.
func Compatibility(m *PluginManifest, cliVersion string) (status, golemRange string) {
	if m == nil {
		return CompatUnknown, ""
	}
	r, ok := m.GolemRange()
	if !ok {
		return CompatUnknown, ""
	}
	shown := r.Display()
	if !index.IsReleaseVersion(cliVersion) {
		return CompatUnknown, shown
	}
	in, err := r.Contains(cliVersion)
	switch {
	case err != nil:
		return CompatUnknown, shown
	case in:
		return CompatCompatible, shown
	default:
		return CompatIncompatible, shown
	}
}

// Incompatibility is a discovered plugin whose supported golem versions do
// not hold the running gol.
type Incompatibility struct {
	// Name is the plugin's manifest name.
	Name string
	// GolemVersion is the range the plugin supports.
	GolemVersion string
	// Running is the golem version it was checked against.
	Running string
}

// Incompatibilities lists, in discovery order, the discovered plugins whose
// range does not contain cliVersion. It is strictly report-only: callers warn
// and never fail. A non-release cliVersion yields none.
func Incompatibilities(discovered []*DiscoveredPlugin, cliVersion string) []Incompatibility {
	var out []Incompatibility
	for _, p := range discovered {
		if p == nil || p.Manifest == nil {
			continue
		}
		if status, r := Compatibility(p.Manifest, cliVersion); status == CompatIncompatible {
			out = append(out, Incompatibility{Name: p.Manifest.Name, GolemVersion: r, Running: cliVersion})
		}
	}
	return out
}
