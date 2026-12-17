package index

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"gopkg.in/yaml.v3"
)

// The user layer is a file the user may edit by hand, so a change rewrites
// its YAML nodes and keeps the comments (plugin spec §4.1).

const (
	userFileHeader = "# golem plugin index\n"
	reposKey       = "repos"
	repoField      = "repo"
	mapTag         = "!!map"
	seqTag         = "!!seq"
	strTag         = "!!str"
	yamlIndent     = 2
)

// ValidateRepoName reports why repo is not a repo's "owner/name".
func ValidateRepoName(repo string) error { return validateRepoName(repo) }

// AddUserRepo appends repo to the user layer under configDir, creating the
// file when there is none. added is false when the file already lists it. A
// file that cannot be parsed is an error and is left as it is.
func AddUserRepo(configDir, repo string) (added bool, err error) {
	if err := validateRepoName(repo); err != nil {
		return false, err
	}
	return editUserFile(configDir, func(repos *yaml.Node) bool {
		if slices.ContainsFunc(repos.Content, func(n *yaml.Node) bool { return entryIs(n, repo) }) {
			return false
		}
		repos.Style = 0 // an empty "repos: []" would otherwise stay on one line
		repos.Content = append(repos.Content, &yaml.Node{Kind: yaml.MappingNode, Tag: mapTag, Content: []*yaml.Node{
			scalar(repoField), scalar(repo),
		}})
		return true
	})
}

// RemoveUserRepo removes repo from the user layer under configDir. removed is
// false when the file does not list it.
func RemoveUserRepo(configDir, repo string) (removed bool, err error) {
	if err := validateRepoName(repo); err != nil {
		return false, err
	}
	return editUserFile(configDir, func(repos *yaml.Node) bool {
		before := len(repos.Content)
		repos.Content = slices.DeleteFunc(repos.Content, func(n *yaml.Node) bool { return entryIs(n, repo) })
		return len(repos.Content) != before
	})
}

// editUserFile applies edit to the file's repos list under the cache lock,
// and writes the file when edit reports a change.
func editUserFile(configDir string, edit func(repos *yaml.Node) bool) (bool, error) {
	unlock, err := OpenCache(configDir).lock()
	if err != nil {
		return false, err
	}
	defer unlock()

	path, data, err := readUserFile(configDir)
	if err != nil {
		return false, err
	}
	doc, repos, err := userDocument(data)
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	if !edit(repos) {
		return false, nil
	}
	out, err := encodeUserFile(doc)
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	return true, writeAtomic(path, out)
}

// readUserFile returns the file's path, resolved so that a symlinked file is
// rewritten and not replaced, and its content, nil when there is none.
func readUserFile(configDir string) (string, []byte, error) {
	path := filepath.Join(configDir, UserFileName)
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, nil, nil
	}
	return path, data, err
}

// userDocument parses data, a new file when nil, and returns the document and
// its repos list.
func userDocument(data []byte) (doc, repos *yaml.Node, err error) {
	if data == nil {
		data = []byte(userFileHeader + "apiVersion: " + APIVersion + "\nkind: " + Kind + "\n" + reposKey + ": []\n")
	}
	if _, err := Parse(data, LayerUser); err != nil {
		return nil, nil, err
	}
	doc = &yaml.Node{}
	if err := yaml.Unmarshal(data, doc); err != nil {
		return nil, nil, err
	}
	root := doc.Content[0] // a parsed file is one document holding a mapping
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == reposKey {
			repos = root.Content[i+1]
		}
	}
	switch {
	case repos == nil:
		repos = &yaml.Node{Kind: yaml.SequenceNode, Tag: seqTag}
		root.Content = append(root.Content, scalar(reposKey), repos)
	case repos.Kind == yaml.ScalarNode: // "repos:" with no value
		*repos = yaml.Node{Kind: yaml.SequenceNode, Tag: seqTag, HeadComment: repos.HeadComment,
			LineComment: repos.LineComment, FootComment: repos.FootComment}
	case repos.Kind != yaml.SequenceNode:
		return nil, nil, fmt.Errorf("%s must be written as a list here to be edited", reposKey)
	}
	return doc, repos, nil
}

// encodeUserFile renders doc and checks that the result still parses.
func encodeUserFile(doc *yaml.Node) ([]byte, error) {
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(yamlIndent)
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	if _, err := Parse(out.Bytes(), LayerUser); err != nil {
		return nil, fmt.Errorf("the edited file would not parse: %w", err)
	}
	return out.Bytes(), nil
}

func scalar(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: strTag, Value: value}
}

// entryIs reports whether the list item n is the entry of repo, in any casing.
func entryIs(n *yaml.Node, repo string) bool {
	var e rawEntry
	return n.Decode(&e) == nil && repoKey(e.Repo) == repoKey(repo)
}
