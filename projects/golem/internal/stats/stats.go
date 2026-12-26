// Package stats keeps how long the commands of each repository took and how they
// ended, in one JSON-lines file per repository under the config directory.
//
// A run adds one line. Nothing a command printed is saved, and neither are its
// arguments: only the names of its steps, projects, images and charts.
package stats

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"udit.ca/golem/internal/config"
)

// Schema is the version of the line format, which other programs read too. It is
// documented in docs/content/docs/configuration/stats-files.md. Adding a field
// keeps the version; removing one or changing what it means raises it.
const Schema = 1

const (
	dirName = "stats"
	fileExt = ".jsonl"
)

// Results of a run, a step or an item.
const (
	Passed  = "passed"
	Failed  = "failed"
	Stopped = "stopped"
)

// SourceLocal marks a run on somebody's own machine.
const SourceLocal = "local"

// Run is one line of a stats file: one command that did some work.
type Run struct {
	Schema  int       `json:"schema"`
	Repo    string    `json:"repo"`
	Source  string    `json:"source"`
	At      time.Time `json:"at"`
	Command string    `json:"command"`
	Gol     string    `json:"gol,omitempty"`
	Commit  string    `json:"commit,omitempty"`
	Result  string    `json:"result"`
	Seconds float64   `json:"seconds"`
	Steps   []Step    `json:"steps"`
}

// Step is a part of a run. Start counts from the start of the run.
type Step struct {
	Name    string  `json:"name"`
	Start   float64 `json:"start"`
	Seconds float64 `json:"seconds"`
	Result  string  `json:"result"`
	Items   []Item  `json:"items,omitempty"`
}

// Item is a project, image or chart that a step worked on.
type Item struct {
	Kind    string  `json:"kind"`
	Name    string  `json:"name"`
	Start   float64 `json:"start"`
	Seconds float64 `json:"seconds"`
	Result  string  `json:"result"`
}

// Dir is where the stats files are.
func Dir() string { return filepath.Join(config.ConfigDir(), dirName) }

// Append adds a run to the file of its repository in dir.
func Append(dir string, run Run) error { return AppendLine(dir, run.Repo, run) }

// AppendLine adds record as one JSON line to the file of repo in dir. Other
// records kept per repository, such as security scans, use it too, so they get
// the same file names, permissions and handling of a line that was cut short.
func AppendLine(dir, repo string, record any) error {
	line, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("failed to encode stats: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("failed to create stats directory: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, fileName(repo)), os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("failed to open stats file: %w", err)
	}
	if endsMidLine(f) {
		line = append([]byte("\n"), line...)
	}
	// One write, so the lines of two commands that end together stay apart.
	_, err = f.Write(append(line, '\n'))
	if err := errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("failed to save stats: %w", err)
	}
	return nil
}

// endsMidLine reports whether the last write to f was cut short.
func endsMidLine(f *os.File) bool {
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return false
	}
	last := make([]byte, 1)
	_, err = f.ReadAt(last, info.Size()-1)
	return err == nil && last[0] != '\n'
}

// readFile reads the runs in path, only from its last tail bytes when tail is
// not zero. A file that does not exist has no runs, and a line that cannot be
// read, or that a newer gol wrote in another format, is skipped.
func readFile(path string, tail int64) ([]Run, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to open stats file: %w", err)
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err == nil && tail > 0 && info.Size() > tail {
		// The first line is then likely cut, and skipped.
		if _, err := f.Seek(-tail, io.SeekEnd); err != nil {
			return nil, fmt.Errorf("failed to read stats file: %w", err)
		}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("failed to read stats file: %w", err)
	}
	var runs []Run
	for line := range bytes.Lines(data) {
		var r Run
		if json.Unmarshal(line, &r) == nil && r.Schema == Schema {
			runs = append(runs, r)
		}
	}
	return runs, nil
}
