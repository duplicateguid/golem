//go:build integration && linux

package integration

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// `setup-dev doctor` passes any tool version; the declared minimums are
// never compared.
//
// The Taskfile declares GO_MIN_VERSION "1.25" and HELM_MAJOR "4" and passed
// them to check_tool in the same positional slot as the required-flag, where
// the only use made of them was `[ -n "$required" ]`. Every pin was inert: any
// version of any listed tool passed as long as the binary existed.
//
// These tests drive lib/tool-check.sh directly, so each of the six cases the
// old code collapsed into one — below, at, above, absent, unreadable, and no
// minimum declared — is exercised separately.

// checkToolDriver sources tool-check.sh and runs a single check_tool call with
// arguments the test chooses, then prints the counters. Sourcing is what makes
// the library drivable; the library deliberately runs nothing on its own.
const checkToolDriver = `#!/bin/sh
set -u
. "$1"
PASS=0
WARN=0
FAIL=0
OUTDATED=0
check_tool "$2" "$3" "$4" "$5" "$6"
printf 'COUNTS PASS=%d WARN=%d FAIL=%d OUTDATED=%d\n' "$PASS" "$WARN" "$FAIL" "$OUTDATED"
`

// versionGeDriver exercises the comparator on its own.
const versionGeDriver = `#!/bin/sh
set -u
. "$1"
if version_ge "$2" "$3"; then printf 'GE\n'; else printf 'LT\n'; fi
`

// TestDoctorVersionComparator covers the comparison itself, with the boundary
// stated explicitly in both directions.
func TestDoctorVersionComparator(t *testing.T) {
	lib := pluginFile(t, "golem-setup-dev", "lib", "tool-check.sh")
	driver := writeScript(t, t.TempDir(), "version-ge.sh", versionGeDriver)

	tests := []struct {
		name    string
		actual  string
		minimum string
		want    string
	}{
		// The boundary. A minimum is the lowest supported version, so being at
		// it passes. Stated here so the choice is a decision, not an accident.
		{name: "exactly at minimum", actual: "1.25", minimum: "1.25", want: "GE"},
		{name: "at minimum with explicit patch", actual: "1.25.0", minimum: "1.25", want: "GE"},
		{name: "one patch above minimum", actual: "1.25.1", minimum: "1.25", want: "GE"},
		{name: "one minor above minimum", actual: "1.26", minimum: "1.25", want: "GE"},
		{name: "one minor below minimum", actual: "1.24", minimum: "1.25", want: "LT"},
		{name: "one patch below minimum", actual: "1.24.9", minimum: "1.25", want: "LT"},
		// The reported version. It is also the case a lexical or float
		// comparison gets wrong: "1.4.2" sorts above "1.25" as text, and 1.4
		// is above 1.25 as a decimal number. Only component-wise is right.
		{name: "reported go 1.4.2 against 1.25", actual: "1.4.2", minimum: "1.25", want: "LT"},
		{name: "major above major-only minimum", actual: "4.2.2", minimum: "4", want: "GE"},
		{name: "major equal to major-only minimum", actual: "4", minimum: "4", want: "GE"},
		{name: "major equal with patch", actual: "4.0.0", minimum: "4", want: "GE"},
		{name: "major below major-only minimum", actual: "3.19.1", minimum: "4", want: "LT"},
		{name: "much newer major", actual: "10.0.0", minimum: "4", want: "GE"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, code := shellRun(t, t.TempDir(), nil, driver, lib, tc.actual, tc.minimum)
			if code != 0 {
				t.Fatalf("driver exited %d: %s", code, out)
			}
			if got := strings.TrimSpace(out); got != tc.want {
				t.Errorf("version_ge(%q, %q) = %s, want %s",
					tc.actual, tc.minimum, got, tc.want)
			}
		})
	}
}

// TestDoctorCheckTool covers the whole neighbourhood of one tool check.
func TestDoctorCheckTool(t *testing.T) {
	lib := pluginFile(t, "golem-setup-dev", "lib", "tool-check.sh")
	driver := writeScript(t, t.TempDir(), "check-tool.sh", checkToolDriver)

	tests := []struct {
		name string
		// versionOutput is what the stubbed binary prints. Empty means the
		// tool is not stubbed at all, i.e. absent from PATH.
		versionOutput string
		absent        bool
		required      string
		minimum       string
		wantCounts    string
		wantContains  []string
		wantExcludes  []string
	}{
		{
			name:          "below minimum fails and names the requirement",
			versionOutput: "go version go1.4.2 linux/amd64",
			required:      "yes",
			minimum:       "1.25",
			wantCounts:    "COUNTS PASS=0 WARN=0 FAIL=0 OUTDATED=1",
			wantContains:  []string{"✗", "Go", "1.4.2", "requires >= 1.25"},
			wantExcludes:  []string{"✓"},
		},
		{
			name:          "exactly at minimum passes",
			versionOutput: "go version go1.25 linux/amd64",
			required:      "yes",
			minimum:       "1.25",
			wantCounts:    "COUNTS PASS=1 WARN=0 FAIL=0 OUTDATED=0",
			wantContains:  []string{"✓", "Go", "1.25"},
			wantExcludes:  []string{"✗", "requires"},
		},
		{
			name:          "above minimum passes",
			versionOutput: "go version go1.27.0 linux/amd64",
			required:      "yes",
			minimum:       "1.25",
			wantCounts:    "COUNTS PASS=1 WARN=0 FAIL=0 OUTDATED=0",
			wantContains:  []string{"✓", "Go", "1.27.0"},
			wantExcludes:  []string{"✗"},
		},
		{
			name:         "absent and required fails",
			absent:       true,
			required:     "yes",
			minimum:      "1.25",
			wantCounts:   "COUNTS PASS=0 WARN=0 FAIL=1 OUTDATED=0",
			wantContains: []string{"✗", "Go", "not found"},
			wantExcludes: []string{"✓"},
		},
		{
			name:         "absent and optional warns",
			absent:       true,
			required:     "no",
			minimum:      "",
			wantCounts:   "COUNTS PASS=0 WARN=1 FAIL=0 OUTDATED=0",
			wantContains: []string{"⚠", "Go", "not found", "optional"},
			wantExcludes: []string{"✗", "✓"},
		},
		{
			name:          "present but version unreadable with a minimum declared",
			versionOutput: "this build has no version number",
			required:      "yes",
			minimum:       "1.25",
			wantCounts:    "COUNTS PASS=0 WARN=0 FAIL=0 OUTDATED=1",
			wantContains:  []string{"✗", "Go", "not readable", "requires >= 1.25"},
			wantExcludes:  []string{"✓"},
		},
		{
			name:          "present with unreadable version and no minimum passes",
			versionOutput: "this build has no version number",
			required:      "yes",
			minimum:       "",
			wantCounts:    "COUNTS PASS=1 WARN=0 FAIL=0 OUTDATED=0",
			wantContains:  []string{"✓", "Go"},
			wantExcludes:  []string{"✗"},
		},
		{
			name:          "no minimum declared passes any version",
			versionOutput: "git version 2.1.0",
			required:      "yes",
			minimum:       "",
			wantCounts:    "COUNTS PASS=1 WARN=0 FAIL=0 OUTDATED=0",
			wantContains:  []string{"✓", "Go", "2.1.0"},
			wantExcludes:  []string{"✗", "requires"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			binary := "go"
			var env []string
			var logFile string

			if tc.absent {
				// A name nothing on any machine provides, so "not found" is a
				// property of the check and not of this container.
				binary = "golem-957-absent-tool"
			} else {
				var stubDir string
				stubDir, logFile = stubVersionTool(t, binary, tc.versionOutput)
				env = []string{pathWith(stubDir)}
			}

			out, code := shellRun(t, t.TempDir(), env, driver,
				lib, "Go", binary, "version", tc.required, tc.minimum)
			if code != 0 {
				t.Fatalf("driver exited %d: %s", code, out)
			}

			// Prove the check actually consulted the stub. A doctor that
			// passed everything and a doctor that ran nothing print the same
			// thing, so the counters alone cannot distinguish them.
			if !tc.absent {
				assertStubWasInvoked(t, logFile, binary)
			}

			if !strings.Contains(out, tc.wantCounts) {
				t.Errorf("counters: want %q\ngot:\n%s", tc.wantCounts, out)
			}
			verdictLine := firstNonCountLine(out)
			for _, want := range tc.wantContains {
				if !strings.Contains(verdictLine, want) {
					t.Errorf("verdict line missing %q\ngot: %q", want, verdictLine)
				}
			}
			for _, unwanted := range tc.wantExcludes {
				if strings.Contains(verdictLine, unwanted) {
					t.Errorf("verdict line should not contain %q\ngot: %q", unwanted, verdictLine)
				}
			}
		})
	}
}

// firstNonCountLine returns the check's own output line, excluding the driver's
// COUNTS line.
func firstNonCountLine(out string) string {
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "COUNTS ") {
			continue
		}
		return trimmed
	}
	return ""
}

// TestDoctorEndToEnd runs the whole doctor body, which is the command the issue
// reports. It asserts the specific verdict for the stubbed tool rather than the
// exit code alone: in this container most of the fourteen tools doctor checks
// are genuinely absent, so a bare "exited non-zero" assertion would pass
// against the unfixed code for entirely unrelated reasons.
func TestDoctorEndToEnd(t *testing.T) {
	doctor := pluginFile(t, "golem-setup-dev", "lib", "doctor.sh")

	tests := []struct {
		name          string
		versionOutput string
		wantContains  []string
		wantExcludes  []string
		wantSummary   string
	}{
		{
			// The reproduction from the issue, verbatim.
			name:          "go below the declared minimum",
			versionOutput: "go version go1.4.2 linux/amd64",
			wantContains:  []string{"✗ Go (1.4.2) — requires >= 1.25"},
			wantExcludes:  []string{"✓ Go"},
			wantSummary:   "1 outdated",
		},
		{
			name:          "go exactly at the declared minimum",
			versionOutput: "go version go1.25 linux/amd64",
			wantContains:  []string{"✓ Go (1.25)"},
			wantExcludes:  []string{"✗ Go"},
			wantSummary:   "0 outdated",
		},
		{
			name:          "go above the declared minimum",
			versionOutput: "go version go1.27.0 linux/amd64",
			wantContains:  []string{"✓ Go (1.27.0)"},
			wantExcludes:  []string{"✗ Go"},
			wantSummary:   "0 outdated",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubDir, logFile := stubVersionTool(t, "go", tc.versionOutput)

			out, _ := shellRun(t, t.TempDir(),
				[]string{pathWith(stubDir), "GO_MIN_VERSION=1.25", "HELM_MAJOR=4"},
				doctor)

			assertStubWasInvoked(t, logFile, "go")

			for _, want := range tc.wantContains {
				if !strings.Contains(out, want) {
					t.Errorf("doctor output missing %q\ngot:\n%s", want, out)
				}
			}
			for _, unwanted := range tc.wantExcludes {
				if strings.Contains(out, unwanted) {
					t.Errorf("doctor output should not contain %q\ngot:\n%s", unwanted, out)
				}
			}
			if !strings.Contains(out, tc.wantSummary) {
				t.Errorf("doctor summary missing %q\ngot:\n%s", tc.wantSummary, out)
			}
		})
	}
}

// TestDoctorFailsOnOutdatedToolAlone isolates the exit status from the missing
// tools this container happens to have. Every tool doctor checks is stubbed as
// present, so the only thing wrong is Go's version — and doctor must still
// fail. Before the fix this run exited 0.
func TestDoctorFailsOnOutdatedToolAlone(t *testing.T) {
	doctor := pluginFile(t, "golem-setup-dev", "lib", "doctor.sh")
	stubDir := t.TempDir()

	// Every binary doctor consults, all reporting a satisfactory version.
	present := map[string]string{
		"task": "3.52.0", "git": "2.53.0", "docker": "29.7.2",
		"helm": `version.BuildInfo{Version:"v4.2.2"}`, "kubectl": "Client Version: v1.34.1",
		"gh": "gh version 2.96.0", "jq": "jq-1.8.2", "yq": "yq 4.53.3",
		"syft": "syft 1.0.0", "grype": "grype 0.90.0",
		"hauler": "hauler 1.1.1", "aws": "aws-cli/2.35.21",
	}
	for name, output := range present {
		writeScript(t, stubDir, name, fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' %q\n", output))
	}
	// Go alone is outdated.
	writeScript(t, stubDir, "go", "#!/bin/sh\necho \"go version go1.4.2 linux/amd64\"\n")

	out, code := shellRun(t, t.TempDir(),
		[]string{pathWith(stubDir), "GO_MIN_VERSION=1.25", "HELM_MAJOR=4"},
		doctor)

	if !strings.Contains(out, "0 required missing") {
		t.Fatalf("harness failed to stub every required tool, so the exit status "+
			"below would not be attributable to the version check\ngot:\n%s", out)
	}
	if code == 0 {
		t.Errorf("doctor exited 0 with an outdated required tool\noutput:\n%s", out)
	}
	if !strings.Contains(out, "requires >= 1.25") {
		t.Errorf("doctor did not name the unmet requirement\ngot:\n%s", out)
	}
}

// TestDoctorRefusesUndeclaredMinimum guards the door the defect came in
// through. An empty minimum means "no minimum declared" to check_tool, so a
// doctor that quietly defaulted a missing GO_MIN_VERSION would pass every Go
// version again while looking perfectly healthy.
func TestDoctorRefusesUndeclaredMinimum(t *testing.T) {
	doctor := pluginFile(t, "golem-setup-dev", "lib", "doctor.sh")

	tests := []struct {
		name    string
		env     []string
		wantVar string
	}{
		{name: "no minimums at all", env: nil, wantVar: "GO_MIN_VERSION"},
		{name: "go minimum empty", env: []string{"GO_MIN_VERSION=", "HELM_MAJOR=4"}, wantVar: "GO_MIN_VERSION"},
		{name: "helm minimum empty", env: []string{"GO_MIN_VERSION=1.25", "HELM_MAJOR="}, wantVar: "HELM_MAJOR"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, code := shellRun(t, t.TempDir(), tc.env, doctor)
			if code == 0 {
				t.Errorf("doctor ran with %s unset and exited 0\noutput:\n%s", tc.wantVar, out)
			}
			if !strings.Contains(out, tc.wantVar) {
				t.Errorf("doctor did not name %s in its refusal\ngot:\n%s", tc.wantVar, out)
			}
			if strings.Contains(out, "✓") {
				t.Errorf("doctor reported passing tools despite an undeclared minimum\ngot:\n%s", out)
			}
		})
	}
}

// TestDoctorDeclaresAMinimumForEveryPinnedTool is the sibling-shape guard: a
// declared threshold with no consumer is the same defect as a field recorded
// and never read. Every minimum the Taskfile declares must reach a check_tool
// call in doctor.sh as its fifth argument, which is the only place a minimum
// is compared.
func TestDoctorDeclaresAMinimumForEveryPinnedTool(t *testing.T) {
	taskfile := readPluginFile(t, "golem-setup-dev", "Taskfile.yml")
	doctor := readPluginFile(t, "golem-setup-dev", "lib", "doctor.sh")

	declared := regexp.MustCompile(`(?m)^\s{2}([A-Z][A-Z0-9_]*(?:MIN_VERSION|MAJOR)):\s*"`)
	matches := declared.FindAllStringSubmatch(taskfile, -1)
	if len(matches) < 2 {
		t.Fatalf("found %d declared minimums in the Taskfile, expected at least 2 "+
			"(GO_MIN_VERSION, HELM_MAJOR) — the pattern has stopped matching and "+
			"this guard would pass vacuously", len(matches))
	}

	for _, m := range matches {
		name := m[1]
		consumer := regexp.MustCompile(`check_tool\s+\S+.*"\$` + name + `"`)
		if !consumer.MatchString(doctor) {
			t.Errorf("Taskfile declares %s but no check_tool call in doctor.sh "+
				"passes it as a minimum — the pin is inert", name)
		}
	}
}
