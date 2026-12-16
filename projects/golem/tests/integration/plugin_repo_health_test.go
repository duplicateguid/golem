//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// `gol validate repo-health` reports failed checks and still exits 0.
// The summary line breaks across three lines whenever a counter is zero.
//
// The exit code and the summary line share one root cause. Each counter was read as
//
//	FAIL=$(grep -c '^FAIL' "$RESULTS_FILE" 2>/dev/null || echo 0)
//
// and `grep -c` prints its count — including "0" — on stdout AND exits 1 when
// nothing matched, so `|| echo 0` appended a SECOND zero rather than supplying
// a missing one. A zero counter was the two-line string "0\n0". That broke the
// summary line and would have made `[ "$FAIL" -gt 0 ]` a shell error on
// every healthy repository, so the exit-code fix could not land on top of
// it: it would have converted a silent pass into a spurious failure on the
// path that is fine.

// summaryLineRe pins the summary to a single line with all four counters on it.
var summaryLineRe = regexp.MustCompile(`^(\d+) passed {2}(\d+) warnings {2}(\d+) failed {2}(\d+) info$`)

// bareNumberRe matches a line that is nothing but a number — the stray "0" the
// broken counters used to strand on its own line.
var bareNumberRe = regexp.MustCompile(`^\d+$`)

// writeResults builds a results file with the given verdict counts, in the
// format lib/record.sh writes.
func writeResults(t *testing.T, dir string, pass, warn, fail, info int) string {
	t.Helper()

	var sb strings.Builder
	for i := 0; i < pass; i++ {
		fmt.Fprintf(&sb, "PASS check-p%d\n", i)
	}
	for i := 0; i < warn; i++ {
		fmt.Fprintf(&sb, "WARN check-w%d\n", i)
	}
	for i := 0; i < fail; i++ {
		fmt.Fprintf(&sb, "FAIL check-f%d\n", i)
	}
	for i := 0; i < info; i++ {
		fmt.Fprintf(&sb, "INFO check-i%d\n", i)
	}

	path := filepath.Join(dir, "results")
	if err := os.WriteFile(path, []byte(sb.String()), 0o644); err != nil {
		t.Fatalf("write results file: %v", err)
	}
	return path
}

// TestRepoHealthSummaryIsOneLine covers the one-line summary across every counter position.
//
// The reported reproduction had FAIL non-zero, so the "failed" field rendered
// correctly there and "info" was the one that broke. The defect follows
// whichever counter is zero, not a fixed field, so a table built around one
// arrangement would leave three positions untested. Each counter is therefore
// driven to zero in turn, plus all-zero and none-zero.
func TestRepoHealthSummaryIsOneLine(t *testing.T) {
	summary := pluginFile(t, "golem-repo-health", "lib", "summary.sh")

	tests := []struct {
		name                   string
		pass, warn, fail, info int
		wantExit               int
	}{
		{name: "all counters zero", pass: 0, warn: 0, fail: 0, info: 0, wantExit: 0},
		{name: "passed zero", pass: 0, warn: 1, fail: 1, info: 1, wantExit: 1},
		{name: "warnings zero", pass: 2, warn: 0, fail: 1, info: 1, wantExit: 1},
		{name: "failed zero", pass: 2, warn: 1, fail: 0, info: 1, wantExit: 0},
		{name: "info zero", pass: 2, warn: 1, fail: 1, info: 0, wantExit: 1},
		// The healthy repository from the issue: three of four at zero.
		{name: "healthy repo", pass: 7, warn: 1, fail: 0, info: 0, wantExit: 0},
		{name: "no counter zero", pass: 5, warn: 1, fail: 1, info: 1, wantExit: 1},
		{name: "many of each", pass: 12, warn: 3, fail: 4, info: 7, wantExit: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			results := writeResults(t, dir, tc.pass, tc.warn, tc.fail, tc.info)

			out, code := shellRun(t, dir, nil, summary, results)

			assertSummaryLine(t, out, tc.pass, tc.warn, tc.fail, tc.info)
			if code != tc.wantExit {
				t.Errorf("exit code: got %d, want %d\noutput:\n%s", code, tc.wantExit, out)
			}
		})
	}
}

// assertSummaryLine checks that exactly one line carries all four counters,
// that it carries the right ones, and that no counter has been stranded on a
// line of its own.
func assertSummaryLine(t *testing.T, out string, pass, warn, fail, info int) {
	t.Helper()

	var matched []string
	var strays []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if summaryLineRe.MatchString(line) {
			matched = append(matched, line)
		}
		if bareNumberRe.MatchString(strings.TrimSpace(line)) {
			strays = append(strays, line)
		}
	}

	if len(strays) > 0 {
		t.Errorf("summary stranded counter(s) on their own line: %q\nfull output:\n%s",
			strays, out)
	}
	if len(matched) != 1 {
		t.Fatalf("want exactly one single-line summary matching %q, got %d\noutput:\n%s",
			summaryLineRe, len(matched), out)
	}

	want := fmt.Sprintf("%d passed  %d warnings  %d failed  %d info", pass, warn, fail, info)
	if matched[0] != want {
		t.Errorf("summary line: got %q, want %q", matched[0], want)
	}
}

// TestRepoHealthSummaryExitStatus covers this: the run's verdict must reach the
// caller, and a failure must be named rather than merely counted.
func TestRepoHealthSummaryExitStatus(t *testing.T) {
	summary := pluginFile(t, "golem-repo-health", "lib", "summary.sh")

	tests := []struct {
		name         string
		records      string
		wantExit     int
		wantContains []string
		wantExcludes []string
	}{
		{
			name:     "all checks pass",
			records:  "PASS secrets\nPASS yaml\nPASS docker\n",
			wantExit: 0,
			// A clean run must not claim anything failed.
			wantExcludes: []string{"Failed checks:"},
		},
		{
			name:         "one check fails",
			records:      "PASS secrets\nFAIL yaml\nPASS docker\n",
			wantExit:     1,
			wantContains: []string{"Failed checks:", "yaml"},
		},
		{
			name:         "several checks fail",
			records:      "FAIL yaml\nPASS secrets\nFAIL go\nFAIL docker\n",
			wantExit:     1,
			wantContains: []string{"Failed checks:", "yaml", "go", "docker"},
		},
		{
			// Warnings are not failures. gitignore and its siblings warn on
			// healthy repositories, so warning-only runs must stay green or
			// the check becomes noise that gets switched off.
			name:         "warnings only stay green",
			records:      "PASS secrets\nWARN gitignore\nWARN mod-tidy\n",
			wantExit:     0,
			wantExcludes: []string{"Failed checks:"},
		},
		{
			name:         "info only stays green",
			records:      "PASS secrets\nINFO todos\n",
			wantExit:     0,
			wantExcludes: []string{"Failed checks:"},
		},
		{
			name:         "a failure among warnings still fails",
			records:      "WARN gitignore\nFAIL yaml\nWARN docker\nINFO todos\n",
			wantExit:     1,
			wantContains: []string{"Failed checks:", "yaml"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			results := filepath.Join(dir, "results")
			if err := os.WriteFile(results, []byte(tc.records), 0o644); err != nil {
				t.Fatalf("write results: %v", err)
			}

			out, code := shellRun(t, dir, nil, summary, results)

			if code != tc.wantExit {
				t.Errorf("exit code: got %d, want %d\noutput:\n%s", code, tc.wantExit, out)
			}
			for _, want := range tc.wantContains {
				if !strings.Contains(out, want) {
					t.Errorf("output missing %q\ngot:\n%s", want, out)
				}
			}
			for _, unwanted := range tc.wantExcludes {
				if strings.Contains(out, unwanted) {
					t.Errorf("output should not contain %q\ngot:\n%s", unwanted, out)
				}
			}
		})
	}
}

// TestRepoHealthSummaryRefusesEmptyRun covers the check-errored case. A summary
// with nothing to summarise means the checks did not run; saying "no results"
// and exiting 0 would make "verified nothing" indistinguishable from "found
// nothing", which is the class of defect this plugin was fixed to stop
// producing.
func TestRepoHealthSummaryRefusesEmptyRun(t *testing.T) {
	summary := pluginFile(t, "golem-repo-health", "lib", "summary.sh")

	t.Run("results file missing", func(t *testing.T) {
		dir := t.TempDir()
		out, code := shellRun(t, dir, nil, summary, filepath.Join(dir, "absent"))
		if code == 0 {
			t.Errorf("summary exited 0 with no results recorded\noutput:\n%s", out)
		}
		if !strings.Contains(out, "No results recorded") {
			t.Errorf("summary did not say why it failed\ngot:\n%s", out)
		}
	})

	t.Run("no argument at all", func(t *testing.T) {
		out, code := shellRun(t, t.TempDir(), nil, summary)
		if code == 0 {
			t.Errorf("summary exited 0 with no results file argument\noutput:\n%s", out)
		}
	})
}

// TestRepoHealthSummaryRemovesResultsFile pins the cleanup that the original
// summary did, so the extraction does not leave temp files behind.
func TestRepoHealthSummaryRemovesResultsFile(t *testing.T) {
	summary := pluginFile(t, "golem-repo-health", "lib", "summary.sh")

	for _, tc := range []struct {
		name    string
		records string
	}{
		{name: "clean run", records: "PASS yaml\n"},
		{name: "failing run", records: "FAIL yaml\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			results := filepath.Join(dir, "results")
			if err := os.WriteFile(results, []byte(tc.records), 0o644); err != nil {
				t.Fatalf("write results: %v", err)
			}

			shellRun(t, dir, nil, summary, results)

			if _, err := os.Stat(results); err == nil {
				t.Errorf("results file survived the summary: %s", results)
			}
		})
	}
}

// TestRepoHealthRecordVerdict covers lib/record.sh, which decides whether an
// individual check fails its caller.
//
// The contract has two halves and both matter. During an `all` run a verdict is
// appended for the summary and the check returns 0, so the remaining checks
// still run — failing early there would lose the summary, and a run with one
// failure would report less than a run with none. Invoked standalone, as
// `gol validate repo-health yaml`, there is no summary to follow, so the
// exit status is the only channel the caller has.
func TestRepoHealthRecordVerdict(t *testing.T) {
	record := pluginFile(t, "golem-repo-health", "lib", "record.sh")

	tests := []struct {
		name         string
		verdict      string
		check        string
		useFile      bool
		wantExit     int
		wantRecorded string
	}{
		{
			name:    "fail during an aggregate run is recorded, not raised",
			verdict: "FAIL", check: "yaml", useFile: true,
			wantExit: 0, wantRecorded: "FAIL yaml",
		},
		{
			name:    "pass during an aggregate run is recorded",
			verdict: "PASS", check: "secrets", useFile: true,
			wantExit: 0, wantRecorded: "PASS secrets",
		},
		{
			name:    "warn during an aggregate run is recorded",
			verdict: "WARN", check: "gitignore", useFile: true,
			wantExit: 0, wantRecorded: "WARN gitignore",
		},
		{
			name:    "info during an aggregate run is recorded",
			verdict: "INFO", check: "todos", useFile: true,
			wantExit: 0, wantRecorded: "INFO todos",
		},
		{
			// The standalone half of that.
			name:    "fail standalone exits non-zero",
			verdict: "FAIL", check: "yaml", useFile: false,
			wantExit: 1,
		},
		{
			name:    "pass standalone exits zero",
			verdict: "PASS", check: "yaml", useFile: false,
			wantExit: 0,
		},
		{
			name:    "warn standalone exits zero",
			verdict: "WARN", check: "gitignore", useFile: false,
			wantExit: 0,
		},
		{
			name:    "info standalone exits zero",
			verdict: "INFO", check: "todos", useFile: false,
			wantExit: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			results := ""
			if tc.useFile {
				results = filepath.Join(dir, "results")
			}

			out, code := shellRun(t, dir, nil, record, tc.verdict, tc.check, results)

			if code != tc.wantExit {
				t.Errorf("exit code: got %d, want %d\noutput:\n%s", code, tc.wantExit, out)
			}
			if tc.wantRecorded == "" {
				return
			}
			data, err := os.ReadFile(results)
			if err != nil {
				t.Fatalf("results file not written: %v", err)
			}
			if got := strings.TrimSpace(string(data)); got != tc.wantRecorded {
				t.Errorf("recorded %q, want %q", got, tc.wantRecorded)
			}
		})
	}
}

// TestRepoHealthRecordRejectsBadInput covers the error cases. A recording step
// that cannot record must say so rather than let the verdict vanish — the
// original `|| true` swallowed a failed append, so a check's verdict could be
// lost and the summary would total up whatever survived.
func TestRepoHealthRecordRejectsBadInput(t *testing.T) {
	record := pluginFile(t, "golem-repo-health", "lib", "record.sh")

	t.Run("unknown verdict", func(t *testing.T) {
		dir := t.TempDir()
		out, code := shellRun(t, dir, nil, record, "MAYBE", "yaml", filepath.Join(dir, "results"))
		if code == 0 {
			t.Errorf("record.sh accepted an unknown verdict\noutput:\n%s", out)
		}
		if !strings.Contains(out, "MAYBE") {
			t.Errorf("record.sh did not name the bad verdict\ngot:\n%s", out)
		}
	})

	t.Run("missing check name", func(t *testing.T) {
		out, code := shellRun(t, t.TempDir(), nil, record, "PASS")
		if code == 0 {
			t.Errorf("record.sh accepted a verdict with no check name\noutput:\n%s", out)
		}
	})

	t.Run("unwritable results path", func(t *testing.T) {
		dir := t.TempDir()
		// A directory cannot be appended to, so the write fails.
		blocked := filepath.Join(dir, "blocked")
		if err := os.Mkdir(blocked, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		out, code := shellRun(t, dir, nil, record, "PASS", "yaml", blocked)
		if code == 0 {
			t.Errorf("record.sh silently lost a verdict it could not write\noutput:\n%s", out)
		}
	})
}
