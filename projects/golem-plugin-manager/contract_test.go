package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// This file covers plugin-manager's side of the plugin CLI contract: reading
// `gol plugin list --json` without letting diagnostics corrupt it,
// and shelling out to the binary that launched us rather than PATH.

// stubStreams makes execCommandFn produce a command that writes the given text
// to stdout and to stderr, and exits with code. This is the shape of the real
// CLI: a machine-readable document on stdout, diagnostics on stderr.
func stubStreams(t *testing.T, stdout, stderr string, code int) {
	t.Helper()

	script := fmt.Sprintf("printf '%%s' %s; printf '%%s' %s >&2; exit %d",
		shellQuote(stdout), shellQuote(stderr), code)
	stubExecCommand(t, func() *exec.Cmd {
		return exec.Command("sh", "-c", script)
	})
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// driftNotice is the real stderr line from the workspace-drift notice, ANSI
// colour and all. Its leading byte is the '\x1b' that a JSON parse error names.
const driftNotice = "\x1b[38;2;224;175;104m⚠  23 golem-managed files are out of date. " +
	"Run `gol update workspace` to update.\x1b[m\n"

// TestFetchInstalledIgnoresStderrDiagnostics guards against diagnostics breaking the parse. The CLI
// writes clean JSON to stdout and diagnostics to stderr, which is correct;
// reading the two as one stream is what failed, with
// `invalid character '\x1b' looking for beginning of value`.
func TestFetchInstalledIgnoresStderrDiagnostics(t *testing.T) {
	const payload = `[{"name":"repo-health","version":"0.0.1","enabled":true},` +
		`{"name":"report","version":"0.0.2","enabled":true}]`

	tests := []struct {
		name   string
		stderr string
	}{
		{name: "no diagnostics", stderr: ""},
		{name: "workspace drift notice", stderr: driftNotice},
		{name: "plain warning", stderr: "warning: something happened\n"},
		{name: "multiple diagnostic lines", stderr: driftNotice + "warning: and another\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubStreams(t, payload, tc.stderr, 0)

			got, err := FetchInstalled()
			if err != nil {
				t.Fatalf("FetchInstalled failed with stderr present: %v", err)
			}
			if len(got) != 2 {
				t.Fatalf("got %d plugins, want 2 — stderr must not reach the parser", len(got))
			}
			if got[0].Name != "repo-health" || got[1].Name != "report" {
				t.Errorf("parsed plugins = %+v, want repo-health and report", got)
			}
		})
	}
}

// TestFetchInstalledSurfacesStderrOnFailure guards the cost of separating the
// streams: the reason a command failed is on stderr, and dropping it would
// trade a parsing bug for a diagnostic loss.
func TestFetchInstalledSurfacesStderrOnFailure(t *testing.T) {
	stubStreams(t, "", "plugin directory is unreadable", 1)

	_, err := FetchInstalled()
	if err == nil {
		t.Fatal("expected an error when the command fails")
	}
	if !strings.Contains(err.Error(), "plugin directory is unreadable") {
		t.Errorf("error %q does not carry the stderr diagnostic", err)
	}
}

// TestFetchInstalledReportsAParseFailureAsSuch keeps the two error paths
// distinguishable: malformed stdout is a parse failure, not a command failure.
func TestFetchInstalledReportsAParseFailureAsSuch(t *testing.T) {
	stubStreams(t, "not json", "", 0)

	_, err := FetchInstalled()
	if err == nil {
		t.Fatal("expected a parse error")
	}
	if !strings.Contains(err.Error(), "parse installed plugins") {
		t.Errorf("error %q does not identify a parse failure", err)
	}
}

// TestGolemBin covers how the host binary is resolved.
func TestGolemBin(t *testing.T) {
	tests := []struct {
		name  string
		value string
		set   bool
		want  string
	}{
		{
			name:  "prefers the host-supplied path",
			value: "/opt/golem/artifacts/golem",
			set:   true,
			want:  "/opt/golem/artifacts/golem",
		},
		{
			// Retained for a plugin run outside a golem host, e.g. by a
			// developer invoking the binary directly.
			name: "falls back to PATH when the host said nothing",
			set:  false,
			want: "gol",
		},
		{
			name:  "an empty value is not a path",
			value: "",
			set:   true,
			want:  "gol",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.set {
				t.Setenv("GOLEM_BIN", tc.value)
			} else {
				// t.Setenv restores on cleanup; Unsetenv alone does not, so
				// set first to register the restore, then unset.
				t.Setenv("GOLEM_BIN", "placeholder")
				if err := os.Unsetenv("GOLEM_BIN"); err != nil {
					t.Fatalf("unsetting GOLEM_BIN: %v", err)
				}
			}

			if got := golemBin(); got != tc.want {
				t.Errorf("golemBin() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestFetchInstalledInvokesTheHostSuppliedBinary is the end-to-end half of
// that resolution for this plugin: it proves the *default* execCommandFn — the one that
// ships, not a stub — runs the binary named by GOLEM_BIN.
//
// The fake binary logs that it ran. Without that, "no output" would be
// indistinguishable between "the fake was invoked and printed nothing" and
// "the fake was never invoked at all", and the test would pass whether or not
// the resolution worked.
func TestFetchInstalledInvokesTheHostSuppliedBinary(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "invoked.log")
	fake := filepath.Join(dir, "fake-golem")

	script := fmt.Sprintf(
		"#!/bin/sh\necho \"invoked with: $*\" >> %s\n"+
			"printf '%%s' '[{\"name\":\"from-fake\",\"version\":\"9.9.9\"}]'\n",
		shellQuote(logPath))
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatalf("writing fake golem: %v", err)
	}

	t.Setenv("GOLEM_BIN", fake)

	got, err := FetchInstalled()
	if err != nil {
		t.Fatalf("FetchInstalled failed: %v", err)
	}

	// Proof the instrument executed, before trusting anything it reports.
	logged, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("the GOLEM_BIN binary was never invoked (no log at %s): %v", logPath, err)
	}
	if !strings.Contains(string(logged), "plugin list --json") {
		t.Errorf("fake golem log = %q, want it invoked with `plugin list --json`", logged)
	}

	if len(got) != 1 || got[0].Name != "from-fake" {
		t.Errorf("plugins = %+v, want the single entry served by the GOLEM_BIN binary", got)
	}
}
