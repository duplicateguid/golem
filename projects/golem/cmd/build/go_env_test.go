package build

import (
	"testing"
)

// TestNewGoCmd_PreRunE_CacheDirDefaulting covers the PersistentPreRunE branch
// that back-fills the Go cache directories from the environment when the
// corresponding flags were not explicitly changed.
func TestNewGoCmd_PreRunE_CacheDirDefaulting(t *testing.T) {
	cacheDir := t.TempDir()
	modCacheDir := t.TempDir()
	t.Setenv("GOCACHE", cacheDir)
	t.Setenv("GOMODCACHE", modCacheDir)

	root := newTestCmd()
	goCmd := mustFindSubCmd(t, root, "go")
	if goCmd.PersistentPreRunE == nil {
		t.Fatal("go command has no PersistentPreRunE")
	}
	if err := goCmd.PersistentPreRunE(goCmd, nil); err != nil {
		t.Fatalf("PersistentPreRunE error: %v", err)
	}

	gotCache, err := goCmd.Flags().GetString("go-cache-dir")
	if err != nil {
		t.Fatalf("GetString go-cache-dir: %v", err)
	}
	if gotCache != cacheDir {
		t.Errorf("go-cache-dir = %q, want %q", gotCache, cacheDir)
	}

	gotModCache, err := goCmd.Flags().GetString("go-mod-cache-dir")
	if err != nil {
		t.Fatalf("GetString go-mod-cache-dir: %v", err)
	}
	if gotModCache != modCacheDir {
		t.Errorf("go-mod-cache-dir = %q, want %q", gotModCache, modCacheDir)
	}
}

// TestGoEnvDefault_LookupFailure covers goEnvDefault's error return when the
// environment variable is unset and `go` is absent from PATH.
func TestGoEnvDefault_LookupFailure(t *testing.T) {
	t.Setenv("GOCACHE", "")
	t.Setenv("PATH", t.TempDir())

	if got := goEnvDefault("GOCACHE"); got != "" {
		t.Errorf("goEnvDefault = %q, want empty string on lookup failure", got)
	}
}
