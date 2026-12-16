package install

import (
	"slices"
	"testing"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/globalcfg"
)

func TestPlanShellSetup(t *testing.T) {
	const (
		bin = "/h/.local/share/aquaproj-aqua/bin"
		cfg = "/h/.config/aquaproj-aqua/aqua.yaml"
		pol = "/h/.config/aquaproj-aqua/aqua-policy.yaml"
	)
	resolved := globalcfg.Paths{GlobalConfig: cfg, Policy: pol}
	fromEnv := globalcfg.Paths{GlobalConfig: cfg, Policy: pol, GlobalFromEnv: true, PolicyFromEnv: true}
	cases := []struct {
		name      string
		shell     string
		path      string
		paths     globalcfg.Paths
		conflict  ShellInput
		wantFile  string
		wantLines []string
	}{
		{name: "bash, nothing set", shell: "/bin/bash", path: "/usr/bin", paths: resolved, wantFile: "/h/.bashrc", wantLines: []string{
			"export PATH=" + bin + `:"$PATH"`, "export AQUA_GLOBAL_CONFIG=" + cfg, "export AQUA_POLICY_CONFIG=" + pol}},
		{name: "zsh, only the policy missing", shell: "/usr/bin/zsh", path: "/usr/bin:" + bin + "/",
			paths: globalcfg.Paths{GlobalConfig: cfg, Policy: pol, GlobalFromEnv: true}, wantFile: "/h/.zshrc",
			wantLines: []string{"export AQUA_POLICY_CONFIG=" + pol}},
		{name: "fish syntax", shell: "/usr/bin/fish", path: "/usr/bin", paths: resolved, wantFile: "/h/.config/fish/config.fish", wantLines: []string{
			"set -gx PATH " + bin + " $PATH", "set -gx AQUA_GLOBAL_CONFIG " + cfg, "set -gx AQUA_POLICY_CONFIG " + pol}},
		{name: "unknown shell gets POSIX lines and no file", shell: "/bin/tcsh", path: bin, paths: globalcfg.Paths{GlobalConfig: cfg, PolicyFromEnv: true},
			wantLines: []string{"export AQUA_GLOBAL_CONFIG=" + cfg}},
		{name: "settings-file conflicts drop their exports", shell: "/bin/bash", path: bin, paths: resolved, wantFile: "/h/.bashrc",
			conflict: ShellInput{GlobalConflict: true, PolicyConflict: true}},
		{name: "only the global config conflicts", shell: "/bin/bash", path: bin, paths: resolved, wantFile: "/h/.bashrc",
			conflict: ShellInput{GlobalConflict: true}, wantLines: []string{"export AQUA_POLICY_CONFIG=" + pol}},
		{name: "everything already set", shell: "/bin/bash", path: bin, paths: fromEnv, wantFile: "/h/.bashrc"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.conflict
			in.Home, in.Shell, in.PathEnv, in.BinDir, in.Paths = "/h", tc.shell, tc.path, bin, tc.paths
			got := PlanShellSetup(in)
			if got.File != tc.wantFile || !slices.Equal(got.Lines, tc.wantLines) {
				t.Errorf("setup = %+v, want file %q lines %q", got, tc.wantFile, tc.wantLines)
			}
			if got.Needed() != (len(tc.wantLines) > 0) {
				t.Errorf("Needed = %v", got.Needed())
			}
		})
	}
}
