package preflight

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// report_json_test.go pins the `gol preflight --json` machine contract
// (schemaVersion 1). The tools plugin reads it through $GOLEM_BIN, so a
// renamed, removed or retyped field is a breaking change that must bump
// [JSONSchemaVersion] — these tests are what make such a change fail loudly.

// rangeTestJSONReport is a report with one row per verdict.
func rangeTestJSONReport(t *testing.T) Report {
	t.Helper()
	// No required tool is private today, so one row is marked to pin that the
	// flag reaches the document.
	private := rangeTestReq(t, "syft")
	private.Private = true
	return Report{Tools: []ToolStatus{
		{Requirement: private, Name: "syft", Verdict: VerdictInRange,
			ResolvedPath: "/home/u/.local/bin/syft", ResolvedVersion: "1.46.0"},
		{Requirement: rangeTestReq(t, "helm"), Name: "helm", Verdict: VerdictMissing},
		{Requirement: rangeTestReq(t, "task"), Name: "task", Verdict: VerdictOutOfRange,
			ResolvedPath: "/usr/bin/task", ResolvedVersion: "3.12.0", OtherPaths: []string{"/opt/bin/task"}},
		{Requirement: rangeTestReq(t, "gh"), Name: "gh", Verdict: VerdictUnrecognized,
			ResolvedPath: "/usr/bin/gh", VersionErr: errors.New("could not determine the version of gh")},
		{Requirement: rangeTestReq(t, "kubectl"), Name: "kubectl", Verdict: VerdictUnverifiable,
			ResolvedPath: "/usr/bin/kubectl", VersionErr: errors.New("deadline exceeded")},
	}}
}

// TestNewJSONReport_Fields checks the document field by field.
func TestNewJSONReport_Fields(t *testing.T) {
	opts := toolreq.HintOptions{Platform: rangeTestLinux}
	doc := NewJSONReport(rangeTestJSONReport(t), "5.1.0", opts)

	if doc.SchemaVersion != 1 || JSONSchemaVersion != 1 {
		t.Errorf("schemaVersion = %d (const %d), want 1", doc.SchemaVersion, JSONSchemaVersion)
	}
	if doc.CLIVersion != "5.1.0" || doc.Platform != "linux/amd64" || doc.CI {
		t.Errorf("header = %q %q ci=%v, want 5.1.0 linux/amd64 ci=false", doc.CLIVersion, doc.Platform, doc.CI)
	}
	if len(doc.Tools) != 5 {
		t.Fatalf("tools = %d entries, want 5", len(doc.Tools))
	}

	want := []JSONTool{
		{Binary: "syft", Path: "/home/u/.local/bin/syft", Found: "1.46.0", Range: ">=1.46.0", Min: "1.46.0",
			Private: true, Operations: []string{"sbom"}, Verdict: "in-range", OtherPaths: []string{}},
		{Binary: "helm", Range: ">=3.16.3", Min: "3.16.3", Operations: []string{"deploy"},
			Verdict: "missing", Hint: toolreq.Hint(rangeTestReqs(t, "helm"), opts), OtherPaths: []string{}},
		{Binary: "task", Path: "/usr/bin/task", Found: "3.12.0", Range: ">=3.40.0", Min: "3.40.0",
			Operations: []string{"build", "test", "deploy", "publish"}, Verdict: "out-of-range",
			Hint: toolreq.Hint(rangeTestReqs(t, "task"), opts), OtherPaths: []string{"/opt/bin/task"}},
		{Binary: "gh", Path: "/usr/bin/gh", Range: ">=2.66.0", Min: "2.66.0",
			Operations: []string{"publish"}, Verdict: "unrecognized", Error: "could not determine the version of gh",
			Hint: "→ " + VersionUnrecognizedRemediation, OtherPaths: []string{}},
		{Binary: "kubectl", Path: "/usr/bin/kubectl", Range: ">=1.32.0", Min: "1.32.0",
			Operations: []string{"deploy"}, Verdict: "unverifiable", Error: "deadline exceeded", OtherPaths: []string{}},
	}
	for i, w := range want {
		rangeTestAssertJSONTool(t, doc.Tools[i], w)
	}
}

// rangeTestAssertJSONTool compares two entries. reflect.DeepEqual tells a nil
// slice from an empty one, so a list that would marshal as null fails here.
func rangeTestAssertJSONTool(t *testing.T, got, want JSONTool) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tool entry = %#v\nwant         %#v", got, want)
	}
}

// TestNewJSONReport_CIHint asserts the CI flag is reported and selects the
// runner-image line of the hint, so --json and the CI error never disagree.
func TestNewJSONReport_CIHint(t *testing.T) {
	opts := toolreq.HintOptions{Platform: toolreq.Platform{OS: "darwin", Arch: "arm64"}, CI: true}
	doc := NewJSONReport(rangeTestJSONReport(t), "5.1.0", opts)
	if !doc.CI || doc.Platform != "darwin/arm64" {
		t.Errorf("ci=%v platform=%q, want true darwin/arm64", doc.CI, doc.Platform)
	}
	helm := doc.Tools[1]
	if !strings.Contains(helm.Hint, toolreq.CIImageHint) {
		t.Errorf("CI hint %q lacks the runner-image line", helm.Hint)
	}
	if strings.Contains(helm.Hint, "gol plugin install tools") {
		t.Errorf("darwin/arm64 hint %q must not offer the linux/amd64-only plugin", helm.Hint)
	}
}

// TestJSONReport_KeySet round-trips the document through encoding/json and pins
// the exact key set at both levels, so a renamed or dropped field fails here
// rather than in the tools plugin.
func TestJSONReport_KeySet(t *testing.T) {
	raw, err := json.MarshalIndent(NewJSONReport(rangeTestJSONReport(t), "5.1.0",
		toolreq.HintOptions{Platform: rangeTestLinux}), "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"otherPaths": []`) {
		t.Errorf("an empty otherPaths must marshal as [], got:\n%s", raw)
	}
	if strings.Contains(string(raw), "null") {
		t.Errorf("the document must contain no null, got:\n%s", raw)
	}

	var doc struct {
		Header map[string]json.RawMessage
		Tools  []map[string]json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(raw, &doc.Header); err != nil {
		t.Fatalf("unmarshal header: %v", err)
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal tools: %v", err)
	}
	rangeTestAssertKeys(t, "document", doc.Header, []string{"schemaVersion", "cliVersion", "platform", "ci", "tools"})
	wantTool := []string{"binary", "path", "found", "range", "min", "below", "private",
		"operations", "verdict", "error", "hint", "otherPaths"}
	for _, tool := range doc.Tools {
		rangeTestAssertKeys(t, "tool", tool, wantTool)
	}
}

// rangeTestAssertKeys asserts m has exactly the keys want.
func rangeTestAssertKeys(t *testing.T, what string, m map[string]json.RawMessage, want []string) {
	t.Helper()
	got := make([]string, 0, len(m))
	for k := range m {
		got = append(got, k)
	}
	sort.Strings(got)
	want = slices.Clone(want)
	sort.Strings(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s keys = %v, want exactly %v", what, got, want)
	}
}

// TestNewJSONReport_BelowIsDeprecatedAndEmpty pins the 6.0-removal contract:
// schemaVersion 1 still emits the "below" key, but tools have no upper bound,
// so its value is always "" and the range is a bare minimum.
func TestNewJSONReport_BelowIsDeprecatedAndEmpty(t *testing.T) {
	doc := NewJSONReport(rangeTestJSONReport(t), "5.1.0", toolreq.HintOptions{Platform: rangeTestLinux})
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back struct {
		Tools []struct {
			Binary, Range, Min string
			Below              *string
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, tool := range back.Tools {
		if tool.Below == nil || *tool.Below != "" {
			t.Errorf("%s below = %v, want the key present and \"\"", tool.Binary, tool.Below)
		}
		if tool.Range != ">="+tool.Min {
			t.Errorf("%s range = %q, want %q", tool.Binary, tool.Range, ">="+tool.Min)
		}
	}
}

// TestNewJSONReport_EmptyReport asserts tools is [] rather than null.
func TestNewJSONReport_EmptyReport(t *testing.T) {
	raw, err := json.Marshal(NewJSONReport(Report{}, "", toolreq.HintOptions{}))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"tools":[]`) {
		t.Errorf("empty report = %s, want \"tools\":[]", raw)
	}
}
