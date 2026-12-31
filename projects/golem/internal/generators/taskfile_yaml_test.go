package generators

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestBuildTaskNode(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr bool
	}{
		{"valid mapping", "cmds:\n  - echo hello", false},
		{"valid scalar", "hello", false},
		{"invalid yaml", ":\n  :\n    : :", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node, err := buildTaskNode(tt.yaml)
			if (err != nil) != tt.wantErr {
				t.Errorf("wantErr=%v, got err=%v", tt.wantErr, err)
			}
			if !tt.wantErr && node == nil {
				t.Error("expected non-nil node for valid YAML")
			}
		})
	}
}

func TestNormalizeBlockScalars(t *testing.T) {
	// Test with a scalar node containing multiline content
	node := &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!str",
		Value: "line1\nline2  \n",
	}
	normalizeBlockScalars(node)
	// Should set literal style for multiline content
	if node.Style != yaml.LiteralStyle {
		t.Errorf("expected LiteralStyle, got %d", node.Style)
	}
	// Should strip trailing whitespace from lines
	if strings.Contains(node.Value, "line2  ") {
		t.Error("expected trailing whitespace to be stripped from lines")
	}
}

func TestEnsureBlankLineBetweenMappingEntriesEmptyMapping(t *testing.T) {
	node := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{}}
	ensureBlankLineBetweenMappingEntries(node)
}

func TestEnsureBlankLineBetweenMappingEntriesNilNode(t *testing.T) {
	ensureBlankLineBetweenMappingEntries(nil)
}

func TestEnsureBlankLineBetweenMappingEntriesAlreadyPrefixed(t *testing.T) {
	// Node already has \n prefix — should be left untouched
	mapping := &yaml.Node{
		Kind: yaml.MappingNode,
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Value: "key1"},
			{Kind: yaml.ScalarNode, Value: "val1"},
			{Kind: yaml.ScalarNode, Value: "key2", HeadComment: "\nalready prefixed"},
			{Kind: yaml.ScalarNode, Value: "val2"},
		},
	}
	ensureBlankLineBetweenMappingEntries(mapping)
	// The comment should remain unchanged
	if mapping.Content[2].HeadComment != "\nalready prefixed" {
		t.Errorf("expected comment to be unchanged, got %q", mapping.Content[2].HeadComment)
	}
}

func TestEnsureBlankLineBetweenMappingEntriesWithComment(t *testing.T) {
	// Node has a comment but no \n prefix — should get \n prepended
	mapping := &yaml.Node{
		Kind: yaml.MappingNode,
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Value: "key1"},
			{Kind: yaml.ScalarNode, Value: "val1"},
			{Kind: yaml.ScalarNode, Value: "key2", HeadComment: "some comment"},
			{Kind: yaml.ScalarNode, Value: "val2"},
		},
	}
	ensureBlankLineBetweenMappingEntries(mapping)
	want := "\nsome comment"
	if mapping.Content[2].HeadComment != want {
		t.Errorf("expected %q, got %q", want, mapping.Content[2].HeadComment)
	}
}

func TestBuildTaskNodeNonDocument(t *testing.T) {
	// Scalar YAML — won't be DocumentNode
	node, err := buildTaskNode("simple string without newline")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if node == nil {
		t.Error("expected non-nil node")
	}
}

func TestNormalizeBlockScalarsNilNode(t *testing.T) {
	normalizeBlockScalars(nil)
	// Should not panic
}

func TestNormalizeBlockScalarsRecursive(t *testing.T) {
	doc := &yaml.Node{
		Kind: yaml.MappingNode,
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Value: "key"},
			{Kind: yaml.ScalarNode, Value: "line1\nline2  "},
		},
	}
	normalizeBlockScalars(doc)
	// Should set literal style on the multiline scalar
	if doc.Content[1].Style != yaml.LiteralStyle {
		t.Errorf("expected LiteralStyle, got %d", doc.Content[1].Style)
	}
}

func TestFindMappingValueMissing(t *testing.T) {
	yamlStr := "tasks:\n  build:\n    cmds: []\n"
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(yamlStr), &doc); err != nil {
		t.Fatal(err)
	}
	root := doc.Content[0]
	result := findMappingValue(root, "nonexistent")
	if result != nil {
		t.Error("expected nil for missing key")
	}
}

func TestFindMappingValueNonMapping(t *testing.T) {
	node := &yaml.Node{Kind: yaml.ScalarNode, Value: "hello"}
	result := findMappingValue(node, "key")
	if result != nil {
		t.Error("expected nil for non-mapping node")
	}
}

func TestCollectMappingKeysEmpty(t *testing.T) {
	node := &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{}}
	keys := collectMappingKeys(node)
	if len(keys) != 0 {
		t.Errorf("expected 0 keys, got %v", keys)
	}
}

func TestCollectMappingKeysNonMapping(t *testing.T) {
	node := &yaml.Node{Kind: yaml.ScalarNode, Value: "hello"}
	keys := collectMappingKeys(node)
	if len(keys) != 0 {
		t.Errorf("expected 0 keys for non-mapping, got %v", keys)
	}
}

func TestRemoveMappingKey(t *testing.T) {
	tests := []struct {
		name      string
		yamlInput string
		key       string
		wantFound bool
		wantKeys  []string
	}{
		{
			name:      "removes existing key",
			yamlInput: "a: 1\nb: 2\nc: 3",
			key:       "b",
			wantFound: true,
			wantKeys:  []string{"a", "c"},
		},
		{
			name:      "key not present",
			yamlInput: "a: 1\nc: 3",
			key:       "b",
			wantFound: false,
			wantKeys:  []string{"a", "c"},
		},
		{
			name:      "removes first key",
			yamlInput: "a: 1\nb: 2",
			key:       "a",
			wantFound: true,
			wantKeys:  []string{"b"},
		},
		{
			name:      "removes last key",
			yamlInput: "a: 1\nb: 2",
			key:       "b",
			wantFound: true,
			wantKeys:  []string{"a"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var node yaml.Node
			if err := yaml.Unmarshal([]byte(tt.yamlInput), &node); err != nil {
				t.Fatalf("failed to parse yaml: %v", err)
			}
			mapping := node.Content[0]

			got := removeMappingKey(mapping, tt.key)
			if got != tt.wantFound {
				t.Errorf("removeMappingKey() = %v, want %v", got, tt.wantFound)
			}

			keys := collectMappingKeys(mapping)
			if len(keys) != len(tt.wantKeys) {
				t.Fatalf("expected %d keys, got %d", len(tt.wantKeys), len(keys))
			}
			for _, k := range tt.wantKeys {
				if !keys[k] {
					t.Errorf("expected key %q to be present", k)
				}
			}
		})
	}
}

func TestRemoveMappingKeyNonMapping(t *testing.T) {
	node := &yaml.Node{Kind: yaml.ScalarNode, Value: "hello"}
	if removeMappingKey(node, "key") {
		t.Error("expected false for non-mapping node")
	}
}
