package globalcfg

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

// yamlIndent is the indent aqua's documentation uses, sequences included.
const yamlIndent = 2

// YAML tags and keys shared by the config and policy documents.
const (
	tagStr  = "!!str"
	tagMap  = "!!map"
	tagSeq  = "!!seq"
	tagNull = "!!null"

	keyRegistries = "registries"
	keyPackages   = "packages"
	keyName       = "name"
	keyType       = "type"
	keyRef        = "ref"
	keyPath       = "path"
	keyVersion    = "version"
	keyRegistry   = "registry"
	keyRepoOwner  = "repo_owner"
	keyRepoName   = "repo_name"
)

// errParseFmt wraps a YAML decode failure.
const errParseFmt = "parse yaml: %w"

// ErrNotMapping is returned for a document whose top level is not a mapping.
var ErrNotMapping = errors.New("top level is not a mapping")

// ErrMultiDocument is returned for input holding more than one YAML document,
// which aqua configs never do and a merge would silently truncate.
var ErrMultiDocument = errors.New("multiple YAML documents are not supported")

// Document is a parsed YAML file that round-trips comments, key order and
// unknown keys.
type Document struct {
	root *yaml.Node
}

// ParseDocument parses data. Empty or comment-only input yields an empty
// mapping; a non-mapping top level is an [ErrNotMapping] error.
func ParseDocument(data []byte) (*Document, error) {
	var n yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&n); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf(errParseFmt, err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, ErrMultiDocument
	} else if !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf(errParseFmt, err)
	}
	if n.Kind == 0 {
		// Only comments or whitespace: keep the comments on a new mapping.
		top := newMappingNode()
		top.HeadComment = strings.TrimSpace(string(data))
		n = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{top}}
	}
	if len(n.Content) == 0 {
		n.Content = []*yaml.Node{newMappingNode()}
	}
	top := n.Content[0]
	if isNull(top) {
		top.Kind, top.Tag, top.Value = yaml.MappingNode, tagMap, ""
	}
	if top.Kind != yaml.MappingNode {
		return nil, ErrNotMapping
	}
	return &Document{root: &n}, nil
}

// newDocument returns an empty mapping document carrying headComment.
func newDocument(headComment string) *Document {
	top := newMappingNode()
	top.HeadComment = headComment
	return &Document{root: &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{top}}}
}

// Bytes renders the document with a two-space indent.
func (d *Document) Bytes() ([]byte, error) {
	hoistBlockSeqComments(d.root)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(yamlIndent)
	if err := errors.Join(enc.Encode(d.root), enc.Close()); err != nil {
		return nil, fmt.Errorf("encode yaml: %w", err)
	}
	return buf.Bytes(), nil
}

// top returns the document's top-level mapping.
func (d *Document) top() *yaml.Node { return d.root.Content[0] }

func newMappingNode() *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: tagMap}
}

func newScalar(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagStr, Value: v}
}

// newMapping builds a mapping from alternating keys and values.
func newMapping(kv ...string) *yaml.Node {
	m := newMappingNode()
	for i := 0; i+1 < len(kv); i += 2 {
		appendPair(m, kv[i], newScalar(kv[i+1]))
	}
	return m
}

func appendPair(m *yaml.Node, key string, v *yaml.Node) {
	m.Content = append(m.Content, newScalar(key), v)
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == tagNull
}

// mapValue returns the value under key in mapping m, or nil.
func mapValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// mapString returns the scalar under key in mapping m, or "".
func mapString(m *yaml.Node, key string) string {
	v := mapValue(m, key)
	if v == nil || v.Kind != yaml.ScalarNode || isNull(v) {
		return ""
	}
	return v.Value
}

// lookupSeq returns the sequence under key, nil when the key is missing or
// null, and an error when it holds anything else.
func lookupSeq(m *yaml.Node, key string) (*yaml.Node, error) {
	v := mapValue(m, key)
	if v == nil || isNull(v) {
		return nil, nil
	}
	if v.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("%q is not a list", key)
	}
	return v, nil
}

// ensureSeq returns the sequence under key, creating it (or converting a null
// value in place, keeping its comments). Call [lookupSeq] first to validate.
func ensureSeq(m *yaml.Node, key string) *yaml.Node {
	v := mapValue(m, key)
	if v == nil {
		v = &yaml.Node{Kind: yaml.SequenceNode, Tag: tagSeq}
		appendPair(m, key, v)
		return v
	}
	if isNull(v) {
		v.Kind, v.Tag, v.Value, v.Style = yaml.SequenceNode, tagSeq, "", 0
	}
	return v
}

// hoistBlockSeqComments moves the line comment of a block sequence onto its
// key. A comment written after a flow sequence (`key: [a] # note`) belongs to
// that sequence; once [appendItem] has switched it to block style yaml.v3 would
// print the comment after the last item, on the next key's line, so it is moved
// to `key: # note` just before rendering.
func hoistBlockSeqComments(n *yaml.Node) {
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, v := n.Content[i], n.Content[i+1]
			if v.Kind == yaml.SequenceNode && v.Style&yaml.FlowStyle == 0 && v.LineComment != "" && key.LineComment == "" {
				key.LineComment, v.LineComment = v.LineComment, ""
			}
		}
	}
	for _, c := range n.Content {
		hoistBlockSeqComments(c)
	}
}

// appendItem appends to a sequence, switching a flow `[]` to block style so the
// new item renders like the rest of the file.
func appendItem(seq, item *yaml.Node) {
	seq.Style &^= yaml.FlowStyle
	seq.Content = append(seq.Content, item)
}

// mappings returns the mapping items of a sequence; nil-safe.
func mappings(seq *yaml.Node) []*yaml.Node {
	if seq == nil {
		return nil
	}
	var out []*yaml.Node
	for _, item := range seq.Content {
		if item.Kind == yaml.MappingNode {
			out = append(out, item)
		}
	}
	return out
}
