package stats

import (
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/log"

	"udit.ca/golem/internal/live"
	"udit.ca/golem/internal/version"
)

const (
	// recentBytes is how much of a stats file is read for estimates: a few
	// hundred runs, so a long history does not slow a command down.
	recentBytes = 256 << 10
	// estimateRuns is how many passing runs an estimate is the median of.
	estimateRuns = 5
)

// History saves the runs of one command in the current repository, and knows
// how long its steps took before.
type History struct {
	// Dir holds the stats files.
	Dir string
	// Command is the command without its arguments, e.g. "build go".
	Command string
	// Gol is the version of this CLI.
	Gol string

	// Prepare, if set, is called before the first save, to create the directory
	// that holds Dir.
	Prepare func() error

	repo   func() string
	commit func() string
	usual  func() map[string]time.Duration
}

// NewHistory returns the history of command for the repository in workDir.
func NewHistory(dir, workDir, command, gol string) *History {
	h := &History{Dir: dir, Command: command, Gol: gol}
	h.repo = sync.OnceValue(func() string { return RepoID(workDir) })
	h.commit = func() string { return ShortCommit(workDir) }
	h.usual = sync.OnceValue(func() map[string]time.Duration {
		runs, err := readFile(filepath.Join(dir, fileName(h.repo())), recentBytes)
		if err != nil {
			log.Debug("no estimates", "err", err)
		}
		return estimates(runs)
	})
	return h
}

// ShortCommit is the short id of the commit checked out in dir, or "" when there
// is none.
func ShortCommit(dir string) string {
	sha, err := version.NewGitClient(dir).FullSHA()
	if err != nil {
		return ""
	}
	return sha[:min(7, len(sha))]
}

// Usual is how long the step took in its last passing runs with these items.
func (h *History) Usual(step string, items []string) (time.Duration, bool) {
	d, ok := h.usual()[stepKey(step, items)]
	return d, ok
}

// Save adds a finished run. Stats are an extra, so a failure is only logged.
func (h *History) Save(r live.Record) {
	run := Run{
		Schema: Schema, Repo: h.repo(), Source: SourceLocal,
		At: r.Started.Truncate(time.Second), Command: h.Command, Gol: h.Gol, Commit: h.commit(),
		Result: result(r.Status), Seconds: seconds(r.Took),
	}
	for _, s := range r.Steps {
		step := Step{Name: s.Name, Start: seconds(s.Start), Seconds: seconds(s.Took), Result: result(s.Status)}
		for _, it := range s.Items {
			step.Items = append(step.Items, Item{
				Kind: it.Kind, Name: it.Name,
				Start: seconds(it.Start), Seconds: seconds(it.Took), Result: result(it.Status),
			})
		}
		run.Steps = append(run.Steps, step)
	}
	if err := h.append(run); err != nil {
		log.Debug("stats not saved", "err", err)
	}
}

func (h *History) append(run Run) error {
	if h.Prepare != nil {
		if err := h.Prepare(); err != nil {
			return err
		}
	}
	return Append(h.Dir, run)
}

func seconds(d time.Duration) float64 { return math.Round(d.Seconds()*100) / 100 }

func result(s live.Status) string {
	switch s {
	case live.Done:
		return Passed
	case live.Failed:
		return Failed
	case live.Waiting, live.Running, live.Skipped:
		return Stopped
	default:
		return Stopped
	}
}

// stepKey tells apart runs of a step that worked on different items: one image
// takes less time than all of them.
func stepKey(step string, items []string) string {
	sorted := slices.Sorted(slices.Values(items))
	return step + "\x00" + strings.Join(sorted, "\x00")
}

// estimates maps each step to the median time of its last passing runs. The
// median keeps one odd run from skewing it.
func estimates(runs []Run) map[string]time.Duration {
	times := map[string][]float64{}
	for _, r := range slices.Backward(runs) {
		for _, s := range r.Steps {
			if s.Result != Passed {
				continue
			}
			names := make([]string, len(s.Items))
			for i, it := range s.Items {
				names[i] = it.Name
			}
			key := stepKey(s.Name, names)
			if len(times[key]) < estimateRuns {
				times[key] = append(times[key], s.Seconds)
			}
		}
	}
	out := make(map[string]time.Duration, len(times))
	for key, t := range times {
		out[key] = time.Duration(Median(t) * float64(time.Second))
	}
	return out
}

// Median is the middle value, or 0 when there are none.
func Median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := slices.Sorted(slices.Values(values))
	mid := len(sorted) / 2
	if len(sorted)%2 == 0 {
		return (sorted[mid-1] + sorted[mid]) / 2
	}
	return sorted[mid]
}
