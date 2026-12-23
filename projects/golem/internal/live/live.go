// Package live tracks the work of a command (its steps, and the projects, images
// or charts inside them) and shows it on the terminal as a tree that updates in
// place.
//
// While the tree is shown it is the only thing that writes to the terminal.
// [Run] redirects os.Stdout and os.Stderr, and the task runner sends the output
// of commands here, so a stray line lands in the log area instead of breaking
// the picture. When the work ends, the tree is replaced by plain text that stays
// in the scrollback.
//
// Every function works without a run in progress, so callers do not check for
// one: [Step] and [Do] then only call their function.
package live

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Status is the state of a step or an item.
type Status int

const (
	Waiting Status = iota
	Running
	Done
	Failed
	Skipped
)

// Kinds of item.
const (
	KindProject = "project"
	KindImage   = "image"
	KindChart   = "chart"
)

// ErrInterrupted is returned for work that Ctrl+C stopped or kept from starting.
var ErrInterrupted = errors.New("interrupted")

// ReportedError is an error whose details are already on the terminal, so the
// command's error handler prints nothing more.
type ReportedError struct{ Err error }

func (e *ReportedError) Error() string { return e.Err.Error() }

// Unwrap returns the reported error.
func (e *ReportedError) Unwrap() error { return e.Err }

// Options configure a [Run].
type Options struct {
	// Title names the command, e.g. "gol build".
	Title string
	// Visible shows the tree. Without it the run only keeps times.
	Visible bool
	// Chart prints the waterfall chart when the work ends.
	Chart bool
	// LogPath is where the full output is saved when the command fails. When
	// it is empty the output of failed work is printed instead.
	LogPath string
	// Explain is the command that explains a failure, if there is one.
	Explain string
	// KeepOutput leaves the last output of successful work on the terminal.
	KeepOutput bool
	// Redirected is called each time os.Stdout and os.Stderr were replaced,
	// for loggers that hold on to them.
	Redirected func()
	// Success is the headline of the closing summary, e.g. "Built 1.4.0".
	Success func() string
	// Usual tells how long the step with these items usually takes, if known.
	Usual func(step string, items []string) (time.Duration, bool)
	// Finished receives the times of a run that started at least one step.
	Finished func(Record)
}

// ItemPlan announces an item before it starts.
type ItemPlan struct {
	Kind, Name string
	// Dir is the item's directory, where source files are looked up.
	Dir string
	// Retry is the command that runs only this item again.
	Retry string
	// Aliases are other names the item's commands may carry in their label.
	Aliases []string
	// After names the item this one waits for, if any.
	After string
}

// StepPlan announces a step before it starts.
type StepPlan struct {
	Name  string
	Items []ItemPlan
}

// node is what steps and items have in common.
type node struct {
	name       string
	status     Status
	start, end time.Time
	// lines is the captured output.
	lines []string
	// stages counts the finished build stages by stage name, as docker reports.
	stages map[string]stageCount
	err    error
}

type stageCount struct{ at, of int }

type item struct {
	node
	plan ItemPlan
}

type step struct {
	node
	items []*item
}

// tracker is one run.
type tracker struct {
	opts Options
	ctx  context.Context
	stop context.CancelFunc
	now  func() time.Time

	mu      sync.Mutex
	started time.Time
	ended   time.Time
	// preamble holds output from before the first step.
	preamble node
	steps    []*step
	current  *step
	warnings []string
	// tail is the end of the output of all work.
	tail     []string
	stopping bool
	killOnce sync.Once
	killed   chan struct{}
	// shown is the largest fraction drawn, so the bar never moves back when
	// new items turn up.
	shown float64
}

var active atomic.Pointer[tracker]

// Visible reports whether a tree is on the terminal, which then owns it.
func Visible() bool {
	t := active.Load()
	return t != nil && t.opts.Visible
}

// Tracking reports whether a run is in progress, visible or not.
func Tracking() bool { return active.Load() != nil }

// Run calls fn and tracks the steps it runs. Inside another run it only calls
// fn, whose steps then join the outer run.
func Run(opts Options, fn func() error) error {
	if active.Load() != nil {
		return fn()
	}
	t := newTracker(opts)
	defer t.stop()
	active.Store(t)
	defer active.Store(nil)
	if !opts.Visible {
		err := fn()
		t.finish()
		t.recordRun(err)
		return err
	}
	return t.runVisible(fn)
}

func newTracker(opts Options) *tracker {
	ctx, stop := context.WithCancel(context.Background())
	t := &tracker{opts: opts, ctx: ctx, stop: stop, now: time.Now, killed: make(chan struct{})}
	t.started = t.now()
	return t
}

// Plan announces steps, so the tree shows what is still to come. A step or an
// item that is already known stays as it is.
func Plan(plans ...StepPlan) {
	t := active.Load()
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, p := range plans {
		s := t.stepLocked(p.Name)
		for _, ip := range p.Items {
			s.itemLocked(ip)
		}
	}
}

// Step runs fn as the named step. A step inside another step only calls fn.
func Step(name string, fn func() error) error {
	t := active.Load()
	if t == nil {
		return fn()
	}
	t.mu.Lock()
	if t.current != nil {
		t.mu.Unlock()
		return fn()
	}
	if t.stopping {
		t.mu.Unlock()
		return ErrInterrupted
	}
	s := t.stepLocked(name)
	s.begin(t.now())
	t.current = s
	t.mu.Unlock()

	err := fn()

	t.mu.Lock()
	defer t.mu.Unlock()
	t.current = nil
	s.finish(t.now(), err)
	return err
}

// Items announces items of the running step.
func Items(plans ...ItemPlan) {
	t := active.Load()
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.current == nil {
		return
	}
	for _, p := range plans {
		t.current.itemLocked(p)
	}
}

// Do runs fn as an item of the running step.
func Do(plan ItemPlan, fn func() error) error {
	Items(plan)
	SetItem(plan.Name, Running, nil)
	err := fn()
	if err != nil {
		SetItem(plan.Name, Failed, err)
	} else {
		SetItem(plan.Name, Done, nil)
	}
	return err
}

// SetItem records a change of the named item of the running step. An unknown
// name is ignored.
func SetItem(name string, status Status, err error) {
	t := active.Load()
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.current == nil {
		return
	}
	for _, it := range t.current.items {
		if it.name == name {
			it.set(status, t.now(), err)
			return
		}
	}
}

// Context is cancelled when the user presses Ctrl+C.
func Context() context.Context {
	if t := active.Load(); t != nil {
		return t.ctx
	}
	return context.Background()
}

// CommandOutput returns the writer for the output of the command with this
// label. Close it when the command ends.
func CommandOutput(label string) io.WriteCloser {
	t := active.Load()
	if t == nil {
		return nopCloser{io.Discard}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return &lineWriter{emit: t.appendTo(t.ownerLocked(label))}
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

func (t *tracker) appendTo(n *node) func(string) {
	return func(line string) {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.addLocked(n, line)
	}
}

// addLocked records a line of n and, unless it is empty, shows it in the log
// area, with the name of its owner while several items run.
func (t *tracker) addLocked(n *node, line string) {
	n.add(line)
	line = strings.TrimSpace(n.lines[len(n.lines)-1])
	if line == "" {
		return
	}
	if t.runningItems() > 1 {
		line = n.name + "  " + line
	}
	t.tail = append(t.tail, line)
	if len(t.tail) > logHeight {
		t.tail = append([]string(nil), t.tail[len(t.tail)-logHeight:]...)
	}
}

func (t *tracker) runningItems() int {
	count := 0
	if t.current != nil {
		for _, it := range t.current.items {
			if it.status == Running {
				count++
			}
		}
	}
	return count
}

// ownerLocked finds what a command belongs to: the item its label names, else
// the only running item, else the step.
func (t *tracker) ownerLocked(label string) *node {
	if t.current == nil {
		// Output between two steps belongs to the one that just ended.
		if len(t.steps) == 0 {
			return &t.preamble
		}
		return &t.steps[len(t.steps)-1].node
	}
	var running, named *item
	count, longest := 0, 0
	for _, it := range t.current.items {
		if it.status != Running {
			continue
		}
		count++
		running = it
		for _, name := range append([]string{it.name}, it.plan.Aliases...) {
			if len(name) > longest && labelNames(label, name) {
				named, longest = it, len(name)
			}
		}
	}
	switch {
	case named != nil:
		return &named.node
	case count == 1:
		return &running.node
	default:
		return &t.current.node
	}
}

// labelNames reports whether label carries name as an image reference, such as
// "docker build api:1.4.0" or "docker push registry/team/api:1.4.0".
func labelNames(label, name string) bool {
	ref := name + ":"
	for from := 0; ; {
		i := strings.Index(label[from:], ref)
		if i < 0 {
			return false
		}
		i += from
		if i == 0 || label[i-1] == ' ' || label[i-1] == '/' {
			return true
		}
		from = i + 1
	}
}

func (t *tracker) stepLocked(name string) *step {
	for _, s := range t.steps {
		if s.name == name {
			return s
		}
	}
	s := &step{node: node{name: name}}
	t.steps = append(t.steps, s)
	return s
}

func (s *step) itemLocked(p ItemPlan) {
	for _, it := range s.items {
		if it.name == p.Name {
			return
		}
	}
	s.items = append(s.items, &item{node: node{name: p.Name}, plan: p})
}

func (n *node) begin(now time.Time) {
	n.status, n.start, n.end, n.stages = Running, now, time.Time{}, nil
}

func (n *node) finish(now time.Time, err error) {
	n.end, n.err, n.status = now, err, Done
	if err != nil {
		n.status = Failed
	}
}

func (n *node) set(status Status, now time.Time, err error) {
	switch status {
	case Running:
		n.begin(now)
	case Done, Failed:
		n.finish(now, err)
		n.status = status
	case Waiting, Skipped:
		n.status = status
	}
}

// elapsed is how long n ran, up to now while it still runs.
func (n *node) elapsed(now time.Time) time.Duration {
	switch {
	case n.start.IsZero():
		return 0
	case n.end.IsZero():
		return now.Sub(n.start)
	default:
		return n.end.Sub(n.start)
	}
}

func (n *node) add(line string) {
	line = cleanLine(line)
	n.lines = append(n.lines, line)
	n.countStage(line)
}

// close ends the run. Work that is still running was abandoned.
func (t *tracker) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ended = t.now()
	for _, n := range t.leaves() {
		if n.status == Running {
			n.finish(t.ended, ErrInterrupted)
		}
	}
}

// finish closes the run and prints the chart of a run that showed no tree.
func (t *tracker) finish() {
	t.close()
	if t.opts.Chart {
		t.printPlain(t.chart(newTheme(true), terminalWidth()))
	}
}
