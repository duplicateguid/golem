package plugin

// compat.go implements the report-only plugin/CLI compatibility signal:
// each installed plugin declares the Golem MAJOR it targets via
// its manifest `golemMajor` field, and Golem compares that to the running CLI
// major. A mismatch is *reported*, never enforced — consistent with the
// report-only policy — so a plugin built for a different Golem generation is
// surfaced as a warning without blocking the run.

// GolemMajorMismatch describes a discovered plugin whose targeted Golem MAJOR
// (its manifest `golemMajor`) differs from the running CLI major.
type GolemMajorMismatch struct {
	// Name is the plugin's manifest name.
	Name string
	// PluginMajor is the Golem major the plugin targets (manifest golemMajor).
	PluginMajor int
	// CLIMajor is the running Golem CLI major it was compared against.
	CLIMajor int
}

// GolemMajorMismatches returns, for each discovered plugin whose golemMajor
// differs from cliMajor, a mismatch record, preserving discovery order. It is
// strictly report-only: callers warn and never fail.
//
// A non-positive cliMajor (e.g. a "dev" build whose major cannot be parsed)
// yields no mismatches — there is no concrete CLI major to compare against.
// Plugins with a nil manifest or a non-positive golemMajor are skipped
// (manifest validation already rejects a non-positive golemMajor, so this only
// guards against malformed in-memory values).
func GolemMajorMismatches(discovered []*DiscoveredPlugin, cliMajor int) []GolemMajorMismatch {
	if cliMajor <= 0 {
		return nil
	}
	var out []GolemMajorMismatch
	for _, p := range discovered {
		if p == nil || p.Manifest == nil || p.Manifest.GolemMajor <= 0 {
			continue
		}
		if p.Manifest.GolemMajor != cliMajor {
			out = append(out, GolemMajorMismatch{
				Name:        p.Manifest.Name,
				PluginMajor: p.Manifest.GolemMajor,
				CLIMajor:    cliMajor,
			})
		}
	}
	return out
}
