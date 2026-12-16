package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	ctxStaging = "staging-ctx"
	sample     = `# golem settings
auto-update: false
active-cluster: staging # current
unknown-key: kept
clusters:
    # the staging cluster
    staging:
        kube-context: staging-ctx # its context
        registries:
            - registry.example.com
    Legacy:
        kube-context: legacy-ctx
        password: old-pass
        4th-setting: 1
    # trailing note

# remotes follow
remotes:
    helm: {}
`
)

// writeConfig puts content in a fresh config directory and returns it.
func writeConfig(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func load(t *testing.T, dir string) *File {
	t.Helper()
	f, err := Load(dir)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	return f
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func save(t *testing.T, f *File) string {
	t.Helper()
	if err := f.Save(); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	return read(t, f.Path())
}

func assertContains(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("missing %q in:\n%s", w, got)
		}
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{name: "syntax", content: "a: [", wantErr: "parse yaml"},
		{name: "top level list", content: "- a\n", wantErr: "not a mapping"},
		{name: "two documents", content: "a: 1\n---\nb: 2\n", wantErr: "multiple YAML documents"},
		{name: "broken second document", content: "a: 1\n---\nb: [", wantErr: "parse yaml"},
		{name: "duplicate keys", content: "a: 1\na: 2\n", wantErr: "already defined"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeConfig(t, tt.content))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), FileName) {
				t.Errorf("Load() error = %v, want %q naming the file", err, tt.wantErr)
			}
		})
	}
	t.Run("no directory", func(t *testing.T) {
		if _, err := Load("  "); err == nil || !strings.Contains(err.Error(), "GOLEM_CONFIG_DIR") {
			t.Errorf("Load() error = %v", err)
		}
	})
	t.Run("unreadable", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, FileName), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "reading") {
			t.Errorf("Load() error = %v", err)
		}
	})
}

func TestEmptyConfigs(t *testing.T) {
	tests := []struct {
		name    string
		content *string
		want    []string
	}{
		{name: "missing file"},
		{name: "empty file", content: new(string)},
		{name: "comment only", content: ptr("# keep me\n"), want: []string{"# keep me"}},
		{name: "null document", content: ptr("~\n")},
		{name: "null clusters", content: ptr("clusters:\n")},
		{name: "empty flow clusters", content: ptr("clusters: {}\n")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.content != nil {
				dir = writeConfig(t, *tt.content)
			}
			f := load(t, dir)
			if len(f.Names()) != 0 || f.Active() != "" {
				t.Errorf("Names() = %v, Active() = %q", f.Names(), f.Active())
			}
			if err := f.Add("vega", Cluster{KubeContext: "vega-ctx"}); err != nil {
				t.Fatalf("Add() error = %v", err)
			}
			got := save(t, f)
			assertContains(t, got, append(tt.want, "clusters:\n  vega:\n    kube-context: vega-ctx")...)
		})
	}
}

func ptr(s string) *string { return &s }

func TestReadsAreCaseInsensitive(t *testing.T) {
	f := load(t, writeConfig(t, "Active-Cluster: PROD\nClusters:\n  Prod:\n    Kube-Context: p\n  prod2:\n    kube-context: q\n"))
	if got := f.Names(); !slices.Equal(got, []string{"Prod", "prod2"}) {
		t.Errorf("Names() = %v", got)
	}
	if f.Active() != "PROD" {
		t.Errorf("Active() = %q", f.Active())
	}
	for _, name := range []string{"Prod", "prod", "PROD"} {
		c, err := f.Cluster(name)
		if err != nil || c.KubeContext != "p" {
			t.Errorf("Cluster(%q) = %+v, %v", name, c, err)
		}
	}
}

func TestFindUnknown(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{name: "none configured", content: "", wantErr: "no clusters are configured"},
		{name: "lists valid names", content: sample, wantErr: "valid clusters are Legacy, staging"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := load(t, writeConfig(t, tt.content))
			for _, err := range []error{
				second(f.Find("nope")),
				second(f.Cluster("nope")),
				third(f.Delete("nope")),
				f.SetActive("nope"),
			} {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("error = %v, want %q", err, tt.wantErr)
				}
			}
		})
	}
}

func second[T any](_ T, err error) error        { return err }
func third[T, U any](_ T, _ U, err error) error { return err }

func TestClusterShapes(t *testing.T) {
	tests := []struct {
		name    string
		entry   string
		want    Cluster
		wantErr string
	}{
		{name: "full", entry: "{kube-context: c, registries: [a, b], s3: {bucket: d, region: e, secret-key: s}}",
			want: Cluster{KubeContext: "c", Registries: []string{"a", "b"}, S3Bucket: "d", S3Region: "e"}},
		{name: "null entry", entry: "~"},
		{name: "scalar types", entry: "{kube-context: 12, registries: 'a,b'}",
			want: Cluster{KubeContext: "12", Registries: []string{"a", "b"}}},
		{name: "empty registries string", entry: "{registries: ''}"},
		{name: "non-string keys", entry: "{1: x, kube-context: c}", want: Cluster{KubeContext: "c"}},
		{name: "entry is a string", entry: "hello", wantErr: "expected a mapping"},
		{name: "context is a list", entry: "{kube-context: [a]}", wantErr: "kube-context: expected a single value"},
		{name: "registries is a map", entry: "{registries: {a: b}}", wantErr: "registries: expected a list"},
		{name: "registry item is a map", entry: "{registries: [{a: b}]}", wantErr: "expected a single value"},
		{name: "s3 is a string", entry: "{s3: x}", wantErr: "s3: expected a mapping"},
		{name: "bucket is a map", entry: "{s3: {bucket: {}}}", wantErr: "bucket: expected a single value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := load(t, writeConfig(t, "clusters:\n  x: "+tt.entry+"\n"))
			got, err := f.Cluster("x")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("Cluster() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got.KubeContext != tt.want.KubeContext || !slices.Equal(got.Registries, tt.want.Registries) ||
				got.S3Bucket != tt.want.S3Bucket || got.S3Region != tt.want.S3Region {
				t.Errorf("Cluster() = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

func TestEditsKeepEverythingElse(t *testing.T) {
	dir := writeConfig(t, sample)
	f := load(t, dir)
	if err := f.Add("vega", Cluster{KubeContext: "vega-ctx", Registries: []string{"reg:5000"}}); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	if err := f.SetActive("VEGA"); err != nil {
		t.Fatalf("SetActive() error = %v", err)
	}
	got := save(t, f)
	assertContains(t, got,
		"# golem settings", "auto-update: false", "active-cluster: vega # current", "unknown-key: kept",
		"    # the staging cluster", "kube-context: staging-ctx # its context", "password: old-pass",
		"4th-setting: 1", "# trailing note", "# remotes follow", "helm: {}",
		"    vega:\n        kube-context: vega-ctx\n        registries:\n            - reg:5000")

	reread := load(t, dir)
	if c, err := reread.Cluster("staging"); err != nil || c.KubeContext != ctxStaging {
		t.Errorf("staging = %+v, %v", c, err)
	}
}

// Core's in-memory map brought a deleted entry back when a later write ran in
// the same process.
func TestAddThenDeleteInOneProcessDoesNotResurrect(t *testing.T) {
	dir := writeConfig(t, sample)
	f := load(t, dir)
	if err := f.Add("vega", Cluster{KubeContext: "v"}); err != nil {
		t.Fatal(err)
	}
	save(t, f)
	if _, _, err := f.Delete("staging"); err != nil {
		t.Fatal(err)
	}
	save(t, f)
	if _, _, err := f.Delete("vega"); err != nil {
		t.Fatal(err)
	}
	if err := f.Add("golem2", Cluster{KubeContext: "s"}); err != nil {
		t.Fatal(err)
	}
	save(t, f)
	if got := load(t, dir).Names(); !slices.Equal(got, []string{"Legacy", "golem2"}) {
		t.Errorf("Names() = %v", got)
	}
}

func TestAddRejects(t *testing.T) {
	tests := []struct {
		name    string
		content string
		add     string
		wantErr string
	}{
		{name: "duplicate in another case", content: sample, add: "STAGING", wantErr: "already exists"},
		{name: "clusters is a list", content: "clusters: [a]\n", add: "vega", wantErr: "expected a mapping"},
		{name: "clusters is an alias", content: "x: &c {}\nclusters: *c\n", add: "vega", wantErr: "expected a mapping"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := load(t, writeConfig(t, tt.content))
			if err := f.Add(tt.add, Cluster{KubeContext: "c"}); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Add() error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestDelete(t *testing.T) {
	tests := []struct {
		name        string
		content     string
		target      string
		wantStored  string
		wantContext string
		want        []string
		wantGone    []string
	}{
		{
			name: "active cluster is cleared", content: sample, target: "STAGING",
			wantStored: "staging", wantContext: ctxStaging,
			want:     []string{`active-cluster: "" # current`, "password: old-pass", "# remotes follow"},
			wantGone: []string{"staging"},
		},
		{
			name: "last entry keeps the trailing comment", content: sample, target: "legacy",
			wantStored: "Legacy", wantContext: "legacy-ctx",
			want:     []string{"active-cluster: staging", "# trailing note", "# remotes follow"},
			wantGone: []string{"old-pass"},
		},
		{
			name:    "first entry keeps its trailing comment",
			content: "clusters:\n  a:\n    kube-context: x\n  # about b\n  b:\n    kube-context: y\n",
			target:  "a", wantStored: "a", wantContext: "x",
			want: []string{"# about b"},
		},
		{
			name: "only entry keeps its trailing comment", content: "clusters:\n  a:\n    kube-context: x\n  # note\n\nb: 1\n",
			target: "a", wantStored: "a", wantContext: "x",
			want: []string{"# note", "clusters: {}", "b: 1"},
		},
		{
			name: "broken entry", content: "clusters:\n  a: hello\n", target: "a", wantStored: "a",
			want: []string{"clusters: {}"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := load(t, writeConfig(t, tt.content))
			stored, kubeContext, err := f.Delete(tt.target)
			if err != nil || stored != tt.wantStored || kubeContext != tt.wantContext {
				t.Fatalf("Delete() = %q, %q, %v", stored, kubeContext, err)
			}
			got := save(t, f)
			assertContains(t, got, tt.want...)
			for _, gone := range tt.wantGone {
				if strings.Contains(got, gone) {
					t.Errorf("%q is still present:\n%s", gone, got)
				}
			}
		})
	}
}

func TestRemovePairMovesFootCommentToNextEntry(t *testing.T) {
	m := newMappingNode()
	appendPair(m, "a", newScalar("1"))
	appendPair(m, "b", newScalar("2"))
	m.Content[0].FootComment = "# foot"
	m.Content[2].HeadComment = "# head"
	removePair(m, 0)
	if got := m.Content[0].HeadComment; got != "# foot\n# head" {
		t.Errorf("HeadComment = %q", got)
	}
}

func TestDeleteMergedEntryIsRefused(t *testing.T) {
	f := load(t, writeConfig(t, "x: &c\n  a:\n    kube-context: y\nclusters:\n  <<: *c\n"))
	if _, _, err := f.Delete("a"); err == nil || !strings.Contains(err.Error(), "edit") {
		t.Errorf("Delete() error = %v", err)
	}
}

func TestDeleteWithNonMappingClusters(t *testing.T) {
	f := load(t, writeConfig(t, "x: &c\n  a: {}\nclusters: *c\n"))
	if _, _, err := f.Delete("a"); err == nil || !strings.Contains(err.Error(), "expected a mapping") {
		t.Errorf("Delete() error = %v", err)
	}
}

func TestSaveRefusesBrokenAlias(t *testing.T) {
	content := "clusters:\n  a: &base\n    kube-context: x\n  b: *base\n"
	f := load(t, writeConfig(t, content))
	if _, _, err := f.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if err := f.Save(); err == nil || !strings.Contains(err.Error(), "would not load") {
		t.Errorf("Save() error = %v", err)
	}
	if got := read(t, f.Path()); got != content {
		t.Errorf("file changed:\n%s", got)
	}
}

func TestSaveKeepsMergeKeysAndSequenceComments(t *testing.T) {
	f := load(t, writeConfig(t, "x: &base\n  kube-context: y\nclusters:\n  a:\n    <<: *base\n    registries: # where\n      - r\n"))
	if c, err := f.Cluster("a"); err != nil || c.KubeContext != "y" {
		t.Fatalf("Cluster() = %+v, %v", c, err)
	}
	if err := f.SetActive("a"); err != nil {
		t.Fatal(err)
	}
	got := save(t, f)
	assertContains(t, got, "\n    <<: *base", "registries: # where", "active-cluster: a")
	if strings.Contains(got, "!!merge") {
		t.Errorf("explicit merge tag written:\n%s", got)
	}
}

func TestNamesAreStoredInLowerCase(t *testing.T) {
	dir := writeConfig(t, "clusters:\n  Hand:\n    kube-context: h\n")
	f := load(t, dir)
	if err := f.Add("Vega-Prod", Cluster{KubeContext: "Vega-Ctx"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"VEGA-PROD", "hand"} {
		if err := f.SetActive(name); err != nil {
			t.Fatalf("SetActive(%q) error = %v", name, err)
		}
		if got, want := f.Active(), strings.ToLower(name); got != want {
			t.Errorf("Active() = %q, want %q", got, want)
		}
	}
	got := save(t, f)
	assertContains(t, got, "  vega-prod:\n", "kube-context: Vega-Ctx", "  Hand:\n", "active-cluster: hand")
	if c, err := f.Cluster("Vega-Prod"); err != nil || c.KubeContext != "Vega-Ctx" {
		t.Errorf("Cluster() = %+v, %v", c, err)
	}
}

func TestAnchoredActiveClusterIsNotRewritten(t *testing.T) {
	content := "active-cluster: &current a\nother: *current\nclusters:\n  a:\n    kube-context: x\n  b:\n    kube-context: y\n"
	tests := []struct {
		name string
		edit func(f *File) error
	}{
		{name: "set active", edit: func(f *File) error { return f.SetActive("b") }},
		{name: "delete active", edit: func(f *File) error { return third(f.Delete("a")) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := load(t, writeConfig(t, content))
			if err := tt.edit(f); err == nil || !strings.Contains(err.Error(), "anchor &current") {
				t.Errorf("error = %v", err)
			}
		})
	}
}
