package deploy

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/chartprofile"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

// writeMultiClusterProfileTree builds a chart-overrides tree with two clusters,
// one cluster per variant.
func writeMultiClusterProfileTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := []string{
		"dev/default/pki-stack-crds-overrides.yaml",
		"dev/default/pki-stack-operator-overrides.yaml",
		"dev/default/pki-stack-config-overrides.yaml",
		"dev/weekly/pki-stack-crds-overrides.yaml",
		"dev/weekly/pki-stack-operator-overrides.yaml",
		"dev/selfsigned/pki-stack-config-overrides.yaml",
		"hub/default/pki-stack-config-overrides.yaml",
		"hub/adcs/pki-stack-config-overrides.yaml",
	}
	for _, f := range files {
		path := filepath.Join(root, chartprofile.RootDir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("a: 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// runProfilesList executes `deploy profiles list <args>` through a fresh
// command tree, with only the named clusters defined in config.
func runProfilesList(t *testing.T, repoRoot, active string, defined []string, args ...string) (string, error) {
	t.Helper()
	root := newTestCmd()
	t.Cleanup(stubGuard(&osGetwd, func() (string, error) { return repoRoot, nil }))
	t.Cleanup(stubGuard(&configActiveCluster, func() string { return active }))
	t.Cleanup(stubGuard(&configGetCluster, func(name string) (*config.ClusterConfig, error) {
		for _, d := range defined {
			if d == name {
				return &config.ClusterConfig{KubeContext: name + "-ctx"}, nil
			}
		}
		return nil, fmt.Errorf("cluster %q is not defined in config", name)
	}))

	out := &bytes.Buffer{}
	root.SetOut(out)
	root.SetArgs(append([]string{"profiles", "list"}, args...))
	root.SilenceUsage = true
	root.SilenceErrors = true
	err := root.Execute()
	return out.String(), err
}

func TestProfilesList(t *testing.T) {
	repoRoot := writeMultiClusterProfileTree(t)
	clusters := []string{"dev", "hub", "staging"}

	tests := []struct {
		name       string
		active     string
		args       []string
		wantLines  []string
		wantAbsent []string
		wantErr    string
	}{
		{
			name:   "active cluster with no args",
			active: "dev",
			wantLines: []string{
				`Override profiles for cluster "dev" (chart-overrides/dev/)`,
				"default      3 charts   (pki-stack-config, pki-stack-crds, pki-stack-operator) [always applied]",
				"selfsigned   1 chart    (pki-stack-config)",
				"weekly       2 charts   (pki-stack-crds, pki-stack-operator)",
			},
			wantAbsent: []string{"adcs"},
		},
		{
			name:   "named cluster overrides the active one",
			active: "dev",
			args:   []string{"--cluster", "hub"},
			wantLines: []string{
				`Override profiles for cluster "hub"`,
				"default   1 chart   (pki-stack-config) [always applied]",
				"adcs      1 chart   (pki-stack-config)",
			},
			wantAbsent: []string{"weekly", "selfsigned"},
		},
		{
			name:      "defined cluster with no tree",
			args:      []string{"--cluster", "staging"},
			wantLines: []string{`No override profiles for cluster "staging"`},
		},
		{
			name:    "unknown cluster is a configuration error",
			args:    []string{"--cluster", "nope"},
			wantErr: "cluster configuration error",
		},
		{
			name:    "no cluster at all",
			wantErr: "no cluster specified",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := runProfilesList(t, repoRoot, tt.active, clusters, tt.args...)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected an error containing %q, got output:\n%s", tt.wantErr, out)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			for _, want := range tt.wantLines {
				if !strings.Contains(out, want) {
					t.Errorf("output missing %q:\n%s", want, out)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(out, absent) {
					t.Errorf("output should not mention %q:\n%s", absent, out)
				}
			}
		})
	}
}

func TestListProfiles_DefaultListedFirst(t *testing.T) {
	repoRoot := writeMultiClusterProfileTree(t)
	var out bytes.Buffer
	if err := listProfiles(&out, repoRoot, "dev"); err != nil {
		t.Fatalf("listProfiles() error = %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) < 3 || !strings.HasPrefix(strings.TrimSpace(lines[2]), "default ") {
		t.Errorf("default should be the first profile listed:\n%s", out.String())
	}
}

func TestListProfiles_ResolverError(t *testing.T) {
	boom := errors.New("boom")
	t.Cleanup(stubGuard(&profilesListFn, func(string, string) ([]chartprofile.Profile, error) { return nil, boom }))
	if err := listProfiles(&bytes.Buffer{}, t.TempDir(), "dev"); !errors.Is(err, boom) {
		t.Errorf("listProfiles() error = %v, want %v", err, boom)
	}
}

func TestProfileDetail(t *testing.T) {
	tests := []struct {
		name    string
		profile chartprofile.Profile
		want    string
	}{
		{name: "default with charts", profile: chartprofile.Profile{Name: "default", Charts: []string{"a", "b"}}, want: "(a, b) [always applied]"},
		{name: "default without charts", profile: chartprofile.Profile{Name: "default"}, want: "[always applied]"},
		{name: "named with charts", profile: chartprofile.Profile{Name: "qa", Charts: []string{"a"}}, want: "(a)"},
		{name: "named empty", profile: chartprofile.Profile{Name: "qa"}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := profileDetail(tt.profile); got != tt.want {
				t.Errorf("profileDetail() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestChartCount(t *testing.T) {
	for n, want := range map[int]string{0: "0 charts", 1: "1 chart", 6: "6 charts"} {
		if got := chartCount(n); got != want {
			t.Errorf("chartCount(%d) = %q, want %q", n, got, want)
		}
	}
}
