//go:build integration && linux

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// preflight_stamp_lifecycle_test.go runs the preflight success cache through
// the REAL binary. Every other integration test sets GOLEM_SKIP_PREFLIGHT=1,
// and the unit tests reach the stamp only in-process, with the CLI build
// identity swapped by assigning cmd.Version. So nothing else shows that the
// build the release pipeline produces writes a stamp naming itself, honours it
// on the next command, re-earns it when the stamp names a different build, and
// writes none when the gate is bypassed or skipped.
//
// The run is hermetic: PATH holds no tools at all (so neither auto-update nor
// `gol update` can reach the network), aqua's root points into the sandbox
// and auto-update is off in the config. `plugin list` is the command under
// test because it is gated but scoped to no tool operations, so the gate
// performs no subprocess at all.
//
// The gate never installs, syncs or edits a profile, so a
// gate run is observed through the stamp it re-earns, and every run also
// asserts that the gate left no toolchain files or shell-profile writes behind.

// stampEnv is one hermetic sandbox for driving the gate.
type stampEnv struct {
	home      string
	configDir string
	path      string
}

// newStampEnv lays out a sandbox in which the preflight gate passes without a
// toolchain, a network or a real home directory.
func newStampEnv(t *testing.T) stampEnv {
	t.Helper()
	home := t.TempDir()
	env := stampEnv{
		home:      home,
		configDir: filepath.Join(home, ".golem"),
		path:      filepath.Join(home, "empty-bin"),
	}
	for _, dir := range []string{env.configDir, env.path} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	writeFile(t, filepath.Join(env.configDir, "config.yaml"), "auto-update: false\n")
	return env
}

// run executes the real binary in the sandbox, with extra environment
// assignments appended last so they win, and returns stdout, stderr and the
// exit code.
func (e stampEnv) run(t *testing.T, extraEnv []string, args ...string) (string, string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, golemBin, args...)
	cmd.Dir = e.home
	cmd.Env = append(os.Environ(),
		"NO_COLOR=1",
		"HOME="+e.home,
		"XDG_CONFIG_HOME="+filepath.Join(e.home, ".config"),
		"XDG_DATA_HOME="+filepath.Join(e.home, ".local", "share"),
		"GOLEM_CONFIG_DIR="+e.configDir,
		"AQUA_ROOT_DIR="+filepath.Join(e.home, "aqua"),
		"PATH="+e.path,
		"SHELL=/bin/bash",
		"CI=false",
		"GOLEM_SKIP_PREFLIGHT=",
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("gol %v timed out\nstderr:\n%s", args, stderr.String())
	}
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run gol %v: %v", args, err)
	}
	return stdout.String(), stderr.String(), code
}

// mustRun runs args and fails unless it exits 0.
func (e stampEnv) mustRun(t *testing.T, extraEnv []string, args ...string) (string, string) {
	t.Helper()
	stdout, stderr, code := e.run(t, extraEnv, args...)
	if code != 0 {
		t.Fatalf("gol %v exited %d\nstdout:\n%s\nstderr:\n%s", args, code, stdout, stderr)
	}
	return stdout, stderr
}

func (e stampEnv) stampPath() string { return filepath.Join(e.configDir, "preflight-ok") }

// assertNoMachineManagement fails when the gate left any trace of machine
// management behind: a synced toolchain file in the config dir or a
// shell-profile write.
func (e stampEnv) assertNoMachineManagement(t *testing.T) {
	t.Helper()
	for _, name := range []string{"aqua.yaml", "registry.yaml", "aqua-policy.yaml", "install-attempt"} {
		assertAbsent(t, filepath.Join(e.configDir, name), "core must not sync or install a toolchain")
	}
	for _, profile := range []string{".bashrc", ".zshrc", filepath.Join(".config", "fish", "config.fish")} {
		assertAbsent(t, filepath.Join(e.home, profile), "core must not write a shell profile")
	}
}

// readStamp returns the stamp's raw bytes and its decoded fields.
func (e stampEnv) readStamp(t *testing.T) ([]byte, map[string]any) {
	t.Helper()
	raw, err := os.ReadFile(e.stampPath())
	if err != nil {
		t.Fatalf("read stamp: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("stamp is not JSON: %v\n%s", err, raw)
	}
	return raw, doc
}

// markStampForeign rewrites the stamp's build identity to another build,
// leaving every other field as the gate wrote it, so the next gated command
// must re-run the gate: the state `gol update` leaves for the new binary.
func (e stampEnv) markStampForeign(t *testing.T) {
	t.Helper()
	_, doc := e.readStamp(t)
	doc["cliVersion"] = "0.0.0-another-build"
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal stamp: %v", err)
	}
	writeFile(t, e.stampPath(), string(raw))
}

// assertAbsent fails when path exists.
func assertAbsent(t *testing.T, path, why string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stat %s = %v, want not-exist: %s", path, err, why)
	}
}

// TestPreflightStampLifecycle walks one stamp through its life with the real
// binary: written on the first gated command and naming this build; honoured
// by the next command, which therefore rewrites nothing; and re-earned once the
// stamp names a different build, which is exactly the state `gol update`
// leaves behind for the new binary. No step may sync a toolchain or touch a
// shell profile.
func TestPreflightStampLifecycle(t *testing.T) {
	env := newStampEnv(t)
	versionOut, _ := env.mustRun(t, nil, "version")
	// CI's integration job runs a coverage build with no -ldflags, which
	// reports "dev", so the stamp is compared with whatever the binary says it
	// is rather than with a release-shaped version.
	build := strings.TrimSpace(versionOut)
	if build == "" {
		t.Fatal("`gol version` printed nothing: the stamp's build identity cannot be checked")
	}
	assertAbsent(t, env.stampPath(), "`version` is on the skip list and must not stamp")

	_, _ = env.mustRun(t, nil, "plugin", "list")
	first, doc := env.readStamp(t)
	if doc["cliVersion"] != build {
		t.Errorf("stamp cliVersion = %v, want this build %q", doc["cliVersion"], build)
	}
	if doc["strict"] != false {
		t.Errorf("stamp strict = %v, want false for a local (CI=false) run", doc["strict"])
	}
	if digest, _ := doc["requirementsDigest"].(string); !strings.HasPrefix(digest, "sha256:") {
		t.Errorf("stamp requirementsDigest = %v, want the toolreq table digest", doc["requirementsDigest"])
	}
	env.assertNoMachineManagement(t)

	_, _ = env.mustRun(t, nil, "plugin", "list")
	if again, _ := env.readStamp(t); !bytes.Equal(again, first) {
		t.Errorf("a cache hit rewrote the stamp:\nbefore: %s\nafter:  %s", first, again)
	}

	env.markStampForeign(t)
	_, _ = env.mustRun(t, nil, "plugin", "list")
	if _, doc := env.readStamp(t); doc["cliVersion"] != build {
		t.Errorf("a stamp from another build was honoured: cliVersion = %v, want re-earned %q",
			doc["cliVersion"], build)
	}
	env.assertNoMachineManagement(t)
}

// TestPreflightSkippedRunsWriteNoStamp runs every way the gate is skipped
// through the real binary: each must leave no stamp behind, and must not
// rewrite one that is already there. A stamp from a skipped run would let the
// next ordinary command take a cache hit that no check earned.
func TestPreflightSkippedRunsWriteNoStamp(t *testing.T) {
	tests := []struct {
		name     string
		env      []string
		args     []string
		wantWarn bool
	}{
		{name: "GOLEM_SKIP_PREFLIGHT=1", env: []string{"GOLEM_SKIP_PREFLIGHT=1"},
			args: []string{"plugin", "list"}, wantWarn: true},
		{name: "--skip-preflight", args: []string{"plugin", "list", "--skip-preflight"}, wantWarn: true},
		{name: "skip-list command", args: []string{"version"}},
		{name: "bare update", args: []string{"update"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := newStampEnv(t)

			_, stderr := env.mustRun(t, tc.env, tc.args...)
			assertAbsent(t, env.stampPath(), "a skipped run must not stamp")
			if tc.wantWarn && !strings.Contains(stderr, "preflight DISABLED") {
				t.Errorf("a bypass must announce itself; stderr:\n%s", stderr)
			}

			// The stamp is made foreign first, so a skipped run that wrongly
			// ran the gate would re-earn it; against a fresh stamp the gate
			// takes a cache hit and that would not be observable.
			_, _ = env.mustRun(t, nil, "plugin", "list")
			env.markStampForeign(t)
			before, _ := env.readStamp(t)
			_, _ = env.mustRun(t, tc.env, tc.args...)
			if after, _ := env.readStamp(t); !bytes.Equal(after, before) {
				t.Errorf("a skipped run rewrote the stamp:\nbefore: %s\nafter:  %s", before, after)
			}
			env.assertNoMachineManagement(t)
		})
	}
}
