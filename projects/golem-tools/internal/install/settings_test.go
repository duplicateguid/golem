package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/globalcfg"
)

type settingsCase struct {
	name     string
	settings string // "" = no settings file
	xdg      bool   // put the file under XDG_CONFIG_HOME instead of HOME
	shell    string // $SHELL
	paths    globalcfg.Paths
	want     []string
}

func TestSettingsNotes(t *testing.T) {
	cases := []settingsCase{
		{name: "no settings file", paths: globalcfg.Paths{GlobalConfig: "/c/aqua.yaml", Policy: "/c/p.yaml"}},
		{name: "settings name other files", settings: "global_config: /mine/aqua.yaml\npolicy:\n  config: /mine/policy.yaml\n",
			paths: globalcfg.Paths{GlobalConfig: "/c/aqua.yaml", Policy: "/c/p.yaml"},
			want:  []string{"sets global_config to /mine/aqua.yaml", "export AQUA_POLICY_CONFIG=/mine/policy.yaml"}},
		{name: "settings under XDG_CONFIG_HOME", settings: "global_config: /mine/aqua.yaml\n", xdg: true,
			paths: globalcfg.Paths{GlobalConfig: "/c/aqua.yaml", Policy: "/c/p.yaml"}, want: []string{"export AQUA_GLOBAL_CONFIG=/mine/aqua.yaml"}},
		{name: "settings agree with the resolved files", settings: "global_config: /c/aqua.yaml\npolicy:\n  config: /c/p.yaml\n",
			paths: globalcfg.Paths{GlobalConfig: "/c/aqua.yaml", Policy: "/c/p.yaml"}},
		{name: "the environment overrides the settings file", settings: "global_config: /mine/aqua.yaml\n",
			paths: globalcfg.Paths{GlobalConfig: "/c/aqua.yaml", GlobalFromEnv: true}},
		{name: "a path with spaces and quotes is quoted for POSIX shells", shell: "/bin/bash",
			settings: "global_config: \"/home/me/My Config/it's aqua.yaml\"\n",
			paths:    globalcfg.Paths{GlobalConfig: "/c/aqua.yaml", PolicyFromEnv: true},
			want:     []string{`run export AQUA_GLOBAL_CONFIG='/home/me/My Config/it'\''s aqua.yaml' and re-run`}},
		{name: "a path with spaces and quotes is quoted for fish", shell: "/usr/bin/fish",
			settings: "policy:\n  config: \"/home/me/My Config/it's policy.yaml\"\n",
			paths:    globalcfg.Paths{GlobalConfig: "/c/aqua.yaml", Policy: "/c/p.yaml"},
			want:     []string{`run set -gx AQUA_POLICY_CONFIG '/home/me/My Config/it\'s policy.yaml' and re-run`}},
		{name: "malformed settings are aqua's to report", settings: "global_config: [\n", paths: globalcfg.Paths{GlobalConfig: "/c/aqua.yaml"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runSettingsCase(t, tc) })
	}
	if got := settingsNotes(func(string) string { return "" }, "", "", globalcfg.Paths{}); got != nil {
		t.Errorf("no home and no XDG_CONFIG_HOME = %q", got)
	}
}

func runSettingsCase(t *testing.T, tc settingsCase) {
	t.Helper()
	home, xdg := t.TempDir(), t.TempDir()
	vars := map[string]string{}
	base := filepath.Join(home, ".config")
	if tc.xdg {
		vars[globalcfg.EnvXDGConfigHome], base = xdg, xdg
	}
	if tc.settings != "" {
		file := filepath.Join(base, "aquaproj-aqua", "config.yaml")
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(tc.settings), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := settingsNotes(func(k string) string { return vars[k] }, home, tc.shell, tc.paths)
	if len(got) != len(tc.want) {
		t.Fatalf("notes = %q, want %d containing %q", got, len(tc.want), tc.want)
	}
	for i, w := range tc.want {
		if !strings.Contains(got[i], w) {
			t.Errorf("note %d = %q, want containing %q", i, got[i], w)
		}
	}
}
