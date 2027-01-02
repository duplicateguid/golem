package generators

import (
	"path/filepath"
	"testing"
)

func TestExternalDocsSite(t *testing.T) {
	const page = "static-site/content/_index.md"
	tests := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{name: "empty repository"},
		{name: "hugo.toml", files: map[string]string{"static-site/hugo.toml": "", page: ""}, want: "static-site"},
		{name: "hugo.yaml", files: map[string]string{"static-site/hugo.yaml": "", page: ""}, want: "static-site"},
		{name: "config.toml", files: map[string]string{"static-site/config.toml": "", page: ""}, want: "static-site"},
		{name: "config without content", files: map[string]string{"static-site/hugo.toml": ""}},
		{name: "content without config", files: map[string]string{page: ""}},
		{name: "hidden directory", files: map[string]string{".cache/hugo.toml": "", ".cache/content/a.md": ""}},
		{name: "nested too deep", files: map[string]string{"a/site/hugo.toml": "", "a/site/content/a.md": ""}},
		{name: "plain docs directory", files: map[string]string{
			"docs/notes.md": "", "static-site/hugo.toml": "", page: "",
		}, want: "static-site"},
		{name: "docs site wins", files: map[string]string{
			"docs/hugo.toml": "", "static-site/hugo.toml": "", page: "",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := writeRepoFiles(t, tt.files)
			if got := externalDocsSite(root); got != tt.want {
				t.Fatalf("externalDocsSite() = %q, want %q", got, tt.want)
			}

			g := NewDocsGenerator()
			if got := g.Detect(root); got != (tt.want == "") {
				t.Errorf("Detect() = %v with external site %q", got, tt.want)
			}
			if tt.want == "" {
				return
			}
			files, err := g.Render(root)
			if err != nil || len(files) != 0 {
				t.Errorf("Render() = %d files, %v, want none", len(files), err)
			}
			if note := NewDocsSiteMiseNote(root); note != "" {
				t.Errorf("NewDocsSiteMiseNote() = %q, want none", note)
			}
			before := rootNames(t, root)
			g.SetConfirmed(true)
			if err := g.Generate(root); err != nil {
				t.Fatal(err)
			}
			if after := rootNames(t, root); len(after) != len(before) {
				t.Errorf("root entries changed from %v to %v", before, after)
			}
			if FileExists(filepath.Join(root, docsDirName, hugoTomlFile)) {
				t.Error("scaffolded docs/")
			}
		})
	}
	if got := externalDocsSite(""); got != "" {
		t.Errorf("externalDocsSite(\"\") = %q", got)
	}
}
