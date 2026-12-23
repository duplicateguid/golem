package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExplain(t *testing.T) {
	tests := []struct {
		name string
		// logs are created oldest first.
		logs    []string
		args    []string
		want    string
		wantErr string
	}{
		{name: "newest failure", logs: []string{"logs/build-failure.log", "logs/deploy-failure.log", "logs/build-success.log"}, want: "logs/deploy-failure.log"},
		{name: "named file", logs: []string{"other.txt", "logs/build-failure.log"}, args: []string{"other.txt"}, want: "other.txt"},
		{name: "nothing failed", logs: []string{"logs/build-success.log"}, wantErr: "no failed command to explain"},
		{name: "missing file", args: []string{"gone.log"}, wantErr: "cannot read the log"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			for i, f := range tt.logs {
				if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(f, nil, 0o644); err != nil {
					t.Fatal(err)
				}
				at := time.Unix(int64(1000+i), 0)
				if err := os.Chtimes(f, at, at); err != nil {
					t.Fatal(err)
				}
			}
			got := ""
			swapFunc(t, &analyzeLogFn, func(file, _ string) error { got = file; return nil })

			err := explainCmd.RunE(explainCmd, tt.args)

			if tt.wantErr == "" && err != nil {
				t.Fatalf("error = %v", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
			if filepath.ToSlash(got) != tt.want {
				t.Errorf("explained %q, want %q", got, tt.want)
			}
		})
	}
}
