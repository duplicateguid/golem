package preflight

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

func TestSkipRequested(t *testing.T) {
	tests := []struct {
		name string
		flag bool
		env  string
		want bool
	}{
		{"none", false, "", false},
		{"flag only", true, "", true},
		{"env truthy", false, "1", true},
		{"env true", false, "true", true},
		{"env falsey", false, "0", false},
		{"both", true, "1", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			swapVar(t, &skipFlag, tc.flag)
			swapVar(t, &getenvFn, func(key string) string {
				if key == SkipEnvVar {
					return tc.env
				}
				return ""
			})
			if got := SkipRequested(); got != tc.want {
				t.Errorf("SkipRequested() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAddSkipFlag(t *testing.T) {
	swapVar(t, &skipFlag, false)
	fs := pflag.NewFlagSet("test", pflag.ContinueOnError)
	AddSkipFlag(fs)

	f := fs.Lookup(skipFlagName)
	if f == nil {
		t.Fatalf("flag %q not registered", skipFlagName)
	}
	swapVar(t, &getenvFn, func(string) string { return "" })

	if err := fs.Parse([]string{"--skip-preflight"}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !SkipRequested() {
		t.Error("SkipRequested() = false after --skip-preflight, want true")
	}
}

func TestWarnSkip(t *testing.T) {
	var buf bytes.Buffer
	WarnSkip(&buf)
	out := buf.String()
	if !strings.Contains(out, SkipEnvVar) {
		t.Errorf("warning missing env var name: %q", out)
	}
	if !strings.Contains(out, "preflight") {
		t.Errorf("warning missing 'preflight': %q", out)
	}
}
