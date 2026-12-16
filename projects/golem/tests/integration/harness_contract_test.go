//go:build integration && linux

package integration

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

// This file tests the test harnesses themselves.
//
// Every other file in this tree asserts something about golem. This one
// asserts something about the suites: that a tier which cannot run refuses to
// report success. That property is invisible to every other test, because every
// other test only ever executes in a correctly configured run — the one state in
// which a fail-open harness and a fail-closed harness are indistinguishable.
//
// It is deliberately a subprocess test. The property under test is "what exit
// code does `go test` produce for this package", and a TestMain cannot observe
// its own process exit. Calling the resolver directly would test the resolver,
// not the wiring, and the wiring is exactly what was missing: golden had a
// correct resolver and the other two suites did not call anything at all.

// harnessSuite names a test tier and a cheap test within it. The selected test
// is used only by the positive case, where the point is to prove that a real
// test body executed rather than that the process merely exited 0.
//
// Each selected test is chosen for being self-contained: TestCommandTimeout and
// TestNormalizeGoldenActionRefs are pure functions needing neither docker nor a
// registry, and TestVersion only execs the binary. A positive case that needed
// an image would skip on a runner without one, which would reintroduce the very
// ambiguity this file exists to remove.
type harnessSuite struct {
	name         string // suite name, as it appears in the misconfiguration message
	tag          string // build tag gating the suite
	pkg          string // package pattern, relative to the module root
	selectedTest string // a cheap test used to prove the suite actually ran
}

var harnessSuites = []harnessSuite{
	// The integration package itself, not ./tests/integration/...: the
	// docsagreement subpackage deliberately needs no binary, so it has no
	// GOLEM_BIN contract to test and would report "no tests to run" here.
	{name: "integration", tag: "integration", pkg: "./tests/integration/", selectedTest: "TestVersion"},
	{name: "e2e", tag: "e2e", pkg: "./tests/e2e/...", selectedTest: "TestCommandTimeout"},
	// golden is the control. It already behaved correctly before this contract
	// was written, so a run in which the golden rows fail is a broken instrument
	// rather than a real finding — it discriminates the test from its subject.
	{name: "golden", tag: "golden", pkg: "./tests/golden/...", selectedTest: "TestNormalizeGoldenActionRefs"},
}

// harnessCase is one value of GOLEM_BIN and the diagnosis it must produce.
//
// wantMsg is a *specific* substring, never merely "some error". A misconfigured
// suite and a suite that failed to compile both exit non-zero, so asserting only
// on the exit code would let a compile break masquerade as a passing contract
// test — the precise failure mode this file was written to eliminate, reproduced
// one level up.
type harnessCase struct {
	name    string
	value   string
	present bool
	wantRun bool   // the suite is expected to run its tests
	wantMsg string // required substring of the suite's own output
}

// TestSuiteHarnessRefusesUnusableGolemBin pins the contract stated in
// docs/content/docs/development/testing.md: a suite whose binary under test is
// missing or unusable fails the package instead of printing "ok".
//
// A suite that skips itself still exits 0, which makes an inert run
// indistinguishable from a passing one at the only signal CI consumes.
func TestSuiteHarnessRefusesUnusableGolemBin(t *testing.T) {
	t.Parallel()

	root := moduleRoot(t)
	cases := harnessCases(t)

	for _, suite := range harnessSuites {
		t.Run(suite.name, func(t *testing.T) {
			t.Parallel()
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					out, code := runSuite(t, root, suite, tc)
					if tc.wantRun {
						assertSuiteRan(t, suite, out, code)
						return
					}
					assertSuiteRefused(t, suite, tc, out, code)
				})
			}
		})
	}
}

// harnessCases builds the GOLEM_BIN values to exercise. Each fixture lives in
// the test's own temporary directory, so a failing-first run of this file
// touches nothing outside it.
//
// The non-executable fixture is meaningful even though CI runs as uid 0, where
// permission bits deny nothing: the harness inspects the file mode rather than
// calling access(2), so a 0o644 file is rejected for root too.
func harnessCases(t *testing.T) []harnessCase {
	t.Helper()
	dir := t.TempDir()

	plain := filepath.Join(dir, "not-executable")
	if err := os.WriteFile(plain, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatalf("write non-executable fixture: %v", err)
	}

	return []harnessCase{
		{name: "unset", present: false, wantMsg: "GOLEM_BIN is not set"},
		// Distinct from unset on purpose. An empty value means an expansion
		// produced nothing (GOLEM_BIN=${SOME_UNSET_VAR}/golem), which is a
		// different mistake with a different fix from never having set it.
		{name: "set but empty", value: "", present: true, wantMsg: "GOLEM_BIN is set but empty"},
		{
			name:    "path that does not exist",
			value:   filepath.Join(dir, "absent", "gol"),
			present: true,
			wantMsg: "does not exist or is not readable",
		},
		{name: "directory", value: dir, present: true, wantMsg: "is a directory"},
		{name: "non-executable file", value: plain, present: true, wantMsg: "is not executable"},
		{name: "valid binary", value: golemBin, present: true, wantRun: true},
	}
}

// runSuite invokes `go test` for one suite with one GOLEM_BIN value and returns
// its combined output and exit code.
//
// The positive case selects a real test and passes -v; the negative cases select
// nothing, because their subject is TestMain, which runs before any -run filter
// is applied. Selecting nothing also keeps this file from recursively spawning
// itself when the suite under test is tests/integration.
func runSuite(t *testing.T, root string, suite harnessSuite, tc harnessCase) (string, int) {
	t.Helper()

	selector := "^$"
	args := []string{"test", "-count=1", "-tags=" + suite.tag}
	if tc.wantRun {
		selector = "^" + suite.selectedTest + "$"
		args = append(args, "-v")
	}
	args = append(args, "-run", selector, suite.pkg)

	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Env = suiteEnv(tc)

	// The e2e suite's TestMain fail-closes when no build image is present.
	// This contract test drives that suite only to exercise the GOLEM_BIN
	// resolver and a docker-free selected test (TestCommandTimeout), and the
	// integration job that runs this file carries no e2e image — so its positive
	// case would trip the image gate and exit non-zero for a reason unrelated to
	// the GOLEM_BIN contract under test. Opt into the documented empty-run escape
	// hatch for this deliberately imageless meta-run. The real e2e job sets nothing
	// here and keeps failing closed, so the fail-closed guarantee is unweakened.
	if suite.tag == "e2e" {
		cmd.Env = append(cmd.Env, harness.EnvAllowNoImage+"=1")
	}

	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		// A non-ExitError means go itself could not be started, which is a fault
		// in this test rather than a finding about the suite.
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("running %s suite: %v\n%s", suite.name, err, out)
		}
		code = exitErr.ExitCode()
	}
	return string(out), code
}

// suiteEnv returns the parent environment with GOLEM_BIN removed, then set to
// the case's value when the case wants it present.
//
// HOME is deliberately inherited rather than redirected to a temporary
// directory. The usual reason to redirect it — that a failing-first run executes
// unfixed code which may write to it — does not apply: the negative cases select
// no tests, so no suite body ever runs, and the only thing reaching HOME is the
// Go build cache. Redirecting it would force a full recompile per case.
func suiteEnv(tc harnessCase) []string {
	const key = "GOLEM_BIN="
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, key) {
			env = append(env, kv)
		}
	}
	if tc.present {
		env = append(env, key+tc.value)
	}
	return env
}

// assertSuiteRan checks the positive case: a correctly configured suite exits 0
// AND executes the selected test.
//
// The second half is load-bearing. Asserting only on the exit code would be
// satisfied by a suite that runs nothing and prints "ok" — which is the bug this
// file is about, so an assertion blind to it would be vacuous in exactly the way
// it is meant to detect.
func assertSuiteRan(t *testing.T, suite harnessSuite, out string, code int) {
	t.Helper()
	if code != 0 {
		t.Fatalf("%s suite with a valid GOLEM_BIN exited %d, want 0\n%s", suite.name, code, out)
	}
	if marker := "=== RUN   " + suite.selectedTest; !strings.Contains(out, marker) {
		t.Errorf("%s suite with a valid GOLEM_BIN never ran %s; want %q in output\n%s",
			suite.name, suite.selectedTest, marker, out)
	}
	if strings.Contains(out, "no tests to run") {
		t.Errorf("%s suite with a valid GOLEM_BIN reported no tests to run\n%s", suite.name, out)
	}
}

// assertSuiteRefused checks a negative case: the suite fails the package and
// says specifically what is wrong with GOLEM_BIN.
func assertSuiteRefused(t *testing.T, suite harnessSuite, tc harnessCase, out string, code int) {
	t.Helper()
	if code == 0 {
		t.Errorf("%s suite with GOLEM_BIN %s exited 0; an unusable binary must fail the package, "+
			"not print ok\n%s", suite.name, tc.name, out)
	}
	if !strings.Contains(out, tc.wantMsg) {
		t.Errorf("%s suite with GOLEM_BIN %s did not diagnose the problem; want %q in output\n%s",
			suite.name, tc.name, tc.wantMsg, out)
	}
	if banner := suite.name + " suite misconfigured"; !strings.Contains(out, banner) {
		t.Errorf("%s suite with GOLEM_BIN %s did not name itself; want %q in output\n%s",
			suite.name, tc.name, banner, out)
	}
}

// moduleRoot returns the directory holding go.mod, from which the ./tests/...
// package patterns resolve. It verifies go.mod is actually there so a wrong
// relative path fails here, naming the cause, instead of surfacing as an
// unrelated "matched no packages" from every subprocess.
func moduleRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolving module root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("module root %q has no go.mod: %v", root, err)
	}
	return root
}
