package live

import (
	"bytes"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// lineWriter splits what it is given into lines of any length.
type lineWriter struct {
	mu   sync.Mutex
	buf  []byte
	emit func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		w.emit(string(w.buf[:i]))
		w.buf = w.buf[i+1:]
	}
}

// Close passes on a last line that had no newline.
func (w *lineWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.buf) > 0 {
		w.emit(string(w.buf))
		w.buf = nil
	}
	return nil
}

// cleanLine makes a line of command output safe to draw: no colour codes or
// cursor movement, and only the last state of a line that redrew itself.
func cleanLine(s string) string {
	s = strings.TrimSuffix(s, "\r")
	if i := strings.LastIndexByte(s, '\r'); i >= 0 {
		s = s[i+1:]
	}
	s = strings.ReplaceAll(ansi.Strip(s), "\t", "    ")
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

// buildkitPrefix is the vertex number and time BuildKit puts before each line.
var buildkitPrefix = regexp.MustCompile(`^#\d+ (?:\d+\.\d+ )?`)

var (
	buildkitStage = regexp.MustCompile(`^#\d+ \[(?:([^\]]*?) +)?(\d+)/(\d+)\]`)
	legacyStage   = regexp.MustCompile(`^Step (\d+)/(\d+) :`)
)

// countStage reads the progress docker reports, as "[build 3/7]" or "Step 3/7".
func (n *node) countStage(line string) {
	name, at, of := "", "", ""
	if m := buildkitStage.FindStringSubmatch(line); m != nil {
		name, at, of = m[1], m[2], m[3]
	} else if m := legacyStage.FindStringSubmatch(line); m != nil {
		at, of = m[1], m[2]
	} else {
		return
	}
	a, errAt := strconv.Atoi(at)
	o, errOf := strconv.Atoi(of)
	if errAt != nil || errOf != nil || o == 0 || a > o {
		return
	}
	if n.stages == nil {
		n.stages = map[string]stageCount{}
	}
	if a > n.stages[name].at {
		n.stages[name] = stageCount{at: a, of: o}
	}
}

// stage sums the docker stages of n, or returns 0, 0 when there are none.
func (n *node) stage() (at, of int) {
	for _, c := range n.stages {
		at, of = at+c.at, of+c.of
	}
	return at, of
}

// fraction is how much of n is finished, as far as its output tells.
func (n *node) fraction() float64 {
	switch n.status {
	case Done, Failed, Skipped:
		return 1
	case Running:
		if at, of := n.stage(); of > 0 {
			// The stage that is running is not finished yet.
			return float64(at-1) / float64(of)
		}
	case Waiting:
	}
	return 0
}

var warningLine = regexp.MustCompile(`(?i)^\W*warn(ing)?\b`)

// drainTimeout is how long stdio waits for the last redirected output. A
// process left running in the background can hold the pipe open.
const drainTimeout = 250 * time.Millisecond

// captureStdio sends everything written to os.Stdout and os.Stderr to t until
// the returned function is called. Processes that inherit them are included.
func (t *tracker) captureStdio() (release func(), err error) {
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		_, _ = outR.Close(), outW.Close()
		return nil, err
	}
	stdout, stderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW

	done := make(chan struct{})
	var readers sync.WaitGroup
	for _, r := range []*os.File{outR, errR} {
		readers.Go(func() { t.copyStray(r) })
	}
	go func() { readers.Wait(); close(done) }()

	return func() {
		os.Stdout, os.Stderr = stdout, stderr
		_, _ = outW.Close(), errW.Close()
		select {
		case <-done:
		case <-time.After(drainTimeout):
		}
		_, _ = outR.Close(), errR.Close()
	}, nil
}

// copyStray keeps output that no command was running for. Warnings are repeated
// after the summary, because the log area does not stay on screen.
func (t *tracker) copyStray(r io.Reader) {
	w := &lineWriter{emit: func(line string) {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.addLocked(t.ownerLocked(""), line)
		if clean := cleanLine(line); warningLine.MatchString(clean) {
			t.warnings = append(t.warnings, clean)
		}
	}}
	_, _ = io.Copy(w, r)
	_ = w.Close()
}
