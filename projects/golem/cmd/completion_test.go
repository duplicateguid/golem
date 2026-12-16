package cmd

import (
	"bytes"
	"os"
	"testing"

	"github.com/spf13/cobra"
)

func TestCompletionCmd_Exists(t *testing.T) {
	if completionCmd == nil {
		t.Fatal("completionCmd should be defined")
	}
}

func TestCompletionCmd_Use(t *testing.T) {
	want := "completion [bash|zsh|fish|powershell]"
	if completionCmd.Use != want {
		t.Errorf("expected Use %q, got %q", want, completionCmd.Use)
	}
}

func TestCompletionCmd_ValidArgs(t *testing.T) {
	expected := map[string]bool{
		"bash":       true,
		"zsh":        true,
		"fish":       true,
		"powershell": true,
	}
	for _, arg := range completionCmd.ValidArgs {
		if !expected[arg] {
			t.Errorf("unexpected valid arg %q", arg)
		}
		delete(expected, arg)
	}
	for missing := range expected {
		t.Errorf("missing valid arg %q", missing)
	}
}

func TestCompletionCmd_ArgsValidation(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr bool
	}{
		{"no args", []string{}, true},
		{"invalid shell", []string{"invalid"}, true},
		{"too many args", []string{"bash", "zsh"}, true},
		{"bash", []string{"bash"}, false},
		{"zsh", []string{"zsh"}, false},
		{"fish", []string{"fish"}, false},
		{"powershell", []string{"powershell"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := cobra.MatchAll(cobra.ExactArgs(1), cobra.OnlyValidArgs)(completionCmd, tt.args)
			if (err != nil) != tt.wantErr {
				t.Errorf("args=%v: error = %v, wantErr %v", tt.args, err, tt.wantErr)
			}
		})
	}
}

// captureCompletionStdout runs fn with os.Stdout redirected to a pipe.
//
// The pipe is drained on a separate goroutine while fn runs. A generated
// completion script comfortably exceeds the operating system's pipe buffer, so
// reading only after fn returns would deadlock: fn blocks writing, and the
// reader never starts.
func captureCompletionStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	done := make(chan error, 1)
	go func() {
		_, copyErr := buf.ReadFrom(r)
		done <- copyErr
	}()

	origStdout := os.Stdout
	os.Stdout = w
	fn()
	os.Stdout = origStdout
	_ = w.Close()

	if err := <-done; err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	return buf.String()
}

func TestCompletionCmd_BashOutputContainsGolem(t *testing.T) {
	out := captureCompletionStdout(t, func() {
		_ = completionCmd.RunE(completionCmd, []string{"bash"})
	})
	if !bytes.Contains([]byte(out), []byte("gol")) {
		t.Error("expected bash completion to reference 'gol'")
	}
}

func TestCompletionCmd_DisablesFlagsInUseLine(t *testing.T) {
	if !completionCmd.DisableFlagsInUseLine {
		t.Error("expected DisableFlagsInUseLine to be true")
	}
}

func TestCompletionCmd_HasLongDescription(t *testing.T) {
	if completionCmd.Long == "" {
		t.Error("completionCmd should have a Long description")
	}
}
