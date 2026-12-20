//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSyncGol is fakeGol that fails `gol plugin sync` when FAKE_SYNC_FAIL is
// set.
const fakeSyncGol = `#!/bin/sh
printf 'gol %s\n' "$*" >> "$FAKE_LOG"
if [ "$1 $2" = "plugin sync" ] && [ -n "$FAKE_SYNC_FAIL" ]; then exit 4; fi
exit 0
`

// TestSetupGolemPluginSync runs the plugins step with each plugin-sync mode,
// in a checkout with and without a lock (§8.6).
func TestSetupGolemPluginSync(t *testing.T) {
	const install = "gol plugin install semver"
	cases := []struct {
		name     string
		mode     string // "" leaves PLUGIN_SYNC unset
		lock     bool
		syncFail bool
		want     []string // gol calls after the install, in order
		fail     string
	}{
		{name: "auto with a lock", mode: "auto", lock: true, want: []string{"gol plugin sync --dir {ws}"}},
		{name: "unset means auto", lock: true, want: []string{"gol plugin sync --dir {ws}"}},
		{name: "auto without a lock", mode: "auto"},
		{name: "always without a lock", mode: "always", want: []string{"gol plugin sync --dir {ws}"}},
		{name: "never with a lock", mode: "never", lock: true},
		{name: "failed sync fails the step", mode: "auto", lock: true, syncFail: true, fail: "'gol plugin sync' failed"},
		{name: "unknown mode", mode: "sometimes", fail: "Unknown plugin-sync"},
		{name: "mode is printable", mode: "x\n::warning::injected", fail: "Unknown plugin-sync"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newActionSandbox(t)
			s.writeExe(filepath.Join(s.bin, "gol"), fakeSyncGol)
			ws := filepath.Join(s.dir, "checkout")
			if err := os.MkdirAll(filepath.Join(ws, ".golem"), 0o755); err != nil {
				t.Fatal(err)
			}
			if tc.lock {
				if err := os.WriteFile(filepath.Join(ws, ".golem", "plugins.lock"), []byte("lock\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s.env["PLUGINS"] = "semver"
			s.env["GITHUB_WORKSPACE"] = ws
			if tc.mode != "" {
				s.env["PLUGIN_SYNC"] = tc.mode
			}
			if tc.syncFail {
				s.env["FAKE_SYNC_FAIL"] = "1"
			}
			run := s.run(setupGolemDir, setupGolemSh, "plugins")
			if tc.fail != "" {
				requireFailure(t, run, tc.fail)
				requireNoInjectedCommand(t, run.out, "::warning::injected")
				return
			}
			requireSuccess(t, run)
			want := append([]string{install}, tc.want...)
			for i := range want {
				want[i] = strings.ReplaceAll(want[i], "{ws}", ws)
			}
			got := strings.Split(strings.TrimSpace(run.log), "\n")
			if strings.Join(got, "|") != strings.Join(want, "|") {
				t.Errorf("gol calls = %q, want %q", got, want)
			}
		})
	}
}

// TestSetupGolemDeclaresPluginSync keeps the action's plugin-sync input, its
// default and its hand-off to the plugins step.
func TestSetupGolemDeclaresPluginSync(t *testing.T) {
	action := readCompositeAction(t, setupGolemDir)
	input, ok := action.Inputs["plugin-sync"].(map[string]any)
	if !ok {
		t.Fatalf("setup-golem has no plugin-sync input: %v", action.Inputs)
	}
	if input["default"] != "auto" {
		t.Errorf("plugin-sync defaults to %v, want auto", input["default"])
	}
	raw, err := os.ReadFile(filepath.Join(repoRootForGuards(t), ".github", "actions", setupGolemDir, "action.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "PLUGIN_SYNC: ${{ inputs.plugin-sync }}") {
		t.Error("the plugins step does not pass inputs.plugin-sync as PLUGIN_SYNC")
	}
}
