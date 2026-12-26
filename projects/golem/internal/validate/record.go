package validate

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/log"

	"udit.ca/golem/internal/builder"
	"udit.ca/golem/internal/live"
	"udit.ca/golem/internal/scans"
)

const (
	// grypeFindingsExit is grype's exit code for findings at or above the
	// severity its user configured as failing. The scan itself then finished.
	grypeFindingsExit = 2
	// filesystemTarget names the filesystem in a report and in a record.
	filesystemTarget = "filesystem"
	// spdxImageIDPrefix begins the SPDXID of the package standing for a scanned
	// image.
	spdxImageIDPrefix = spdxRootIDPrefix + "Image-"
)

// recording collects what a scan found, for its record. Saving is an extra: a nil
// recording saves nothing, and no failure here reaches the scan.
type recording struct {
	recorder *scans.Recorder
	started  time.Time
	// dir holds grype's JSON reports until they are read.
	dir string

	mu      sync.Mutex
	targets []recordedTarget
	// dropped says why nothing of this scan is saved, or is empty.
	dropped string
}

// recordedTarget is a scanned target with what is said about it elsewhere.
type recordedTarget struct {
	scans.Target
	report scans.Report
	// created is when the SBOM was made.
	created time.Time
	// sbomKind is the kind according to the SBOM, for a target without a report.
	sbomKind string
	// failed is set for a target of which nothing is saved. It still counts when
	// the newest target of a name is picked.
	failed bool
	// undescribed is set when the SBOM could not be read, so the name of its
	// subject is not known.
	undescribed bool
}

// startRecording returns the recording of a scan that writes its SARIF reports
// to sarifDir, or nil when recorder is nil. The JSON reports go to a private
// directory in there, because grype fails when it cannot write one, and the scan
// already needs to write there.
func startRecording(recorder *scans.Recorder, sarifDir string) *recording {
	if recorder == nil {
		return nil
	}
	dir, err := os.MkdirTemp(sarifDir, ".record-*")
	if err != nil {
		log.Debug("scan will not be saved", "err", err)
		return nil
	}
	return &recording{recorder: recorder, started: time.Now(), dir: dir}
}

// reportFile is where grype has to write the JSON report of a target, or "".
func (r *recording) reportFile(name string) string {
	if r == nil {
		return ""
	}
	return filepath.Join(r.dir, name+".json")
}

// add takes over the report that grype wrote about target. finished says whether
// the scan of the target got to the end.
func (r *recording) add(target recordedTarget, reportFile string, finished bool) {
	if r == nil {
		return
	}
	if target.Kind == "" {
		target.Kind = cmp.Or(target.sbomKind, scans.KindRepo)
	}
	target.failed = !finished || !target.takeReport(reportFile)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.targets = append(r.targets, target)
	// Its subject may be the newest of a name, which would otherwise be taken
	// for an older one.
	if target.undescribed {
		r.dropped = "an SBOM could not be read"
	}
}

// drop makes finish save nothing, for the reason given.
func (r *recording) drop(reason string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.dropped = reason
}

// takeReport reads the findings of the target from reportFile, and reports
// whether it could.
func (t *recordedTarget) takeReport(reportFile string) bool {
	report, err := scans.ReadReport(reportFile)
	if err != nil {
		log.Debug("target not saved", "target", t.Name, "err", err)
		return false
	}
	t.report = report
	t.Counts, t.Fixable, t.Findings = report.Counts, report.Fixable, report.Findings
	if t.Mode == scanModeSBOM.String() {
		t.Kind = scans.KindRepo
		if report.Image {
			t.Kind = scans.KindImage
		}
	}
	return true
}

// discardReports removes grype's JSON reports from the disk. What was read from
// them is kept.
func (r *recording) discardReports() {
	if err := os.RemoveAll(r.dir); err != nil {
		log.Debug("grype's JSON reports not removed", "err", err)
	}
}

// prepareRescan is called when scans did not finish while being recorded, once no
// scan is running. The reports for the record share a disk with the SARIF reports
// and may be why, so it removes them, and the unfinished SARIF reports, before
// those scans run again without recording.
func (r *recording) prepareRescan(sarifFiles ...string) {
	log.Warnf("%d grype scan(s) did not finish while the scan was being saved; scanning again without saving",
		len(sarifFiles))
	r.discardReports()
	for _, path := range sarifFiles {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Debug("unfinished SARIF report not removed", "err", err)
		}
	}
}

// finish saves the record and removes the JSON reports.
func (r *recording) finish() {
	if r == nil {
		return
	}
	r.discardReports()
	if r.dropped != "" {
		log.Debug("scan not saved", "reason", r.dropped)
		return
	}
	var grype string
	var db time.Time
	targets := make([]scans.Target, 0, len(r.targets))
	for _, t := range newestTargets(r.targets) {
		if t.failed {
			continue
		}
		grype, db = cmp.Or(grype, t.report.Grype), cmp.Or(db, t.report.DB)
		targets = append(targets, t.Target)
	}
	r.recorder.Save(r.started, grype, db, targets)
}

// newestTargets sorts targets by name. The SBOM directory can still hold the
// SBOMs of earlier versions, so of several with one name only the newest is kept.
func newestTargets(targets []recordedTarget) []recordedTarget {
	slices.SortFunc(targets, func(a, b recordedTarget) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Kind, b.Kind), b.created.Compare(a.created))
	})
	return slices.CompactFunc(targets, func(a, b recordedTarget) bool {
		return a.Name == b.Name && a.Kind == b.Kind
	})
}

// interrupted reports whether the user stopped the scan that ended with err. A
// scan that was stopped is neither run again nor saved. A grype run inside an
// outer live tree ends with its own error, so the tree is asked too.
func interrupted(err error) bool {
	return errors.Is(err, live.ErrInterrupted) || live.Context().Err() != nil
}

// scanFinished reports whether grype got to the end: it passed, or it failed only
// because of what it found.
func scanFinished(err error) bool {
	if err == nil {
		return true
	}
	exit, ok := errors.AsType[*exec.ExitError](err)
	return ok && exit.ExitCode() == grypeFindingsExit
}

// grypeOutputs are the arguments for the table, the SARIF report and, unless
// jsonFile is empty, the JSON report that the record is made from.
func grypeOutputs(sarifFile, jsonFile string) []string {
	const outputFlag = "-o"
	args := []string{outputFlag, "table", outputFlag, "sarif=" + sarifFile}
	if jsonFile != "" {
		args = append(args, outputFlag, "json="+jsonFile)
	}
	return args
}

// scanAndStamp runs scan, which writes sarifFile and, unless it is empty,
// jsonFile, and stamps the report of a scan that passed with prov. It reports
// whether the scan of the target finished: grype got to the end, its reports are
// complete and the stamp, if due, worked. The exit code for findings alone does
// not tell: grype can end with it for another reason, such as a report for the
// record that it could not write, and a scan that would pass must not fail for
// that.
func scanAndStamp(sarifFile, jsonFile string, prov scanProvenance, scan func() error) (bool, error) {
	err := scan()
	if err == nil {
		err = stampSARIFProvenance(sarifFile, prov)
		return err == nil, err
	}
	complete := holdsJSON(sarifFile) && (jsonFile == "" || holdsJSON(jsonFile))
	return scanFinished(err) && complete, err
}

// holdsJSON reports whether the file at path is one complete JSON document.
func holdsJSON(path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && json.Valid(data)
}

// sbomTarget describes the subject of the SBOM at path, of which grype read
// scanned. Its kind is that of grype's report, or without one that of the SBOM.
// An SBOM that does not name its subject is named after its file.
func sbomTarget(path, scanned, reportName string) recordedTarget {
	stem, ok := strings.CutSuffix(filepath.Base(path), builder.SPDXFileSuffix)
	if !ok {
		stem = reportName
	}
	target := recordedTarget{Target: scans.Target{
		Name:    strings.TrimSuffix(stem, builder.SBOMStemSuffix),
		Mode:    scanModeSBOM.String(),
		Symbols: scanned != path,
	}}
	var doc struct {
		CreationInfo struct {
			Created string `json:"created"`
		} `json:"creationInfo"`
		Packages []struct {
			SPDXID string `json:"SPDXID"`
			Name   string `json:"name"`
		} `json:"packages"`
	}
	if err := readJSON(path, &doc); err != nil {
		log.Debug("SBOM not described in the record", "sbom", path, "err", err)
		target.undescribed = true
		return target
	}
	// An SBOM without a readable time counts as the oldest one.
	target.created, _ = time.Parse(time.RFC3339, doc.CreationInfo.Created)
	if doc.Packages == nil {
		return target
	}
	packages := 0
	for _, p := range doc.Packages {
		if !strings.HasPrefix(p.SPDXID, spdxRootIDPrefix) {
			packages++
			continue
		}
		target.Name = cmp.Or(p.Name, target.Name)
		if strings.HasPrefix(p.SPDXID, spdxImageIDPrefix) {
			target.sbomKind = scans.KindImage
		}
	}
	target.Packages = &packages
	return target
}
