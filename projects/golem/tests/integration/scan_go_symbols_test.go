//go:build integration && linux

package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"udit.ca/golem/internal/scanpaths"
	"udit.ca/golem/internal/scans"
)

// The fixture binary is built from vendored stand-ins that carry the real module
// paths and these versions, so the build needs no network and no module cache.
// grype reads only the module version and the function symbols of a binary.
// html.Parse of symbolNetVersion is vulnerable and is called. unicode/norm of
// symbolTextVersion is linked, but none of its vulnerable functions is in it
// (GO-2026-5970 names Form and Iter methods).
const (
	symbolNetVersion  = "v0.17.0"
	symbolTextModule  = "golang.org/x/text"
	symbolTextVersion = "v0.38.0"
)

// Where the fixture installs the binary, and where pnpm's store keeps the same
// file.
const (
	symbolProject   = "projects/web"
	symbolInstalled = symbolProject + "/node_modules/.pnpm/tool@1.0.0/node_modules/tool/lib/tool"
	symbolStored    = symbolProject + "/" + scanpaths.PnpmStoreDir + "/v11/files/27/6de1-exec"
)

// symbolRecords is where, below the fixture, the record of a scan is saved.
const symbolRecords = "records"

var symbolSources = map[string]string{
	"go.mod": fmt.Sprintf("module example.com/tool\n\ngo 1.25\n\nrequire (\n\t%s %s\n\t%s %s\n)\n",
		scanModule, symbolNetVersion, symbolTextModule, symbolTextVersion),
	"vendor/modules.txt": fmt.Sprintf("# %s %s\n## explicit; go 1.25\n%s/html\n# %s %s\n## explicit; go 1.25\n%s/unicode/norm\n",
		scanModule, symbolNetVersion, scanModule, symbolTextModule, symbolTextVersion, symbolTextModule),
	"main.go": `package main

import (
	"os"

	"golang.org/x/net/html"
	"golang.org/x/text/unicode/norm"
)

func main() {
	println(html.Parse(os.Args[0]), norm.Version())
}
`,
	"vendor/golang.org/x/net/html/html.go": `package html

//go:noinline
func Parse(s string) int { return len(s) }
`,
	"vendor/golang.org/x/text/unicode/norm/norm.go": `package norm

//go:noinline
func Version() string { return "15.0.0" }
`,
}

// buildSymbolBinary builds the fixture program, outside any repository so that no
// scan reads its go.mod, and writes it to out.
func buildSymbolBinary(t *testing.T, out string) {
	t.Helper()
	src := t.TempDir()
	writeTree(t, src, symbolSources)
	cmd := exec.Command("go", "build", "-mod=vendor", "-trimpath", "-buildvcs=false", "-o", out, ".")
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "GOPROXY=off", "GOTOOLCHAIN=local", "CGO_ENABLED=0")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, output)
	}
}

// writeTree writes files, named with slashes relative to root.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		name := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, name, content)
	}
}

// symbolScanFixture is a repository holding the binary as pnpm installs it: in
// node_modules, and hard linked from the store beside it.
func symbolScanFixture(t *testing.T) string {
	t.Helper()
	root := repoFixture{versionYAML: "major: 1\nminor: 0\npatch: 0\n"}.scaffold(t)
	writeTree(t, root, map[string]string{
		symbolProject + "/node_modules/.modules.yaml": `{"virtualStoreDir": ".pnpm"}`,
	})
	installed := filepath.Join(root, filepath.FromSlash(symbolInstalled))
	stored := filepath.Join(root, filepath.FromSlash(symbolStored))
	for _, name := range []string{installed, stored} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	buildSymbolBinary(t, installed)
	if err := os.Link(installed, stored); err != nil {
		t.Fatal(err)
	}
	return root
}

// sarifFinding is one result of a grype SARIF report.
type sarifFinding struct {
	rule string
	// file is the location without a leading slash.
	file string
}

func sarifFindings(t *testing.T, data []byte) []sarifFinding {
	t.Helper()
	var report struct {
		Runs []struct {
			Results []struct {
				RuleID    string `json:"ruleId"`
				Locations []struct {
					PhysicalLocation struct {
						ArtifactLocation struct {
							URI string `json:"uri"`
						} `json:"artifactLocation"`
					} `json:"physicalLocation"`
				} `json:"locations"`
			} `json:"results"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatalf("decoding the SARIF: %v\n%s", err, data)
	}
	var findings []sarifFinding
	for _, run := range report.Runs {
		for _, r := range run.Results {
			f := sarifFinding{rule: r.RuleID}
			if len(r.Locations) > 0 {
				f.file = strings.TrimPrefix(r.Locations[0].PhysicalLocation.ArtifactLocation.URI, "/")
			}
			findings = append(findings, f)
		}
	}
	return findings
}

// findingRules returns the distinct rules, each an advisory in one package.
func findingRules(findings []sarifFinding) []string {
	rules := make([]string, 0, len(findings))
	for _, f := range findings {
		rules = append(rules, f.rule)
	}
	slices.Sort(rules)
	return slices.Compact(rules)
}

// grypeFindings runs grype itself, without any of golem's exclusions.
func grypeFindings(t *testing.T, source string) []sarifFinding {
	t.Helper()
	cmd := exec.Command("grype", source, "--quiet", "--output", "sarif")
	cmd.Env = append(os.Environ(), offlineGrypeDB...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("grype %s: %v", source, err)
	}
	return sarifFindings(t, out)
}

// onlyFile returns the single file matching pattern.
func onlyFile(t *testing.T, pattern, output string) string {
	t.Helper()
	names, err := filepath.Glob(pattern)
	if err != nil || len(names) != 1 {
		t.Fatalf("want one file matching %s, got %v (%v)\n%s", pattern, names, err, output)
	}
	return names[0]
}

// sbomScan builds the repository SBOM of root and scans it, returning the SPDX
// file, the findings and the output of the scan.
func sbomScan(t *testing.T, root string) (string, []sarifFinding, string) {
	t.Helper()
	env := append([]string{"HOME=" + os.Getenv("HOME")}, offlineGrypeDB...)
	out, exit := runGolemEnv(t, root, env, "build", "sbom", "--repo")
	if exit != 0 {
		t.Fatalf("build sbom: exit %d\n%s", exit, out)
	}
	spdx := onlyFile(t, filepath.Join(root, "artifacts", "sboms", "*.spdx.json"), out)
	out, exit = runGolemEnv(t, root, env, "validate", "security", "--record-dir", filepath.Join(root, symbolRecords))
	if exit != 0 {
		t.Fatalf("validate security: exit %d\n%s", exit, out)
	}
	report, err := os.ReadFile(onlyFile(t, filepath.Join(root, "artifacts", "sarif", "security", "*.sarif"), out))
	if err != nil {
		t.Fatal(err)
	}
	return spdx, sarifFindings(t, report), out
}

// assertRecorded checks that the record of the scan, which is made from grype's
// JSON report, agrees with the findings of its SARIF report.
func assertRecorded(t *testing.T, root string, rules []string) {
	t.Helper()
	data, err := os.ReadFile(onlyFile(t, filepath.Join(root, symbolRecords, "*.jsonl"), "no scan record"))
	if err != nil {
		t.Fatal(err)
	}
	var scan scans.Scan
	if err := json.Unmarshal(data, &scan); err != nil {
		t.Fatalf("want one record: %v\n%s", err, data)
	}
	if scan.Grype == "" || scan.DB.IsZero() || len(scan.Targets) != 1 {
		t.Fatalf("incomplete record: %s", data)
	}
	target := scan.Targets[0]
	if target.Kind != scans.KindRepo || !target.Symbols || target.Packages == nil || *target.Packages == 0 {
		t.Errorf("target is not described: %s", data)
	}
	recorded := make([]string, 0, len(target.Findings))
	for _, f := range target.Findings {
		if f.Severity == "" || f.Version == "" || f.Type == "" {
			t.Errorf("incomplete finding: %+v", f)
		}
		recorded = append(recorded, f.ID+"-"+f.Package)
	}
	slices.Sort(recorded)
	if !slices.Equal(recorded, rules) {
		t.Errorf("the record holds %v, the SARIF report %v", recorded, rules)
	}
}

// assertEachOnceInInstalled checks that every finding is in the installed binary
// and is reported once, so the copy in the store is not counted.
func assertEachOnceInInstalled(t *testing.T, findings []sarifFinding) {
	t.Helper()
	for _, f := range findings {
		if f.file != symbolInstalled {
			t.Errorf("%s is located at %q, want %q", f.rule, f.file, symbolInstalled)
		}
	}
	if rules := findingRules(findings); len(findings) != len(rules) {
		t.Errorf("%d results for %d findings, so a copy is counted: %v", len(findings), len(rules), findings)
	}
}

// An SBOM scan of a repository reports the Go findings a folder scan of it does:
// those of code that is linked in, each in the file it was found in, and once
// however many copies pnpm's store holds.
func TestSBOMScanMatchesFolderScanForGoBinaries(t *testing.T) {
	for _, tool := range []string{"syft", "grype"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed: %v", tool, err)
		}
	}
	requireGrypeDB(t)
	root := symbolScanFixture(t)

	spdx, scanned, out := sbomScan(t, root)
	rules := findingRules(scanned)
	if !slices.ContainsFunc(rules, func(r string) bool { return strings.HasSuffix(r, scanModule) }) {
		t.Fatalf("the SBOM scan reports %v, nothing in %s, which the binary calls\n%s", rules, scanModule, out)
	}

	folder := grypeFindings(t, "dir:"+root)
	// Control: the unfiltered folder scan reads the store copy too, so its
	// absence below is what Golem skipped.
	if !slices.ContainsFunc(folder, func(f sarifFinding) bool { return f.file == symbolStored }) {
		t.Fatalf("grype dir: reports nothing at %s: the fixture proves nothing: %v", symbolStored, folder)
	}
	if want := findingRules(folder); !slices.Equal(rules, want) {
		t.Errorf("SBOM scan reports %v, grype dir: reports %v", rules, want)
	}

	// Control: without the symbols, findings in code that is not linked in are
	// reported too.
	plain := findingRules(grypeFindings(t, "sbom:"+spdx))
	isText := func(r string) bool { return strings.HasSuffix(r, symbolTextModule) }
	if len(plain) <= len(rules) || !slices.ContainsFunc(plain, isText) {
		t.Errorf("the SPDX alone reports %v, want more than %v and a finding in %s", plain, rules, symbolTextModule)
	}
	if slices.ContainsFunc(rules, isText) {
		t.Errorf("SBOM scan reports %v, with code of %s that is not linked in", rules, symbolTextModule)
	}

	assertEachOnceInInstalled(t, scanned)
	assertRecorded(t, root, rules)
}
