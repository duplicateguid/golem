package preflight

import (
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
)

// coverage_test.go holds small branch-coverage tests for accessors, defaults
// and the real implementations behind seams. Since the removal of the aqua
// install, bootstrap, token and shell-profile code, their cases went with it.

func TestToolStatusDisplayAccessors(t *testing.T) {
	tests := []struct {
		name       string
		status     ToolStatus
		wantPath   string
		wantShadow bool
	}{
		{
			name:     "missing tool",
			status:   ToolStatus{Name: "helm", Verdict: VerdictMissing},
			wantPath: "(not found)",
		},
		{
			name:     "resolved tool with no other copy",
			status:   ToolStatus{Name: "helm", Verdict: VerdictInRange, ResolvedVersion: "3.16.3", ResolvedPath: "/a/helm"},
			wantPath: "/a/helm",
		},
		{
			name: "shadowing tool",
			status: ToolStatus{
				Name: "helm", Verdict: VerdictInRange, ResolvedVersion: "3.16.3",
				ResolvedPath: "/a/helm", OtherPaths: []string{"/b/helm"},
			},
			wantPath:   "/a/helm",
			wantShadow: true,
		},
		{
			// Nothing resolved, so nothing shadows the stray copy.
			name:     "unresolved tool with a stray copy",
			status:   ToolStatus{Name: "helm", Verdict: VerdictMissing, OtherPaths: []string{"/b/helm"}},
			wantPath: "(not found)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, want := tt.status.DisplayVersion(), displayVersion(tt.status); got != want {
				t.Errorf("DisplayVersion() = %q, want %q", got, want)
			}
			if got := tt.status.DisplayPath(); got != tt.wantPath {
				t.Errorf("DisplayPath() = %q, want %q", got, tt.wantPath)
			}
			got := tt.status.ShadowWarning()
			if got != shadowMessage(tt.status) {
				t.Errorf("ShadowWarning() = %q, want %q", got, shadowMessage(tt.status))
			}
			if (got != "") != tt.wantShadow {
				t.Errorf("ShadowWarning() = %q, want a warning: %v", got, tt.wantShadow)
			}
		})
	}
}

func TestVersionsSemverSkewed(t *testing.T) {
	tests := []struct {
		name     string
		versions Versions
		want     bool
	}{
		{name: "unresolved version is not skewed", versions: Versions{SemverCompatibleMajor: 5}},
		{name: "unparsable version is not skewed", versions: Versions{SemverVersion: "not-a-version", SemverCompatibleMajor: 5}},
		{name: "matching major is not skewed", versions: Versions{SemverVersion: "v5.1.0", SemverCompatibleMajor: 5}},
		{name: "differing major is skewed", versions: Versions{SemverVersion: "v4.1.0", SemverCompatibleMajor: 5}, want: true},
		{name: "a prerelease of the required major is outside ^1.0.0", versions: Versions{SemverVersion: "1.0.0-rc.1", SemverCompatibleMajor: 1, SemverRange: "^1.0.0"}, want: true},
		{name: "a version below the range floor is skewed", versions: Versions{SemverVersion: "1.1.0", SemverCompatibleMajor: 1, SemverRange: "^1.2.0"}, want: true},
		{name: "a version inside the range is not skewed", versions: Versions{SemverVersion: "1.2.3", SemverCompatibleMajor: 1, SemverRange: "^1.2.0"}},
		{name: "an unparsable range is not skewed", versions: Versions{SemverVersion: "1.2.3", SemverRange: "not a range"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.versions.SemverSkewed(); got != tt.want {
				t.Errorf("SemverSkewed() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRenderSemverVersion(t *testing.T) {
	tests := []struct {
		name     string
		versions Versions
		want     string
	}{
		{name: "unresolved", versions: Versions{SemverCompatibleMajor: 5}, want: "unresolved"},
		{name: "skewed", versions: Versions{SemverVersion: "v4.1.0", SemverCompatibleMajor: 5}, want: "incompatible"},
		{name: "compatible", versions: Versions{SemverVersion: "v5.1.0", SemverCompatibleMajor: 5}, want: "compatible with ^5.0.0"},
		{name: "prerelease is incompatible with the range", versions: Versions{SemverVersion: "1.0.0-rc.1", SemverRange: "^1.0.0"}, want: "incompatible: requires ^1.0.0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := renderSemverVersion(tt.versions)
			if !strings.Contains(got, tt.want) {
				t.Errorf("renderSemverVersion = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}

func TestReportShadowedTools(t *testing.T) {
	shadowed := ToolStatus{Name: "helm", ResolvedPath: "/a/helm", OtherPaths: []string{"/b/helm"}}
	clean := ToolStatus{Name: "kubectl", ResolvedPath: "/a/kubectl", OtherPaths: []string{}}

	tests := []struct {
		name  string
		tools []ToolStatus
		want  []string
	}{
		{name: "no tools"},
		{name: "no shadowing", tools: []ToolStatus{clean}},
		{name: "shadowing preserves table order", tools: []ToolStatus{clean, shadowed}, want: []string{"helm"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Report{Tools: tt.tools}.ShadowedTools()

			names := make([]string, 0, len(got))
			for _, s := range got {
				names = append(names, s.Name)
			}
			if strings.Join(names, ",") != strings.Join(tt.want, ",") {
				t.Errorf("ShadowedTools() = %v, want %v", names, tt.want)
			}
		})
	}
}

func TestPluginVersions(t *testing.T) {
	discovered := []*plugin.DiscoveredPlugin{
		nil,
		{},
		{Manifest: &plugin.PluginManifest{Name: "matching", Version: "1.0.0", GolemMajor: 5}},
		{Manifest: &plugin.PluginManifest{Name: "skewed", Version: "2.0.0", GolemMajor: 4}},
		{Manifest: &plugin.PluginManifest{Name: "ranged", Version: "0.1.0", GolemVersion: "^5.0.0"}},
	}
	wantRanges := []string{
		vrange.FromMajor(5).Display(), vrange.FromMajor(4).Display(), "^5.0.0",
	}

	tests := []struct {
		name           string
		cliVersion     string
		wantNames      []string
		wantCompatible []bool
	}{
		{
			name:           "a release CLI flags the skewed plugin",
			cliVersion:     "5.1.0",
			wantNames:      []string{"matching", "skewed", "ranged"},
			wantCompatible: []bool{true, false, true},
		},
		{
			name:           "a build that is not a release treats everything as compatible",
			cliVersion:     "dev",
			wantNames:      []string{"matching", "skewed", "ranged"},
			wantCompatible: []bool{true, true, true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pluginVersions(discovered, tt.cliVersion)

			if len(got) != len(tt.wantNames) {
				t.Fatalf("pluginVersions returned %d entries, want %d", len(got), len(tt.wantNames))
			}
			for i, pv := range got {
				want := PluginVersion{
					Name: tt.wantNames[i], Version: pv.Version, GolemRange: wantRanges[i],
					CompatibleWithCLI: tt.wantCompatible[i],
				}
				if pv != want {
					t.Errorf("entry %d = %+v, want %+v", i, pv, want)
				}
			}
		})
	}
}

// TestBuildVersionsCarriesTheSemverRange pins that the report judges the semver
// plugin by the range the preflight check uses.
func TestBuildVersionsCarriesTheSemverRange(t *testing.T) {
	swapVar(t, &semverRangeFn, func() string { return "^1.0.0" })

	got := buildVersions(ReportOptions{SemverVersion: "1.0.0-rc.1"}, nil)

	if got.SemverRange != "^1.0.0" {
		t.Errorf("SemverRange = %q, want ^1.0.0", got.SemverRange)
	}
	if !got.SemverSkewed() {
		t.Error("1.0.0-rc.1 must be skewed against ^1.0.0, as the preflight check judges it")
	}
}

func TestStderrDefaults(t *testing.T) {
	tests := []struct {
		name    string
		resolve func() io.Writer
	}{
		{name: "ToolCheck", resolve: func() io.Writer { return ToolCheck{}.stderr() }},
		{name: "SemverCheck", resolve: func() io.Writer { return SemverCheck{}.stderr() }},
		{name: "PluginCheck", resolve: func() io.Writer { return PluginCheck{}.stderr() }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.resolve(); got != os.Stderr {
				t.Errorf("stderr default = %v, want os.Stderr", got)
			}
		})
	}
}

func TestCIMigrationMessage(t *testing.T) {
	got := CIMigrationMessage()

	if !strings.Contains(got, DriftRemediationCmd) {
		t.Errorf("message = %q, want it to name %q", got, DriftRemediationCmd)
	}
}

func TestStdinFdFn_RealImplementation(t *testing.T) {
	if got := stdinFdFn(); got != os.Stdin.Fd() {
		t.Errorf("stdinFdFn() = %d, want %d", got, os.Stdin.Fd())
	}
}

func TestPluginRequirementCountFn_RealImplementation(t *testing.T) {
	want := len(plugin.MandatoryPlugins()) + len(plugin.RecommendedPlugins())

	if got := pluginRequirementCountFn(); got != want {
		t.Errorf("pluginRequirementCountFn() = %d, want %d", got, want)
	}
}

func TestSemverSeams_RealImplementations(t *testing.T) {
	// The version seam reads the plugin directory; an empty one holds no plugin.
	if _, err := semverVersionFn(t.TempDir()); err == nil {
		t.Error("semverVersionFn() succeeded with no plugin installed, want an error")
	}
	if got := semverRangeFn(); got == "" {
		t.Error("semverRangeFn() is empty, want the semver requirement's range")
	}
}

func TestFmtHelpersDoNotPanicOnZeroValues(t *testing.T) {
	// Cheap guard: the report renderers must tolerate a zero Report rather than
	// dereferencing nil slices.
	r := Report{}

	if got := len(r.ShadowedTools()); got != 0 {
		t.Errorf("ShadowedTools() length = %d, want 0", got)
	}
	if got := len(r.MissingTools()); got != 0 {
		t.Errorf("MissingTools() length = %d, want 0", got)
	}
	_ = fmt.Sprint(r.HasMissingMandatory())
}
