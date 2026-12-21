package preflight

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// report_test.go covers the `gol preflight` report's tool rows: which copy resolves, the other copies it shadows on PATH, and the
// deterministic rendering. The report no longer classifies
// aqua-vs-system provenance — which copy wins, and whether it is in range, is
// what matters.

// touchExec writes an executable stub file at dir/name and returns its path.
func touchExec(t *testing.T, dir, name string) string {
	t.Helper()
	return rangeTestWriteMode(t, dir, name, 0o755)
}

// rangeTestWriteMode writes a stub file at dir/name with exactly mode (chmod
// after the write, so the umask cannot strip or keep a bit by accident).
func rangeTestWriteMode(t *testing.T, dir, name string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatalf("write %s: %v", p, err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatalf("chmod %s: %v", p, err)
	}
	return p
}

// rangeTestMkdirs creates n directories under a fresh t.TempDir().
func rangeTestMkdirs(t *testing.T, n int) []string {
	t.Helper()
	root := t.TempDir()
	dirs := make([]string, 0, n)
	for i := range n {
		d := filepath.Join(root, string(rune('a'+i)))
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
		dirs = append(dirs, d)
	}
	return dirs
}

// rangeTestSetPath points the environment seam's PATH at dirs (joined with the
// list separator, verbatim, so empty and repeated entries are preserved).
func rangeTestSetPath(t *testing.T, dirs ...string) {
	t.Helper()
	path := strings.Join(dirs, string(os.PathListSeparator))
	swapVar(t, &getenvFn, func(k string) string {
		if k == "PATH" {
			return path
		}
		return ""
	})
}

// rangeTestProbe is one stubbed tool for the report: where it resolves ("" for
// missing) and what its version probe answers.
type rangeTestProbe struct {
	path    string
	version string
	err     error
}

// rangeTestStubTools replaces the gate's LookPath and probe seams with a lookup
// keyed by binary. A binary absent from the map is missing, so a test can focus
// on one row of the full [toolreq] table BuildReport always reports. The probe
// stub asserts it is handed the RESOLVED path.
func rangeTestStubTools(t *testing.T, tools map[string]rangeTestProbe) {
	t.Helper()
	swapVar(t, &toolLookPathFn, func(bin string) (string, error) {
		if p, ok := tools[bin]; ok && p.path != "" {
			return p.path, nil
		}
		return "", errors.New("not found")
	})
	swapVar(t, &toolVersionFn, func(_ context.Context, bin, path string) (string, error) {
		p, ok := tools[bin]
		if !ok || path != p.path {
			t.Errorf("probe for %s at %q, want the resolved copy %q", bin, path, p.path)
		}
		return p.version, p.err
	})
}

// neutralizePlugins forces the plugin registry to appear empty so tool tests are
// not affected by plugin discovery.
func neutralizePlugins(t *testing.T) {
	t.Helper()
	swapVar(t, &pluginRequirementCountFn, func() int { return 0 })
	swapVar(t, &pluginDiscoverFn, func(string) ([]*plugin.DiscoveredPlugin, error) { return nil, nil })
}

// rangeTestToolRow returns the row for name, failing when it is absent.
func rangeTestToolRow(t *testing.T, r Report, name string) ToolStatus {
	t.Helper()
	for _, s := range r.Tools {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("report has no row for %q", name)
	return ToolStatus{}
}

// TestBuildReport_RowsFollowTheRequirementTable asserts every required tool has
// exactly one row, in [toolreq] order, carrying its requirement — so a missing
// tool is reported rather than silently omitted.
func TestBuildReport_RowsFollowTheRequirementTable(t *testing.T) {
	rangeTestSetPath(t)
	neutralizePlugins(t)
	rangeTestStubTools(t, map[string]rangeTestProbe{"grype": {path: "/x/grype", version: "0.116.0"}})

	report := BuildReport(ReportOptions{})
	want := rangeTestBinaries(toolreq.All())
	got := make([]string, 0, len(report.Tools))
	for _, row := range report.Tools {
		got = append(got, row.Name)
		if row.Requirement.Binary != row.Name {
			t.Errorf("row %q carries the requirement for %q", row.Name, row.Requirement.Binary)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	grype := rangeTestToolRow(t, report, "grype")
	if grype.Verdict != VerdictInRange || grype.ResolvedPath != "/x/grype" || grype.ResolvedVersion != "0.116.0" {
		t.Errorf("grype row = %+v, want in range at /x/grype reporting 0.116.0", grype)
	}
	if got := len(report.MissingTools()); got != len(want)-1 {
		t.Errorf("MissingTools() has %d rows, want %d", got, len(want)-1)
	}
}

// TestBuildReport_OtherPathsListsShadowedCopies pins the shadowing column: every
// OTHER executable copy of the binary on PATH, in PATH order, without the
// resolved copy, without duplicates, and without non-executable files or
// directories (the same test exec.LookPath applies).
func TestBuildReport_OtherPathsListsShadowedCopies(t *testing.T) {
	d := rangeTestMkdirs(t, 6)
	resolvedHelm := touchExec(t, d[0], "grype")
	shadowB := touchExec(t, d[1], "grype")
	rangeTestWriteMode(t, d[2], "grype", 0o644) // not executable
	if err := os.MkdirAll(filepath.Join(d[3], "grype"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	shadowE := touchExec(t, d[4], "grype")
	resolvedTask := touchExec(t, d[0], "task")
	strayKubectl := touchExec(t, d[5], "syft")

	// Empty and repeated entries are deliberate: neither may produce a row.
	rangeTestSetPath(t, d[0], "", d[1], d[2], d[0], d[3], d[1], d[4], d[5])
	neutralizePlugins(t)
	rangeTestStubTools(t, map[string]rangeTestProbe{
		// An uncleaned resolved path must still be recognised as the winner.
		"grype": {path: d[0] + string(filepath.Separator) + "." + string(filepath.Separator) + "grype", version: "0.115.0"},
		"task":  {path: resolvedTask, version: "3.40.0"},
	})

	report := BuildReport(ReportOptions{})

	tests := []struct {
		name       string
		want       []string
		wantShadow string
	}{
		{name: "grype", want: []string{shadowB, shadowE},
			wantShadow: "also on PATH (shadowed by " + d[0] + string(filepath.Separator) + "." + string(filepath.Separator) +
				"grype): " + shadowB + ", " + shadowE},
		{name: "task", want: []string{}},
		// syft did not resolve, so every copy is "other" — but nothing is
		// shadowed by a copy that does not exist, so no shadow line is drawn.
		{name: "syft", want: []string{strayKubectl}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rangeTestAssertOtherPaths(t, rangeTestToolRow(t, report, tc.name), tc.want, tc.wantShadow)
		})
	}
	if shadowed := report.ShadowedTools(); len(shadowed) != 2 {
		t.Errorf("ShadowedTools() = %d rows, want grype and syft", len(shadowed))
	}
	if got := rangeTestToolRow(t, report, "grype").ResolvedPath; filepath.Clean(got) != resolvedHelm {
		t.Errorf("grype ResolvedPath = %q, want the copy at %q", got, resolvedHelm)
	}
}

// rangeTestAssertOtherPaths asserts a row's shadowed copies (never nil) and its
// shadow line ("" when none must be drawn).
func rangeTestAssertOtherPaths(t *testing.T, row ToolStatus, want []string, wantShadow string) {
	t.Helper()
	if row.OtherPaths == nil {
		t.Fatal("OtherPaths is nil, want a non-nil slice")
	}
	if !slices.Equal(row.OtherPaths, want) {
		t.Errorf("OtherPaths = %v, want %v", row.OtherPaths, want)
	}
	got := row.ShadowWarning()
	if wantShadow == "" && got != "" {
		t.Errorf("ShadowWarning() = %q, want none", got)
	}
	if !strings.Contains(got, wantShadow) {
		t.Errorf("ShadowWarning() = %q, want it to contain %q", got, wantShadow)
	}
}

// TestOtherPathCopies_SymlinkedDirIsTheSameFile pins the merged-/usr case: a
// PATH directory that is a symlink to another (/bin -> /usr/bin) reaches the
// SAME file, which must not be reported as shadowing itself, while a genuinely
// different copy still is.
func TestOtherPathCopies_SymlinkedDirIsTheSameFile(t *testing.T) {
	d := rangeTestMkdirs(t, 2)
	resolved := touchExec(t, d[0], "helm")
	other := touchExec(t, d[1], "helm")
	alias := filepath.Join(t.TempDir(), "bin")
	if err := os.Symlink(d[0], alias); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	rangeTestSetPath(t, d[0], alias, d[1])

	if got := otherPathCopies("helm", resolved); !slices.Equal(got, []string{other}) {
		t.Errorf("otherPathCopies = %v, want only the distinct copy %v", got, []string{other})
	}
	if got := otherPathCopies("helm", filepath.Join(alias, "helm")); !slices.Equal(got, []string{other}) {
		t.Errorf("resolved through the alias: otherPathCopies = %v, want %v", got, []string{other})
	}
}

// TestOtherPathCopies_EmptyPath asserts an unset PATH yields an empty, non-nil
// list rather than scanning anything.
func TestOtherPathCopies_EmptyPath(t *testing.T) {
	rangeTestSetPath(t)
	got := otherPathCopies("helm", "/usr/bin/helm")
	if got == nil || len(got) != 0 {
		t.Fatalf("otherPathCopies with empty PATH = %#v, want an empty, non-nil slice", got)
	}
}

func TestBuildReport_PluginFindings(t *testing.T) {
	rangeTestSetPath(t)
	rangeTestStubTools(t, nil)
	swapVar(t, &pluginRequirementCountFn, func() int { return 1 })
	swapVar(t, &pluginDiscoverFn, func(string) ([]*plugin.DiscoveredPlugin, error) { return nil, nil })
	swapVar(t, &pluginCheckFn, func([]*plugin.DiscoveredPlugin) plugin.PluginReport {
		return plugin.PluginReport{Missing: []plugin.PluginRequirement{{Name: "generate", Mandatory: true}}}
	})

	report := BuildReport(ReportOptions{PluginDir: t.TempDir()})
	if !report.HasMissingMandatory() {
		t.Fatal("expected HasMissingMandatory() = true for a missing mandatory plugin")
	}
	if len(report.Plugins.Missing) != 1 {
		t.Fatalf("Plugins.Missing = %+v, want the missing generate plugin", report.Plugins.Missing)
	}
}

func TestBuildReport_PluginDiscoverErrorIsNonFatal(t *testing.T) {
	rangeTestSetPath(t)
	all := map[string]rangeTestProbe{}
	for _, r := range toolreq.All() {
		all[r.Binary] = rangeTestProbe{path: "/x/" + r.Binary, version: r.Min}
	}
	rangeTestStubTools(t, all)
	swapVar(t, &pluginRequirementCountFn, func() int { return 1 })
	swapVar(t, &pluginDiscoverFn, func(string) ([]*plugin.DiscoveredPlugin, error) {
		return nil, errors.New("disk gone")
	})
	swapVar(t, &pluginCheckFn, func([]*plugin.DiscoveredPlugin) plugin.PluginReport { return plugin.PluginReport{} })

	report := BuildReport(ReportOptions{})
	if report.HasMissingMandatory() {
		t.Fatal("a discovery error must not be treated as a mandatory finding")
	}
	if len(report.Versions.Plugins) != 0 {
		t.Errorf("Versions.Plugins = %+v, want none after a discovery error", report.Versions.Plugins)
	}
}

// TestBuildReport_SurfacesVersions asserts the caller-supplied coordinates and
// the discovered plugins reach the Versions section.
func TestBuildReport_SurfacesVersions(t *testing.T) {
	rangeTestSetPath(t)
	rangeTestStubTools(t, nil)
	swapVar(t, &pluginRequirementCountFn, func() int { return 0 })
	swapVar(t, &pluginDiscoverFn, func(string) ([]*plugin.DiscoveredPlugin, error) {
		return []*plugin.DiscoveredPlugin{{Manifest: &plugin.PluginManifest{Name: "tools", Version: "0.1.0", GolemMajor: 5}}}, nil
	})

	r := BuildReport(ReportOptions{
		CLIVersion: "5.1.0", CLIMajor: 5, SemverVersion: "1.1.6",
		ReusableCIRef: "v7",
	})
	v := r.Versions
	if v.CLIVersion != "5.1.0" || v.CLIMajor != 5 || v.SemverVersion != "1.1.6" ||
		v.ReusableCIRef != "v7" || v.SemverCompatibleMajor <= 0 {
		t.Errorf("Versions = %+v, want the supplied coordinates", v)
	}
	if len(v.Plugins) != 1 || v.Plugins[0].Name != "tools" || !v.Plugins[0].CompatibleWithCLI {
		t.Errorf("Versions.Plugins = %+v, want the compatible tools plugin", v.Plugins)
	}
}

// rangeTestReq returns the real requirement for bin.
func rangeTestReq(t *testing.T, bin string) toolreq.Requirement {
	t.Helper()
	return rangeTestReqs(t, bin)[0]
}

// TestRenderReport_Golden pins the exact report layout: name, observed version,
// supported range, resolved path and verdict, with a shadow sub-line where
// another copy is on PATH, between the unchanged Versions and Plugins sections.
func TestRenderReport_Golden(t *testing.T) {
	report := Report{
		Versions: Versions{
			CLIVersion:            "5.1.0",
			CLIMajor:              5,
			SemverVersion:         "1.2.0",
			SemverCompatibleMajor: 1,
			ReusableCIRef:         "v1",
			Plugins: []PluginVersion{
				{Name: "generate", Version: "1.2.0", GolemRange: "^5.0.0", CompatibleWithCLI: true},
				{Name: "legacy", Version: "0.9.0", GolemRange: "^4.0.0", CompatibleWithCLI: false},
				{Name: "demo", Version: "0.1.0", GolemRange: ">=5.0.0 <7.0.0", CompatibleWithCLI: true},
			},
		},
		PluginRequirements: 2,
		Tools: []ToolStatus{
			{
				Requirement: rangeTestReq(t, "helm"), Name: "helm", Verdict: VerdictInRange,
				ResolvedVersion: "3.16.3", ResolvedPath: "/usr/local/bin/helm",
				OtherPaths: []string{"/usr/bin/helm", "/opt/bin/helm"},
			},
			{
				Requirement: rangeTestReq(t, "task"), Name: "task", Verdict: VerdictOutOfRange,
				ResolvedVersion: "3.12.0", ResolvedPath: "/home/u/.local/bin/task", OtherPaths: []string{},
			},
			{
				Requirement: rangeTestReq(t, "kubectl"), Name: "kubectl", Verdict: VerdictUnverifiable,
				ResolvedPath: "/usr/bin/kubectl", VersionErr: errors.New("timeout"),
			},
			{
				Requirement: rangeTestReq(t, "gh"), Name: "gh", Verdict: VerdictUnrecognized,
				ResolvedPath: "/usr/bin/gh", VersionErr: errors.New("unrecognised"),
			},
			{Requirement: rangeTestReq(t, "syft"), Name: "syft", Verdict: VerdictMissing},
			{
				Requirement: rangeTestReq(t, "kubectx"), Name: "kubectx", Verdict: VerdictInRange,
				ResolvedVersion: "1.2.0", ResolvedPath: "/home/u/.local/bin/kubectx",
			},
		},
	}

	var buf bytes.Buffer
	RenderReport(&buf, report)

	want := "" +
		"Versions:\n" +
		"  golem CLI:         5.1.0\n" +
		"  semver plugin:     1.2.0  (compatible with ^1.0.0)\n" +
		"  golem CI ref:      v1\n" +
		"  plugins:\n" +
		"    • generate 1.2.0 (golem ^5.0.0)\n" +
		"    • legacy 0.9.0 (golem ^4.0.0)  ⚠ outside the golem versions it supports\n" +
		"    • demo 0.1.0 (golem >=5.0.0 <7.0.0)\n" +
		"Tools:\n" +
		// Every version below is an OBSERVATION of the binary at the path beside
		// it; the range is what this CLI supports, never a claim about the file.
		"  helm     3.16.3        >=3.16.3  /usr/local/bin/helm         (in range)\n" +
		"    ⚠ helm also on PATH (shadowed by /usr/local/bin/helm): /usr/bin/helm, /opt/bin/helm\n" +
		"  task     3.12.0        >=3.40.0  /home/u/.local/bin/task     (OUT OF RANGE)\n" +
		// A version that could not be read says so; it never falls back to the
		// range minimum, which would be a claim the report cannot support.
		"  kubectl  (unverified)  >=1.32.0  /usr/bin/kubectl            (version unverifiable)\n" +
		"  gh       (unverified)  >=2.66.0  /usr/bin/gh                 (version unrecognized)\n" +
		// A missing tool has no version to state, so it states none.
		"  syft     -             >=1.46.0  (not found)                 (missing)\n" +
		"  kubectx  1.2.0         >=1.2.0   /home/u/.local/bin/kubectx  (in range)\n" +
		"Plugins:\n" +
		"  (all 2 registered plugin requirements satisfied)\n"

	if got := buf.String(); got != want {
		t.Fatalf("RenderReport mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// TestRenderReport_EmptyAndSkewed covers the branches the golden does not: no
// tools, an unresolved semver plugin, a skewed one and no installed plugins.
func TestRenderReport_EmptyAndSkewed(t *testing.T) {
	tests := []struct {
		name string
		r    Report
		want []string
	}{
		{
			name: "nothing known",
			r:    Report{Versions: Versions{SemverCompatibleMajor: 1}},
			want: []string{
				"  golem CLI:         (unknown)\n",
				"  semver plugin:     (unresolved; requires ^1.0.0)\n",
				"  plugins:           (none installed)\n",
				"Tools:\n  (none)\n",
			},
		},
		{
			name: "skewed semver plugin",
			r:    Report{Versions: Versions{SemverVersion: "2.0.0", SemverCompatibleMajor: 1}},
			want: []string{"  semver plugin:     2.0.0  ⚠ incompatible: requires ^1.0.0\n"},
		},
		{
			name: "a prerelease outside the required range is incompatible",
			r:    Report{Versions: Versions{SemverVersion: "1.0.0-rc.1", SemverCompatibleMajor: 1, SemverRange: "^1.0.0"}},
			want: []string{"  semver plugin:     1.0.0-rc.1  ⚠ incompatible: requires ^1.0.0\n"},
		},
		{
			name: "a plugin that declares only golemVersion shows its range",
			r: Report{Versions: Versions{Plugins: []PluginVersion{
				{Name: "demo", Version: "0.1.0", GolemRange: "^1.0.0", CompatibleWithCLI: false},
				{Name: "bare", Version: "0.2.0", CompatibleWithCLI: true},
			}}},
			want: []string{
				"    • demo 0.1.0 (golem ^1.0.0)  ⚠ outside the golem versions it supports\n",
				"    • bare 0.2.0\n",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			RenderReport(&buf, tc.r)
			for _, want := range tc.want {
				if !strings.Contains(buf.String(), want) {
					t.Errorf("RenderReport output missing %q; got:\n%s", want, buf.String())
				}
			}
		})
	}
}

func TestRenderReport_PluginFindings(t *testing.T) {
	report := Report{
		PluginRequirements: 3,
		Plugins: plugin.PluginReport{
			Missing:  []plugin.PluginRequirement{{Name: "generate"}},
			Disabled: []plugin.PluginRequirement{{Name: "deploy"}},
			Warnings: []string{`recommended plugin "docs" is not installed`},
		},
	}
	var buf bytes.Buffer
	RenderReport(&buf, report)
	got := buf.String()
	for _, want := range []string{
		"  ✗ generate (mandatory, not installed)",
		"  ✗ deploy (mandatory, disabled)",
		`  ⚠ recommended plugin "docs" is not installed`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("RenderReport output missing %q; got:\n%s", want, got)
		}
	}
	if strings.Contains(got, "satisfied") {
		t.Errorf("a report with findings must not claim satisfaction; got:\n%s", got)
	}
}

// TestRenderReport_WarningsOnlyAreNotAPass covers the other edge of a vacuous pass: warnings
// with no hard findings are still rendered rather than replaced by a pass line.
func TestRenderReport_WarningsOnlyAreNotAPass(t *testing.T) {
	var buf bytes.Buffer
	RenderReport(&buf, Report{Plugins: plugin.PluginReport{Warnings: []string{"heads up"}}})
	if !strings.Contains(buf.String(), "  ⚠ heads up\n") || strings.Contains(buf.String(), "nothing was verified") {
		t.Errorf("warnings-only plugin section = %q", buf.String())
	}
}
