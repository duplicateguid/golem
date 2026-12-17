//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestUnreadableConfigIsNeverOverwritten is the end-to-end form of the unreadable-config rule: a
// hand-maintained config.yaml with a single typo in it, and a command that does
// nothing but print a string.
//
// It runs the real binary rather than calling InitConfig directly, because the
// reported failure is a property of the whole invocation — config loading
// happens during root initialisation, before Cobra routes anything, so `version`
// and `plugin list` destroyed the file exactly like a build or a deploy would.
// A unit test on the config package cannot observe "there is no safe command".
func TestUnreadableConfigIsNeverOverwritten(t *testing.T) {
	// The credentials from the issue: what a real user has in this file, and
	// what an overwrite costs them. Kept verbatim so a regression is legible.
	const original = `# My carefully hand-maintained gol config
preflight:
  failOnDrift: true
clusters:
  prod:
    kube-context: prod-admin
    registries: [registry.internal:5000]
    s3:
      access-key: AKIAEXAMPLE
      secret-key: SUPERSECRET
[[[ oops a typo
`

	// Every command reaches config loading, so no command is safe. `version`
	// and `plugin list` are the strongest cases: both skip preflight and only
	// print, so there is no plausible reading in which they should write.
	commands := [][]string{
		{"version"},
		{"plugin", "list"},
	}

	for _, args := range commands {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			cfgDir := filepath.Join(dir, ".golem")
			if err := os.MkdirAll(cfgDir, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", cfgDir, err)
			}
			cfgPath := filepath.Join(cfgDir, "config.yaml")
			writeFile(t, cfgPath, original)
			// The stand-in plugin the runner installs, put there first so that
			// everything in the config dir before the run is accounted for.
			ensureSemverStub(t, cfgDir)

			out, exitCode := runGolemWithExit(t, dir, args...)

			if exitCode == 0 {
				t.Errorf("exit code = 0, want non-zero: an unreadable config must stop the run.\noutput:\n%s", out)
			}
			if !strings.Contains(out, cfgPath) {
				t.Errorf("output must name the offending file %q; got:\n%s", cfgPath, out)
			}

			after, err := os.ReadFile(cfgPath)
			if err != nil {
				t.Fatalf("config file is missing after `gol %s`: %v", strings.Join(args, " "), err)
			}
			if string(after) != original {
				t.Errorf("config file was rewritten by `gol %s`.\n--- before ---\n%s\n--- after ---\n%s",
					strings.Join(args, " "), original, after)
			}

			// The report records that nothing was left behind to recover from, so a
			// fix that starts writing backups is a different contract and has
			// to be an explicit one (`gol config repair`).
			entries, err := os.ReadDir(cfgDir)
			if err != nil {
				t.Fatalf("read %s: %v", cfgDir, err)
			}
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, e.Name())
			}
			// The semver stub is installed into the versioned plugin store.
			if want := []string{"config.yaml", "plugin-store"}; !slices.Equal(names, want) {
				t.Errorf("golem wrote to the config dir despite refusing to run: %v, want %v", names, want)
			}
		})
	}
}

// TestValidConfigStillSeedsAndRuns is the control for the test above, and the
// reason it cannot be satisfied by simply refusing to write. On a genuinely
// first run Golem must still create its config when a command edits it, and it
// must still honour a config it can read.
func TestValidConfigStillSeedsAndRuns(t *testing.T) {
	t.Run("first run seeds a config", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()

		out, exitCode := runGolemEnv(t, dir, []string{"EDITOR=true"}, "config", "edit")

		assertExitCode(t, exitCode, 0)
		cfgPath := filepath.Join(dir, ".golem", "config.yaml")
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatalf("first run must create %s: %v\noutput:\n%s", cfgPath, err, out)
		}
		if !strings.Contains(string(data), "auto-update:") {
			t.Errorf("seeded config is missing the defaults; contents:\n%s", data)
		}
		// Nothing environment specific is built in.
		for _, unwanted := range []string{"clusters:", "remotes:", "registries:"} {
			if strings.Contains(string(data), unwanted) {
				t.Errorf("seeded config holds %q; contents:\n%s", unwanted, data)
			}
		}
	})

	t.Run("readable config is preserved and honoured", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		cfgDir := filepath.Join(dir, ".golem")
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", cfgDir, err)
		}
		cfgPath := filepath.Join(cfgDir, "config.yaml")
		writeFile(t, cfgPath, "auto-update: false\nclusters:\n  prod:\n    kube-context: prod-admin\n")

		_, exitCode := runGolemWithExit(t, dir, "version")

		assertExitCode(t, exitCode, 0)
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatalf("read %s: %v", cfgPath, err)
		}
		for _, want := range []string{"prod-admin", "auto-update: false"} {
			if !strings.Contains(string(data), want) {
				t.Errorf("config lost %q; contents:\n%s", want, data)
			}
		}
	})
}
