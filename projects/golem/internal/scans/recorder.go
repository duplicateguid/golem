package scans

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/log"

	"udit.ca/golem/internal/stats"
)

// GitHub Actions sets these to the run a job belongs to.
const (
	envRunID      = "GITHUB_RUN_ID"
	envRunAttempt = "GITHUB_RUN_ATTEMPT"
	// envSHA is the commit the run is for.
	envSHA = "GITHUB_SHA"
	// shortCommit is the length of a short commit id.
	shortCommit = 7
)

const hexDigits = "0123456789abcdef"

// Recorder saves the scans of one repository.
type Recorder struct {
	// Dir holds the scan files.
	Dir string
	// Gol is the version of this CLI.
	Gol string
	// CI is true in CI, whose records also name the run.
	CI bool

	// Prepare, if set, is called before a save, to create the directory that
	// holds Dir.
	Prepare func() error

	repo   func() string
	commit func() string
}

// NewRecorder returns a recorder for the repository in workDir.
func NewRecorder(dir, workDir, gol string, ci bool) *Recorder {
	return &Recorder{
		Dir: dir, Gol: gol, CI: ci,
		repo:   func() string { return stats.RepoID(workDir) },
		commit: func() string { return stats.ShortCommit(workDir) },
	}
}

// Save adds a scan that began at started. The record is an extra, so a failure is
// only logged. A scan of which no target finished is not saved.
func (r *Recorder) Save(started time.Time, grype string, db time.Time, targets []Target) {
	if len(targets) == 0 {
		log.Debug("scan not saved: no target finished")
		return
	}
	scan := Scan{
		Schema: Schema, Repo: r.repo(), Source: stats.SourceLocal,
		At: started.UTC().Truncate(time.Second), Gol: r.Gol, Commit: r.commit(),
		Grype: grype, DB: db, Targets: targets,
	}
	if r.CI {
		scan.Source = SourceCI
		scan.ID = os.Getenv(envRunID)
		scan.Attempt, _ = strconv.Atoi(os.Getenv(envRunAttempt))
		if scan.Commit == "" {
			scan.Commit = runCommit()
		}
	}
	if err := r.append(scan); err != nil {
		log.Debug("scan not saved", "err", err)
	}
}

// runCommit is the short id of the commit a CI run is for, or "" when the run
// does not tell it. A scan in CI can be of a directory that is not a checkout.
func runCommit() string {
	sha := os.Getenv(envSHA)
	for _, c := range sha {
		if !strings.ContainsRune(hexDigits, c) {
			return ""
		}
	}
	return sha[:min(shortCommit, len(sha))]
}

func (r *Recorder) append(scan Scan) error {
	if r.Prepare != nil {
		if err := r.Prepare(); err != nil {
			return err
		}
	}
	return Append(r.Dir, scan)
}
