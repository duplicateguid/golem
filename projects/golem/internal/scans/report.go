package scans

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

const (
	grypeName = "grype"
	// sourceImage is the type grype gives a scanned image or the SBOM of one.
	sourceImage = "image"
	// fixStateFixed is the state of an advisory that a release has fixed.
	fixStateFixed = "fixed"
	// versionSeparator is between several fixed versions, as in grype's table.
	versionSeparator = ", "
)

// Severities as they are saved: grype's own, in lower case.
const (
	severityCritical   = "critical"
	severityHigh       = "high"
	severityMedium     = "medium"
	severityLow        = "low"
	severityNegligible = "negligible"
	severityUnknown    = "unknown"
)

// errNotAReport reports JSON that is not a complete report of grype.
var errNotAReport = errors.New("not a grype report")

// Report is what a scan record needs from grype's JSON report of one target.
type Report struct {
	Grype string
	DB    time.Time
	// Image is true when the target is an image or the SBOM of one.
	Image    bool
	Counts   Counts
	Fixable  int
	Findings []Finding
}

// grypeReport is the part of grype's JSON document that is read. The names are
// those of grype/presenter/models. Matches that the user's grype configuration
// ignores are in another list, so they are not counted.
type grypeReport struct {
	Matches []grypeMatch `json:"matches"`
	Source  struct {
		Type string `json:"type"`
	} `json:"source"`
	Descriptor struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		DB      struct {
			Status struct {
				Built time.Time `json:"built"`
			} `json:"status"`
		} `json:"db"`
	} `json:"descriptor"`
}

type grypeMatch struct {
	Vulnerability struct {
		ID       string `json:"id"`
		Severity string `json:"severity"`
		Fix      struct {
			Versions []string `json:"versions"`
			State    string   `json:"state"`
		} `json:"fix"`
	} `json:"vulnerability"`
	Artifact struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Type    string `json:"type"`
	} `json:"artifact"`
}

// ReadReport reads the JSON report that grype wrote to path. A report that was
// cut short is an error.
func ReadReport(path string) (Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Report{}, fmt.Errorf("failed to read the grype report: %w", err)
	}
	var doc grypeReport
	if err := json.Unmarshal(data, &doc); err != nil {
		return Report{}, fmt.Errorf("failed to decode the grype report: %w", err)
	}
	if doc.Descriptor.Name != grypeName || doc.Matches == nil {
		return Report{}, errNotAReport
	}
	r := Report{
		Grype:    doc.Descriptor.Version,
		DB:       doc.Descriptor.DB.Status.Built.UTC().Truncate(time.Second),
		Image:    doc.Source.Type == sourceImage,
		Findings: []Finding{},
	}
	r.addMatches(doc.Matches)
	return r, nil
}

// addMatches adds each finding once. grype matches every copy of a package, such
// as a module linked into several binaries, and its table merges them too.
func (r *Report) addMatches(matches []grypeMatch) {
	seen := make(map[Finding]bool, len(matches))
	for _, m := range matches {
		f := m.finding()
		if seen[f] {
			continue
		}
		seen[f] = true
		r.Findings = append(r.Findings, f)
		r.Counts.add(f.Severity)
		if f.Fixed != "" {
			r.Fixable++
		}
	}
}

func (m grypeMatch) finding() Finding {
	f := Finding{
		ID: m.Vulnerability.ID, Severity: severity(m.Vulnerability.Severity),
		Package: m.Artifact.Name, Version: m.Artifact.Version, Type: m.Artifact.Type,
	}
	if m.Vulnerability.Fix.State == fixStateFixed {
		f.Fixed = strings.Join(m.Vulnerability.Fix.Versions, versionSeparator)
	}
	return f
}

// severity is the saved name of a severity of grype.
func severity(name string) string {
	switch s := strings.ToLower(name); s {
	case severityCritical, severityHigh, severityMedium, severityLow, severityNegligible:
		return s
	default:
		return severityUnknown
	}
}

func (c *Counts) add(severity string) {
	switch severity {
	case severityCritical:
		c.Critical++
	case severityHigh:
		c.High++
	case severityMedium:
		c.Medium++
	case severityLow:
		c.Low++
	case severityNegligible:
		c.Negligible++
	default:
		c.Unknown++
	}
}
