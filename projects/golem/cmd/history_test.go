package cmd

import "testing"

func TestCommandName(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no arguments are kept", []string{"build", "go", "core"}, "build go"},
		{"flags are dropped", []string{"--verbose", "build", "--timeline"}, "build"},
		{"unknown command", []string{"nonsense"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := commandName(tt.args); got != tt.want {
				t.Errorf("commandName(%v) = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
}
