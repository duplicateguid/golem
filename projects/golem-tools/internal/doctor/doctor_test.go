package doctor

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/globalcfg"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/install"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/status"
	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

const (
	pluginUpdateAlign = "gol plugin update tools  # or align core: gol update"
	ghInstallFix      = "gol tools install gh"
	aquaMin           = "v2.60.0"
)

func doctorManifest(t *testing.T, privtoolPin string) manifest.Manifest {
	t.Helper()
	m, err := manifest.Parse([]byte(fmt.Sprintf("packages:\n"+
		"  - name: cli/cli@v2.65.0\n    tags: [required]\n"+
		"  - name: privtool@%s\n    tags: [required]\n"+
		"  - name: docker/cli@v27.5.1\n    tags: [required]\n"+
		"  - name: helm/helm@v3.0.0\n    tags: [optional]\n", privtoolPin)), "v2.60.1")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func doctorCore(tools ...status.CoreTool) *status.CoreReport {
	return &status.CoreReport{SchemaVersion: 1, CLIVersion: "5.1.0", Tools: tools}
}

var (
	doctorGh       = status.CoreTool{Binary: "gh", Range: ">=2.65.0", Min: "2.65.0", Verdict: "in-range"}
	doctorPrivtool = status.CoreTool{Binary: "privtool", Range: ">=1.2.0", Min: "1.2.0", Verdict: "in-range"}
	doctorDocker   = status.CoreTool{Binary: "docker", Range: ">=27.4.1", Min: "27.4.1", Verdict: "in-range"}
)

func doctorStatus(m manifest.Manifest, bin string, v status.Verdict) status.ToolStatus {
	p, _ := m.Lookup(bin)
	return status.ToolStatus{Package: p, Verdict: v, Found: "0.9.0", Path: "/usr/bin/" + bin, Range: ">=1"}
}

func healthyInput(t *testing.T) Input {
	t.Helper()
	return Input{
		Manifest: doctorManifest(t, "v1.2.0"),
		Core:     doctorCore(doctorGh, doctorPrivtool, doctorDocker),
		Aqua:     AquaFacts{Binary: "/home/u/.local/share/aquaproj-aqua/bin/aqua", Version: "2.66.1", Min: aquaMin},
		Paths:    globalcfg.Paths{GlobalConfig: "/c/aqua.yaml", Registry: "/c/golem-registry.yaml", Policy: "/c/aqua-policy.yaml"},
		Config:   globalcfg.Inspection{ConfigExists: true, RegistryExists: true, PolicyExists: true, Packages: map[string]bool{}},
	}
}

func TestDiagnose(t *testing.T) {
	cases := []struct {
		name     string
		mutate   func(in *Input)
		want     []string // "<severity>: <substring>"
		healthy  bool
		wantNone bool
	}{
		{name: "healthy", healthy: true, wantNone: true},
		{name: "core unreadable", mutate: func(in *Input) { in.Core, in.CoreErr = nil, errors.New("exit status 127") },
			want: []string{"problem: cannot read core's tool report: exit status 127"}},
		{name: "core schema too new", mutate: func(in *Input) { in.Core, in.CoreErr = nil, fmt.Errorf("%w: schemaVersion 2", status.ErrSchema) },
			want: []string{"problem: cannot read core's tool report: unsupported", "schemaVersion 2 | gol plugin update tools"}},
		{name: "missing and below minimum, with a combined fix", mutate: func(in *Input) {
			in.Statuses = []status.ToolStatus{doctorStatus(in.Manifest, "gh", status.VerdictMissing), doctorStatus(in.Manifest, "privtool", status.VerdictOutOfRange)}
			in.Config.Packages = map[string]bool{"cli/cli": true, "privtool": true}
		}, want: []string{"problem: gh is missing", "problem: privtool 0.9.0 at /usr/bin/privtool is below core's minimum", "problem: fix every required tool at once"}},
		{name: "docker missing points at the docs and is left out of the combined fix", mutate: func(in *Input) {
			in.Statuses = []status.ToolStatus{doctorStatus(in.Manifest, "docker", status.VerdictMissing), doctorStatus(in.Manifest, "gh", status.VerdictMissing)}
			in.Config.Packages = map[string]bool{"cli/cli": true}
		}, want: []string{"problem: docker is missing (core supports >=1) | " + externalToolFix, "problem: gh is missing (core supports >=1) | " + ghInstallFix}},
		{name: "docker below the minimum points at the docs, never an install", mutate: func(in *Input) {
			in.Statuses = []status.ToolStatus{doctorStatus(in.Manifest, "docker", status.VerdictOutOfRange)}
		}, want: []string{"problem: docker 0.9.0 at /usr/bin/docker is below core's minimum (>=1) | " + externalToolFix}},
		{name: "unrecognized is a problem, unverifiable a warning", mutate: func(in *Input) {
			in.Statuses = []status.ToolStatus{doctorStatus(in.Manifest, "gh", status.VerdictUnrecognized), doctorStatus(in.Manifest, "privtool", status.VerdictUnverifiable)}
			in.Config.Packages = map[string]bool{"cli/cli": true, "privtool": true}
		}, want: []string{"problem: gh at /usr/bin/gh reports a version core does not recognize", "warning: privtool at /usr/bin/privtool: core could not verify"}},
		{name: "skew: pin below core's minimum", mutate: func(in *Input) { in.Manifest = doctorManifest(t, "v1.0.0") },
			want: []string{"problem: version skew: this plugin pins privtool 1.0.0, below golem 5.1.0's minimum (>=1.2.0)"}},
		{name: "skew: core requires a tool the plugin lacks", mutate: func(in *Input) {
			in.Core.Tools = append(in.Core.Tools, status.CoreTool{Binary: "newtool", Range: ">=1.0.0"})
		}, want: []string{"problem: version skew: golem 5.1.0 requires newtool"}},
		{name: "skew: plugin requires a tool core does not check", mutate: func(in *Input) { in.Core.Tools = in.Core.Tools[:1] },
			healthy: true, want: []string{"warning: version skew: this plugin installs privtool as required, but golem 5.1.0 does not check it"}},
		{name: "skew: a pin above core's minimum is fine, whatever core's legacy below says", healthy: true, wantNone: true, mutate: func(in *Input) {
			in.Core.Tools[0].Below = "2.0.0"
			in.Manifest = doctorManifest(t, "v9.0.0")
		}},
		{name: "skew: a check-only tool's pin is never compared with core", healthy: true, wantNone: true, mutate: func(in *Input) {
			in.Core.Tools[2].Min, in.Core.Tools[2].Range = "99.0.0", ">=99.0.0"
		}},
		{name: "skew: an older core still checks an optional tool", mutate: func(in *Input) {
			in.Core.Tools = append(in.Core.Tools, status.CoreTool{Binary: "helm", Range: ">=3.16.3", Min: "3.16.3"})
		}, want: []string{"problem: version skew: this plugin pins helm 3.0.0, below golem 5.1.0's minimum (>=3.16.3)"}},
		{name: "skew: unparseable core minimum", mutate: func(in *Input) { in.Core.Tools[0].Min = "x" },
			healthy: true, want: []string{"warning: cannot compare the gh pin"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runDiagnoseCase(t, healthyInput(t), tc.mutate, tc.want, tc.healthy, tc.wantNone) })
	}
}

func TestDiagnoseEnvironment(t *testing.T) {
	const cfg = "/c/aqua.yaml"
	cases := []struct {
		name     string
		mutate   func(in *Input)
		want     []string
		healthy  bool
		wantNone bool
	}{
		{name: "aqua not found", healthy: true, mutate: func(in *Input) { in.Aqua.Binary = "" },
			want: []string{"warning: aqua was not found on PATH or in its standard root | gol tools install"}},
		{name: "aqua version unreadable", healthy: true, mutate: func(in *Input) { in.Aqua.Err = errors.New("boom") },
			want: []string{"warning: aqua at /home/u/.local/share/aquaproj-aqua/bin/aqua: boom"}},
		{name: "aqua below the minimum", mutate: func(in *Input) { in.Aqua.Version = "2.50.0" },
			want: []string{"problem: aqua 2.50.0", "is older than v2.60.0, the oldest gol tools supports | aqua update-aqua"}},
		{name: "aqua at the minimum", healthy: true, mutate: func(in *Input) { in.Aqua.Version = "2.60.0" }},
		{name: "aqua version cannot be compared", healthy: true, mutate: func(in *Input) { in.Aqua.Version = "nonsense" },
			want: []string{"warning: cannot compare aqua nonsense with v2.60.0"}},
		{name: "global config cannot be located", mutate: func(in *Input) { in.PathsErr = globalcfg.ErrNoHome },
			want: []string{"problem: cannot locate the aqua global config"}},
		{name: "global config unreadable", mutate: func(in *Input) { in.Config.ConfigErr = errors.New("bad yaml") },
			want: []string{"problem: cannot read the aqua global config: bad yaml"}},
		{name: "global config missing", healthy: true, mutate: func(in *Input) { in.Config.ConfigExists = false },
			want: []string{"warning: the aqua global config " + cfg + " does not exist | gol tools install"}},
		{name: "registry and policy missing", healthy: true, mutate: func(in *Input) { in.Config.RegistryExists, in.Config.PolicyExists = false, false },
			want: []string{"warning: the Golem registry /c/golem-registry.yaml does not exist", "warning: the aqua policy /c/aqua-policy.yaml does not exist"}},
		{name: "a tool neither configured nor satisfied on PATH", healthy: true, mutate: func(in *Input) {
			gh := doctorStatus(in.Manifest, "gh", status.VerdictUnknown)
			gh.Path = ""
			in.Statuses = []status.ToolStatus{gh, doctorStatus(in.Manifest, "privtool", status.VerdictInRange)}
		}, want: []string{"warning: " + cfg + " does not list gh, and no copy on PATH meets golem's minimum | " + ghInstallFix}},
		{name: "an absent optional tool is not reported", healthy: true, wantNone: true, mutate: func(in *Input) {
			helm := doctorStatus(in.Manifest, "helm", status.VerdictUnknown)
			helm.Path = ""
			in.Statuses = []status.ToolStatus{helm}
		}},
		{name: "an optional tool an older core reports missing is", mutate: func(in *Input) {
			helm := doctorStatus(in.Manifest, "helm", status.VerdictMissing)
			helm.Path = ""
			in.Statuses = []status.ToolStatus{helm}
		}, want: []string{"problem: helm is missing", "does not list helm, and no copy on PATH"}},
		{name: "core could not judge a tool that resolves on PATH", healthy: true, wantNone: true, mutate: func(in *Input) {
			in.Statuses = []status.ToolStatus{doctorStatus(in.Manifest, "gh", status.VerdictUnknown)}
			in.Config.Packages = map[string]bool{"privtool": true}
		}},
		{name: "a tool satisfied elsewhere or configured is fine", healthy: true, mutate: func(in *Input) {
			in.Statuses = []status.ToolStatus{doctorStatus(in.Manifest, "gh", status.VerdictInRange), doctorStatus(in.Manifest, "privtool", status.VerdictUnknown)}
			in.Config.Packages = map[string]bool{"privtool": true}
		}},
		{name: "shell lacks aqua", healthy: true, mutate: func(in *Input) {
			in.Shell = install.ShellSetup{File: "/home/u/.bashrc", Lines: []string{"export PATH=/a/bin:$PATH", "export AQUA_GLOBAL_CONFIG=/c/aqua.yaml"}}
		}, want: []string{"warning: your shell does not yet find aqua's tools", "add to /home/u/.bashrc, then open a new shell:", "export AQUA_GLOBAL_CONFIG=/c/aqua.yaml"}},
		{name: "shell lacks aqua and the shell is unknown", healthy: true, mutate: func(in *Input) {
			in.Shell = install.ShellSetup{Lines: []string{"export X=1"}}
		}, want: []string{"add to your shell's startup file"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runDiagnoseCase(t, healthyInput(t), tc.mutate, tc.want, tc.healthy, tc.wantNone) })
	}
}

func runDiagnoseCase(t *testing.T, in Input, mutate func(*Input), want []string, healthy, wantNone bool) {
	t.Helper()
	if mutate != nil {
		mutate(&in)
	}
	findings := Diagnose(in)
	if Healthy(findings) != healthy {
		t.Errorf("Healthy = %v, want %v: %+v", !healthy, healthy, findings)
	}
	if wantNone && len(findings) != 0 {
		t.Errorf("findings = %+v, want none", findings)
	}
	doctorRequire(t, findings, want)
}

func doctorRequire(t *testing.T, findings []Finding, want []string) {
	t.Helper()
	var lines []string
	for _, f := range findings {
		lines = append(lines, f.Severity.String()+": "+f.Message+" | "+f.Fix)
	}
	all := strings.Join(lines, "\n")
	for _, w := range want {
		if !strings.Contains(all, w) {
			t.Errorf("findings lack %q:\n%s", w, all)
		}
	}
	for i := 1; i < len(findings); i++ {
		if findings[i].Severity > findings[i-1].Severity {
			t.Errorf("findings are not most-severe-first:\n%s", all)
		}
	}
}

func TestFixes(t *testing.T) {
	in := healthyInput(t)
	in.Manifest = doctorManifest(t, "v1.0.0")
	in.Config.Packages = map[string]bool{"cli/cli": true}
	in.Statuses = []status.ToolStatus{doctorStatus(in.Manifest, "gh", status.VerdictMissing)}
	fixes := map[string]bool{}
	for _, f := range Diagnose(in) {
		fixes[f.Fix] = true
	}
	for _, want := range []string{ghInstallFix, pluginUpdateAlign} {
		if !fixes[want] {
			t.Errorf("fixes %v lack %q", fixes, want)
		}
	}
}

func TestSeverityString(t *testing.T) {
	for s, want := range map[Severity]string{Info: "info", Warning: "warning", Problem: "problem", Severity(5): "severity(5)"} {
		if s.String() != want {
			t.Errorf("%d = %q", s, s.String())
		}
	}
}
