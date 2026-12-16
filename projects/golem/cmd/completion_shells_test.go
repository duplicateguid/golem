package cmd

import (
	"strings"
	"testing"
)

// TestCompletionCmd_ShellOutputs covers the zsh, fish and powershell arms of the
// completion Run switch (bash is already covered elsewhere), asserting each
// generator emits a non-empty script that references the CLI.
func TestCompletionCmd_ShellOutputs(t *testing.T) {
	tests := []struct {
		name string
		arg  string
		want string
	}{
		{name: "zsh", arg: "zsh", want: "gol"},
		{name: "fish", arg: "fish", want: "gol"},
		{name: "powershell", arg: "powershell", want: "gol"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := captureCompletionStdout(t, func() {
				_ = completionCmd.RunE(completionCmd, []string{tc.arg})
			})
			if strings.TrimSpace(out) == "" {
				t.Fatalf("%s completion produced no output", tc.arg)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("%s completion missing %q", tc.arg, tc.want)
			}
		})
	}
}
