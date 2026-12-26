package validate

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"udit.ca/golem/internal/cmdlog"
	"udit.ca/golem/internal/preflight/toolreq"
)

// ---------------------------------------------------------------------------
// Coverage for provenance: every SARIF report must record which cataloguer produced
// its findings, and failing to record it must fail the scan.
// ---------------------------------------------------------------------------

// readProvenance returns the provenance record stamped into each run of the
// SARIF report at path.
func readProvenance(t *testing.T, path string) []scanProvenance {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading SARIF: %v", err)
	}
	var doc struct {
		Runs []struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("parsing SARIF: %v", err)
	}
	out := make([]scanProvenance, 0, len(doc.Runs))
	for i, r := range doc.Runs {
		raw, ok := r.Properties[ProvenancePropertyKey]
		if !ok {
			t.Fatalf("runs[%d].properties has no %q", i, ProvenancePropertyKey)
		}
		var p scanProvenance
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatalf("parsing runs[%d] provenance: %v", i, err)
		}
		out = append(out, p)
	}
	return out
}

// testGolemVersion is the version a test pretends this Golem has.
const testGolemVersion = "9.8.7"

// setGolemVersion makes v the running Golem's version for the test.
func setGolemVersion(t *testing.T, v string) {
	t.Helper()
	orig := cmdlog.Version
	cmdlog.Version = v
	t.Cleanup(func() { cmdlog.Version = orig })
}

// supportedSyft reads syft's minimum and range from core's requirement table
// directly, so no test in this file restates them as literals.
func supportedSyft(t *testing.T) (minVersion, supportedRange string) {
	t.Helper()
	req, ok := toolreq.Lookup("syft")
	if !ok {
		t.Fatal("core declares no syft requirement")
	}
	return req.Min, req.Range()
}

func TestScanSecurity_StampsProvenanceIntoEverySARIF(t *testing.T) {
	setGolemVersion(t, testGolemVersion)
	pinned, syftRange := supportedSyft(t)

	tests := []struct {
		name     string
		sbom     string // SBOM content; "" means no SBOM directory at all
		emptyDir bool
		report   string
		want     scanProvenance
	}{
		{
			name:   "SBOM from the pinned syft",
			sbom:   `{"spdxVersion":"SPDX-2.3","creationInfo":{"creators":["Organization: Anchore, Inc","Tool: syft-` + pinned + `"]}}`,
			report: "app.sarif",
			want: scanProvenance{
				SchemaVersion: provenanceSchemaVersion, GolemVersion: testGolemVersion,
				ScanMode:          "sbom",
				Cataloguer:        cataloguerSyft,
				SBOM:              "artifacts/sboms/app.json",
				ScannedSBOM:       "artifacts/sboms/app.json",
				SBOMCreators:      []string{"Organization: Anchore, Inc", "Tool: syft-" + pinned},
				SyftVersion:       pinned,
				PinnedSyftVersion: pinned, SupportedSyftRange: syftRange,
			},
		},
		{
			name:   "SBOM from an unpinned syft",
			sbom:   `{"creationInfo":{"creators":["Tool: syft-0.1.0"]}}`,
			report: "app.sarif",
			want: scanProvenance{
				SchemaVersion: provenanceSchemaVersion, GolemVersion: testGolemVersion,
				ScanMode:          "sbom",
				Cataloguer:        cataloguerSyft,
				SBOM:              "artifacts/sboms/app.json",
				ScannedSBOM:       "artifacts/sboms/app.json",
				SBOMCreators:      []string{"Tool: syft-0.1.0"},
				SyftVersion:       "0.1.0",
				PinnedSyftVersion: pinned, SupportedSyftRange: syftRange,
			},
		},
		{
			name:   "SBOM that does not name its producer",
			sbom:   `{"bomFormat":"CycloneDX"}`,
			report: "app.sarif",
			want: scanProvenance{
				SchemaVersion: provenanceSchemaVersion, GolemVersion: testGolemVersion,
				ScanMode:          "sbom",
				Cataloguer:        cataloguerUnknown,
				SBOM:              "artifacts/sboms/app.json",
				ScannedSBOM:       "artifacts/sboms/app.json",
				SyftVersion:       unknownVersion,
				PinnedSyftVersion: pinned, SupportedSyftRange: syftRange,
			},
		},
		{
			name:   "SBOM produced by a tool other than syft",
			sbom:   `{"creationInfo":{"creators":["Tool: trivy-0.50.0"]}}`,
			report: "app.sarif",
			want: scanProvenance{
				SchemaVersion: provenanceSchemaVersion, GolemVersion: testGolemVersion,
				ScanMode:          "sbom",
				Cataloguer:        cataloguerUnknown,
				SBOM:              "artifacts/sboms/app.json",
				ScannedSBOM:       "artifacts/sboms/app.json",
				SBOMCreators:      []string{"Tool: trivy-0.50.0"},
				SyftVersion:       unknownVersion,
				PinnedSyftVersion: pinned, SupportedSyftRange: syftRange,
			},
		},
		{
			name:   "filesystem fallback, directory absent",
			report: "filesystem.sarif",
			want: scanProvenance{
				SchemaVersion: provenanceSchemaVersion, GolemVersion: testGolemVersion,
				ScanMode:          "filesystem",
				Cataloguer:        cataloguerGrypeEmbedded,
				FallbackReason:    fallbackAbsent.String(),
				Exclusions:        &scanExclusions{Applied: true, Count: 1},
				PinnedSyftVersion: pinned, SupportedSyftRange: syftRange,
			},
		},
		{
			name:     "filesystem fallback, directory empty",
			emptyDir: true,
			report:   "filesystem.sarif",
			want: scanProvenance{
				SchemaVersion: provenanceSchemaVersion, GolemVersion: testGolemVersion,
				ScanMode:          "filesystem",
				Cataloguer:        cataloguerGrypeEmbedded,
				FallbackReason:    fallbackEmpty.String(),
				Exclusions:        &scanExclusions{Applied: true, Count: 2},
				PinnedSyftVersion: pinned, SupportedSyftRange: syftRange,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			installScanRecorder(t)
			repoRoot := t.TempDir()
			sbomDir := filepath.Join(repoRoot, "artifacts", "sboms")
			if tt.emptyDir || tt.sbom != "" {
				if err := os.MkdirAll(sbomDir, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if tt.sbom != "" {
				if err := os.WriteFile(filepath.Join(sbomDir, "app.json"), []byte(tt.sbom), 0644); err != nil {
					t.Fatal(err)
				}
			}

			if err := ScanAndRecord(repoRoot, "artifacts/sboms", nil); err != nil {
				t.Fatalf("ScanAndRecord() error = %v", err)
			}

			got := readProvenance(t, filepath.Join(sarifDirFor(repoRoot), tt.report))
			if len(got) != 1 {
				t.Fatalf("got %d stamped runs, want 1", len(got))
			}
			assertProvenance(t, got[0], tt.want)
		})
	}
}

// TestScanSecurity_StampsEachSBOMsOwnProvenance scans several SBOMs from
// different producers in one run. Each report must carry the provenance of
// the SBOM it was scanned from; provenance computed once and reused across
// SBOMs would attribute one producer's findings to another.
func TestScanSecurity_StampsEachSBOMsOwnProvenance(t *testing.T) {
	setGolemVersion(t, testGolemVersion)
	pinned, syftRange := supportedSyft(t)
	sboms := map[string]string{
		"api.json":    `{"creationInfo":{"creators":["Tool: syft-` + pinned + `"]}}`,
		"web.json":    `{"creationInfo":{"creators":["Tool: trivy-0.50.0"]}}`,
		"worker.json": `{"creationInfo":{"creators":["Tool: syft-0.1.0"]}}`,
	}
	want := map[string]scanProvenance{
		"api.sarif": {
			SchemaVersion: provenanceSchemaVersion, GolemVersion: testGolemVersion, ScanMode: "sbom", Cataloguer: cataloguerSyft,
			SBOM: "artifacts/sboms/api.json", ScannedSBOM: "artifacts/sboms/api.json", SBOMCreators: []string{"Tool: syft-" + pinned},
			SyftVersion: pinned, PinnedSyftVersion: pinned, SupportedSyftRange: syftRange,
		},
		"web.sarif": {
			SchemaVersion: provenanceSchemaVersion, GolemVersion: testGolemVersion, ScanMode: "sbom", Cataloguer: cataloguerUnknown,
			SBOM: "artifacts/sboms/web.json", ScannedSBOM: "artifacts/sboms/web.json", SBOMCreators: []string{"Tool: trivy-0.50.0"},
			SyftVersion: unknownVersion, PinnedSyftVersion: pinned, SupportedSyftRange: syftRange,
		},
		"worker.sarif": {
			SchemaVersion: provenanceSchemaVersion, GolemVersion: testGolemVersion, ScanMode: "sbom", Cataloguer: cataloguerSyft,
			SBOM: "artifacts/sboms/worker.json", ScannedSBOM: "artifacts/sboms/worker.json", SBOMCreators: []string{"Tool: syft-0.1.0"},
			SyftVersion: "0.1.0", PinnedSyftVersion: pinned, SupportedSyftRange: syftRange,
		},
	}

	installScanRecorder(t)
	repoRoot := t.TempDir()
	sbomDir := filepath.Join(repoRoot, "artifacts", "sboms")
	if err := os.MkdirAll(sbomDir, 0755); err != nil {
		t.Fatal(err)
	}
	for name, content := range sboms {
		if err := os.WriteFile(filepath.Join(sbomDir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	if err := ScanAndRecord(repoRoot, "artifacts/sboms", nil); err != nil {
		t.Fatalf("ScanAndRecord() error = %v", err)
	}

	for report, w := range want {
		t.Run(report, func(t *testing.T) {
			got := readProvenance(t, filepath.Join(sarifDirFor(repoRoot), report))
			if len(got) != 1 {
				t.Fatalf("got %d stamped runs, want 1", len(got))
			}
			assertProvenance(t, got[0], w)
		})
	}
}

func assertProvenance(t *testing.T, got, want scanProvenance) {
	t.Helper()
	gotJSON, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("provenance mismatch\n got: %s\nwant: %s", gotJSON, wantJSON)
	}
}

// TestScanSecurity_UnattributableReportFailsTheScan asserts the third
// acceptance criterion: a failure to write the record never degrades to a
// green run with an unattributed report.
func TestScanSecurity_UnattributableReportFailsTheScan(t *testing.T) {
	tests := []struct {
		name       string
		withSBOM   bool
		sbom       string
		grypeSARIF string
		pinErr     error
		wantScan   bool
	}{
		{name: "SBOM mode, grype report has no runs", withSBOM: true, sbom: `{}`, grypeSARIF: `{"runs":[]}`, wantScan: true},
		{name: "filesystem mode, grype report is not JSON", grypeSARIF: `not json`, wantScan: true},
		{name: "SBOM mode, SBOM producer unreadable", withSBOM: true, sbom: `not json`, grypeSARIF: fakeSARIF, wantScan: false},
		{name: "SBOM mode, pin unavailable", withSBOM: true, sbom: `{}`, grypeSARIF: fakeSARIF, pinErr: errors.New("no pin"), wantScan: false},
		{name: "filesystem mode, pin unavailable", grypeSARIF: fakeSARIF, pinErr: errors.New("no pin"), wantScan: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scans := installSARIFWritingGrype(t, tt.grypeSARIF)
			if tt.pinErr != nil {
				orig := syftRequirementFn
				syftRequirementFn = func() (toolreq.Requirement, error) { return toolreq.Requirement{}, tt.pinErr }
				t.Cleanup(func() { syftRequirementFn = orig })
			}

			repoRoot := t.TempDir()
			if tt.withSBOM {
				dir := filepath.Join(repoRoot, "artifacts", "sboms")
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "app.json"), []byte(tt.sbom), 0644); err != nil {
					t.Fatal(err)
				}
			}

			err := ScanAndRecord(repoRoot, "artifacts/sboms", nil)
			if err == nil {
				t.Fatal("ScanAndRecord() error = nil, want a failure")
			}
			if !errors.Is(err, ErrSARIFUnattributed) {
				t.Errorf("ScanAndRecord() error = %v, want %v", err, ErrSARIFUnattributed)
			}
			if got := *scans > 0; got != tt.wantScan {
				t.Errorf("grype ran = %v, want %v", got, tt.wantScan)
			}
		})
	}
}

// runnerFunc adapts a function over a command's argv to the Runner interface.
type runnerFunc func(args []string) error

func (f runnerFunc) RunCmd(_ string, cmd *exec.Cmd) error {
	if cmd == nil {
		return nil
	}
	return f(cmd.Args)
}

// installSARIFWritingGrype stubs both grype seams to write content as the
// SARIF report, and returns a counter of scans performed.
func installSARIFWritingGrype(t *testing.T, content string) *int {
	t.Helper()
	count := 0
	write := func(args []string) error {
		count++
		for _, a := range args {
			if p, ok := strings.CutPrefix(a, "sarif="); ok {
				return os.WriteFile(p, []byte(content), 0644)
			}
		}
		return nil
	}

	origRunner, origCapture := Runner, RunGrypeCapture
	Runner = runnerFunc(func(cmd []string) error { return write(cmd) })
	RunGrypeCapture = func(args ...string) (string, string, error) { return "", "", write(args) }
	t.Cleanup(func() { Runner, RunGrypeCapture = origRunner, origCapture })
	return &count
}

func TestStampSARIFProvenance(t *testing.T) {
	prov := scanProvenance{SchemaVersion: provenanceSchemaVersion, GolemVersion: testGolemVersion, ScanMode: "sbom", Cataloguer: cataloguerSyft, PinnedSyftVersion: "1.0.0"}

	tests := []struct {
		name    string
		input   string
		wantErr bool
		check   func(t *testing.T, doc map[string]any)
	}{
		{
			name:  "adds a property bag where grype wrote none",
			input: `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"grype"}}}]}`,
		},
		{
			name:  "stamps every run and preserves existing properties",
			input: `{"runs":[{"properties":{"keep":"me"}},{"results":[]}]}`,
			check: func(t *testing.T, doc map[string]any) {
				props := doc["runs"].([]any)[0].(map[string]any)["properties"].(map[string]any)
				if props["keep"] != "me" {
					t.Errorf("existing property lost: %v", props)
				}
			},
		},
		{
			name:  "preserves unknown fields, large numbers and HTML characters",
			input: `{"$schema":"x","runs":[{"results":[{"rank":12345678901234567890,"message":{"text":"a < b & c"}}]}]}`,
			check: func(t *testing.T, doc map[string]any) {
				if doc["$schema"] != "x" {
					t.Errorf("unknown top-level field lost")
				}
				res := doc["runs"].([]any)[0].(map[string]any)["results"].([]any)[0].(map[string]any)
				if res["rank"].(json.Number).String() != "12345678901234567890" {
					t.Errorf("number rewritten: %v", res["rank"])
				}
				if res["message"].(map[string]any)["text"] != "a < b & c" {
					t.Errorf("text rewritten: %v", res["message"])
				}
			},
		},
		{name: "not JSON", input: `nope`, wantErr: true},
		{name: "trailing garbage after the report", input: `{"runs":[{}]} trailing`, wantErr: true},
		{name: "second JSON value after the report", input: `{"runs":[{}]}{"runs":[{}]}`, wantErr: true},
		{name: "trailing whitespace is accepted", input: "{\"runs\":[{}]}\n\n"},
		{name: "no runs key", input: `{}`, wantErr: true},
		{name: "empty runs", input: `{"runs":[]}`, wantErr: true},
		{name: "runs not an array", input: `{"runs":{}}`, wantErr: true},
		{name: "run not an object", input: `{"runs":[1]}`, wantErr: true},
		{name: "properties not an object", input: `{"runs":[{"properties":[]}]}`, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "r.sarif")
			if err := os.WriteFile(path, []byte(tt.input), 0644); err != nil {
				t.Fatal(err)
			}

			err := stampSARIFProvenance(path, prov)
			if tt.wantErr {
				if !errors.Is(err, ErrSARIFUnattributed) {
					t.Fatalf("error = %v, want %v", err, ErrSARIFUnattributed)
				}
				after, readErr := os.ReadFile(path)
				if readErr != nil {
					t.Fatal(readErr)
				}
				if string(after) != tt.input {
					t.Errorf("failed stamp modified the report: %q", after)
				}
				return
			}
			if err != nil {
				t.Fatalf("error = %v", err)
			}
			for _, got := range readProvenance(t, path) {
				assertProvenance(t, got, prov)
			}
			if tt.check != nil {
				tt.check(t, decodeGeneric(t, path))
			}
		})
	}
}

func TestStampSARIFProvenance_MissingReport(t *testing.T) {
	err := stampSARIFProvenance(filepath.Join(t.TempDir(), "absent.sarif"), scanProvenance{})
	if !errors.Is(err, ErrSARIFUnattributed) {
		t.Fatalf("error = %v, want %v", err, ErrSARIFUnattributed)
	}
}

func decodeGeneric(t *testing.T, path string) map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var doc map[string]any
	dec := json.NewDecoder(f)
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestSyftVersionFromCreators(t *testing.T) {
	tests := []struct {
		name     string
		creators []string
		want     string
	}{
		{name: "nil", creators: nil, want: unknownVersion},
		{name: "no syft", creators: []string{"Tool: trivy-0.50.0", "Organization: X"}, want: unknownVersion},
		{name: "syft", creators: []string{"Organization: Anchore, Inc", "Tool: syft-1.2.3"}, want: "1.2.3"},
		{name: "surrounding whitespace", creators: []string{"  Tool: syft-1.2.3 "}, want: "1.2.3"},
		{name: "empty version", creators: []string{"Tool: syft-"}, want: unknownVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := syftVersionFromCreators(tt.creators); got != tt.want {
				t.Errorf("syftVersionFromCreators() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDisplayPath(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(filepath.Dir(root), "elsewhere", "a.json")
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "beneath root", path: filepath.Join(root, "artifacts", "sboms", "a.json"), want: "artifacts/sboms/a.json"},
		{name: "outside root", path: outside, want: outside},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := displayPath(root, tt.path); got != tt.want {
				t.Errorf("displayPath() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestSyftRequirement_ReadsCoreRange pins the record's source: the syft row of
// core's requirement table, whose minimum becomes pinnedSyftVersion.
func TestSyftRequirement_ReadsCoreRange(t *testing.T) {
	got, err := syftRequirement()
	if err != nil {
		t.Fatal(err)
	}
	wantMin, wantRange := supportedSyft(t)
	if got.Min != wantMin || got.Range() != wantRange {
		t.Errorf("syftRequirement() = %s %s, want %s %s", got.Min, got.Range(), wantMin, wantRange)
	}
}

// TestStampSARIFProvenance_PreservesReportMode guards against the rewrite
// widening access to a vulnerability report: the stamped file must keep the
// permissions grype created it with, whatever they were.
func TestStampSARIFProvenance_PreservesReportMode(t *testing.T) {
	for _, mode := range []os.FileMode{0600, 0640, 0644} {
		t.Run(mode.String(), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "r.sarif")
			if err := os.WriteFile(path, []byte(fakeSARIF), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}

			if err := stampSARIFProvenance(path, scanProvenance{}); err != nil {
				t.Fatalf("error = %v", err)
			}

			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != mode {
				t.Errorf("mode after stamping = %v, want %v", got, mode)
			}
		})
	}
}

// TestWriteFileAtomic pins that a report is either replaced whole or left as
// it was: a failed write reports the failure, leaves the destination intact
// and leaves no temporary file behind.
func TestWriteFileAtomic(t *testing.T) {
	tests := []struct {
		name string
		// setup prepares dir and returns the path to write.
		setup   func(t *testing.T, dir string) string
		wantErr bool
	}{
		{
			name: "replaces the report with the requested mode",
			setup: func(t *testing.T, dir string) string {
				path := filepath.Join(dir, "r.sarif")
				if err := os.WriteFile(path, []byte("old"), 0644); err != nil {
					t.Fatal(err)
				}
				return path
			},
		},
		{
			name: "directory missing",
			setup: func(_ *testing.T, dir string) string {
				return filepath.Join(dir, "no", "such", "dir", "r.sarif")
			},
			wantErr: true,
		},
		{
			// rename(2) cannot replace a non-empty directory, so the write
			// fails at its last step, after the temporary file exists.
			name: "destination cannot be replaced",
			setup: func(t *testing.T, dir string) string {
				path := filepath.Join(dir, "r.sarif")
				if err := os.MkdirAll(filepath.Join(path, "keep"), 0755); err != nil {
					t.Fatal(err)
				}
				return path
			},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := tt.setup(t, dir)
			before := countEntries(t, dir)

			err := writeFileAtomic(path, []byte("{}"), 0600)

			if tt.wantErr {
				if err == nil {
					t.Fatal("writeFileAtomic() error = nil, want failure")
				}
				if after := countEntries(t, dir); after != before {
					t.Errorf("directory holds %d entries after a failed write, want the %d it had", after, before)
				}
				return
			}
			assertAtomicWrite(t, err, path, dir)
		})
	}
}

func assertAtomicWrite(t *testing.T, err error, path, dir string) {
	t.Helper()
	if err != nil {
		t.Fatalf("writeFileAtomic() error = %v", err)
	}
	got, readErr := os.ReadFile(path)
	if readErr != nil || string(got) != "{}" {
		t.Errorf("report = %q (%v), want %q", got, readErr, "{}")
	}
	info, statErr := os.Stat(path)
	if statErr != nil {
		t.Fatalf("stat report: %v", statErr)
	}
	if info.Mode().Perm() != 0600 {
		t.Errorf("report mode = %v, want 0600", info.Mode().Perm())
	}
	if n := countEntries(t, dir); n != 1 {
		t.Errorf("directory holds %d entries, want only the report", n)
	}
}

func countEntries(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("listing %s: %v", dir, err)
	}
	return len(entries)
}

func TestRunningGolemVersion(t *testing.T) {
	tests := []struct{ name, set, want string }{
		{"set by the cmd package", testGolemVersion, testGolemVersion},
		{"not set", "", unknownVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setGolemVersion(t, tt.set)
			if got := runningGolemVersion(); got != tt.want {
				t.Errorf("runningGolemVersion() = %q, want %q", got, tt.want)
			}
		})
	}
}
