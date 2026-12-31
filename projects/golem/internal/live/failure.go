package live

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const (
	maxCardWidth = 100
	// maxCards is how many failed items get a card. The rest is in the log.
	maxCards = 3
	// contextLines are shown above and below the line with the error.
	contextLines = 2
	maxMessage   = 8
	// maxMessageLine cuts a line of output that has no useful length.
	maxMessageLine = 400
)

// failure is what a card shows.
type failure struct {
	name, message string
	// own marks a message gol wrote, which is shown in full.
	own       bool
	file      string
	line, col int
	excerpt   []excerptLine
}

type excerptLine struct {
	number int
	text   string
}

// matcher recognises one tool's way of naming the place of an error.
type matcher struct {
	re *regexp.Regexp
	// file, line, col and msg are group numbers. 0 means the tool does not
	// say.
	file, line, col, msg int
	// last takes the last match instead of the first.
	last bool
	// message finds the text of an error that is on a line of its own, after
	// the place or, failing that, before it.
	message *regexp.Regexp
	// above looks for message only before the place, as for a tool that heads
	// each error with it, so that the next error's heading is not taken.
	above bool
}

// matchers are tried in order, the most specific first.
var matchers = []matcher{
	// tsc: src/a.ts(14,7): error TS2304: ... and csc: /p/A.cs(14,7): error CS0103: ...
	{re: regexp.MustCompile(`^\s*(\S[^(]*\.\w+)\((\d+),(\d+)\): error (.+)$`), file: 1, line: 2, col: 3, msg: 4},
	// tsc and vue-tsc with --pretty: src/a.ts:14:7 - error TS2304: ...
	{re: regexp.MustCompile(`^\s*(\S+\.\w+):(\d+):(\d+) - error (.+)$`), file: 1, line: 2, col: 3, msg: 4},
	// Blood: "--> main.blood:14:7" under the line that says what is wrong.
	{re: regexp.MustCompile(`^\s*--> (\S+\.blood):(\d+):(\d+)$`), file: 1, line: 2, col: 3, above: true,
		message: regexp.MustCompile(`^(?:.*\[\w+\] rejected )?(.*?\S)(?: at \S+\.blood:\d+:\d+.*)?$`)},
	// blood lint: main.blood:14:7: warning lint[unused_local] ..., which fails
	// the lint step, so "warning" is left out of the message.
	{re: regexp.MustCompile(`^(\S+\.blood):(\d+):(\d+): warning (lint\[.+)$`), file: 1, line: 2, col: 3, msg: 4},
	// Maven: [ERROR] /p/A.java:[14,7] ...
	{re: regexp.MustCompile(`^\[ERROR\] (\S+\.\w+):\[(\d+),(\d+)\] (.+)$`), file: 1, line: 2, col: 3, msg: 4},
	// javac, gcc: A.java:14: error: ..., a.c:14:7: error: ...
	{re: regexp.MustCompile(`^\s*(\S+\.\w+):(\d+):(?:(\d+):)? (?:fatal )?error: (.+)$`), file: 1, line: 2, col: 3, msg: 4},
	// Helm: Error: ... template: chart/templates/a.yaml:14:7: ...
	{re: regexp.MustCompile(`(?:template: |parse error at \()([\w./-]+\.\w+):(\d+)(?::(\d+))?\)?: (.+)$`), file: 1, line: 2, col: 3, msg: 4},
	// go build, go vet and most linters: ./a.go:14:7: ...
	{re: regexp.MustCompile(`^\s*(?:vet: )?([\w@./+-]+\.\w+):(\d+):(\d+): (.+)$`), file: 1, line: 2, col: 3, msg: 4},
	// go test: a_test.go:14: ...
	{re: regexp.MustCompile(`^\s+(\w+_test\.go):(\d+): (.+)$`), file: 1, line: 2, msg: 3},
	// pytest: tests/test_a.py:14: AssertionError, explained by an "E   " line.
	{re: regexp.MustCompile(`^(\S+\.py):(\d+): (\w+)$`), file: 1, line: 2, msg: 3, message: regexp.MustCompile(`^E\s+(.+)$`)},
	// Python: the last frame of a traceback, then "SomeError: ...".
	{re: regexp.MustCompile(`^\s*File "([^"<]+)", line (\d+)`), file: 1, line: 2, last: true, message: regexp.MustCompile(`^(\w[\w.]*(?:Error|Exception|Exit)\b.*)$`)},
}

// dockerfileLine is where BuildKit says which instruction failed. It only
// matters when the instruction's own output names no better place.
var dockerfileLine = regexp.MustCompile(`^(\S*Dockerfile\S*):(\d+)$`)

var (
	errorLine   = regexp.MustCompile(`(?i)^\W*(?:npm |pnpm )?(?:error|err!|fatal|failed|panic)\b\W*(.*)$`)
	warningText = regexp.MustCompile(`(?i)^warn(ing)?\b`)
	exitNoise   = regexp.MustCompile(`(?i)exit(ed)? (status|code)|did not complete successfully|failed to run task|^task: \[`)
)

// writeFailures draws a card for everything that failed. The caller holds t.mu.
func (t *tracker) writeFailures(b *strings.Builder, th theme, width int) {
	failed := t.failedNodes()
	if t.opts.LogPath == "" {
		for _, n := range failed {
			writeOutput(b, th, n)
		}
		return
	}
	for i, f := range failed {
		if i == maxCards {
			_, _ = fmt.Fprintln(b, th.muted.Render(fmt.Sprintf("  … and %d more, see the log", len(failed)-maxCards)))
			break
		}
		_, _ = fmt.Fprintln(b)
		_, _ = fmt.Fprint(b, t.describe(f).card(th, width))
	}
	if len(failed) == 0 {
		return
	}
	_, _ = fmt.Fprintln(b)
	for i, f := range failed {
		if retry := t.retryFor(f); i == 0 || retry != t.opts.Title {
			_, _ = fmt.Fprintln(b, "  "+th.muted.Render("Retry  ")+th.warning.Render(retry))
		}
	}
	_, _ = fmt.Fprintln(b, "  "+th.muted.Render("Log    ")+th.info.Render(t.opts.LogPath))
	if t.opts.Explain != "" {
		_, _ = fmt.Fprintln(b, "  "+th.muted.Render("Why    ")+th.warning.Render(t.opts.Explain))
	}
}

func writeOutput(b *strings.Builder, th theme, n *node) {
	if len(n.lines) == 0 {
		return
	}
	_, _ = fmt.Fprintln(b, "\n"+th.danger.Bold(true).Render("── Full output: "+n.name+" ──"))
	for _, l := range n.lines {
		_, _ = fmt.Fprintln(b, "  "+l)
	}
	_, _ = fmt.Fprintln(b)
}

// failedNodes are the failed items, and the failed steps without one.
func (t *tracker) failedNodes() []*node {
	var out []*node
	for _, s := range t.steps {
		before := len(out)
		for _, it := range s.items {
			if it.status == Failed {
				out = append(out, &it.node)
			}
		}
		if s.status == Failed && len(out) == before {
			out = append(out, &s.node)
		}
	}
	return out
}

func (t *tracker) itemOf(n *node) *item {
	for _, s := range t.steps {
		for _, it := range s.items {
			if &it.node == n {
				return it
			}
		}
	}
	return nil
}

func (t *tracker) retryFor(n *node) string {
	if it := t.itemOf(n); it != nil && it.plan.Retry != "" {
		return it.plan.Retry
	}
	return t.opts.Title
}

// describe works out what went wrong from the output and the error of n.
func (t *tracker) describe(n *node) failure {
	dir := ""
	if it := t.itemOf(n); it != nil {
		dir = it.plan.Dir
	}
	var exit *exec.ExitError
	if n.err != nil && !errors.As(n.err, &exit) {
		// gol itself found the problem, and its message says what to do.
		return failure{name: n.name, message: n.err.Error(), own: true}
	}
	lines := make([]string, len(n.lines))
	for i, l := range n.lines {
		lines[i] = buildkitPrefix.ReplaceAllString(l, "")
	}
	f, ok := locate(lines)
	if !ok {
		f.message = lastError(lines)
		if f.message == "" && n.err != nil {
			f.message = n.err.Error()
		}
	}
	f.name = n.name
	f.message = ansi.Truncate(f.message, maxMessageLine, "…")
	f.readExcerpt(dir)
	return f
}

// locate finds the error that names a place in a file.
func locate(lines []string) (failure, bool) {
	for _, m := range matchers {
		if f, ok := m.find(lines); ok {
			return f, true
		}
	}
	for _, l := range lines {
		if g := dockerfileLine.FindStringSubmatch(l); g != nil {
			return failure{file: g[1], line: atoi(g[2]), message: lastError(lines)}, true
		}
	}
	return failure{}, false
}

func (m matcher) find(lines []string) (failure, bool) {
	var out failure
	found := false
	for i, l := range lines {
		g := m.re.FindStringSubmatch(l)
		if g == nil {
			continue
		}
		f := failure{file: g[m.file], line: atoi(g[m.line]), message: g[m.msg]}
		if m.msg == 0 {
			f.message = ""
		}
		if m.col > 0 {
			f.col = atoi(g[m.col])
		}
		if warningText.MatchString(f.message) {
			continue
		}
		if m.message != nil {
			f.message = m.messageAt(lines, i, f.message)
		}
		out, found = f, true
		if !m.last {
			break
		}
	}
	return out, found
}

// messageAt returns the message of the error whose place is on line at.
func (m matcher) messageAt(lines []string, at int, fallback string) string {
	if m.above {
		return nearest(lines[:at], at, m.message, fallback)
	}
	return nearest(lines, at, m.message, fallback)
}

// nearest returns what re finds after line at, else before it, else fallback.
func nearest(lines []string, at int, re *regexp.Regexp, fallback string) string {
	for _, l := range lines[at:] {
		if g := re.FindStringSubmatch(l); g != nil {
			return g[1]
		}
	}
	for i := at - 1; i >= 0; i-- {
		if g := re.FindStringSubmatch(lines[i]); g != nil {
			return g[1]
		}
	}
	return fallback
}

// lastError is the last line that reads like an error and says more than that
// a command failed. Without one it is the end of the output.
func lastError(lines []string) string {
	for i := len(lines) - 1; i >= 0; i-- {
		if errorLine.MatchString(lines[i]) && !exitNoise.MatchString(lines[i]) {
			return strings.TrimSpace(lines[i])
		}
	}
	var tail []string
	for i := len(lines) - 1; i >= 0 && len(tail) < 3; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" && !exitNoise.MatchString(s) {
			tail = append([]string{ansi.Truncate(s, maxMessageLine/3, "…")}, tail...)
		}
	}
	return strings.Join(tail, "\n")
}

func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// readExcerpt loads the lines around the error when the file can be found.
func (f *failure) readExcerpt(dir string) {
	path := resolve(dir, f.file)
	if path == "" || f.line < 1 {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if wd, err := os.Getwd(); err == nil {
		if rel, err := filepath.Rel(wd, path); err == nil && !strings.HasPrefix(rel, "..") {
			f.file = rel
		}
	}
	src := strings.Split(string(data), "\n")
	if f.line > len(src) {
		return
	}
	for i := max(1, f.line-contextLines); i <= min(len(src), f.line+contextLines); i++ {
		f.excerpt = append(f.excerpt, excerptLine{i, cleanLine(src[i-1])})
	}
}

// resolve finds the file an error names. The path may be relative to the item
// or the repository, or be the file's place inside a build container, of which
// the first directories do not exist here.
func resolve(dir, name string) string {
	if name == "" {
		return ""
	}
	parts := strings.Split(filepath.ToSlash(filepath.Clean(name)), "/")
	for i := range parts {
		rest := filepath.Join(parts[i:]...)
		for _, base := range []string{dir, "."} {
			if i == 0 && filepath.IsAbs(name) {
				rest = name
				base = ""
			}
			path, err := filepath.Abs(filepath.Join(base, rest))
			if err != nil {
				continue
			}
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return path
			}
		}
	}
	return ""
}

// card draws the failure in a box.
func (f failure) card(th theme, width int) string {
	inner := min(maxCardWidth, width-2) - 4
	if inner < 20 {
		inner = 20
	}
	var body []string
	if f.file != "" {
		place := f.file
		if f.line > 0 {
			place += ":" + strconv.Itoa(f.line)
		}
		if f.col > 0 {
			place += ":" + strconv.Itoa(f.col)
		}
		body = append(body, th.info.Render(ansi.TruncateLeft(place, max(0, ansi.StringWidth(place)-inner), "…")))
	}
	message := strings.Split(ansi.Wrap(strings.TrimSpace(f.message), inner, ""), "\n")
	if len(message) > maxMessage && !f.own {
		message = append(message[:maxMessage], "…")
	}
	for _, l := range message {
		body = append(body, th.bold.Render(cleanLine(l)))
	}
	if len(f.excerpt) > 0 {
		body = append(body, "")
		body = append(body, f.excerptBody(th, inner)...)
	}

	border := th.danger
	title := ansi.Truncate(f.name+" failed", inner-2, "…")
	var b strings.Builder
	_, _ = fmt.Fprintln(&b, border.Render("╭─ "+title+" "+strings.Repeat("─", max(0, inner-ansi.StringWidth(title)-1))+"╮"))
	for _, l := range body {
		_, _ = fmt.Fprintln(&b, border.Render("│")+" "+pad(l, inner)+" "+border.Render("│"))
	}
	_, _ = fmt.Fprintln(&b, border.Render("╰"+strings.Repeat("─", inner+2)+"╯"))
	return b.String()
}

func (f failure) excerptBody(th theme, inner int) []string {
	numW := len(strconv.Itoa(f.excerpt[len(f.excerpt)-1].number))
	out := make([]string, 0, len(f.excerpt)+1)
	for _, l := range f.excerpt {
		mark, style := "  ", th.muted
		if l.number == f.line {
			mark, style = th.danger.Render("▸ "), th.text
		}
		out = append(out, mark+th.muted.Render(fmt.Sprintf("%*d │ ", numW, l.number))+
			style.Render(ansi.Truncate(l.text, inner-numW-5, "…")))
		if l.number == f.line && f.col > 0 && f.col+numW+5 <= inner {
			out = append(out, "  "+strings.Repeat(" ", numW)+th.muted.Render(" │ ")+
				strings.Repeat(" ", f.col-1)+th.danger.Render("^"))
		}
	}
	return out
}
