package cmd

import (
	"strings"
	"testing"
)

// TestDryRunInArgs: registration must know of a dry run before the flags are
// parsed, so that it migrates nothing.
func TestDryRunInArgs(t *testing.T) {
	tests := []struct {
		args string
		want bool
	}{
		{"plugin migrate --dry-run", true},
		{"plugin migrate --dry-run=true", true},
		{"plugin migrate --dry-run=false", false},
		{"plugin migrate", false},
		{"run -- --dry-run", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.args, func(t *testing.T) {
			if got := dryRunInArgs(strings.Fields(tt.args)); got != tt.want {
				t.Errorf("dryRunInArgs(%q) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}
