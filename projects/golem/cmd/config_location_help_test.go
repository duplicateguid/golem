package cmd

import (
	"bytes"
	"strings"
	"testing"
)

func TestConfigLocationHelp(t *testing.T) {
	tests := []struct {
		path []string
		want []string
	}{
		{
			want: []string{
				"--config <dir> overrides GOLEM_CONFIG_DIR",
				"Linux uses $XDG_CONFIG_HOME/golem (when absolute)", "otherwise ~/.config/golem",
				"Other platforms use ~/.golem",
				"config.yaml, cluster data and plugins",
			},
		},
		{[]string{"deploy"}, []string{"config.yaml", "gol --help", "see --config"}},
		{[]string{"deploy", "charts"}, []string{"config.yaml", "gol --help", "see --config"}},
		{[]string{"deploy", "images"}, []string{"config.yaml", "gol --help", "see --config"}},
		{[]string{"publish"}, []string{"config.yaml", "gol --help", "see --config"}},
		{[]string{"publish", "images"}, []string{"config.yaml", "gol --help", "see --config"}},
		{[]string{"test"}, []string{"config.yaml", "gol --help", "see --config"}},
		{[]string{"completion"}, []string{"mkdir -p ~/.config/golem", "source ~/.config/golem/gol.completion"}},
	}
	for _, tt := range tests {
		t.Run(strings.Join(append([]string{"gol"}, tt.path...), " "), func(t *testing.T) {
			cmd, rest, err := rootCmd.Find(tt.path)
			if err != nil || len(rest) != 0 {
				t.Fatalf("Find(%q) = %v, unconsumed args %q", tt.path, err, rest)
			}
			var output bytes.Buffer
			original := cmd.OutOrStdout()
			cmd.SetOut(&output)
			t.Cleanup(func() { cmd.SetOut(original) })
			if err := cmd.Help(); err != nil {
				t.Fatal(err)
			}
			help := strings.Join(strings.Fields(output.String()), " ")
			for _, want := range tt.want {
				if !strings.Contains(help, want) {
					t.Errorf("help must include %q:\n%s", want, output.String())
				}
			}
			for _, stale := range []string{"/etc/golem"} {
				if strings.Contains(help, stale) {
					t.Errorf("help still advertises unsupported config selection %q:\n%s", stale, output.String())
				}
			}
		})
	}
}
