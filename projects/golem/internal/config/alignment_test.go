package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func setClustersForAlignment(t *testing.T, clusters map[string]interface{}) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set(keyClusters, clusters)
}

func stubCurrentContext(t *testing.T, ctx string, err error) {
	t.Helper()
	orig := currentKubeContextFn
	t.Cleanup(func() { currentKubeContextFn = orig })
	currentKubeContextFn = func() (string, error) { return ctx, err }
}

func TestCheckKubeContextAlignment(t *testing.T) {
	clusters := map[string]interface{}{
		"dev":       map[string]interface{}{"kube-context": "dev-admin@kubernetes"},
		"nocontext": map[string]interface{}{"legacy-type-cluster": true},
		"bad":       "not-a-map",
	}
	tests := []struct {
		name        string
		cluster     string
		current     string
		kubectlErr  error
		wantState   AlignmentState
		wantRemedy  []string
		wantCurrent string
		wantErr     bool
	}{
		{name: "aligned", cluster: "dev", current: "dev-admin@kubernetes", wantState: AlignmentAligned, wantCurrent: "dev-admin@kubernetes"},
		{name: "drifted", cluster: "dev", current: "other", wantState: AlignmentDrifted, wantCurrent: "other",
			wantRemedy: []string{"gol cluster switch dev", "kubectl config use-context dev-admin@kubernetes"}},
		{name: "kubectl error is unknown", cluster: "dev", kubectlErr: errors.New("not found"), wantState: AlignmentUnknown},
		{name: "empty current-context is unknown", cluster: "dev", current: "", wantState: AlignmentUnknown},
		{name: "no kube-context is not applicable", cluster: "nocontext", current: "x", wantState: AlignmentNotApplicable},
		{name: "unparseable cluster errors", cluster: "bad", wantErr: true},
		{name: "undefined cluster errors", cluster: "nope", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setClustersForAlignment(t, clusters)
			stubCurrentContext(t, tc.current, tc.kubectlErr)

			got, err := CheckKubeContextAlignment(tc.cluster)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.State != tc.wantState {
				t.Errorf("State = %v, want %v", got.State, tc.wantState)
			}
			if got.CurrentContext != tc.wantCurrent {
				t.Errorf("CurrentContext = %q, want %q", got.CurrentContext, tc.wantCurrent)
			}
			if got.Cluster != tc.cluster {
				t.Errorf("Cluster = %q, want %q", got.Cluster, tc.cluster)
			}
			for _, s := range tc.wantRemedy {
				if !strings.Contains(got.Remedy, s) {
					t.Errorf("Remedy %q missing %q", got.Remedy, s)
				}
			}
			if len(tc.wantRemedy) == 0 && got.Remedy != "" {
				t.Errorf("Remedy = %q, want empty", got.Remedy)
			}
		})
	}
}

func TestAlignmentStateString(t *testing.T) {
	tests := map[AlignmentState]string{
		AlignmentAligned:       "aligned",
		AlignmentDrifted:       "drifted",
		AlignmentUnknown:       "unknown",
		AlignmentNotApplicable: "not-applicable",
		AlignmentState(99):     "unknown",
	}
	for s, want := range tests {
		if got := s.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", int(s), got, want)
		}
	}
}

func TestCurrentKubeContext(t *testing.T) {
	tests := []struct {
		name    string
		script  string
		want    string
		wantErr bool
	}{
		{name: "prints context", script: "#!/bin/sh\necho ' my-ctx '\n", want: "my-ctx"},
		{name: "kubectl fails", script: "#!/bin/sh\necho 'error: current-context is not set' >&2\nexit 1\n", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fakeKubectl(t, tc.script)
			got, err := currentKubeContext()
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCurrentKubeContextMissingKubectl(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := currentKubeContext(); err == nil {
		t.Fatal("expected error when kubectl is not on PATH")
	}
}

func TestDriftRemedyQuoting(t *testing.T) {
	tests := []struct {
		name, cluster, kubeContext, want string
	}{
		{"plain", "dev", "dev-admin@kubernetes", "run: gol cluster switch dev (or: kubectl config use-context dev-admin@kubernetes)"},
		{"space", "my cluster", "ctx", "run: gol cluster switch 'my cluster' (or: kubectl config use-context ctx)"},
		{"semicolon", "a;rm -rf x", "c;d", "run: gol cluster switch 'a;rm -rf x' (or: kubectl config use-context 'c;d')"},
		{"command substitution", "$(id)", "`id`", "run: gol cluster switch '$(id)' (or: kubectl config use-context '`id`')"},
		{"leading dash", "-n", "--flag", "run: gol cluster switch -- -n (or: kubectl config use-context -- --flag)"},
		{"leading dash needing quotes", "-a b", "ok", "run: gol cluster switch -- '-a b' (or: kubectl config use-context ok)"},
		{"embedded quote", "it's", "x'y", `run: gol cluster switch 'it'\''s' (or: kubectl config use-context 'x'\''y')`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := driftRemedy(tc.cluster, tc.kubeContext); got != tc.want {
				t.Errorf("driftRemedy() = %q, want %q", got, tc.want)
			}
		})
	}
}

// fakeKubectl writes an executable named kubectl into a fresh directory and
// points PATH at it. The alignment check resolves kubectl by name through
// exec.Command, so replacing PATH is the seam available.
func fakeKubectl(t *testing.T, script string) string {
	t.Helper()

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kubectl"), []byte(script), 0o755); err != nil {
		t.Fatalf("writing fake kubectl: %v", err)
	}
	t.Setenv("PATH", dir)
	return dir
}
