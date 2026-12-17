// Package generators — name_migration_lines.go edits a file line by line for the
// CI move (name_migration_ci.go). Every edit names a line of the original file,
// so the line numbers a parse reports stay valid while editing.
package generators

import "strings"

// lineFile is a file being edited.
type lineFile struct {
	// lines are the original lines with their endings.
	lines    []string
	ending   string
	replaced map[int]string
	removed  map[int]bool
	// added holds the lines to write before each original line.
	added map[int][]string
}

// newLineFile splits content for editing.
func newLineFile(content string) *lineFile {
	return &lineFile{
		lines:    splitKeepNewlines(content),
		ending:   dominantLineEnding([]byte(content)),
		replaced: map[int]string{},
		removed:  map[int]bool{},
		added:    map[int][]string{},
	}
}

// body returns line i, with the replacements made so far, without its ending.
func (f *lineFile) body(i int) string {
	if line, ok := f.replaced[i]; ok {
		return line
	}
	return strings.TrimRight(f.lines[i], "\r\n")
}

// indent returns the leading spaces of line i.
func (f *lineFile) indent(i int) string {
	line := f.body(i)
	return line[:len(line)-len(strings.TrimLeft(line, " "))]
}

// replaceIn replaces the first old in line i.
func (f *lineFile) replaceIn(i int, old, updated string) {
	f.replaced[i] = strings.Replace(f.body(i), old, updated, 1)
}

// remove drops the lines from from up to, but not including, to.
func (f *lineFile) remove(from, to int) {
	for i := from; i < to; i++ {
		f.removed[i] = true
	}
}

// removeCode drops the lines from from up to, but not including, to, keeping the
// comments written in them.
func (f *lineFile) removeCode(from, to int) {
	for i := from; i < to; i++ {
		body := f.body(i)
		code := codeOf(body)
		switch comment := strings.TrimSpace(body[len(code):]); {
		case comment == "":
			f.removed[i] = true
		case code != "":
			f.replaced[i] = f.indent(i) + comment
		}
	}
}

// insert adds lines before line at, after any already added there.
func (f *lineFile) insert(at int, lines ...string) {
	f.added[at] = append(f.added[at], lines...)
}

// blockEnd returns the index after the last line of the block that line start
// opens, whose key is indented by indent columns.
func (f *lineFile) blockEnd(start, indent int) int {
	end := start + 1
	for i := start + 1; i < len(f.lines); i++ {
		line := f.body(i)
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
		case len(line)-len(strings.TrimLeft(line, " ")) > indent:
			end = i + 1
		case !strings.HasPrefix(trimmed, "#"):
			return end
		}
	}
	return end
}

// render returns the edited content.
func (f *lineFile) render() string {
	var b strings.Builder
	write := func(added []string) {
		for _, line := range added {
			b.WriteString(line + f.ending)
		}
	}
	for i, line := range f.lines {
		write(f.added[i])
		if !f.removed[i] {
			body := strings.TrimRight(line, "\r\n")
			b.WriteString(f.body(i) + line[len(body):])
		}
	}
	if tail := f.added[len(f.lines)]; len(tail) > 0 {
		if !strings.HasSuffix(b.String(), "\n") {
			b.WriteString(f.ending)
		}
		write(tail)
	}
	return b.String()
}
