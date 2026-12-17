//go:build integration && linux

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// preflight_check_only_test.go drives the 5.1 check-only preflight
// through the REAL binary, in the hermetic sandbox of
// preflight_stamp_lifecycle_test.go: PATH holds no tools, so every required tool
// is missing. It pins the contracts other things consume — the `--json`
// document the tools plugin reads, the `--list-mandatory` lines the runner
// image's smoke test reads, and the exit statuses CI gates on.

// checkOnlyRangePattern is the shape of a --list-mandatory range field: a bare
// minimum such as ">=1.0.0" or ">=0.115.0", never an upper bound.
var checkOnlyRangePattern = regexp.MustCompile(`^>=\d+\.\d+\.\d+$`)

// checkOnlyRequiredCount is the number of required tools core checks.
const checkOnlyRequiredCount = 4

func TestPreflightListMandatoryPrintsRanges(t *testing.T) {
	env := newStampEnv(t)
	stdout, _ := env.mustRun(t, nil, "preflight", "--list-mandatory")
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != checkOnlyRequiredCount {
		t.Fatalf("--list-mandatory printed %d lines, want %d:\n%s", len(lines), checkOnlyRequiredCount, stdout)
	}
	visibility := map[string]string{}
	for _, line := range lines {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			t.Fatalf("line %q has %d tab-separated fields, want 3", line, len(fields))
		}
		if !checkOnlyRangePattern.MatchString(fields[1]) {
			t.Errorf("line %q: field 2 %q is not a range", line, fields[1])
		}
		visibility[fields[0]] = fields[2]
	}
	if visibility["mintaka"] != "private" || visibility["task"] != "public" {
		t.Errorf("visibility = %v, want mintaka private and task public", visibility)
	}
	env.assertNoMachineManagement(t)
}

// checkOnlyJSONDoc mirrors the documented --json schema (schemaVersion 1).
type checkOnlyJSONDoc struct {
	SchemaVersion int                 `json:"schemaVersion"`
	Platform      string              `json:"platform"`
	CI            bool                `json:"ci"`
	Tools         []checkOnlyJSONTool `json:"tools"`
}

// checkOnlyJSONTool is one tool row of [checkOnlyJSONDoc].
type checkOnlyJSONTool struct {
	Binary     string   `json:"binary"`
	Path       string   `json:"path"`
	Found      string   `json:"found"`
	Range      string   `json:"range"`
	Below      *string  `json:"below"`
	Verdict    string   `json:"verdict"`
	Hint       string   `json:"hint"`
	OtherPaths []string `json:"otherPaths"`
}

// TestPreflightJSONReportsMissingToolsWithHints pins the --json document for a
// sandbox where every tool is missing. CI, which never installs at runtime,
// gets the same lines plus the runner-image guidance.
func TestPreflightJSONReportsMissingToolsWithHints(t *testing.T) {
	tests := []struct {
		name string
		ci   bool
	}{
		{name: "local"},
		{name: "CI", ci: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := newStampEnv(t)
			doc := checkOnlyRunJSON(t, env, tc.ci)
			for _, tool := range doc.Tools {
				checkOnlyAssertMissingTool(t, tool)
			}
			env.assertNoMachineManagement(t)
		})
	}
}

// checkOnlyRunJSON runs `preflight --json` (in CI when ci) and decodes its
// document. CI gates on the missing tools, so only a local run must exit 0.
func checkOnlyRunJSON(t *testing.T, env stampEnv, ci bool) checkOnlyJSONDoc {
	t.Helper()
	extra := []string{"CI=" + strconv.FormatBool(ci)}
	stdout, stderr, code := env.run(t, extra, "preflight", "--json")
	if failed := code != 0; failed != ci {
		t.Fatalf("exit %d, want failure=%v\nstdout:\n%s\nstderr:\n%s", code, ci, stdout, stderr)
	}
	var doc checkOnlyJSONDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("--json stdout is not a JSON document: %v\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	if doc.SchemaVersion != 1 || doc.CI != ci || doc.Platform != runtime.GOOS+"/"+runtime.GOARCH {
		t.Errorf("header = {schemaVersion:%d ci:%v platform:%q}, want {1 %v %s/%s}",
			doc.SchemaVersion, doc.CI, doc.Platform, ci, runtime.GOOS, runtime.GOARCH)
	}
	if len(doc.Tools) != checkOnlyRequiredCount {
		t.Fatalf("--json listed %d tools, want %d", len(doc.Tools), checkOnlyRequiredCount)
	}
	return doc
}

// checkOnlyAssertMissingTool asserts one missing tool's row and hint. On the
// plugin's platform the hint's first line is exactly the plugin install, never
// followed by --required.
func checkOnlyAssertMissingTool(t *testing.T, tool checkOnlyJSONTool) {
	t.Helper()
	if tool.Verdict != "missing" || tool.Path != "" || tool.Found != "" || tool.OtherPaths == nil {
		t.Errorf("%s = %+v, want a missing tool with no path, no version and an empty otherPaths list", tool.Binary, tool)
	}
	if !checkOnlyRangePattern.MatchString(tool.Range) {
		t.Errorf("%s range %q is not a bare minimum", tool.Binary, tool.Range)
	}
	if tool.Below == nil || *tool.Below != "" {
		t.Errorf("%s below = %v, want the deprecated key present and always \"\"", tool.Binary, tool.Below)
	}
	if strings.Contains(tool.Hint, "--required") {
		t.Errorf("%s hint = %q offers --required, which install does not take", tool.Binary, tool.Hint)
	}
	if !strings.Contains(tool.Hint, "manually:") {
		t.Errorf("%s hint = %q, want a manual download", tool.Binary, tool.Hint)
	}
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return
	}
	want := "→ gol plugin install tools && gol tools install " + tool.Binary
	if first, _, _ := strings.Cut(tool.Hint, "\n"); first != want {
		t.Errorf("%s hint first line = %q, want %q", tool.Binary, first, want)
	}
}

// TestPreflightGatesOnlyInGatingModes pins the exit statuses: bare local mode
// reports and exits 0 even with every tool missing; --check and CI fail.
func TestPreflightGatesOnlyInGatingModes(t *testing.T) {
	tests := []struct {
		name     string
		env      []string
		args     []string
		wantFail bool
	}{
		{name: "bare local reports", args: []string{"preflight"}},
		{name: "bare local --json reports", args: []string{"preflight", "--json"}},
		{name: "--check gates", args: []string{"preflight", "--check"}, wantFail: true},
		{name: "--json --check gates", args: []string{"preflight", "--json", "--check"}, wantFail: true},
		{name: "bare CI gates", env: []string{"CI=true"}, args: []string{"preflight"}, wantFail: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := newStampEnv(t)
			stdout, stderr, code := env.run(t, tc.env, tc.args...)
			if failed := code != 0; failed != tc.wantFail {
				t.Fatalf("exit %d, want failure=%v\nstdout:\n%s\nstderr:\n%s", code, tc.wantFail, stdout, stderr)
			}
			if !strings.Contains(stdout+stderr, "manually:") {
				t.Errorf("no remediation hint in the output\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
			}
			env.assertNoMachineManagement(t)
		})
	}
}

// TestPreflightReportsThePathResolvedTool is the regression for the report that
// named a stale tool. aqua's bin dir holds a grype below the supported minimum,
// while the user's shell resolves a newer grype earlier on PATH: `preflight
// --json` must report exactly what PATH resolves. Assertions are on the
// effective reported path and version.
func TestPreflightReportsThePathResolvedTool(t *testing.T) {
	const (
		staleVersion = "0.87.0"
		newerVersion = "0.121.3"
	)
	env := newStampEnv(t)

	aquaRoot := filepath.Join(env.home, ".local", "share", "aquaproj-aqua")
	aquaBin := filepath.Join(aquaRoot, "bin")
	pathBin := filepath.Join(env.home, "path-bin")
	for _, dir := range []string{aquaBin, pathBin} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeScript(t, aquaBin, "grype", "#!/bin/sh\necho 'grype "+staleVersion+"'\n")
	writeScript(t, pathBin, "grype", "#!/bin/sh\necho 'grype "+newerVersion+"'\n")

	stdout, stderr := env.mustRun(t, []string{
		"AQUA_ROOT_DIR=" + aquaRoot,
		"PATH=" + pathBin + string(os.PathListSeparator) + aquaBin + string(os.PathListSeparator) + env.path,
	}, "preflight", "--json")

	var doc checkOnlyJSONDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("--json stdout is not a JSON document: %v\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	var grype *checkOnlyJSONTool
	for i := range doc.Tools {
		if doc.Tools[i].Binary == "grype" {
			grype = &doc.Tools[i]
		}
	}
	if grype == nil {
		t.Fatalf("grype is missing from the report:\n%s", stdout)
	}
	if want := filepath.Join(pathBin, "grype"); grype.Path != want || grype.Found != newerVersion || grype.Verdict != "in-range" {
		t.Errorf("grype = {path:%q found:%q verdict:%q}, want the PATH-resolved {%q %q in-range}",
			grype.Path, grype.Found, grype.Verdict, want, newerVersion)
	}
	if !slices.Contains(grype.OtherPaths, filepath.Join(aquaBin, "grype")) {
		t.Errorf("grype otherPaths = %v, want aqua's shadowed copy listed", grype.OtherPaths)
	}
}
