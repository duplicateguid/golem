package validate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/charmbracelet/log"
	"udit.ca/golem/internal/builder"
	"udit.ca/golem/internal/scanpaths"
	"udit.ca/golem/internal/scans"
	"udit.ca/golem/internal/taskrunner"
)

// ErrSBOMDirUnreadable reports that the SBOM directory exists in some form but
// could not be interrogated — a permission error, a non-directory in its place,
// or an I/O failure.
//
// A *missing* directory is deliberately excluded. That case is a negative
// answer ("no SBOMs have been produced here"), not a failure to answer, and it
// remains a legitimate reason to fall back to a filesystem scan. Every other
// error means the scan cannot know what is in the directory, and guessing
// "probably empty" would substitute a benign cause for an unknown one.
var ErrSBOMDirUnreadable = errors.New("SBOM directory could not be read")

// scanMode identifies which catalogue a security scan actually used. The two
// modes consume different inputs and, critically, different cataloguers: an
// SBOM scan reads an SBOM produced by the pinned syft, whereas a filesystem
// scan makes grype catalogue the tree with its own embedded syft, which this
// repository neither pins nor tracks.
type scanMode int

const (
	// scanModeSBOM scans previously-produced SBOMs, honouring the SBOM
	// interop contract (syft produces, grype consumes).
	scanModeSBOM scanMode = iota
	// scanModeFilesystem makes grype catalogue the repository directly. It
	// departs from the interop contract and is only reached when the SBOM
	// directory positively reports that it holds no SBOMs.
	scanModeFilesystem
)

// String renders the mode for log output.
func (m scanMode) String() string {
	switch m {
	case scanModeSBOM:
		return "sbom"
	case scanModeFilesystem:
		return "filesystem"
	}
	return fmt.Sprintf("unknown(%d)", int(m))
}

// fallbackReason records why a filesystem scan was chosen. It exists so the
// log names the cause that actually applied instead of collapsing distinct
// states into a single benign-sounding message.
type fallbackReason int

const (
	// fallbackNone is the zero value, used when no fallback occurred.
	fallbackNone fallbackReason = iota
	// fallbackAbsent means the SBOM directory does not exist.
	fallbackAbsent
	// fallbackEmpty means the SBOM directory exists and is readable but
	// contains no SBOMs.
	fallbackEmpty
)

// String renders the reason for log output.
func (r fallbackReason) String() string {
	switch r {
	case fallbackNone:
		return "none"
	case fallbackAbsent:
		return "directory does not exist"
	case fallbackEmpty:
		return "directory is readable but contains no SBOMs"
	}
	return fmt.Sprintf("unknown(%d)", int(r))
}

// SarifOutputDir is the directory where SARIF reports are written, expressed
// relative to the repository root.
//
// Never pass this constant straight to a filesystem call. A bare relative path
// resolves against the process working directory, not the repository, so doing
// so writes — and, in the case of the pre-scan clean, deletes — outside the
// tree the caller named. Use sarifDirFor to anchor it to a repository root.
const SarifOutputDir = "artifacts/sarif/security"

// sarifExt ends the name of a SARIF report.
const sarifExt = ".sarif"

// A repository or image SBOM is a pair of files written by one syft run. The
// SPDX document is the published one and the one discovery finds. SPDX cannot
// carry the Go function symbols grype uses to drop advisories for code that is
// not linked in, so a syft-json document beside it carries them for grype:
//
//	<dir>/<stem>.spdx.json
//	<dir>/scan/<stem>.syft.json
//
// builder writes both and names the parts of those paths.

// How syft derives an SPDXID: every package's ends in "-" and the package's
// syft-json id. The package standing for the scanned source has no such id.
const (
	spdxIDSeparator  = "-"
	spdxRootIDPrefix = "SPDXRef-DocumentRoot-"
)

// spdxPurlRefType is the type of the SPDX external reference holding a purl.
const spdxPurlRefType = "purl"

// errScanSBOMMismatch reports a syft-json document that does not list the same
// packages and package URLs as the SPDX document it is paired with.
var errScanSBOMMismatch = errors.New(
	"it does not list the same packages and package URLs as the SPDX file, so it is from another syft run")

// sarifDirFor resolves the SARIF output directory against an absolute
// repository root.
func sarifDirFor(absRoot string) string {
	return filepath.Join(absRoot, SarifOutputDir)
}

// resolveAgainstRoot interprets a relative path as being relative to the
// repository root rather than the process working directory. Absolute paths
// are returned unchanged.
func resolveAgainstRoot(absRoot, path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(absRoot, path)
}

// assertBeneathRoot returns an error unless path resolves strictly beneath
// root. Equality with root is rejected too: deleting the repository root is
// never the intent.
func assertBeneathRoot(root, path string) error {
	if !filepath.IsAbs(root) || !filepath.IsAbs(path) {
		return fmt.Errorf("path %q and root %q must both be absolute", path, root)
	}

	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	if err != nil {
		return fmt.Errorf("path %q is not resolvable against root %q: %w", path, root, err)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path %q is outside repository root %q", path, root)
	}
	return nil
}

// removeDirBeneathRoot recursively deletes dir, refusing to act on anything
// that does not resolve strictly beneath root.
//
// The guard exists so that a relative or otherwise unanchored path cannot be
// reintroduced into this destructive call: os.RemoveAll on a relative path
// silently targets the caller's working directory.
func removeDirBeneathRoot(root, dir string) error {
	if err := assertBeneathRoot(root, dir); err != nil {
		return fmt.Errorf("refusing to remove %q: %w", dir, err)
	}
	return os.RemoveAll(dir)
}

// ScanAndRecord scans the repository for known vulnerabilities.
//
// It resolves sbomDir against repoRoot and asks it which SBOMs exist. If the
// directory reports SBOMs, each is scanned individually with the locally
// installed grype binary, through its syft-json pair when it has a usable one
// (see selectScanSBOM). If the directory positively reports that it holds no
// SBOMs — because it is empty, or because it does not exist — the scan falls
// back to cataloguing the filesystem.
//
// If the directory can neither be read nor shown to be absent, ScanAndRecord
// returns an error wrapping ErrSBOMDirUnreadable and scans nothing. It does
// not fall back. A filesystem scan uses grype's own embedded syft rather than
// the pinned one, so silently reaching it on an unreadable directory would
// swap the cataloguer out from under the caller while still reporting success.
//
// All paths are resolved against repoRoot, so the scan reads and writes inside
// the repository the caller named regardless of the process working directory.
//
// Every scan produces both human-readable table output on stdout and a
// SARIF report saved under <repoRoot>/artifacts/sarif/security/. Each report
// carries a provenance record in runs[].properties (see ProvenancePropertyKey)
// naming the scan mode and the cataloguer that produced its findings; a report
// that cannot be stamped fails the scan with ErrSARIFUnattributed.
//
// recorder, unless nil, saves what was found, also when the scan fails because of
// it. For that grype writes a third report. Recording never changes the outcome
// of the scan: what did not finish while recording runs again without it.
func ScanAndRecord(repoRoot, sbomDir string, recorder *scans.Recorder) error {
	absRoot, err := filepath.Abs(repoRoot)
	if err != nil {
		return fmt.Errorf("resolving repo root: %w", err)
	}

	if _, err := os.Stat(absRoot); os.IsNotExist(err) {
		return fmt.Errorf("repository root %q does not exist", repoRoot)
	}

	sarifDir := sarifDirFor(absRoot)
	if err := removeDirBeneathRoot(absRoot, sarifDir); err != nil {
		return fmt.Errorf("cleaning SARIF output directory: %w", err)
	}
	if err := os.MkdirAll(sarifDir, 0755); err != nil {
		return fmt.Errorf("creating SARIF output directory: %w", err)
	}

	absSBOMDir := resolveAgainstRoot(absRoot, sbomDir)
	sboms, mode, reason, err := resolveScanMode(absSBOMDir)
	if err != nil {
		return err
	}

	rec := startRecording(recorder, sarifDir)
	defer rec.finish()

	switch mode {
	case scanModeSBOM:
		log.Infof("Security scan mode: %s — %d SBOM(s) from %s", mode, len(sboms), absSBOMDir)
		return scanSBOMs(absRoot, sboms, sarifDir, rec)
	case scanModeFilesystem:
		log.Infof("Security scan mode: %s — falling back because SBOM directory %s: %s", mode, absSBOMDir, reason)
		log.Infof("Filesystem scan catalogues %s with grype's own embedded syft, not the pinned syft that produces SBOMs", absRoot)
		return scanFilesystem(absRoot, sarifDir, reason, rec)
	}
	return fmt.Errorf("internal error: unknown scan mode %s for SBOM directory %q", mode, absSBOMDir)
}

// resolveScanMode decides which catalogue the scan will use, and why.
//
// The distinction it draws is not between kinds of error but between the
// directory answering the question and failing to answer it. "No SBOMs here"
// is an answer, whether it arrives as an empty listing or as a missing
// directory. Anything else is a refusal, and a refusal must not be read as an
// answer — that conflation is what made a misconfigured SBOM directory produce
// a green run against the wrong cataloguer.
func resolveScanMode(absSBOMDir string) ([]string, scanMode, fallbackReason, error) {
	sboms, err := discoverSBOMs(absSBOMDir)

	switch {
	case err == nil && len(sboms) > 0:
		return sboms, scanModeSBOM, fallbackNone, nil
	case err == nil:
		return nil, scanModeFilesystem, fallbackEmpty, nil
	case errors.Is(err, fs.ErrNotExist):
		return nil, scanModeFilesystem, fallbackAbsent, nil
	}

	return nil, scanModeFilesystem, fallbackNone,
		fmt.Errorf("%w: %q: %w", ErrSBOMDirUnreadable, absSBOMDir, err)
}

// ScanFilesystem scans the repository using the default SBOM directory,
// artifacts/sboms. Despite the name it does not force a filesystem scan: it
// delegates to ScanAndRecord, so it scans SBOMs when that directory holds any
// and only falls back to the filesystem when the directory reports none.
func ScanFilesystem(repoRoot string) error {
	return ScanAndRecord(repoRoot, "artifacts/sboms", nil)
}

// scanFilesystem runs the filesystem scan and stamps its SARIF report with a
// record naming grype's embedded syft as the cataloguer, the reason the scan
// fell back to it, and whether stale paths were excluded.
func scanFilesystem(absRoot, sarifDir string, reason fallbackReason, rec *recording) error {
	excluded := scanpaths.Resolve(absRoot)
	prov, err := filesystemProvenance(reason, exclusionsFor(absRoot, excluded))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSARIFUnattributed, err)
	}
	sarifFile := filepath.Join(sarifDir, filesystemTarget+sarifExt)
	scan := func(jsonFile string) (bool, error) {
		return scanAndStamp(sarifFile, jsonFile, prov, func() error {
			return runGrypeFilesystem(absRoot, sarifFile, jsonFile, excluded)
		})
	}
	jsonFile := rec.reportFile(filesystemTarget)
	finished, err := scan(jsonFile)
	rec.add(recordedTarget{Target: scans.Target{
		Name: filesystemTarget, Kind: scans.KindFilesystem, Mode: scanModeFilesystem.String(),
	}}, jsonFile, finished)
	if finished || rec == nil || interrupted(err) {
		return err
	}
	rec.prepareRescan(sarifFile)
	_, err = scan("")
	return err
}

// exclusionsFor describes what passing excluded to grype does to a scan of
// absRoot. Where grype ignores the exclusions it warns, and reports none
// applied, since the findings then include the stale paths.
func exclusionsFor(absRoot string, excluded []scanpaths.Path) scanExclusions {
	if len(excluded) == 0 {
		return scanExclusions{}
	}
	if scanpaths.ExclusionsUnreliable(absRoot) {
		log.Warnf("grype ignores path exclusions because the repository path %s, or the path it links to, "+
			"contains one of %s; the scan may report findings from old build output and other worktrees",
			absRoot, scanpaths.UnescapableInRoot)
		return scanExclusions{}
	}
	log.Infof("Filesystem scan skips %d path(s)", len(excluded))
	scanpaths.LogSkipped("Skipped in the filesystem scan", excluded)
	applied := scanExclusions{Applied: true, Count: len(excluded)}
	for _, p := range excluded {
		if p.UserAdded {
			applied.UserAdded++
		}
	}
	return applied
}

// scanResult is the outcome of scanning one SBOM.
type scanResult struct {
	sbom   string
	name   string
	stdout string
	stderr string
	err    error
	// unfinished is set when grype ran and the scan did not finish.
	unfinished bool
}

// selectScanSBOM returns the file grype should read for the discovered SBOM:
// the syft-json paired with it, or the SBOM itself.
//
// The syft-json is used only when it demonstrably describes the same packages
// (see checkScanSBOM).
// A stale or damaged one could hide findings, whereas the SPDX can only report
// too many, so every doubt is settled in favour of the SPDX, with a warning.
// An SBOM not named *.spdx.json has no pair and is scanned as it is.
func selectScanSBOM(sbom string) string {
	name := filepath.Base(sbom)
	stem, ok := strings.CutSuffix(name, builder.SPDXFileSuffix)
	if !ok {
		return sbom
	}

	paired := filepath.Join(filepath.Dir(sbom), builder.ScanSBOMDir, stem+builder.ScanFileSuffix)
	err := checkScanSBOM(sbom, paired)
	if err == nil {
		return paired
	}

	cause := fmt.Sprintf("cannot use %s: %v", paired, err)
	if errors.Is(err, fs.ErrNotExist) {
		cause = fmt.Sprintf("%s does not exist", paired)
	}
	log.Warnf("Scanning %s itself, so Go findings may include vulnerable code that is never reached: %s", name, cause)
	return sbom
}

// checkScanSBOM returns nil when the syft-json at paired lists exactly the
// packages of the SPDX document at spdx, each with the same package URL.
// Package ids are hashes over the package's content, Go symbols included, but
// not over the distro grype matches OS advisories against, which the package
// URL carries. Modification times would not show that the files belong
// together: they do not survive a checkout or an artifact download.
func checkScanSBOM(spdx, paired string) error {
	got, err := syftPackagePurls(paired)
	if err != nil {
		return err
	}
	want, err := spdxPackagePurls(spdx)
	if err != nil {
		return err
	}
	if !maps.Equal(got, want) {
		return errScanSBOMMismatch
	}
	return nil
}

// syftPackagePurls maps the id of each package of the syft-json document at
// path to its package URL, which is empty for a package without one.
func syftPackagePurls(path string) (map[string]string, error) {
	var doc struct {
		Artifacts []struct {
			ID   string `json:"id"`
			PURL string `json:"purl"`
		} `json:"artifacts"`
	}
	if err := readJSON(path, &doc); err != nil {
		return nil, err
	}
	if doc.Artifacts == nil {
		return nil, errors.New("it has no artifacts list")
	}
	purls := make(map[string]string, len(doc.Artifacts))
	for _, a := range doc.Artifacts {
		purls[a.ID] = a.PURL
	}
	return purls, nil
}

// spdxExternalRef is an external reference of an SPDX package.
type spdxExternalRef struct {
	Type    string `json:"referenceType"`
	Locator string `json:"referenceLocator"`
}

// spdxPackagePurls maps the syft id embedded in the SPDXID of each package of
// the SPDX document at path to its package URL, leaving out the package for the
// scanned source itself.
func spdxPackagePurls(path string) (map[string]string, error) {
	var doc struct {
		Packages []struct {
			SPDXID       string            `json:"SPDXID"`
			ExternalRefs []spdxExternalRef `json:"externalRefs"`
		} `json:"packages"`
	}
	if err := readJSON(path, &doc); err != nil {
		return nil, err
	}
	if doc.Packages == nil {
		return nil, fmt.Errorf("%s has no packages list to compare it with", filepath.Base(path))
	}
	purls := make(map[string]string, len(doc.Packages))
	for _, p := range doc.Packages {
		if strings.HasPrefix(p.SPDXID, spdxRootIDPrefix) {
			continue
		}
		purls[p.SPDXID[strings.LastIndex(p.SPDXID, spdxIDSeparator)+1:]] = spdxPurl(p.ExternalRefs)
	}
	return purls, nil
}

// spdxPurl returns the package URL among refs, or "" when there is none.
func spdxPurl(refs []spdxExternalRef) string {
	for _, r := range refs {
		if r.Type == spdxPurlRefType {
			return r.Locator
		}
	}
	return ""
}

// readJSON decodes the JSON file at path into v.
func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

// scanOneSBOM scans a single SBOM, through its paired syft-json where that is
// usable (see selectScanSBOM), and stamps its SARIF report with the syft that
// produced the SBOM and the file grype read. The report is named after the
// discovered SBOM either way. The SBOM's provenance is read before grype runs, so
// a report is never written for an SBOM whose producer cannot be read.
func scanOneSBOM(absRoot, sbom, sarifDir string, rec *recording) scanResult {
	reportName := strings.TrimSuffix(filepath.Base(sbom), filepath.Ext(sbom))
	res := scanResult{sbom: sbom, name: reportName}

	prov, err := sbomProvenance(absRoot, sbom)
	if err != nil {
		res.err = fmt.Errorf("%w: %w", ErrSARIFUnattributed, err)
		if rec != nil {
			rec.add(sbomTarget(sbom, sbom, reportName), "", false)
		}
		return res
	}

	scanned := selectScanSBOM(sbom)
	prov.ScannedSBOM = displayPath(absRoot, scanned)

	sarifFile := filepath.Join(sarifDir, reportName+sarifExt)
	jsonFile := rec.reportFile(reportName)
	finished, err := scanAndStamp(sarifFile, jsonFile, prov, func() (err error) {
		res.stdout, res.stderr, err = runGrypeSBOM(scanned, sarifFile, jsonFile)
		return err
	})
	res.err, res.unfinished = err, !finished
	if rec != nil {
		rec.add(sbomTarget(sbom, scanned, reportName), jsonFile, finished)
	}
	return res
}

// scanAll scans the SBOMs in parallel and returns the results in the order in
// which the scans ended.
func scanAll(sboms []string, scan func(sbom string) scanResult) []scanResult {
	var wg sync.WaitGroup
	ended := make(chan scanResult, len(sboms))
	for _, sbom := range sboms {
		wg.Go(func() { ended <- scan(sbom) })
	}
	wg.Wait()
	close(ended)

	results := make([]scanResult, 0, len(sboms))
	for r := range ended {
		results = append(results, r)
	}
	return results
}

// rescanUnfinished scans again, without recording, what did not finish while
// being recorded, and returns its results in place of the earlier ones.
func rescanUnfinished(absRoot, sarifDir string, results []scanResult, rec *recording) []scanResult {
	if rec == nil {
		return results
	}
	if slices.ContainsFunc(results, func(r scanResult) bool { return interrupted(r.err) }) {
		rec.drop("the scan was interrupted")
		return results
	}
	var finished []scanResult
	var sboms, sarifFiles []string
	for _, r := range results {
		if !r.unfinished {
			finished = append(finished, r)
			continue
		}
		sboms = append(sboms, r.sbom)
		sarifFiles = append(sarifFiles, filepath.Join(sarifDir, r.name+sarifExt))
	}
	if len(sboms) == 0 {
		return results
	}
	rec.prepareRescan(sarifFiles...)
	return append(finished, scanAll(sboms, func(sbom string) scanResult {
		return scanOneSBOM(absRoot, sbom, sarifDir, nil)
	})...)
}

// scanSBOMs scans every discovered SBOM with grype in parallel, printing each
// scan's output under a header and aggregating any failures. sarifDir must
// already be resolved against the repository root.
func scanSBOMs(absRoot string, sboms []string, sarifDir string, rec *recording) error {
	log.Infof("Scanning %d SBOM(s) with grype in parallel", len(sboms))

	// Warm the vulnerability database once, serially, before fanning out.
	// Native grype processes share a single on-disk DB; without this, several
	// concurrent scans could each try to update/lock it on a cold cache. A
	// warm-up failure is non-fatal — the individual scans surface real errors.
	if err := grypeDBUpdate(); err != nil {
		log.Warnf("grype DB update failed (continuing): %v", err)
	}

	results := scanAll(sboms, func(sbom string) scanResult {
		return scanOneSBOM(absRoot, sbom, sarifDir, rec)
	})
	results = rescanUnfinished(absRoot, sarifDir, results, rec)

	var errs []error
	for _, r := range results {
		fmt.Printf("\n=== Grype scan: %s ===\n", r.name)
		if r.stdout != "" {
			fmt.Print(r.stdout)
		}
		if r.stderr != "" {
			fmt.Print(r.stderr)
		}
		if r.err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.name, r.err))
		}
	}

	if len(errs) > 0 {
		for _, e := range errs {
			log.Errorf("%v", e)
		}
		return fmt.Errorf("%d grype scan(s) failed: %w", len(errs), errors.Join(errs...))
	}

	log.Infof("Security scan complete — SARIF reports saved to %s", sarifDir)
	return nil
}

// discoverSBOMs returns the paths of all .json files in dir.
//
// A nil error with an empty result means the directory was read and holds no
// SBOMs. Any non-nil error means the listing did not happen; callers must not
// read that as "no SBOMs". See resolveScanMode for the classification.
func discoverSBOMs(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var sboms []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.HasSuffix(e.Name(), ".json") {
			sboms = append(sboms, filepath.Join(dir, e.Name()))
		}
	}
	return sboms, nil
}

// runGrypeSBOM scans a single SBOM file with the native grype binary.
// It captures and returns stdout/stderr along with any error. jsonFile, if not
// empty, gets grype's JSON report.
func runGrypeSBOM(sbomPath, sarifFile, jsonFile string) (string, string, error) {
	absSBOM, err := filepath.Abs(sbomPath)
	if err != nil {
		return "", "", fmt.Errorf("resolving SBOM path: %w", err)
	}

	absSarif, err := filepath.Abs(sarifFile)
	if err != nil {
		return "", "", fmt.Errorf("resolving SARIF path: %w", err)
	}

	log.Infof("Scanning SBOM %s", filepath.Base(sbomPath))

	args := append([]string{"sbom:" + absSBOM}, grypeOutputs(absSarif, jsonFile)...)

	return RunGrypeCapture(args...)
}

// runGrypeFilesystem scans the repository filesystem with the native grype
// binary, skipping the excluded paths and producing both table output and a
// SARIF report. jsonFile, if not empty, gets grype's JSON report.
func runGrypeFilesystem(repoRoot, sarifFile, jsonFile string, excluded []scanpaths.Path) error {
	absSarif, err := filepath.Abs(sarifFile)
	if err != nil {
		return fmt.Errorf("resolving SARIF path: %w", err)
	}

	log.Infof("Scanning filesystem for vulnerabilities")

	sarifDir := filepath.Dir(absSarif)
	if err := os.MkdirAll(sarifDir, 0755); err != nil {
		return fmt.Errorf("creating SARIF directory: %w", err)
	}

	args := append([]string{"dir:" + repoRoot}, grypeOutputs(absSarif, jsonFile)...)
	for _, p := range excluded {
		args = append(args, "--exclude", p.Glob())
	}

	return runGrype(args...)
}

// execCommand builds an *exec.Cmd. It is a package-level variable so tests
// can stub command execution without shelling out to real binaries.
var execCommand = exec.Command

// RunGrypeCapture is a package-level function variable for executing grype
// commands that capture stdout/stderr. Tests can replace this to avoid
// shelling out to a real grype binary.
var RunGrypeCapture = defaultRunGrypeCapture

// defaultRunGrypeCapture executes a grype command, capturing stdout/stderr.
func defaultRunGrypeCapture(args ...string) (string, string, error) {
	if taskrunner.IsVerbose() {
		_, _ = fmt.Fprintf(os.Stderr, "▶ grype %s\n\n", strings.Join(args, " "))
	}
	log.Debugf("Running: grype %s", strings.Join(args, " "))

	var stdout, stderr bytes.Buffer
	cmd := execCommand("grype", args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// runGrype executes a grype command inside the TUI runner.
func runGrype(args ...string) error {
	cmd := execCommand("grype", args...)
	return Runner.RunCmd("grype security scan", cmd)
}

// grypeDBUpdate refreshes the local grype vulnerability database. It is a
// package-level variable so tests can stub it out.
var grypeDBUpdate = defaultGrypeDBUpdate

// defaultGrypeDBUpdate runs `grype db update` to warm the local vuln DB.
func defaultGrypeDBUpdate() error {
	args := []string{"db", "update"}
	if taskrunner.IsVerbose() {
		_, _ = fmt.Fprintf(os.Stderr, "▶ grype %s\n\n", strings.Join(args, " "))
	}
	log.Debugf("Running: grype %s", strings.Join(args, " "))

	out, err := execCommand("grype", args...).CombinedOutput()
	if err != nil {
		output := strings.TrimSpace(string(out))
		if output != "" {
			return fmt.Errorf("%w: %s", err, output)
		}
		return err
	}
	return nil
}
