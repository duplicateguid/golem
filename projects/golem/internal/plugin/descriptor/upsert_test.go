package descriptor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const clusterDescription = "Manage local clusters"

// commented is a root descriptor with comments, a tag pattern and two entries.
const commented = `# Plugins of this repository.
apiVersion: golem.udit.ca/v1
kind: PluginRepo
plugins:
  # the cluster switcher
  - name: cluster
    path: projects/golem-cluster # moved once
    tagPattern: "plugins/{name}/{version}"
    shortDescription: Manage local clusters
  - name: tools
    path: projects/golem-tools
`

// descriptorFile writes content to a descriptor in a temporary directory, or
// writes nothing when content is empty.
func descriptorFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), FileName)
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestUpsertCreatesTheFile(t *testing.T) {
	path := descriptorFile(t, "")

	changed, err := Upsert(path, Plugin{
		Name:             clusterName,
		Path:             clusterPath,
		ShortDescription: clusterDescription,
		Version:          "1.0.0",
		GolemVersion:     ">=1.0.0",
		Platforms:        []string{"linux/amd64"},
	})

	if err != nil || !changed {
		t.Fatalf("Upsert() = %v, %v; want a change", changed, err)
	}
	want := header + "plugins:\n  - name: cluster\n    path: projects/golem-cluster\n" +
		"    shortDescription: Manage local clusters\n"
	if got := read(t, path); got != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != fileMode {
		t.Errorf("mode = %o, want %o", info.Mode().Perm(), fileMode)
	}
}

func TestUpsertLeavesAnUpToDateFileAlone(t *testing.T) {
	cases := map[string]Plugin{
		"same fields": {
			Name: clusterName, Path: clusterPath, ShortDescription: clusterDescription,
			TagPattern: "plugins/{name}/{version}",
		},
		"nothing but name and path": {Name: clusterName, Path: clusterPath},
		"generated fields ignored":  {Name: "tools", Path: "projects/golem-tools", Version: "9.9.9"},
	}
	for name, plugin := range cases {
		t.Run(name, func(t *testing.T) {
			// Deliberately not the encoder's layout: a rewrite would show.
			content := commented + "# trailing\n\n"
			path := descriptorFile(t, content)

			changed, err := Upsert(path, plugin)

			if err != nil || changed {
				t.Fatalf("Upsert() = %v, %v; want no change", changed, err)
			}
			if got := read(t, path); got != content {
				t.Errorf("file was rewritten:\n%s", got)
			}
		})
	}
}

func TestUpsertUpdatesAnEntry(t *testing.T) {
	path := descriptorFile(t, commented)

	changed, err := Upsert(path, Plugin{Name: clusterName, Path: "cluster", ShortDescription: "New: words"})

	if err != nil || !changed {
		t.Fatalf("Upsert() = %v, %v; want a change", changed, err)
	}
	want := strings.NewReplacer(
		"path: projects/golem-cluster #", "path: cluster #",
		"shortDescription: Manage local clusters", "shortDescription: 'New: words'",
	).Replace(commented)
	if got := read(t, path); got != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
}

func TestUpsertAddsToAnEntry(t *testing.T) {
	path := descriptorFile(t, commented)

	_, err := Upsert(path, Plugin{
		Name: "tools", Path: "projects/golem-tools", TagPattern: "tools-{version}", ShortDescription: "Tools",
	})

	if err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	want := commented + "    tagPattern: tools-{version}\n    shortDescription: Tools\n"
	if got := read(t, path); got != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
}

func TestUpsertAppendsAnEntry(t *testing.T) {
	path := descriptorFile(t, commented)

	_, err := Upsert(path, Plugin{Name: "report", Path: "projects/golem-report"})

	if err != nil {
		t.Fatalf("Upsert() error = %v", err)
	}
	want := commented + "  - name: report\n    path: projects/golem-report\n"
	if got := read(t, path); got != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
}

func TestUpsertIntoAnEmptyList(t *testing.T) {
	cases := map[string]string{
		"no key":     header,
		"null value": header + "plugins:\n",
		"empty flow": header + "plugins: []\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			path := descriptorFile(t, content)

			changed, err := Upsert(path, Plugin{Name: clusterName, Path: clusterPath})

			if err != nil || !changed {
				t.Fatalf("Upsert() = %v, %v; want a change", changed, err)
			}
			want := entry(clusterName, clusterPath)
			if got := read(t, path); got != want {
				t.Errorf("file =\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestUpsertRefuses(t *testing.T) {
	cases := map[string]struct {
		content string
		plugin  Plugin
		want    string
	}{
		"invalid entry": {commented, Plugin{Name: clusterName, Path: "../x"}, "must be a clean"},
		"invalid file":  {header + "extra: 1\n", Plugin{Name: clusterName, Path: "."}, "field extra not found"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			path := descriptorFile(t, tc.content)

			changed, err := Upsert(path, tc.plugin)

			if changed || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Upsert() = %v, %v; want an error containing %q", changed, err, tc.want)
			}
			if got := read(t, path); got != tc.content {
				t.Errorf("a refused Upsert wrote the file:\n%s", got)
			}
		})
	}
}

func TestUpsertFileErrors(t *testing.T) {
	plugin := Plugin{Name: clusterName, Path: clusterPath}
	cases := map[string]func(t *testing.T) string{
		"path is a directory": func(t *testing.T) string { return t.TempDir() },
		"parent is missing": func(t *testing.T) string {
			return filepath.Join(t.TempDir(), "missing", FileName)
		},
	}
	for name, path := range cases {
		t.Run(name, func(t *testing.T) {
			if changed, err := Upsert(path(t), plugin); err == nil {
				t.Errorf("Upsert() = %v, nil; want an error", changed)
			}
		})
	}
}

func TestWriteFileRemovesItsTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "occupied")
	if err := os.MkdirAll(filepath.Join(target, "child"), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := writeFile(target, []byte("x")); err == nil {
		t.Fatal("writeFile() over a non-empty directory succeeded")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("directory holds %v, want only the occupied path", entries)
	}
}

func TestPluginsNodeRefusesANonList(t *testing.T) {
	_, err := editDocument([]byte(header+"plugins: nope\n"), Plugin{Name: clusterName, Path: "."})

	if err == nil || !strings.Contains(err.Error(), "is not a list") {
		t.Errorf("editDocument() error = %v, want it to refuse a non-list", err)
	}
}

func TestEditDocumentRefusesAnInvalidResult(t *testing.T) {
	// The entry is an alias, so it is not found by name and would be appended
	// a second time.
	doc := header + "plugins:\n  - &c\n    name: cluster\n    path: a\n"

	_, err := editDocument([]byte(doc+"  - *c\n"), Plugin{Name: "tools", Path: "t"})

	if err == nil || !strings.Contains(err.Error(), "refusing to write") {
		t.Errorf("editDocument() error = %v, want it to refuse an invalid result", err)
	}
}
