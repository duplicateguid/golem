package descriptor

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// Keys of the document that Upsert edits in place.
const (
	keyPlugins          = "plugins"
	keyName             = "name"
	keyPath             = "path"
	keyTagPattern       = "tagPattern"
	keyShortDescription = "shortDescription"

	tagNull = "!!null"

	// writeErrorFormat reports a failed write of the descriptor at a path.
	writeErrorFormat = "writing %s: %w"

	// fileMode is the mode of a written descriptor.
	fileMode = 0o644
)

// Upsert records p in the root descriptor at path, creating the file when it is
// missing. Only the name, path, tag pattern and short description are written:
// a committed descriptor holds no generated field. Other entries, their order
// and comments are kept, and an empty tag pattern or description in p leaves
// the recorded one. changed is false, and the file is not rewritten, when it
// already says all of that.
func Upsert(path string, p Plugin) (changed bool, err error) {
	entry := Plugin{Name: p.Name, Path: p.Path, TagPattern: p.TagPattern, ShortDescription: p.ShortDescription}
	if err := entry.validate(); err != nil {
		return false, err
	}

	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return create(path, entry)
	}
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", path, err)
	}

	repo, err := Parse(data)
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	if existing, ok := repo.Find(entry.Name); ok && recorded(*existing, entry) {
		return false, nil
	}

	updated, err := editDocument(data, entry)
	if err != nil {
		return false, fmt.Errorf("updating %s: %w", path, err)
	}
	return true, writeFile(path, updated)
}

// create writes a new root descriptor holding entry.
func create(path string, entry Plugin) (bool, error) {
	data, err := Marshal(&Repo{Plugins: []Plugin{entry}})
	if err != nil {
		return false, err
	}
	return true, writeFile(path, data)
}

// recorded reports whether existing already says everything entry does.
func recorded(existing, entry Plugin) bool {
	return existing.Path == entry.Path &&
		(entry.TagPattern == "" || existing.TagPattern == entry.TagPattern) &&
		(entry.ShortDescription == "" || existing.ShortDescription == entry.ShortDescription)
}

// editDocument upserts entry into a parsed descriptor's YAML tree, which keeps
// comments, and checks the result still parses.
func editDocument(data []byte, entry Plugin) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", FileName, err)
	}
	plugins, err := pluginsNode(doc.Content[0])
	if err != nil {
		return nil, err
	}
	if err := upsertEntry(plugins, entry); err != nil {
		return nil, err
	}
	out, err := encode(&doc)
	if err != nil {
		return nil, err
	}
	if _, err := Parse(out); err != nil {
		return nil, fmt.Errorf("refusing to write an invalid file: %w", err)
	}
	return out, nil
}

// pluginsNode returns root's plugins sequence in block style, adding it when
// the key is absent or empty.
func pluginsNode(root *yaml.Node) (*yaml.Node, error) {
	node := mappingValue(root, keyPlugins)
	if node == nil {
		node = &yaml.Node{}
		root.Content = append(root.Content, stringNode(keyPlugins), node)
	}
	switch {
	case node.Kind == 0, node.Kind == yaml.ScalarNode && node.Tag == tagNull:
		node.Kind, node.Tag, node.Value = yaml.SequenceNode, "", ""
	case node.Kind != yaml.SequenceNode:
		return nil, fmt.Errorf("%q is not a list, so it cannot be edited", keyPlugins)
	}
	node.Style &^= yaml.FlowStyle
	return node, nil
}

// upsertEntry updates the entry of entry.Name in plugins, or appends it.
func upsertEntry(plugins *yaml.Node, entry Plugin) error {
	for _, item := range plugins.Content {
		name := mappingValue(item, keyName)
		if name == nil || name.Value != entry.Name {
			continue
		}
		setString(item, keyPath, entry.Path)
		setString(item, keyTagPattern, entry.TagPattern)
		setString(item, keyShortDescription, entry.ShortDescription)
		return nil
	}
	var node yaml.Node
	if err := node.Encode(entry); err != nil {
		return fmt.Errorf("encoding plugin %q: %w", entry.Name, err)
	}
	plugins.Content = append(plugins.Content, &node)
	return nil
}

// setString sets key in mapping, keeping the value's comments. An empty value
// leaves the mapping as it is.
func setString(mapping *yaml.Node, key, value string) {
	if value == "" {
		return
	}
	node := mappingValue(mapping, key)
	if node == nil {
		node = &yaml.Node{}
		mapping.Content = append(mapping.Content, stringNode(key), node)
	}
	node.SetString(value)
}

// mappingValue returns the value node of key, or nil when mapping is not a
// mapping or does not have it.
func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

func stringNode(value string) *yaml.Node {
	node := &yaml.Node{}
	node.SetString(value)
	return node
}

// writeFile replaces path by renaming a temporary file over it, so a reader
// never sees a partial descriptor.
func writeFile(path string, data []byte) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+FileName+".*")
	if err != nil {
		return fmt.Errorf(writeErrorFormat, path, err)
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Chmod(fileMode), tmp.Close()); err != nil {
		return fmt.Errorf(writeErrorFormat, path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf(writeErrorFormat, path, err)
	}
	return nil
}
