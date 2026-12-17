//go:build unix

package index

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// stubGH puts a stand-in gh script on a temp PATH; never the real gh.
func stubGH(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$1\" in\n" +
		"ok) echo out ;;\n" +
		"missing) echo 'gh: Not Found (HTTP 404)' >&2; exit 1 ;;\n" +
		"denied) printf 'HTTP 403: rate limit\\nmore\\n' >&2; exit 1 ;;\n" +
		"*) exit 3 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, ghCommand), []byte(script), 0o755); err != nil { //nolint:gosec // test script must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func TestRunGH(t *testing.T) {
	stubGH(t)
	tests := []struct {
		arg, out, errText string
		notFound          bool
	}{
		{"ok", "out\n", "", false},
		{"missing", "", notFoundMarker, true},
		{"denied", "", "gh: HTTP 403: rate limit", false},
		{"silent", "", "exit status 3", false},
	}
	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			out, err := runGH(context.Background(), tt.arg)
			if string(out) != tt.out {
				t.Fatalf("out = %q", out)
			}
			checkRunError(t, err, tt.errText, tt.notFound)
		})
	}
}

// checkRunError wants no error when errText is empty.
func checkRunError(t *testing.T, err error, errText string, notFound bool) {
	t.Helper()
	if errText == "" {
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), errText) || errors.Is(err, errNotFound) != notFound {
		t.Fatalf("err = %v", err)
	}
}

func TestRunGHOutputLimit(t *testing.T) {
	stubGH(t)
	// "ok" prints four bytes.
	if out, err := runGH(withOutputLimit(context.Background(), 4), "ok"); err != nil || string(out) != "out\n" {
		t.Fatalf("at the limit: %q, %v", out, err)
	}
	if out, err := runGH(withOutputLimit(context.Background(), 3), "ok"); !errors.Is(err, errTooLarge) || out != nil {
		t.Fatalf("over the limit: %q, %v", out, err)
	}
}
