// Package config reads and edits the clusters and active-cluster settings of
// Golem's config.yaml. Edits are made on the YAML node tree, so every other
// key and comment survives. Keys match without regard to case, as they do in
// Golem core.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/ident"
)

const (
	// FileName is the config file inside the config directory.
	FileName = "config.yaml"

	keyClusters      = "clusters"
	keyActiveCluster = "active-cluster"
	keyKubeContext   = "kube-context"
	keyRegistries    = "registries"
	keyS3            = "s3"
	keyBucket        = "bucket"
	keyRegion        = "region"

	errParsingCluster = "parsing cluster %q config: %w"
	errReadingFmt     = "reading %s: %w"
	errFieldFmt       = "%s: %w"
)

var (
	errExpectedScalar = errors.New("expected a single value")
	errExpectedList   = errors.New("expected a list")
	errExpectedMap    = errors.New("expected a mapping")
)

// Cluster is the part of a cluster entry this plugin reads. Credentials are
// deliberately not loaded.
type Cluster struct {
	KubeContext string
	Registries  []string
	S3Bucket    string
	S3Region    string
}

// File is a loaded config.yaml. A missing file loads as empty.
type File struct {
	path string
	doc  *yaml.Node
	data map[string]any
	// loaded is the file's content as read, or nil when there was none.
	loaded []byte
}

// CanonicalName is the spelling a cluster name is stored under. Golem core
// lowercases the keys it reads and uses the name in directory paths.
func CanonicalName(name string) string { return strings.ToLower(name) }

func configPath(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("%s is not set; run this plugin as %q", ident.EnvConfigDir, ident.Command)
	}
	return filepath.Join(dir, FileName), nil
}

// readContent reads path, returning nil when it does not exist and a non-nil
// slice, however empty, when it does.
func readContent(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return append([]byte{}, raw...), nil
}

// Load reads dir's config.yaml.
func Load(dir string) (*File, error) {
	path, err := configPath(dir)
	if err != nil {
		return nil, err
	}
	raw, err := readContent(path)
	if err != nil {
		return nil, fmt.Errorf(errReadingFmt, path, err)
	}
	doc, err := parseDocument(raw)
	if err != nil {
		return nil, fmt.Errorf(errReadingFmt, path, err)
	}
	data, err := decodeDocument(doc)
	if err != nil {
		return nil, fmt.Errorf(errReadingFmt, path, err)
	}
	return &File{path: path, doc: doc, data: data, loaded: raw}, nil
}

// Path is the config file's path.
func (f *File) Path() string { return f.path }

// Names returns the defined cluster names, sorted, as the file spells them.
func (f *File) Names() []string {
	clusters := f.clusters()
	names := make([]string, 0, len(clusters))
	for name := range clusters {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Active is the active-cluster setting, or "".
func (f *File) Active() string {
	s, _ := scalarString(fold(f.data, keyActiveCluster))
	return s
}

// Find returns the file's spelling of name, or an error naming the clusters
// that do exist.
func (f *File) Find(name string) (string, error) {
	names := f.Names()
	if slices.Contains(names, name) {
		return name, nil
	}
	if i := slices.IndexFunc(names, func(n string) bool { return strings.EqualFold(n, name) }); i >= 0 {
		return names[i], nil
	}
	if len(names) == 0 {
		return "", fmt.Errorf("cluster %q is not defined in %s: no clusters are configured", name, f.path)
	}
	return "", fmt.Errorf("cluster %q is not defined in %s: valid clusters are %s", name, f.path, strings.Join(names, ", "))
}

// Cluster returns the named entry.
func (f *File) Cluster(name string) (Cluster, error) {
	stored, err := f.Find(name)
	if err != nil {
		return Cluster{}, err
	}
	c, err := toCluster(f.clusters()[stored])
	if err != nil {
		return Cluster{}, fmt.Errorf(errParsingCluster, stored, err)
	}
	return c, nil
}

// Add defines a new cluster under its canonical name. Only the kube-context and
// registries are written.
func (f *File) Add(name string, c Cluster) error {
	if _, err := f.Find(name); err == nil {
		return fmt.Errorf("cluster %q already exists in %s; use '%s config edit' to modify it", name, f.path, ident.CLI)
	}
	clusters, err := f.clustersNode()
	if err != nil {
		return err
	}
	entry := newMappingNode()
	appendPair(entry, keyKubeContext, newScalar(c.KubeContext))
	if len(c.Registries) > 0 {
		list := &yaml.Node{Kind: yaml.SequenceNode, Tag: tagSeq}
		for _, r := range c.Registries {
			list.Content = append(list.Content, newScalar(r))
		}
		appendPair(entry, keyRegistries, list)
	}
	if len(clusters.Content) == 0 {
		clusters.Style = 0 // render `{}` as a block once it has an entry
	}
	appendPair(clusters, CanonicalName(name), entry)
	return f.refresh()
}

// Delete removes a cluster, clearing active-cluster when it named it. It
// returns the removed name as the file spelled it and its kube-context.
func (f *File) Delete(name string) (string, string, error) {
	stored, err := f.Find(name)
	if err != nil {
		return "", "", err
	}
	removed, _ := toCluster(f.clusters()[stored]) // a broken entry can still be deleted
	clusters, err := f.clustersNode()
	if err != nil {
		return "", "", err
	}
	i := pairIndex(clusters, stored)
	if i < 0 {
		return "", "", fmt.Errorf("cluster %q is merged into %s from another block; edit %s by hand", stored, keyClusters, f.path)
	}
	wasActive := strings.EqualFold(f.Active(), stored)
	removePair(clusters, i)
	if wasActive {
		if err := f.setTopString(keyActiveCluster, ""); err != nil {
			return "", "", err
		}
	}
	return stored, removed.KubeContext, f.refresh()
}

// SetActive records a defined cluster as the active one, by its canonical name.
func (f *File) SetActive(name string) error {
	stored, err := f.Find(name)
	if err != nil {
		return err
	}
	if err := f.setTopString(keyActiveCluster, CanonicalName(stored)); err != nil {
		return err
	}
	return f.refresh()
}

// setTopString sets a top-level string. An anchored value is refused: every
// alias of it would silently change too.
func (f *File) setTopString(key, value string) error {
	top := f.doc.Content[0]
	i := pairIndex(top, key)
	if i < 0 {
		n := &yaml.Node{}
		setString(n, value)
		appendPair(top, key, n)
		return nil
	}
	n := top.Content[i+1]
	if n.Anchor != "" {
		return fmt.Errorf("%s in %s carries the anchor &%s; remove the anchor and retry", key, f.path, n.Anchor)
	}
	setString(n, value)
	return nil
}

// clustersNode returns the clusters mapping, creating it when absent or null.
func (f *File) clustersNode() (*yaml.Node, error) {
	top := f.doc.Content[0]
	i := pairIndex(top, keyClusters)
	if i < 0 {
		m := newMappingNode()
		appendPair(top, keyClusters, m)
		return m, nil
	}
	n := top.Content[i+1]
	if isNull(n) {
		n.Kind, n.Tag, n.Value, n.Style = yaml.MappingNode, tagMap, "", 0
	}
	if n.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s in %s: %w", keyClusters, f.path, errExpectedMap)
	}
	return n, nil
}

func (f *File) clusters() map[string]any {
	m, _ := asMap(fold(f.data, keyClusters))
	return m
}

func (f *File) refresh() error {
	data, err := decodeDocument(f.doc)
	if err != nil {
		return fmt.Errorf("editing %s: %w", f.path, err)
	}
	f.data = data
	return nil
}

func toCluster(v any) (Cluster, error) {
	var c Cluster
	if v == nil {
		return c, nil
	}
	entry, ok := asMap(v)
	if !ok {
		return c, errExpectedMap
	}
	var err error
	if c.KubeContext, err = field(entry, keyKubeContext); err != nil {
		return c, err
	}
	if c.Registries, err = stringList(fold(entry, keyRegistries)); err != nil {
		return c, fmt.Errorf(errFieldFmt, keyRegistries, err)
	}
	s3Value := fold(entry, keyS3)
	s3, ok := asMap(s3Value)
	if !ok && s3Value != nil {
		return c, fmt.Errorf(errFieldFmt, keyS3, errExpectedMap)
	}
	if c.S3Bucket, err = field(s3, keyBucket); err != nil {
		return c, err
	}
	c.S3Region, err = field(s3, keyRegion)
	return c, err
}

func field(m map[string]any, key string) (string, error) {
	s, err := scalarString(fold(m, key))
	if err != nil {
		return "", fmt.Errorf(errFieldFmt, key, err)
	}
	return s, nil
}

func scalarString(v any) (string, error) {
	switch v.(type) {
	case nil:
		return "", nil
	case map[string]any, map[any]any, []any:
		return "", errExpectedScalar
	default:
		return fmt.Sprint(v), nil
	}
}

// stringList accepts a list, or the comma-separated string Golem core also
// reads.
func stringList(v any) ([]string, error) {
	switch typed := v.(type) {
	case nil:
		return nil, nil
	case string:
		if typed == "" {
			return nil, nil
		}
		return strings.Split(typed, ","), nil
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			s, err := scalarString(item)
			if err != nil {
				return nil, err
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, errExpectedList
	}
}

// fold reads m[key] without regard to case, or nil. An exact match wins.
func fold(m map[string]any, key string) any {
	if v, ok := m[key]; ok {
		return v
	}
	for k, v := range m {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return nil
}

func asMap(v any) (map[string]any, bool) {
	switch typed := v.(type) {
	case map[string]any:
		return typed, true
	case map[any]any:
		return stringKeyed(typed), true
	}
	return nil, false
}

// stringKeyed converts the map yaml produces when a key is not a string.
func stringKeyed(m map[any]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[fmt.Sprint(k)] = v
	}
	return out
}
