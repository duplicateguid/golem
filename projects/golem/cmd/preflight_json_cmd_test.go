package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// preflight_json_cmd_test.go covers `gol preflight --json`, the
// machine contract the opt-in tools plugin reads instead of re-implementing
// the probes: stdout is exactly one [preflight.JSONReport] document, and the
// exit status is the one text mode would have produced.

// rangeCmdDecodeJSONReport decodes stdout as exactly one JSONReport, rejecting
// unknown fields and any trailing output, so a stray line of styled report or
// a renamed field fails the test.
func rangeCmdDecodeJSONReport(t *testing.T, stdout string) preflight.JSONReport {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	dec.DisallowUnknownFields()
	var doc preflight.JSONReport
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("stdout is not a JSONReport: %v\n%s", err, stdout)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		t.Fatalf("stdout has output after the JSON document (%v):\n%s", err, stdout)
	}
	return doc
}

// rangeCmdJSONTool returns the named tool from a decoded document.
func rangeCmdJSONTool(t *testing.T, doc preflight.JSONReport, binary string) preflight.JSONTool {
	t.Helper()
	for _, tool := range doc.Tools {
		if tool.Binary == binary {
			return tool
		}
	}
	t.Fatalf("JSON document has no %q tool: %+v", binary, doc.Tools)
	return preflight.JSONTool{}
}

// TestRunPreflightReport_JSONDocument asserts the document's envelope — schema
// version, CLI version, the platform hints were rendered for and the CI
// policy — and the per-tool fields for a present, a missing and an
// unrecognized tool, on and off the plugin's platform.
func TestRunPreflightReport_JSONDocument(t *testing.T) {
	tests := []struct {
		name     string
		platform toolreq.Platform
		ci       bool
	}{
		{name: "linux/amd64 local", platform: rangeCmdLinuxAMD64},
		{name: "linux/amd64 CI", platform: rangeCmdLinuxAMD64, ci: true},
		{name: "darwin/arm64 local", platform: toolreq.Platform{OS: "darwin", Arch: "arm64"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubPreflightReportSeams(t)
			swapFunc(t, &preflightJSON, true)
			swapFunc(t, &hintPlatformFn, func() toolreq.Platform { return tc.platform })
			swapFunc(t, &isCIFn, func() bool { return tc.ci })
			swapFunc(t, &buildReportFn, func(preflight.ReportOptions) preflight.Report {
				return preflight.Report{Tools: []preflight.ToolStatus{
					rangeCmdTool(t, "grype", "", preflight.VerdictMissing),
					rangeCmdTool(t, "syft", "", preflight.VerdictUnrecognized),
					rangeCmdTool(t, "mintaka", "1.2.0", preflight.VerdictInRange),
				}}
			})

			cmd, out, errBuf := newPreflightTestCmd()
			err := runPreflightReport(cmd, false)
			if (err != nil) != tc.ci {
				t.Fatalf("err = %v, want error only in CI", err)
			}
			if !tc.ci && !strings.Contains(errBuf.String(), "warning: preflight failed") {
				t.Errorf("bare local --json must still warn on stderr; got:\n%s", errBuf.String())
			}

			doc := rangeCmdDecodeJSONReport(t, out.String())
			assertJSONEnvelope(t, doc, tc.platform, tc.ci)
			assertJSONMissingGrype(t, rangeCmdJSONTool(t, doc, "grype"), toolreq.HintOptions{
				Platform: tc.platform, CI: tc.ci,
			})
			assertJSONInRangeMintaka(t, rangeCmdJSONTool(t, doc, "mintaka"))
			if syft := rangeCmdJSONTool(t, doc, "syft"); syft.Verdict != "unrecognized" || syft.Error != "probe failed" {
				t.Errorf("syft = %+v, want verdict unrecognized with the probe error", syft)
			}
			if !strings.Contains(out.String(), `"otherPaths": []`) {
				t.Errorf("otherPaths must serialize as [] (never null):\n%s", out.String())
			}
		})
	}
}

// assertJSONEnvelope checks the document-level fields.
func assertJSONEnvelope(t *testing.T, doc preflight.JSONReport, p toolreq.Platform, ci bool) {
	t.Helper()
	if doc.SchemaVersion != 1 {
		t.Errorf("schemaVersion = %d, want 1", doc.SchemaVersion)
	}
	if doc.CLIVersion != Version {
		t.Errorf("cliVersion = %q, want %q", doc.CLIVersion, Version)
	}
	if want := p.OS + "/" + p.Arch; doc.Platform != want {
		t.Errorf("platform = %q, want %q", doc.Platform, want)
	}
	if doc.CI != ci {
		t.Errorf("ci = %t, want %t", doc.CI, ci)
	}
	if len(doc.Tools) != 3 || doc.Tools[0].Binary != "grype" || doc.Tools[2].Binary != "mintaka" {
		t.Errorf("tools = %+v, want grype, syft, mintaka in report order", doc.Tools)
	}
}

// assertJSONMissingGrype checks a missing tool's row and its hint.
func assertJSONMissingGrype(t *testing.T, grype preflight.JSONTool, opts toolreq.HintOptions) {
	t.Helper()
	p, ci := opts.Platform, opts.CI
	if grype.Path != "" || grype.Found != "" || grype.Verdict != "missing" || grype.Error != "" {
		t.Errorf("grype = %+v, want path/found/error empty and verdict missing", grype)
	}
	if grype.Range != ">=0.115.0" || grype.Min != "0.115.0" || grype.Below != "" {
		t.Errorf("grype range = %q min %q below %q, want >=0.115.0 min 0.115.0 and the deprecated below always empty",
			grype.Range, grype.Min, grype.Below)
	}
	req, _ := toolreq.Lookup("grype")
	if want := toolreq.Hint([]toolreq.Requirement{req}, opts); grype.Hint != want {
		t.Errorf("hint = %q, want the shared hint %q", grype.Hint, want)
	}
	plugin := toolreq.PluginAvailable(p)
	if got := strings.Contains(grype.Hint, "gol plugin install tools && gol tools install grype"); got != plugin {
		t.Errorf("hint offers the plugin = %t, want %t:\n%s", got, plugin, grype.Hint)
	}
	if !strings.Contains(grype.Hint, "gh release download") {
		t.Errorf("hint lacks the manual download:\n%s", grype.Hint)
	}
	if got := strings.Contains(grype.Hint, toolreq.CIImageHint); got != ci {
		t.Errorf("hint has the CI image line = %t, want %t:\n%s", got, ci, grype.Hint)
	}
	if strings.Contains(grype.Hint, "--required") {
		t.Errorf("hint offers the retired --required flag:\n%s", grype.Hint)
	}
}

// assertJSONInRangeMintaka checks an in-range, private tool's row.
func assertJSONInRangeMintaka(t *testing.T, m preflight.JSONTool) {
	t.Helper()
	want := preflight.JSONTool{
		Binary: "mintaka", Path: "/usr/local/bin/mintaka", Found: "1.2.0",
		Range: ">=1.2.0", Min: "1.2.0", Below: "", Private: true,
		Operations: []string{"version"}, Verdict: "in-range", OtherPaths: []string{},
	}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("mintaka = %+v, want %+v", m, want)
	}
}

// TestRunPreflightReport_JSONExitParity asserts --json never changes the exit
// status: for every finding and every mode, the JSON run fails exactly when
// the text run fails, with the same error.
func TestRunPreflightReport_JSONExitParity(t *testing.T) {
	for _, tc := range rangeCmdGateScenarios(t) {
		for _, mode := range gateModes() {
			t.Run(tc.name+"/"+mode.name, func(t *testing.T) {
				text := rangeCmdRunReportMode(t, tc.report, mode, false)
				asJSON := rangeCmdRunReportMode(t, tc.report, mode, true)
				if (text == nil) != (asJSON == nil) {
					t.Fatalf("text err = %v, --json err = %v: the exit status differs", text, asJSON)
				}
				if text != nil && text.Error() != asJSON.Error() {
					t.Errorf("text err = %q, --json err = %q", text, asJSON)
				}
			})
		}
	}
}

// rangeCmdRunReportMode runs `gol preflight` once in mode, as text or JSON,
// and returns its error. A JSON run's stdout must be a valid document.
func rangeCmdRunReportMode(t *testing.T, report preflight.Report, mode gateMode, asJSON bool) error {
	t.Helper()
	stubPreflightReportSeams(t)
	swapFunc(t, &isCIFn, func() bool { return mode.ci })
	swapFunc(t, &preflightJSON, asJSON)
	swapFunc(t, &buildReportFn, func(preflight.ReportOptions) preflight.Report { return report })
	cmd, out, _ := newPreflightTestCmd()
	err := runPreflightReport(cmd, mode.checkOnly)
	if asJSON {
		_ = rangeCmdDecodeJSONReport(t, out.String())
	}
	return err
}

// TestWritePreflightJSON_WriteError asserts a failed write is an error, never a
// silently truncated document.
func TestWritePreflightJSON_WriteError(t *testing.T) {
	err := writePreflightJSON(failingWriter{}, preflight.Report{}, rangeCmdHints(false))
	if err == nil || !strings.Contains(err.Error(), "write preflight JSON") {
		t.Fatalf("err = %v, want a wrapped write error", err)
	}
	var buf bytes.Buffer
	if err := writePreflightJSON(&buf, preflight.Report{}, rangeCmdHints(false)); err != nil {
		t.Fatalf("writePreflightJSON = %v, want nil", err)
	}
	if doc := rangeCmdDecodeJSONReport(t, buf.String()); doc.Tools == nil {
		t.Error("an empty report must serialize tools as [], never null")
	}
}
