package validate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	pairedStem    = "app-1.2.3-sbom"
	pairedSPDXRel = "artifacts/sboms/" + pairedStem + ".spdx.json"
	pairedSyftRel = "artifacts/sboms/scan/" + pairedStem + ".syft.json"

	// The SPDXIDs have the shape syft writes: the package's syft-json id last.
	pairedSPDX = `{"creationInfo":{"creators":["Tool: syft-1.57.2"]},"packages":[` +
		`{"SPDXID":"SPDXRef-Package-go-module-golang.org-x-text-0680888fa96fb2b7"},` +
		`{"SPDXID":"SPDXRef-Package-npm-left-pad-6c440523903fe10a"},` +
		`{"SPDXID":"SPDXRef-DocumentRoot-Directory-app"}]}`
	matchingSyft = `{"artifacts":[{"id":"6c440523903fe10a"},{"id":"0680888fa96fb2b7"}]}`

	// An OS package: its id is the same whichever distro its purl names.
	debSPDX = `{"packages":[{"SPDXID":"SPDXRef-Package-deb-zlib1g-9f1c2a7b4d5e6f80","externalRefs":[` +
		`{"referenceType":"cpe23Type","referenceLocator":"cpe:2.3:a:zlib1g:zlib1g:1.2.13:*:*:*:*:*:*:*"},` +
		`{"referenceType":"purl","referenceLocator":"` + debPurl12 + `"}]}]}`
	debPurl12 = "pkg:deb/debian/zlib1g@1.2.13?arch=amd64&distro=debian-12"
	debPurl11 = "pkg:deb/debian/zlib1g@1.2.13?arch=amd64&distro=debian-11"

	unreachedWarning = "Go findings may include vulnerable code that is never reached"
)

// writeRepoFile writes content to the slash-separated path rel below root.
func writeRepoFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

// debSyft is a syft-json document listing the package of debSPDX under purl.
func debSyft(purl string) string {
	return `{"artifacts":[{"id":"9f1c2a7b4d5e6f80","purl":"` + purl + `"}]}`
}

// assertScanned checks that grype ran once, on the slash-separated wantScan
// below root, and that the report records it under its usual name.
func assertScanned(t *testing.T, rec *scanRecorder, root, wantScan string) {
	t.Helper()
	if len(rec.sbomArgs) != 1 {
		t.Fatalf("grype ran %d time(s), want 1", len(rec.sbomArgs))
	}
	if want := "sbom:" + filepath.Join(root, filepath.FromSlash(wantScan)); rec.sbomArgs[0][0] != want {
		t.Errorf("grype read %q, want %q", rec.sbomArgs[0][0], want)
	}

	// The report keeps the name it has always had, whichever file was read.
	prov := readProvenance(t, filepath.Join(sarifDirFor(root), pairedStem+".spdx.sarif"))
	if prov[0].SBOM != pairedSPDXRel || prov[0].ScannedSBOM != wantScan {
		t.Errorf("sbom = %q, scannedSbom = %q; want %q, %q",
			prov[0].SBOM, prov[0].ScannedSBOM, pairedSPDXRel, wantScan)
	}
}

// assertFallbackLog checks that the log holds every string of want, or, when
// want is empty, no fallback warning.
func assertFallbackLog(t *testing.T, out string, want []string) {
	t.Helper()
	assertLogContains(t, out, want, nil)
	if len(want) == 0 && strings.Contains(out, unreachedWarning) {
		t.Errorf("unexpected fallback warning in log:\n%s", out)
	}
}

// TestScanSecurity_ScansThePairedSyftJSON covers which file grype reads for an
// SPDX SBOM. Anything but a syft-json listing the same packages must lead to
// the SPDX, which can report too much but never too little, and say so.
func TestScanSecurity_ScansThePairedSyftJSON(t *testing.T) {
	tests := []struct {
		name     string
		files    map[string]string
		wantScan string
		wantLog  []string // empty means no fallback warning
	}{
		{
			name:     "matching pair",
			files:    map[string]string{pairedSPDXRel: pairedSPDX, pairedSyftRel: matchingSyft},
			wantScan: pairedSyftRel,
		},
		{
			name: "both list no packages",
			files: map[string]string{
				pairedSPDXRel: `{"packages":[{"SPDXID":"SPDXRef-DocumentRoot-Directory-app"}]}`,
				pairedSyftRel: `{"artifacts":[]}`,
			},
			wantScan: pairedSyftRel,
		},
		{
			name:     "matching package URL",
			files:    map[string]string{pairedSPDXRel: debSPDX, pairedSyftRel: debSyft(debPurl12)},
			wantScan: pairedSyftRel,
		},
		{
			name:     "same ids, another distro",
			files:    map[string]string{pairedSPDXRel: debSPDX, pairedSyftRel: debSyft(debPurl11)},
			wantScan: pairedSPDXRel,
			wantLog:  []string{unreachedWarning, errScanSBOMMismatch.Error()},
		},
		{
			name:     "pair lacks a package URL",
			files:    map[string]string{pairedSPDXRel: debSPDX, pairedSyftRel: debSyft("")},
			wantScan: pairedSPDXRel,
			wantLog:  []string{unreachedWarning, errScanSBOMMismatch.Error()},
		},
		{
			name:     "no pair",
			files:    map[string]string{pairedSPDXRel: pairedSPDX},
			wantScan: pairedSPDXRel,
			wantLog:  []string{unreachedWarning, "does not exist"},
		},
		{
			name: "pair of another version only",
			files: map[string]string{
				pairedSPDXRel: pairedSPDX,
				"artifacts/sboms/scan/app-1.2.2-sbom.syft.json": matchingSyft,
			},
			wantScan: pairedSPDXRel,
			wantLog:  []string{unreachedWarning, "does not exist"},
		},
		{
			name: "stale pair lacks a package",
			files: map[string]string{
				pairedSPDXRel: pairedSPDX,
				pairedSyftRel: `{"artifacts":[{"id":"6c440523903fe10a"}]}`,
			},
			wantScan: pairedSPDXRel,
			wantLog:  []string{unreachedWarning, errScanSBOMMismatch.Error()},
		},
		{
			name: "stale pair has a package the SPDX lacks",
			files: map[string]string{
				pairedSPDXRel: pairedSPDX,
				pairedSyftRel: `{"artifacts":[{"id":"6c440523903fe10a"},{"id":"0680888fa96fb2b7"},{"id":"ffff"}]}`,
			},
			wantScan: pairedSPDXRel,
			wantLog:  []string{unreachedWarning, errScanSBOMMismatch.Error()},
		},
		{
			name:     "truncated pair",
			files:    map[string]string{pairedSPDXRel: pairedSPDX, pairedSyftRel: matchingSyft[:20]},
			wantScan: pairedSPDXRel,
			wantLog:  []string{unreachedWarning, "cannot use"},
		},
		{
			name:     "pair without an artifacts list",
			files:    map[string]string{pairedSPDXRel: pairedSPDX, pairedSyftRel: `{}`},
			wantScan: pairedSPDXRel,
			wantLog:  []string{unreachedWarning, "no artifacts list"},
		},
		{
			name:     "pair cannot be read as a file",
			files:    map[string]string{pairedSPDXRel: pairedSPDX, pairedSyftRel + "/inside": ""},
			wantScan: pairedSPDXRel,
			wantLog:  []string{unreachedWarning, "cannot use"},
		},
		{
			name:     "SPDX without a packages list",
			files:    map[string]string{pairedSPDXRel: `{}`, pairedSyftRel: `{"artifacts":[]}`},
			wantScan: pairedSPDXRel,
			wantLog:  []string{unreachedWarning, "no packages list"},
		},
		{
			name:     "SPDX with a malformed packages list",
			files:    map[string]string{pairedSPDXRel: `{"packages":"none"}`, pairedSyftRel: matchingSyft},
			wantScan: pairedSPDXRel,
			wantLog:  []string{unreachedWarning, "cannot use"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := installScanRecorder(t)
			logs := captureLogs(t)
			root := t.TempDir()
			for rel, content := range tt.files {
				writeRepoFile(t, root, rel, content)
			}

			if err := ScanAndRecord(root, "artifacts/sboms", nil); err != nil {
				t.Fatalf("ScanAndRecord() error = %v", err)
			}

			assertScanned(t, rec, root, tt.wantScan)
			assertFallbackLog(t, logs(), tt.wantLog)
		})
	}
}

// TestSelectScanSBOM_OtherFormatsAreScannedAsTheyAre keeps the pairing to
// SPDX files: another SBOM has no pair, so there is nothing to warn about.
func TestSelectScanSBOM_OtherFormatsAreScannedAsTheyAre(t *testing.T) {
	logs := captureLogs(t)
	sbom := filepath.Join(t.TempDir(), "app.json")
	if got := selectScanSBOM(sbom); got != sbom {
		t.Errorf("selectScanSBOM(%q) = %q, want it unchanged", sbom, got)
	}
	if out := logs(); out != "" {
		t.Errorf("unexpected log output:\n%s", out)
	}
}
