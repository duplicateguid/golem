package eject

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// ejectedBanner returns the head comment applied to a task seeded into the
// user-owned override taskfile.
//
// It deliberately does NOT say "Managed by golem". That phrase means
// "your edits will be overwritten" everywhere else in this codebase, and the
// override file is the one file golem never rewrites — it exists precisely so
// the user can own the task. A banner asserting golem ownership at the head of
// a user-owned file is the prose form of the false ownership signal that must not appear
// in markers.
//
// The re-seed command is interpolated with the task name rather than being a
// constant, so the comment names a command the reader can run verbatim. The
// previous text named `--eject --force`, a flag pair since removed, that never
// existed on any command that re-seeds a task.
func ejectedBanner(task string) string {
	return fmt.Sprintf(
		"Ejected from golem — you own this task. Re-seed the default with `gol eject task %s --force`.",
		task,
	)
}

// taskfileCandidates are the filenames go-task recognises for the root taskfile,
// in preference order.
var taskfileCandidates = []string{"taskfile.yml", "Taskfile.yml", "taskfile.yaml", "Taskfile.yaml"}

// taskfileDoc wraps a parsed taskfile document with its root mapping node and
// the source path it was read from (empty for in-memory skeletons).
type taskfileDoc struct {
	doc  *yaml.Node
	root *yaml.Node
	path string
}

// rootTaskfilePath returns the path to the existing root taskfile in repoRoot,
// or the default "taskfile.yml" path when none exists yet.
func rootTaskfilePath(repoRoot string) string {
	for _, name := range taskfileCandidates {
		p := filepath.Join(repoRoot, name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return filepath.Join(repoRoot, "taskfile.yml")
}

// parseTaskfileBytes parses YAML bytes into a taskfileDoc.
func parseTaskfileBytes(data []byte, path string) (*taskfileDoc, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", filepath.Base(path), err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, fmt.Errorf("%s has unexpected YAML structure", filepath.Base(path))
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s root is not a mapping", filepath.Base(path))
	}
	return &taskfileDoc{doc: &doc, root: root, path: path}, nil
}

// loadTaskfile reads and parses the taskfile at path.
func loadTaskfile(path string) (*taskfileDoc, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", filepath.Base(path), err)
	}
	return parseTaskfileBytes(data, path)
}

// loadOrSkeletonRoot returns the parsed root taskfile, creating an in-memory
// skeleton (version "3", empty tasks) when none exists on disk. The returned
// bool reports whether a skeleton was synthesized (i.e. the file was absent).
func loadOrSkeletonRoot(repoRoot string) (*taskfileDoc, bool, error) {
	path := rootTaskfilePath(repoRoot)
	if _, err := os.Stat(path); err == nil {
		td, err := loadTaskfile(path)
		return td, false, err
	}
	td, err := skeletonTaskfile(path)
	return td, true, err
}

// skeletonTaskfile builds a minimal in-memory taskfile document bound to path.
func skeletonTaskfile(path string) (*taskfileDoc, error) {
	return parseTaskfileBytes([]byte("version: \"3\"\n\ntasks: {}\n"), path)
}

// tasksNode locates the "tasks:" mapping, creating it (block style) if absent.
func (t *taskfileDoc) tasksNode() *yaml.Node {
	node := findMappingValue(t.root, "tasks")
	if node == nil {
		t.root.Content = append(t.root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "tasks"},
			&yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"},
		)
		node = t.root.Content[len(t.root.Content)-1]
	}
	// Force block style so the encoder never collapses tasks into flow ({}).
	node.Style = 0
	if node.Tag == "" {
		node.Tag = "!!map"
	}
	return node
}

// encode marshals the document to bytes with 2-space indentation, matching the
// generator's house style, after normalising multiline scalars to block style
// and adding blank lines between top-level task entries for readability.
func (t *taskfileDoc) encode() ([]byte, error) {
	if tasks := findMappingValue(t.root, "tasks"); tasks != nil {
		ensureBlankLineBetweenEntries(tasks)
	}
	normalizeBlockScalars(t.doc)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(t.doc); err != nil {
		return nil, fmt.Errorf("marshaling %s: %w", filepath.Base(t.path), err)
	}
	_ = enc.Close()
	return buf.Bytes(), nil
}

// ---------- mapping-node helpers ----------

// findMappingValue returns the value node for key in a mapping, or nil.
func findMappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// mappingEntry returns both nodes of a mapping entry — the key node and its
// value node — or (nil, nil) when key is absent. Callers that need to act on the
// comments attached to an entry need the key node too, which findMappingValue
// deliberately does not expose.
func mappingEntry(mapping *yaml.Node, key string) (keyNode, valNode *yaml.Node) {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i], mapping.Content[i+1]
		}
	}
	return nil, nil
}

// mappingHasKey reports whether a mapping contains key.
func mappingHasKey(mapping *yaml.Node, key string) bool {
	return findMappingValue(mapping, key) != nil
}

// insertMappingEntry inserts key/val into mapping immediately before beforeKey.
// When beforeKey is absent the entry is appended.
func insertMappingEntry(mapping *yaml.Node, key string, val *yaml.Node, beforeKey string) {
	keyNode := &yaml.Node{Kind: yaml.ScalarNode, Value: key}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == beforeKey {
			tail := append([]*yaml.Node{keyNode, val}, mapping.Content[i:]...)
			mapping.Content = append(mapping.Content[:i], tail...)
			return
		}
	}
	mapping.Content = append(mapping.Content, keyNode, val)
}

// moveMappingEntry relocates the key+value node pair for key from src to dst,
// preserving all attached comments and task-local vars (the nodes are moved,
// not copied). Returns true when the key was found and moved.
func moveMappingEntry(src, dst *yaml.Node, key string) bool {
	if src == nil || dst == nil {
		return false
	}
	for i := 0; i+1 < len(src.Content); i += 2 {
		if src.Content[i].Value == key {
			keyNode := src.Content[i]
			valNode := src.Content[i+1]
			src.Content = append(src.Content[:i], src.Content[i+2:]...)
			dst.Content = append(dst.Content, keyNode, valNode)
			return true
		}
	}
	return false
}

// setMappingEntry inserts or replaces the value for key in mapping, attaching
// headComment to the key node. Existing comments on a replaced entry are
// discarded (the fresh seed owns its banner).
func setMappingEntry(mapping *yaml.Node, key string, val *yaml.Node, headComment string) {
	keyNode := &yaml.Node{Kind: yaml.ScalarNode, Value: key, HeadComment: headComment}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content[i] = keyNode
			mapping.Content[i+1] = val
			return
		}
	}
	mapping.Content = append(mapping.Content, keyNode, val)
}

// buildValueNode parses a task-body YAML string into its value node.
func buildValueNode(yamlStr string) (*yaml.Node, error) {
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(yamlStr), &node); err != nil {
		return nil, fmt.Errorf("parsing seed YAML: %w", err)
	}
	if node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		return node.Content[0], nil
	}
	return &node, nil
}

// ---------- managed include wiring ----------

// ensureManagedInclude ensures root has an includes entry for the managed
// sibling, added as `includeKey: { taskfile: siblingFile, flatten: true }`.
// Pre-existing include entries are never modified or reformatted. Returns true
// when a new entry was added.
func ensureManagedInclude(root *yaml.Node, includeKey, siblingFile string) bool {
	includes := findMappingValue(root, "includes")
	if includes == nil {
		includes = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		// Place includes before tasks for readability; append if no tasks key.
		insertMappingEntry(root, "includes", includes, "tasks")
	}
	if mappingHasKey(includes, includeKey) {
		return false
	}
	val := &yaml.Node{
		Kind:  yaml.MappingNode,
		Tag:   "!!map",
		Style: yaml.FlowStyle,
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Value: "taskfile"},
			{Kind: yaml.ScalarNode, Value: siblingFile},
			{Kind: yaml.ScalarNode, Value: "flatten"},
			{Kind: yaml.ScalarNode, Value: "true", Tag: "!!bool"},
		},
	}
	includes.Content = append(includes.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Value: includeKey}, val)
	return true
}

// ---------- block-scalar normalisation (mirrors the generator) ----------

// normalizeBlockScalars rewrites any multiline scalar to literal block style so
// the encoder emits readable `|` blocks instead of escaped quoted strings. The
// yaml.v3 encoder refuses literal blocks when a line has trailing whitespace, so
// trailing spaces/tabs are stripped first.
func normalizeBlockScalars(node *yaml.Node) {
	if node == nil {
		return
	}
	switch node.Kind {
	case yaml.ScalarNode:
		if strings.Contains(node.Value, "\n") {
			node.Value = trimTrailingLineWhitespace(node.Value)
			node.Style = yaml.LiteralStyle
		}
	case yaml.DocumentNode, yaml.MappingNode, yaml.SequenceNode:
		for _, child := range node.Content {
			normalizeBlockScalars(child)
		}
	case yaml.AliasNode:
		// Aliases reference another node; nothing to normalise.
	}
}

// trimTrailingLineWhitespace strips trailing spaces/tabs from each line.
func trimTrailingLineWhitespace(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return strings.Join(lines, "\n")
}

// ensureBlankLineBetweenEntries inserts a blank line before every mapping entry
// after the first (via a leading newline on its head comment), matching the
// generator's readable house style. Entries that already start with a blank
// line are left untouched.
func ensureBlankLineBetweenEntries(mapping *yaml.Node) {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return
	}
	for i := 2; i < len(mapping.Content); i += 2 {
		keyNode := mapping.Content[i]
		if strings.HasPrefix(keyNode.HeadComment, "\n") {
			continue
		}
		if keyNode.HeadComment == "" {
			keyNode.HeadComment = "\n"
		} else {
			keyNode.HeadComment = "\n" + keyNode.HeadComment
		}
	}
}
