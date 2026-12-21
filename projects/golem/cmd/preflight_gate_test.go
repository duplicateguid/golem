package cmd

import (
	"regexp"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
)

// preflight_gate_test.go covers the preflight gate at the command
// layer.
//
// `gol preflight --check` — the command its own help calls "suitable
// for CI gating" — exited 0 on an unsupported toolchain, and exited 0 while
// printing "semver plugin: 9.9.9 — incompatible, requires major 1".
//
// The ✓ must mark a POSITIVE verification — a version observed
// and compared — never the mere absence of a detected finding.
//
// bare LOCAL `gol preflight` reports and exits 0 even with missing,
// out-of-range or unrecognized tools, a missing plugin or a semver skew, and
// prints those findings as warnings on stderr. `--check` and CI fail on them.
// An unverifiable probe never fails any mode.

// TestPrintToolStatus_ReservesSuccessMarkerForInRange asserts the ✓ is a claim
// about an OBSERVATION inside the range. Every other verdict — including the
// zero value, which nothing has classified — renders without it.
func TestPrintToolStatus_ReservesSuccessMarkerForInRange(t *testing.T) {
	const ok = "✓"
	unclassified := rangeCmdTool(t, "task", "3.40.0", preflight.VerdictInRange)
	unclassified.Verdict = 0
	tests := []struct {
		name     string
		tool     preflight.ToolStatus
		wantTick bool
		want     []string
	}{
		{name: "observed in range is the only success", wantTick: true,
			tool: rangeCmdTool(t, "task", "3.52.0", preflight.VerdictInRange),
			want: []string{"task", "3.52.0", ">=3.40.0", "(in range)"}},
		{name: "out of range is not a success",
			tool: rangeCmdTool(t, "task", "3.12.0", preflight.VerdictOutOfRange),
			want: []string{"task", "3.12.0", ">=3.40.0", "OUT OF RANGE"}},
		{name: "a version that could not be read is not a success",
			tool: rangeCmdTool(t, "syft", "", preflight.VerdictUnverifiable),
			want: []string{"syft", "(unverified)", "version unverifiable"}},
		{name: "a version this CLI no longer recognises is not a success",
			tool: rangeCmdTool(t, "syft", "", preflight.VerdictUnrecognized),
			want: []string{"syft", "(unverified)", "version unrecognized"}},
		{name: "a missing tool is not a success",
			tool: rangeCmdTool(t, "grype", "", preflight.VerdictMissing),
			want: []string{"grype", "missing", "(not found)"}},
		{name: "an unclassified row is not a success", tool: unclassified,
			want: []string{"task", "(unclassified)", "unclassified"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := captureGenerators(t, func() { printToolStatus(tc.tool, rangeCmdHints(false)) })
			assertRowTicked(t, out, tc.tool.Name, tc.wantTick)
			if !tc.wantTick && !strings.Contains(rowFor(out, tc.tool.Name), "⚠") {
				t.Errorf("a row that is not a success must carry the warning marker; got:\n%s", out)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("output missing %q; got:\n%s", want, out)
				}
			}
		})
	}
}

// ── the gate ──────────────────────────────────────────────────

// gateMode is one of the ways the command runs. --check and CI are the
// documented GATING modes; bare local reports.
type gateMode struct {
	name      string
	checkOnly bool
	ci        bool
	// gating says whether a gating finding must be fatal in this mode.
	gating bool
}

func gateModes() []gateMode {
	return []gateMode{
		{name: "bare local", gating: false},
		{name: "--check", checkOnly: true, gating: true},
		{name: "CI", ci: true, gating: true},
		{name: "CI --check", checkOnly: true, ci: true, gating: true},
	}
}

// ansiPattern matches the SGR escape sequences lipgloss interleaves through a
// styled line. They must be stripped before a row is matched by field: the
// renderer emits the marker and the name in separate colour spans, so a raw
// line's second field is "\x1b[m\x1b[38;2;…mtask" rather than "task". Matching
// the raw text finds nothing, and a helper that silently finds nothing is how an
// assertion stops asserting.
var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// stripANSI removes styling so rendered text can be matched structurally.
func stripANSI(s string) string { return ansiPattern.ReplaceAllString(s, "") }

// rowFor returns the rendered report line for a named tool, or "" when the tool
// has no row. Rows are matched by the tool name in leading position, so neither
// a resolved path containing the same word, a shadowing sub-line about the same
// tool, nor a hint line naming it can be mistaken for the row itself.
//
// It returns the ANSI-stripped line; callers assert on the marker, which
// survives stripping.
func rowFor(report, tool string) string {
	for _, line := range strings.Split(report, "\n") {
		clean := stripANSI(line)
		// Hint lines start with "→" or continue with "or …" (toolreq.Hint).
		trimmed := strings.TrimSpace(clean)
		if strings.Contains(clean, "also on PATH") || strings.HasPrefix(trimmed, "→") ||
			strings.HasPrefix(trimmed, "or ") {
			continue
		}
		fields := strings.Fields(clean)
		// A row reads "<marker> <name> …", or "<name> …" when unmarked.
		for _, i := range []int{0, 1} {
			if i < len(fields) && fields[i] == tool {
				return clean
			}
		}
	}
	return ""
}

// TestRowFor_FindsStyledRows guards the guard. rowFor silently returning "" for
// every input would make every assertion built on it vacuous, so its ability to
// find a row in real styled output is asserted directly — including that it does
// NOT match a shadowing sub-line or a hint line that names the same tool.
func TestRowFor_FindsStyledRows(t *testing.T) {
	shadowed := rangeCmdTool(t, "task", "3.12.0", preflight.VerdictOutOfRange)
	shadowed.OtherPaths = []string{"/usr/bin/task"}
	out := captureGenerators(t, func() { printToolStatus(shadowed, rangeCmdHints(false)) })

	row := rowFor(out, "task")
	if row == "" {
		t.Fatalf("rowFor found no row in styled output:\n%q", out)
	}
	if !strings.Contains(row, "3.12.0  >=3.40.0") {
		t.Errorf("rowFor returned the wrong line: %q", row)
	}
	if strings.Contains(row, "also on PATH") || strings.Contains(row, "gol tools install") {
		t.Errorf("rowFor matched a sub-line instead of the row: %q", row)
	}
	if rowFor(out, "grype") != "" {
		t.Errorf("rowFor matched a tool that has no row")
	}
}

// assertRowTicked asserts whether a tool's row carries the success marker. This
// is checked PER MODE, because the exit code and the rendering are independent
// and it is the rendering that an operator actually reads.
func assertRowTicked(t *testing.T, report, tool string, wantTick bool) {
	t.Helper()
	row := rowFor(report, tool)
	if row == "" {
		t.Fatalf("no rendered row for %q in:\n%s", tool, report)
	}
	if got := strings.Contains(row, "✓"); got != wantTick {
		t.Errorf("row for %q has success marker = %v, want %v; row: %q", tool, got, wantTick, row)
	}
}

// rangeCmdGateScenario is one finding the gate matrix runs in every mode.
type rangeCmdGateScenario struct {
	name string
	// report is what BuildReport returns for this scenario.
	report preflight.Report
	// fatalWhenGating says the finding must produce a non-zero exit in the
	// gating modes; in bare local it is printed as a warning instead.
	fatalWhenGating bool
	// wantFinding must appear in the error (gating) or the stderr warning
	// (bare local).
	wantFinding []string
	// wantStderrEverywhere must appear on stderr in every mode.
	wantStderrEverywhere []string
	// tickedRows / untickedRows name tools whose row must / must not carry the
	// success marker in every mode.
	tickedRows   []string
	untickedRows []string
	// wantInReport must appear in the rendered report in every mode.
	wantInReport []string
}

// rangeCmdGateScenarios is the finding axis of the gate matrix.
func rangeCmdGateScenarios(t *testing.T) []rangeCmdGateScenario {
	t.Helper()
	return []rangeCmdGateScenario{
		{
			name: "every tool in range passes everywhere",
			report: preflight.Report{Tools: []preflight.ToolStatus{
				rangeCmdTool(t, "task", "3.52.0", preflight.VerdictInRange),
				rangeCmdTool(t, "grype", "0.115.0", preflight.VerdictInRange),
			}},
			// The positive control: the marker must still be reachable, or a
			// "strict" gate that never ticks anything would pass this matrix.
			tickedRows:   []string{"task", "grype"},
			wantInReport: []string{"3.52.0", "0.115.0"},
		},
		{
			name: "an out-of-range tool",
			report: preflight.Report{Tools: []preflight.ToolStatus{
				rangeCmdTool(t, "task", "3.12.0", preflight.VerdictOutOfRange),
				rangeCmdTool(t, "grype", "0.115.0", preflight.VerdictInRange),
			}},
			fatalWhenGating: true,
			wantFinding:     []string{"task", "3.12.0", ">=3.40.0"},
			tickedRows:      []string{"grype"},
			untickedRows:    []string{"task"},
			wantInReport:    []string{"3.12.0", "OUT OF RANGE", "gol tools install task"},
		},
		{
			name: "a missing tool",
			report: preflight.Report{Tools: []preflight.ToolStatus{
				rangeCmdTool(t, "grype", "", preflight.VerdictMissing),
			}},
			fatalWhenGating: true,
			wantFinding:     []string{"grype", ">=0.115.0"},
			untickedRows:    []string{"grype"},
			wantInReport:    []string{"missing", "gol plugin install tools && gol tools install grype"},
		},
		{
			name: "an unrecognized version",
			report: preflight.Report{Tools: []preflight.ToolStatus{
				rangeCmdTool(t, "syft", "", preflight.VerdictUnrecognized),
			}},
			fatalWhenGating: true,
			wantFinding:     []string{"syft", "did not recognise"},
			untickedRows:    []string{"syft"},
		},
		{
			name: "a missing mandatory plugin",
			report: preflight.Report{Plugins: plugin.PluginReport{
				Missing: []plugin.PluginRequirement{{Name: "generate", Mandatory: true}},
			}},
			fatalWhenGating: true,
			wantFinding:     []string{"plugin generate (not installed)"},
		},
		{
			name: "a disabled mandatory plugin",
			report: preflight.Report{Plugins: plugin.PluginReport{
				Disabled: []plugin.PluginRequirement{{Name: "deploy", Mandatory: true}},
			}},
			fatalWhenGating: true,
			wantFinding:     []string{"plugin deploy (disabled)"},
		},
		{
			name: "a semver plugin major skew",
			report: preflight.Report{
				Versions: preflight.Versions{SemverVersion: "9.9.9", SemverCompatibleMajor: 1},
			},
			fatalWhenGating: true,
			wantFinding:     []string{"semver plugin", "9.9.9", "requires ^1.0.0"},
		},
		{
			name: "a probe that did not complete is advisory in every mode",
			report: preflight.Report{Tools: []preflight.ToolStatus{
				rangeCmdTool(t, "syft", "", preflight.VerdictUnverifiable),
			}},
			// Advisory is not the same as verified: it exits 0 everywhere and
			// still never earns the marker.
			wantStderrEverywhere: []string{"could not verify the version of syft", "probe failed"},
			untickedRows:         []string{"syft"},
			wantInReport:         []string{"(unverified)"},
		},
	}
}

// TestRunPreflightReport_GateMatrix is the gate assertion, run as a
// MODE × FINDING matrix because a gate is exactly the kind of thing that
// quietly stops gating in one mode.
//
// It asserts three independent properties per cell:
//
//   - the EXIT CODE — non-zero only in a gating mode, for a gating finding;
//   - the WARNING — in bare local mode the same finding is printed on stderr,
//     so exiting 0 never means saying nothing;
//   - the RENDERING — which rows carry the success marker, in EVERY mode.
func TestRunPreflightReport_GateMatrix(t *testing.T) {
	for _, tc := range rangeCmdGateScenarios(t) {
		for _, mode := range gateModes() {
			t.Run(tc.name+"/"+mode.name, func(t *testing.T) {
				stubPreflightReportSeams(t)
				swapFunc(t, &isCIFn, func() bool { return mode.ci })
				swapFunc(t, &buildReportFn, func(preflight.ReportOptions) preflight.Report { return withSemver(tc.report) })

				cmd, out, errBuf := newPreflightTestCmd()
				err := runPreflightReport(cmd, mode.checkOnly)

				assertGateOutcome(t, tc, mode, err, errBuf.String())
				assertGateRendering(t, tc, out.String())
			})
		}
	}
}

// assertGateOutcome checks the exit status and where the finding was reported.
func assertGateOutcome(t *testing.T, tc rangeCmdGateScenario, mode gateMode, err error, stderr string) {
	t.Helper()
	wantErr := tc.fatalWhenGating && mode.gating
	if wantErr != (err != nil) {
		t.Fatalf("%s mode: err = %v, want error = %t", mode.name, err, wantErr)
	}
	for _, want := range tc.wantStderrEverywhere {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr missing %q; got:\n%s", want, stderr)
		}
	}
	if !tc.fatalWhenGating {
		return
	}
	reported := stderr
	if wantErr {
		reported = err.Error()
	} else if !strings.Contains(stderr, "warning: preflight failed") {
		t.Errorf("bare local must warn about the finding on stderr; got:\n%s", stderr)
	}
	for _, want := range tc.wantFinding {
		if !strings.Contains(reported, want) {
			t.Errorf("finding should name %q; got:\n%s", want, reported)
		}
	}
}

// assertGateRendering checks the success markers and content of the report.
func assertGateRendering(t *testing.T, tc rangeCmdGateScenario, report string) {
	t.Helper()
	for _, tool := range tc.tickedRows {
		assertRowTicked(t, report, tool, true)
	}
	for _, tool := range tc.untickedRows {
		assertRowTicked(t, report, tool, false)
	}
	for _, want := range tc.wantInReport {
		if !strings.Contains(report, want) {
			t.Errorf("report missing %q; got:\n%s", want, report)
		}
	}
}

// TestRunPreflightReport_NoModeOffersRequired asserts that no mode — bare,
// --check or CI — asks the tools plugin for --required: the flag is retired.
func TestRunPreflightReport_NoModeOffersRequired(t *testing.T) {
	for _, mode := range gateModes() {
		t.Run(mode.name, func(t *testing.T) {
			stubPreflightReportSeams(t)
			swapFunc(t, &isCIFn, func() bool { return mode.ci })
			swapFunc(t, &buildReportFn, func(preflight.ReportOptions) preflight.Report {
				return preflight.Report{Tools: []preflight.ToolStatus{rangeCmdTool(t, "grype", "", preflight.VerdictMissing)}}
			})

			cmd, out, _ := newPreflightTestCmd()
			_ = runPreflightReport(cmd, mode.checkOnly)

			report := stripANSI(out.String())
			if strings.Contains(report, "--required") {
				t.Errorf("report offers the retired --required flag; got:\n%s", report)
			}
		})
	}
}

// TestRunPreflightReport_GatingModesShowAtLeastAsMuchTruth asserts that the
// rendered tool rows must be identical in every mode, so no mode hides what
// another shows. Only the hint differs: CI adds the runner-image line.
func TestRunPreflightReport_GatingModesShowAtLeastAsMuchTruth(t *testing.T) {
	report := preflight.Report{Tools: []preflight.ToolStatus{
		rangeCmdTool(t, "task", "3.12.0", preflight.VerdictOutOfRange),
		rangeCmdTool(t, "grype", "0.115.0", preflight.VerdictInRange),
		rangeCmdTool(t, "syft", "", preflight.VerdictUnverifiable),
	}}

	rendered := map[string]string{}
	for _, mode := range gateModes() {
		t.Run(mode.name, func(t *testing.T) {
			stubPreflightReportSeams(t)
			swapFunc(t, &isCIFn, func() bool { return mode.ci })
			swapFunc(t, &buildReportFn, func(preflight.ReportOptions) preflight.Report { return report })
			cmd, out, _ := newPreflightTestCmd()
			_ = runPreflightReport(cmd, mode.checkOnly)
			rendered[mode.name] = out.String()
			if got := strings.Contains(out.String(), "in CI: bake it into containers/golem-runner"); got != mode.ci {
				t.Errorf("CI image hint present = %t, want %t", got, mode.ci)
			}
		})
	}

	bare := rendered["bare local"]
	for _, mode := range gateModes() {
		for _, tool := range []string{"task", "grype", "syft"} {
			if got, want := rowFor(rendered[mode.name], tool), rowFor(bare, tool); got != want {
				t.Errorf("%s mode renders %s as %q, bare local as %q", mode.name, tool, got, want)
			}
		}
	}
	if rendered["--check"] != bare {
		t.Errorf("--check renders a different report than bare local:\n%s\n--- bare local ---\n%s",
			rendered["--check"], bare)
	}
}

// TestPrintPluginStatus_VacuousPassIsDistinct covers a vacuous pass at the styled
// renderer: "✓ all mandatory plugins satisfied" was printed whenever no finding
// existed, which is also true when there are ZERO requirements. A vacuous pass
// and a real pass rendered identically.
func TestPrintPluginStatus_VacuousPassIsDistinct(t *testing.T) {
	vacuous := captureGenerators(t, func() {
		printPluginStatus(preflight.Report{PluginRequirements: 0})
	})
	genuine := captureGenerators(t, func() {
		printPluginStatus(preflight.Report{PluginRequirements: 2})
	})

	if vacuous == genuine {
		t.Fatalf("zero plugin requirements renders identically to satisfied requirements:\n%s", vacuous)
	}
	if strings.Contains(vacuous, "✓") {
		t.Errorf("nothing was verified, so nothing may be marked as a success; got:\n%s", vacuous)
	}
	if strings.Contains(vacuous, "satisfied") {
		t.Errorf("zero requirements must not claim anything was satisfied; got:\n%s", vacuous)
	}
	if !strings.Contains(genuine, "✓") {
		t.Errorf("a genuinely satisfied registry should be marked as a success; got:\n%s", genuine)
	}
}

// TestPrintPluginStatus_FindingsStillReported guards the branches around the
// vacuous-pass fix.
func TestPrintPluginStatus_FindingsStillReported(t *testing.T) {
	out := captureGenerators(t, func() {
		printPluginStatus(preflight.Report{
			PluginRequirements: 3,
			Plugins: plugin.PluginReport{
				Missing:  []plugin.PluginRequirement{{Name: "generate"}},
				Disabled: []plugin.PluginRequirement{{Name: "deploy"}},
				Warnings: []string{"recommended plugin idp not installed"},
			},
		})
	})
	for _, want := range []string{
		"generate (mandatory, not installed)",
		"deploy (mandatory, disabled)",
		"recommended plugin idp not installed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q; got:\n%s", want, out)
		}
	}
}
