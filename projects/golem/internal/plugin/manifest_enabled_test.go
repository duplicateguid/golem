package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeManifestFixture creates <dir>/<name>/plugin.yaml with the given body and
// an executable at bin/b, and returns the manifest path. Everything lives under
// t.TempDir(): a failing-first run executes unfixed code, so every path a test
// touches must be disposable.
func writeManifestFixture(t *testing.T, pluginDir, name, body string) string {
	t.Helper()
	dir := filepath.Join(pluginDir, name)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatalf("creating fixture dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "b"), []byte("#!/bin/sh\ntrue\n"), 0o755); err != nil {
		t.Fatalf("writing fixture binary: %v", err)
	}
	path := filepath.Join(dir, ManifestFileName)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("writing fixture manifest: %v", err)
	}
	return path
}

// manifestBody renders a valid v2 manifest with the supplied `enabled:` block
// appended verbatim, so a test can express any YAML shape that key can take.
func manifestBody(name, enabledBlock string) string {
	return "# IMPORTANT: hand-maintained manifest\n" +
		"apiVersion: golem.udit.ca/v2\n" +
		"name: " + name + "\n" +
		"version: 1.0.0\n" +
		"shortDescription: comment preservation probe\n" +
		"golemMajor: 1\n" +
		"examples: [\"x\"]   # trailing comment\n" +
		"command: ./bin/b\n" +
		enabledBlock
}

// errNotMigrated is how SetEnabled refuses a legacy plugin the migration
// could not take in.
var errNotMigrated = []string{"not migrated", "cannot unmarshal"}

// TestSetEnabled_ValueNodeShapes covers the reported shape and the neighbourhood of every
// other shape the `enabled` key can take. The reported bug is that SetEnabled
// forces Tag = "!!bool" onto whatever node follows the key without checking its
// Kind, so a sequence or mapping is emitted as `enabled: !!bool` over a
// non-scalar and the manifest stops parsing — while the command reports success
// and exits 0.
//
// Two properties are asserted for every case, because either alone would be
// vacuous: the *outcome of the call* and the *state of the file on disk*. A
// guard that rejects the input but has already written is not a fix, and a
// guard that returns an error for an input it should have repaired is a
// regression dressed as a fix.
func TestSetEnabled_ValueNodeShapes(t *testing.T) {
	tests := []struct {
		name string
		// enabledBlock is appended to a valid manifest.
		enabledBlock string
		setTo        bool
		// wantErrContains, when non-empty, requires the call to fail with an
		// error naming this text, and requires the file to be left byte-for-byte
		// unchanged.
		wantErrContains []string
	}{
		{
			name:         "bare_bool_true_to_false",
			enabledBlock: "enabled: true\n",
			setTo:        false,
		},
		{
			name:         "bare_bool_false_to_true",
			enabledBlock: "enabled: false\n",
			setTo:        true,
		},
		{
			name:         "key_absent_is_appended",
			enabledBlock: "",
			setTo:        false,
		},
		{
			name:         "null_is_repaired",
			enabledBlock: "enabled:\n",
			setTo:        false,
		},
		// A legacy manifest whose `enabled` does not parse was unloadable
		// before the store, so the migration leaves it where it is (§7.6
		// step 2a): SetEnabled names that, and edits nothing.
		{
			name:            "quoted_string_is_rejected_without_writing",
			enabledBlock:    "enabled: \"false\"\n",
			setTo:           true,
			wantErrContains: errNotMigrated,
		},
		{
			// yaml.v3 reads a bare yes into a bool, so this one migrates.
			name:         "unquoted_yes_is_read",
			enabledBlock: "enabled: yes\n",
			setTo:        false,
		},
		{
			name:            "integer_is_rejected_without_writing",
			enabledBlock:    "enabled: 1\n",
			setTo:           false,
			wantErrContains: errNotMigrated,
		},
		{
			// The exact shape originally reported.
			name:            "sequence_is_rejected_without_writing",
			enabledBlock:    "enabled:\n  - not\n  - a\n  - bool\n",
			setTo:           false,
			wantErrContains: []string{"not migrated", "!!seq"},
		},
		{
			name:            "mapping_is_rejected_without_writing",
			enabledBlock:    "enabled:\n  nested: true\n",
			setTo:           false,
			wantErrContains: []string{"not migrated", "!!map"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pluginDir := t.TempDir()
			path := writeManifestFixture(t, pluginDir, "weird", manifestBody("weird", tt.enabledBlock))

			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("reading fixture: %v", err)
			}

			setErr := SetEnabled(pluginDir, "weird", tt.setTo)

			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("reading manifest after SetEnabled: %v", err)
			}

			if len(tt.wantErrContains) > 0 {
				assertRejectedWithoutWriting(t, setErr, tt.wantErrContains, before, after)
				return
			}

			if setErr != nil {
				t.Fatalf("SetEnabled() error = %v, want nil", setErr)
			}
			assertManifestEnabled(t, path, tt.setTo)
		})
	}
}

// assertRejectedWithoutWriting asserts the specific failure, never merely that
// something failed, and that the file was left exactly as it was.
func assertRejectedWithoutWriting(t *testing.T, err error, want []string, before, after []byte) {
	t.Helper()
	if err == nil {
		t.Fatalf("SetEnabled() = nil, want an error; manifest on disk is now:\n%s", after)
	}
	for _, w := range want {
		if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(w)) {
			t.Errorf("SetEnabled() error = %q, want it to name %q", err, w)
		}
	}
	if string(before) != string(after) {
		t.Errorf("SetEnabled() rewrote the manifest despite failing.\n--- before ---\n%s\n--- after ---\n%s", before, after)
	}
}

// assertManifestEnabled asserts that the manifest at path still parses and
// reports the expected enabled state. Parsing is the property at stake:
// the reported bug wrote a file that no longer parsed at all.
//
// path is the fixture, <pluginDir>/<name>/plugin.yaml; the plugin is read from
// its store, where the enabled state now lives (§7.3).
func assertManifestEnabled(t *testing.T, path string, want bool) {
	t.Helper()
	name := filepath.Base(filepath.Dir(path))
	m, err := installedManifestOf(filepath.Dir(filepath.Dir(path)), name)
	if err != nil {
		t.Fatalf("installed manifest no longer parses after SetEnabled: %v", err)
	}
	if got := m.IsEnabled(); got != want {
		t.Errorf("IsEnabled() = %v, want %v", got, want)
	}
}

// TestSetEnabled_PreservesComments guards the behaviour the report explicitly records
// as already working, so the Kind guard cannot be implemented by abandoning the
// yaml.Node round-trip in favour of a plain re-marshal.
func TestSetEnabled_PreservesComments(t *testing.T) {
	pluginDir := t.TempDir()
	path := writeManifestFixture(t, pluginDir, "cmt", manifestBody("cmt", "enabled: true\n"))

	for _, to := range []bool{false, true} {
		if err := SetEnabled(pluginDir, "cmt", to); err != nil {
			t.Fatalf("SetEnabled(%v) error = %v", to, err)
		}
	}

	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading manifest: %v", err)
	}
	for _, want := range []string{"# IMPORTANT: hand-maintained manifest", "# trailing comment"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("comment %q lost in round-trip; manifest is now:\n%s", want, out)
		}
	}
}

// TestSetEnabled_RoundTripIsRepeatable asserts that disable-then-enable returns
// the plugin to a usable state. The second false success is `plugin enable`
// reporting success on a manifest it did not repair, so the repeated call is
// the case that matters.
func TestSetEnabled_RoundTripIsRepeatable(t *testing.T) {
	pluginDir := t.TempDir()
	path := writeManifestFixture(t, pluginDir, "rt", manifestBody("rt", "enabled: true\n"))

	for i, to := range []bool{false, true, false, true} {
		if err := SetEnabled(pluginDir, "rt", to); err != nil {
			t.Fatalf("SetEnabled #%d(%v) error = %v", i, to, err)
		}
		assertManifestEnabled(t, path, to)
	}
}
