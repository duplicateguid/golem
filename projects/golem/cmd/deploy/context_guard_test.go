package deploy

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

const guardCluster = "staging"

func stubAlignment(t *testing.T, a config.Alignment, err error) {
	t.Helper()
	t.Cleanup(stubGuard(&checkAlignmentFn, func(string) (config.Alignment, error) { return a, err }))
	t.Cleanup(stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{KubeContext: "ctx"}, nil
	}))
}

func driftedAlignment() config.Alignment {
	return config.Alignment{
		Cluster: guardCluster, ExpectedContext: "staging-ctx", CurrentContext: "other-ctx",
		State: config.AlignmentDrifted, Remedy: "run 'gol cluster switch staging'",
	}
}

func TestEnforceContextAlignment(t *testing.T) {
	tests := []struct {
		name      string
		align     config.Alignment
		checkErr  error
		allow     bool
		preview   bool
		wantErr   []string
		wantWarn  []string
		wantQuiet bool
	}{
		{name: "aligned is silent", align: config.Alignment{State: config.AlignmentAligned}, wantQuiet: true},
		{name: "not applicable is silent", align: config.Alignment{State: config.AlignmentNotApplicable}, wantQuiet: true},
		{name: "drifted refuses naming both contexts and remedy", align: driftedAlignment(),
			wantErr: []string{"staging-ctx", "other-ctx", "gol cluster switch staging", "--allow-context-mismatch"}},
		{name: "drifted with allow flag warns", align: driftedAlignment(), allow: true,
			wantWarn: []string{"staging-ctx", "other-ctx", "gol cluster switch staging"}},
		{name: "drifted plan warns and never refuses", align: driftedAlignment(), preview: true,
			wantWarn: []string{"staging-ctx", "other-ctx"}},
		{name: "unknown warns only", align: config.Alignment{Cluster: guardCluster, ExpectedContext: "staging-ctx", State: config.AlignmentUnknown},
			wantWarn: []string{"could not determine", "staging-ctx"}},
		{name: "unknown plan warns only", align: config.Alignment{Cluster: guardCluster, State: config.AlignmentUnknown}, preview: true,
			wantWarn: []string{"could not determine"}},
		{name: "check error warns only", checkErr: errors.New("boom"), wantWarn: []string{"could not verify", "boom"}},
		{name: "unrecognised state is silent", align: config.Alignment{State: config.AlignmentState(99)}, wantQuiet: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubAlignment(t, tc.align, tc.checkErr)
			t.Cleanup(stubGuard(&allowContextMismatch, tc.allow))

			var buf bytes.Buffer
			err := enforceContextAlignment(&buf, guardCluster, tc.preview)

			if len(tc.wantErr) > 0 {
				if err == nil {
					t.Fatal("expected refusal, got nil")
				}
				for _, s := range tc.wantErr {
					if !strings.Contains(err.Error(), s) {
						t.Errorf("error %q missing %q", err, s)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			for _, s := range tc.wantWarn {
				if !strings.Contains(buf.String(), s) {
					t.Errorf("warning %q missing %q", buf.String(), s)
				}
			}
			if tc.wantQuiet && buf.Len() != 0 {
				t.Errorf("expected no output, got %q", buf.String())
			}
		})
	}
}

// guardSubcommands lists every `gol deploy` form with arguments that satisfy
// its own arg validation. The guard lives in the root's PersistentPreRunE, so
// each form must be driven through the real command tree to prove it inherits.
//
// previewFlags are the preview flags the form accepts: s3-assets has none.
var guardSubcommands = []struct {
	name         string
	args         []string
	previewFlags []string
}{
	{"root", nil, []string{"--plan", "--dry-run"}},
	{"images", []string{"images"}, []string{"--plan", "--dry-run"}},
	{"charts", []string{"charts"}, []string{"--plan", "--dry-run"}},
	{"chart", []string{"chart", "my-chart"}, []string{"--plan", "--dry-run"}},
	{"s3-assets", []string{"s3-assets"}, nil},
}

// neutralise replaces every RunE in the tree so only the pre-run guard is
// exercised, and reports whether any action ran.
func neutralise(cmd *cobra.Command, ran *bool) {
	cmd.Run = nil
	cmd.RunE = func(*cobra.Command, []string) error { *ran = true; return nil }
	for _, sub := range cmd.Commands() {
		neutralise(sub, ran)
	}
}

func TestDeployGuard_AllSubcommands(t *testing.T) {
	tests := []struct {
		name     string
		align    config.Alignment
		extra    []string
		wantErr  bool
		wantWarn bool
	}{
		{name: "aligned", align: config.Alignment{State: config.AlignmentAligned}},
		{name: "not applicable", align: config.Alignment{State: config.AlignmentNotApplicable}},
		{name: "drifted refuses", align: driftedAlignment(), wantErr: true},
		{name: "drifted allowed", align: driftedAlignment(), extra: []string{"--allow-context-mismatch"}, wantWarn: true},
		{name: "unknown warns", align: config.Alignment{Cluster: guardCluster, State: config.AlignmentUnknown}, wantWarn: true},
	}
	for _, sub := range guardSubcommands {
		for _, tc := range tests {
			t.Run(sub.name+"/"+tc.name, func(t *testing.T) {
				stubAlignment(t, tc.align, nil)
				t.Cleanup(resetEjectFlags)

				root := newTestCmd()
				ran := false
				neutralise(root, &ran)
				var stderr bytes.Buffer
				root.SetErr(&stderr)
				root.SetOut(&bytes.Buffer{})
				root.SilenceUsage = true
				root.SilenceErrors = true
				args := append(append([]string{}, sub.args...), "--cluster", guardCluster)
				root.SetArgs(append(args, tc.extra...))

				err := root.Execute()

				if tc.wantErr {
					if err == nil || !strings.Contains(err.Error(), "refusing to deploy") {
						t.Fatalf("expected refusal, got %v", err)
					}
					if ran {
						t.Error("action ran despite refusal")
					}
					return
				}
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got := strings.Contains(stderr.String(), "Warning:"); got != tc.wantWarn {
					t.Errorf("warning present = %v, want %v; stderr: %q", got, tc.wantWarn, stderr.String())
				}
			})
		}
	}
}

func TestDeployGuard_PreviewNeverRefuses(t *testing.T) {
	for _, sub := range guardSubcommands {
		for _, flag := range sub.previewFlags {
			t.Run(sub.name+"/"+flag, func(t *testing.T) {
				stubAlignment(t, driftedAlignment(), nil)
				t.Cleanup(resetEjectFlags)

				root := newTestCmd()
				neutralise(root, new(bool))
				var stderr bytes.Buffer
				root.SetErr(&stderr)
				root.SetOut(&bytes.Buffer{})
				root.SilenceUsage = true
				root.SilenceErrors = true
				root.SetArgs(append(append([]string{}, sub.args...), "--cluster", guardCluster, flag))

				if err := root.Execute(); err != nil {
					t.Fatalf("preview must never refuse, got: %v", err)
				}
				if !strings.Contains(stderr.String(), "Warning:") {
					t.Errorf("expected drift warning, stderr: %q", stderr.String())
				}
			})
		}
	}
}

func TestDeployCmd_AllowContextMismatchIsPersistent(t *testing.T) {
	root := newTestCmd()
	if root.PersistentFlags().Lookup(flagAllowContextMismatch) == nil {
		t.Fatalf("--%s must be a persistent flag so every deploy form accepts it", flagAllowContextMismatch)
	}
}
