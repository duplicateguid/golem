package cmd

import (
	"testing"

	"github.com/spf13/viper"
)

const (
	completionIn = "/data/gol.completion"
)

func TestCompletionCmd_PrintPath(t *testing.T) {
	tests := []struct {
		name       string
		shell      string
		configured string
		want       string
		wantErr    bool
	}{
		{name: "configured path", shell: completionBash, configured: completionIn, want: completionIn + "\n"},
		{name: "not configured", shell: completionBash, wantErr: true},
		{name: "other shell", shell: "zsh", configured: completionIn, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			viper.Set("completion-file", tt.configured)
			var err error
			out := captureCompletionStdout(t, func() { err = printCompletionPath(tt.shell) })
			if (err != nil) != tt.wantErr || out != tt.want {
				t.Errorf("printCompletionPath(%q) wrote %q, err %v; want %q, error %v", tt.shell, out, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestCompletionCmd_PrintPathFlag(t *testing.T) {
	viper.Reset()
	t.Cleanup(viper.Reset)
	viper.Set("completion-file", completionIn)
	if err := completionCmd.Flags().Set(flagPrintPath, "true"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = completionCmd.Flags().Set(flagPrintPath, "false") })

	var err error
	out := captureCompletionStdout(t, func() { err = completionCmd.RunE(completionCmd, []string{completionBash}) })
	if err != nil || out != completionIn+"\n" {
		t.Errorf("completion bash --print-path wrote %q, err %v", out, err)
	}
}
