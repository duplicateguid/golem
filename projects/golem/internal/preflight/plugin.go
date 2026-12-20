package preflight

import (
	"fmt"
	"io"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// ── seams for testing ─────────────────────────────────────────────────────

// pluginDiscoverFn scans a directory for installed plugins. It is the real
// plugin-discovery source ([plugin.DiscoverLocated], the copies Locate
// chooses); it is a seam so tests exercise the reporting logic without any
// plugins on disk.
var pluginDiscoverFn = plugin.DiscoverLocated

// pluginRequirementCountFn reports how many plugin requirements are registered
// (mandatory + recommended). It gates the empty-registry short-circuit; a seam
// so tests can drive the non-empty path without mutating the compiled-in
// registry (which is intentionally empty in F0).
var pluginRequirementCountFn = func() int {
	return len(plugin.MandatoryPlugins()) + len(plugin.RecommendedPlugins())
}

// pluginCheckFn classifies discovered plugins against the compiled-in registry
// ([plugin.CheckPlugins]). Seam so tests can supply a crafted report.
var pluginCheckFn = plugin.CheckPlugins

// ── check ─────────────────────────────────────────────────────────────────

// PluginCheck reports the state of Golem's mandatory and recommended plugins
// against the plugins discovered on disk. It is the F1 wiring that turns the
// report-only [plugin.CheckPlugins] registry into a preflight check.
//
// It is meant to be plugged into [Run] as a [CheckFunc] via [PluginCheck.Check]
// or [PluginCheck.AsCheckFunc]. Because [Run] invokes the check only on a cache
// miss, plugin discovery never runs on the hot (cache-hit) path.
//
// F1 plugin verification is strictly report-only: an unsatisfied requirement is
// *reported*, never installed or re-enabled, and it never fails the run — not
// even in CI. The CI/local split therefore governs reporting *severity* (a
// plain "warning:" line for CI logs vs a friendlier local nag), not the exit
// status. Later features (F2–F5) append to the registry; adding a plugin name
// is a one-line change that needs no wiring here.
type PluginCheck struct {
	// CI selects the reporting severity. It changes only how findings are
	// surfaced, never whether the check fails. Callers set this from [IsCI].
	CI bool

	// PluginDir is the directory scanned for installed plugins, typically
	// config.PluginDir(). An empty or missing directory discovers no plugins.
	PluginDir string

	// CLIVersion is the running Golem CLI version. When it is a release the
	// check also warns (report-only) about any discovered plugin whose
	// supported golem versions do not hold it: its golemVersion range, else its
	// golemMajor (§9.4), the answer `gol plugin list` gives. A build that is not
	// a release (such as "dev") disables the comparison.
	CLIVersion string

	// Stderr receives the report. Defaults to os.Stderr when nil.
	Stderr io.Writer
}

// AsCheckFunc adapts the check to the [CheckFunc] seam consumed by [Run].
func (c PluginCheck) AsCheckFunc() CheckFunc {
	return c.Check
}

// Check runs the plugin verification.
//
// It discovers the installed plugins once and, when the compiled-in registry
// declares requirements, reports disabled mandatory plugins and recommended
// ones via [plugin.CheckPlugins]. When CLIVersion is a release it additionally
// warns about any plugin whose supported golem versions do not hold it
// ([plugin.Incompatibilities]).
// When there are neither requirements nor a CLI version to compare against it
// returns immediately without discovering anything. It always returns nil: F1
// plugin verification is report-only and never fails the run.
func (c PluginCheck) Check() error {
	hasRequirements := pluginRequirementCountFn() > 0
	comparesVersion := index.IsReleaseVersion(c.CLIVersion)
	if !hasRequirements && !comparesVersion {
		return nil
	}

	discovered, err := pluginDiscoverFn(c.PluginDir)
	if err != nil {
		c.warnf("plugin verification skipped: could not discover plugins: %v", err)
		return nil
	}

	if hasRequirements {
		c.report(pluginCheckFn(discovered))
	}
	if comparesVersion {
		c.reportIncompatible(discovered)
	}
	return nil
}

// reportIncompatible warns (report-only) about each discovered plugin whose
// supported golem versions do not hold the running CLI. It never fails the
// run, consistent with the report-only policy.
func (c PluginCheck) reportIncompatible(discovered []*plugin.DiscoveredPlugin) {
	for _, m := range plugin.Incompatibilities(discovered, c.CLIVersion) {
		c.warnf("plugin %q supports Golem %s but this CLI is %s — "+
			"it may be incompatible (report-only; not disabled)", m.Name, m.GolemVersion, m.Running)
	}
}

// report emits each disabled mandatory plugin as an actionable line, and
// recommended-plugin warnings as-is. A mandatory plugin that is absent is not
// reported here: the check of the operation that needs it does that
// (spec §6.9; [SemverCheck] for semver).
func (c PluginCheck) report(r plugin.PluginReport) {
	c.reportDisabled(r.Disabled)
	c.reportWarnings(r.Warnings)
}

// reportDisabled warns about each mandatory plugin that is present but disabled.
// Disabling a plugin is a deliberate user action, so it is reported distinctly
// and never re-enabled automatically.
//
// The claim in the message is now enforced rather than merely asserted here:
// preflight has always left enablement alone, but `plugin update` used to
// reverse it because updateFromLocal and applyReleaseUpdate replaced the
// installed manifest with the upstream one, which carries no enabled key.
// [plugin.Update] now carries the field across, so nothing in the CLI re-enables
// a disabled plugin and this line is true of Golem as a whole.
func (c PluginCheck) reportDisabled(disabled []plugin.PluginRequirement) {
	for _, req := range disabled {
		c.warnf("mandatory plugin %q is installed but disabled — run: gol plugin enable %s "+
			"(it is not re-enabled automatically)", req.Name, req.Name)
	}
}

// reportWarnings surfaces the report's non-fatal recommended-plugin messages.
func (c PluginCheck) reportWarnings(warnings []string) {
	for _, w := range warnings {
		c.warnf("%s", w)
	}
}

// warnf writes a single severity-prefixed line to the check's stderr.
func (c PluginCheck) warnf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	_, _ = fmt.Fprintf(c.stderr(), "%s%s\n", c.prefix(), msg)
}

// prefix resolves the severity marker for the current mode: a machine-readable
// "warning: " in CI, a nag emoji locally.
func (c PluginCheck) prefix() string {
	if c.CI {
		return "warning: "
	}
	return "⚠️  "
}

// stderr resolves the writer for the report, defaulting to os.Stderr.
func (c PluginCheck) stderr() io.Writer {
	if c.Stderr == nil {
		return os.Stderr
	}
	return c.Stderr
}
