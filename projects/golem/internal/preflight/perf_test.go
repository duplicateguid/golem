package preflight

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
)

// perf_test.go is the preflight perf-budget regression guard.
// The satisfied cache-hit path — a fresh success stamp covering the running
// command — must stay effectively free: exactly ONE filesystem call (reading
// the stamp) and ZERO stat, subprocess, PATH resolution and network calls. It
// is a *behavioral* guard: it counts calls through the existing seams rather
// than asserting wall-clock time, which is flaky in CI.
//
// The budget TIGHTENED with stamp scoping rather than loosening. Freshness used to be
// decided by the stamp's mtime, costing one stat and telling the gate only that
// *something* had passed; it is now decided by the stamp's content, costing one
// read of a file of a few hundred bytes and telling the gate exactly what
// passed. Since nothing on this path may consult an mtime any more, stats are
// budgeted at zero — a stat reappearing here would mean freshness had drifted
// back onto metadata that records no scope.
//
// The budget is what confines required-tool VERSION resolution to
// the cache-miss path. Checking the ranges means executing each required binary,
// which would be unacceptable on the command hot path; counting [toolVersionFn]
// here turns "it only runs on a cache miss" from a comment into an enforced
// property.
//
// Core never installs, bootstraps or downloads anything, so the
// install, aqua-bootstrap and HTTP seams no longer exist. The remaining
// side-effect seam — the stamp writer — is counted instead: a cache hit must
// not mutate anything.

// budgetCounters tallies calls through every seam whose invocation would violate
// the cache-hit budget.
type budgetCounters struct {
	reads     int // readStampFn — the one permitted call (reading the stamp)
	stats     int // statFn — must stay 0: freshness is decided by content now
	lookPaths int // every PATH-resolution seam — must stay 0
	subproc   int // every subprocess seam — must stay 0
	fsWrites  int // mkdirAllFn / writeFileFn — must stay 0: a hit re-stamps nothing
	checkRan  int // the composed check — must stay 0 on a cache hit
}

// installBudgetCounters wraps every budget-relevant seam with a counter and
// registers cleanup so the originals are restored. statFn delegates to the real
// os.Stat so the stamp freshness check still works; the rest are inert stubs
// because a cache hit must never reach them.
func installBudgetCounters(t *testing.T, c *budgetCounters) {
	t.Helper()

	swapVar(t, &statFn, func(name string) (os.FileInfo, error) { c.stats++; return os.Stat(name) })
	swapVar(t, &readStampFn, func(name string) ([]byte, error) { c.reads++; return os.ReadFile(name) })

	countLook := func(string) (string, error) { c.lookPaths++; return "", os.ErrNotExist }
	swapVar(t, &toolLookPathFn, countLook)

	swapVar(t, &mintakaVersionFn, func() (string, error) { c.subproc++; return "", nil })
	// Required-tool version resolution is the subprocess seam most at
	// risk of drifting onto the hot path. It is counted here so a change that
	// drags range verification onto the cache-hit path fails this budget rather
	// than quietly costing a subprocess per tool on every golem invocation.
	swapVar(t, &toolVersionFn, func(context.Context, string, string) (string, error) {
		c.subproc++
		return "", nil
	})
	swapVar(t, &pluginDiscoverFn, func(string) ([]*plugin.DiscoveredPlugin, error) { c.subproc++; return nil, nil })

	swapVar(t, &mkdirAllFn, func(string, os.FileMode) error { c.fsWrites++; return nil })
	swapVar(t, &writeFileFn, func(string, []byte, os.FileMode) error { c.fsWrites++; return nil })
}

// TestRun_CacheHitBudget is the behavioral perf guard: a fresh-stamp Run does
// exactly 1 stamp read, 0 stat, 0 subprocess, 0 PATH-resolution, 0 environment
// and 0 filesystem-write calls, and never invokes the composed check.
func TestRun_CacheHitBudget(t *testing.T) {
	neutralizeEnv(t)
	dir := t.TempDir()
	if err := WriteStamp(dir, Scope{}); err != nil {
		t.Fatalf("WriteStamp: %v", err)
	}

	// Install counters AFTER seeding the stamp so only the Run path is measured.
	var c budgetCounters
	installBudgetCounters(t, &c)

	err := Run(Options{
		ConfigDir: dir,
		TTL:       24 * time.Hour,
		Check:     func() error { c.checkRan++; return nil },
	})
	if err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}

	if c.reads != 1 {
		t.Errorf("cache-hit stamp reads = %d, want exactly 1 (the stamp freshness check)", c.reads)
	}
	if c.stats != 0 {
		t.Errorf("cache-hit stat calls = %d, want 0: freshness must come from the stamp's content", c.stats)
	}
	if c.checkRan != 0 {
		t.Errorf("composed check ran %d times on a cache hit, want 0", c.checkRan)
	}
	if c.lookPaths != 0 {
		t.Errorf("PATH-resolution calls = %d, want 0 on a cache hit", c.lookPaths)
	}
	if c.subproc != 0 {
		t.Errorf("subprocess calls = %d, want 0 on a cache hit", c.subproc)
	}
	if c.fsWrites != 0 {
		t.Errorf("filesystem writes = %d, want 0 on a cache hit", c.fsWrites)
	}
}

// TestIsFresh_SingleRead pins the primitive the budget rests on: one IsFresh
// call performs exactly one stamp read and no other seam call.
func TestIsFresh_SingleRead(t *testing.T) {
	neutralizeEnv(t)
	dir := t.TempDir()
	if err := WriteStamp(dir, Scope{}); err != nil {
		t.Fatalf("WriteStamp: %v", err)
	}

	var c budgetCounters
	installBudgetCounters(t, &c)

	if !IsFresh(dir, 24*time.Hour, Scope{}) {
		t.Fatal("IsFresh = false for a freshly written stamp, want true")
	}
	if c.reads != 1 {
		t.Errorf("IsFresh stamp reads = %d, want exactly 1", c.reads)
	}
	if c.stats != 0 || c.subproc != 0 || c.lookPaths != 0 || c.fsWrites != 0 {
		t.Errorf("IsFresh touched forbidden seams: stats=%d subproc=%d lookPaths=%d fsWrites=%d",
			c.stats, c.subproc, c.lookPaths, c.fsWrites)
	}
}

// BenchmarkPreflightCacheHit tracks the cache-hit cost. It is not a wall-clock
// gate (flaky in CI); it reports allocations for tracking and asserts the path
// stays exec-, PATH- and write-free across the whole run.
func BenchmarkPreflightCacheHit(b *testing.B) {
	dir := b.TempDir()
	if err := WriteStamp(dir, Scope{}); err != nil {
		b.Fatalf("WriteStamp: %v", err)
	}

	// Force the skip inputs empty and count any forbidden seam call. swapVar
	// needs *testing.T, so save/restore manually for the benchmark.
	origSkip, origGetenv := skipFlag, getenvFn
	origLook, origMintaka, origToolVersion := toolLookPathFn, mintakaVersionFn, toolVersionFn
	origWrite := writeFileFn
	defer func() {
		skipFlag, getenvFn = origSkip, origGetenv
		toolLookPathFn, mintakaVersionFn, toolVersionFn = origLook, origMintaka, origToolVersion
		writeFileFn = origWrite
	}()

	skipFlag = false
	getenvFn = func(string) string { return "" }

	var forbidden int
	toolLookPathFn = func(string) (string, error) { forbidden++; return "", os.ErrNotExist }
	mintakaVersionFn = func() (string, error) { forbidden++; return "", nil }
	toolVersionFn = func(context.Context, string, string) (string, error) { forbidden++; return "", nil }
	writeFileFn = func(string, []byte, os.FileMode) error { forbidden++; return nil }

	checkRan := 0
	opts := Options{ConfigDir: dir, TTL: 24 * time.Hour, Check: func() error { checkRan++; return nil }}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := Run(opts); err != nil {
			b.Fatalf("Run = %v, want nil", err)
		}
	}
	b.StopTimer()

	if checkRan != 0 || forbidden != 0 {
		b.Fatalf("cache-hit benchmark was not side-effect free: check=%d forbidden=%d", checkRan, forbidden)
	}
}
