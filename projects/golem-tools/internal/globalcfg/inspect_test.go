package globalcfg

import (
	"path/filepath"
	"testing"
)

func TestInspect(t *testing.T) {
	const cfgBody = "registries:\n  - type: standard\n    ref: v4.1.0\npackages:\n  - name: cli/cli@v2.65.0\n  - name: jqlang/jq\n    version: jq-1.7.1\n  - name: bad\n"
	cases := []struct {
		name         string
		config       string // "" = no file
		registry     bool
		policy       bool
		wantExists   bool
		wantErr      bool
		wantPackages []string
		wantVersions map[string]string
	}{
		{name: "nothing on disk"},
		{name: "config with versions in both forms", config: cfgBody, registry: true, policy: true, wantExists: true,
			wantPackages: []string{"cli/cli", "jqlang/jq", "bad"},
			wantVersions: map[string]string{"cli/cli": "v2.65.0", "jqlang/jq": "jq-1.7.1", "bad": ""}},
		{name: "config without packages", config: "registries: []\n", wantExists: true},
		{name: "packages is not a list", config: "packages: 3\n", wantExists: true, wantErr: true},
		{name: "unparseable config", config: "packages: [\n", wantExists: true, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			paths := Paths{GlobalConfig: filepath.Join(dir, "aqua.yaml"), Registry: filepath.Join(dir, "reg.yaml"), Policy: filepath.Join(dir, "pol.yaml")}
			if tc.config != "" {
				writeFile(t, paths.GlobalConfig, tc.config, 0o644)
			}
			if tc.registry {
				writeFile(t, paths.Registry, "packages: []\n", 0o644)
			}
			if tc.policy {
				writeFile(t, paths.Policy, "packages: []\n", 0o644)
			}
			got := Inspect(paths)
			if got.ConfigExists != tc.wantExists || (got.ConfigErr != nil) != tc.wantErr {
				t.Errorf("exists = %v err = %v, want %v / error %v", got.ConfigExists, got.ConfigErr, tc.wantExists, tc.wantErr)
			}
			if got.RegistryExists != tc.registry || got.PolicyExists != tc.policy {
				t.Errorf("registry = %v policy = %v", got.RegistryExists, got.PolicyExists)
			}
			if len(got.Packages) != len(tc.wantPackages) {
				t.Errorf("packages = %v, want %v", got.Packages, tc.wantPackages)
			}
			for _, p := range tc.wantPackages {
				if !got.Packages[p] {
					t.Errorf("packages lack %q: %v", p, got.Packages)
				}
			}
			for p, v := range tc.wantVersions {
				if got.Versions[p] != v {
					t.Errorf("version of %s = %q, want %q", p, got.Versions[p], v)
				}
			}
		})
	}
}
