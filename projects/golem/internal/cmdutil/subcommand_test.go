package cmdutil

import (
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// newGroup builds a group command wired the way the core group commands are:
// GroupCommandRunE plus a couple of registered subcommands.
func newGroup() *cobra.Command {
	cmd := &cobra.Command{
		Use:  "group",
		Args: cobra.ArbitraryArgs,
		RunE: GroupCommandRunE,
	}
	cmd.AddCommand(&cobra.Command{Use: "switch", RunE: func(*cobra.Command, []string) error { return nil }})
	cmd.AddCommand(&cobra.Command{Use: "show", RunE: func(*cobra.Command, []string) error { return nil }})
	return cmd
}

func TestGroupCommandRunE(t *testing.T) {
	tests := []struct {
		name         string
		args         []string
		wantErr      bool
		wantContains []string
	}{
		{
			name:    "bare group prints help and succeeds",
			args:    nil,
			wantErr: false,
		},
		{
			name:         "unknown subcommand is rejected by name",
			args:         []string{"bogus-sub"},
			wantErr:      true,
			wantContains: []string{`unknown command "bogus-sub" for "group"`},
		},
		{
			name:         "near miss suggests the closest subcommand",
			args:         []string{"swithc"},
			wantErr:      true,
			wantContains: []string{`unknown command "swithc"`, "Did you mean this?", "switch"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := newGroup()
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)

			err := GroupCommandRunE(cmd, tt.args)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("GroupCommandRunE(%v) = nil, want error", tt.args)
				}
				for _, want := range tt.wantContains {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error = %q, want it to contain %q", err.Error(), want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("GroupCommandRunE(%v) = %v, want nil", tt.args, err)
			}
		})
	}
}

func TestUnknownSubcommandError_MessageShape(t *testing.T) {
	cmd := newGroup()

	err := UnknownSubcommandError(cmd, "shw") // near "show"
	if err == nil {
		t.Fatal("UnknownSubcommandError returned nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, `unknown command "shw" for "group"`) {
		t.Errorf("message = %q, missing the unknown-command line", msg)
	}
	if !strings.Contains(msg, "Did you mean this?") || !strings.Contains(msg, "show") {
		t.Errorf("message = %q, expected a suggestion for %q", msg, "show")
	}
}

func TestSuggestionsFor_DefaultsDistance(t *testing.T) {
	cmd := newGroup()
	// SuggestionsMinimumDistance starts at 0; without defaulting it, cobra's
	// `distance <= 0` gate makes every suggestion unreachable. SuggestionsFor
	// must set it so a one-edit typo still resolves.
	if got := SuggestionsFor(cmd, "swithc"); len(got) == 0 {
		t.Fatalf("SuggestionsFor(swithc) = empty, want a suggestion")
	}
	if cmd.SuggestionsMinimumDistance != suggestionsMinimumDistance {
		t.Errorf("SuggestionsMinimumDistance = %d, want %d",
			cmd.SuggestionsMinimumDistance, suggestionsMinimumDistance)
	}
}

// TestRejectUnknownSubcommand covers the Args validator for runnable group
// commands, driven through Execute so the assertion includes the property
// that matters: the command's own action never runs for a stray argument.
func TestRejectUnknownSubcommand(t *testing.T) {
	tests := []struct {
		name         string
		args         []string
		wantRan      bool
		wantContains []string
	}{
		{name: "bare invocation runs the command's own action", args: nil, wantRan: true},
		{
			name:         "unknown subcommand is rejected before the action runs",
			args:         []string{"bogus-sub"},
			wantContains: []string{`unknown command "bogus-sub" for "group"`},
		},
		{
			name:         "near miss suggests the closest subcommand",
			args:         []string{"swithc"},
			wantContains: []string{"Did you mean this?", "switch"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ran := false
			cmd := &cobra.Command{
				Use:  "group",
				Args: RejectUnknownSubcommand,
				RunE: func(*cobra.Command, []string) error { ran = true; return nil },
			}
			cmd.AddCommand(&cobra.Command{Use: "switch", RunE: func(*cobra.Command, []string) error { return nil }})
			cmd.SetArgs(tt.args)
			cmd.SetOut(io.Discard)
			cmd.SetErr(io.Discard)

			err := cmd.Execute()

			if ran != tt.wantRan {
				t.Fatalf("action ran = %v, want %v", ran, tt.wantRan)
			}
			if (err != nil) == tt.wantRan {
				t.Fatalf("Execute(%v) error = %v, want error %v", tt.args, err, !tt.wantRan)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}
