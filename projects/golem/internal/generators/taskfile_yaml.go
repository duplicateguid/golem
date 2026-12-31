package generators

import (
	"bytes"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// parseTaskfileYAMLBytes parses taskfile YAML from an in-memory buffer,
// returning the document node and its root mapping node.
func parseTaskfileYAMLBytes(data []byte) (*yaml.Node, *yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, nil, fmt.Errorf("parsing taskfile YAML: %w", err)
	}

	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, nil, fmt.Errorf("taskfile has unexpected YAML structure")
	}

	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, nil, fmt.Errorf("taskfile root is not a mapping")
	}

	return &doc, root, nil
}

// findOrCreateTasksNode locates the "tasks:" mapping in root, creating it if
// absent. The returned node always uses block style.
func findOrCreateTasksNode(root *yaml.Node) *yaml.Node {
	tasksNode := findMappingValue(root, "tasks")
	if tasksNode == nil {
		root.Content = append(root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "tasks"},
			&yaml.Node{Kind: yaml.MappingNode, Tag: yamlMapTag},
		)
		tasksNode = root.Content[len(root.Content)-1]
	}
	// Ensure block style so the encoder writes readable multi-line YAML
	// instead of collapsing everything into flow style ({}).
	tasksNode.Style = 0
	return tasksNode
}

// encodeTaskfileBytes marshals the document node to bytes with 2-space
// indentation, writing nothing.
func encodeTaskfileBytes(doc *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("marshaling updated taskfile: %w", err)
	}
	_ = enc.Close()
	return buf.Bytes(), nil
}

// ---------- YAML node helpers ----------

// findMappingValue finds the value node for a given key in a mapping node.
func findMappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// collectMappingKeys returns a set of all keys in a mapping node.
func collectMappingKeys(mapping *yaml.Node) map[string]bool {
	keys := make(map[string]bool)
	if mapping.Kind != yaml.MappingNode {
		return keys
	}
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		keys[mapping.Content[i].Value] = true
	}
	return keys
}

// removeMappingKey removes a key-value pair from a YAML mapping node.
// Returns true if the key was found and removed.
func removeMappingKey(mapping *yaml.Node, key string) bool {
	if mapping.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content = append(mapping.Content[:i], mapping.Content[i+2:]...)
			return true
		}
	}
	return false
}

// removeResetPermissionsTask removes the resetPermissions task entirely from
// a tasks mapping node. Older taskfiles may still contain this task; removing
// it on merge keeps the generated taskfile clean. Returns true if removed.
func removeResetPermissionsTask(tasksNode *yaml.Node) bool {
	return removeMappingKey(tasksNode, "resetPermissions")
}

// normalizeBlockScalars recursively walks the YAML node tree and ensures
// any scalar whose value contains newlines uses literal block style (|).
// This prevents the encoder from collapsing multiline strings into quoted
// scalars with escaped \n characters during a round-trip.
//
// The yaml.v3 encoder refuses to emit literal blocks when any line has
// trailing whitespace, so we also strip trailing spaces/tabs from each line.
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

// trimTrailingLineWhitespace removes trailing spaces and tabs from every line
// in s while preserving the final trailing newline (if any).
func trimTrailingLineWhitespace(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return strings.Join(lines, "\n")
}

// ensureBlankLineBetweenMappingEntries adds a blank line before every key node
// in a mapping (except the first) by prepending "\n" to HeadComment. This
// causes the yaml.v3 encoder to emit an empty line between entries. Nodes
// whose HeadComment already starts with "\n" are left untouched to avoid
// duplicating blank lines on repeated merges.
func ensureBlankLineBetweenMappingEntries(mapping *yaml.Node) {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return
	}
	// Mapping Content is [key0, val0, key1, val1, …]
	for i := 2; i < len(mapping.Content); i += 2 {
		keyNode := mapping.Content[i]
		if strings.HasPrefix(keyNode.HeadComment, "\n") {
			continue // already has a blank-line prefix
		}
		if keyNode.HeadComment == "" {
			keyNode.HeadComment = "\n"
		} else {
			keyNode.HeadComment = "\n" + keyNode.HeadComment
		}
	}
}

// buildTaskNode parses a YAML string into a yaml.Node suitable for insertion
// as a mapping value.
func buildTaskNode(yamlStr string) (*yaml.Node, error) {
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(yamlStr), &node); err != nil {
		return nil, err
	}
	if node.Kind == yaml.DocumentNode && len(node.Content) > 0 {
		return node.Content[0], nil
	}
	return &node, nil
}
