package preflight

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// tools_test.go covers the required-tool POLICY: what
// [ToolCheck] does with each verdict in CI and locally, the shared remediation
// hint it prints, and the guarantee that core never installs anything.

// presentSet builds a LookPath seam that resolves only the named binaries (at
// /fake/bin/<name>) and reports every other binary as absent.
func presentSet(present ...string) func(string) (string, error) {
	set := make(map[string]bool, len(present))
	for _, p := range present {
		set[p] = true
	}
	return func(bin string) (string, error) {
		if set[bin] {
			return "/fake/bin/" + bin, nil
		}
		return "", errors.New("not found")
	}
}

// versionSet builds a [toolVersionFn] seam reporting a fixed version per binary,
// so no test ever executes a real tool. A binary absent from the map resolves to
// an error, which the check classifies as unverifiable — tests must be explicit
// about the versions they claim to observe.
func versionSet(versions map[string]string) func(context.Context, string, string) (string, error) {
	return func(_ context.Context, bin, _ string) (string, error) {
		v, ok := versions[bin]
		if !ok {
			return "", fmt.Errorf("no stub version for %q", bin)
		}
		return v, nil
	}
}

// unrecognizedSet wraps a [toolVersionFn] seam so the named binaries fail with a
// [versionUnrecognizedError] — the probe COMPLETED, its output was simply not
// recognised. This is the seam for simulating an upstream output-format change,
// which must be distinguishable from a probe that never ran.
func unrecognizedSet(base func(context.Context, string, string) (string, error),
	binaries ...string,
) func(context.Context, string, string) (string, error) {
	unrecognized := make(map[string]struct{}, len(binaries))
	for _, b := range binaries {
		unrecognized[b] = struct{}{}
	}
	return func(ctx context.Context, bin, path string) (string, error) {
		if _, ok := unrecognized[bin]; ok {
			return "", &versionUnrecognizedError{
				binary:  bin,
				pattern: `(?m)^[ \t]*` + bin + `\b`,
				output:  "Version: {\"semver\":\"9.9.9\"}\n",
				reason:  "no version-shaped token began a line after the tool's marker",
			}
		}
		return base(ctx, bin, path)
	}
}

// rangeTestAtMinimum builds a [toolVersionFn] seam that reports each
// requirement's range minimum, for tests whose subject is PRESENCE: there
// "present" keeps meaning "present and in range".
func rangeTestAtMinimum(reqs []toolreq.Requirement) func(context.Context, string, string) (string, error) {
	versions := make(map[string]string, len(reqs))
	for _, r := range reqs {
		versions[r.Binary] = r.Min
	}
	return versionSet(versions)
}

// rangeTestScope points the requirements seam at the real requirements for
// bins, whatever operations are asked for, and returns them.
func rangeTestScope(t *testing.T, bins ...string) []toolreq.Requirement {
	t.Helper()
	reqs := rangeTestReqs(t, bins...)
	swapVar(t, &requirementsFn, func([]toolreq.Operation) []toolreq.Requirement { return reqs })
	return reqs
}

// rangeTestLinux is the platform the prebuilt tools plugin is published for.
var rangeTestLinux = toolreq.Platform{OS: "linux", Arch: "amd64"}

// rangeTestPolicyCase is one row of the CI × verdict policy matrix.
type rangeTestPolicyCase struct {
	name        string
	ci          bool
	present     []string
	versions    map[string]string
	unrecognize []string

	wantErr       bool // a hard failure
	wantTolerated bool // continue, but write no stamp
	// Each sentinel is asserted in BOTH directions, so a class can never be
	// reported as another class — the misleading-remediation failure being guarded against.
	wantMissingErr      bool
	wantOutOfRangeErr   bool
	wantUnrecognizedErr bool
	// wantHintFor are the binaries whose shared hint must appear, line by line.
	wantHintFor  []string
	wantContains []string
	wantAbsent   []string
	wantSilent   bool
}

// rangeTestInRange reports every fixture tool inside its range.
var rangeTestInRange = map[string]string{"task": "3.52.0", "grype": "v0.115.0+g3ad2f4a", "mintaka": "1.2.0"}

// rangeTestWith returns rangeTestInRange with overrides applied; a "" value
// removes the binary (so its probe fails to complete).
func rangeTestWith(overrides map[string]string) map[string]string {
	out := make(map[string]string, len(rangeTestInRange))
	for k, v := range rangeTestInRange {
		out[k] = v
	}
	for k, v := range overrides {
		if v == "" {
			delete(out, k)
			continue
		}
		out[k] = v
	}
	return out
}

// TestToolCheck_Policy is the CI × verdict matrix over a fixture of task
// (>=3.40.0), grype (>=0.115.0) and mintaka (>=1.2.0).
//
// Locally every finding WARNS with the shared hint and the run continues as a
// tolerated outcome (no stamp). In CI missing, out-of-range and unrecognized are
// hard failures with distinct sentinels and the runner-image line; a probe that
// never completed stays advisory everywhere.
func TestToolCheck_Policy(t *testing.T) {
	all := []string{"task", "grype", "mintaka"}
	tests := []rangeTestPolicyCase{
		{name: "local: all in range is a silent pass", present: all, versions: rangeTestInRange, wantSilent: true},
		{name: "CI: all in range is a silent pass", ci: true, present: all, versions: rangeTestInRange, wantSilent: true},
		{
			name: "local: missing warns with the hint and continues", present: []string{"task", "grype"},
			versions: rangeTestInRange, wantTolerated: true, wantHintFor: []string{"mintaka"},
			wantContains: []string{"1 required tool missing", "• mintaka (supported: >=1.2.0)"},
			wantAbsent:   []string{"outside the supported range", toolreq.CIImageHint, "task", "grype"},
		},
		{
			name: "CI: missing fails fast with the hint and the runner-image line", ci: true,
			present: []string{"task"}, versions: rangeTestInRange, wantErr: true, wantMissingErr: true,
			wantHintFor:  []string{"grype", "mintaka"},
			wantContains: []string{"2 required tools missing in CI", "• grype (supported: >=0.115.0)", toolreq.CIImageHint},
		},
		{
			name: "local: out of range warns, names the resolved copy and is never called missing", present: all,
			versions: rangeTestWith(map[string]string{"grype": "0.100.0"}), wantTolerated: true, wantHintFor: []string{"grype"},
			wantContains: []string{"1 required tool outside the supported range", "• grype 0.100.0 at /fake/bin/grype (supported: >=0.115.0)"},
			wantAbsent:   []string{"missing", toolreq.CIImageHint},
		},
		{
			name: "CI: out of range fails fast", ci: true, present: all,
			versions: rangeTestWith(map[string]string{"mintaka": "0.9.0"}), wantErr: true, wantOutOfRangeErr: true,
			wantHintFor: []string{"mintaka"},
			wantContains: []string{"outside the supported range in CI",
				"mintaka is 0.9.0 but this CLI supports >=1.2.0 (resolved /fake/bin/mintaka)", toolreq.CIImageHint},
			wantAbsent: []string{"missing"},
		},
		{
			name: "local: unrecognized output warns as an unenforced range", present: all,
			versions: rangeTestInRange, unrecognize: []string{"grype"}, wantTolerated: true,
			wantContains: []string{"UNENFORCED", "grype at /fake/bin/grype (supported: >=0.115.0)", "toolVersionProbes"},
			wantAbsent:   []string{"missing", "gol tools install"},
		},
		{
			// An UPSTREAM OUTPUT-FORMAT CHANGE must turn CI RED: the range is no
			// longer enforced, and a control that stopped verifying must not
			// report success where the release is gated.
			name: "CI: unrecognized output fails and names the anchor and raw output", ci: true, present: all,
			versions: rangeTestInRange, unrecognize: []string{"grype"}, wantErr: true, wantUnrecognizedErr: true,
			wantContains: []string{
				"could not be verified in CI", "grype (supported: >=0.115.0, resolved /fake/bin/grype)",
				`pattern (?m)^[ \t]*grype\b did not recognise`, `{\"semver\":\"9.9.9\"}`, "toolVersionProbes",
			},
			wantAbsent: []string{"missing", "outside the supported range"},
		},
		{
			name: "local: unverifiable warns and continues", present: all,
			versions: rangeTestWith(map[string]string{"task": ""}), wantTolerated: true,
			wantContains: []string{"could not run the version probe for 1 required tool; continuing", "task at /fake/bin/task"},
			wantAbsent:   []string{"UNENFORCED", "gol tools install"},
		},
		{
			// A flaky probe must never block a release.
			name: "CI: unverifiable alone is tolerated, not fatal", ci: true, present: all,
			versions: rangeTestWith(map[string]string{"task": ""}), wantTolerated: true,
			wantContains: []string{"could not run the version probe", "continuing"},
			wantAbsent:   []string{"UNENFORCED", toolreq.CIImageHint},
		},
		{
			name: "CI: every fatal class is reported together, unverifiable stays a warning", ci: true,
			present: []string{"task", "grype"}, versions: map[string]string{"task": "3.12.0"}, unrecognize: []string{"grype"},
			wantErr: true, wantMissingErr: true, wantOutOfRangeErr: true, wantUnrecognizedErr: true,
		},
		{
			name: "local: every class warns, none is fatal", present: []string{"task", "grype"},
			versions: map[string]string{"task": "3.12.0"}, unrecognize: []string{"grype"}, wantTolerated: true,
			wantContains: []string{"missing", "outside the supported range", "UNENFORCED"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rangeTestScope(t, all...)
			swapVar(t, &toolLookPathFn, presentSet(tc.present...))
			swapVar(t, &toolVersionFn, unrecognizedSet(versionSet(tc.versions), tc.unrecognize...))

			var stderr bytes.Buffer
			err := ToolCheck{CI: tc.ci, Stderr: &stderr, Platform: rangeTestLinux}.Check()

			rangeTestAssertPolicyErr(t, err, tc)
			rangeTestAssertPolicyOutput(t, stderr.String(), err, tc)
		})
	}
}

// rangeTestAssertPolicyErr asserts the outcome class and every sentinel.
func rangeTestAssertPolicyErr(t *testing.T, err error, tc rangeTestPolicyCase) {
	t.Helper()
	assertCheckOutcome(t, err, tc.wantErr, tc.wantTolerated)
	rangeTestAssertSentinel(t, err, tc.wantMissingErr, ErrMandatoryToolsMissing)
	rangeTestAssertSentinel(t, err, tc.wantOutOfRangeErr, ErrMandatoryToolOutOfRange)
	rangeTestAssertSentinel(t, err, tc.wantUnrecognizedErr, ErrMandatoryToolVersionUnrecognized)
}

// rangeTestAssertSentinel asserts a sentinel is present exactly when expected.
func rangeTestAssertSentinel(t *testing.T, err error, want bool, sentinel error) {
	t.Helper()
	if got := errors.Is(err, sentinel); got != want {
		t.Errorf("errors.Is(%v, %v) = %v, want %v", err, sentinel, got, want)
	}
}

// rangeTestAssertPolicyOutput checks the user-facing surface: stderr for the
// local/advisory paths, the error text for the CI paths.
func rangeTestAssertPolicyOutput(t *testing.T, stderr string, err error, tc rangeTestPolicyCase) {
	t.Helper()
	if tc.wantSilent && stderr != "" {
		t.Errorf("expected a silent pass, got stderr = %q", stderr)
	}
	surface := stderr
	if err != nil {
		surface += "\n" + err.Error()
	}
	for _, want := range tc.wantContains {
		if !strings.Contains(surface, want) {
			t.Errorf("output = %q, want it to contain %q", surface, want)
		}
	}
	for _, notWant := range tc.wantAbsent {
		if strings.Contains(surface, notWant) {
			t.Errorf("output = %q, must not contain %q", surface, notWant)
		}
	}
	if len(tc.wantHintFor) > 0 {
		rangeTestAssertHint(t, surface, rangeTestReqs(t, tc.wantHintFor...), toolreq.HintOptions{Platform: rangeTestLinux, CI: tc.ci})
	}
}

// rangeTestAssertHint asserts every line of the shared hint for reqs appears in
// surface, so the warning, the CI error and --json can never disagree.
func rangeTestAssertHint(t *testing.T, surface string, reqs []toolreq.Requirement, opts toolreq.HintOptions) {
	t.Helper()
	hint := toolreq.Hint(reqs, opts)
	if hint == "" {
		t.Fatal("toolreq.Hint rendered nothing for a non-empty requirement set")
	}
	for _, line := range strings.Split(hint, "\n") {
		if !strings.Contains(surface, line) {
			t.Errorf("output is missing hint line %q; got:\n%s", line, surface)
		}
	}
}

// TestToolCheck_HintPerPlatform pins the hint's shape per platform. The plugin
// line is offered only where the prebuilt tools plugin is published
// (linux/amd64) and then leads; elsewhere the manual line leads. The manual
// line is a download STARTING POINT (ADR "Core Checks Required Tools and
// Never Installs Them"): it fetches the range MINIMUM's archive for the
// platform and says what is left to do.
//
// Every expected line is derived from [toolreq.Hint], which owns (and tests)
// the wording; this test owns only where the lines land and in what order.
func TestToolCheck_HintPerPlatform(t *testing.T) {
	darwin := toolreq.Platform{OS: "darwin", Arch: "arm64"}
	tests := []struct {
		name     string
		bin      string
		platform toolreq.Platform
		ci       bool
		indent   string
		// manual is the platform-specific download the manual line must carry.
		manual string
		// manualLeads reports whether the manual line is the first hint line.
		manualLeads bool
	}{
		{
			name: "linux/amd64 local offers the plugin first", bin: "mintaka", platform: rangeTestLinux, indent: "    ",
			manual: "gh release download v1.2.0 --repo duplicateguid/mintaka --pattern 'mintaka_1.2.0_linux_amd64.tar.gz'",
		},
		{
			name: "darwin/arm64 local omits the plugin line", bin: "mintaka", platform: darwin,
			indent: "    ", manualLeads: true,
			manual: "gh release download v1.2.0 --repo duplicateguid/mintaka --pattern 'mintaka_1.2.0_darwin_arm64.tar.gz'",
		},
		{
			name: "linux/amd64 CI appends the runner-image line", bin: "mintaka", platform: rangeTestLinux, ci: true,
			indent: "  ",
			manual: "gh release download v1.2.0 --repo duplicateguid/mintaka --pattern 'mintaka_1.2.0_linux_amd64.tar.gz'",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rangeTestScope(t, tc.bin)
			swapVar(t, &toolLookPathFn, presentSet())
			swapVar(t, &toolVersionFn, versionSet(nil))

			var stderr bytes.Buffer
			err := ToolCheck{CI: tc.ci, Stderr: &stderr, Platform: tc.platform}.Check()
			surface := stderr.String()
			if err != nil {
				surface += "\n" + err.Error()
			}
			lines := strings.Split(surface, "\n")
			opts := toolreq.HintOptions{Platform: tc.platform, CI: tc.ci}
			hintLines := strings.Split(toolreq.Hint(rangeTestReqs(t, tc.bin), opts), "\n")
			pluginLine := "→ " + toolreq.PluginInstallCommand([]string{tc.bin})

			rangeTestAssertHint(t, surface, rangeTestReqs(t, tc.bin), opts)
			rangeTestAssertLine(t, lines, tc.indent+pluginLine, !tc.manualLeads)
			rangeTestAssertLine(t, lines, tc.indent+"  → "+toolreq.CIImageHint, tc.ci)
			// The manual line is exactly toolreq's, indented, and leads only
			// where the plugin line is not offered.
			manual := rangeTestLineContaining(t, lines, tc.manual)
			if want := tc.indent + rangeTestLineContaining(t, hintLines, tc.manual); manual != want {
				t.Errorf("manual line = %q, want toolreq's %q", manual, want)
			}
			if got := manual == tc.indent+hintLines[0]; got != tc.manualLeads {
				t.Errorf("manual line %q leads the hint = %v, want %v", manual, got, tc.manualLeads)
			}
		})
	}
}

// rangeTestAssertLine asserts the exact line is present in lines or not.
func rangeTestAssertLine(t *testing.T, lines []string, line string, want bool) {
	t.Helper()
	if got := slices.Contains(lines, line); got != want {
		t.Errorf("line %q present = %v, want %v; output:\n%s", line, got, want, strings.Join(lines, "\n"))
	}
}

// rangeTestLineContaining returns the single line containing sub.
func rangeTestLineContaining(t *testing.T, lines []string, sub string) string {
	t.Helper()
	for _, l := range lines {
		if strings.Contains(l, sub) {
			return l
		}
	}
	t.Fatalf("no line contains %q; output:\n%s", sub, strings.Join(lines, "\n"))
	return ""
}

// TestToolCheck_HintOptions asserts the zero Platform means the running one and
// an explicit Platform and the CI flag are carried through.
func TestToolCheck_HintOptions(t *testing.T) {
	darwin := toolreq.Platform{OS: "darwin", Arch: "arm64"}
	tests := []struct {
		name  string
		check ToolCheck
		want  toolreq.HintOptions
	}{
		{name: "zero platform is the running platform", want: toolreq.HintOptions{Platform: toolreq.CurrentPlatform()}},
		{name: "explicit platform wins", check: ToolCheck{Platform: darwin}, want: toolreq.HintOptions{Platform: darwin}},
		{name: "CI is carried", check: ToolCheck{CI: true}, want: toolreq.HintOptions{Platform: toolreq.CurrentPlatform(), CI: true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.check.hintOptions(); got != tc.want {
				t.Errorf("hintOptions() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// rangeTestSideEffects counts every seam through which a tool check could reach
// beyond reading PATH and running version probes.
type rangeTestSideEffects struct {
	mu        sync.Mutex
	lookups   map[string]int
	probes    map[string]int
	fsWrites  int
	otherProc int
}

// install wraps the seams with counters. Lookups and probes delegate to look
// and probe; everything else is an inert counter, because a tool check must
// never reach it.
func (s *rangeTestSideEffects) install(t *testing.T, look func(string) (string, error),
	probe func(context.Context, string, string) (string, error),
) {
	t.Helper()
	s.lookups, s.probes = map[string]int{}, map[string]int{}
	swapVar(t, &toolLookPathFn, func(bin string) (string, error) {
		s.mu.Lock()
		s.lookups[bin]++
		s.mu.Unlock()
		return look(bin)
	})
	swapVar(t, &toolVersionFn, func(ctx context.Context, bin, path string) (string, error) {
		s.mu.Lock()
		s.probes[bin]++
		s.mu.Unlock()
		return probe(ctx, bin, path)
	})
	countWrite := func() { s.mu.Lock(); s.fsWrites++; s.mu.Unlock() }
	swapVar(t, &mkdirAllFn, func(p string, m os.FileMode) error { countWrite(); return os.MkdirAll(p, m) })
	swapVar(t, &writeFileFn, func(p string, b []byte, m os.FileMode) error { countWrite(); return os.WriteFile(p, b, m) })
	swapVar(t, &mintakaVersionFn, func() (string, error) { s.otherProc++; return "", nil })
}

// TestToolCheck_NoInstallIsAttempted is the no-install guarantee re-expressed
// for a check-only core: a LOCAL run with missing tools — the exact situation
// that used to trigger an aqua install, an install back-off and a profile write
// — performs nothing but one PATH lookup per tool and one version probe per
// PRESENT tool. It spawns no other subprocess, touches no environment variable,
// writes nothing into the config dir, and its outcome is tolerated, so [Run]
// writes no stamp and the next invocation warns again.
func TestToolCheck_NoInstallIsAttempted(t *testing.T) {
	neutralizeEnv(t)
	reqs := rangeTestScope(t, "task", "grype", "mintaka")
	var fx rangeTestSideEffects
	fx.install(t, presentSet("task"), rangeTestAtMinimum(reqs))

	dir := t.TempDir()
	var stderr bytes.Buffer
	check := ToolCheck{Stderr: &stderr, Platform: rangeTestLinux}.AsCheckFunc()
	for i := range 2 {
		if err := Run(Options{ConfigDir: dir, Check: check, Stderr: &stderr}); err != nil {
			t.Fatalf("Run #%d = %v, want nil: a local missing tool must not stop the command", i+1, err)
		}
	}

	for _, r := range reqs {
		if fx.lookups[r.Binary] != 2 {
			t.Errorf("%s looked up %d times over two runs, want 2 (once per run)", r.Binary, fx.lookups[r.Binary])
		}
	}
	if fx.probes["task"] != 2 || fx.probes["grype"] != 0 || fx.probes["mintaka"] != 0 {
		t.Errorf("version probes = %v, want only the present task, once per run", fx.probes)
	}
	if fx.fsWrites != 0 || fx.otherProc != 0 {
		t.Errorf("side effects: fsWrites=%d otherSubprocesses=%d, want none", fx.fsWrites, fx.otherProc)
	}
	rangeTestAssertDirEmpty(t, dir)
	if got := strings.Count(stderr.String(), "2 required tools missing"); got != 2 {
		t.Errorf("the missing-tools warning appeared %d times over two runs, want 2 (no stamp silences it)", got)
	}
}

// rangeTestAssertDirEmpty fails when dir contains anything.
func rangeTestAssertDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	for _, e := range entries {
		t.Errorf("config dir contains %q, want nothing written", e.Name())
	}
}

// TestToolCheck_RunStampsOnlyWhenEveryToolIsInRange composes the check with
// [Run]: only an all-in-range sweep earns a success stamp. Every tolerated
// finding (local warn, CI unverifiable) and every hard failure leaves none.
func TestToolCheck_RunStampsOnlyWhenEveryToolIsInRange(t *testing.T) {
	tests := []struct {
		name      string
		ci        bool
		present   []string
		versions  map[string]string
		wantErr   error
		wantStamp bool
	}{
		{name: "local all in range stamps", present: []string{"task", "mintaka"},
			versions: map[string]string{"task": "3.40.0", "mintaka": "1.2.0"}, wantStamp: true},
		{name: "CI all in range stamps", ci: true, present: []string{"task", "mintaka"},
			versions: map[string]string{"task": "3.99.0", "mintaka": "1.9.0"}, wantStamp: true},
		{name: "local missing leaves no stamp", present: []string{"task"},
			versions: map[string]string{"task": "3.40.0"}},
		{name: "local out of range leaves no stamp", present: []string{"task", "mintaka"},
			versions: map[string]string{"task": "3.40.0", "mintaka": "1.1.6"}},
		{name: "CI unverifiable leaves no stamp but does not fail", ci: true, present: []string{"task", "mintaka"},
			versions: map[string]string{"task": "3.40.0"}},
		{name: "CI missing fails and leaves no stamp", ci: true, present: []string{"mintaka"},
			versions: map[string]string{"mintaka": "1.2.0"}, wantErr: ErrMandatoryToolsMissing},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			neutralizeEnv(t)
			rangeTestScope(t, "task", "mintaka")
			swapVar(t, &toolLookPathFn, presentSet(tc.present...))
			swapVar(t, &toolVersionFn, versionSet(tc.versions))

			dir := t.TempDir()
			scope := Scope{Strict: tc.ci, CLIVersion: "5.1.0"}
			err := Run(Options{
				ConfigDir: dir, Scope: scope, Stderr: io.Discard,
				Check: ToolCheck{CI: tc.ci, Stderr: io.Discard}.AsCheckFunc(),
			})
			if tc.wantErr == nil && err != nil {
				t.Fatalf("Run() = %v, want nil", err)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("Run() = %v, want %v", err, tc.wantErr)
			}
			if got := IsFresh(dir, DefaultTTL, scope); got != tc.wantStamp {
				t.Errorf("stamp fresh = %v, want %v", got, tc.wantStamp)
			}
		})
	}
}

// TestToolCheck_SkewedVersionIsRed is the acceptance criterion that the check is
// DEMONSTRATED FAILING: a mintaka below the supported minimum must turn CI red
// and write no success stamp; a newer one is never flagged. A version check that has never failed is
// indistinguishable from one that cannot.
//
// The 5.0 incident is covered too: mintaka 1.1.6 had self-updated over aqua's
// pinned 1.0.0. It is below the minimum >=1.2.0 (1.2.0 is the first release
// without background auto-update), so it must turn CI red as well, while the
// minimum itself passes and stamps.
func TestToolCheck_SkewedVersionIsRed(t *testing.T) {
	tests := []struct {
		name    string
		version string
		wantRed bool
	}{
		{name: "the next major is never flagged", version: "2.0.0"},
		{name: "a far newer major is never flagged", version: "7.3.1"},
		{name: "the 5.0 incident version is below the range", version: "1.1.6", wantRed: true},
		{name: "the minimum is in range", version: "1.2.0"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			neutralizeEnv(t)
			rangeTestScope(t, "mintaka")
			swapVar(t, &toolLookPathFn, presentSet("mintaka"))
			swapVar(t, &toolVersionFn, versionSet(map[string]string{"mintaka": tc.version}))

			dir := t.TempDir()
			err := Run(Options{ConfigDir: dir, Check: ToolCheck{CI: true, Stderr: io.Discard}.AsCheckFunc()})
			if !tc.wantRed {
				if err != nil {
					t.Fatalf("Run() = %v, want nil", err)
				}
				if !IsFresh(dir, DefaultTTL, Scope{}) {
					t.Error("an in-range run must leave a success stamp")
				}
				return
			}
			rangeTestAssertSkewRed(t, err, dir, tc.version)
		})
	}
}

// rangeTestAssertSkewRed asserts a red, unstamped, correctly-classified run.
func rangeTestAssertSkewRed(t *testing.T, err error, dir, version string) {
	t.Helper()
	if err == nil {
		t.Fatal("a skewed version passed the gate — the version check cannot fail, which is the defect")
	}
	if !errors.Is(err, ErrMandatoryToolOutOfRange) {
		t.Fatalf("Run() = %v, want ErrMandatoryToolOutOfRange", err)
	}
	if errors.Is(err, ErrMandatoryToolsMissing) {
		t.Error("a present-but-skewed tool must not be reported as missing")
	}
	for _, want := range []string{"mintaka", version, ">=1.2.0"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should name %q", err.Error(), want)
		}
	}
	if IsFresh(dir, DefaultTTL, Scope{}) {
		t.Error("a failed version check must not leave a success stamp")
	}
}

// TestToolCheck_ToleratedOutcomeIsMarked asserts the exported sentinel is what
// marks a local warning, so callers composing checks with [RunAll] keep it.
func TestToolCheck_ToleratedOutcomeIsMarked(t *testing.T) {
	if !errors.Is(errToolsTolerated, ErrTolerated) {
		t.Fatalf("errToolsTolerated = %v, want it to wrap ErrTolerated", errToolsTolerated)
	}
}

func TestPluralTools(t *testing.T) {
	tests := []struct {
		n    int
		want string
	}{{0, "tools"}, {1, "tool"}, {2, "tools"}, {11, "tools"}}
	for _, tc := range tests {
		if got := pluralTools(tc.n); got != tc.want {
			t.Errorf("pluralTools(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

func TestWriteIndented(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{name: "empty text writes nothing", text: "", want: ""},
		{name: "single line", text: "a", want: "  a\n"},
		{name: "every line is indented", text: "a\nb", want: "  a\n  b\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			writeIndented(&b, tc.text, "  ")
			if b.String() != tc.want {
				t.Errorf("writeIndented(%q) = %q, want %q", tc.text, b.String(), tc.want)
			}
		})
	}
}

// TestToolCheck_DefaultTimeoutIsTheSharedVersionDeadline guards the constant
// the version phase is bounded by, so a refactor cannot unbound it silently.
func TestToolCheck_DefaultTimeoutIsTheSharedVersionDeadline(t *testing.T) {
	if toolVersionTimeout != ToolVersionTimeout || ToolVersionTimeout <= 0 || ToolVersionTimeout > time.Minute {
		t.Fatalf("toolVersionTimeout = %v (ToolVersionTimeout %v), want a positive bound under a minute",
			toolVersionTimeout, ToolVersionTimeout)
	}
}
