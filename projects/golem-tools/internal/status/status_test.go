package status

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/sys"
	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

type statusFakeRunner struct {
	stdout string
	stderr string
	err    error
	calls  []sys.Command
}

func (f *statusFakeRunner) Run(_ context.Context, c sys.Command) error {
	f.calls = append(f.calls, c)
	if c.Stdout != nil {
		_, _ = io.WriteString(c.Stdout, f.stdout)
	}
	if c.Stderr != nil {
		_, _ = io.WriteString(c.Stderr, f.stderr)
	}
	return f.err
}

const statusCoreJSON = `{
  "schemaVersion": 1, "cliVersion": "5.1.0", "platform": "linux/amd64", "ci": false,
  "tools": [
    {"binary": "gh", "path": "/usr/bin/gh", "found": "2.70.0", "range": ">=2.65.0 <3", "min": "2.65.0", "below": "3.0.0",
     "private": false, "operations": ["publish"], "verdict": "in-range", "error": "", "hint": "", "otherPaths": []},
    {"binary": "privtool", "path": "/home/u/.local/bin/privtool", "found": "0.9.0", "range": ">=1.2.0 <2", "min": "1.2.0", "below": "2.0.0",
     "private": true, "operations": ["version"], "verdict": "out-of-range", "error": "", "hint": "→ gol plugin install tools && gol tools install privtool", "otherPaths": []}
  ]
}`

type statusParseCase struct {
	name       string
	stdout     string
	runErr     error
	stderr     string
	wantErr    string
	wantSchema bool
	wantTools  int
}

func TestParseCoreReport(t *testing.T) {
	cases := []statusParseCase{
		{name: "valid, exit 0", stdout: statusCoreJSON, wantTools: 2},
		{name: "valid despite a non-zero exit", stdout: statusCoreJSON, runErr: errors.New("exit status 1"), wantTools: 2},
		{name: "no output and an error", runErr: errors.New("exit status 127"), stderr: "unknown flag: --json\nmore", wantErr: "exit status 127 (unknown flag: --json)"},
		{name: "fang-boxed error", runErr: errors.New("exit status 1"), stderr: "\n   ERROR  \n          \n  unknown flag: --json   \n\n  Try --help for usage.\n", wantErr: "out of date?): exit status 1 (unknown flag: --json)"},
		{name: "error without stderr", runErr: errors.New("exit status 1"), stderr: "\n  Try --help for usage.\n", wantErr: "exit status 1"},
		{name: "no output, no error", wantErr: "printed nothing"},
		{name: "not JSON", stdout: "Golem preflight\n", wantErr: "is gol out of date?"},
		{name: "future schema", stdout: `{"schemaVersion": 2, "tools": []}`, wantErr: "schemaVersion 2", wantSchema: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runStatusParseCase(t, tc) })
	}
}

func runStatusParseCase(t *testing.T, tc statusParseCase) {
	t.Helper()
	r, err := ParseCoreReport([]byte(tc.stdout), tc.runErr, tc.stderr)
	if tc.wantErr != "" {
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
		}
		if errors.Is(err, ErrSchema) != tc.wantSchema {
			t.Fatalf("errors.Is(err, ErrSchema) = %v, want %v", !tc.wantSchema, tc.wantSchema)
		}
		return
	}
	if err != nil {
		t.Fatalf("ParseCoreReport: %v", err)
	}
	if len(r.Tools) != tc.wantTools || r.CLIVersion != "5.1.0" {
		t.Fatalf("report = %+v", r)
	}
}

func TestLoadCoreReportRunsPreflightJSON(t *testing.T) {
	fake := &statusFakeRunner{stdout: statusCoreJSON, err: errors.New("exit status 1")}
	r, err := LoadCoreReport(context.Background(), fake, "/opt/golem")
	if err != nil {
		t.Fatalf("LoadCoreReport: %v", err)
	}
	if len(fake.calls) != 1 || fake.calls[0].Name != "/opt/golem" || !slices.Equal(fake.calls[0].Args, []string{"preflight", "--json"}) {
		t.Fatalf("calls = %+v, want one `/opt/gol preflight --json`", fake.calls)
	}
	if tool, ok := r.Tool("privtool"); !ok || tool.Verdict != "out-of-range" {
		t.Fatalf("privtool = %+v, %v", tool, ok)
	}
	if _, ok := r.Tool("nope"); ok {
		t.Fatal("Tool(nope) found something")
	}
}

func TestGolemBinary(t *testing.T) {
	cases := []struct {
		name     string
		bin      string
		lookPath func(string) (string, error)
		want     string
	}{
		{name: "GOLEM_BIN wins", bin: "/x/golem", lookPath: func(string) (string, error) { return "/usr/bin/gol", nil }, want: "/x/golem"},
		{name: "PATH fallback", lookPath: func(string) (string, error) { return "/usr/bin/gol", nil }, want: "/usr/bin/gol"},
		{name: "bare name", lookPath: func(string) (string, error) { return "", exec.ErrNotFound }, want: "gol"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := sys.Env{Getenv: func(k string) string {
				if k == GolemBinEnv {
					return tc.bin
				}
				return ""
			}, LookPath: tc.lookPath}
			if got := GolemBinary(env); got != tc.want {
				t.Fatalf("GolemBinary = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestVerdictRoundTrip(t *testing.T) {
	for _, v := range []Verdict{VerdictUnknown, VerdictInRange, VerdictOutOfRange, VerdictMissing, VerdictUnrecognized, VerdictUnverifiable} {
		if v == VerdictUnknown {
			continue
		}
		if got := ParseVerdict(v.String()); got != v {
			t.Errorf("ParseVerdict(%q) = %v", v.String(), got)
		}
	}
	if ParseVerdict("something-new") != VerdictUnknown || Verdict(42).String() != "verdict(42)" {
		t.Error("unknown verdicts must map to VerdictUnknown")
	}
	problems := map[Verdict]bool{VerdictOutOfRange: true, VerdictMissing: true, VerdictUnrecognized: true}
	for _, v := range []Verdict{VerdictUnknown, VerdictInRange, VerdictOutOfRange, VerdictMissing, VerdictUnrecognized, VerdictUnverifiable, Verdict(42)} {
		if v.Problem() != problems[v] {
			t.Errorf("%v.Problem() = %v", v, v.Problem())
		}
	}
}

func TestToolStatusNeedsInstallAndLabel(t *testing.T) {
	req := manifest.Package{Name: "cli/cli", Version: "v2.65.0", Binary: "gh", Tier: manifest.TierRequired, Installable: true}
	external := manifest.Package{Name: "docker/cli", Version: "v27.5.1", Binary: "docker", Tier: manifest.TierRequired}
	gated := manifest.Package{Name: "stub", Binary: "stub", Tier: manifest.TierRequired}
	optional := manifest.Package{Name: "helm/helm", Version: "v4.3.1", Binary: "helm", Tier: manifest.TierOptional, Installable: true}
	cases := []struct {
		name      string
		s         ToolStatus
		wantNeeds bool
		wantLabel string
	}{
		{name: "required missing", s: ToolStatus{Package: req, Verdict: VerdictMissing}, wantNeeds: true, wantLabel: "missing"},
		{name: "required out of range", s: ToolStatus{Package: req, Verdict: VerdictOutOfRange}, wantNeeds: true, wantLabel: "below minimum"},
		{name: "required unrecognized", s: ToolStatus{Package: req, Verdict: VerdictUnrecognized}, wantNeeds: true, wantLabel: "unrecognized"},
		{name: "required ok", s: ToolStatus{Package: req, Verdict: VerdictInRange}, wantNeeds: false, wantLabel: "ok"},
		{name: "required unverifiable", s: ToolStatus{Package: req, Verdict: VerdictUnverifiable}, wantNeeds: false, wantLabel: "unverifiable"},
		{name: "required, no core report, not on PATH", s: ToolStatus{Package: req}, wantNeeds: true, wantLabel: "not installed"},
		{name: "required on PATH, no core report", s: ToolStatus{Package: req, Path: "/usr/bin/gh"}, wantNeeds: true, wantLabel: "on PATH (unmanaged)"},
		{name: "check-only missing is never installed", s: ToolStatus{Package: external, Verdict: VerdictMissing}, wantLabel: "missing"},
		{name: "check-only too old is never installed", s: ToolStatus{Package: external, Verdict: VerdictOutOfRange}, wantLabel: "below minimum"},
		{name: "check-only on PATH, no core report", s: ToolStatus{Package: external, Path: "/usr/bin/docker"}, wantLabel: "on PATH (unmanaged)"},
		{name: "check-only absent, no core report", s: ToolStatus{Package: external}, wantLabel: "not installed"},
		{name: "gated", s: ToolStatus{Package: gated}, wantLabel: "unavailable"},
		{name: "optional absent", s: ToolStatus{Package: optional}, wantNeeds: true, wantLabel: "not installed"},
		{name: "optional on PATH is left alone", s: ToolStatus{Package: optional, Path: "/usr/bin/helm"}, wantLabel: "on PATH (unmanaged)"},
		{name: "optional an older core still checks", s: ToolStatus{Package: optional, Path: "/usr/bin/helm", Verdict: VerdictOutOfRange}, wantNeeds: true, wantLabel: "below minimum"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.s.NeedsInstall(); got != tc.wantNeeds {
				t.Errorf("NeedsInstall = %v, want %v", got, tc.wantNeeds)
			}
			if got := tc.s.Label(); got != tc.wantLabel {
				t.Errorf("Label = %q, want %q", got, tc.wantLabel)
			}
		})
	}
}

func TestCollect(t *testing.T) {
	m, err := manifest.Parse([]byte("packages:\n"+
		"  - name: cli/cli@v2.65.0\n    tags: [required]\n"+
		"  - name: privtool@v1.2.0\n    tags: [required]\n"+
		"  - name: mikefarah/yq@v4.40.0\n    tags: [required]\n"+
		"  - name: stub\n    tags: [required]\n"), "v2.60.1")
	if err != nil {
		t.Fatal(err)
	}
	core, err := ParseCoreReport([]byte(statusCoreJSON), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	env := sys.Env{LookPath: func(b string) (string, error) {
		if b == "yq" {
			return "/root/bin/yq", nil
		}
		return "", exec.ErrNotFound
	}}

	got := Collect(m, &core, env)
	byBin := map[string]ToolStatus{}
	for _, s := range got {
		byBin[s.Package.Binary] = s
	}
	if s := byBin["privtool"]; s.Verdict != VerdictOutOfRange || s.Found != "0.9.0" || s.Target != "1.2.0" || s.Range != ">=1.2.0 <2" {
		t.Errorf("privtool = %+v", s)
	}
	if s := byBin["yq"]; s.Verdict != VerdictUnknown || s.Installed() != "" || s.Path != "/root/bin/yq" || s.Label() != "on PATH (unmanaged)" {
		t.Errorf("yq = %+v", s)
	}
	if s := byBin["stub"]; s.Target != "" || s.Label() != "unavailable" {
		t.Errorf("stub = %+v", s)
	}

	noCore := Collect(m, nil, env)
	if s := noCore[0]; s.Verdict != VerdictUnknown || !s.NeedsInstall() {
		t.Errorf("without core gh = %+v, want unknown and preselected", s)
	}
}

func TestParseCoreReportMinOnly(t *testing.T) {
	const doc = `{"schemaVersion":1,"cliVersion":"5.7.0","tools":[` +
		`{"binary":"helm","found":"5.2.0","range":">=3.16.3","min":"3.16.3","verdict":"in-range"}]}`
	r, err := ParseCoreReport([]byte(doc), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	ct, ok := r.Tool("helm")
	if !ok || ct.Below != "" || ParseVerdict(ct.Verdict) != VerdictInRange {
		t.Fatalf("a Min-only tool must keep core's verdict with no upper bound: %+v", ct)
	}
	m, err := manifest.Parse([]byte("packages:\n  - name: helm/helm@v4.3.1\n    tags: [required]\n"), "v2.60.1")
	if err != nil {
		t.Fatal(err)
	}
	got := Collect(m, &r, sys.Env{LookPath: func(string) (string, error) { return "", exec.ErrNotFound }})
	if len(got) != 1 || got[0].Verdict != VerdictInRange || got[0].Found != "5.2.0" || got[0].NeedsInstall() {
		t.Errorf("a newer-than-pin helm is fine: %+v", got)
	}
}
