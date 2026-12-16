package eject

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// scalar builds a scalar YAML node with the given value.
func scalar(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Value: v}
}

// mapping builds a mapping node from alternating key/value pairs.
func mapping(pairs ...*yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: pairs}
}

func TestFindMappingValue(t *testing.T) {
	m := mapping(scalar("a"), scalar("1"), scalar("b"), scalar("2"))
	tests := []struct {
		name    string
		node    *yaml.Node
		key     string
		wantNil bool
		wantVal string
	}{
		{name: "nil mapping", node: nil, key: "a", wantNil: true},
		{name: "non-mapping node", node: scalar("x"), key: "a", wantNil: true},
		{name: "present key", node: m, key: "b", wantVal: "2"},
		{name: "absent key", node: m, key: "z", wantNil: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := findMappingValue(tt.node, tt.key)
			if tt.wantNil {
				if got != nil {
					t.Fatalf("findMappingValue = %v, want nil", got)
				}
				return
			}
			if got == nil || got.Value != tt.wantVal {
				t.Fatalf("findMappingValue = %v, want value %q", got, tt.wantVal)
			}
		})
	}
}

// keysOf returns the ordered key names of a mapping node. It is an assertion
// helper only: production code never needs a mapping's key list, so it lives
// here rather than in taskfile.go.
func keysOf(m *yaml.Node) []string {
	keys := make([]string, 0, len(m.Content)/2)
	for i := 0; i+1 < len(m.Content); i += 2 {
		keys = append(keys, m.Content[i].Value)
	}
	return keys
}

func TestInsertMappingEntry(t *testing.T) {
	t.Run("insert before existing key", func(t *testing.T) {
		m := mapping(scalar("a"), scalar("1"), scalar("c"), scalar("3"))
		insertMappingEntry(m, "b", scalar("2"), "c")
		if got := keysOf(m); strings.Join(got, ",") != "a,b,c" {
			t.Fatalf("keys = %v, want a,b,c", got)
		}
		if v := findMappingValue(m, "b"); v == nil || v.Value != "2" {
			t.Errorf("value for b = %+v, want scalar 2", v)
		}
	})
	t.Run("append when beforeKey absent", func(t *testing.T) {
		m := mapping(scalar("a"), scalar("1"))
		insertMappingEntry(m, "z", scalar("9"), "missing")
		if got := keysOf(m); strings.Join(got, ",") != "a,z" {
			t.Fatalf("keys = %v, want a,z", got)
		}
	})
	t.Run("repeated appends onto an empty mapping keep order", func(t *testing.T) {
		m := mapping()
		insertMappingEntry(m, "a", scalar("1"), "missing")
		insertMappingEntry(m, "b", scalar("2"), "missing")
		if got := keysOf(m); strings.Join(got, ",") != "a,b" {
			t.Fatalf("keys = %v, want a,b", got)
		}
		insertMappingEntry(m, "z", scalar("0"), "b")
		if got := keysOf(m); strings.Join(got, ",") != "a,z,b" {
			t.Fatalf("keys after before-insert = %v, want a,z,b", got)
		}
	})
}

func TestMoveMappingEntry(t *testing.T) {
	tests := []struct {
		name     string
		buildSrc func() *yaml.Node
		buildDst func() *yaml.Node
		key      string
		wantOK   bool
	}{
		{name: "nil src", buildSrc: func() *yaml.Node { return nil }, buildDst: func() *yaml.Node { return mapping() }, key: "build"},
		{name: "nil dst", buildSrc: func() *yaml.Node { return mapping(scalar("build"), scalar("body")) }, buildDst: func() *yaml.Node { return nil }, key: "build"},
		{name: "key absent", buildSrc: func() *yaml.Node { return mapping(scalar("build"), scalar("body")) }, buildDst: func() *yaml.Node { return mapping() }, key: "absent"},
		{name: "key present moves", buildSrc: func() *yaml.Node { return mapping(scalar("build"), scalar("body")) }, buildDst: func() *yaml.Node { return mapping() }, key: "build", wantOK: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src, dst := tt.buildSrc(), tt.buildDst()
			if got := moveMappingEntry(src, dst, tt.key); got != tt.wantOK {
				t.Fatalf("moveMappingEntry = %v, want %v", got, tt.wantOK)
			}
			if !tt.wantOK {
				return
			}
			if mappingHasKey(src, tt.key) {
				t.Errorf("key %q still in src after move", tt.key)
			}
			// The value must survive the move intact, not merely the key.
			if v := findMappingValue(dst, tt.key); v == nil || v.Value != "body" {
				t.Errorf("dst value = %+v, want scalar body", v)
			}
		})
	}
}

func TestSetMappingEntry(t *testing.T) {
	t.Run("append new key with head comment", func(t *testing.T) {
		m := mapping(scalar("a"), scalar("1"))
		setMappingEntry(m, "b", scalar("2"), "banner")
		if got := keysOf(m); strings.Join(got, ",") != "a,b" {
			t.Fatalf("keys = %v, want a,b", got)
		}
	})
	t.Run("replace existing key value and reset its head comment", func(t *testing.T) {
		m := mapping(&yaml.Node{Kind: yaml.ScalarNode, Value: "a", HeadComment: "old"}, scalar("old-body"))
		setMappingEntry(m, "a", scalar("new-body"), "fresh banner")
		v := findMappingValue(m, "a")
		if v == nil || v.Value != "new-body" {
			t.Fatalf("value = %v, want new-body", v)
		}
		if got := keysOf(m); strings.Join(got, ",") != "a" {
			t.Fatalf("keys = %v, want a (no duplicate)", got)
		}
		if m.Content[0].HeadComment != "fresh banner" {
			t.Errorf("head comment = %q, want 'fresh banner'", m.Content[0].HeadComment)
		}
	})
}

func TestBuildValueNode(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{name: "valid task body", in: "desc: build\ncmds: []"},
		{name: "empty input yields non-document node", in: ""},
		{name: "malformed yaml errors", in: "][", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node, err := buildValueNode(tt.in)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error, got nil")
				}
				if !strings.Contains(err.Error(), "parsing seed YAML") {
					t.Errorf("error = %q, want it to mention parsing seed YAML", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if node == nil {
				t.Fatal("expected a non-nil node")
			}
			if tt.in == "" && node.Kind == yaml.MappingNode {
				t.Errorf("empty input should return the raw non-document node, got kind %v", node.Kind)
			}
		})
	}
}

func TestParseTaskfileBytes_Errors(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantSub string
	}{
		{name: "malformed yaml", in: "version: \"3\"\n  bad: : :\n", wantSub: "parsing taskfile.yml"},
		{name: "empty document", in: "", wantSub: "unexpected YAML structure"},
		{name: "root is a scalar not a mapping", in: "just-a-scalar\n", wantSub: "root is not a mapping"},
		{name: "root is a sequence not a mapping", in: "- a\n- b\n", wantSub: "root is not a mapping"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			td, err := parseTaskfileBytes([]byte(tt.in), "taskfile.yml")
			if err == nil {
				t.Fatalf("expected an error, got doc %+v", td)
			}
			if td != nil {
				t.Errorf("expected a nil doc alongside the error, got %+v", td)
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("error = %q, want it to contain %q", err, tt.wantSub)
			}
		})
	}
}

func TestLoadTaskfile_ReadErrors(t *testing.T) {
	tests := []struct {
		name  string
		build func(t *testing.T) string
	}{
		{
			name:  "missing file",
			build: func(t *testing.T) string { return filepath.Join(t.TempDir(), "does-not-exist.yml") },
		},
		{
			// A path component is a regular file, so the read fails with
			// ENOTDIR rather than a plain not-exist.
			name: "path nested under a regular file",
			build: func(t *testing.T) string {
				dir := t.TempDir()
				writeFile(t, dir, "blocker", "x")
				return filepath.Join(dir, "blocker", "taskfile.yml")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			td, err := loadTaskfile(tt.build(t))
			if err == nil {
				t.Fatalf("expected a read error, got doc %+v", td)
			}
			if td != nil {
				t.Errorf("expected a nil doc alongside the error, got %+v", td)
			}
			if !strings.Contains(err.Error(), "reading") {
				t.Errorf("error = %q, want it to mention reading", err)
			}
		})
	}
}

// TestTasksNode covers both uncovered branches of tasksNode: appending a fresh
// block-style tasks mapping when the key is absent, and normalising an existing
// tasks node whose Tag is empty (returning that same node, not a new one).
func TestTasksNode(t *testing.T) {
	t.Run("appends a block mapping when absent", func(t *testing.T) {
		td, err := parseTaskfileBytes([]byte("version: \"3\"\n"), "taskfile.yml")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if mappingHasKey(td.root, "tasks") {
			t.Fatal("precondition: tasks key should be absent")
		}
		node := td.tasksNode()
		if node == nil {
			t.Fatal("tasksNode returned nil")
		}
		if node.Kind != yaml.MappingNode {
			t.Errorf("tasks node kind = %v, want MappingNode", node.Kind)
		}
		if node.Tag != "!!map" {
			t.Errorf("tasks node tag = %q, want !!map", node.Tag)
		}
		if node.Style != 0 {
			t.Errorf("tasks node style = %v, want block (0)", node.Style)
		}
		if !mappingHasKey(td.root, "tasks") {
			t.Error("tasks key not appended to root")
		}
	})

	t.Run("normalises an empty tag on an existing node", func(t *testing.T) {
		tasks := &yaml.Node{Kind: yaml.MappingNode, Tag: "", Style: yaml.FlowStyle}
		root := mapping(scalar("tasks"), tasks)
		td := &taskfileDoc{root: root}
		got := td.tasksNode()
		if got != tasks {
			t.Fatal("tasksNode should return the existing tasks value node, not a new one")
		}
		if got.Tag != "!!map" {
			t.Errorf("tag = %q, want !!map after normalisation", got.Tag)
		}
		if got.Style != 0 {
			t.Errorf("style = %v, want block (0)", got.Style)
		}
	})
}

func TestEncode_MarshalError(t *testing.T) {
	// A node with an unknown Kind makes the yaml encoder fail, exercising the
	// encode() error path without any production change.
	bad := &yaml.Node{Kind: yaml.Kind(99)}
	doc := &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{bad}}
	td := &taskfileDoc{doc: doc, root: bad, path: "taskfile.yml"}
	if _, err := td.encode(); err == nil {
		t.Fatal("expected an encode error for an unknown-kind node")
	} else if !strings.Contains(err.Error(), "marshaling") {
		t.Errorf("error = %q, want it to mention marshaling", err)
	}
}

// TestNormalizeBlockScalars covers the nil recursion base case, the synthetic
// sequence walk, the alias-node branch reached through a real parse, and the
// multiline-to-literal rewrite with trailing whitespace trimmed.
func TestNormalizeBlockScalars(t *testing.T) {
	t.Run("nil node is a no-op", func(t *testing.T) {
		normalizeBlockScalars(nil)
	})

	t.Run("multiline scalar in a sequence becomes literal", func(t *testing.T) {
		s := &yaml.Node{Kind: yaml.ScalarNode, Value: "line1  \nline2\t"}
		seq := &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{s}}
		normalizeBlockScalars(seq)
		if s.Style != yaml.LiteralStyle {
			t.Errorf("style = %v, want LiteralStyle", s.Style)
		}
		if strings.Contains(s.Value, "  \n") || strings.HasSuffix(s.Value, "\t") {
			t.Errorf("trailing whitespace not trimmed: %q", s.Value)
		}
	})

	t.Run("alias nodes survive a real document walk", func(t *testing.T) {
		td, err := parseTaskfileBytes([]byte("anchor: &x hi\nalias: *x\nmulti: \"a\\nb  \"\n"), "taskfile.yml")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		normalizeBlockScalars(td.doc)

		multi := findMappingValue(td.root, "multi")
		if multi == nil {
			t.Fatal("multi key missing")
		}
		if multi.Style != yaml.LiteralStyle {
			t.Errorf("multiline scalar style = %v, want LiteralStyle", multi.Style)
		}
		if strings.Contains(multi.Value, "  \n") || strings.HasSuffix(multi.Value, "  ") {
			t.Errorf("trailing whitespace not trimmed: %q", multi.Value)
		}
		alias := findMappingValue(td.root, "alias")
		if alias == nil {
			t.Fatal("alias key missing")
		}
		if alias.Kind != yaml.AliasNode {
			t.Errorf("alias node kind = %v, want AliasNode", alias.Kind)
		}
	})
}

// TestEnsureBlankLineBetweenEntries covers the nil/non-mapping guards, the
// already-blank skip, the empty-head-comment arm and the prepend-to-existing
// arm, and asserts the encoded YAML actually carries the blank lines.
func TestEnsureBlankLineBetweenEntries(t *testing.T) {
	t.Run("nil and non-mapping are no-ops", func(t *testing.T) {
		ensureBlankLineBetweenEntries(nil)
		ensureBlankLineBetweenEntries(scalar("x"))
	})

	t.Run("branches across entries and emits blank lines", func(t *testing.T) {
		// Entry 0 is never touched. Entry 1 already leads with a blank line and
		// is skipped. Entry 2 has a non-blank head comment (prefixed with "\n").
		// Entry 3 has an empty head comment (set to "\n").
		m := mapping(
			scalar("first"), scalar("1"),
			&yaml.Node{Kind: yaml.ScalarNode, Value: "second", HeadComment: "\nalready blank"}, scalar("2"),
			&yaml.Node{Kind: yaml.ScalarNode, Value: "third", HeadComment: "keep me"}, scalar("3"),
			scalar("fourth"), scalar("4"),
		)
		ensureBlankLineBetweenEntries(m)

		if m.Content[2].HeadComment != "\nalready blank" {
			t.Errorf("already-blank entry mutated: %q", m.Content[2].HeadComment)
		}
		if m.Content[4].HeadComment != "\nkeep me" {
			t.Errorf("existing comment not prefixed with newline: %q", m.Content[4].HeadComment)
		}
		if m.Content[6].HeadComment != "\n" {
			t.Errorf("empty head comment = %q, want a newline", m.Content[6].HeadComment)
		}

		// End to end: the head comments must survive encoding as real blank
		// lines, which the node-level assertions above cannot prove.
		td := &taskfileDoc{
			doc:  &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{m}},
			root: m,
		}
		out, err := td.encode()
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		if !strings.Contains(string(out), "first: 1\n\n") {
			t.Errorf("encoded YAML missing blank line after 'first':\n%s", out)
		}
		if !strings.Contains(string(out), "\n\n# keep me\nthird:") {
			t.Errorf("encoded YAML missing blank line before 'third':\n%s", out)
		}
	})
}

// TestRootTaskfilePath_PrefersExistingCandidate ensures rootTaskfilePath returns
// an existing non-default candidate rather than the default filename.
func TestRootTaskfilePath_PrefersExistingCandidate(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Taskfile.yaml"), []byte("version: \"3\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := rootTaskfilePath(dir)
	if filepath.Base(got) != "Taskfile.yaml" {
		t.Errorf("rootTaskfilePath = %q, want it to select Taskfile.yaml", got)
	}
}
