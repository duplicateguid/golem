package plugin

import (
	"testing"
)

func TestNewPluginCmd(t *testing.T) {
	cmd := NewPluginCmd(Deps{Verbose: func() bool { return false }})

	if cmd.Use != "plugin" {
		t.Errorf("Use = %q, want %q", cmd.Use, "plugin")
	}
	if cmd.Short == "" {
		t.Error("Short should not be empty")
	}
	if cmd.Long == "" {
		t.Error("Long should not be empty")
	}

	wantSubs := []string{"list", "install", "update", "remove", "info", "enable", "disable", "repo", "search", "rollback", "migrate", "sync"}
	subs := cmd.Commands()
	got := make(map[string]bool, len(subs))
	for _, s := range subs {
		got[s.Name()] = true
	}

	for _, name := range wantSubs {
		if !got[name] {
			t.Errorf("missing subcommand %q", name)
		}
	}

	if len(subs) != len(wantSubs) {
		t.Errorf("got %d subcommands, want %d", len(subs), len(wantSubs))
	}
}

func TestNewPluginCmd_AcceptsDeps(t *testing.T) {
	called := false
	verbose := func() bool { called = true; return true }

	d := Deps{Verbose: verbose}
	cmd := NewPluginCmd(d)

	_ = d.Verbose()
	if !called {
		t.Error("Deps.Verbose should be callable")
	}
	if cmd == nil {
		t.Fatal("NewPluginCmd returned nil")
	}
}

// TestDepsCLIVersion covers how the running version reaches first-party
// plugin resolution: an injected Version is used as is, and none resolves
// like a non-release build.
func TestDepsCLIVersion(t *testing.T) {
	tests := []struct {
		name string
		deps Deps
		want string
	}{
		{name: "no version injected", deps: Deps{}, want: ""},
		{name: "release version", deps: Deps{Version: func() string { return "5.1.0" }}, want: "5.1.0"},
		{name: "dev build", deps: Deps{Version: func() string { return "dev" }}, want: "dev"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.deps.cliVersion(); got != tt.want {
				t.Errorf("cliVersion() = %q, want %q", got, tt.want)
			}
		})
	}
}
