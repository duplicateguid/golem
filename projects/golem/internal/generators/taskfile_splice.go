// Package generators — taskfile_splice.go writes what a taskfile merge adds into
// the lines of the existing file. Encoding the whole document again would
// rewrite the user's own lines: aligned values and comments are collapsed, blank
// lines dropped and indented blank lines added.
package generators

import (
	"bytes"
	"maps"
	"reflect"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	taskfileVarsKey  = "vars"
	taskfileTasksKey = "tasks"
	emptyFlowMapping = " {}"
	yamlMapTag       = "!!map"
)

// blankIndentRe matches the indentation of a whitespace-only line.
var blankIndentRe = regexp.MustCompile(`(?m)^[ \t]+$`)

// keepLayout returns what a merge writes over the existing taskfile src: its
// lines with what merged adds spliced in. reencoded, the merged document encoded
// again, is returned instead when a line edit would not say the same, would not
// let the managed tasks be marked as they are there, or when src is laid out as
// golem writes it and the two differ only in how blank lines are indented.
// src and reencoded use LF line endings; version is the one markers carry.
func keepLayout(src string, reencoded []byte, merged *yaml.Node, managed map[string]bool, version string) []byte {
	spliced, ok := spliceTaskfile(src, merged)
	switch {
	case !ok || !sameValues(spliced, reencoded) ||
		!sameSections([]byte(spliced), reencoded, managed, version):
		return reencoded
	case blankIndentRe.MatchString(src) &&
		blankIndentRe.ReplaceAllString(spliced, "") == blankIndentRe.ReplaceAllString(string(reencoded), ""):
		return reencoded
	}
	return []byte(spliced)
}

// sameValues reports whether two taskfiles decode to the same values, the
// trailing space of multiline strings aside.
func sameValues(a string, b []byte) bool {
	decode := func(data []byte) (any, bool) {
		var doc yaml.Node
		var value any
		if yaml.Unmarshal(data, &doc) != nil {
			return nil, false
		}
		normalizeBlockScalars(&doc)
		return value, doc.Decode(&value) == nil
	}
	left, leftOK := decode([]byte(a))
	right, rightOK := decode(b)
	return leftOK && rightOK && reflect.DeepEqual(left, right)
}

// sameSections reports whether the markers written into each of two taskfiles
// would enclose the same managed tasks, saying the same. A task whose key, or
// the `tasks:` key above it, is written in a form markers are not put around is
// missing from one, and a task carrying on after an empty line is cut short.
func sameSections(a, b []byte, managed map[string]bool, version string) bool {
	return maps.EqualFunc(taskBodies(a, managed, version), taskBodies(b, managed, version),
		func(left, right string) bool { return sameValues(left, []byte(right)) })
}

// taskfileSplice is an existing taskfile being edited.
type taskfileSplice struct {
	file *lineFile
	// root is the top-level mapping of the file as it is.
	root *yaml.Node
	// indented is whether the file indents its blank lines.
	indented bool
}

// spliceTaskfile edits src to hold what merged adds and drops, and reports
// false when src is not written in a way that allows it.
func spliceTaskfile(src string, merged *yaml.Node) (string, bool) {
	_, root, err := parseTaskfileYAMLBytes([]byte(src))
	if err != nil || root.Style&yaml.FlowStyle != 0 || len(root.Content) == 0 {
		return "", false
	}
	s := &taskfileSplice{file: newLineFile(src), root: root, indented: blankIndentRe.MatchString(src)}
	s.dropRemovedTasks(findMappingValue(merged, taskfileTasksKey))
	ok := s.add(taskfileVarsKey, findMappingValue(merged, taskfileVarsKey)) &&
		s.add(taskfileTasksKey, findMappingValue(merged, taskfileTasksKey))
	return s.file.render(), ok
}

// dropRemovedTasks removes the lines of every task merged no longer has.
func (s *taskfileSplice) dropRemovedTasks(merged *yaml.Node) {
	for _, task := range entriesOf(entryOf(s.root, taskfileTasksKey).value) {
		if entryOf(merged, task.key.Value).key == nil {
			start, indent := task.key.Line-1, task.key.Column-1
			s.file.remove(s.headStart(start, indent), s.file.blockEnd(start, indent))
		}
	}
}

// headStart returns the first line of the comment written directly above line
// at, whose key is indented by indent columns, or at when there is none.
func (s *taskfileSplice) headStart(at, indent int) int {
	for at > 0 && len(s.file.indent(at-1)) == indent &&
		strings.HasPrefix(strings.TrimSpace(s.file.body(at-1)), "#") {
		at--
	}
	return at
}

// add writes the entries of merged that the mapping under key lacks.
func (s *taskfileSplice) add(key string, merged *yaml.Node) bool {
	current := entryOf(s.root, key)
	added := &yaml.Node{Kind: yaml.MappingNode, Tag: yamlMapTag}
	for _, entry := range entriesOf(merged) {
		if entryOf(current.value, entry.key.Value).key == nil {
			added.Content = append(added.Content, entry.key, entry.value)
		}
	}
	switch {
	case len(added.Content) == 0:
		return true
	case current.key == nil:
		return s.addBlock(key, added)
	case current.value.Kind != yaml.MappingNode:
		return false
	case len(current.value.Content) == 0:
		return s.fillEmpty(current, added)
	case current.value.Style&yaml.FlowStyle != 0:
		return false
	}
	first := current.value.Content[0]
	indent := indentTo(first)
	// Section markers are only written around tasks indented as golem does.
	if key == taskfileTasksKey && indent != taskKeyIndent {
		return false
	}
	lines, ok := s.fragment(added, indent)
	if key == taskfileTasksKey {
		lines = append([]string{s.blankLine(indent)}, lines...)
	}
	s.file.insert(s.file.blockEnd(current.key.Line-1, current.key.Column-1), lines...)
	return ok
}

// addBlock writes a mapping the file has no key for: vars after the first entry,
// where the merge puts them, and tasks at the end.
func (s *taskfileSplice) addBlock(key string, added *yaml.Node) bool {
	at := len(s.file.lines)
	if key == taskfileVarsKey {
		first := s.root.Content[0]
		at = s.file.blockEnd(first.Line-1, first.Column-1)
	}
	lines, ok := s.fragment(&yaml.Node{Kind: yaml.MappingNode, Tag: yamlMapTag, Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Value: key}, added,
	}}, "")
	s.file.insert(at, lines...)
	return ok
}

// fillEmpty writes added under a key whose value is `{}`.
func (s *taskfileSplice) fillEmpty(current yamlEntry, added *yaml.Node) bool {
	at := current.key.Line - 1
	if !strings.Contains(s.file.body(at), emptyFlowMapping) {
		return false
	}
	s.file.replaceIn(at, emptyFlowMapping, "")
	lines, ok := s.fragment(added, taskKeyIndent)
	s.file.insert(at+1, lines...)
	return ok
}

// blankLine is an empty line as the file writes one at the given indentation.
func (s *taskfileSplice) blankLine(indent string) string {
	if s.indented {
		return indent
	}
	return ""
}

// fragment encodes mapping as the lines to insert at the given indentation.
func (s *taskfileSplice) fragment(mapping *yaml.Node, indent string) ([]string, bool) {
	encoded, err := encodeTaskfileBytes(mapping)
	if err != nil {
		return nil, false
	}
	lines := strings.Split(string(bytes.Trim(encoded, lineEndingLF)), lineEndingLF)
	for i, line := range lines {
		if strings.TrimSpace(line) == "" {
			lines[i] = s.blankLine(indent)
			continue
		}
		lines[i] = indent + line
	}
	return lines, true
}
