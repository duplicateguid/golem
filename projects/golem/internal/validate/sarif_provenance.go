package validate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/log"
	"udit.ca/golem/internal/cmdlog"
	"udit.ca/golem/internal/preflight/toolreq"
)

// ErrSARIFUnattributed reports that a SARIF report was produced but the record
// of which cataloguer produced it could not be written into it.
//
// It is always a scan failure. A report whose findings cannot be attributed to
// a cataloguer is exactly the artifact this exists to eliminate, so a failed
// stamp must turn the run red rather than leave an unattributed report behind
// a green exit code.
var ErrSARIFUnattributed = errors.New("SARIF report could not be attributed to a cataloguer")

// ProvenancePropertyKey is the key under each SARIF run's property bag
// (SARIF 2.1.0 §3.8, runs[].properties) that holds the scan provenance record.
// A reader recovers the cataloguer with:
//
//	jq '.runs[].properties.golemScanProvenance' report.sarif
const ProvenancePropertyKey = "golemScanProvenance"

// provenanceSchemaVersion versions the shape of scanProvenance so a reader can
// tell a record it understands from one written by a later Golem.
const provenanceSchemaVersion = 1

// Cataloguer names recorded in the provenance record.
const (
	// cataloguerSyft is the standalone syft that produced the scanned SBOM,
	// as named by the SBOM's own SPDX creators.
	cataloguerSyft = "syft"
	// cataloguerUnknown is recorded for an SBOM that does not name syft as
	// its producer. The SBOM's creators, if any, are recorded verbatim
	// alongside it; the record never claims syft without that evidence.
	cataloguerUnknown = "unknown"
	// cataloguerGrypeEmbedded is the syft library compiled into grype, used
	// by a filesystem scan. Its version is fixed by the grype release, which
	// grype itself records in runs[].tool.driver.version.
	cataloguerGrypeEmbedded = "grype-embedded-syft"
)

// unknownVersion is recorded when an SBOM does not name the syft that
// produced it, or when this Golem's own version is not set. It is written explicitly rather than omitted: an absent field
// reads as "not applicable", whereas this is "applicable and not known".
const unknownVersion = "unknown"

// syftCreatorPrefix is how syft identifies itself in an SPDX document's
// creationInfo.creators list, e.g. "Tool: syft-1.46.0".
const syftCreatorPrefix = "Tool: syft-"

// syftBinary is the toolreq requirement whose range the record reports.
const syftBinary = "syft"

// scanProvenance is the attribution record stamped into every SARIF report
// the security scan produces. It answers, from the SARIF alone and long after
// the job log has expired, which cataloguer produced the findings.
type scanProvenance struct {
	SchemaVersion int `json:"schemaVersion"`
	// GolemVersion is the version of the Golem that ran the scan, or
	// "unknown". It is additive, so SchemaVersion is unchanged.
	GolemVersion string `json:"golemVersion"`
	// ScanMode is "sbom" or "filesystem" (see scanMode).
	ScanMode string `json:"scanMode"`
	// Cataloguer names what catalogued the packages grype matched against:
	// "syft", "grype-embedded-syft", or "unknown" for an SBOM that does not
	// name syft as its producer.
	Cataloguer string `json:"cataloguer"`
	// FallbackReason says why a filesystem scan was chosen. Filesystem mode
	// only.
	FallbackReason string `json:"fallbackReason,omitempty"`
	// Exclusions says whether paths were left out of the scan and how many.
	// Filesystem mode only: what an SBOM leaves out was decided when it was
	// built. It is additive, so SchemaVersion is unchanged.
	Exclusions *scanExclusions `json:"exclusions,omitempty"`
	// SBOM is the discovered SBOM, relative to the repository root where
	// possible. SBOM mode only.
	SBOM string `json:"sbom,omitempty"`
	// ScannedSBOM is the file grype read, in the same form: the syft-json
	// paired with SBOM, or SBOM itself when there is no usable pair. SBOM
	// mode only. It is additive, so SchemaVersion is unchanged.
	ScannedSBOM string `json:"scannedSbom,omitempty"`
	// SBOMCreators is the SPDX creationInfo.creators list of the discovered
	// SBOM, verbatim. SBOM mode only.
	SBOMCreators []string `json:"sbomCreators,omitempty"`
	// SyftVersion is the version of the syft that produced the discovered SBOM,
	// or "unknown" when the SBOM does not say. SBOM mode only.
	SyftVersion string `json:"syftVersion,omitempty"`
	// PinnedSyftVersion is the MINIMUM syft version this Golem supports
	// (the lower bound of SupportedSyftRange). Core declares a range rather
	// than an exact pin, and
	// the field keeps its name and meaning-as-a-floor so existing readers do
	// not break. Compare SyftVersion against SupportedSyftRange instead.
	PinnedSyftVersion string `json:"pinnedSyftVersion"`
	// SupportedSyftRange is the syft range this Golem supports, e.g.
	// ">=1.46.0" (a minimum only: there is no upper bound). It is
	// additive, so SchemaVersion is unchanged.
	SupportedSyftRange string `json:"supportedSyftRange"`
}

// scanExclusions records the paths Golem kept a filesystem scan from reading.
type scanExclusions struct {
	// Applied is false when nothing was excluded, including when grype
	// ignores the exclusions it is given (see scanpaths.ExclusionsUnreliable).
	Applied bool `json:"applied"`
	// Count is the number of excluded files and directories; everything below
	// an excluded directory is part of that one entry.
	Count int `json:"count"`
	// UserAdded is how many of Count are excluded only because the user added
	// them to scan.exclude in their own config, so that a scan on another
	// machine may report findings in them. It is additive, so SchemaVersion is
	// unchanged.
	UserAdded int `json:"userAdded"`
}

// syftRequirementFn returns the syft requirement this Golem supports. It is a
// package-level variable so tests can simulate a build that declares none.
var syftRequirementFn = syftRequirement

// syftRequirement reads syft's supported range from core's requirement table,
// the single source of it.
func syftRequirement() (toolreq.Requirement, error) {
	req, ok := toolreq.Lookup(syftBinary)
	if !ok {
		return toolreq.Requirement{}, fmt.Errorf("this Golem declares no %s requirement", syftBinary)
	}
	return req, nil
}

// runningGolemVersion returns the version of this Golem, which the cmd package
// hands to cmdlog at start-up.
func runningGolemVersion() string {
	if cmdlog.Version == "" {
		return unknownVersion
	}
	return cmdlog.Version
}

// filesystemProvenance builds the record for a filesystem scan.
func filesystemProvenance(reason fallbackReason, exclusions scanExclusions) (scanProvenance, error) {
	syft, err := syftRequirementFn()
	if err != nil {
		return scanProvenance{}, err
	}
	return scanProvenance{
		SchemaVersion:      provenanceSchemaVersion,
		GolemVersion:       runningGolemVersion(),
		ScanMode:           scanModeFilesystem.String(),
		Cataloguer:         cataloguerGrypeEmbedded,
		FallbackReason:     reason.String(),
		Exclusions:         &exclusions,
		PinnedSyftVersion:  syft.Min,
		SupportedSyftRange: syft.Range(),
	}, nil
}

// sbomProvenance builds the record for a scan of the SBOM at sbomPath,
// reading the SBOM's own statement of which tool produced it.
func sbomProvenance(absRoot, sbomPath string) (scanProvenance, error) {
	syft, err := syftRequirementFn()
	if err != nil {
		return scanProvenance{}, err
	}
	creators, err := readSBOMCreators(sbomPath)
	if err != nil {
		return scanProvenance{}, err
	}
	syftVersion := syftVersionFromCreators(creators)
	warnOnUnsupportedProducer(sbomPath, syftVersion, syft)
	cataloguer := cataloguerSyft
	if syftVersion == unknownVersion {
		cataloguer = cataloguerUnknown
	}
	return scanProvenance{
		SchemaVersion:      provenanceSchemaVersion,
		GolemVersion:       runningGolemVersion(),
		ScanMode:           scanModeSBOM.String(),
		Cataloguer:         cataloguer,
		SBOM:               displayPath(absRoot, sbomPath),
		SBOMCreators:       creators,
		SyftVersion:        syftVersion,
		PinnedSyftVersion:  syft.Min,
		SupportedSyftRange: syft.Range(),
	}, nil
}

// warnOnUnsupportedProducer logs when an SBOM was produced by a syft below the
// minimum this Golem supports, or does not say which syft produced it.
func warnOnUnsupportedProducer(sbomPath, syftVersion string, syft toolreq.Requirement) {
	name := filepath.Base(sbomPath)
	supports := "this Golem supports syft " + syft.Range()
	if syftVersion == unknownVersion {
		log.Warnf("SBOM %s does not record which syft produced it; %s", name, supports)
		return
	}
	ok, err := syft.Satisfies(syftVersion)
	if err != nil {
		log.Warnf("SBOM %s records an unrecognised syft version %q; %s", name, syftVersion, supports)
		return
	}
	if ok {
		return
	}
	log.Warnf("SBOM %s was produced by syft %s, below the syft minimum this Golem supports (%s)",
		name, syftVersion, syft.Range())
}

// readSBOMCreators returns the SPDX creationInfo.creators list of the SBOM at
// path. A document without that list — CycloneDX, for instance — yields an
// empty list, not an error; a file that cannot be read or is not JSON is an
// error.
func readSBOMCreators(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading SBOM %q: %w", path, err)
	}
	var doc struct {
		CreationInfo struct {
			Creators []string `json:"creators"`
		} `json:"creationInfo"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing SBOM %q: %w", path, err)
	}
	return doc.CreationInfo.Creators, nil
}

// syftVersionFromCreators extracts the syft version from an SPDX creators
// list, returning unknownVersion when no syft creator is present.
func syftVersionFromCreators(creators []string) string {
	for _, c := range creators {
		if v, ok := strings.CutPrefix(strings.TrimSpace(c), syftCreatorPrefix); ok && v != "" {
			return v
		}
	}
	return unknownVersion
}

// displayPath renders path relative to absRoot when it lies beneath it, and
// unchanged otherwise, so the record does not leak the runner's workspace
// layout for the common case.
func displayPath(absRoot, path string) string {
	rel, err := filepath.Rel(absRoot, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return path
	}
	return filepath.ToSlash(rel)
}

// stampSARIFProvenance writes p into the property bag of every run in the
// SARIF report at sarifPath.
//
// The report is decoded generically, so every field grype wrote — including
// ones this code does not know about — is preserved. Numbers are kept as
// their original literals, and anything after the top-level JSON value is
// rejected rather than silently dropped. The rewrite goes through a temporary
// file and a rename that keeps the report's original permissions, so a
// failure part-way through leaves grype's original report intact rather than
// truncated.
//
// Every failure wraps ErrSARIFUnattributed.
func stampSARIFProvenance(sarifPath string, p scanProvenance) error {
	if err := stampSARIF(sarifPath, p); err != nil {
		return fmt.Errorf("%w: %s: %w", ErrSARIFUnattributed, sarifPath, err)
	}
	return nil
}

// replaceSARIF writes the stamped report. Tests replace it to make the write fail.
var replaceSARIF = writeFileAtomic

func stampSARIF(sarifPath string, p scanProvenance) error {
	info, err := os.Stat(sarifPath)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(sarifPath)
	if err != nil {
		return err
	}

	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return fmt.Errorf("parsing SARIF: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("parsing SARIF: unexpected data after the top-level JSON value")
	}

	if err := addProvenanceToRuns(doc, p); err != nil {
		return err
	}

	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(doc); err != nil {
		return fmt.Errorf("encoding SARIF: %w", err)
	}

	return replaceSARIF(sarifPath, out.Bytes(), info.Mode().Perm())
}

// addProvenanceToRuns sets p under ProvenancePropertyKey in each run's
// property bag, creating the bag where grype did not write one. A report
// with no runs has nothing to attribute the findings to and is rejected.
func addProvenanceToRuns(doc map[string]any, p scanProvenance) error {
	runs, ok := doc["runs"].([]any)
	if !ok || len(runs) == 0 {
		return errors.New("SARIF report contains no runs")
	}
	for i, r := range runs {
		run, ok := r.(map[string]any)
		if !ok {
			return fmt.Errorf("SARIF runs[%d] is not an object", i)
		}
		props, ok := run["properties"].(map[string]any)
		if !ok {
			if _, present := run["properties"]; present {
				return fmt.Errorf("SARIF runs[%d].properties is not an object", i)
			}
			props = map[string]any{}
		}
		props[ProvenancePropertyKey] = p
		run["properties"] = props
	}
	return nil
}

// writeFileAtomic replaces path with data via a temporary file in the same
// directory, so readers never observe a partially-written report. The
// replacement gets perm, which callers take from the file being replaced so
// the rewrite never widens access to it.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
