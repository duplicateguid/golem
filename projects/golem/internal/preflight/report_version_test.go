package preflight

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// report_version_test.go covers observed versions against ranges: the
// report used to render the MANIFEST PIN in the version cell, so a wrong
// binary was indistinguishable from a correct one. These tests assert the
// opposite property — every version the report states is an OBSERVATION of the
// file at the resolved path, classified against the supported range, and the
// success marker is reserved for a comparison that actually happened.
//
// The neighbourhood is covered as deliberately as the bug: in range at and
// above the minimum, out of range above and below, absent, a probe that fails,
// times out or is unrecognised. The unverifiable cases matter most — "we could
// not read a version" is the state most likely to regress into a silent pass.

// TestBuildReport_ObservesToolVersions is the core assertion: the report
// states the version the binary REPORTS, classifies it against the range, and
// never presents the range minimum as an observation.
func TestBuildReport_ObservesToolVersions(t *testing.T) {
	tests := []rangeTestObservedCase{
		{name: "at the range minimum", bin: "task", probe: rangeTestProbe{path: "/x/task", version: "3.40.0"},
			wantVerdict: VerdictInRange, wantVersion: "3.40.0", wantCell: "3.40.0"},
		{name: "above the minimum is still in range", bin: "task", probe: rangeTestProbe{path: "/x/task", version: "3.52.0"},
			wantVerdict: VerdictInRange, wantVersion: "3.52.0", wantCell: "3.52.0"},
		{name: "the next major is never flagged", bin: "task", probe: rangeTestProbe{path: "/x/task", version: "4.0.0"},
			wantVerdict: VerdictInRange, wantVersion: "4.0.0", wantCell: "4.0.0"},
		{name: "below the minimum is out of range", bin: "task", probe: rangeTestProbe{path: "/x/task", version: "3.12.0"},
			wantVerdict: VerdictOutOfRange, wantVersion: "3.12.0", wantCell: "3.12.0"},
		{name: "build metadata is not part of version identity", bin: "grype",
			probe:       rangeTestProbe{path: "/x/grype", version: "v0.115.0+g3ad2f4a"},
			wantVerdict: VerdictInRange, wantVersion: "0.115.0", wantCell: "0.115.0"},
		{name: "a probe that fails to run is unverifiable", bin: "task",
			probe:       rangeTestProbe{path: "/x/task", err: errors.New("exec format error")},
			wantVerdict: VerdictUnverifiable, wantCell: "(unverified)", wantErr: true},
		{name: "a probe that times out is unverifiable", bin: "task",
			probe:       rangeTestProbe{path: "/x/task", err: context.DeadlineExceeded},
			wantVerdict: VerdictUnverifiable, wantCell: "(unverified)", wantErr: true},
		{name: "a probe whose output is not recognised is unrecognized", bin: "task",
			probe: rangeTestProbe{path: "/x/task", err: &versionUnrecognizedError{
				binary: "task", pattern: "^task ", output: "wat", reason: "no version-shaped token",
			}},
			wantVerdict: VerdictUnrecognized, wantCell: "(unverified)", wantErr: true},
		{name: "an absent tool observes nothing", bin: "task", probe: rangeTestProbe{version: "3.40.0"},
			wantVerdict: VerdictMissing, wantCell: "-"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rangeTestSetPath(t)
			neutralizePlugins(t)
			rangeTestStubTools(t, map[string]rangeTestProbe{tc.bin: tc.probe})

			rangeTestAssertObserved(t, rangeTestToolRow(t, BuildReport(ReportOptions{}), tc.bin), tc)
		})
	}
}

// rangeTestObservedCase is one row of the observed-version table.
type rangeTestObservedCase struct {
	name        string
	bin         string
	probe       rangeTestProbe
	wantVerdict Verdict
	wantVersion string
	wantCell    string
	wantErr     bool
}

// rangeTestAssertObserved asserts a report row states only what was observed.
func rangeTestAssertObserved(t *testing.T, got ToolStatus, tc rangeTestObservedCase) {
	t.Helper()
	if got.Verdict != tc.wantVerdict {
		t.Errorf("Verdict = %v, want %v", got.Verdict, tc.wantVerdict)
	}
	if got.ResolvedVersion != tc.wantVersion {
		t.Errorf("ResolvedVersion = %q, want %q (only an observed version is ever stated)", got.ResolvedVersion, tc.wantVersion)
	}
	if got.ResolvedPath != tc.probe.path {
		t.Errorf("ResolvedPath = %q, want %q", got.ResolvedPath, tc.probe.path)
	}
	if got.Satisfied() != (tc.wantVerdict == VerdictInRange) {
		t.Errorf("Satisfied() = %v for verdict %v", got.Satisfied(), tc.wantVerdict)
	}
	if cell := got.DisplayVersion(); cell != tc.wantCell {
		t.Errorf("version cell = %q, want %q", cell, tc.wantCell)
	}
	if (got.VersionErr != nil) != tc.wantErr {
		t.Errorf("VersionErr = %v, want an error: %v", got.VersionErr, tc.wantErr)
	}
}

// TestBuildReport_VersionCellIsNeverTheRangeMinimum is the sharpest statement of the rule that,
// for a binary that is not at the minimum, no cell of its row may present
// the minimum as though it were the installed version.
func TestBuildReport_VersionCellIsNeverTheRangeMinimum(t *testing.T) {
	rangeTestSetPath(t)
	neutralizePlugins(t)
	rangeTestStubTools(t, map[string]rangeTestProbe{"task": {path: "/x/task", version: "3.12.0"}})

	got := rangeTestToolRow(t, BuildReport(ReportOptions{}), "task")
	if got.DisplayVersion() == got.Requirement.Min {
		t.Fatalf("version cell is the range minimum %q for a binary reporting 3.12.0", got.Requirement.Min)
	}
	if got.DisplayVersion() != "3.12.0" {
		t.Errorf("version cell %q does not state the version the binary reported", got.DisplayVersion())
	}
	if got.Satisfied() {
		t.Error("a binary at 3.12.0 against >=3.40.0 must not be satisfied")
	}
	if got.DisplayVerdict() != "OUT OF RANGE" {
		t.Errorf("status cell %q does not mark the out-of-range copy", got.DisplayVerdict())
	}
}

// TestBuildReport_ProbeErrorIsRecorded asserts the cause of an unverifiable
// version survives onto the row, so the operator is told why rather than that.
func TestBuildReport_ProbeErrorIsRecorded(t *testing.T) {
	rangeTestSetPath(t)
	neutralizePlugins(t)
	sentinel := errors.New("permission denied")
	rangeTestStubTools(t, map[string]rangeTestProbe{"task": {path: "/x/task", err: sentinel}})

	got := rangeTestToolRow(t, BuildReport(ReportOptions{}), "task")
	if !errors.Is(got.VersionErr, sentinel) {
		t.Fatalf("VersionErr = %v, want the probe's cause", got.VersionErr)
	}
}

// TestBuildReport_AbsentToolchainRunsNoProbe pins the cost property: probing is
// confined to tools that actually resolve, so an empty machine spawns nothing.
func TestBuildReport_AbsentToolchainRunsNoProbe(t *testing.T) {
	rangeTestSetPath(t)
	neutralizePlugins(t)
	swapVar(t, &toolLookPathFn, func(string) (string, error) { return "", errors.New("not found") })
	probes := 0
	swapVar(t, &toolVersionFn, func(context.Context, string, string) (string, error) {
		probes++
		return "", nil
	})

	r := BuildReport(ReportOptions{})
	if probes != 0 {
		t.Errorf("ran %d version probes for an all-absent toolchain, want 0", probes)
	}
	if len(r.MissingTools()) != len(toolreq.All()) {
		t.Errorf("MissingTools() = %d rows, want every requirement", len(r.MissingTools()))
	}
}

// TestReport_VerdictGroups asserts the report exposes each finding separately,
// in table order, because the gate treats them differently.
func TestReport_VerdictGroups(t *testing.T) {
	r := Report{Tools: []ToolStatus{
		{Name: "task", Verdict: VerdictOutOfRange},
		{Name: "helm", Verdict: VerdictInRange},
		{Name: "yq", Verdict: VerdictUnverifiable},
		{Name: "gh", Verdict: VerdictUnrecognized},
		{Name: "jq", Verdict: VerdictOutOfRange},
		{Name: "syft", Verdict: VerdictMissing},
		{Name: "zero"},
	}}
	assertToolNames(t, "OutOfRangeTools", r.OutOfRangeTools(), []string{"task", "jq"})
	assertToolNames(t, "UnverifiableTools", r.UnverifiableTools(), []string{"yq"})
	assertToolNames(t, "UnrecognizedTools", r.UnrecognizedTools(), []string{"gh"})
	assertToolNames(t, "MissingTools", r.MissingTools(), []string{"syft"})
}

// assertToolNames compares a tool slice against the expected names in order.
func assertToolNames(t *testing.T, label string, got []ToolStatus, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s returned %d tools, want %d", label, len(got), len(want))
	}
	for i := range want {
		if got[i].Name != want[i] {
			t.Errorf("%s[%d] = %q, want %q", label, i, got[i].Name, want[i])
		}
	}
}

// TestReport_HasMissingMandatory pins what makes the report a failure: a tool
// that does not resolve or a mandatory plugin finding. Shadowing is a note.
func TestReport_HasMissingMandatory(t *testing.T) {
	tests := []struct {
		name string
		r    Report
		want bool
	}{
		{name: "empty report", r: Report{}},
		{name: "a missing tool", r: Report{Tools: []ToolStatus{{Name: "gh", Verdict: VerdictMissing}}}, want: true},
		{name: "shadowing only", r: Report{Tools: []ToolStatus{
			{Name: "gh", Verdict: VerdictInRange, ResolvedPath: "/a/gh", OtherPaths: []string{"/b/gh"}},
		}}},
		{name: "a missing mandatory plugin", r: Report{Plugins: plugin.PluginReport{
			Missing: []plugin.PluginRequirement{{Name: "generate"}},
		}}, want: true},
		{name: "a disabled mandatory plugin", r: Report{Plugins: plugin.PluginReport{
			Disabled: []plugin.PluginRequirement{{Name: "generate"}},
		}}, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.r.HasMissingMandatory(); got != tc.want {
				t.Errorf("HasMissingMandatory() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestDisplayCells_AreExhaustive covers the version and status cells for every
// verdict, including the zero value, so an unclassified row can never render
// as a success or as an empty cell.
func TestDisplayCells_AreExhaustive(t *testing.T) {
	tests := []struct {
		verdict     Verdict
		wantVersion string
		wantLabel   string
	}{
		{VerdictInRange, "1.2.3", "in range"},
		{VerdictOutOfRange, "1.2.3", "OUT OF RANGE"},
		{VerdictMissing, "-", "missing"},
		{VerdictUnrecognized, "(unverified)", "version unrecognized"},
		{VerdictUnverifiable, "(unverified)", "version unverifiable"},
		{Verdict(0), "(unclassified)", "unclassified"},
		{Verdict(99), "(unclassified)", "unclassified"},
	}
	for _, tc := range tests {
		t.Run(tc.wantLabel, func(t *testing.T) {
			s := ToolStatus{Verdict: tc.verdict, ResolvedVersion: "1.2.3"}
			if got := displayVersion(s); got != tc.wantVersion {
				t.Errorf("displayVersion(%v) = %q, want %q", tc.verdict, got, tc.wantVersion)
			}
			if got := verdictLabel(tc.verdict); got != tc.wantLabel {
				t.Errorf("verdictLabel(%v) = %q, want %q", tc.verdict, got, tc.wantLabel)
			}
			if got := s.DisplayVerdict(); got != tc.wantLabel {
				t.Errorf("DisplayVerdict() = %q, want %q", got, tc.wantLabel)
			}
		})
	}
}

// TestToolStatus_HintPerVerdict pins which rows carry a remediation: the shared
// hint for missing and out-of-range, the probe-defect remediation for
// unrecognized, and nothing for in-range, unverifiable or unclassified rows.
func TestToolStatus_HintPerVerdict(t *testing.T) {
	grype := rangeTestReq(t, "grype")
	opts := toolreq.HintOptions{Platform: rangeTestLinux}
	shared := toolreq.Hint([]toolreq.Requirement{grype}, opts)
	tests := []struct {
		verdict Verdict
		want    string
	}{
		{VerdictMissing, shared},
		{VerdictOutOfRange, shared},
		{VerdictUnrecognized, "→ " + VersionUnrecognizedRemediation},
		{VerdictInRange, ""},
		{VerdictUnverifiable, ""},
		{Verdict(0), ""},
	}
	if !strings.Contains(shared, "gol tools install grype") {
		t.Fatalf("shared hint %q does not name grype", shared)
	}
	for _, tc := range tests {
		t.Run(tc.verdict.String(), func(t *testing.T) {
			got := ToolStatus{Requirement: grype, Name: "grype", Verdict: tc.verdict}.Hint(opts)
			if got != tc.want {
				t.Errorf("Hint() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRenderPlugins_VacuousPassIsDistinct covers this: an empty requirement
// registry means NOTHING WAS CHECKED, and must not render the same as a registry
// whose requirements were all met.
func TestRenderPlugins_VacuousPassIsDistinct(t *testing.T) {
	renderOf := func(r Report) string {
		var buf bytes.Buffer
		RenderReport(&buf, r)
		return buf.String()
	}

	vacuous := renderOf(Report{PluginRequirements: 0})
	genuine := renderOf(Report{PluginRequirements: 2})

	if vacuous == genuine {
		t.Fatal("a report with zero plugin requirements renders identically to one whose requirements were satisfied")
	}
	if !strings.Contains(vacuous, "(no plugin requirements are registered — nothing was verified)") {
		t.Errorf("zero requirements must say nothing was verified; got:\n%s", vacuous)
	}
	if strings.Contains(vacuous, "satisfied") {
		t.Errorf("zero requirements must not claim anything was satisfied; got:\n%s", vacuous)
	}
	if !strings.Contains(genuine, "(all 2 registered plugin requirements satisfied)") {
		t.Errorf("genuinely satisfied requirements should say so; got:\n%s", genuine)
	}
}

// TestBuildReport_RecordsPluginRequirementCount asserts the report carries the
// number of requirements it was classified against, which is the only thing that
// can distinguish a vacuous pass from a real one downstream.
func TestBuildReport_RecordsPluginRequirementCount(t *testing.T) {
	tests := []struct {
		name  string
		count int
	}{
		{"empty registry", 0},
		{"populated registry", 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rangeTestSetPath(t)
			rangeTestStubTools(t, nil)
			swapVar(t, &pluginRequirementCountFn, func() int { return tc.count })
			swapVar(t, &pluginCheckFn, func([]*plugin.DiscoveredPlugin) plugin.PluginReport {
				return plugin.PluginReport{}
			})
			swapVar(t, &pluginDiscoverFn, func(string) ([]*plugin.DiscoveredPlugin, error) { return nil, nil })

			report := BuildReport(ReportOptions{})
			if report.PluginRequirements != tc.count {
				t.Errorf("PluginRequirements = %d, want %d", report.PluginRequirements, tc.count)
			}
		})
	}
}
