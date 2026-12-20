package plugin

import (
	"errors"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

// workspaceOnlyPlugin installs name inactive and marked as taken in for one
// workspace only, as `gol plugin sync` leaves it (§8.9).
func workspaceOnlyPlugin(t *testing.T, name, version string) {
	t.Helper()
	installVersions(t, name, version)
	s, err := store.Open(pluginpkg.StoreDirFor(config.PluginDir()))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(st *store.State) error {
		p := st.Plugin(name)
		p.Enabled, p.WorkspaceOnly = false, true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestWorkspaceOnlyPluginSaysSo: outside its workspace such a plugin shows as
// disabled, so the human list and info say why. The JSON rows keep healthDetail
// empty for an ok row (§4.7), which the plugin manager would show as a problem.
func TestWorkspaceOnlyPluginSaysSo(t *testing.T) {
	newTestEnv(t)
	workspaceOnlyPlugin(t, "wsonly", "1.0.0")
	const note = "installed for one workspace only; `gol plugin enable wsonly` makes it global"

	for _, args := range [][]string{{"list"}, {"info", "wsonly"}} {
		stdout, _, err := runPlugin(t, "", args...)
		if err != nil {
			t.Fatal(err)
		}
		assertContains(t, stdout, note)
	}
	stdout, _, err := runPlugin(t, "", "list", flagJSON)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range decode[[]pluginEntry](t, stdout) {
		if r.Name != "wsonly" {
			continue
		}
		found = true
		if r.Enabled || r.Health != healthOK || r.HealthDetail != "" {
			t.Errorf("row = %+v, want it disabled and healthy with no healthDetail (§4.7: empty for ok)", r)
		}
	}
	if !found {
		t.Errorf("no row for wsonly in %s", stdout)
	}
	stdout, _, err = runPlugin(t, "", "info", "wsonly", flagJSON)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout, "one workspace only") {
		t.Errorf("info --json must not put the note in healthDetail: %s", stdout)
	}
}

// TestUpdate_LeavesAWorkspaceOnlyPluginToItsLock: updating all plugins skips a
// plugin only a workspace has, and naming it is refused, with a pointer at
// `gol plugin sync`; neither reaches for its repo.
func TestUpdate_LeavesAWorkspaceOnlyPluginToItsLock(t *testing.T) {
	newTestEnv(t)
	workspaceOnlyPlugin(t, "wsonly", "1.0.0")

	t.Run("all, text", func(t *testing.T) {
		stdout, _, err := runPlugin(t, "", "update")
		if err != nil {
			t.Fatal(err)
		}
		assertContains(t, stdout, "⊘ wsonly: skipped (follows its workspace lock")
	})
	t.Run("all, json", func(t *testing.T) {
		stdout, _, err := runPlugin(t, "", "update", flagJSON)
		if err != nil {
			t.Fatal(err)
		}
		doc := decode[actionDoc](t, stdout)
		if len(doc.Results) != 1 || doc.Results[0].Status != resultSkipped || doc.Results[0].Name != "wsonly" ||
			doc.Results[0].From != "1.0.0" {
			t.Errorf("results = %+v, want the one skipped plugin", doc.Results)
		}
		assertContains(t, doc.Results[0].Message, msgFollowsLock)
	})
	t.Run("named, text", func(t *testing.T) {
		_, _, err := runPlugin(t, "", "update", "wsonly")
		if err == nil {
			t.Fatal("update of a workspace-only plugin succeeded")
		}
		assertContains(t, err.Error(), "gol plugin sync")
		var exit *cmdutil.ExitError
		if errors.As(err, &exit) {
			t.Errorf("exit = %d, want the generic failure", exit.Code)
		}
	})
	t.Run("named, json", func(t *testing.T) {
		stdout, _, err := runPlugin(t, "", "update", "wsonly", flagJSON)
		if err == nil {
			t.Fatal("update of a workspace-only plugin succeeded")
		}
		assertContains(t, stdout, "gol plugin sync")
	})
}
