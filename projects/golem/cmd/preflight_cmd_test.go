package cmd

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
	"github.com/spf13/cobra"
)

// rangeCmdLinuxAMD64 is the platform the tests render hints for unless a case
// says otherwise: the one platform the tools plugin is offered on.
var rangeCmdLinuxAMD64 = toolreq.Platform{OS: "linux", Arch: "amd64"}

// stubPreflightReportSeams neutralizes every external side effect of the
// explicit `gol preflight` command so tests exercise only the orchestration:
// hints are
// rendered for linux/amd64, and the report is supplied by the test. Individual
// tests then swap the specific seam under test.
func stubPreflightReportSeams(t *testing.T) {
	t.Helper()
	swapFunc(t, &configDirFn, func() string { return t.TempDir() })
	swapFunc(t, &pluginDirFn, func() string { return t.TempDir() })
	swapFunc(t, &isCIFn, func() bool { return false })
	swapFunc(t, &hintPlatformFn, func() toolreq.Platform { return rangeCmdLinuxAMD64 })
	swapFunc(t, &reportSemverVersionFn, func(string) (string, error) { return "1.0.0", nil })
	swapFunc(t, &preflightJSON, false)
	swapFunc(t, &buildReportFn, func(preflight.ReportOptions) preflight.Report {
		return withSemver(preflight.Report{})
	})
}

// withSemver gives a report that says nothing about versions a compatible
// semver plugin, so it carries no finding of its own for a missing one.
func withSemver(r preflight.Report) preflight.Report {
	if r.Versions.SemverCompatibleMajor == 0 {
		r.Versions = preflight.Versions{SemverVersion: "1.0.0", SemverCompatibleMajor: 1}
	}
	return r
}

// newPreflightTestCmd returns a cobra command with captured stdout/stderr for
// driving runPreflightReport.
func newPreflightTestCmd() (*cobra.Command, *bytes.Buffer, *bytes.Buffer) {
	cmd := &cobra.Command{Use: "preflight"}
	var out, errBuf bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errBuf)
	return cmd, &out, &errBuf
}

// rangeCmdTool builds the report row for the real requirement of bin with the
// given verdict. found is the observed version and is kept only for verdicts
// that observed one; a present tool resolves to /usr/local/bin/<bin>.
func rangeCmdTool(t *testing.T, bin, found string, v preflight.Verdict) preflight.ToolStatus {
	t.Helper()
	req, ok := toolreq.Lookup(bin)
	if !ok {
		t.Fatalf("toolreq has no %q requirement", bin)
	}
	ts := preflight.ToolStatus{Requirement: req, Name: bin, Verdict: v, ResolvedPath: "/usr/local/bin/" + bin}
	switch v {
	case preflight.VerdictInRange, preflight.VerdictOutOfRange:
		ts.ResolvedVersion = found
	case preflight.VerdictMissing:
		ts.ResolvedPath = ""
	case preflight.VerdictUnrecognized, preflight.VerdictUnverifiable:
		ts.VersionErr = errors.New("probe failed")
	}
	return ts
}

func TestPreflightCommand_Registered(t *testing.T) {
	found := false
	for _, c := range rootCmd.Commands() {
		if c.Name() == "preflight" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("preflight command is not registered on rootCmd")
	}
	if !skipPreflightCommands["preflight"] {
		t.Fatal("preflight must be on the implicit-preflight skip list to avoid a double preflight")
	}
}

func TestRunPreflightReport_AllSatisfied(t *testing.T) {
	stubPreflightReportSeams(t)
	swapFunc(t, &buildReportFn, func(preflight.ReportOptions) preflight.Report {
		return withSemver(preflight.Report{
			PluginRequirements: 2,
			Tools: []preflight.ToolStatus{
				rangeCmdTool(t, "grype", "0.115.0", preflight.VerdictInRange),
				rangeCmdTool(t, "task", "3.52.0", preflight.VerdictInRange),
			},
		})
	})

	cmd, out, errBuf := newPreflightTestCmd()
	if err := runPreflightReport(cmd, true); err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	got := out.String()
	// The version cell states what the binary reported, next to the range it
	// was compared with and the copy that resolved.
	for _, want := range []string{
		"grype", "0.115.0", ">=0.115.0", "/usr/local/bin/grype", "(in range)",
		"task", "3.52.0", ">=3.40.0",
		"all 2 registered plugin requirements satisfied",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("report missing %q; got:\n%s", want, got)
		}
	}
	if strings.Contains(got, "gol tools install") {
		t.Errorf("an all-in-range report must not print a remediation hint; got:\n%s", got)
	}
	if errBuf.Len() != 0 {
		t.Errorf("stderr = %q, want nothing for an all-in-range toolchain", errBuf.String())
	}
}

// TestRunPreflightReport_SurfacesVersions asserts the command threads the CLI
// version, the resolved semver plugin version, and the reusable CI ref into the
// report options and surfaces them in the rendered output.
func TestRunPreflightReport_SurfacesVersions(t *testing.T) {
	stubPreflightReportSeams(t)
	swapFunc(t, &reportSemverVersionFn, func(string) (string, error) { return "1.4.0", nil })

	var gotOpts preflight.ReportOptions
	swapFunc(t, &buildReportFn, func(o preflight.ReportOptions) preflight.Report {
		gotOpts = o
		// Echo the version coordinates back through a Report so the rendering
		// path is exercised without any real tool on the machine.
		return preflight.Report{Versions: preflight.Versions{
			CLIVersion:            o.CLIVersion,
			CLIMajor:              o.CLIMajor,
			SemverVersion:         o.SemverVersion,
			SemverCompatibleMajor: 1,
			ReusableCIRef:         o.ReusableCIRef,
		}}
	})

	cmd, out, _ := newPreflightTestCmd()
	if err := runPreflightReport(cmd, true); err != nil {
		t.Fatalf("runPreflightReport: %v", err)
	}

	if gotOpts.SemverVersion != "1.4.0" {
		t.Errorf("ReportOptions.SemverVersion = %q, want %q", gotOpts.SemverVersion, "1.4.0")
	}
	if gotOpts.ReusableCIRef != generators.ReusableCIRef {
		t.Errorf("ReportOptions.ReusableCIRef = %q, want %q",
			gotOpts.ReusableCIRef, generators.ReusableCIRef)
	}
	if gotOpts.CLIVersion != Version {
		t.Errorf("ReportOptions.CLIVersion = %q, want %q", gotOpts.CLIVersion, Version)
	}
	for _, want := range []string{"Versions", "semver plugin: 1.4.0", "golem CI ref"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report output missing %q; got:\n%s", want, out.String())
		}
	}
}

// TestRunPreflightReport_ShadowedCopyIsANoteNotAFailure asserts other copies
// of a tool further down PATH are reported — `which -a` made visible — but
// never fail any mode: the copy that resolves is the one that runs.
func TestRunPreflightReport_ShadowedCopyIsANoteNotAFailure(t *testing.T) {
	grype := rangeCmdTool(t, "grype", "0.115.0", preflight.VerdictInRange)
	grype.OtherPaths = []string{"/usr/bin/grype", "/opt/grype/bin/grype"}
	for _, mode := range gateModes() {
		t.Run(mode.name, func(t *testing.T) {
			stubPreflightReportSeams(t)
			swapFunc(t, &isCIFn, func() bool { return mode.ci })
			swapFunc(t, &buildReportFn, func(preflight.ReportOptions) preflight.Report {
				return withSemver(preflight.Report{Tools: []preflight.ToolStatus{grype}})
			})

			cmd, out, _ := newPreflightTestCmd()
			if err := runPreflightReport(cmd, mode.checkOnly); err != nil {
				t.Fatalf("shadowing is a note, not a failure; got %v", err)
			}
			const want = "grype also on PATH (shadowed by /usr/local/bin/grype): /usr/bin/grype, /opt/grype/bin/grype"
			if !strings.Contains(out.String(), want) {
				t.Errorf("report missing the shadow line %q; got:\n%s", want, out.String())
			}
		})
	}
}

// TestRunPreflightReport_MissingPluginFails asserts a missing mandatory plugin
// fails the gating mode and is named in both the error and the report.
func TestRunPreflightReport_MissingPluginFails(t *testing.T) {
	stubPreflightReportSeams(t)
	swapFunc(t, &buildReportFn, func(preflight.ReportOptions) preflight.Report {
		return preflight.Report{
			Plugins: plugin.PluginReport{Missing: []plugin.PluginRequirement{{Name: "generate", Mandatory: true}}},
		}
	})

	cmd, out, _ := newPreflightTestCmd()
	err := runPreflightReport(cmd, true)
	if err == nil {
		t.Fatal("a missing mandatory plugin must fail --check")
	}
	if !strings.Contains(err.Error(), "generate") {
		t.Errorf("error should name the missing plugin, got %v", err)
	}
	if !strings.Contains(out.String(), "generate") {
		t.Errorf("report should list the missing plugin; got:\n%s", out.String())
	}
}

// TestNewPreflightMissingError_NamesEverything covers the actionable error body.
func TestNewPreflightMissingError_NamesEverything(t *testing.T) {
	r := preflight.Report{
		Tools: []preflight.ToolStatus{rangeCmdTool(t, "grype", "", preflight.VerdictMissing)},
		Plugins: plugin.PluginReport{
			Missing:  []plugin.PluginRequirement{{Name: "generate"}},
			Disabled: []plugin.PluginRequirement{{Name: "deploy"}},
		},
	}
	msg := newPreflightMissingError(r).Error()
	for _, want := range []string{
		"tool grype (supported: >=0.115.0)", "plugin generate (not installed)", "plugin deploy (disabled)",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error missing %q; got:\n%s", want, msg)
		}
	}
}

// TestNewPreflightVersionError covers every version finding the gating modes
// fail on, and the nil result that keeps a clean report from failing.
func TestNewPreflightVersionError(t *testing.T) {
	tests := []struct {
		name    string
		report  preflight.Report
		want    []string
		wantNil bool
	}{
		{name: "in range is no finding", wantNil: true, report: preflight.Report{Tools: []preflight.ToolStatus{
			rangeCmdTool(t, "task", "3.40.0", preflight.VerdictInRange)}}},
		{name: "unverifiable is no finding", wantNil: true, report: preflight.Report{Tools: []preflight.ToolStatus{
			rangeCmdTool(t, "syft", "", preflight.VerdictUnverifiable)}}},
		{name: "missing is not a version finding", wantNil: true, report: preflight.Report{Tools: []preflight.ToolStatus{
			rangeCmdTool(t, "syft", "", preflight.VerdictMissing)}}},
		{name: "out of range names version, range and copy", report: preflight.Report{Tools: []preflight.ToolStatus{
			rangeCmdTool(t, "task", "3.12.0", preflight.VerdictOutOfRange)}},
			want: []string{"tool task is 3.12.0 but this CLI supports >=3.40.0 (resolved /usr/local/bin/task)"}},
		{name: "unrecognized names the probe error", report: preflight.Report{Tools: []preflight.ToolStatus{
			rangeCmdTool(t, "grype", "", preflight.VerdictUnrecognized)}},
			want: []string{"tool grype", "did not recognise", ">=0.115.0", "probe failed"}},
		{name: "semver skew", report: preflight.Report{Versions: preflight.Versions{
			SemverVersion: "2.0.0", SemverCompatibleMajor: 1}},
			want: []string{"the semver plugin is 2.0.0 but this CLI requires ^1.0.0"}},
		{name: "semver prerelease outside the range", report: preflight.Report{Versions: preflight.Versions{
			SemverVersion: "1.0.0-rc.1", SemverCompatibleMajor: 1, SemverRange: "^1.0.0"}},
			want: []string{"the semver plugin is 1.0.0-rc.1 but this CLI requires ^1.0.0"}},
		{name: "no semver plugin", report: preflight.Report{Versions: preflight.Versions{SemverCompatibleMajor: 1}},
			want: []string{"the semver plugin is not installed", "gol plugin install semver"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := newPreflightVersionError(withSemver(tc.report))
			if tc.wantNil {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("err = nil, want a version finding")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error missing %q; got:\n%v", want, err)
				}
			}
		})
	}
}

// failingWriter rejects every write, to exercise the output error path.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("closed pipe") }

// TestListMandatoryTools pins the `--list-mandatory` contract the runner image's
// smoke test parses: one tool per line, three tab-separated fields —
// binary, supported range, visibility — in table order, and a write failure is
// an error rather than a short list.
func TestListMandatoryTools(t *testing.T) {
	tests := []struct {
		name    string
		reqs    []toolreq.Requirement
		w       io.Writer
		want    string
		wantErr bool
	}{
		{
			name: "public and private tools",
			reqs: []toolreq.Requirement{
				{Binary: "task", Min: "3.40.0"},
				{Binary: "hidden", Min: "1.2.0", Private: true},
			},
			want: "task\t>=3.40.0\tpublic\nhidden\t>=1.2.0\tprivate\n",
		},
		{
			name: "a 0.x tool has no upper bound either",
			reqs: []toolreq.Requirement{{Binary: "grype", Min: "0.115.0"}},
			want: "grype\t>=0.115.0\tpublic\n",
		},
		{name: "empty table prints nothing", reqs: nil, want: ""},
		{
			name:    "write error fails",
			reqs:    []toolreq.Requirement{{Binary: "task", Min: "3.40.0"}},
			w:       failingWriter{},
			wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			swapFunc(t, &requirementsListFn, func() []toolreq.Requirement { return tc.reqs })
			var buf bytes.Buffer
			w := tc.w
			if w == nil {
				w = &buf
			}

			err := listMandatoryTools(w)
			if (err != nil) != tc.wantErr {
				t.Fatalf("listMandatoryTools() error = %v, wantErr %v", err, tc.wantErr)
			}
			if !tc.wantErr && buf.String() != tc.want {
				t.Errorf("output = %q, want %q", buf.String(), tc.want)
			}
		})
	}
}

// TestListMandatoryTools_RealRequirements runs the listing against the real
// requirement table: one line per requirement in toolreq order, field 2 the
// range, and every entry public — no required tool needs a token to download.
func TestListMandatoryTools_RealRequirements(t *testing.T) {
	var buf bytes.Buffer
	if err := listMandatoryTools(&buf); err != nil {
		t.Fatalf("listMandatoryTools() error = %v", err)
	}
	reqs := toolreq.All()
	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(lines) != len(reqs) {
		t.Fatalf("listed %d tools, want %d (one per requirement): %q", len(lines), len(reqs), buf.String())
	}
	for i, line := range lines {
		want := reqs[i].Binary + "\t" + reqs[i].Range() + "\tpublic"
		if line != want {
			t.Errorf("line %d = %q, want %q", i, line, want)
		}
	}
}
