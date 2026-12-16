package cmd

import (
	"errors"
	"io"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/mintaka"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
)

// TestCommandPath_Nil covers the nil-guard: a nil command resolves to the empty
// path rather than panicking.
func TestCommandPath_Nil(t *testing.T) {
	if got := commandPath(nil); got != "" {
		t.Errorf("commandPath(nil) = %q, want empty string", got)
	}
}

// TestNewMintakaClient_Default exercises the default client-constructor seam,
// which builds a real mintaka client (no subprocess is spawned by construction).
func TestNewMintakaClient_Default(t *testing.T) {
	if newMintakaClient() == nil {
		t.Fatal("newMintakaClient() returned nil; expected a real resolver")
	}
}

// TestRepoVersionForwardFn_DefaultOffline exercises the default forward seam
// with an empty PATH so mintaka is absent: forwarding fails deterministically
// and offline rather than reaching a real binary.
func TestRepoVersionForwardFn_DefaultOffline(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	streams := mintaka.Streams{Stdin: nil, Stdout: io.Discard, Stderr: io.Discard}
	_, err := repoVersionForwardFn([]string{"--json"}, streams)
	if err == nil {
		t.Fatal("expected forwarding to fail with mintaka absent from PATH")
	}
}

// TestMintakaSkewFn_DefaultOffline exercises the default mintaka-skew seam. With
// mintaka absent from PATH the version cannot be resolved, which warns and
// continues (a skew is never guessed) — a tolerated outcome, not a pass, so the
// run writes no success stamp.
func TestMintakaSkewFn_DefaultOffline(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := mintakaSkewFn(false, io.Discard); !errors.Is(err, preflight.ErrTolerated) {
		t.Errorf("mintakaSkewFn with mintaka absent = %v, want a tolerated local warn", err)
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
