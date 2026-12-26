// Package scans keeps what each security scan of a repository found, in one
// JSON-lines file per repository under the config directory.
//
// A scan adds one line. It holds the advisories and the packages they are in,
// but not where in the repository or image a package was found.
package scans

import (
	"path/filepath"
	"time"

	"udit.ca/golem/internal/config"
	"udit.ca/golem/internal/stats"
)

// Schema is the version of the line format, which other programs read too. It is
// documented in docs/content/docs/configuration/scan-files.md. Adding a field
// keeps the version; removing one or changing what it means raises it.
const Schema = 1

const dirName = "scans"

// SourceCI marks a scan in CI. One on somebody's machine is [stats.SourceLocal].
const SourceCI = "ci"

// Kinds of target.
const (
	KindRepo       = "repo"
	KindImage      = "image"
	KindFilesystem = "filesystem"
)

// Scan is one line of a scan file: one finished `gol validate security`.
type Scan struct {
	Schema int    `json:"schema"`
	Repo   string `json:"repo"`
	Source string `json:"source"`
	// ID and Attempt name the CI run, and are only there for one.
	ID      string    `json:"id,omitempty"`
	Attempt int       `json:"attempt,omitempty"`
	At      time.Time `json:"at"`
	Gol     string    `json:"gol,omitempty"`
	Commit  string    `json:"commit,omitempty"`
	Grype   string    `json:"grype,omitempty"`
	// DB is when the vulnerability database was built.
	DB      time.Time `json:"db,omitzero"`
	Targets []Target  `json:"targets"`
}

// Target is an image, or the repository, that was scanned.
type Target struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Mode string `json:"mode"`
	// Symbols is true when grype read the scan SBOM, which has the Go function
	// symbols that drop advisories for code that is not linked in.
	Symbols bool `json:"symbols"`
	// Packages is nil when it is not known how many there are.
	Packages *int   `json:"packages,omitempty"`
	Counts   Counts `json:"counts"`
	// Fixable is how many findings have a fix.
	Fixable int `json:"fixable"`
	// Findings is never left out here, so that "none" and "not saved" differ.
	Findings []Finding `json:"findings"`
}

// Counts is the number of findings of each severity.
type Counts struct {
	Critical   int `json:"critical"`
	High       int `json:"high"`
	Medium     int `json:"medium"`
	Low        int `json:"low"`
	Negligible int `json:"negligible"`
	Unknown    int `json:"unknown"`
}

// Finding is an advisory that applies to a package.
type Finding struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	Package  string `json:"package"`
	Version  string `json:"version"`
	Type     string `json:"type"`
	Fixed    string `json:"fixed,omitempty"`
}

// Dir is where the scan files are.
func Dir() string { return filepath.Join(config.ConfigDir(), dirName) }

// Append adds a scan to the file of its repository in dir.
func Append(dir string, scan Scan) error { return stats.AppendLine(dir, scan.Repo, scan) }
