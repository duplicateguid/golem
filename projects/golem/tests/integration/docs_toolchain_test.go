//go:build integration && linux

package integration

import (
	"regexp"
	"testing"

	"udit.ca/golem/internal/generators"
)

// The mise.toml golem writes for a new docs site must pin the Hugo and Dart Sass
// the golem-docs.yaml reusable workflow builds it with, so a local build matches
// CI. This test reads files only.
func TestScaffoldedDocsToolsMatchTheDocsWorkflow(t *testing.T) {
	workflow := readRepoText(t, repoRootForGuards(t), ".github/workflows/golem-docs.yaml")

	files, err := generators.NewDocsGenerator().Render(t.TempDir())
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	mise := ""
	for i := range files {
		if files[i].Path == "mise.toml" {
			mise = string(files[i].Content)
		}
	}
	if mise == "" {
		t.Fatal("a new docs site is planned without a mise.toml")
	}

	cases := []struct {
		tool     string
		workflow string
		mise     string
	}{
		{tool: "Hugo", workflow: `hugo-version:[\s\S]*?default: "([0-9.]+)"`, mise: `(?m)^hugo = "([0-9.]+)"`},
		{tool: "Dart Sass", workflow: `DART_SASS_VERSION: "([0-9.]+)"`, mise: `(?m)^"github:sass/dart-sass" = "([0-9.]+)"`},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			want := firstSubmatch(t, tc.workflow, workflow)
			if got := firstSubmatch(t, tc.mise, mise); got != want {
				t.Errorf("mise.toml pins %s %s, golem-docs.yaml builds with %s", tc.tool, got, want)
			}
		})
	}
}

// firstSubmatch returns the first group of pattern in text.
func firstSubmatch(t *testing.T, pattern, text string) string {
	t.Helper()
	match := regexp.MustCompile(pattern).FindStringSubmatch(text)
	if match == nil {
		t.Fatalf("nothing matches %s", pattern)
	}
	return match[1]
}
