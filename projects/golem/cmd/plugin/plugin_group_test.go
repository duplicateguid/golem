package plugin

import (
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// executeUnderRoot runs the group command parented under a root, matching
// production. Executed standalone a group is the root, and Cobra rejects a
// stray arg for unrelated reasons — masking the defect the fix targets.
func executeUnderRoot(t *testing.T, group *cobra.Command, args ...string) error {
	t.Helper()
	root := &cobra.Command{Use: "gol"}
	root.AddCommand(group)
	root.SetArgs(append([]string{group.Name()}, args...))
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	return root.Execute()
}

// TestPluginGroup_UnknownSubcommand pins the unknown-subcommand contract for the plugin
// group command itself (the core-tree twin of the plugin-dispatch fix):
// an unknown subcommand exits non-zero and names the offender, a bare
// invocation still prints help, and a real subcommand still routes.
func TestPluginGroup_UnknownSubcommand(t *testing.T) {
	tests := []struct {
		name         string
		args         []string
		wantErr      bool
		wantContains []string
	}{
		{
			name:         "unknown subcommand is rejected by name",
			args:         []string{"instal"},
			wantErr:      true,
			wantContains: []string{`unknown command "instal" for "gol plugin"`, "Did you mean this?", "install"},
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
			err := executeUnderRoot(t, NewPluginCmd(Deps{Verbose: func() bool { return false }}), tt.args...)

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
