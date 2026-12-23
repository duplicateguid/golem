package deploy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/chartprofile"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/layout"
)

const (
	planTestCluster = "dev"
	planTestProfile = "qa-example-1"
	planTestChart   = "pki-stack-config"
)

// overrideLayer is one override file to seed for a plan test.
type overrideLayer struct {
	profile string
	chart   string
	content string
}

// profileRepo scaffolds a repo root containing the given charts and override
// layers, and returns its path.
func profileRepo(t *testing.T, charts []string, layers []overrideLayer) string {
	t.Helper()
	root := t.TempDir()

	for _, chart := range charts {
		if err := os.MkdirAll(filepath.Join(root, layout.DefaultHelmCharts, chart), 0o755); err != nil {
			t.Fatalf("mkdir chart %s: %v", chart, err)
		}
	}
	for _, layer := range layers {
		dir := filepath.Join(root, chartprofile.RootDir, planTestCluster, layer.profile)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
		path := filepath.Join(dir, chartprofile.FileName(layer.chart))
		if err := os.WriteFile(path, []byte(layer.content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	return root
}

// runProfilePlan executes `deploy <args...> --plan` with osGetwd pointed at
// root, config's active cluster stubbed to activeCluster, and plan output
// captured.
// stubPlanClusterLookup makes every cluster name a defined one for the duration
// of a test.
//
// A plan now validates the cluster it names, so a preview for an
// undefined cluster is an error rather than a confident plan. These tests are
// about what the override section *renders*, not about name validation, so they
// declare their clusters here rather than each growing a config fixture. The
// validation itself is asserted in TestDeployTargetNeighbourhood.
func stubPlanClusterLookup(t *testing.T) {
	t.Helper()
	t.Cleanup(stubGuard(&configGetCluster, func(name string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{
			Registries:  []string{"reg.example.com:5000"},
			KubeContext: name + "-ctx",
		}, nil
	}))
}

func runProfilePlan(t *testing.T, root, activeCluster string, args ...string) string {
	t.Helper()

	stubPlanClusterLookup(t)

	cmd := newTestCmd()
	buf := &bytes.Buffer{}
	t.Cleanup(stubGuard(&osGetwd, func() (string, error) { return root, nil }))
	t.Cleanup(stubGuard(&configActiveCluster, func() string { return activeCluster }))
	var w io.Writer = buf
	t.Cleanup(stubGuard(&ejectWriter, w))
	t.Cleanup(resetEjectFlags)

	cmd.SetArgs(append(args, "--plan"))
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	if err := cmd.Execute(); err != nil {
		t.Fatalf("deploy %v --plan: %v", args, err)
	}
	return buf.String()
}

// TestProfilePlan_Rendering drives the override section through the real
// command tree for the scenarios a reviewer relies on.
func TestProfilePlan_Rendering(t *testing.T) {
	tests := []struct {
		name          string
		charts        []string
		layers        []overrideLayer
		args          []string
		activeCluster string
		wantContains  []string
		wantAbsent    []string
	}{
		{
			name:   "both layers are listed in helm -f order with merged values",
			charts: []string{planTestChart},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"},
				{profile: planTestProfile, chart: planTestChart, content: "pkiMode: selfsigned\n"},
			},
			args:          []string{"--cluster", planTestCluster, "--profile", planTestProfile},
			activeCluster: "",
			wantContains: []string{
				"Override profile: qa-example-1 (cluster: dev)",
				"applied in order: chart-overrides/dev/default/ then chart-overrides/dev/qa-example-1/",
				"1. chart-overrides/dev/default/pki-stack-config-overrides.yaml [default]",
				"2. chart-overrides/dev/qa-example-1/pki-stack-config-overrides.yaml [profile]",
				"merged values:",
				"pkiMode: selfsigned",
			},
		},
		{
			name:   "cluster falls back to the active cluster from config",
			charts: []string{planTestChart},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"},
				{profile: planTestProfile, chart: planTestChart, content: "pkiMode: selfsigned\n"},
			},
			args:          []string{"--profile", planTestProfile},
			activeCluster: planTestCluster,
			wantContains: []string{
				"Override profile: qa-example-1 (cluster: dev)",
				"1. chart-overrides/dev/default/pki-stack-config-overrides.yaml [default]",
			},
		},
		{
			name:   "profile default resolves to the default layer alone",
			charts: []string{planTestChart},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"},
				{profile: planTestProfile, chart: planTestChart, content: "pkiMode: selfsigned\n"},
			},
			args:          []string{"--cluster", planTestCluster, "--profile", chartprofile.DefaultProfile},
			activeCluster: "",
			wantContains: []string{
				"Override profile: default (cluster: dev)",
				"1. chart-overrides/dev/default/pki-stack-config-overrides.yaml [default]",
				"pkiMode: adcs",
			},
			wantAbsent: []string{"qa-example-1", "selfsigned"},
		},
		{
			name:   "a chart without overrides is reported alongside one with them",
			charts: []string{planTestChart, "other-chart"},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"},
				{profile: planTestProfile, chart: planTestChart, content: "pkiMode: selfsigned\n"},
			},
			args:          []string{"--cluster", planTestCluster, "--profile", planTestProfile},
			activeCluster: "",
			wantContains: []string{
				"  pki-stack-config\n",
				"  other-chart\n",
				"override files: none — chart installs with its own values",
			},
		},
		{
			name:   "the default layer alone renders without a profile flag",
			charts: []string{planTestChart},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"},
			},
			args:          []string{"--cluster", planTestCluster},
			activeCluster: "",
			wantContains: []string{
				"Override profile: default (cluster: dev)",
				"pkiMode: adcs",
			},
			wantAbsent: []string{"then chart-overrides/dev/"},
		},
		{
			name:          "no profile and no override files renders no section",
			charts:        []string{planTestChart},
			layers:        nil,
			args:          []string{"--cluster", planTestCluster},
			activeCluster: "",
			wantAbsent:    []string{"Override profile:"},
			wantContains:  []string{"Plan for: gol deploy"},
		},
		{
			name:          "a named profile without a resolvable cluster explains itself",
			charts:        []string{planTestChart},
			layers:        nil,
			args:          []string{"--profile", planTestProfile},
			activeCluster: "",
			wantContains: []string{
				"Override profile: qa-example-1",
				"no cluster — use --cluster or set active-cluster in config",
			},
		},
		{
			name:   "an explicit null is rendered so the deletion is reviewable",
			charts: []string{planTestChart},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\nadcsIssuer:\n  url: https://ca\n"},
				{profile: planTestProfile, chart: planTestChart, content: "pkiMode: selfsigned\nadcsIssuer: null\n"},
			},
			args:          []string{"--cluster", planTestCluster, "--profile", planTestProfile},
			activeCluster: "",
			wantContains:  []string{"adcsIssuer: null", "pkiMode: selfsigned"},
		},
		{
			name:   "deploy chart scopes the preview to the named chart",
			charts: []string{planTestChart, "other-chart"},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"},
				{profile: chartprofile.DefaultProfile, chart: "other-chart", content: "replicas: 9\n"},
				{profile: planTestProfile, chart: planTestChart, content: "extra: true\n"},
			},
			args:          []string{"chart", planTestChart, "--cluster", planTestCluster, "--profile", planTestProfile},
			activeCluster: "",
			wantContains:  []string{"  pki-stack-config\n", "pkiMode: adcs"},
			wantAbsent:    []string{"other-chart", "replicas: 9"},
		},
		{
			name:   "deploy charts previews every chart",
			charts: []string{planTestChart, "other-chart"},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: "other-chart", content: "replicas: 9\n"},
				{profile: planTestProfile, chart: planTestChart, content: "extra: true\n"},
			},
			args:          []string{"charts", "--cluster", planTestCluster, "--profile", planTestProfile},
			activeCluster: "",
			wantContains:  []string{"  pki-stack-config\n", "  other-chart\n", "replicas: 9"},
		},
		{
			name:   "a null cancelled by a later layer is warned about",
			charts: []string{planTestChart},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "adcsIssuer: null\n"},
				{profile: planTestProfile, chart: planTestChart, content: "adcsIssuer:\n  url: https://profile-ca\n"},
			},
			args: []string{"--cluster", planTestCluster, "--profile", planTestProfile},
			wantContains: []string{
				"warning: adcsIssuer is set to null in chart-overrides/dev/default/pki-stack-config-overrides.yaml",
				"but set again in chart-overrides/dev/qa-example-1/pki-stack-config-overrides.yaml, which cancels the deletion",
				"Helm restores the chart's own defaults beneath adcsIssuer",
			},
		},
		{
			name:   "a null replaced by a later scalar is warned about without claiming defaults return",
			charts: []string{planTestChart},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "adcsIssuer: null\n"},
				{profile: planTestProfile, chart: planTestChart, content: "adcsIssuer: disabled\n"},
			},
			args: []string{"--cluster", planTestCluster, "--profile", planTestProfile},
			wantContains: []string{
				"warning: adcsIssuer is set to null in chart-overrides/dev/default/pki-stack-config-overrides.yaml",
				"adcsIssuer is replaced by the later value, not deleted",
			},
			wantAbsent: []string{"Helm restores the chart's own defaults"},
		},
		{
			name:   "a null no later layer mentions deletes cleanly and is not warned about",
			charts: []string{planTestChart},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "adcsIssuer: null\n"},
				{profile: planTestProfile, chart: planTestChart, content: "pkiMode: selfsigned\n"},
			},
			args:         []string{"--cluster", planTestCluster, "--profile", planTestProfile},
			wantContains: []string{"adcsIssuer: null"},
			wantAbsent:   []string{"warning:"},
		},
		{
			name:   "deploy images does not preview overrides",
			charts: []string{planTestChart},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"},
			},
			args:          []string{"images", "--cluster", planTestCluster, "--profile", planTestProfile},
			activeCluster: "",
			wantAbsent:    []string{"Override profile:"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := profileRepo(t, tt.charts, tt.layers)
			out := runProfilePlan(t, root, tt.activeCluster, tt.args...)

			for _, want := range tt.wantContains {
				if !strings.Contains(out, want) {
					t.Errorf("plan output missing %q:\n%s", want, out)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(out, absent) {
					t.Errorf("plan output unexpectedly contains %q:\n%s", absent, out)
				}
			}
		})
	}
}

// TestProfilePlan_LayerOrderIsVisibleAndDecisive is the order evidence: the two
// layers set the same keys to different values, so the rendered plan must show
// the default file first, the profile file second, and the profile's values as
// the merged result. Applying the layers in the opposite order fails all three
// assertions.
func TestProfilePlan_LayerOrderIsVisibleAndDecisive(t *testing.T) {
	root := profileRepo(t, []string{planTestChart}, []overrideLayer{
		{profile: chartprofile.DefaultProfile, chart: planTestChart,
			content: "pkiMode: adcs\nnested:\n  who: default\nhosts:\n  - default-host\n"},
		{profile: planTestProfile, chart: planTestChart,
			content: "pkiMode: selfsigned\nnested:\n  who: profile\nhosts:\n  - profile-host\n"},
	})

	out := runProfilePlan(t, root, "", "--cluster", planTestCluster, "--profile", planTestProfile)

	defaultFile := "chart-overrides/dev/default/pki-stack-config-overrides.yaml"
	profileFile := "chart-overrides/dev/qa-example-1/pki-stack-config-overrides.yaml"

	defaultAt := strings.Index(out, "1. "+defaultFile+" [default]")
	profileAt := strings.Index(out, "2. "+profileFile+" [profile]")
	if defaultAt < 0 || profileAt < 0 {
		t.Fatalf("plan must list the default file as 1 and the profile file as 2:\n%s", out)
	}
	if defaultAt > profileAt {
		t.Errorf("default file listed after the profile file; -f order is reversed:\n%s", out)
	}

	// The merged values must come from the profile layer for every value kind.
	for _, want := range []string{"pkiMode: selfsigned", "who: profile", "- profile-host"} {
		if !strings.Contains(out, want) {
			t.Errorf("merged values missing %q; the default layer appears to win:\n%s", want, out)
		}
	}
	for _, absent := range []string{"pkiMode: adcs", "who: default", "- default-host"} {
		if strings.Contains(out, absent) {
			t.Errorf("merged values still contain %q; the profile layer did not override it:\n%s", absent, out)
		}
	}
}

// TestProfilePlan_WritesNothing is the read-only evidence: rendering a plan over
// a populated repo must leave every path, mode and byte of that repo unchanged.
func TestProfilePlan_WritesNothing(t *testing.T) {
	root := profileRepo(t, []string{planTestChart, "other-chart"}, []overrideLayer{
		{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"},
		{profile: planTestProfile, chart: planTestChart, content: "pkiMode: selfsigned\n"},
	})

	before := snapshotRepo(t, root)
	out := runProfilePlan(t, root, "", "--cluster", planTestCluster, "--profile", planTestProfile)
	after := snapshotRepo(t, root)

	if !strings.Contains(out, "Override profile:") {
		t.Fatalf("plan did not render the override section, so the snapshot proves nothing:\n%s", out)
	}
	if after != before {
		t.Errorf("--plan modified the repository:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// runProfilePlanErr executes `deploy <args...> --plan` as runProfilePlan does,
// but returns the command's error instead of failing on it.
func runProfilePlanErr(t *testing.T, root, activeCluster string, args ...string) error {
	t.Helper()

	stubPlanClusterLookup(t)

	t.Cleanup(stubGuard(&osGetwd, func() (string, error) { return root, nil }))
	t.Cleanup(stubGuard(&configActiveCluster, func() string { return activeCluster }))
	t.Cleanup(stubGuard(&ejectWriter, io.Discard))
	t.Cleanup(resetEjectFlags)

	cmd := newTestCmd()
	cmd.SetArgs(append(args, "--plan"))
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	return cmd.Execute()
}

// TestProfilePlan_ResolveErrorsSurface asserts a broken override tree is a hard
// error naming the path rather than a plan that quietly reports no overrides.
func TestProfilePlan_ResolveErrorsSurface(t *testing.T) {
	tests := []struct {
		name    string
		seed    func(t *testing.T, root string)
		wantSub string
	}{
		{
			name: "override path is a directory",
			seed: func(t *testing.T, root string) {
				dir := filepath.Join(root, chartprofile.RootDir, planTestCluster,
					chartprofile.DefaultProfile, chartprofile.FileName(planTestChart))
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
			},
			wantSub: "is not a regular file",
		},
		{
			name: "override file is not a YAML mapping",
			seed: func(t *testing.T, root string) {
				dir := filepath.Join(root, chartprofile.RootDir, planTestCluster, chartprofile.DefaultProfile)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				path := filepath.Join(dir, chartprofile.FileName(planTestChart))
				if err := os.WriteFile(path, []byte("- not\n- a mapping\n"), 0o600); err != nil {
					t.Fatalf("write: %v", err)
				}
			},
			wantSub: "must contain a YAML mapping",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := profileRepo(t, []string{planTestChart}, []overrideLayer{
				{profile: planTestProfile, chart: planTestChart, content: "pkiMode: selfsigned\n"},
			})
			tt.seed(t, root)

			err := runProfilePlanErr(t, root, planTestCluster,
				"--cluster", planTestCluster, "--profile", planTestProfile)
			if err == nil {
				t.Fatalf("deploy --plan error = nil, want error containing %q", tt.wantSub)
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("error = %q, want it to contain %q", err.Error(), tt.wantSub)
			}
		})
	}
}

// TestProfilePlan_GuardErrorsSurface is the evidence that the profile guard runs
// ahead of everything else a deploy would do. Each tree below previously
// produced a successful plan — and, for the partial miss, a successful deploy
// with one chart quietly left on its own values.
//
// The guard validates against the full chart set rather than the previewed
// scope, so `deploy chart <one>` still catches a file that belongs to a
// different chart's typo.
func TestProfilePlan_GuardErrorsSurface(t *testing.T) {
	tests := []struct {
		name   string
		charts []string
		layers []overrideLayer
		// emptyDirs are profile directories created with no files in them.
		emptyDirs []string
		args      []string
		wantSubs  []string
	}{
		{
			name:   "unknown profile enumerates the profiles that do exist",
			charts: []string{planTestChart},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"},
				{profile: "weekly", chart: planTestChart, content: "pkiMode: selfsigned\n"},
			},
			args: []string{"--cluster", planTestCluster, "--profile", "qa-exmaple-1"},
			wantSubs: []string{
				`profile "qa-exmaple-1" not found for cluster "dev"`,
				"expected: chart-overrides/dev/qa-exmaple-1/",
				"available: default, weekly",
			},
		},
		{
			name:   "a profile that contributes nothing is a typo, not an empty layer",
			charts: []string{planTestChart},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"},
			},
			emptyDirs: []string{"empty-profile"},
			args:      []string{"--cluster", planTestCluster, "--profile", "empty-profile"},
			wantSubs: []string{
				`profile "empty-profile" for cluster "dev" contains no override file for any known chart`,
			},
		},
		{
			name:   "a partial miss fails instead of deploying one chart on its own values",
			charts: []string{planTestChart, "other-chart"},
			layers: []overrideLayer{
				{profile: planTestProfile, chart: "other-chart", content: "replicas: 9\n"},
				{profile: planTestProfile, chart: "pki-stak-config", content: "pkiMode: selfsigned\n"},
			},
			args: []string{"--cluster", planTestCluster, "--profile", planTestProfile},
			wantSubs: []string{
				`override file "chart-overrides/dev/qa-example-1/pki-stak-config-overrides.yaml"`,
				`does not match any known chart (did you mean "pki-stack-config"?)`,
				"known charts: other-chart, pki-stack-config",
			},
		},
		{
			name:   "a partial miss in the default layer fails with no profile named",
			charts: []string{planTestChart},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"},
				{profile: chartprofile.DefaultProfile, chart: "pki-stak-config", content: "pkiMode: selfsigned\n"},
			},
			args: []string{"--cluster", planTestCluster},
			wantSubs: []string{
				`override file "chart-overrides/dev/default/pki-stak-config-overrides.yaml"`,
				`did you mean "pki-stack-config"?`,
			},
		},
		{
			name:   "a scoped chart plan still fails on another chart's typo",
			charts: []string{planTestChart, "other-chart"},
			layers: []overrideLayer{
				{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"},
				{profile: chartprofile.DefaultProfile, chart: "othr-chart", content: "replicas: 9\n"},
			},
			args: []string{"chart", planTestChart, "--cluster", planTestCluster},
			wantSubs: []string{
				`override file "chart-overrides/dev/default/othr-chart-overrides.yaml"`,
				`did you mean "other-chart"?`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := profileRepo(t, tt.charts, tt.layers)
			for _, dir := range tt.emptyDirs {
				mkdirOrFail(t, filepath.Join(root, chartprofile.RootDir, planTestCluster, dir))
			}

			err := runProfilePlanErr(t, root, "", tt.args...)
			if err == nil {
				t.Fatalf("deploy --plan error = nil, want error containing %q", tt.wantSubs[0])
			}
			for _, want := range tt.wantSubs {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error =\n%s\nwant it to contain %q", err.Error(), want)
				}
			}
		})
	}
}

// mkdirOrFail creates dir and every missing parent, failing the test on error.
func mkdirOrFail(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
}

func TestProfileAccessor(t *testing.T) {
	t.Cleanup(stubGuard(&profile, ""))

	cmd := newTestCmd()
	if got := Profile(); got != "" {
		t.Errorf("Profile() = %q on a fresh command, want empty", got)
	}

	cmd.SetArgs([]string{"--profile", planTestProfile, "--plan"})
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	t.Cleanup(stubGuard(&osGetwd, func() (string, error) { return t.TempDir(), nil }))
	t.Cleanup(stubGuard(&configActiveCluster, func() string { return "" }))
	t.Cleanup(stubGuard(&ejectWriter, io.Discard))
	t.Cleanup(resetEjectFlags)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got := Profile(); got != planTestProfile {
		t.Errorf("Profile() = %q, want %q", got, planTestProfile)
	}
}

func TestChartNames(t *testing.T) {
	tests := []struct {
		name   string
		charts []string
		want   []string
	}{
		{name: "no charts directory", charts: nil, want: nil},
		{name: "sorted chart directories", charts: []string{"b-chart", "a-chart"}, want: []string{"a-chart", "b-chart"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := profileRepo(t, tt.charts, nil)
			got := chartNames(root)
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("chartNames() = %v, want %v", got, tt.want)
			}
		})
	}
}

// snapshotRepo renders a deterministic, content-addressed description of every
// entry beneath root: relative path, mode and, for regular files, a digest of
// the contents. Comparing two snapshots proves an operation wrote nothing.
func snapshotRepo(t *testing.T, root string) string {
	t.Helper()

	var b strings.Builder
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return infoErr
		}
		_, _ = fmt.Fprintf(&b, "%s mode=%s", filepath.ToSlash(rel), info.Mode())
		if info.Mode().IsRegular() {
			data, readErr := os.ReadFile(path) //nolint:gosec // test-owned temp tree
			if readErr != nil {
				return readErr
			}
			sum := sha256.Sum256(data)
			_, _ = fmt.Fprintf(&b, " size=%d sha256=%s", info.Size(), hex.EncodeToString(sum[:]))
		}
		_, _ = fmt.Fprintln(&b)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return b.String()
}
