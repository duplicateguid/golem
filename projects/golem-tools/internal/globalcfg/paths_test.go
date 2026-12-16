package globalcfg

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestResolvePaths(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	xdg := filepath.Join(root, "xdg")
	defCfg := filepath.Join(home, ".config", "aquaproj-aqua")
	envCfg := filepath.Join(root, "custom", "global.yaml")
	envPol := filepath.Join(root, "pol", "policy.yaml")
	tests := []struct {
		name    string
		env     map[string]string
		home    string
		want    Paths
		wantErr error
	}{
		{"default under HOME", nil, home, Paths{
			GlobalConfig: filepath.Join(defCfg, "aqua.yaml"),
			Policy:       filepath.Join(defCfg, "aqua-policy.yaml"),
			Registry:     filepath.Join(defCfg, "golem-registry.yaml"),
		}, nil},
		{"XDG_CONFIG_HOME wins over HOME", map[string]string{EnvXDGConfigHome: xdg}, home, Paths{
			GlobalConfig: filepath.Join(xdg, "aquaproj-aqua", "aqua.yaml"),
			Policy:       filepath.Join(xdg, "aquaproj-aqua", "aqua-policy.yaml"),
			Registry:     filepath.Join(xdg, "aquaproj-aqua", "golem-registry.yaml"),
		}, nil},
		{"blank XDG falls back to HOME", map[string]string{EnvXDGConfigHome: "  "}, home, Paths{
			GlobalConfig: filepath.Join(defCfg, "aqua.yaml"),
			Policy:       filepath.Join(defCfg, "aqua-policy.yaml"),
			Registry:     filepath.Join(defCfg, "golem-registry.yaml"),
		}, nil},
		{"first non-empty AQUA_GLOBAL_CONFIG entry", map[string]string{
			EnvGlobalConfig:  string(filepath.ListSeparator) + " " + string(filepath.ListSeparator) + envCfg + string(filepath.ListSeparator) + filepath.Join(root, "second.yaml"),
			EnvXDGConfigHome: xdg,
		}, "", Paths{
			GlobalConfig:  envCfg,
			Policy:        filepath.Join(root, "custom", "aqua-policy.yaml"),
			Registry:      filepath.Join(root, "custom", "golem-registry.yaml"),
			GlobalFromEnv: true,
		}, nil},
		{"AQUA_POLICY_CONFIG first entry", map[string]string{
			EnvGlobalConfig: envCfg,
			EnvPolicyConfig: envPol + string(filepath.ListSeparator) + filepath.Join(root, "other.yaml"),
		}, home, Paths{
			GlobalConfig:  envCfg,
			Policy:        envPol,
			Registry:      filepath.Join(root, "custom", "golem-registry.yaml"),
			GlobalFromEnv: true,
			PolicyFromEnv: true,
		}, nil},
		{"no home anywhere", nil, "", Paths{}, ErrNoHome},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolvePaths(func(k string) string { return tc.env[k] }, tc.home)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}
