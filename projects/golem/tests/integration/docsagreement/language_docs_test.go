//go:build integration && linux

package docsagreement

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"udit.ca/golem/tests/harness"
)

// The documentation has a page per language, and each page names the files and
// settings a build demands. These guards tie the pages to the code, so that a
// new language, or a renamed file, does not leave the docs behind.
//
// The languages are read from the BuildLanguage constants in internal/builder,
// so a new one is found without editing this file.

const (
	builderDir        = "projects/golem/internal/builder"
	cliBuildDir       = "projects/golem/cmd/build"
	languagePagesDir  = "docs/content/docs/languages"
	languageOverview  = languagePagesDir + "/_index.md"
	buildLanguageType = "BuildLanguage"

	dotnetScript = "images/build-dotnet/build.sh"
	pythonScript = "images/build-python/build.sh"
	bloodScript  = "images/build-blood/build.sh"
	pnpmBuilder  = builderDir + "/pnpm.go"
)

// languageRequirement is a file or setting that one language's build demands.
type languageRequirement struct {
	language string
	// page is the text the language's page must contain.
	page string
	// source is the repository file that demands it, and code the text in that
	// file which does. Prefer a quoted literal over a word a comment may hold.
	source string
	code   string
}

var languageRequirements = []languageRequirement{
	{"go", "`go.mod`", builderDir + "/golang.go", `"go.mod"`},
	{"go", "cmd.Version", builderDir + "/golang.go", "/cmd.Version="},
	{"go", "`--build-package`", cliBuildDir + "/go.go", `"build-package"`},

	{"java", "`pom.xml`", builderDir + "/java.go", `"pom.xml"`},
	{"java", "`artifacts/`", builderDir + "/java.go", `filepath.Join(absDir, "artifacts")`},
	{"java", "`pom.xml.bak`", "images/build-maven/build.sh", `POM_BACKUP="${POM}.bak"`},
	{"java", "`M2_HOME`", cliBuildDir + "/java.go", `"M2_HOME"`},
	{"java", "spotless:apply", builderDir + "/java.go", `"spotless:apply"`},

	{"dotnet", "`.sln`", dotnetScript, "'*.sln'"},
	{"dotnet", "`build-config.yaml`", builderDir + "/dotnet.go", `"build-config.yaml"`},
	{"dotnet", "`testCategories`", dotnetScript, ".testCategories[]"},
	{"dotnet", "`UnitTest`", dotnetScript, `"UnitTest"`},
	{"dotnet", "`coverlet.collector`", dotnetScript, "XPlat Code Coverage"},
	{"dotnet", "`extraCommands`", dotnetScript, ".extraCommands"},

	{"python", "`pyproject.toml`", pythonScript, `"pyproject.toml"`},
	{"python", "`requirements.txt`", pythonScript, `"requirements.txt"`},
	{"python", "`uv.lock`", builderDir + "/project_type.go", `"uv.lock"`},
	{"python", "`poetry.lock`", builderDir + "/project_type.go", `"poetry.lock"`},
	{"python", "`pyproject.toml.version-backup`", pythonScript, ".version-backup"},

	{"pnpm", "`package.json`", pnpmBuilder, `"package.json"`},
	{"pnpm", "`pnpm-lock.yaml`", pnpmBuilder, `"pnpm-lock.yaml"`},
	{"pnpm", "`test:coverage`", pnpmBuilder, `"test:coverage"`},
	{"pnpm", "`coverage/lcov.info`", pnpmBuilder, `"coverage", "lcov.info"`},
	{"pnpm", "`--no-frozen-lockfile`", cliBuildDir + "/pnpm.go", `"no-frozen-lockfile"`},
	{"pnpm", "`packageManager`", pnpmBuilder, `json:"packageManager"`},

	{"blood", "`package.blood`", builderDir + "/blood.go", `"package.blood"`},
	{"blood", "`workspace.blood`", builderDir + "/blood.go", `"workspace.blood"`},
	{"blood", "`entry`", cliBuildDir + "/blood.go", `"entry"`},
	{"blood", "`package.lock`", bloodScript, `"package.lock"`},
	{"blood", "BLOOD_VERSION", bloodScript, "BLOOD_VERSION"},
}

// declaredLanguages returns the values of the non-empty BuildLanguage constants
// in the builder's non-test sources, sorted.
func declaredLanguages(fsys fs.FS) ([]string, error) {
	files, err := fs.Glob(fsys, path.Join(builderDir, "*.go"))
	if err != nil {
		return nil, fmt.Errorf("listing %s: %w", builderDir, err)
	}
	var languages []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		found, err := languagesInFile(fsys, name)
		if err != nil {
			return nil, err
		}
		languages = append(languages, found...)
	}
	if len(languages) == 0 {
		return nil, fmt.Errorf("no %s constants found in %s", buildLanguageType, builderDir)
	}
	slices.Sort(languages)
	return languages, nil
}

// languagesInFile returns the BuildLanguage values one Go file declares.
func languagesInFile(fsys fs.FS, name string) ([]string, error) {
	src, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	file, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", name, err)
	}
	var languages []string
	ast.Inspect(file, func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok {
			languages = append(languages, languageValues(spec)...)
		}
		return true
	})
	return languages, nil
}

// languageValues returns the non-empty string values of a BuildLanguage spec.
func languageValues(spec *ast.ValueSpec) []string {
	if ident, ok := spec.Type.(*ast.Ident); !ok || ident.Name != buildLanguageType {
		return nil
	}
	var values []string
	for _, expr := range spec.Values {
		lit, ok := expr.(*ast.BasicLit)
		if !ok {
			continue
		}
		if value, err := strconv.Unquote(lit.Value); err == nil && value != "" {
			values = append(values, value)
		}
	}
	return values
}

// languagePageProblems reports each language that has no page, or no row in the
// overview table.
func languagePageProblems(fsys fs.FS, languages []string) []string {
	overview, err := fs.ReadFile(fsys, languageOverview)
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	for _, language := range languages {
		page := path.Join(languagePagesDir, language+".md")
		if _, err := fs.Stat(fsys, page); err != nil {
			problems = append(problems, fmt.Sprintf("language %q has no page %s", language, page))
		}
		if !hasOverviewRow(string(overview), language) {
			problems = append(problems, fmt.Sprintf("language %q has no row in the table of %s", language, languageOverview))
		}
	}
	return problems
}

// hasOverviewRow reports whether a table row of the overview links the
// language's page.
func hasOverviewRow(overview, language string) bool {
	link := "](" + language + "/)"
	return slices.ContainsFunc(strings.Split(overview, "\n"), func(line string) bool {
		return strings.HasPrefix(line, "|") && strings.Contains(line, link)
	})
}

// requirementProblems reports each requirement that its page, or the source
// that demands it, no longer names.
func requirementProblems(fsys fs.FS, requirements []languageRequirement) []string {
	var problems []string
	for _, r := range requirements {
		page := path.Join(languagePagesDir, r.language+".md")
		problems = append(problems, missingText(fsys, page, r.page,
			"the page must name what "+r.source+" demands")...)
		problems = append(problems, missingText(fsys, r.source, r.code,
			"if it was renamed, update "+page+" and languageRequirements")...)
	}
	// An unreadable page is reported once, not once per requirement.
	return slices.Compact(problems)
}

// missingText reports that file cannot be read or does not contain want.
func missingText(fsys fs.FS, file, want, why string) []string {
	content, err := fs.ReadFile(fsys, file)
	if err != nil {
		return []string{err.Error()}
	}
	if strings.Contains(string(content), want) {
		return nil
	}
	return []string{fmt.Sprintf("%s does not contain %s: %s", file, want, why)}
}

func TestLanguagesHaveAPageAndAnOverviewRow(t *testing.T) {
	repo := os.DirFS(harness.RepoRoot(t))
	languages, err := declaredLanguages(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range languagePageProblems(repo, languages) {
		t.Error(problem)
	}
}

func TestLanguagePagesNameWhatTheBuildDemands(t *testing.T) {
	for _, problem := range requirementProblems(os.DirFS(harness.RepoRoot(t)), languageRequirements) {
		t.Error(problem)
	}
}

// The guards above pass on a healthy tree, which says nothing about whether they
// can fail. This runs them over small trees that are each broken in one way.
func TestLanguageDocsGuardsReportDrift(t *testing.T) {
	const (
		goFile   = builderDir + "/language.go"
		goPage   = languagePagesDir + "/go.md"
		goSource = builderDir + "/golang.go"
		goDecl   = "package builder\ntype BuildLanguage string\nconst (\n" +
			"LanguageUnknown BuildLanguage = \"\"\nLanguageGo BuildLanguage = \"go\"\n)\n"
		goRow = "| [Go](go/) | `go.mod` |\n"
	)
	healthy := map[string]string{
		goFile:           goDecl,
		goSource:         "package builder\nconst goMod = \"go.mod\"\n",
		goPage:           "Needs `go.mod`.",
		languageOverview: goRow,
	}
	requirements := []languageRequirement{{"go", "`go.mod`", goSource, `"go.mod"`}}

	tests := []struct {
		name string
		// file is replaced by content, or removed when content is empty.
		file, content string
		want          string
	}{
		{name: "healthy"},
		{
			name: "new language without page or row", file: goFile,
			content: goDecl + "const LanguageRust BuildLanguage = \"rust\"\n",
			want:    `"rust" has no page`,
		},
		{name: "page removed", file: goPage, want: `"go" has no page`},
		{name: "row removed", file: languageOverview, content: "[Go](go/) in prose\n", want: "has no row"},
		{name: "page no longer names the file", file: goPage, content: "Needs go.work.", want: goPage + " does not contain"},
		{name: "source no longer demands the file", file: goSource, content: "package builder\n// go.mod\n", want: goSource + " does not contain"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tree := fstest.MapFS{}
			for name, content := range healthy {
				tree[name] = &fstest.MapFile{Data: []byte(content)}
			}
			switch {
			case tc.content != "":
				tree[tc.file] = &fstest.MapFile{Data: []byte(tc.content)}
			case tc.file != "":
				delete(tree, tc.file)
			}

			languages, err := declaredLanguages(tree)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Join(append(languagePageProblems(tree, languages),
				requirementProblems(tree, requirements)...), "\n")

			if tc.want == "" && got != "" {
				t.Fatalf("unexpected problems:\n%s", got)
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("problems = %q, want one containing %q", got, tc.want)
			}
		})
	}
}
