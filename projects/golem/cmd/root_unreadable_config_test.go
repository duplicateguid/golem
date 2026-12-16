package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/spf13/viper"
)

// TestExecute_UnreadableConfigExitsNonZeroWithoutWriting covers the unreadable-config
// contract at the only place it can be enforced: root initialisation, which
// runs before any command and therefore before `version` or `plugin list` —
// commands that do nothing but print a string and still destroyed the file.
//
// The assertion is deliberately on all three of exit code, stderr and the bytes
// on disk. The reported failure was exit 0 with a lone log.Warn and a rewritten
// file, so any one of the three on its own would have passed against it.
func TestExecute_UnreadableConfigExitsNonZeroWithoutWriting(t *testing.T) {
	// viper is process-global and AddConfigPath *accumulates*, so a config
	// directory pinned by an earlier test in this package stays on the search
	// list. Without this reset the test passes under -run and silently reads
	// some other test's config.yaml in a full package run — finding a readable
	// file, taking the success path, and asserting nothing at all.
	viper.Reset()
	t.Cleanup(viper.Reset)

	dir := t.TempDir()
	t.Cleanup(config.OverrideConfigDir(dir))

	cfgPath := filepath.Join(dir, "config.yaml")
	const original = "clusters:\n  prod:\n    kube-context: keepme\n[[[ typo\n"
	if err := os.WriteFile(cfgPath, []byte(original), 0o644); err != nil {
		t.Fatalf("write %s: %v", cfgPath, err)
	}

	rootCmd.SetArgs([]string{"version"})
	t.Cleanup(func() { rootCmd.SetArgs(nil) })

	var gotCode int
	exited := false
	swapFunc(t, &osExitFn, func(code int) {
		exited = true
		gotCode = code
	})

	stderr := captureStderr(t, func() { Execute() })

	if !exited {
		t.Fatal("Execute must exit on an unreadable config instead of running the command")
	}
	if gotCode == 0 {
		t.Errorf("exit code = %d, want non-zero", gotCode)
	}
	if !strings.Contains(stderr, cfgPath) {
		t.Errorf("stderr must name the offending file %q; got:\n%s", cfgPath, stderr)
	}
	if !strings.Contains(stderr, "yaml:") {
		t.Errorf("stderr must report the parse error; got:\n%s", stderr)
	}

	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("config file is missing after Execute: %v", err)
	}
	if string(after) != original {
		t.Errorf("config file was rewritten.\n--- before ---\n%s\n--- after ---\n%s", original, after)
	}
}
