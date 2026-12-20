// Package cmd — preflight_cmd.go adds the explicit `gol preflight` command
// (Golem): the authoritative answer to "what is Golem actually
// using?".
//
// Unlike the implicit preflight wired into the root PersistentPreRunE (see
// preflight.go), this command deliberately IGNORES the success cache and always
// performs a full check, then prints a report: for every required tool, the copy
// that wins PATH, the version that binary actually reports, the range this CLI
// supports, and every other copy further down PATH that it shadows.
//
// It NEVER installs anything. Bare mode reports; `--check` and CI gate.
// `--json` emits the same findings as a stable machine document, which the
// opt-in `tools` plugin consumes instead of re-implementing the probes.
//
// removed-vocabulary:allow — names the command this one replaced.
// It replaces the removed `gol init --env-only` environment report.
//
// `preflight` is on the implicit-preflight skip list (see skipPreflightCommands)
// so running it does NOT trigger the PersistentPreRun preflight a second time.
package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
	"github.com/duplicateguid/golem/projects/golem/internal/semverplugin"
	"github.com/spf13/cobra"
)

// preflightCheckOnly is bound to `--check`: exit non-zero on any missing,
// out-of-range or unrecognized required tool, a missing mandatory plugin, or a
// missing or incompatible semver plugin. It suits CI gating and validating a
// runner image.
var preflightCheckOnly bool

// Flag names, shared by registration and the mutual-exclusion rules.
const (
	flagListMandatory  = "list-mandatory"
	flagPreflightJSON  = "json"
	flagPreflightCheck = "check"
)

// preflightListMandatory is bound to `--list-mandatory`: print the required
// tools and their ranges in a machine-readable form and check nothing. It is
// how the runner image's smoke test derives the tools it must find.
var preflightListMandatory bool

// preflightJSON is bound to `--json`: print the report as the stable
// [preflight.JSONReport] document instead of the styled text.
var preflightJSON bool

// buildReportFn is the seam for assembling the report. Overridable in tests so
// the report is driven without any real tools on the machine.
var buildReportFn = preflight.BuildReport

// requirementsListFn is the seam for the requirements --list-mandatory prints.
var requirementsListFn = toolreq.All

// hintPlatformFn is the seam for the platform hints are rendered for.
var hintPlatformFn = toolreq.CurrentPlatform

// reportSemverVersionFn resolves the installed semver plugin's version for the
// report. It is a seam so tests render the report without an installed plugin;
// a resolution error means the version shows as unresolved.
var reportSemverVersionFn = semverplugin.InstalledVersion

// preflightReportCmd is the explicit `gol preflight` command.
var preflightReportCmd = &cobra.Command{
	Use:   "preflight",
	Short: "Check the required tools against their supported version ranges and report what Golem uses",
	Long: `Run the Golem environment preflight explicitly and print a full report.

Unlike the implicit preflight that guards every command, this bypasses the
success cache and always performs a complete check. It never installs anything:
a missing or out-of-range tool is reported with a copy-pasteable fix
(` + "`gol plugin install tools && gol tools install <tool>`" + `, or a manual download).

For every required tool the report shows the version the binary that wins PATH
actually reports, the range this CLI supports, the resolved path, and every
other copy of the tool further down PATH that the resolved one shadows.
Mandatory plugin status is reported alongside the tools.

Exit status: bare mode reports and exits 0 locally. The gating modes — --check
or CI — exit non-zero when a required tool is missing, outside its supported
range, or its version output is no longer recognised, when a mandatory plugin is
missing or disabled, or when the semver plugin is missing or its major is
incompatible. A version probe that did not complete never fails any mode.

--json prints the same findings as a stable JSON document (schemaVersion 1;
see the CLI reference) and keeps the same exit status. --list-mandatory checks
nothing: it prints one required tool per line as three tab-separated fields —
the binary looked up on PATH, the supported range, and "public" or "private"
(token-gated download).`,
	RunE: func(cmd *cobra.Command, _ []string) error {
		if preflightListMandatory {
			return listMandatoryTools(cmd.OutOrStdout())
		}
		return runPreflightReport(cmd, preflightCheckOnly)
	},
}

func init() {
	flags := preflightReportCmd.Flags()
	flags.BoolVar(&preflightCheckOnly, flagPreflightCheck, false,
		"Gate: exit non-zero if a required tool is missing, outside its supported range or unrecognised "+
			"(suitable for CI and image validation). Never installs.")
	flags.BoolVar(&preflightJSON, flagPreflightJSON, false,
		"Print the report as a stable JSON document (schemaVersion 1) on stdout.")
	flags.BoolVar(&preflightListMandatory, flagListMandatory, false,
		"Print the required tools as tab-separated '<binary> <range> <public|private>' lines and exit "+
			"without checking anything.")
	preflightReportCmd.MarkFlagsMutuallyExclusive(flagListMandatory, flagPreflightCheck)
	preflightReportCmd.MarkFlagsMutuallyExclusive(flagListMandatory, flagPreflightJSON)
	rootCmd.AddCommand(preflightReportCmd)
}

// listMandatoryTools writes the required tools to w, one per line as
// `<binary>\t<range>\t<public|private>`, in table order.
func listMandatoryTools(w io.Writer) error {
	for _, r := range requirementsListFn() {
		visibility := "public"
		if r.Private {
			visibility = "private"
		}
		if _, err := fmt.Fprintf(w, "%s\t%s\t%s\n", r.Binary, r.Range(), visibility); err != nil {
			return fmt.Errorf("write required tool list: %w", err)
		}
	}
	return nil
}

// runPreflightReport performs the always-on, uncached preflight for the explicit
// command: it builds and renders the report, warns about advisory findings, and
// returns the gate error for the mode.
func runPreflightReport(cmd *cobra.Command, checkOnly bool) error {
	stderr := cmd.ErrOrStderr()
	ci := isCIFn()

	pluginDir := pluginDirFn()
	report := buildReportFn(preflight.ReportOptions{
		PluginDir:     pluginDir,
		CLIVersion:    Version,
		CLIMajor:      cliMajor(),
		SemverVersion: resolveSemverVersion(pluginDir),
		ReusableCIRef: generators.ReusableCIRef,
	})
	hints := toolreq.HintOptions{Platform: hintPlatformFn(), CI: ci}

	gating := checkOnly || ci
	if preflightJSON {
		if err := writePreflightJSON(cmd.OutOrStdout(), report, hints); err != nil {
			return err
		}
	} else {
		renderPreflightReport(cmd, report, hints)
	}
	warnPreflightAdvisories(report, gating, stderr)
	return preflightGateError(report, gating)
}

// writePreflightJSON writes the stable machine document for --json.
func writePreflightJSON(w io.Writer, r preflight.Report, hints toolreq.HintOptions) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(preflight.NewJSONReport(r, Version, hints)); err != nil {
		return fmt.Errorf("write preflight JSON: %w", err)
	}
	return nil
}

// preflightGateError maps a report onto the command's exit status.
//
// Bare local mode reports and never gates: the same findings the
// implicit gate only warns about locally. The gating modes — --check and CI —
// fail on a missing, out-of-range or unrecognized tool, a missing or disabled
// mandatory plugin, and a missing or skewed semver plugin. A probe that never completed is
// deliberately not fatal in any mode: that fault is environmental and
// transient. [errors.Join] returns nil when nothing fatal was collected.
func preflightGateError(r preflight.Report, gating bool) error {
	if !gating {
		return nil
	}
	var errs []error
	if r.HasMissingMandatory() {
		errs = append(errs, newPreflightMissingError(r))
	}
	errs = append(errs, newPreflightVersionError(r))
	return errors.Join(errs...)
}

// warnPreflightAdvisories prints the findings that do not fail the current mode,
// so nothing the report knows is withheld from the operator: an incomplete
// probe in every mode, and in bare local mode everything the gating modes
// would have failed on.
func warnPreflightAdvisories(r preflight.Report, gating bool, stderr io.Writer) {
	for _, t := range r.UnverifiableTools() {
		_, _ = fmt.Fprintf(stderr,
			"warning: preflight could not verify the version of %s at %s: %v\n",
			t.Name, t.ResolvedPath, t.VersionErr)
	}
	if gating {
		return
	}
	if r.HasMissingMandatory() {
		_, _ = fmt.Fprintf(stderr, "warning: %v\n", newPreflightMissingError(r))
	}
	if err := newPreflightVersionError(r); err != nil {
		_, _ = fmt.Fprintf(stderr, "warning: %v\n", err)
	}
}

// newPreflightVersionError builds the gating-mode failure for a toolchain that
// is PRESENT BUT NOT SUPPORTED, naming each tool, the version it reports and the
// range this CLI supports. It returns nil when no such finding exists.
func newPreflightVersionError(r preflight.Report) error {
	var b strings.Builder
	writeVersionFindings(&b, r)
	if b.Len() == 0 {
		return nil
	}
	return errors.New("preflight failed: the toolchain is outside the supported ranges" + b.String())
}

// writeVersionFindings appends one actionable line per version finding: tools
// outside their range, tools whose range this CLI has silently stopped
// enforcing, and a missing or skewed semver plugin.
func writeVersionFindings(b *strings.Builder, r preflight.Report) {
	for _, t := range r.OutOfRangeTools() {
		_, _ = fmt.Fprintf(b, "\n  • tool %s is %s but this CLI supports %s (resolved %s)",
			t.Name, t.ResolvedVersion, t.Range(), t.DisplayPath())
	}
	for _, t := range r.UnrecognizedTools() {
		_, _ = fmt.Fprintf(b,
			"\n  • tool %s reported a version this CLI did not recognise, so its %s range is no longer enforced (resolved %s): %v",
			t.Name, t.Range(), t.DisplayPath(), t.VersionErr)
	}
	switch {
	case r.Versions.SemverVersion == "":
		_, _ = fmt.Fprintf(b, "\n  • %v: %s", semverplugin.ErrNotInstalled, semverplugin.InstallHint)
	case r.Versions.SemverSkewed():
		_, _ = fmt.Fprintf(b, "\n  • the semver plugin is %s but this CLI requires major %d",
			r.Versions.SemverVersion, r.Versions.SemverCompatibleMajor)
	}
}

// resolveSemverVersion best-effort resolves the installed semver plugin version
// for the report. The report renders a failure as unresolved rather than
// aborting the command.
func resolveSemverVersion(pluginDir string) string {
	ver, err := reportSemverVersionFn(pluginDir)
	if err != nil {
		return ""
	}
	return ver
}

// renderPreflightReport prints the styled report, reusing the lipgloss
// renderers in internal/generators. The report is driven entirely by the
// structured [preflight.Report], so its content matches the deterministic
// [preflight.RenderReport], plus each finding's remediation hint.
func renderPreflightReport(cmd *cobra.Command, r preflight.Report, hints toolreq.HintOptions) {
	generators.SetOutput(cmd.OutOrStdout())
	defer generators.ResetOutput()

	generators.PrintHeader("Versions")
	printVersions(r.Versions)

	generators.PrintHeader("Required tools")
	for _, t := range r.Tools {
		printToolStatus(t, hints)
	}

	generators.PrintHeader("Plugins")
	printPluginStatus(r)
}

// printVersions prints the styled version-coordinates block: the running CLI,
// the installed semver plugin (a warning when its major is skewed or
// unresolved), the reusable CI ref, and each plugin's targeted Golem major.
func printVersions(v preflight.Versions) {
	generators.PrintInfo(fmt.Sprintf("golem CLI: %s", displayOrUnknown(v.CLIVersion)))
	printSemverVersion(v)
	generators.PrintInfo(fmt.Sprintf("golem CI ref: %s", displayOrUnknown(v.ReusableCIRef)))
	printPluginVersions(v.Plugins)
}

// printSemverVersion prints the semver plugin line with the appropriate
// severity: a warning when unresolved or major-skewed, informational when
// compatible.
func printSemverVersion(v preflight.Versions) {
	switch {
	case v.SemverVersion == "":
		generators.PrintWarn(fmt.Sprintf("semver plugin: unresolved (requires major %d) — %s",
			v.SemverCompatibleMajor, semverplugin.InstallHint))
	case v.SemverSkewed():
		generators.PrintWarn(fmt.Sprintf("semver plugin: %s — incompatible, requires major %d",
			v.SemverVersion, v.SemverCompatibleMajor))
	default:
		generators.PrintInfo(fmt.Sprintf("semver plugin: %s (compatible major %d)",
			v.SemverVersion, v.SemverCompatibleMajor))
	}
}

// printPluginVersions prints one line per installed plugin, warning on any whose
// targeted Golem major differs from the CLI.
func printPluginVersions(plugins []preflight.PluginVersion) {
	if len(plugins) == 0 {
		generators.PrintInfo("plugins: (none installed)")
		return
	}
	for _, p := range plugins {
		line := fmt.Sprintf("plugin %s %s (golemMajor %d)", p.Name, p.Version, p.GolemMajor)
		if p.CompatibleWithCLI {
			generators.PrintInfo(line)
		} else {
			generators.PrintWarn(line + " — outside the golem versions it supports")
		}
	}
}

// displayOrUnknown returns s or a clear placeholder when it is empty.
func displayOrUnknown(s string) string {
	if s == "" {
		return "(unknown)"
	}
	return s
}

// printToolStatus prints one styled tool line, a shadowing sub-line when other
// copies are on PATH, and the remediation hint for a finding.
func printToolStatus(t preflight.ToolStatus, hints toolreq.HintOptions) {
	line := fmt.Sprintf("%s  %s  %s  %s  (%s)",
		t.Name, t.DisplayVersion(), t.Range(), t.DisplayPath(), t.DisplayVerdict())
	if t.Satisfied() {
		generators.PrintStatus(line)
	} else {
		generators.PrintWarn(line)
	}
	if s := t.ShadowWarning(); s != "" {
		generators.PrintInfo(s)
	}
	if h := t.Hint(hints); h != "" {
		for _, l := range strings.Split(h, "\n") {
			generators.PrintInfo(l)
		}
	}
}

// printPluginStatus prints the mandatory-plugin status: satisfied is a single
// success line; each missing or disabled mandatory plugin is a warning, and
// recommended-plugin notes are informational.
//
// It takes the whole [preflight.Report] rather than the plugin sub-report
// because the number of requirements the classification ran against is what
// separates a real pass from a vacuous one.
func printPluginStatus(r preflight.Report) {
	pr := r.Plugins
	// Findings are printed first and unconditionally: whatever the registry
	// count says, something that WAS found must never be suppressed by the
	// branch that explains why nothing could be.
	if !pr.HasFindings() && len(pr.Warnings) == 0 {
		printPluginPass(r.PluginRequirements)
		return
	}
	for _, req := range pr.Missing {
		generators.PrintWarn(fmt.Sprintf("%s (mandatory, not installed)", req.Name))
	}
	for _, req := range pr.Disabled {
		generators.PrintWarn(fmt.Sprintf("%s (mandatory, disabled)", req.Name))
	}
	for _, msg := range pr.Warnings {
		generators.PrintInfo(msg)
	}
}

// printPluginPass prints the no-findings line, distinguishing a REAL pass from a
// VACUOUS one. "✓ all mandatory plugins satisfied" used to be printed whenever
// no finding existed — which is also true when there are ZERO requirements, so a
// registry that verified nothing rendered exactly like one that verified
// everything. The success marker is now reserved for the case where there
// was something to satisfy.
func printPluginPass(requirements int) {
	if requirements == 0 {
		generators.PrintInfo("no plugin requirements are registered — nothing was verified")
		return
	}
	generators.PrintStatus(fmt.Sprintf("all %d registered plugin requirements satisfied", requirements))
}

// newPreflightMissingError builds the actionable finding for missing required
// tools and missing or disabled mandatory plugins, naming each one.
func newPreflightMissingError(r preflight.Report) error {
	var b strings.Builder
	b.WriteString("preflight failed: required items are missing")
	for _, t := range r.MissingTools() {
		_, _ = fmt.Fprintf(&b, "\n  • tool %s (supported: %s)", t.Name, t.Range())
	}
	for _, req := range r.Plugins.Missing {
		_, _ = fmt.Fprintf(&b, "\n  • plugin %s (not installed)", req.Name)
	}
	for _, req := range r.Plugins.Disabled {
		_, _ = fmt.Fprintf(&b, "\n  • plugin %s (disabled)", req.Name)
	}
	return errors.New(b.String())
}
