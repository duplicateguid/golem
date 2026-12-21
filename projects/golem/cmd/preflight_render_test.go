package cmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// captureGenerators redirects the generators printer sink to a buffer for the
// duration of fn and returns everything written, so the styled render helpers
// can be asserted without a real terminal.
func captureGenerators(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	generators.SetOutput(&buf)
	t.Cleanup(generators.ResetOutput)
	fn()
	return buf.String()
}

// rangeCmdAssertHintPrinted fails unless every line of hint — the wording
// toolreq.Hint owns — appears in the rendered output. Deriving it rather than
// restating it keeps these tests about WHETHER and WHERE the hint is printed.
func rangeCmdAssertHintPrinted(t *testing.T, out, hint string) {
	t.Helper()
	for _, line := range strings.Split(hint, "\n") {
		if !strings.Contains(out, strings.TrimSpace(line)) {
			t.Errorf("output missing hint line %q; got:\n%s", line, out)
		}
	}
}

// rangeCmdHints renders hints for linux/amd64, the platform the tools plugin
// is offered on, under the given CI policy.
func rangeCmdHints(ci bool) toolreq.HintOptions {
	return toolreq.HintOptions{Platform: rangeCmdLinuxAMD64, CI: ci}
}

// TestPrintToolStatus asserts each verdict renders with the right severity
// marker, that a finding prints its copy-pasteable remediation, and
// that other copies on PATH print the shadow line.
func TestPrintToolStatus(t *testing.T) {
	shadowed := rangeCmdTool(t, "syft", "1.46.0", preflight.VerdictInRange)
	shadowed.OtherPaths = []string{"/usr/bin/syft"}
	tests := []struct {
		name    string
		tool    preflight.ToolStatus
		hints   toolreq.HintOptions
		want    []string
		notWant []string
	}{
		{
			name:    "in range prints no hint",
			tool:    rangeCmdTool(t, "grype", "0.115.0", preflight.VerdictInRange),
			hints:   rangeCmdHints(false),
			want:    []string{"✓", "grype", "0.115.0", ">=0.115.0", "/usr/local/bin/grype", "(in range)"},
			notWant: []string{"⚠", "gol tools install", "download"},
		},
		{
			name:  "missing prints the plugin and manual hint lines",
			tool:  rangeCmdTool(t, "grype", "", preflight.VerdictMissing),
			hints: rangeCmdHints(false),
			want: []string{"⚠", "grype", "(not found)", "(missing)",
				"→ gol plugin install tools && gol tools install grype",
				"gh release download v0.115.0 --repo anchore/grype --pattern 'grype_0.115.0_linux_amd64.tar.gz'"},
			notWant: []string{"✓", "in CI:"},
		},
		{
			name:  "out of range prints the hint for the range minimum",
			tool:  rangeCmdTool(t, "task", "3.12.0", preflight.VerdictOutOfRange),
			hints: rangeCmdHints(false),
			want: []string{"⚠", "3.12.0", "(OUT OF RANGE)", "gol tools install task",
				"gh release download v3.40.0 --repo go-task/task --pattern 'task_linux_amd64.tar.gz'"},
			notWant: []string{"✓"},
		},
		{
			name:  "CI appends the runner-image line",
			tool:  rangeCmdTool(t, "grype", "", preflight.VerdictMissing),
			hints: rangeCmdHints(true),
			want:  []string{"gol tools install grype", "→ " + toolreq.CIImageHint},
		},
		{
			name:    "a platform without the plugin offers only the manual download",
			tool:    rangeCmdTool(t, "task", "", preflight.VerdictMissing),
			hints:   toolreq.HintOptions{Platform: toolreq.Platform{OS: "darwin", Arch: "arm64"}},
			want:    []string{"gh release download v3.40.0 --repo go-task/task --pattern 'task_darwin_arm64.tar.gz'"},
			notWant: []string{"gol plugin install tools"},
		},
		{
			name:    "unrecognized points at the probe table, not the plugin",
			tool:    rangeCmdTool(t, "task", "", preflight.VerdictUnrecognized),
			hints:   rangeCmdHints(false),
			want:    []string{"⚠", "version unrecognized", "toolVersionProbes"},
			notWant: []string{"✓", "gol tools install"},
		},
		{
			name:    "unverifiable warns without a hint",
			tool:    rangeCmdTool(t, "syft", "", preflight.VerdictUnverifiable),
			hints:   rangeCmdHints(false),
			want:    []string{"⚠", "(unverified)", "version unverifiable"},
			notWant: []string{"✓", "gol tools install", "download"},
		},
		{
			name:  "other copies on PATH print the shadow line",
			tool:  shadowed,
			hints: rangeCmdHints(false),
			want:  []string{"✓", "syft also on PATH (shadowed by /usr/local/bin/syft): /usr/bin/syft"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := stripANSI(captureGenerators(t, func() { printToolStatus(tc.tool, tc.hints) }))
			rangeCmdAssertHintPrinted(t, out, tc.tool.Hint(tc.hints))
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("output missing %q; got:\n%s", want, out)
				}
			}
			for _, notWant := range tc.notWant {
				if strings.Contains(out, notWant) {
					t.Errorf("output must not contain %q; got:\n%s", notWant, out)
				}
			}
		})
	}
}

// TestRunPreflightReport_PrintsHintsForTheReportedPlatform asserts the styled
// report renders each finding's remediation for the platform hintPlatformFn
// resolves, and for the CI policy isCIFn reports.
func TestRunPreflightReport_PrintsHintsForTheReportedPlatform(t *testing.T) {
	tests := []struct {
		name     string
		platform toolreq.Platform
		ci       bool
		want     []string
		notWant  []string
	}{
		{name: "linux/amd64 local", platform: rangeCmdLinuxAMD64,
			want:    []string{"→ gol plugin install tools && gol tools install grype", "gh release download"},
			notWant: []string{"in CI:", "--required"}},
		{name: "linux/amd64 CI", platform: rangeCmdLinuxAMD64, ci: true,
			want: []string{"gol tools install grype", "→ in CI: bake it into containers/golem-runner"}},
		{name: "darwin/arm64 local", platform: toolreq.Platform{OS: "darwin", Arch: "arm64"},
			want:    []string{"gh release download v0.115.0 --repo anchore/grype --pattern 'grype_0.115.0_darwin_arm64.tar.gz'"},
			notWant: []string{"gol plugin install tools"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubPreflightReportSeams(t)
			swapFunc(t, &hintPlatformFn, func() toolreq.Platform { return tc.platform })
			swapFunc(t, &isCIFn, func() bool { return tc.ci })
			swapFunc(t, &buildReportFn, func(preflight.ReportOptions) preflight.Report {
				return preflight.Report{Tools: []preflight.ToolStatus{rangeCmdTool(t, "grype", "", preflight.VerdictMissing)}}
			})
			cmd, out, _ := newPreflightTestCmd()
			_ = runPreflightReport(cmd, false)
			got := stripANSI(out.String())
			grype, _ := toolreq.Lookup("grype")
			rangeCmdAssertHintPrinted(t, got,
				toolreq.Hint([]toolreq.Requirement{grype}, toolreq.HintOptions{Platform: tc.platform, CI: tc.ci}))
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("report missing %q; got:\n%s", want, got)
				}
			}
			for _, notWant := range tc.notWant {
				if strings.Contains(got, notWant) {
					t.Errorf("report must not contain %q; got:\n%s", notWant, got)
				}
			}
		})
	}
}

// TestPrintSemverVersion asserts the semver plugin line by resolution state.
func TestPrintSemverVersion(t *testing.T) {
	tests := []struct {
		name     string
		versions preflight.Versions
		want     []string
		wantWarn bool
	}{
		{
			name:     "unresolved warns",
			versions: preflight.Versions{SemverVersion: "", SemverCompatibleMajor: 1},
			want:     []string{"unresolved", "requires ^1.0.0", "gol plugin install semver"},
			wantWarn: true,
		},
		{
			name:     "skewed major warns",
			versions: preflight.Versions{SemverVersion: "2.3.4", SemverCompatibleMajor: 1},
			want:     []string{"2.3.4", "incompatible", "requires ^1.0.0"},
			wantWarn: true,
		},
		{
			name:     "a prerelease outside the range warns",
			versions: preflight.Versions{SemverVersion: "1.0.0-rc.1", SemverCompatibleMajor: 1, SemverRange: "^1.0.0"},
			want:     []string{"1.0.0-rc.1", "incompatible", "requires ^1.0.0"},
			wantWarn: true,
		},
		{
			name:     "compatible is informational",
			versions: preflight.Versions{SemverVersion: "1.4.0", SemverCompatibleMajor: 1},
			want:     []string{"1.4.0", "compatible with ^1.0.0"},
			wantWarn: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := captureGenerators(t, func() { printSemverVersion(tc.versions) })
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("output missing %q; got:\n%s", want, out)
				}
			}
			if got := strings.Contains(out, "⚠"); got != tc.wantWarn {
				t.Errorf("warn marker = %v, want %v; got:\n%s", got, tc.wantWarn, out)
			}
		})
	}
}

// TestPrintPluginVersions covers the none / compatible / incompatible branches.
func TestPrintPluginVersions(t *testing.T) {
	tests := []struct {
		name     string
		plugins  []preflight.PluginVersion
		want     []string
		wantWarn bool
	}{
		{
			name:    "none installed",
			plugins: nil,
			want:    []string{"(none installed)"},
		},
		{
			name:    "compatible plugin is informational",
			plugins: []preflight.PluginVersion{{Name: "deploy", Version: "1.2.0", GolemRange: "^5.0.0", CompatibleWithCLI: true}},
			want:    []string{"plugin deploy 1.2.0 (golem ^5.0.0)"},
		},
		{
			name:     "a golemVersion-only plugin never shows golemMajor 0",
			plugins:  []preflight.PluginVersion{{Name: "demo", Version: "0.1.0", GolemRange: "^1.0.0", CompatibleWithCLI: false}},
			want:     []string{"plugin demo 0.1.0 (golem ^1.0.0)", "outside the golem versions it supports"},
			wantWarn: true,
		},
		{
			name:     "incompatible plugin warns",
			plugins:  []preflight.PluginVersion{{Name: "deploy", Version: "1.2.0", GolemRange: "^4.0.0", CompatibleWithCLI: false}},
			want:     []string{"plugin deploy 1.2.0", "outside the golem versions it supports"},
			wantWarn: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := captureGenerators(t, func() { printPluginVersions(tc.plugins) })
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("output missing %q; got:\n%s", want, out)
				}
			}
			if got := strings.Contains(out, "⚠"); got != tc.wantWarn {
				t.Errorf("warn marker = %v, want %v; got:\n%s", got, tc.wantWarn, out)
			}
		})
	}
}

// TestPrintPluginStatus covers the satisfied, missing, disabled and warning
// branches of the plugin status block. The vacuous-pass distinction —
// zero requirements versus genuinely satisfied ones — is covered separately in
// TestPrintPluginStatus_VacuousPassIsDistinct.
func TestPrintPluginStatus(t *testing.T) {
	tests := []struct {
		name   string
		report preflight.Report
		want   []string
	}{
		{
			name:   "all satisfied",
			report: preflight.Report{PluginRequirements: 2},
			want:   []string{"satisfied"},
		},
		{
			name: "missing and disabled and warnings",
			report: preflight.Report{
				PluginRequirements: 3,
				Plugins: plugin.PluginReport{
					Missing:  []plugin.PluginRequirement{{Name: "generate"}},
					Disabled: []plugin.PluginRequirement{{Name: "deploy"}},
					Warnings: []string{"recommended plugin idp not installed"},
				},
			},
			want: []string{
				"generate (mandatory, not installed)",
				"deploy (mandatory, disabled)",
				"recommended plugin idp not installed",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := captureGenerators(t, func() { printPluginStatus(tc.report) })
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("output missing %q; got:\n%s", want, out)
				}
			}
		})
	}
}

// TestResolveSemverVersion covers the success and error (non-fatal) paths.
func TestResolveSemverVersion(t *testing.T) {
	tests := []struct {
		name string
		ver  string
		err  error
		want string
	}{
		{name: "resolves version", ver: "1.4.0", err: nil, want: "1.4.0"},
		{name: "error yields empty", ver: "9.9.9", err: errors.New("no plugin"), want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			swapFunc(t, &reportSemverVersionFn, func(string) (string, error) { return tc.ver, tc.err })
			if got := resolveSemverVersion(t.TempDir()); got != tc.want {
				t.Errorf("resolveSemverVersion() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestReportSemverVersionFn_DefaultOffline exercises the default seam against an
// empty plugin directory: the failure is the non-fatal signal
// resolveSemverVersion relies on.
func TestReportSemverVersionFn_DefaultOffline(t *testing.T) {
	if _, err := reportSemverVersionFn(t.TempDir()); err == nil {
		t.Fatal("expected an error with no plugin installed")
	}
}

// TestPreflightReportCmd_RunE drives the command's RunE closure (the cobra entry
// point) with every side effect stubbed, proving its dispatch: --list-mandatory
// lists, and otherwise runPreflightReport runs with --check threaded through.
func TestPreflightReportCmd_RunE(t *testing.T) {
	missing := preflight.Report{Tools: []preflight.ToolStatus{rangeCmdTool(t, "grype", "", preflight.VerdictMissing)}}
	tests := []struct {
		name         string
		list         bool
		check        bool
		wantErr      bool
		wantBuilt    bool
		wantListed   bool
		wantStdoutIn string
	}{
		{name: "bare reports and exits 0", wantBuilt: true, wantStdoutIn: "Required tools"},
		{name: "--check gates", check: true, wantBuilt: true, wantErr: true},
		{name: "--list-mandatory lists only", list: true, wantListed: true, wantStdoutIn: "grype\t>=0.115.0\tpublic"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubPreflightReportSeams(t)
			swapFunc(t, &preflightCheckOnly, tc.check)
			swapFunc(t, &preflightListMandatory, tc.list)
			built, listed := false, false
			swapFunc(t, &buildReportFn, func(preflight.ReportOptions) preflight.Report { built = true; return missing })
			swapFunc(t, &requirementsListFn, func() []toolreq.Requirement { listed = true; return toolreq.All() })

			cmd, out, _ := newPreflightTestCmd()
			err := preflightReportCmd.RunE(cmd, nil)
			if (err != nil) != tc.wantErr {
				t.Fatalf("RunE = %v, want error = %t", err, tc.wantErr)
			}
			if built != tc.wantBuilt || listed != tc.wantListed {
				t.Errorf("built=%t listed=%t, want %t/%t", built, listed, tc.wantBuilt, tc.wantListed)
			}
			if !strings.Contains(out.String(), tc.wantStdoutIn) {
				t.Errorf("stdout = %q, want it to contain %q", out.String(), tc.wantStdoutIn)
			}
		})
	}
}

// TestCLIMajor covers both parse outcomes: a numeric leading segment yields the
// major, and a non-numeric version (e.g. a "dev" build) falls back to 0.
func TestCLIMajor(t *testing.T) {
	tests := []struct {
		name    string
		version string
		want    int
	}{
		{name: "numeric major", version: "5.2.1", want: 5},
		{name: "dev build is zero", version: "dev", want: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			swapFunc(t, &Version, tc.version)
			if got := cliMajor(); got != tc.want {
				t.Errorf("cliMajor() with Version=%q = %d, want %d", tc.version, got, tc.want)
			}
		})
	}
}
