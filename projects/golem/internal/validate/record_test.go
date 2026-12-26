package validate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"udit.ca/golem/internal/live"
	"udit.ca/golem/internal/scans"
)

const (
	jsonOutput  = "json="
	sarifOutput = "sarif="
	// recordedRepo is the origin remote of the scanned repositories.
	recordedRepo = "https://github.com/acme/shop.git"

	emptyReport = `{"matches":[],"source":{"type":"directory"},"descriptor":{"name":"grype","version":"0.121.2"}}`
	imageReport = `{"matches":[{"vulnerability":{"id":"CVE-1","severity":"High","fix":{"versions":["2"],"state":"fixed"}},` +
		`"artifact":{"name":"p","version":"1","type":"deb"}}],"source":{"type":"image"},` +
		`"descriptor":{"name":"grype","version":"0.121.2","db":{"status":{"built":"2026-12-25T08:00:00Z"}}}}`
)

// grypeRun is how a fake grype behaves: what it writes as JSON report, and how it
// ends with and without having been asked for one.
type grypeRun struct {
	report    string
	exit      int
	exitPlain int
}

// fakeGrype stands in for grype in both modes and counts the runs.
type fakeGrype struct {
	run func(source string) grypeRun
	// intercept, if set, may take over a run, for the ways of failing that
	// grypeRun cannot describe.
	intercept func(args []string) (handled bool, err error)
	mu        sync.Mutex
	args      [][]string
}

func (f *fakeGrype) RunCmd(label string, cmd *exec.Cmd) error {
	if err := f.exec(cmd.Args[1:]); err != nil {
		return fmt.Errorf("%s exited with error: %w", label, err)
	}
	return nil
}

func (f *fakeGrype) exec(args []string) error {
	f.mu.Lock()
	f.args = append(f.args, args)
	f.mu.Unlock()
	if f.intercept != nil {
		if handled, err := f.intercept(args); handled {
			return err
		}
	}
	if err := emitFakeSARIF(args); err != nil {
		return err
	}
	run := f.run(args[0])
	if path, ok := outputPath(args, jsonOutput); ok {
		if err := os.WriteFile(path, []byte(run.report), 0o600); err != nil {
			return err
		}
		return exitError(run.exit)
	}
	return exitError(run.exitPlain)
}

// outputPath is the file that args ask grype to write the output of prefix to.
func outputPath(args []string, prefix string) (string, bool) {
	for _, a := range args {
		if path, ok := strings.CutPrefix(a, prefix); ok {
			return path, true
		}
	}
	return "", false
}

// truncateSARIF leaves the SARIF report of a run empty, as a full disk does.
func truncateSARIF(args []string, exit int) error {
	path, _ := outputPath(args, sarifOutput)
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		return err
	}
	return exitError(exit)
}

// jsonReports are the reports for the record that are on the disk.
func jsonReports(t *testing.T, root string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(sarifDirFor(root), ".record-*", "*.json"))
	if err != nil {
		t.Error(err)
	}
	return found
}

// exitError is the error of a process that ended with code, or nil for 0.
func exitError(code int) error {
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperProcess")
	cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1", fmt.Sprintf("HELPER_EXIT=%d", code))
	return cmd.Run()
}

func installFakeGrype(t *testing.T, run func(source string) grypeRun) *fakeGrype {
	t.Helper()
	f := &fakeGrype{run: run}
	origRunner, origCapture := Runner, RunGrypeCapture
	Runner = f
	RunGrypeCapture = func(args ...string) (string, string, error) { return "", "", f.exec(args) }
	t.Cleanup(func() { Runner, RunGrypeCapture = origRunner, origCapture })
	return f
}

// scannedRepo is a git repository with the given files.
func scannedRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", recordedRepo}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for rel, content := range files {
		writeRepoFile(t, root, rel, content)
	}
	return root
}

// savedScans reads the records in dir.
func savedScans(t *testing.T, dir string) []scans.Scan {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "github.com_acme_shop.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var saved []scans.Scan
	for line := range strings.Lines(string(data)) {
		var s scans.Scan
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			t.Fatalf("%v in %s", err, line)
		}
		saved = append(saved, s)
	}
	return saved
}

// TestScanAndRecord_OutcomeIsThatOfTheScan covers how grype can end, for an SBOM
// and for the filesystem: the record follows the scan, never the other way.
func TestScanAndRecord_OutcomeIsThatOfTheScan(t *testing.T) {
	tests := []struct {
		name      string
		run       grypeRun
		wantExit  int
		wantSaved bool
		wantRuns  int
	}{
		{"passes", grypeRun{report: emptyReport}, 0, true, 1},
		{"fails on findings", grypeRun{report: imageReport, exit: 2, exitPlain: 2}, 2, true, 1},
		{"fails after writing", grypeRun{report: imageReport, exit: 1, exitPlain: 1}, 1, false, 2},
		{"passes with a report that is not grype's", grypeRun{report: `{}`}, 0, false, 1},
		{"passes with a report cut short", grypeRun{report: emptyReport[:20]}, 0, false, 1},
		{"fails only for the report", grypeRun{report: emptyReport[:20], exit: 1}, 0, false, 2},
		{"fails for the report and on findings", grypeRun{report: emptyReport[:20], exit: 1, exitPlain: 2}, 2, false, 2},
	}
	modes := map[string]map[string]string{
		"sbom":       {pairedSPDXRel: pairedSPDX},
		"filesystem": nil,
	}
	for mode, files := range modes {
		for _, tt := range tests {
			t.Run(mode+" "+tt.name, func(t *testing.T) {
				grype := installFakeGrype(t, func(string) grypeRun { return tt.run })
				root, dir := scannedRepo(t, files), t.TempDir()

				err := ScanAndRecord(root, "artifacts/sboms", scans.NewRecorder(dir, root, "1.0.0", false))

				exit := 0
				if e, ok := errors.AsType[*exec.ExitError](err); ok {
					exit = e.ExitCode()
				}
				if exit != tt.wantExit || (err != nil) != (tt.wantExit != 0) {
					t.Errorf("ScanAndRecord() error = %v, want exit code %d", err, tt.wantExit)
				}
				if saved := len(savedScans(t, dir)); saved > 1 || (saved == 1) != tt.wantSaved {
					t.Errorf("%d record(s) saved, want saved = %v", saved, tt.wantSaved)
				}
				if len(grype.args) != tt.wantRuns {
					t.Errorf("grype ran %d time(s), want %d", len(grype.args), tt.wantRuns)
				}
				assertOnlySARIF(t, root)
			})
		}
	}
}

// assertOnlySARIF checks that nothing but SARIF reports is left for an upload of
// the directory to pick up.
func assertOnlySARIF(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(sarifDirFor(root))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) != sarifExt {
			t.Errorf("%s is left beside the SARIF reports", e.Name())
		}
	}
}

func TestScanAndRecord_DescribesEachTarget(t *testing.T) {
	const (
		imageSPDX = `{"creationInfo":{"created":"%s"},"packages":[{"SPDXID":"SPDXRef-Package-deb-p-%s"},` +
			`{"SPDXID":"SPDXRef-DocumentRoot-Image-web","name":"web"}]}`
		oldID, newID = "aaaa", "bbbb"
	)
	installFakeGrype(t, func(source string) grypeRun {
		switch {
		case strings.Contains(source, "broken"):
			return grypeRun{exit: 1, exitPlain: 1}
		case strings.Contains(source, "web-1.0.1"):
			return grypeRun{report: imageReport}
		case strings.Contains(source, "web-1.0.0"):
			return grypeRun{report: strings.Replace(emptyReport, "directory", "image", 1)}
		}
		return grypeRun{report: emptyReport}
	})
	root, dir := scannedRepo(t, map[string]string{
		pairedSPDXRel: pairedSPDX,
		pairedSyftRel: matchingSyft,
		"artifacts/sboms/web-1.0.0-sbom.spdx.json":      fmt.Sprintf(imageSPDX, "2026-12-01T00:00:00Z", oldID),
		"artifacts/sboms/web-1.0.1-sbom.spdx.json":      fmt.Sprintf(imageSPDX, "2026-12-02T00:00:00Z", newID),
		"artifacts/sboms/broken-1.0.0-sbom.spdx.json":   pairedSPDX,
		"artifacts/sboms/other.json":                    `{}`,
		"artifacts/sboms/undated-1.0.0-sbom.spdx.json":  `{"creationInfo":{"created":"yesterday"}}`,
		"artifacts/sboms/scan/web-1.0.1-sbom.syft.json": `{"artifacts":[]}`,
	}), t.TempDir()

	if err := ScanAndRecord(root, "artifacts/sboms", scans.NewRecorder(dir, root, "1.0.0", false)); err == nil {
		t.Fatal("the broken scan did not fail")
	}

	saved := savedScans(t, dir)
	if len(saved) != 1 {
		t.Fatalf("%d records, want 1", len(saved))
	}
	if s := saved[0]; s.Grype != "0.121.2" || s.DB.Format("2006-01-02") != "2026-12-25" || s.At.IsZero() {
		t.Errorf("grype %q, db %v, at %v", s.Grype, s.DB, s.At)
	}
	one, two := 1, 2
	none := []scans.Finding{}
	want := []scans.Target{
		// The root package of pairedSPDX has no name, so the file gives it.
		{Name: "app-1.2.3", Kind: scans.KindRepo, Mode: "sbom", Symbols: true, Packages: &two, Findings: none},
		{Name: "other", Kind: scans.KindRepo, Mode: "sbom", Findings: none},
		{Name: "undated-1.0.0", Kind: scans.KindRepo, Mode: "sbom", Findings: none},
		{
			Name: "web", Kind: scans.KindImage, Mode: "sbom", Packages: &one, Counts: scans.Counts{High: 1}, Fixable: 1,
			Findings: []scans.Finding{{ID: "CVE-1", Severity: "high", Package: "p", Version: "1", Type: "deb", Fixed: "2"}},
		},
	}
	if !reflect.DeepEqual(saved[0].Targets, want) {
		t.Errorf("targets =\n%+v\nwant\n%+v", saved[0].Targets, want)
	}
}

// TestScanAndRecord_InterruptIsNotScannedAgain covers Ctrl+C: grype runs once,
// the interrupt is returned and nothing is saved.
func TestScanAndRecord_InterruptIsNotScannedAgain(t *testing.T) {
	stopped := &live.ReportedError{Err: live.ErrInterrupted}
	tests := []struct {
		name  string
		files map[string]string
	}{
		{"filesystem", nil},
		{"SBOM", map[string]string{pairedSPDXRel: pairedSPDX}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			grype := installFakeGrype(t, func(string) grypeRun { return grypeRun{report: emptyReport} })
			grype.intercept = func([]string) (bool, error) { return true, stopped }
			root, dir := scannedRepo(t, tt.files), t.TempDir()

			err := ScanAndRecord(root, "artifacts/sboms", scans.NewRecorder(dir, root, "", false))

			if !errors.Is(err, live.ErrInterrupted) {
				t.Errorf("error = %v, want the interrupt", err)
			}
			if len(grype.args) != 1 {
				t.Errorf("grype ran %d times, want 1", len(grype.args))
			}
			if saved := savedScans(t, dir); saved != nil {
				t.Errorf("saved %+v, want nothing", saved)
			}
		})
	}
}

// TestScanAndRecord_InterruptOfAnOuterTreeIsNotScannedAgain covers a tree
// around the whole scan, where grype only ends with its own error.
func TestScanAndRecord_InterruptOfAnOuterTreeIsNotScannedAgain(t *testing.T) {
	t.Cleanup(live.Headless())
	grype := installFakeGrype(t, func(string) grypeRun { return grypeRun{report: emptyReport} })
	grype.intercept = func([]string) (bool, error) {
		if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
			return true, err
		}
		<-live.Context().Done()
		return true, exitError(1)
	}
	root, dir := scannedRepo(t, nil), t.TempDir()

	err := live.Run(live.Options{Visible: true}, func() error {
		return ScanAndRecord(root, "artifacts/sboms", scans.NewRecorder(dir, root, "", false))
	})

	if !errors.Is(err, live.ErrInterrupted) {
		t.Errorf("error = %v, want the interrupt", err)
	}
	if len(grype.args) != 1 || savedScans(t, dir) != nil {
		t.Errorf("grype ran %d times, saved %+v; want one run and nothing saved", len(grype.args), savedScans(t, dir))
	}
}

// TestScanAndRecord_UnreadableSBOMSavesNothing: its subject is not known, so an
// older version of it must not be recorded as the current one.
func TestScanAndRecord_UnreadableSBOMSavesNothing(t *testing.T) {
	const older = `{"packages":[{"SPDXID":"SPDXRef-DocumentRoot-Directory-shop","name":"shop"}]}`
	installFakeGrype(t, func(string) grypeRun { return grypeRun{report: emptyReport} })
	root, dir := scannedRepo(t, map[string]string{
		"artifacts/sboms/shop-1.0.0-sbom.spdx.json": older,
		"artifacts/sboms/shop-2.0.0-sbom.spdx.json": older[:len(older)/2],
	}), t.TempDir()

	if err := ScanAndRecord(root, "artifacts/sboms", scans.NewRecorder(dir, root, "", false)); err == nil {
		t.Fatal("the scan of the truncated SBOM did not fail")
	}
	if saved := savedScans(t, dir); saved != nil {
		t.Errorf("saved %+v, want nothing", saved)
	}
}

// TestScanSecurity_WithoutARecorderRunsGrypeAsBefore pins the command line of a
// scan that is not recorded, and that recording only adds an output to it.
func TestScanSecurity_WithoutARecorderRunsGrypeAsBefore(t *testing.T) {
	grype := installFakeGrype(t, func(string) grypeRun { return grypeRun{report: emptyReport} })
	root, dir := scannedRepo(t, map[string]string{pairedSPDXRel: pairedSPDX}), t.TempDir()
	if err := ScanAndRecord(root, "artifacts/sboms", nil); err != nil {
		t.Fatal(err)
	}
	if err := ScanAndRecord(root, "artifacts/sboms", scans.NewRecorder(dir, root, "", false)); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"sbom:" + filepath.Join(root, filepath.FromSlash(pairedSPDXRel)), "-o", "table",
		"-o", "sarif=" + filepath.Join(sarifDirFor(root), pairedStem+".spdx.sarif"),
	}
	if !slices.Equal(grype.args[0], want) {
		t.Errorf("grype %v, want %v", grype.args[0], want)
	}
	recorded := grype.args[1]
	if len(recorded) != len(want)+2 || !slices.Equal(recorded[:len(want)], want) ||
		!strings.HasPrefix(recorded[len(want)+1], jsonOutput+sarifDirFor(root)) {
		t.Errorf("grype %v, want %v and a JSON report", recorded, want)
	}
}

func TestScanAndRecord_FailedSaveDoesNotFailTheScan(t *testing.T) {
	installFakeGrype(t, func(string) grypeRun { return grypeRun{report: emptyReport} })
	root := scannedRepo(t, nil)
	file := filepath.Join(root, "file")
	writeRepoFile(t, root, "file", "")
	if err := ScanAndRecord(root, "artifacts/sboms", scans.NewRecorder(file, root, "", false)); err != nil {
		t.Errorf("ScanAndRecord() error = %v, want nil", err)
	}
}

func TestStartRecording_WithoutADirectoryRecordsNothing(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	if rec := startRecording(&scans.Recorder{}, missing); rec != nil || rec.reportFile("a") != "" {
		t.Errorf("startRecording() = %+v, want nil", rec)
	}
}

// sbomsAndFilesystem are the repository files of each scan mode.
var sbomsAndFilesystem = map[string]map[string]string{
	"sbom":       {pairedSPDXRel: pairedSPDX},
	"filesystem": nil,
}

// assertStamped checks that every SARIF report of the repository has its
// provenance, and that there are want of them.
func assertStamped(t *testing.T, root string, want int) {
	t.Helper()
	assertOnlySARIF(t, root)
	reports, err := filepath.Glob(filepath.Join(sarifDirFor(root), "*"+sarifExt))
	if err != nil {
		t.Fatal(err)
	}
	if len(reports) != want {
		t.Errorf("SARIF reports %v, want %d", reports, want)
	}
	for _, path := range reports {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), ProvenancePropertyKey) {
			t.Errorf("%s is not stamped: %q", path, data)
		}
	}
}

// TestScanAndRecord_RecordingDoesNotFailTheScan covers the ways in which the
// report for the record can keep grype or the stamp from finishing.
func TestScanAndRecord_RecordingDoesNotFailTheScan(t *testing.T) {
	// grype opens all its outputs first, so it can fail with an empty SARIF
	// report and no JSON report at all.
	tests := []struct {
		name string
		exit int
	}{
		{"the JSON report cannot be created", 1},
		{"the SARIF report is cut short and grype exits 2", 2},
	}
	for mode, files := range sbomsAndFilesystem {
		for _, tt := range tests {
			t.Run(mode+" "+tt.name, func(t *testing.T) {
				grype := installFakeGrype(t, func(string) grypeRun { return grypeRun{report: emptyReport} })
				root, dir := scannedRepo(t, files), t.TempDir()
				grype.intercept = func(args []string) (bool, error) {
					if _, ok := outputPath(args, jsonOutput); !ok {
						return false, nil
					}
					return true, truncateSARIF(args, tt.exit)
				}

				if err := ScanAndRecord(root, "artifacts/sboms", scans.NewRecorder(dir, root, "", false)); err != nil {
					t.Fatalf("ScanAndRecord() error = %v", err)
				}
				assertStamped(t, root, 1)
				if len(grype.args) != 2 || len(savedScans(t, dir)) != 0 {
					t.Errorf("grype ran %d time(s), saved %v", len(grype.args), savedScans(t, dir))
				}
			})
		}
	}
}

func TestScanAndRecord_StampThatFailsOnlyWhileRecording(t *testing.T) {
	for mode, files := range sbomsAndFilesystem {
		t.Run(mode, func(t *testing.T) {
			grype := installFakeGrype(t, func(string) grypeRun { return grypeRun{report: emptyReport} })
			root, dir := scannedRepo(t, files), t.TempDir()
			orig := replaceSARIF
			replaceSARIF = func(path string, data []byte, perm os.FileMode) error {
				if len(jsonReports(t, root)) > 0 {
					return errors.New("no space left on device")
				}
				return orig(path, data, perm)
			}
			t.Cleanup(func() { replaceSARIF = orig })

			if err := ScanAndRecord(root, "artifacts/sboms", scans.NewRecorder(dir, root, "", false)); err != nil {
				t.Fatalf("ScanAndRecord() error = %v", err)
			}
			assertStamped(t, root, 1)
			if len(grype.args) != 2 {
				t.Errorf("grype ran %d time(s), want 2", len(grype.args))
			}
		})
	}
}

// TestScanAndRecord_ReportsOfOtherTargetsDoNotFailAScan has one scan fail while
// the JSON report of another is on the disk, taking the space it needs.
func TestScanAndRecord_ReportsOfOtherTargetsDoNotFailAScan(t *testing.T) {
	const otherRel = "artifacts/sboms/other.json"
	grype := installFakeGrype(t, func(string) grypeRun { return grypeRun{report: emptyReport} })
	root, dir := scannedRepo(t, map[string]string{pairedSPDXRel: pairedSPDX, otherRel: `{}`}), t.TempDir()
	written := make(chan struct{})
	var once sync.Once
	grype.intercept = func(args []string) (bool, error) {
		jsonFile, recorded := outputPath(args, jsonOutput)
		if strings.HasSuffix(args[0], "other.json") {
			if recorded {
				<-written
			}
			if len(jsonReports(t, root)) > 0 {
				return true, truncateSARIF(args, 1)
			}
			return false, nil
		}
		if !recorded {
			return false, nil
		}
		defer once.Do(func() { close(written) })
		if err := emitFakeSARIF(args); err != nil {
			return true, err
		}
		return true, os.WriteFile(jsonFile, []byte(emptyReport), 0o600)
	}

	if err := ScanAndRecord(root, "artifacts/sboms", scans.NewRecorder(dir, root, "", false)); err != nil {
		t.Fatalf("ScanAndRecord() error = %v", err)
	}
	assertStamped(t, root, 2)
	if len(grype.args) != 3 {
		t.Errorf("grype ran %d time(s), want 3", len(grype.args))
	}
	saved := savedScans(t, dir)
	if len(saved) != 1 || len(saved[0].Targets) != 1 || saved[0].Targets[0].Name != "app-1.2.3" {
		t.Errorf("saved %+v, want the finished target alone", saved)
	}
}

// TestScanAndRecord_DoesNotRecordAnOlderVersionForAFailedOne keeps the findings
// of an old SBOM from passing as current when the newest one was not scanned.
func TestScanAndRecord_DoesNotRecordAnOlderVersionForAFailedOne(t *testing.T) {
	const spdx = `{"creationInfo":{"created":"%s"},"packages":[{"SPDXID":"SPDXRef-DocumentRoot-Image-web","name":"web"}]}`
	image := strings.Replace(emptyReport, "directory", "image", 1)
	tests := []struct {
		name   string
		newest grypeRun
	}{
		{"grype fails", grypeRun{exit: 1, exitPlain: 1}},
		{"its report is unreadable", grypeRun{report: `{}`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			installFakeGrype(t, func(source string) grypeRun {
				switch {
				case strings.Contains(source, "web-2.0.0"):
					return tt.newest
				case strings.Contains(source, "web-1.0.0"):
					return grypeRun{report: image}
				}
				return grypeRun{report: emptyReport}
			})
			root, dir := scannedRepo(t, map[string]string{
				pairedSPDXRel: pairedSPDX,
				"artifacts/sboms/web-1.0.0-sbom.spdx.json": fmt.Sprintf(spdx, "2026-12-01T00:00:00Z"),
				"artifacts/sboms/web-2.0.0-sbom.spdx.json": fmt.Sprintf(spdx, "2026-12-02T00:00:00Z"),
			}), t.TempDir()

			_ = ScanAndRecord(root, "artifacts/sboms", scans.NewRecorder(dir, root, "", false))

			saved := savedScans(t, dir)
			if len(saved) != 1 || len(saved[0].Targets) != 1 || saved[0].Targets[0].Name != "app-1.2.3" {
				t.Errorf("saved %+v, want no web target", saved)
			}
		})
	}
}
