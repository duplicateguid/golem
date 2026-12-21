package plugin

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// PluginRequirement declares a plugin that Golem expects to be installed.
//
// The registry of requirements is the authoritative, compiled-in list that
// Golem core owns: core decides which plugins must be present. The
// mechanism is strictly report-only — a requirement is never auto-installed,
// enabled, or otherwise mutated. F1's internal/preflight orchestrator consumes
// [CheckPlugins] to produce its plugin report and owns the CI-fail-vs-warn
// policy; auto-install is deferred to later features (F2–F5).
type PluginRequirement struct {
	// Name is the plugin's manifest name, e.g. "generate". It is matched
	// against the Name of each discovered plugin's manifest.
	Name string

	// Repo is the GitHub owner/repo the plugin ships from. It must be a seed
	// repo that provides Name (a unit test checks it); the seed entry's track
	// and tag pattern say where its releases are and how tags read (§6.1).
	Repo string

	// Range constrains which releases an install, update, rollback or sync
	// may choose: a version range in the grammar of package vrange (§9.3).
	Range string

	// Purpose says what gol needs the plugin for; shown as requiredBy.
	Purpose string

	// Mandatory reports whether Golem considers the plugin required. A
	// mandatory plugin that is missing or disabled is *reported* by
	// [CheckPlugins] — it is never auto-installed or re-enabled. A
	// non-mandatory requirement is treated as recommended and only ever
	// surfaces as a non-fatal warning.
	Mandatory bool
}

// mandatoryRequirements is the authoritative, compiled-in set of plugins that
// Golem requires. Keep this the single source of truth for the mandatory set.
// Being mandatory does not change when preflight demands a plugin (§6.1): the
// check of the operation that needs it reports its absence (§6.9), so a new
// entry needs one. It does protect the plugin against disable and remove.
var mandatoryRequirements = []PluginRequirement{
	{
		Name: "semver", Repo: "duplicateguid/golem-plugins",
		Range:     "^" + strconv.Itoa(SemverCompatibleMajor) + ".0.0",
		Purpose:   "version resolution (gol repo-version, build, publish)",
		Mandatory: true,
	},
}

// requiredLocalHint is what a required plugin installed from a local path
// that is gone can do (§1.8.5), "" for any other plugin. Running it keeps
// working: the installed copy does not depend on the checkout.
func requiredLocalHint(name string) string {
	req, ok := FindRequirement(name)
	if !ok || !req.Mandatory {
		return ""
	}
	checkout := "<checkout>"
	if repo := providingRepo(name); repo != "" {
		_, short, _ := strings.Cut(repo, "/")
		checkout = "<" + short + " checkout>"
	}
	return fmt.Sprintf("; %s is required by gol, so reinstall it with `gol plugin install %s --force` "+
		"(from a release, once one exists) or `gol plugin install %s/projects/golem-%s --force`",
		name, name, checkout, name)
}

// providingRepo is the repo the plugin index lists as providing name, "" when
// no entry does.
func providingRepo(name string) string {
	ix, _ := LoadIndex()
	for _, e := range ix.Repos() {
		if slices.Contains(e.Provides, name) {
			return e.Repo
		}
	}
	return ""
}

// RequiredPluginCode is the error code of a refusal to disable or remove a
// plugin gol requires (spec §6.2).
const RequiredPluginCode = "required-plugin"

// RequiredPluginError refuses to disable or remove a plugin gol requires.
type RequiredPluginError struct {
	Name, Purpose string
	Verb          string // "disabled" or "removed"
}

func (e *RequiredPluginError) Error() string {
	return fmt.Sprintf("%s is required by gol for %s and cannot be %s. "+
		"To change its version use `gol plugin update %s` or `gol plugin rollback %s`",
		e.Name, e.Purpose, e.Verb, e.Name, e.Name)
}

// Code is the error code a --json error reports.
func (e *RequiredPluginError) Code() string { return RequiredPluginCode }

// RefuseRequired returns the refusal to disable or remove (verb "disabled" or
// "removed") a plugin gol requires, nil for any other plugin. There is no
// override (spec §6.2).
func RefuseRequired(name, verb string) error {
	req, ok := FindRequirement(name)
	if !ok || !req.Mandatory {
		return nil
	}
	return &RequiredPluginError{Name: name, Purpose: req.Purpose, Verb: verb}
}

// recommendedRequirements is the compiled-in set of plugins Golem recommends
// but does not require. It is intentionally empty in F0: later features append
// their plugin. A missing or disabled recommended plugin only ever produces a
// non-fatal warning.
var recommendedRequirements = []PluginRequirement{}

// MandatoryPlugins returns a copy of the mandatory plugin set. The set is
// initially empty; F2–F5 populate it. Callers may freely mutate the returned
// slice without affecting the registry.
func MandatoryPlugins() []PluginRequirement {
	return cloneRequirements(mandatoryRequirements)
}

// RecommendedPlugins returns a copy of the recommended plugin set. The set is
// initially empty; later features populate it. Callers may freely mutate the
// returned slice without affecting the registry.
func RecommendedPlugins() []PluginRequirement {
	return cloneRequirements(recommendedRequirements)
}

// AllRequirements returns the union of the mandatory and recommended sets,
// mandatory first. The result is a fresh slice safe for the caller to mutate.
func AllRequirements() []PluginRequirement {
	all := make([]PluginRequirement, 0, len(mandatoryRequirements)+len(recommendedRequirements))
	all = append(all, mandatoryRequirements...)
	all = append(all, recommendedRequirements...)
	return all
}

// FindRequirement looks up a requirement by plugin name across both the
// mandatory and recommended sets. It returns a pointer to a copy of the
// matching requirement and true, or nil and false when no requirement is
// declared for name. The returned pointer never aliases the registry.
func FindRequirement(name string) (*PluginRequirement, bool) {
	for _, req := range AllRequirements() {
		if req.Name == name {
			found := req
			return &found, true
		}
	}
	return nil, false
}

// PluginReport summarizes plugin state for the F1 preflight orchestrator. It
// is a pure data value: producing it never installs, enables, or otherwise
// mutates anything on disk.
type PluginReport struct {
	// Missing lists mandatory plugins that are not installed at all.
	Missing []PluginRequirement

	// Disabled lists mandatory plugins that are installed but disabled.
	Disabled []PluginRequirement

	// Warnings lists human-readable, non-fatal messages for recommended
	// plugins that are missing or disabled.
	Warnings []string
}

// HasFindings reports whether the report contains any mandatory finding —
// a missing or disabled mandatory plugin. Recommended-only warnings do not
// count. It is a convenience for the preflight orchestrator, which decides
// whether findings should fail CI or merely warn.
func (r PluginReport) HasFindings() bool {
	return len(r.Missing) > 0 || len(r.Disabled) > 0
}

// CheckPlugins reports the state of the required plugins against the plugins
// discovered on disk (via [Discover]). It is strictly report-only: it never
// installs, enables, or mutates a plugin, and it never returns an error.
//
// A mandatory requirement that is absent from discovered is reported in
// [PluginReport.Missing]; one that is present but disabled is reported in
// [PluginReport.Disabled]. A recommended requirement that is missing or
// disabled produces a non-fatal entry in [PluginReport.Warnings]. F1's
// internal/preflight orchestrator consumes this report and owns the
// fail-vs-warn decision.
func CheckPlugins(discovered []*DiscoveredPlugin) PluginReport {
	return checkPlugins(discovered, mandatoryRequirements, recommendedRequirements)
}

// checkPlugins is the pure core of [CheckPlugins], parameterized on the
// requirement sets so the classification logic is testable independently of
// the compiled-in registry (which is empty in F0).
func checkPlugins(discovered []*DiscoveredPlugin, mandatory, recommended []PluginRequirement) PluginReport {
	enabledByName := indexDiscovered(discovered)

	report := PluginReport{}
	for _, req := range mandatory {
		classifyMandatory(req, enabledByName, &report)
	}
	for _, req := range recommended {
		classifyRecommended(req, enabledByName, &report)
	}
	return report
}

// indexDiscovered maps each discovered plugin's name to its enabled state.
// Entries with a nil plugin or manifest are skipped. When two discovered
// plugins share a name (which Discover prevents by construction) the later
// entry wins.
func indexDiscovered(discovered []*DiscoveredPlugin) map[string]bool {
	enabledByName := make(map[string]bool, len(discovered))
	for _, p := range discovered {
		if p == nil || p.Manifest == nil {
			continue
		}
		enabledByName[p.Manifest.Name] = p.Manifest.IsEnabled()
	}
	return enabledByName
}

// classifyMandatory records a mandatory requirement as missing or disabled,
// appending to the report as appropriate. A present, enabled plugin is
// satisfied and contributes nothing.
func classifyMandatory(req PluginRequirement, enabledByName map[string]bool, report *PluginReport) {
	enabled, present := enabledByName[req.Name]
	switch {
	case !present:
		report.Missing = append(report.Missing, req)
	case !enabled:
		report.Disabled = append(report.Disabled, req)
	default:
		// Present and enabled — the requirement is satisfied.
	}
}

// classifyRecommended records a non-fatal warning when a recommended plugin is
// missing or disabled. A present, enabled plugin contributes nothing.
func classifyRecommended(req PluginRequirement, enabledByName map[string]bool, report *PluginReport) {
	enabled, present := enabledByName[req.Name]
	switch {
	case !present:
		report.Warnings = append(report.Warnings,
			fmt.Sprintf("recommended plugin %q is not installed", req.Name))
	case !enabled:
		report.Warnings = append(report.Warnings,
			fmt.Sprintf("recommended plugin %q is installed but disabled", req.Name))
	default:
		// Present and enabled — nothing to warn about.
	}
}

// cloneRequirements returns a shallow copy of reqs so registry accessors never
// hand out a slice that aliases the package-level sets.
func cloneRequirements(reqs []PluginRequirement) []PluginRequirement {
	out := make([]PluginRequirement, len(reqs))
	copy(out, reqs)
	return out
}
