package preflight

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

// neutralizeEnv stubs skip inputs so Run tests are deterministic regardless
// of the ambient environment (GOLEM_SKIP_PREFLIGHT must not be assumed
// absent — we force it to empty via the seam instead).
func neutralizeEnv(t *testing.T) {
	t.Helper()
	swapVar(t, &skipFlag, false)
	swapVar(t, &getenvFn, func(string) string { return "" })
}

// TestRun_SkipShortCircuits pins every form of the bypass: the check does not
// run, the warning is printed, and no success stamp is written. A bypass that
// stamped would stretch a one-off --skip-preflight into a cache hit for every
// command inside the TTL, all of which would then skip the gate without a
// warning.
func TestRun_SkipShortCircuits(t *testing.T) {
	tests := []struct {
		name string
		flag bool
		env  string
	}{
		{name: "--skip-preflight", flag: true},
		{name: SkipEnvVar + "=1", env: "1"},
		{name: SkipEnvVar + "=true", env: "true"},
		{name: SkipEnvVar + "=yes", env: "yes"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			swapVar(t, &getenvFn, func(key string) string {
				if key == SkipEnvVar {
					return tc.env
				}
				return ""
			})
			swapVar(t, &skipFlag, tc.flag)
			dir := t.TempDir()

			var stderr bytes.Buffer
			called := false
			err := Run(Options{
				ConfigDir: dir,
				Check:     func() error { called = true; return nil },
				Stderr:    &stderr,
			})
			if err != nil {
				t.Fatalf("Run = %v, want nil", err)
			}
			if called {
				t.Error("Check ran despite skip")
			}
			if stderr.Len() == 0 {
				t.Error("expected a bypass warning on stderr")
			}
			assertNoStamp(t, dir)
		})
	}
}

// assertNoStamp fails when dir holds a success stamp, or when anything in dir
// would be taken as a fresh one.
func assertNoStamp(t *testing.T, dir string) {
	t.Helper()
	if _, err := os.Stat(StampPath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stat %s = %v, want not-exist: a bypassed run must write no stamp", StampPath(dir), err)
	}
	if IsFresh(dir, DefaultTTL, Scope{}) {
		t.Error("a bypassed run left a stamp the next run would take as a cache hit")
	}
}

func TestRun_CacheHitIsNoOp(t *testing.T) {
	neutralizeEnv(t)
	dir := t.TempDir()
	fixed := time.Date(2026, 3, 3, 3, 3, 3, 0, time.UTC)
	swapVar(t, &timeNowFn, func() time.Time { return fixed })
	if err := WriteStamp(dir, Scope{}); err != nil {
		t.Fatalf("WriteStamp: %v", err)
	}

	err := Run(Options{
		ConfigDir: dir,
		TTL:       24 * time.Hour,
		Check: func() error {
			t.Fatal("Check ran on a cache hit (no exec/subprocess allowed)")
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
}

func TestRun_DefaultTTLUsedWhenUnset(t *testing.T) {
	neutralizeEnv(t)
	dir := t.TempDir()
	base := time.Date(2026, 4, 4, 4, 4, 4, 0, time.UTC)
	// Stamp written 1h ago: fresh under the 24h default even though TTL is 0.
	swapVar(t, &timeNowFn, func() time.Time { return base.Add(-time.Hour) })
	if err := WriteStamp(dir, Scope{}); err != nil {
		t.Fatalf("WriteStamp: %v", err)
	}
	swapVar(t, &timeNowFn, func() time.Time { return base })

	err := Run(Options{
		ConfigDir: dir,
		Check:     func() error { t.Fatal("Check ran; default TTL not applied"); return nil },
	})
	if err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
}

func TestRun_SuccessWritesStamp(t *testing.T) {
	neutralizeEnv(t)
	dir := t.TempDir()
	fixed := time.Date(2026, 5, 5, 5, 5, 5, 0, time.UTC)
	swapVar(t, &timeNowFn, func() time.Time { return fixed })

	called := false
	err := Run(Options{
		ConfigDir: dir,
		Check:     func() error { called = true; return nil },
	})
	if err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
	if !called {
		t.Error("Check did not run on a cache miss")
	}
	if !IsFresh(dir, 24*time.Hour, Scope{}) {
		t.Error("expected a fresh stamp after a successful run")
	}
}

func TestRun_NilCheckWritesStamp(t *testing.T) {
	neutralizeEnv(t)
	dir := t.TempDir()
	fixed := time.Date(2026, 7, 7, 7, 7, 7, 0, time.UTC)
	swapVar(t, &timeNowFn, func() time.Time { return fixed })

	if err := Run(Options{ConfigDir: dir}); err != nil {
		t.Fatalf("Run = %v, want nil", err)
	}
	if !IsFresh(dir, 24*time.Hour, Scope{}) {
		t.Error("expected a fresh stamp after a nil-Check no-op run")
	}
}

func TestRun_StampWriteFailureWarns(t *testing.T) {
	neutralizeEnv(t)
	swapVar(t, &writeFileFn, func(string, []byte, os.FileMode) error {
		return errors.New("disk full")
	})

	var stderr bytes.Buffer
	err := Run(Options{ConfigDir: t.TempDir(), Stderr: &stderr})
	if err != nil {
		t.Fatalf("Run = %v, want nil (stamp failure is non-fatal)", err)
	}
	if stderr.Len() == 0 {
		t.Error("expected a warning when the stamp cannot be written")
	}
}

// assertCheckOutcome asserts which of a check's three outcomes err is: nil (every
// requirement verified), a hard failure (wantErr), or a tolerated
// warn-and-continue (wantTolerated) that lets the run proceed without a stamp.
// The last two must never be confused: a hard failure reported as tolerated
// would let CI continue past it.
func assertCheckOutcome(t *testing.T, err error, wantErr, wantTolerated bool) {
	t.Helper()
	tolerated := errors.Is(err, ErrTolerated)
	switch {
	case wantErr && err == nil:
		t.Fatal("Check() = nil, want a hard failure")
	case wantErr && tolerated:
		t.Fatalf("Check() = %v, want a hard failure, not a tolerated outcome", err)
	case wantTolerated && !tolerated:
		t.Fatalf("Check() = %v, want a tolerated outcome (continue, no stamp)", err)
	case !wantErr && !wantTolerated && err != nil:
		t.Fatalf("Check() = %v, want nil", err)
	}
}

// TestRun_ToleratedOutcome pins this: a check that warned and let
// the run continue must not write the success stamp. Run returns nil so the
// command proceeds, but the next invocation re-checks — so a local "wrong
// version" warning repeats until it is fixed instead of falling silent for 24h.
func TestRun_ToleratedOutcome(t *testing.T) {
	tests := []struct {
		name      string
		check     CheckFunc
		wantErr   bool
		wantStamp bool
	}{
		{name: "verified check stamps", check: func() error { return nil }, wantStamp: true},
		{name: "tolerated check continues without a stamp",
			check: func() error { return fmt.Errorf("%w: helm at the wrong version", ErrTolerated) }},
		{name: "joined tolerated outcomes continue without a stamp",
			check: RunAll(
				func() error { return fmt.Errorf("%w: a", ErrTolerated) },
				func() error { return fmt.Errorf("%w: b", ErrTolerated) },
			)},
		{name: "hard failure fails and does not stamp",
			check: func() error { return errors.New("boom") }, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			neutralizeEnv(t)
			dir := t.TempDir()
			fixed := time.Date(2026, 9, 9, 9, 9, 9, 0, time.UTC)
			swapVar(t, &timeNowFn, func() time.Time { return fixed })

			calls := runTwice(t, dir, tc.check, tc.wantErr)

			if got := IsFresh(dir, 24*time.Hour, Scope{}); got != tc.wantStamp {
				t.Errorf("stamp fresh = %v, want %v", got, tc.wantStamp)
			}
			wantCalls := 2
			if tc.wantStamp {
				wantCalls = 1
			}
			if calls != wantCalls {
				t.Errorf("Check ran %d times over two runs, want %d", calls, wantCalls)
			}
		})
	}
}

// runTwice runs check through Run twice against dir and returns how many times
// the check actually ran, so a cache hit on the second run is observable.
func runTwice(t *testing.T, dir string, check CheckFunc, wantErr bool) int {
	t.Helper()
	calls := 0
	counted := func() error { calls++; return check() }
	for i := 0; i < 2; i++ {
		if err := Run(Options{ConfigDir: dir, Check: counted}); (err != nil) != wantErr {
			t.Fatalf("Run #%d = %v, wantErr %v", i+1, err, wantErr)
		}
	}
	return calls
}

// TestRunAll pins the composition contract: checks run in order, a hard failure
// stops the sequence and is returned un-joined, and tolerated outcomes let the
// remaining checks run and are returned together.
func TestRunAll(t *testing.T) {
	hard := errors.New("hard")
	tolA := fmt.Errorf("%w: a", ErrTolerated)
	tolB := fmt.Errorf("%w: b", ErrTolerated)
	tests := []struct {
		name          string
		results       []error
		wantRan       int
		wantHard      bool
		wantTolerated []error
	}{
		{name: "all verified", results: []error{nil, nil}, wantRan: 2},
		{name: "tolerated does not stop the sequence", results: []error{tolA, nil, tolB}, wantRan: 3,
			wantTolerated: []error{tolA, tolB}},
		{name: "hard failure stops the sequence", results: []error{nil, hard, nil}, wantRan: 2, wantHard: true},
		{name: "hard failure after a tolerated one wins", results: []error{tolA, hard, nil}, wantRan: 2,
			wantHard: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ran := 0
			checks := make([]CheckFunc, 0, len(tc.results))
			for _, r := range tc.results {
				checks = append(checks, func() error { ran++; return r })
			}
			err := RunAll(checks...)()

			if ran != tc.wantRan {
				t.Errorf("ran %d checks, want %d", ran, tc.wantRan)
			}
			assertCheckOutcome(t, err, tc.wantHard, len(tc.wantTolerated) > 0)
			if tc.wantHard && err != hard {
				t.Errorf("RunAll() = %v, want the hard failure returned as-is", err)
			}
			assertIncludesAll(t, err, tc.wantTolerated)
		})
	}
}

// assertIncludesAll checks that err wraps every error in want.
func assertIncludesAll(t *testing.T, err error, want []error) {
	t.Helper()
	for _, w := range want {
		if !errors.Is(err, w) {
			t.Errorf("RunAll() = %v, want it to include %v", err, w)
		}
	}
}

func TestRun_FailureLeavesNoStampAndRechecks(t *testing.T) {
	neutralizeEnv(t)
	dir := t.TempDir()
	fixed := time.Date(2026, 8, 8, 8, 8, 8, 0, time.UTC)
	swapVar(t, &timeNowFn, func() time.Time { return fixed })

	boom := errors.New("check failed")
	calls := 0
	check := func() error { calls++; return boom }

	if err := Run(Options{ConfigDir: dir, Check: check}); !errors.Is(err, boom) {
		t.Fatalf("Run = %v, want %v", err, boom)
	}
	if IsFresh(dir, 24*time.Hour, Scope{}) {
		t.Error("a failed run must not leave a stamp")
	}

	// The next invocation must re-check because no stamp was written.
	if err := Run(Options{ConfigDir: dir, Check: check}); !errors.Is(err, boom) {
		t.Fatalf("second Run = %v, want %v", err, boom)
	}
	if calls != 2 {
		t.Errorf("Check ran %d times, want 2 (re-check after failure)", calls)
	}
}
