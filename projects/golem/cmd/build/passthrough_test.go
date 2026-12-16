package build

import (
	"testing"

	"github.com/spf13/cobra"
)

// newDashTestCmd builds a minimal cobra.Command suitable for exercising
// ArgsLenAtDash-based helpers. Flags are parsed (not Execute'd) so that
// ArgsLenAtDash reflects the raw CLI args without invoking RunE.
func newDashTestCmd(t *testing.T, rawArgs []string) (*cobra.Command, []string) {
	t.Helper()
	cmd := &cobra.Command{Use: "probe"}
	if err := cmd.ParseFlags(rawArgs); err != nil {
		t.Fatalf("ParseFlags(%v) failed: %v", rawArgs, err)
	}
	return cmd, cmd.Flags().Args()
}

func TestSplitDashArgs(t *testing.T) {
	tests := []struct {
		name            string
		rawArgs         []string
		wantPositional  []string
		wantPassthrough []string
	}{
		{
			name:            "no dash",
			rawArgs:         []string{"myapp"},
			wantPositional:  []string{"myapp"},
			wantPassthrough: nil,
		},
		{
			name:            "no args at all",
			rawArgs:         []string{},
			wantPositional:  []string{},
			wantPassthrough: nil,
		},
		{
			name:            "dash with zero args after",
			rawArgs:         []string{"myapp", "--"},
			wantPositional:  []string{"myapp"},
			wantPassthrough: nil,
		},
		{
			name:            "dash with args after",
			rawArgs:         []string{"myapp", "--", "-trimpath", "-v"},
			wantPositional:  []string{"myapp"},
			wantPassthrough: []string{"-trimpath", "-v"},
		},
		{
			name:            "dash at start with no positionals",
			rawArgs:         []string{"--", "-trimpath"},
			wantPositional:  []string{},
			wantPassthrough: []string{"-trimpath"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd, args := newDashTestCmd(t, tt.rawArgs)
			positional, passthrough := splitDashArgs(cmd, args)
			assertStringSliceEqual(t, "positional", positional, tt.wantPositional)
			assertStringSliceEqual(t, "passthrough", passthrough, tt.wantPassthrough)
			if len(tt.wantPassthrough) == 0 && passthrough != nil {
				t.Errorf("passthrough should be nil/empty, got %#v", passthrough)
			}
		})
	}
}

func TestMaxPositionalArgs(t *testing.T) {
	tests := []struct {
		name    string
		limit   int
		rawArgs []string
		wantErr bool
	}{
		{
			name:    "no dash within limit",
			limit:   1,
			rawArgs: []string{"myapp"},
			wantErr: false,
		},
		{
			name:    "dash with zero args after, within limit",
			limit:   1,
			rawArgs: []string{"myapp", "--"},
			wantErr: false,
		},
		{
			name:    "dash with passthrough args does not count against limit",
			limit:   1,
			rawArgs: []string{"myapp", "--", "-trimpath", "-x", "-y", "-z"},
			wantErr: false,
		},
		{
			name:    "too many pre-dash positionals",
			limit:   1,
			rawArgs: []string{"myapp", "extra"},
			wantErr: true,
		},
		{
			name:    "too many pre-dash positionals with passthrough",
			limit:   1,
			rawArgs: []string{"myapp", "extra", "--", "-x"},
			wantErr: true,
		},
		{
			name:    "exactly at the limit",
			limit:   2,
			rawArgs: []string{"a", "b"},
			wantErr: false,
		},
		{
			name:    "zero limit rejects any positional",
			limit:   0,
			rawArgs: []string{"a"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd, args := newDashTestCmd(t, tt.rawArgs)
			err := maxPositionalArgs(tt.limit)(cmd, args)
			if (err != nil) != tt.wantErr {
				t.Errorf("maxPositionalArgs(%d)(%v) error = %v, wantErr %v", tt.limit, tt.rawArgs, err, tt.wantErr)
			}
		})
	}
}

func TestAddPassthroughFlags(t *testing.T) {
	cmd := &cobra.Command{Use: "probe"}
	var env []string
	addPassthroughFlags(cmd, &env)

	flag := cmd.Flags().Lookup(flagEnv)
	if flag == nil {
		t.Fatal("expected --env flag to be registered")
	}
	if flag.Value.Type() != "stringArray" {
		t.Errorf("expected --env to be a stringArray flag (not stringSlice), got %q", flag.Value.Type())
	}

	rawArgs := []string{
		"--env", "KEY=value1",
		"--env", "GOFLAGS=-mod=mod,-x",
		"--env", "BARE",
	}
	if err := cmd.ParseFlags(rawArgs); err != nil {
		t.Fatalf("ParseFlags failed: %v", err)
	}

	want := []string{"KEY=value1", "GOFLAGS=-mod=mod,-x", "BARE"}
	assertStringSliceEqual(t, "env", env, want)
}

func assertStringSliceEqual(t *testing.T, label string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: got %#v, want %#v", label, got, want)
		return
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("%s[%d]: got %q, want %q", label, i, got[i], want[i])
		}
	}
}
