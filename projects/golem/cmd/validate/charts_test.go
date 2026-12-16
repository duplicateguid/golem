package validate

import (
	"errors"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

func TestChartsCmd_Fields(t *testing.T) {
	cmd := newTestCmd()
	sub := mustFindSubcommand(t, cmd, "charts")

	tests := []struct {
		name string
		ok   bool
		msg  string
	}{
		{"use", sub.Use == "charts", "Use != charts"},
		{"short set", sub.Short != "", "Short is empty"},
		{"long set", sub.Long != "", "Long is empty"},
		{"runE set", sub.RunE != nil, "RunE is nil"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !tt.ok {
				t.Error(tt.msg)
			}
		})
	}
}

func TestChartsCmd_HelmImageFlag(t *testing.T) {
	cmd := newTestCmd()
	sub := mustFindSubcommand(t, cmd, "charts")
	flag := sub.Flags().Lookup("helm-image")

	tests := []struct {
		name string
		ok   bool
		msg  string
	}{
		{"exists", flag != nil, "--helm-image flag not found"},
		{"default", flag != nil && flag.DefValue == builder.DefaultHelmBuildImage,
			"--helm-image default != " + builder.DefaultHelmBuildImage},
		{"type", flag != nil && flag.Value.Type() == "string",
			"--helm-image type != string"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !tt.ok {
				t.Fatal(tt.msg)
			}
		})
	}
}

func TestChartsCmd_SkipFlag(t *testing.T) {
	cmd := newTestCmd()
	sub := mustFindSubcommand(t, cmd, "charts")
	flag := sub.Flags().Lookup("skip")

	tests := []struct {
		name string
		ok   bool
		msg  string
	}{
		{"exists", flag != nil, "--skip flag not found"},
		{"default false", flag != nil && flag.DefValue == "false", "--skip default != false"},
		{"type bool", flag != nil && flag.Value.Type() == "bool", "--skip type != bool"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !tt.ok {
				t.Fatal(tt.msg)
			}
		})
	}
}

func TestChartsCmd_PullPolicyFlag(t *testing.T) {
	cmd := newTestCmd()
	sub := mustFindSubcommand(t, cmd, "charts")
	flag := sub.Flags().Lookup("pull-policy")

	tests := []struct {
		name string
		ok   bool
		msg  string
	}{
		{"exists", flag != nil, "--pull-policy flag not found"},
		{"default always", flag != nil && flag.DefValue == builder.DefaultPullPolicy,
			"--pull-policy default != " + builder.DefaultPullPolicy},
		{"type string", flag != nil && flag.Value.Type() == "string",
			"--pull-policy type != string"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !tt.ok {
				t.Fatal(tt.msg)
			}
		})
	}
}

func TestChartsCmd_RunE(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		resolveFn func(string) (*version.VersionResult, error)
		chartsErr error
		wantErr   bool
		wantCall  bool
	}{
		{
			name: "success",
			args: []string{"charts"},
			resolveFn: func(string) (*version.VersionResult, error) {
				return &version.VersionResult{VersionTag: "1.0.0"}, nil
			},
			wantErr:  false,
			wantCall: true,
		},
		{
			name: "validation error",
			args: []string{"charts"},
			resolveFn: func(string) (*version.VersionResult, error) {
				return &version.VersionResult{VersionTag: "1.0.0"}, nil
			},
			chartsErr: errors.New("lint failed"),
			wantErr:   true,
			wantCall:  true,
		},
		{
			name: "skip flag set",
			args: []string{"charts", "--skip"},
			resolveFn: func(string) (*version.VersionResult, error) {
				return &version.VersionResult{VersionTag: "1.0.0"}, nil
			},
			wantErr:  false,
			wantCall: false,
		},
		{
			name: "resolver error",
			args: []string{"charts"},
			resolveFn: func(string) (*version.VersionResult, error) {
				return nil, errors.New("version lookup failed")
			},
			wantErr:  true,
			wantCall: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var called bool
			mockValidateCharts(t, func(string, string, string, string) error {
				called = true
				return tt.chartsErr
			})
			cmd := NewValidateCmd(Deps{ResolveVersion: tt.resolveFn})
			silenceCmd(cmd)
			cmd.SetArgs(tt.args)
			err := cmd.Execute()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Execute() error = %v, wantErr %v", err, tt.wantErr)
			}
			if called != tt.wantCall {
				t.Errorf("validateChartsFn called = %v, want %v", called, tt.wantCall)
			}
		})
	}
}
