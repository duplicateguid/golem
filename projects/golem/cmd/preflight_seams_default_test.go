package cmd

import (
	"errors"
	"io"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/semverplugin"
)

// TestCommandPath_Nil covers the nil-guard: a nil command resolves to the empty
// path rather than panicking.
func TestCommandPath_Nil(t *testing.T) {
	if got := commandPath(nil); got != "" {
		t.Errorf("commandPath(nil) = %q, want empty string", got)
	}
}

// TestNewSemverClient_Default exercises the default client-constructor seam,
// which builds a real client (no subprocess is spawned by construction).
func TestNewSemverClient_Default(t *testing.T) {
	if newSemverClient() == nil {
		t.Fatal("newSemverClient() returned nil; expected a real resolver")
	}
}

// TestRepoVersionForwardFn_DefaultOffline exercises the default forward seam
// against an empty config directory, so no plugin is installed: forwarding fails
// without starting a process.
func TestRepoVersionForwardFn_DefaultOffline(t *testing.T) {
	t.Setenv("GOLEM_CONFIG_DIR", t.TempDir())
	streams := semverplugin.Streams{Stdin: nil, Stdout: io.Discard, Stderr: io.Discard}
	_, err := repoVersionForwardFn([]string{"--json"}, streams)
	if !errors.Is(err, semverplugin.ErrNotInstalled) {
		t.Fatalf("repoVersionForwardFn = %v, want ErrNotInstalled", err)
	}
}

// TestSemverCheckFn_DefaultOffline exercises the default semver-check seam
// against an empty plugin directory. A command that only might need the plugin
// warns and continues — a tolerated outcome, so the run writes no success stamp.
func TestSemverCheckFn_DefaultOffline(t *testing.T) {
	if err := semverCheckFn(false, false, t.TempDir(), io.Discard); !errors.Is(err, preflight.ErrTolerated) {
		t.Errorf("semverCheckFn with no plugin = %v, want a tolerated warn", err)
	}
}

// TestPluginCheckFn_DefaultOffline exercises the default plugin-check seam
// against an empty plugin dir. Plugin verification is report-only, so it returns
// nil without touching the network.
func TestPluginCheckFn_DefaultOffline(t *testing.T) {
	if err := pluginCheckFn(false, t.TempDir(), cliMajor(), io.Discard); err != nil {
		t.Errorf("pluginCheckFn (report-only) = %v, want nil", err)
	}
}
