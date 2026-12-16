// Package harness holds the shared preconditions of golem' opt-in test tiers
// (integration, e2e, golden).
//
// It exists because the three suites disagreed about the same question. All
// three exec the binary named by GOLEM_BIN, but golden refused to run without a
// usable one while integration and e2e printed "ok" and exited 0 — running zero
// tests. A suite that skips itself still reports success at the only signal a
// script or a skim-reading human consumes, so an inert run was indistinguishable
// from a passing one.
//
// The remedy is not a better message in three places, it is one place. A
// contract re-implemented per suite is a contract that drifts per suite, and the
// drift is silent precisely because the divergent branch never executes in a
// correctly configured run.
//
// This package carries no build tag on purpose. The suites that use it are all
// gated behind tags, so a tagged home would exclude these rules from the default
// unit run and leave the validation of the validator itself opt-in.
package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// EnvGolemBin names the environment variable holding the path to the golem
// binary under test.
const EnvGolemBin = "GOLEM_BIN"

// executableBits masks the owner/group/other execute bits.
const executableBits = 0o111

// MustResolveGolemBin returns the absolute path to the binary under test, or
// terminates the process with a non-zero status and an actionable diagnosis.
//
// It deliberately does NOT skip. A skipped package still prints "ok" and exits
// 0, which makes an inert suite indistinguishable from a passing one at the only
// signal that scripts and CI actually consume: the exit code. A genuine skip
// (wrong GOOS, or the suite's build tag absent) remains a skip — that is
// enforced by the build constraints on the suite files, not by this function.
//
// suite names the calling tier ("integration", "e2e", "golden") and is used both
// in the failure banner and to build the remediation command, so a developer who
// hits this is told how to fix it rather than merely that it is broken.
func MustResolveGolemBin(suite string) string {
	value, present := os.LookupEnv(EnvGolemBin)
	bin, err := ResolveGolemBin(value, present)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "%s suite misconfigured: %v\n%s", suite, err, UsageHint(suite))
		os.Exit(1)
	}
	return bin
}

// ResolveGolemBin validates a GOLEM_BIN value and returns it as an absolute
// path. The value and its presence are passed in rather than read from the
// environment so every failure path is testable without mutating process-wide
// state, which would race with the suites' parallel cases.
//
// present distinguishes an unset variable from one set to the empty string.
// They are different mistakes: unset means the suite was never configured, while
// set-but-empty means something was configured and evaluated to nothing — an
// unexpanded ${VAR} in a workflow, or a shell variable that never got assigned.
// Collapsing them would report the wrong fix for the second.
func ResolveGolemBin(value string, present bool) (string, error) {
	if !present {
		return "", errors.New(EnvGolemBin + " is not set; it must point at a built golem binary")
	}
	if value == "" {
		return "", errors.New(EnvGolemBin + " is set but empty; a variable expansion produced no path")
	}
	abs, err := filepath.Abs(value)
	if err != nil {
		return "", fmt.Errorf("%s %q is not a resolvable path: %w", EnvGolemBin, value, err)
	}
	if err := CheckExecutable(abs); err != nil {
		return "", err
	}
	return abs, nil
}

// CheckExecutable verifies path is a regular file carrying an executable bit.
//
// filepath.Abs does not stat, so without this a typo, a stale path or a failed
// bind-mount reaches the test cases and surfaces as a confusing exec error per
// case instead of one clear message at the point of detection.
//
// The mode is inspected rather than calling access(2) so the check still means
// something under CI's uid 0, for which permission bits deny nothing.
func CheckExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("%s %q does not exist or is not readable "+
			"(wrong path, or a container bind-mount that failed to attach): %w", EnvGolemBin, path, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%s %q is a directory, not a binary", EnvGolemBin, path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s %q is not a regular file (mode %s)", EnvGolemBin, path, info.Mode())
	}
	if info.Mode().Perm()&executableBits == 0 {
		return fmt.Errorf("%s %q is not executable (mode %s)", EnvGolemBin, path, info.Mode().Perm())
	}
	return nil
}

// UsageHint returns the remediation appended to every misconfiguration message,
// so the reader is told how to supply what is missing, not merely that it is
// missing.
//
// The -count=1 is load-bearing, not decoration. These suites exercise the binary
// named by GOLEM_BIN by exec'ing it, and a subprocess's reads are invisible to
// the parent's cache accounting: `go test` keys on the package's own Go inputs
// and on the GOLEM_BIN *value*, never on the bytes at that path. Since the hint
// rebuilds the binary to a fixed path, the value is unchanged, so a cached pass
// describing the previous binary would be served for the new one. Without the
// flag the rebuild in this very command is silently ignored. Do not remove it.
func UsageHint(suite string) string {
	out := "/tmp/golem-" + suite
	return fmt.Sprintf("\nto run the %s suite:\n"+
		"  go build -o %s ./ && %s=%s go test -count=1 -tags %s ./tests/%s/...\n",
		suite, out, EnvGolemBin, out, suite, suite)
}
