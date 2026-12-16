package preflight

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/mintaka"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// report.go owns the `gol preflight` report: the
// authoritative, always-computed answer to "what is Golem actually using?".
// For every required tool it states the copy that resolves on PATH, the version
// that copy REPORTED when probed, the range this CLI supports, the verdict, and
// every other copy of the binary further down PATH that the resolved one
// shadows. It also folds in the mandatory-plugin status.
//
// It no longer classifies aqua-vs-system provenance: core does not manage tools,
// so where a binary came from is not core's business — which copy
// wins, and whether it is in range, is.
//
// The report reuses the gate's sweep ([verifyTools]) so the report and the gate
// can never disagree about which version is installed. It remains
// network-free, and every external touch point sits behind a seam.

// ToolStatus is the report row for one required tool.
type ToolStatus struct {
	// Requirement is the range entry this row is about.
	Requirement toolreq.Requirement
	// Name is the binary name Golem resolves, e.g. "helm".
	Name string
	// ResolvedPath is the copy that wins PATH resolution — the one Golem and
	// its subprocesses run. Empty when missing.
	ResolvedPath string
	// ResolvedVersion is the normalized version the binary at ResolvedPath
	// REPORTED when probed. Empty whenever no version was observed.
	ResolvedVersion string
	// Verdict classifies ResolvedVersion against the range. Its zero value is
	// unclassified, never a success.
	Verdict Verdict
	// VersionErr carries why the version could not be observed, for
	// [VerdictUnrecognized] and [VerdictUnverifiable]. Nil otherwise.
	VersionErr error
	// OtherPaths are the other copies of Name found on PATH, in PATH order,
	// excluding ResolvedPath. Each is shadowed by the resolved copy.
	OtherPaths []string
}

// Range renders the supported range, e.g. ">=1.0.0".
func (t ToolStatus) Range() string { return t.Requirement.Range() }

// Satisfied reports whether a version was ACTUALLY OBSERVED and lies inside
// the range. It is false for every state in which no comparison was made, so
// "nothing was found wrong" can never be rendered as "verified".
func (t ToolStatus) Satisfied() bool { return t.Verdict.Satisfied() }

// DisplayVersion returns the version cell shown for this tool in a report row.
func (t ToolStatus) DisplayVersion() string { return displayVersion(t) }

// DisplayPath returns the resolved-path cell, or a placeholder when missing.
func (t ToolStatus) DisplayPath() string { return displayPath(t) }

// DisplayVerdict returns the parenthesised status cell for this tool.
func (t ToolStatus) DisplayVerdict() string { return verdictLabel(t.Verdict) }

// ShadowWarning returns the one-line shadowing note for this tool without a
// severity marker, or "" when no other copy is on PATH.
func (t ToolStatus) ShadowWarning() string { return shadowMessage(t) }

// Hint renders the shared remediation for this tool, or "" when it is in range
// or its only problem is a probe that did not complete.
func (t ToolStatus) Hint(opts toolreq.HintOptions) string {
	switch t.Verdict {
	case VerdictMissing, VerdictOutOfRange:
		return toolreq.Hint([]toolreq.Requirement{t.Requirement}, opts)
	case VerdictUnrecognized:
		return "→ " + VersionUnrecognizedRemediation
	case VerdictInRange, VerdictUnverifiable:
		return ""
	default:
		return ""
	}
}

// Report is the full preflight report: every required tool plus the
// mandatory-plugin status and the surfaced version information.
type Report struct {
	// Tools lists every required tool in [toolreq] table order.
	Tools []ToolStatus
	// Plugins is the mandatory/recommended plugin status.
	Plugins plugin.PluginReport
	// PluginRequirements is how many plugin requirements the report was
	// classified against, so a VACUOUS pass (an empty registry) is
	// distinguishable from a real one.
	PluginRequirements int
	// Versions surfaces the CLI, mintaka, plugin and orion reusable-ref
	// versions so `gol preflight` answers "what versions is Golem using?".
	Versions Versions
}

// Versions captures the version coordinates surfaced by the preflight report:
// the running CLI, the installed mintaka (and the major Golem requires),
// the pinned orion reusable-action/workflow refs the generators emit, and each
// installed plugin's targeted Golem major.
type Versions struct {
	// CLIVersion is the running Golem CLI version string (cmd.Version).
	CLIVersion string
	// CLIMajor is the running CLI major, or 0 when it cannot be parsed.
	CLIMajor int
	// MintakaVersion is the installed mintaka version, or "" when it could not
	// be resolved (mintaka absent or errored).
	MintakaVersion string
	// MintakaCompatibleMajor is the mintaka major this CLI is built against.
	MintakaCompatibleMajor int
	// ReusableActionsRef / ReusableWorkflowsRef are the pinned orion refs the
	// generated CI references (e.g. "v1").
	ReusableActionsRef   string
	ReusableWorkflowsRef string
	// Plugins lists each installed plugin's version and targeted Golem major.
	Plugins []PluginVersion
}

// PluginVersion is one installed plugin's version coordinates for the report.
type PluginVersion struct {
	// Name is the plugin's manifest name.
	Name string
	// Version is the plugin's manifest version.
	Version string
	// GolemMajor is the Golem major the plugin targets (manifest golemMajor).
	GolemMajor int
	// CompatibleWithCLI reports whether GolemMajor matches the running CLI
	// major. It is only meaningful when the CLI major is known (> 0); when it is
	// unknown this is true (nothing to flag).
	CompatibleWithCLI bool
}

// MintakaSkewed reports whether a resolved mintaka version's major differs from
// the major this CLI requires. A "" (unresolved) mintaka version is not skewed
// (it is simply unknown), so it does not count.
func (v Versions) MintakaSkewed() bool {
	if v.MintakaVersion == "" {
		return false
	}
	major, err := mintaka.MajorOf(v.MintakaVersion)
	if err != nil {
		return false
	}
	return major != v.MintakaCompatibleMajor
}

// MissingTools returns the tools that do not resolve on PATH at all.
func (r Report) MissingTools() []ToolStatus { return r.toolsWithVerdict(VerdictMissing) }

// OutOfRangeTools returns the tools whose binary reported a version outside
// its supported range.
func (r Report) OutOfRangeTools() []ToolStatus { return r.toolsWithVerdict(VerdictOutOfRange) }

// UnrecognizedTools returns the tools whose probe completed but whose output was
// not recognised, so their range is no longer being enforced.
func (r Report) UnrecognizedTools() []ToolStatus { return r.toolsWithVerdict(VerdictUnrecognized) }

// UnverifiableTools returns the tools whose version probe did not complete.
func (r Report) UnverifiableTools() []ToolStatus { return r.toolsWithVerdict(VerdictUnverifiable) }

// ShadowedTools returns the tools with at least one other copy on PATH.
func (r Report) ShadowedTools() []ToolStatus {
	out := make([]ToolStatus, 0, len(r.Tools))
	for _, t := range r.Tools {
		if len(t.OtherPaths) > 0 {
			out = append(out, t)
		}
	}
	return out
}

// toolsWithVerdict filters the tools by verdict, preserving table order.
func (r Report) toolsWithVerdict(v Verdict) []ToolStatus {
	out := make([]ToolStatus, 0, len(r.Tools))
	for _, t := range r.Tools {
		if t.Verdict == v {
			out = append(out, t)
		}
	}
	return out
}

// HasMissingMandatory reports whether any required tool does not resolve, or a
// mandatory plugin is missing or disabled. Shadowing is a note, not a failure.
func (r Report) HasMissingMandatory() bool {
	return len(r.MissingTools()) > 0 || r.Plugins.HasFindings()
}

// ReportOptions configures [BuildReport].
type ReportOptions struct {
	// PluginDir is the directory scanned for installed plugins, typically
	// config.PluginDir(). An empty or missing directory reports every mandatory
	// plugin as missing.
	PluginDir string

	// CLIVersion is the running Golem CLI version string, surfaced in the
	// version report. Supplied by the caller (cmd.Version).
	CLIVersion string

	// CLIMajor is the running CLI major (0 when unparseable). It flags plugin
	// golemMajor mismatches in the report.
	CLIMajor int

	// MintakaVersion is the resolved mintaka version, or "" when it could not be
	// resolved. It is supplied by the caller so [BuildReport] stays subprocess-
	// free (the caller owns the one mintaka subprocess the report needs).
	MintakaVersion string

	// ReusableActionsRef / ReusableWorkflowsRef are the pinned orion refs the
	// generators emit (generators.ReusableActionsVersion / …WorkflowsVersion),
	// surfaced so the report shows which orion refs Golem generates.
	ReusableActionsRef   string
	ReusableWorkflowsRef string
}

// BuildReport assembles the report for the required tools, the mandatory
// plugins, and the surfaced version information.
//
// The tool rows reuse the gate's sweep ([verifyTools]) — the same PATH lookup,
// the same probes under the same shared deadline — so the report and the gate
// can never disagree about which version is installed. An all-absent toolchain
// performs no subprocess at all, and this runs only for the explicit
// `gol preflight` command, never on any command's hot path.
func BuildReport(opts ReportOptions) Report {
	results := verifyTools(toolreq.All())
	tools := make([]ToolStatus, 0, len(results))
	for _, r := range results {
		tools = append(tools, ToolStatus{
			Requirement:     r.Requirement,
			Name:            r.Binary,
			ResolvedPath:    r.Path,
			ResolvedVersion: r.Found,
			Verdict:         r.Verdict,
			VersionErr:      r.Err,
			OtherPaths:      otherPathCopies(r.Binary, r.Path),
		})
	}
	discovered := discoverPluginsForReport(opts.PluginDir)
	return Report{
		Tools:              tools,
		Plugins:            pluginReportFrom(discovered),
		PluginRequirements: pluginRequirementCountFn(),
		Versions:           buildVersions(opts, discovered),
	}
}

// otherPathCopies returns every copy of name in a PATH directory other than the
// one that resolved, in PATH order and without duplicates. They are the copies
// the resolved one shadows — the case where `which -a helm` lists more than one
// and only the first runs.
func otherPathCopies(name, resolved string) []string {
	out := []string{}
	var seen []os.FileInfo
	if info, err := statFn(resolved); resolved != "" && err == nil {
		seen = append(seen, info)
	}
	for _, dir := range filepath.SplitList(getenvFn("PATH")) {
		if dir == "" {
			continue
		}
		cand := filepath.Join(dir, name)
		info, ok := executableFileInfo(cand)
		if !ok || alreadySeen(seen, info) {
			continue
		}
		seen = append(seen, info)
		out = append(out, cand)
	}
	return out
}

// alreadySeen reports whether info is the same file as one already recorded.
// Comparing file identity, not path strings, is what keeps a merged-/usr
// system (/bin -> /usr/bin, both on PATH) from reporting every tool as
// shadowing itself.
func alreadySeen(seen []os.FileInfo, info os.FileInfo) bool {
	for _, s := range seen {
		if os.SameFile(s, info) {
			return true
		}
	}
	return false
}

// executableFileInfo stats path and reports whether it is a regular file with
// an execute bit — the same test exec.LookPath applies, so a stray
// non-executable file is never reported as a shadowed copy.
func executableFileInfo(path string) (os.FileInfo, bool) {
	info, err := statFn(path)
	if err != nil || info.IsDir() || info.Mode().Perm()&0o111 == 0 {
		return nil, false
	}
	return info, true
}

// discoverPluginsForReport discovers installed plugins for the report, returning
// nil on any discovery error so the tool/version report is never blocked by
// plugin I/O.
func discoverPluginsForReport(pluginDir string) []*plugin.DiscoveredPlugin {
	discovered, err := pluginDiscoverFn(pluginDir)
	if err != nil {
		return nil
	}
	return discovered
}

// buildVersions assembles the [Versions] section from the caller-supplied
// coordinates and the discovered plugins.
func buildVersions(opts ReportOptions, discovered []*plugin.DiscoveredPlugin) Versions {
	return Versions{
		CLIVersion:             opts.CLIVersion,
		CLIMajor:               opts.CLIMajor,
		MintakaVersion:         opts.MintakaVersion,
		MintakaCompatibleMajor: mintaka.CompatibleMajor,
		ReusableActionsRef:     opts.ReusableActionsRef,
		ReusableWorkflowsRef:   opts.ReusableWorkflowsRef,
		Plugins:                pluginVersions(discovered, opts.CLIMajor),
	}
}

// pluginVersions maps discovered plugins to their report version coordinates,
// flagging any whose golemMajor differs from a known CLI major.
func pluginVersions(discovered []*plugin.DiscoveredPlugin, cliMajor int) []PluginVersion {
	out := make([]PluginVersion, 0, len(discovered))
	for _, p := range discovered {
		if p == nil || p.Manifest == nil {
			continue
		}
		out = append(out, PluginVersion{
			Name:              p.Manifest.Name,
			Version:           p.Manifest.Version,
			GolemMajor:        p.Manifest.GolemMajor,
			CompatibleWithCLI: cliMajor <= 0 || p.Manifest.GolemMajor == cliMajor,
		})
	}
	return out
}

// pluginReportFrom classifies the given discovered plugins against the
// compiled-in mandatory/recommended registry. An empty registry (the F1
// default) yields an empty report without classifying; otherwise it delegates
// to [plugin.CheckPlugins].
func pluginReportFrom(discovered []*plugin.DiscoveredPlugin) plugin.PluginReport {
	if pluginRequirementCountFn() == 0 {
		return plugin.PluginReport{}
	}
	return pluginCheckFn(discovered)
}

// ── rendering ───────────────────────────────────────────────────────────────

// RenderReport writes the deterministic, uncolored report to w: a versions
// section (CLI, mintaka, orion refs, plugins), a tools section (name, observed
// version, supported range, resolved path, verdict, with a shadowing sub-line
// where applicable) followed by a plugins section. It is the golden-tested
// content renderer; the `gol preflight` command layers styling on top of the
// same [Report] data.
func RenderReport(w io.Writer, r Report) {
	renderVersions(w, r.Versions)
	renderTools(w, r.Tools)
	renderPlugins(w, r)
}

// renderVersions writes the version-coordinates section: the running CLI, the
// installed mintaka (flagged when its major is skewed), the pinned orion
// reusable refs, and each installed plugin's targeted Golem major.
func renderVersions(w io.Writer, v Versions) {
	_, _ = fmt.Fprintln(w, "Versions:")
	_, _ = fmt.Fprintf(w, "  golem CLI:         %s\n", displayValue(v.CLIVersion))
	_, _ = fmt.Fprintf(w, "  mintaka:            %s\n", renderMintakaVersion(v))
	_, _ = fmt.Fprintf(w, "  orion-actions ref:  %s\n", displayValue(v.ReusableActionsRef))
	_, _ = fmt.Fprintf(w, "  orion-workflows ref: %s\n", displayValue(v.ReusableWorkflowsRef))
	renderPluginVersions(w, v.Plugins)
}

// renderMintakaVersion formats the mintaka cell, appending the required major
// and a skew marker when the installed major is incompatible or unresolved.
func renderMintakaVersion(v Versions) string {
	if v.MintakaVersion == "" {
		return fmt.Sprintf("(unresolved; requires major %d)", v.MintakaCompatibleMajor)
	}
	if v.MintakaSkewed() {
		return fmt.Sprintf("%s  ⚠ incompatible: requires major %d", v.MintakaVersion, v.MintakaCompatibleMajor)
	}
	return fmt.Sprintf("%s  (compatible major %d)", v.MintakaVersion, v.MintakaCompatibleMajor)
}

// renderPluginVersions writes one line per installed plugin with its version and
// targeted Golem major, marking any whose major differs from the CLI.
func renderPluginVersions(w io.Writer, plugins []PluginVersion) {
	if len(plugins) == 0 {
		_, _ = fmt.Fprintln(w, "  plugins:            (none installed)")
		return
	}
	_, _ = fmt.Fprintln(w, "  plugins:")
	for _, p := range plugins {
		line := fmt.Sprintf("    • %s %s (golemMajor %d)", p.Name, p.Version, p.GolemMajor)
		if !p.CompatibleWithCLI {
			line += "  ⚠ differs from CLI major"
		}
		_, _ = fmt.Fprintln(w, line)
	}
}

// renderPluginPass writes the no-findings line, distinguishing a REAL pass from
// a VACUOUS one. An empty requirement registry produces no findings for the same
// reason an empty question paper produces no wrong answers, and drawing the two
// identically is what let "nothing was checked" read as "everything is fine".
func renderPluginPass(w io.Writer, requirements int) {
	if requirements == 0 {
		_, _ = fmt.Fprintln(w, "  (no plugin requirements are registered — nothing was verified)")
		return
	}
	_, _ = fmt.Fprintf(w, "  (all %d registered plugin requirements satisfied)\n", requirements)
}

// displayValue returns s, or a clear placeholder when it is empty.
func displayValue(s string) string {
	if s == "" {
		return "(unknown)"
	}
	return s
}

// renderTools writes the aligned tools table.
func renderTools(w io.Writer, tools []ToolStatus) {
	_, _ = fmt.Fprintln(w, "Tools:")
	if len(tools) == 0 {
		_, _ = fmt.Fprintln(w, "  (none)")
		return
	}
	nameW, verW, rangeW, pathW := toolColumnWidths(tools)
	for _, t := range tools {
		_, _ = fmt.Fprintf(w, "  %-*s  %-*s  %-*s  %-*s  (%s)\n",
			nameW, t.Name, verW, displayVersion(t), rangeW, t.Range(), pathW, displayPath(t), verdictLabel(t.Verdict))
		if msg := shadowMessage(t); msg != "" {
			_, _ = fmt.Fprintf(w, "    ⚠ %s\n", msg)
		}
	}
}

// displayVersion returns the version cell. Every value it can return is either
// an OBSERVATION of the binary at the resolved path or an explicit admission
// that no observation was made. The switch is exhaustive over [Verdict].
func displayVersion(t ToolStatus) string {
	switch t.Verdict {
	case VerdictInRange, VerdictOutOfRange:
		return t.ResolvedVersion
	case VerdictUnrecognized, VerdictUnverifiable:
		return "(unverified)"
	case VerdictMissing:
		return "-"
	default:
		return "(unclassified)"
	}
}

// verdictLabel is the human status cell. The switch is exhaustive over
// [Verdict]; an unclassified verdict never reads as a success.
func verdictLabel(v Verdict) string {
	switch v {
	case VerdictInRange:
		return "in range"
	case VerdictOutOfRange:
		return "OUT OF RANGE"
	case VerdictMissing:
		return "missing"
	case VerdictUnrecognized:
		return "version unrecognized"
	case VerdictUnverifiable:
		return "version unverifiable"
	default:
		return "unclassified"
	}
}

// displayPath returns the resolved-path cell, or a clear placeholder when the
// tool is missing.
func displayPath(t ToolStatus) string {
	if t.ResolvedPath == "" {
		return "(not found)"
	}
	return t.ResolvedPath
}

// shadowMessage returns the shadowing note for a tool, or "" when no other copy
// is on PATH.
func shadowMessage(t ToolStatus) string {
	if len(t.OtherPaths) == 0 {
		return ""
	}
	if t.ResolvedPath == "" {
		return ""
	}
	return fmt.Sprintf("%s also on PATH (shadowed by %s): %s",
		t.Name, t.ResolvedPath, strings.Join(t.OtherPaths, ", "))
}

// toolColumnWidths computes the column widths so the table aligns.
func toolColumnWidths(tools []ToolStatus) (nameW, verW, rangeW, pathW int) {
	for _, t := range tools {
		nameW = max(nameW, len(t.Name))
		verW = max(verW, len(displayVersion(t)))
		rangeW = max(rangeW, len(t.Range()))
		pathW = max(pathW, len(displayPath(t)))
	}
	return nameW, verW, rangeW, pathW
}

// renderPlugins writes the plugin status section. It takes the whole report
// because the number of requirements classified is what separates a real pass
// from a vacuous one.
func renderPlugins(w io.Writer, r Report) {
	pr := r.Plugins
	_, _ = fmt.Fprintln(w, "Plugins:")
	// Findings are rendered first and unconditionally: whatever the registry
	// count says, something that WAS found must never be suppressed by the
	// branch that explains why nothing could be.
	if !pr.HasFindings() && len(pr.Warnings) == 0 {
		renderPluginPass(w, r.PluginRequirements)
		return
	}
	for _, req := range pr.Missing {
		_, _ = fmt.Fprintf(w, "  ✗ %s (mandatory, not installed)\n", req.Name)
	}
	for _, req := range pr.Disabled {
		_, _ = fmt.Fprintf(w, "  ✗ %s (mandatory, disabled)\n", req.Name)
	}
	for _, msg := range pr.Warnings {
		_, _ = fmt.Fprintf(w, "  ⚠ %s\n", msg)
	}
}
