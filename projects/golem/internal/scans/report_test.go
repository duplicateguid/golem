package scans

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// grypeSample is what grype 0.121.0 wrote with -o json for a folder with one
// ignored finding, without the fields that are not read, and with its first match
// repeated.
const grypeSample = "testdata/grype-report.json"

func TestReadReport(t *testing.T) {
	got, err := ReadReport(grypeSample)
	if err != nil {
		t.Fatal(err)
	}
	want := Report{
		Grype: "0.121.0", DB: time.Date(2026, 12, 26, 6, 18, 44, 0, time.UTC),
		Counts: Counts{Critical: 1, High: 1, Medium: 2}, Fixable: 3,
		Findings: []Finding{
			{ID: "GHSA-xvch-5gv4-984h", Severity: "critical", Package: "minimist", Version: "1.2.0", Type: "npm", Fixed: "1.2.6"},
			{ID: "GHSA-vh95-rmgr-6w4m", Severity: "medium", Package: "minimist", Version: "1.2.0", Type: "npm", Fixed: "1.2.3"},
			{ID: "GHSA-p8p7-x288-28g6", Severity: "medium", Package: "request", Version: "2.88.0", Type: "npm"},
			{ID: "GO-2026-5970", Severity: "high", Package: "golang.org/x/text", Version: "v0.3.0", Type: "go-module", Fixed: "0.39.0"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ReadReport() =\n%+v\nwant\n%+v", got, want)
	}
}

// reportWith is a grype report of an image with the given matches.
func reportWith(matches string) string {
	return `{"matches":` + matches + `,"source":{"type":"image"},"descriptor":{"name":"grype","version":"1"}}`
}

func matchWith(severity, fix string) string {
	return `[{"vulnerability":{"id":"A","severity":"` + severity + `","fix":` + fix + `},"artifact":{"name":"p","version":"1","type":"deb"}}]`
}

func TestReadReportCases(t *testing.T) {
	const noFix = `{"versions":[],"state":"unknown"}`
	tests := []struct {
		name    string
		report  string
		counts  Counts
		fixed   string
		wantErr bool
	}{
		{name: "nothing found", report: reportWith(`[]`)},
		{name: "low", report: reportWith(matchWith("Low", noFix)), counts: Counts{Low: 1}},
		{name: "negligible", report: reportWith(matchWith("Negligible", noFix)), counts: Counts{Negligible: 1}},
		{name: "unknown", report: reportWith(matchWith("Unknown", noFix)), counts: Counts{Unknown: 1}},
		{name: "a severity of a later grype", report: reportWith(matchWith("Dire", noFix)), counts: Counts{Unknown: 1}},
		{name: "several fixed versions", report: reportWith(matchWith("High", `{"versions":["1.1","2.0"],"state":"fixed"}`)), counts: Counts{High: 1}, fixed: "1.1, 2.0"},
		{name: "will not be fixed", report: reportWith(matchWith("High", `{"versions":["1.1"],"state":"wont-fix"}`)), counts: Counts{High: 1}},
		{name: "cut short", report: reportWith(`[]`)[:30], wantErr: true},
		{name: "empty", report: "", wantErr: true},
		{name: "no matches list", report: `{"descriptor":{"name":"grype"}}`, wantErr: true},
		{name: "of another tool", report: `{"matches":[],"descriptor":{"name":"other"}}`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "report.json")
			if err := os.WriteFile(path, []byte(tt.report), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := ReadReport(path)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ReadReport() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if got.Counts != tt.counts || !got.Image || got.Findings == nil || !got.DB.IsZero() {
				t.Errorf("ReadReport() = %+v, want the counts %+v of an image", got, tt.counts)
			}
			if fixable := got.Fixable == 1; fixable != (tt.fixed != "") {
				t.Errorf("Fixable = %d, want it to follow the fix %q", got.Fixable, tt.fixed)
			}
			if len(got.Findings) == 1 && got.Findings[0].Fixed != tt.fixed {
				t.Errorf("Fixed = %q, want %q", got.Findings[0].Fixed, tt.fixed)
			}
		})
	}
}

func TestReadReportWithoutAFile(t *testing.T) {
	if _, err := ReadReport(filepath.Join(t.TempDir(), "none.json")); err == nil {
		t.Error("ReadReport() of a missing file succeeded")
	}
}
