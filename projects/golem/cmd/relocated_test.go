package cmd

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/fang"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

const clusterInstallHint = "gol plugin install cluster"

func TestWithPluginHint(t *testing.T) {
	tests := []struct {
		name     string
		msg      string
		wantHint bool
	}{
		{name: "relocated command", msg: `unknown command "cluster" for "gol"`, wantHint: true},
		{
			name:     "relocated command with suggestions",
			msg:      "unknown command \"cluster\" for \"gol\"\n\nDid you mean this?\n\tconfig\n",
			wantHint: true,
		},
		{name: "another unknown command", msg: `unknown command "clusterx" for "gol"`},
		{name: "a subcommand of that name elsewhere", msg: `unknown command "cluster" for "gol config"`},
		{name: "an unrelated failure", msg: `cluster "dev" is not defined in config`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := errors.New(tt.msg)

			got := withPluginHint(in)

			if !errors.Is(got, in) {
				t.Errorf("withPluginHint(%q) does not wrap the original error", tt.msg)
			}
			if has := strings.Contains(got.Error(), clusterInstallHint); has != tt.wantHint {
				t.Errorf("hint present = %v, want %v: %q", has, tt.wantHint, got)
			}
		})
	}
}

// Every relocated command must be installable by the bare name the hint gives,
// and must no longer be a core command, or the hint could never appear.
func TestRelocatedCommandsAreFirstPartyPlugins(t *testing.T) {
	// The built-in names once the plugin manager, which the seed lists, is
	// installed.
	shipped, err := os.ReadFile("../../golem-plugin-manager/" + index.ManagerFileName)
	if err != nil {
		t.Fatal(err)
	}
	var builtIn []string
	for _, track := range []index.Track{index.TrackCore, index.TrackOwn} {
		names, err := index.ListedBy(shipped, track)
		if err != nil {
			t.Fatal(err)
		}
		builtIn = append(builtIn, names...)
	}
	for _, name := range relocatedToPlugin {
		if !slices.Contains(builtIn, name) {
			t.Errorf("%q is not a first-party plugin, so `gol plugin install %s` cannot install it", name, name)
		}
		for _, c := range rootCmd.Commands() {
			if c.Name() == name && c.Annotations["type"] != "plugin" {
				t.Errorf("%q is still a core command", name)
			}
		}
	}
}

// The hint has to reach the terminal for every way of typing the command: Cobra
// rejects the name before it parses the flags that follow it.
func TestRelocatedCommandIsRejectedWithTheHint(t *testing.T) {
	tests := [][]string{
		{"cluster"},
		{"cluster", "switch", "prod"},
		{"cluster", "status", "--json"},
		{"cluster", "--help"},
		{"--no-sudo", "cluster", "add", "--name", "x"},
	}

	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			isolateSudoState(t)
			_, _, err := rootCmd.Find(args)
			if err == nil {
				t.Fatalf("Find(%q) = nil error, want the command to be rejected", args)
			}

			var out bytes.Buffer
			renderError(&out, fang.Styles{}, err)

			for _, want := range []string{`unknown command "cluster"`, clusterInstallHint} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output of %q lacks %q:\n%s", args, want, out.String())
				}
			}
		})
	}
}
