package generators

import (
	"path/filepath"
	"testing"
)

func TestImportsArcaneDocs(t *testing.T) {
	cases := []struct {
		name    string
		file    string
		content string
		want    bool
	}{
		{name: "no configuration", want: false},
		{name: "toml module imports", file: "hugo.toml", content: arcaneSiteConfig, want: true},
		{name: "toml inline imports", file: "hugo.toml", content: "[module]\nimports = [{ path = 'udit.ca/arcane-docs' }]\n", want: true},
		{name: "keys in another case", file: "hugo.toml", content: "[Module]\n[[Module.Imports]]\nPath = \"udit.ca/arcane-docs\"\n", want: true},
		{name: "yaml", file: "hugo.yaml", content: "module:\n  imports:\n    - path: udit.ca/arcane-docs\n", want: true},
		{name: "json", file: "hugo.json", content: `{"module":{"imports":[{"path":"udit.ca/arcane-docs"}]}}`, want: true},
		{name: "legacy config.toml", file: "config.toml", content: arcaneSiteConfig, want: true},
		{name: "split module file", file: "config/_default/module.toml", content: "[[imports]]\npath = \"udit.ca/arcane-docs\"\n", want: true},
		{name: "theme string", file: "hugo.toml", content: "theme = 'udit.ca/arcane-docs'\n", want: true},
		{name: "theme list in another case", file: "hugo.yaml", content: "Theme:\n  - other\n  - udit.ca/arcane-docs\n", want: true},
		{name: "another theme string", file: "hugo.toml", content: "theme = 'lotusdocs'\n", want: false},
		{name: "another theme list", file: "hugo.toml", content: "theme = ['lotusdocs']\n", want: false},
		{name: "theme below the top level", file: "hugo.toml", content: "[params]\ntheme = 'udit.ca/arcane-docs'\n", want: false},
		{name: "another theme", file: "hugo.toml", content: "[[module.imports]]\npath = \"github.com/colinwilson/lotusdocs\"\n", want: false},
		{name: "commented out", file: "hugo.toml", content: "# [[module.imports]]\n# path = \"udit.ca/arcane-docs\"\n", want: false},
		{name: "only mentioned in text", file: "hugo.toml", content: "title = 'udit.ca/arcane-docs'\n[params]\nimports = \"udit.ca/arcane-docs\"\n", want: false},
		{name: "a list of other values", file: "hugo.toml", content: "imports = ['udit.ca/arcane-docs']\n", want: false},
		{name: "unparseable", file: "hugo.toml", content: "[[module.imports]\npath = \"udit.ca/arcane-docs\"\n", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.file != "" {
				writeRepoFile(t, root, "docs/"+tc.file, tc.content)
			}
			if got := importsArcaneDocs(filepath.Join(root, docsDirName)); got != tc.want {
				t.Errorf("importsArcaneDocs = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestMiseConfigOfEmptyRoot(t *testing.T) {
	if got := miseConfig(""); got != "" {
		t.Errorf("miseConfig(\"\") = %q, want none", got)
	}
}

func TestRenderMiseTomlTemplateFallback(t *testing.T) {
	orig := miseTomlTmpl
	miseTomlTmpl = "{{"
	t.Cleanup(func() { miseTomlTmpl = orig })

	got := renderMiseToml()
	assertContains(t, got, "[tools]\n")
	for _, line := range miseTools() {
		assertContains(t, got, line)
	}
}

func TestNewDocsSiteMiseNote(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{name: "new site, no mise config"},
		{name: "new site with mise config", files: map[string]string{miseTomlFile: "[tools]\n"}, want: true},
		{name: "existing site with mise config", files: map[string]string{miseTomlFile: "[tools]\n", "docs/hugo.toml": "x = 1\n"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for rel, content := range tc.files {
				writeRepoFile(t, root, rel, content)
			}
			if got := NewDocsSiteMiseNote(root) != ""; got != tc.want {
				t.Errorf("has note = %v, want %v", got, tc.want)
			}
		})
	}
}
