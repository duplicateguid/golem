package generators

import "strings"

// This file implements section-marker emission for the taskfile generator. Each
// golem-managed task's body is wrapped in a golem:generated section named for
// the task (default, build-<project>, build-projects, install-charts,
// test-charts, stage-artifacts, stage-artifacts-<container>, clean-project,
// clean-projects), so `eject task <step>`, per-section drift and severity
// classification all key off the task name.
//
// The section body is the task's YAML *value* (its desc/cmds/deps mapping), not
// the `<name>:` key line — this is exactly the seed body `gol eject task`
// feeds back through buildValueNode when it takes ownership of a step.

// taskKeyIndent is the indentation of a top-level task key under `tasks:` in the
// encoded taskfile; task bodies (and the markers wrapping them) sit one level
// deeper.
const taskKeyIndent = "  "

// taskBodyIndent is the indentation of task body lines and of the section
// markers that wrap them.
const taskBodyIndent = "    "

// sectionStamper returns the content-hash stamp for a managed task's begin
// marker, given the task name and the exact body being wrapped, or "" for an
// unstamped marker. A nil stamper stamps nothing.
type sectionStamper func(name, body string) string

// wrapTaskfileSections wraps the body of every managed task in the encoded
// taskfile with golem:generated begin/end markers. managed is the set of task
// names golem owns; version is the marker version stamp; stamp decides each
// begin marker's content hash. Only the region under the top-level `tasks:` key
// is scanned. Given marker-free input the transform is deterministic and is the
// exact inverse of stripSectionMarkerLines, so re-running generate stays
// byte-stable and idempotent.
func wrapTaskfileSections(content []byte, managed map[string]bool, version string, stamp sectionStamper) []byte {
	if len(managed) == 0 {
		return content
	}
	lines := splitKeepNewlines(string(content))
	var b strings.Builder
	inTasks := false
	for i := 0; i < len(lines); {
		line := lines[i]
		if !inTasks {
			b.WriteString(line)
			inTasks = isTasksHeaderLine(line)
			i++
			continue
		}
		name, ok := managedTaskKeyLine(line, managed)
		if !ok {
			b.WriteString(line)
			i++
			continue
		}
		i = writeWrappedTask(&b, lines, i, ManagedSection{Name: name, Version: version}, stamp)
	}
	return []byte(b.String())
}

// writeWrappedTask writes the managed task key at index i, its begin marker, its
// body lines, and its end marker, returning the index of the first line after
// the task body. sec carries the task name and marker version. The markers take
// the key line's terminator, so a CRLF file stays uniformly CRLF.
func writeWrappedTask(b *strings.Builder, lines []string, i int, sec ManagedSection, stamp sectionStamper) int {
	eol := lineEnding(lines[i])
	if eol == "" {
		eol = lineEndingLF
	}
	b.WriteString(lines[i]) // the `  <name>:` key line
	i++
	var body strings.Builder
	for i < len(lines) && isTaskBodyLine(lines[i]) {
		body.WriteString(lines[i])
		i++
	}
	sec.Content = body.String()
	if stamp != nil {
		sec.Hash = stamp(sec.Name, sec.Content)
	}
	b.WriteString(taskBodyIndent)
	b.WriteString(MarkerStyleHash.stampedBeginMarker(sec.Name, sec.Version, sec.Hash))
	b.WriteString(eol)
	b.WriteString(sec.Content)
	b.WriteString(taskBodyIndent)
	b.WriteString(SectionEndMarker(MarkerStyleHash, sec.Name))
	b.WriteString(eol)
	return i
}

// isTasksHeaderLine reports whether line is the top-level `tasks:` key that opens
// the tasks mapping (column 0, no value on the same line).
func isTasksHeaderLine(line string) bool {
	return strings.TrimRight(line, "\r\n") == "tasks:"
}

// managedTaskKeyLine reports whether line is a top-level task key (exactly one
// indent level deep) for a managed task, returning the task name when it is.
func managedTaskKeyLine(line string, managed map[string]bool) (string, bool) {
	s := strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(s, taskKeyIndent) || strings.HasPrefix(s, taskKeyIndent+" ") {
		return "", false
	}
	body := s[len(taskKeyIndent):]
	idx := strings.IndexByte(body, ':')
	if idx <= 0 {
		return "", false
	}
	// A block-style task key carries no inline value; only whitespace or a
	// trailing line comment may follow the colon (e.g. `build-projects: # note`).
	if rest := strings.TrimSpace(body[idx+1:]); rest != "" && !strings.HasPrefix(rest, "#") {
		return "", false
	}
	name := body[:idx]
	if !managed[name] {
		return "", false
	}
	return name, true
}

// isTaskBodyLine reports whether line belongs to a task body, i.e. it is
// indented deeper than a top-level task key. The blank separator between
// entries (two spaces), a sibling key and a sibling comment all sit at the key
// indent and therefore end the body.
func isTaskBodyLine(line string) bool {
	s := strings.TrimRight(line, "\r\n")
	if s == "" {
		return false
	}
	return strings.HasPrefix(s, taskKeyIndent+" ")
}
