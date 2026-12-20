package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// preflight_stamp_scope_test.go covers stamp scoping at the command layer, through
// the REAL [preflight.Run] and the REAL on-disk stamp — preflightRunFn is
// deliberately NOT stubbed here (only wrapped, to observe a cache miss),
// because the defect lives in the composition of the cache with the operation
// scoping and a stubbed cache cannot exhibit it.
//
// The defect: the success stamp was a bare timestamp with nowhere to record
// what had been verified, so a command scoped to no operations at all
// (`plugin list`, `config remote list` — correctly scoped to `{}`)
// wrote the same global stamp as a command that had verified every required
// tool. Every later command inside the TTL took the hit and skipped the entire
// gate: tool ranges, the semver plugin and plugins.
//
// The property these tests pin is one-directional: a stamp may satisfy a later
// command only when that command's operations are a SUBSET of what the stamped
// run actually verified, under a policy at least as strict, from the same CLI
// build and the same requirement table (toolreq.Digest).

// isolateGateEnv makes a preflight gate test disposable. The failing-first run
// of every test in this file executes the UNFIXED gate, so nothing it can reach
// may be a real user directory: $HOME and $XDG_CONFIG_HOME are redirected to
// throwaway dirs and the redirection is asserted, and the bypass env var is
// cleared so a developer's shell cannot turn the gate under test off.
func isolateGateEnv(t *testing.T) {
	t.Helper()

	home := t.TempDir()
	cfg := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("GOLEM_SKIP_PREFLIGHT", "")

	if got := os.Getenv("HOME"); got != home {
		t.Fatalf("HOME redirection did not take: HOME = %q, want %q", got, home)
	}
	if got, err := os.UserHomeDir(); err != nil || got != home {
		t.Fatalf("os.UserHomeDir() = %q, %v; want %q — the test would write to a real home", got, err, home)
	}
	if got := os.Getenv("XDG_CONFIG_HOME"); got != cfg {
		t.Fatalf("XDG_CONFIG_HOME redirection did not take: %q, want %q", got, cfg)
	}
	if preflight.SkipRequested() {
		t.Fatal("GOLEM_SKIP_PREFLIGHT is still active; the gate under test would not run at all")
	}
}

// gateRun is one invocation of runPreflight against a shared config dir.
type gateRun struct {
	// path is the command path, e.g. "build charts". It selects the
	// operation scope via commandOperations.
	path string
	// ci selects the strict (CI) or permissive (local) policy.
	ci bool
	// cliVersion overrides the CLI build identity for this invocation. Empty
	// leaves it untouched.
	cliVersion string
	// ttl is the cache TTL for this invocation. Zero means one hour.
	ttl time.Duration
	// pluginDir is the plugin directory of this invocation. Empty means one
	// with no plugin in it.
	pluginDir string
	// toolErr, when non-nil, is what the scoped required-tool check returns.
	toolErr error
	// semverErr and pluginErr are what the semver and plugin checks return.
	semverErr error
	pluginErr error
}

// gateObservation records what a single gateRun actually executed.
type gateObservation struct {
	// checkRan is true when the composed check was entered at all, i.e. the
	// gate did NOT take a cache hit.
	checkRan bool
	// toolRan is true when the scoped required-tool check executed.
	toolRan bool
	// toolOps is the operation scope that check was given.
	toolOps []toolreq.Operation
	// semverRan and pluginRan record which of the later checks executed.
	semverRan bool
	pluginRan bool
	// err is what runPreflight returned.
	err error
}

// runGate executes one runPreflight against dir with every external effect
// stubbed except the success cache, which is real and on disk: preflightRunFn
// is the REAL preflight.Run, wrapped only to observe whether the composed
// check was entered.
func runGate(t *testing.T, dir string, r gateRun) gateObservation {
	t.Helper()

	stubPreflightSeams(t)
	swapFunc(t, &configDirFn, func() string { return dir })
	if r.pluginDir != "" {
		swapFunc(t, &pluginDirFn, func() string { return r.pluginDir })
	}
	swapFunc(t, &isCIFn, func() bool { return r.ci })
	ttl := r.ttl
	if ttl == 0 {
		ttl = time.Hour
	}
	swapFunc(t, &preflightCacheTTLFn, func() time.Duration { return ttl })
	if r.cliVersion != "" {
		swapFunc(t, &Version, r.cliVersion)
	}

	var obs gateObservation
	swapFunc(t, &preflightRunFn, func(opts preflight.Options) error {
		check := opts.Check
		opts.Check = func() error {
			obs.checkRan = true
			return check()
		}
		return preflight.Run(opts)
	})
	swapFunc(t, &toolCheckFn, func(_ bool, ops []toolreq.Operation, _ io.Writer) error {
		obs.toolRan = true
		obs.toolOps = ops
		return r.toolErr
	})
	swapFunc(t, &semverCheckFn, func(bool, bool, string, io.Writer) error { obs.semverRan = true; return r.semverErr })
	swapFunc(t, &pluginCheckFn, func(bool, string, string, io.Writer) error { obs.pluginRan = true; return r.pluginErr })

	obs.err = runPreflight(cmdAtPath(r.path))
	return obs
}

// TestRunPreflight_ZeroOperationStampDoesNotVouchForAToolCheckingCommand is
// the defect reduced to its smallest form, and the assertion is on the SPECIFIC
// failure: after `plugin list` — a command that verifies zero tools — the next
// `build charts` must reach the required-tool check and surface that check's
// own error, not exit 0 on a cache hit.
func TestRunPreflight_ZeroOperationStampDoesNotVouchForAToolCheckingCommand(t *testing.T) {
	isolateGateEnv(t)
	dir := t.TempDir()

	first := runGate(t, dir, gateRun{path: "plugin list", ci: true})
	if first.err != nil {
		t.Fatalf("`plugin list` returned %v, want nil — it needs no tools and must pass", first.err)
	}
	if first.toolRan {
		t.Fatal("`plugin list` must not run the required-tool check: it is scoped to no operations")
	}
	if _, err := os.Stat(preflight.StampPath(dir)); err != nil {
		t.Fatalf("no stamp written by the first run (%v); the sequence under test never happens", err)
	}

	mismatch := errors.New("required tool outside its supported range: helm is 5.0.0 but this CLI supports >=3.16.3 <5")
	second := runGate(t, dir, gateRun{path: "build charts", ci: true, toolErr: mismatch})

	if !second.toolRan {
		t.Error("`build charts` took a cache hit on a stamp written by a command that verified zero tools: " +
			"the required-tool check never ran")
	}
	if !errors.Is(second.err, mismatch) {
		t.Errorf("runPreflight(`build charts`) = %v, want the tool check's own error %v", second.err, mismatch)
	}
}

// TestRunPreflight_SwappedSemverPluginReverifies keys a stamp to the semver
// plugin it verified: another version, or none, re-runs the check for a command
// that resolves a version, and only for such a command.
func TestRunPreflight_SwappedSemverPluginReverifies(t *testing.T) {
	first := installStandInSemver(t, "1.0.0")
	tests := []struct {
		name, path, pluginDir string
		wantVerify            bool
	}{
		{name: "same plugin takes the hit", path: "build go", pluginDir: first},
		{name: "another version re-verifies", path: "build go",
			pluginDir: installStandInSemver(t, "1.1.0"), wantVerify: true},
		{name: "a removed plugin re-verifies", path: "build go", pluginDir: t.TempDir(), wantVerify: true},
		{name: "a command resolving no version takes the hit", path: "test", pluginDir: t.TempDir()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			seed := "build go"
			if tt.path == "test" {
				// `test` is covered only by a stamp that verified OpTest.
				seed = tt.path
			}
			runGate(t, dir, gateRun{path: seed, pluginDir: first})
			got := runGate(t, dir, gateRun{path: tt.path, pluginDir: tt.pluginDir})
			if got.checkRan != tt.wantVerify {
				t.Errorf("check ran = %t, want %t", got.checkRan, tt.wantVerify)
			}
		})
	}
}

// TestRunPreflight_ScopedStampNeighbourhood walks the whole cache-hit
// neighbourhood: what must still hit (so the fix does not destroy the cache
// it exists for) and what must re-verify.
func TestRunPreflight_ScopedStampNeighbourhood(t *testing.T) {
	tests := []struct {
		name string
		// seed establishes the stamp: a first gate run, optionally followed
		// by a mutation of the stamp on disk.
		seed   gateRun
		mutate func(t *testing.T, path string)
		// then is the invocation under test.
		then gateRun
		// wantVerify is the crux: must the gate re-run for `then`?
		wantVerify bool
		// why explains what a failure means, so the message names the defect
		// rather than restating the booleans.
		why string
	}{
		{
			name:       "identical scope still takes the cache hit",
			seed:       gateRun{path: "build charts", ci: true},
			then:       gateRun{path: "build charts", ci: true},
			wantVerify: false,
			why:        "the success cache must survive the fix for the command that wrote it",
		},
		{
			name:       "narrower stamp does not vouch for a wider command",
			seed:       gateRun{path: "repo-version", ci: true},
			then:       gateRun{path: "build charts", ci: true},
			wantVerify: true,
			why:        "a run that verified only the semver plugin must not vouch for task",
		},
		{
			name:       "wider stamp legitimately covers a narrower command",
			seed:       gateRun{path: "build charts", ci: true},
			then:       gateRun{path: "repo-version", ci: true},
			wantVerify: false,
			why:        "everything repo-version needs was verified by the stamped run, so a hit is honest",
		},
		{
			name:       "scopes disjoint but for OpVersion re-verify",
			seed:       gateRun{path: "build go", ci: true},
			then:       gateRun{path: "build sbom", ci: true},
			wantVerify: true,
			why: "this is the live CI instance: `build projects` stamped and `build sbom --repo` hit, " +
				"so syft — the tool producing the SBOM — was never verified",
		},
		{
			name:       "an expired stamp re-verifies",
			seed:       gateRun{path: "build charts", ci: true},
			mutate:     func(t *testing.T, _ string) { t.Helper(); time.Sleep(5 * time.Millisecond) },
			then:       gateRun{path: "build charts", ci: true, ttl: time.Millisecond},
			wantVerify: true,
			why:        "the TTL must still expire a stamp of an otherwise matching scope",
		},
		{
			name:       "a stamp from a different gol build re-verifies",
			seed:       gateRun{path: "build charts", ci: true, cliVersion: "5.0.1-alpha.1.habcdef0"},
			then:       gateRun{path: "build charts", ci: true, cliVersion: "5.1.0-alpha.9.h1234567"},
			wantVerify: true,
			why: "a different CLI build carries different requirement ranges and different checks, " +
				"so its stamp says nothing about this one",
		},
		{
			name:       "an unparseable stamp re-verifies",
			seed:       gateRun{path: "build charts", ci: true},
			mutate:     corruptStamp,
			then:       gateRun{path: "build charts", ci: true},
			wantVerify: true,
			why:        "a stamp that cannot be read is not evidence that anything passed",
		},
		{
			name:       "a stamp recording only an operation this CLI no longer has re-verifies",
			seed:       gateRun{path: "build charts", ci: true},
			mutate:     setStampField("operations", []string{"frobnicate"}),
			then:       gateRun{path: "build charts", ci: true},
			wantVerify: true,
			why:        "a retired operation name can vouch for nothing that exists today",
		},
		{
			name:       "a stamp from a different requirement table re-verifies",
			seed:       gateRun{path: "build charts", ci: true},
			mutate:     setStampField("requirementsDigest", "sha256:0000000000000000000000000000000000000000000000000000000000000000"),
			then:       gateRun{path: "build charts", ci: true},
			wantVerify: true,
			why:        "the ranges themselves changed, so what the stamped run verified is no longer what is required",
		},
		{
			name:       "a permissive local stamp does not satisfy the strict CI gate",
			seed:       gateRun{path: "build charts", ci: false},
			then:       gateRun{path: "build charts", ci: true},
			wantVerify: true,
			why:        "local tolerates out-of-range tools and CI does not, so a local pass is not a CI pass",
		},
		{
			name:       "a strict CI stamp satisfies a later local run",
			seed:       gateRun{path: "build charts", ci: true},
			then:       gateRun{path: "build charts", ci: false},
			wantVerify: false,
			why:        "the strict policy is a superset of the permissive one",
		},
		{
			name:       "identical scope in local mode still takes the cache hit",
			seed:       gateRun{path: "build charts", ci: false},
			then:       gateRun{path: "build charts", ci: false},
			wantVerify: false,
			why:        "the local hot path must stay a cache hit",
		},
		{
			name:       "a zero-operation stamp does not vouch for a wider command in local mode either",
			seed:       gateRun{path: "config remote list", ci: false},
			then:       gateRun{path: "build charts", ci: false},
			wantVerify: true,
			why:        "the bypass is not CI-specific: locally it silences the out-of-range warning too",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			isolateGateEnv(t)
			dir := t.TempDir()

			if seeded := runGate(t, dir, tc.seed); seeded.err != nil {
				t.Fatalf("seeding run %q returned %v, want nil", tc.seed.path, seeded.err)
			}
			if _, err := os.Stat(preflight.StampPath(dir)); err != nil {
				t.Fatalf("seeding run %q wrote no stamp (%v); the case under test never happens", tc.seed.path, err)
			}
			if tc.mutate != nil {
				tc.mutate(t, preflight.StampPath(dir))
			}

			got := runGate(t, dir, tc.then)
			if got.err != nil {
				t.Fatalf("run under test %q returned %v, want nil", tc.then.path, got.err)
			}
			if got.checkRan != tc.wantVerify {
				t.Errorf("gate re-ran = %v, want %v for %q after %q — %s",
					got.checkRan, tc.wantVerify, tc.then.path, tc.seed.path, tc.why)
			}
		})
	}
}

// corruptStamp replaces the stamp with bytes that are not a stamp in any
// format.
func corruptStamp(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("this is not a preflight stamp\n"), 0o600); err != nil {
		t.Fatalf("corrupt stamp: %v", err)
	}
}

// setStampField returns a mutation that rewrites one field of the JSON stamp,
// leaving every other field exactly as the real gate wrote it — so the case
// isolates that single field.
//
// A stamp that does not parse as a JSON object is left UNTOUCHED on purpose.
// That is the shape of the stamp before stamps were scoped (a bare RFC3339
// timestamp), and leaving it alone makes the failing-first run fail on the
// assertion under test — the gate did not re-run — instead of failing here on
// a parse error, which would prove nothing about the gate.
func setStampField(key string, value any) func(t *testing.T, path string) {
	return func(t *testing.T, path string) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read stamp: %v", err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			return
		}
		if _, ok := doc[key]; !ok {
			t.Fatalf("stamp has no %q field to mutate; fields present: %v", key, stampKeys(doc))
		}
		doc[key] = value
		out, err := json.Marshal(doc)
		if err != nil {
			t.Fatalf("marshal mutated stamp: %v", err)
		}
		if err := os.WriteFile(path, out, 0o600); err != nil {
			t.Fatalf("write mutated stamp: %v", err)
		}
	}
}

// stampKeys renders a stamp's field names for a failure message.
func stampKeys(doc map[string]any) string {
	names := make([]string, 0, len(doc))
	for k := range doc {
		names = append(names, k)
	}
	return strings.Join(names, ",")
}

// TestRunPreflight_ToleratedWarningIsNotStamped covers a tolerated warning at the
// command layer, through the real cache: a local run whose tool check only
// WARNS (a tool outside its range) continues, but writes no stamp, so the
// next run re-checks and the warning repeats instead of falling silent for the
// TTL. Once the environment is fixed the next run stamps and the cache resumes.
func TestRunPreflight_ToleratedWarningIsNotStamped(t *testing.T) {
	isolateGateEnv(t)
	dir := t.TempDir()
	warned := fmt.Errorf("%w: helm is 5.0.0 but this CLI supports >=3.16.3 <5", preflight.ErrTolerated)

	tests := []struct {
		name       string
		toolErr    error
		wantVerify bool
	}{
		{name: "first local run warns and continues", toolErr: warned, wantVerify: true},
		{name: "second local run re-checks and warns again", toolErr: warned, wantVerify: true},
		{name: "fixed environment verifies and stamps", toolErr: nil, wantVerify: true},
		{name: "next run takes the cache hit", toolErr: nil, wantVerify: false},
	}
	for _, tc := range tests {
		obs := runGate(t, dir, gateRun{path: "build charts", ci: false, toolErr: tc.toolErr})
		if obs.err != nil {
			t.Fatalf("%s: runPreflight = %v, want nil (a tolerated warning never fails the command)", tc.name, obs.err)
		}
		if obs.toolRan != tc.wantVerify {
			t.Errorf("%s: tool check ran = %v, want %v", tc.name, obs.toolRan, tc.wantVerify)
		}
	}
}

// TestPreflightScope_DerivedFromTheCheckInputs pins the invariant that makes
// the stamp honest: the Scope a run records must describe exactly the
// check it ran — the operations the tool check was scoped to and the CI
// policy it applied — for the running CLI build.
func TestPreflightScope_DerivedFromTheCheckInputs(t *testing.T) {
	paths := []string{"build go", "build charts", "repo-version", "config remote list", "init"}
	for _, path := range paths {
		for _, ci := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/ci=%t", path, ci), func(t *testing.T) {
				stubPreflightSeams(t)
				swapFunc(t, &isCIFn, func() bool { return ci })
				swapFunc(t, &semverCheckFn, func(bool, bool, string, io.Writer) error { return nil })
				swapFunc(t, &pluginCheckFn, func(bool, string, string, io.Writer) error { return nil })
				checkedOps := []toolreq.Operation{}
				checkedCI := ci
				swapFunc(t, &toolCheckFn, func(gotCI bool, ops []toolreq.Operation, _ io.Writer) error {
					checkedOps, checkedCI = ops, gotCI
					return nil
				})

				cmd := cmdAtPath(path)
				scope := preflightScope(cmd)
				if err := composedPreflightCheck(cmd)(); err != nil {
					t.Fatalf("composed check = %v, want nil", err)
				}

				if !sameOperations(scope.Operations, checkedOps) {
					t.Errorf("scope operations = %v, but the tool check verified %v", scope.Operations, checkedOps)
				}
				if scope.Strict != checkedCI {
					t.Errorf("scope Strict = %t, but the tool check ran with CI = %t", scope.Strict, checkedCI)
				}
				if scope.CLIVersion != Version {
					t.Errorf("scope CLIVersion = %q, want %q", scope.CLIVersion, Version)
				}
			})
		}
	}
}
