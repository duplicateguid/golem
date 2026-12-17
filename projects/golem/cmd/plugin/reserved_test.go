package plugin

import (
	"slices"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// --plugin covers exactly the plugins named, each of which the repo must offer
// (§5.9 point 3a). The first case is the argv the plugin manager screen runs.
func TestRepoHooks_NamedPlugins(t *testing.T) {
	const (
		lint  = "--plugin=lint"
		notes = "--plugin=notes"
		end   = "--"
	)
	allow, deny := pluginpkg.HooksAllow, pluginpkg.HooksDeny
	tests := []struct {
		name     string
		args     []string
		covered  []string
		wantCode string
		usage    bool
	}{
		{name: "the screen's order", args: []string{lint, notes, flagJSON, end, extrasRepo, allow},
			covered: []string{"lint", "notes"}},
		{name: "space form, repeated", args: []string{extrasRepo, allow, "--plugin", "notes", notes, flagJSON},
			covered: []string{"notes"}},
		{name: "one not offered", args: []string{lint, "--plugin=ghost", flagJSON, end, extrasRepo, allow},
			wantCode: index.CodeUnknownPlugin},
		{name: "not one name", args: []string{"--plugin=lint,notes", flagJSON, end, extrasRepo, allow},
			wantCode: index.CodeUnknownPlugin},
		{name: "empty name", args: []string{"--plugin=", flagJSON, end, extrasRepo, allow},
			wantCode: index.CodeUnknownPlugin},
		{name: "with deny", args: []string{lint, end, extrasRepo, deny}, usage: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.addRepos(t, extrasRepo)
			e.cache(t, cached(extrasRepo, "", offering("lint"), offering("notes"), offering("other")))
			stubRefresh(t)

			stdout, _, err := runPlugin(t, "", append([]string{"repo", "hooks"}, tt.args...)...)

			stored := pluginpkg.RepoHooks(extrasRepo)
			switch {
			case tt.usage:
				if err == nil || stored != "" {
					t.Errorf("err = %v, stored %q", err, stored)
				}
			case tt.wantCode != "":
				doc := decode[repoHooksDoc](t, stdout)
				if exitCodeOf(err) != cmdutil.ExitFailure || doc.Error == nil || doc.Error.Code != tt.wantCode ||
					stored != "" {
					t.Errorf("exit %d, stored %q, doc %s", exitCodeOf(err), stored, stdout)
				}
			default:
				doc := decode[repoHooksDoc](t, stdout)
				if err != nil || stored != allow || doc.CoveredPlugins == nil ||
					!slices.Equal(*doc.CoveredPlugins, tt.covered) {
					t.Errorf("err = %v, stored %q, doc %s", err, stored, stdout)
				}
			}
		})
	}
}

// A first-party name only an added repo claims is refused with its own code.
func TestInfo_ReservedName(t *testing.T) {
	e := newTestEnv(t)
	e.addRepos(t, extrasRepo)
	e.cache(t, cached(extrasRepo, "", offering("tools")))

	stdout, _, err := runPlugin(t, "", "info", "tools", flagJSON)

	doc := decode[struct {
		Error *errorDoc `json:"error"`
	}](t, stdout)
	if exitCodeOf(err) != cmdutil.ExitFailure || doc.Error == nil || doc.Error.Code != index.CodeReservedName {
		t.Errorf("exit %d (%v), doc %s", exitCodeOf(err), err, stdout)
	}
}
