package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	tagStr   = "!!str"
	tagMap   = "!!map"
	tagSeq   = "!!seq"
	tagNull  = "!!null"
	tagMerge = "!!merge"

	// defaultIndent is used when the file has no nested block mapping to copy
	// the indentation from; maxIndent is the most the encoder supports.
	defaultIndent = 2
	maxIndent     = 9

	errParseFmt  = "parse yaml: %w"
	errReloadFmt = "the edited file would not load: %w"
)

var (
	errNotMapping    = errors.New("top level is not a mapping")
	errMultiDocument = errors.New("multiple YAML documents are not supported")
)

// parseDocument parses data into a node tree that round-trips comments, key
// order and unknown keys. Empty or comment-only input yields an empty mapping.
func parseDocument(data []byte) (*yaml.Node, error) {
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf(errParseFmt, err)
	}
	if err := requireEndOfStream(dec); err != nil {
		return nil, err
	}
	if doc.Kind == 0 {
		top := newMappingNode()
		top.HeadComment = strings.TrimSpace(string(data))
		return &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{top}}, nil
	}
	top := doc.Content[0]
	if isNull(top) {
		top.Kind, top.Tag, top.Value = yaml.MappingNode, tagMap, ""
	}
	if top.Kind != yaml.MappingNode {
		return nil, errNotMapping
	}
	return &doc, nil
}

func requireEndOfStream(dec *yaml.Decoder) error {
	var extra yaml.Node
	err := dec.Decode(&extra)
	switch {
	case err == nil:
		return errMultiDocument
	case errors.Is(err, io.EOF):
		return nil
	default:
		return fmt.Errorf(errParseFmt, err)
	}
}

// decodeDocument resolves the node tree (aliases and merge keys included) into
// plain values. It rejects what yaml cannot load, such as duplicate keys.
func decodeDocument(doc *yaml.Node) (map[string]any, error) {
	data := map[string]any{}
	if err := doc.Decode(&data); err != nil {
		return nil, fmt.Errorf(errParseFmt, err)
	}
	return data, nil
}

// encodeDocument renders doc in the indentation it was written with, and
// refuses output that could not be read back (for example an alias whose
// anchor was deleted).
func encodeDocument(doc *yaml.Node) ([]byte, error) {
	normalize(doc)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(detectIndent(doc.Content[0]))
	if err := errors.Join(enc.Encode(doc), enc.Close()); err != nil {
		return nil, fmt.Errorf("encode yaml: %w", err)
	}
	check, err := parseDocument(buf.Bytes())
	if err != nil {
		return nil, fmt.Errorf(errReloadFmt, err)
	}
	if _, err := decodeDocument(check); err != nil {
		return nil, fmt.Errorf(errReloadFmt, err)
	}
	return buf.Bytes(), nil
}

// normalize works around two yaml.v3 round-trip quirks: it writes an explicit
// !!merge tag before merge keys, and moves the line comment of a key that has a
// block sequence to a place where it does not break the output.
func normalize(n *yaml.Node) {
	if n.Tag == tagMerge {
		n.Tag = ""
	}
	if n.Kind == yaml.MappingNode {
		hoistSequenceComments(n)
	}
	for _, c := range n.Content {
		normalize(c)
	}
}

func hoistSequenceComments(m *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		key, v := m.Content[i], m.Content[i+1]
		if v.Kind == yaml.SequenceNode && v.Style&yaml.FlowStyle == 0 && v.LineComment != "" && key.LineComment == "" {
			key.LineComment, v.LineComment = v.LineComment, ""
		}
	}
}

// detectIndent reads the indentation of the first nested block mapping.
func detectIndent(top *yaml.Node) int {
	for i := 0; i+1 < len(top.Content); i += 2 {
		key, v := top.Content[i], top.Content[i+1]
		if v.Kind != yaml.MappingNode || v.Style&yaml.FlowStyle != 0 || len(v.Content) == 0 {
			continue
		}
		if n := v.Content[0].Column - key.Column; n >= defaultIndent && n <= maxIndent {
			return n
		}
	}
	return defaultIndent
}

func isNull(n *yaml.Node) bool { return n.Kind == yaml.ScalarNode && n.Tag == tagNull }

func newMappingNode() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Tag: tagMap} }

func newScalar(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: tagStr, Value: v}
}

// pairIndex returns the index of key's node in mapping m, matching without
// regard to case (as Golem core does), or -1. An exact match wins.
func pairIndex(m *yaml.Node, key string) int {
	found := -1
	for i := 0; i+1 < len(m.Content); i += 2 {
		switch k := m.Content[i].Value; {
		case k == key:
			return i
		case found < 0 && strings.EqualFold(k, key):
			found = i
		}
	}
	return found
}

func appendPair(m *yaml.Node, key string, value *yaml.Node) {
	m.Content = append(m.Content, newScalar(key), value)
}

// removePair deletes the pair at index i. A foot comment on the removed key
// usually introduces what follows rather than describing the entry, so it
// moves to a neighbour instead of being lost.
func removePair(m *yaml.Node, i int) {
	foot := m.Content[i].FootComment
	m.Content = append(m.Content[:i], m.Content[i+2:]...)
	switch {
	case foot == "":
	case i > 0:
		m.Content[i-2].FootComment = joinComments(m.Content[i-2].FootComment, foot)
	case len(m.Content) > 0:
		m.Content[0].HeadComment = joinComments(foot, m.Content[0].HeadComment)
	default:
		m.FootComment = joinComments(m.FootComment, foot)
	}
}

func joinComments(first, second string) string {
	return strings.Trim(first+"\n"+second, "\n")
}

// setString makes n a string scalar, keeping its comments.
func setString(n *yaml.Node, value string) {
	n.Kind, n.Tag, n.Value, n.Content, n.Alias = yaml.ScalarNode, tagStr, value, nil, nil
	n.Style = 0
	if value == "" {
		n.Style = yaml.DoubleQuotedStyle
	}
}
