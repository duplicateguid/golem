package remote

import (
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// executeUnderRoot runs the remote group two levels deep — golem → config →
// remote — matching production. Executed standalone (or even one level deep)
// the group would be caught by Cobra's own root-level unknown-command check,
// masking the defect the fix targets.
func executeUnderRoot(t *testing.T, group *cobra.Command, args ...string) error {
	t.Helper()
	root := &cobra.Command{Use: "gol"}
	cfg := &cobra.Command{Use: "config"}
	root.AddCommand(cfg)
	cfg.AddCommand(group)
	root.SetArgs(append([]string{"config", group.Name()}, args...))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return root.Execute()
}

// TestRemoteGroup_UnknownSubcommand pins the unknown-subcommand contract for the nested
// `config remote` group: an unknown subcommand exits non-zero and names the
// offender, a bare invocation still prints help, and a real subcommand still
// routes.
func TestRemoteGroup_UnknownSubcommand(t *testing.T) {
	tests := []struct {
		name         string
		args         []string
		wantErr      bool
		wantContains []string
	}{
		{
			name:         "unknown subcommand is rejected by name",
			args:         []string{"lst"},
			wantErr:      true,
			wantContains: []string{`unknown command "lst" for "gol config remote"`, "Did you mean this?", "list"},
		},
		{
			name:    "bare group prints help and succeeds",
			args:    nil,
			wantErr: false,
		},
		{
			name:    "valid subcommand still routes",
			args:    []string{"list", "--help"},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := executeUnderRoot(t, NewRemoteCmd(), tt.args...)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("execute(%v) = nil, want error", tt.args)
				}
				for _, want := range tt.wantContains {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error = %q, want it to contain %q", err.Error(), want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("execute(%v) = %v, want nil", tt.args, err)
			}
		})
	}
}
