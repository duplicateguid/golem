package preflight

import (
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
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

func TestVersionsMintakaSkewed(t *testing.T) {
	tests := []struct {
		name     string
		versions Versions
		want     bool
	}{
		{name: "unresolved version is not skewed", versions: Versions{MintakaCompatibleMajor: 5}},
		{name: "unparsable version is not skewed", versions: Versions{MintakaVersion: "not-a-version", MintakaCompatibleMajor: 5}},
		{name: "matching major is not skewed", versions: Versions{MintakaVersion: "v5.1.0", MintakaCompatibleMajor: 5}},
		{name: "differing major is skewed", versions: Versions{MintakaVersion: "v4.1.0", MintakaCompatibleMajor: 5}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.versions.MintakaSkewed(); got != tt.want {
				t.Errorf("MintakaSkewed() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRenderMintakaVersion(t *testing.T) {
	tests := []struct {
		name     string
		versions Versions
		want     string
	}{
		{name: "unresolved", versions: Versions{MintakaCompatibleMajor: 5}, want: "unresolved"},
		{name: "skewed", versions: Versions{MintakaVersion: "v4.1.0", MintakaCompatibleMajor: 5}, want: "incompatible"},
		{name: "compatible", versions: Versions{MintakaVersion: "v5.1.0", MintakaCompatibleMajor: 5}, want: "compatible major 5"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := renderMintakaVersion(tt.versions)
			if !strings.Contains(got, tt.want) {
				t.Errorf("renderMintakaVersion = %q, want it to contain %q", got, tt.want)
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
	}

	tests := []struct {
		name           string
		cliMajor       int
		wantNames      []string
		wantCompatible []bool
	}{
		{
			name:           "known CLI major flags the skewed plugin",
			cliMajor:       5,
			wantNames:      []string{"matching", "skewed"},
			wantCompatible: []bool{true, false},
		},
		{
			name:           "unknown CLI major treats everything as compatible",
			cliMajor:       0,
			wantNames:      []string{"matching", "skewed"},
			wantCompatible: []bool{true, true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pluginVersions(discovered, tt.cliMajor)

			if len(got) != len(tt.wantNames) {
				t.Fatalf("pluginVersions returned %d entries, want %d", len(got), len(tt.wantNames))
			}
			for i, pv := range got {
				want := PluginVersion{
					Name: tt.wantNames[i], Version: pv.Version, GolemMajor: pv.GolemMajor,
					CompatibleWithCLI: tt.wantCompatible[i],
				}
				if pv != want {
					t.Errorf("entry %d = %+v, want %+v", i, pv, want)
				}
			}
		})
	}
}

func TestStderrDefaults(t *testing.T) {
	tests := []struct {
		name    string
		resolve func() io.Writer
	}{
		{name: "ToolCheck", resolve: func() io.Writer { return ToolCheck{}.stderr() }},
		{name: "MintakaSkewCheck", resolve: func() io.Writer { return MintakaSkewCheck{}.stderr() }},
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

func TestMintakaSeams_RealImplementations(t *testing.T) {
	// The version seam shells out to mintaka; with an empty PATH it must fail
	// rather than hang or panic.
	t.Setenv("PATH", t.TempDir())

	if _, err := mintakaVersionFn(); err == nil {
		t.Error("mintakaVersionFn() succeeded with no mintaka on PATH, want an error")
	}
	if got := mintakaCompatibleMajorFn(); got <= 0 {
		t.Errorf("mintakaCompatibleMajorFn() = %d, want a positive major", got)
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
