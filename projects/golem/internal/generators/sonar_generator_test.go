package generators

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
)

func withStubbedOriginRemote(t *testing.T, url string) {
	t.Helper()
	prev := originRemoteURLFn
	originRemoteURLFn = func(string) string { return url }
	t.Cleanup(func() { originRemoteURLFn = prev })
}

func mkProject(t *testing.T, root, name, marker, content string) {
	t.Helper()
	dir := filepath.Join(root, "projects", name)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, marker), []byte(content), 0644); err != nil {
		t.Fatalf("write marker: %v", err)
	}
}

func newSonarGen(t *testing.T, root string, projects []string) *SonarGenerator {
	t.Helper()
	ctx := &WizardContext{Root: root, Projects: projects, Mapping: make(ArtifactMapping)}
	g := NewSonarGenerator(ctx)
	g.confirmed = true
	return g
}

func TestSonarGeneratorMeta(t *testing.T) {
	g := NewSonarGenerator(&WizardContext{Projects: []string{"api"}})
	if g.Name() != "SonarQube Properties" {
		t.Errorf("Name = %q", g.Name())
	}
	if g.Requires() != nil {
		t.Errorf("Requires should be nil")
	}
	if !g.Detect("") {
		t.Error("Detect should be true with projects")
	}
	if NewSonarGenerator(&WizardContext{}).Detect("") {
		t.Error("Detect should be false without projects")
	}
}

func TestSonarGeneratorCreate_WithRemote(t *testing.T) {
	root := t.TempDir()
	withStubbedOriginRemote(t, "https://github.com/duplicateguid/golem.git")
	mkProject(t, root, "api", "go.mod", "module example.com/api\n")
	mkProject(t, root, "svc", "pom.xml", "<project></project>")

	if err := newSonarGen(t, root, []string{"api", "svc"}).Generate(root); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	content := readFileStr(t, filepath.Join(root, sonarPropertiesFile))
	assertContains(t, content, "sonar.projectKey=duplicateguid:golem")
	assertContains(t, content, "sonar.sources=projects/api,projects/svc")
	assertContains(t, content, "sonar.tests=projects/api,projects/svc")
	assertContains(t, content, "sonar.exclusions=")
	// Only the Go project contributes a coverage path.
	assertContains(t, content, "sonar.go.coverage.reportPaths=artifacts/projects/api/test-results/*coverage.out")
	if strings.Contains(content, "projects/svc/test-results") {
		t.Error("java project should not appear in go coverage paths")
	}
}

func TestLanguageExclusions(t *testing.T) {
	tests := []struct {
		name string
		lang builder.BuildLanguage
		want []string
	}{
		{"go", builder.LanguageGo, []string{"projects/**/*_test.go", "projects/**/*_mock.go", "projects/**/testdata/**"}},
		{"java", builder.LanguageJava, []string{"projects/**/target/**"}},
		{"dotnet", builder.LanguageDotnet, []string{"projects/**/bin/**", "projects/**/obj/**"}},
		{"python", builder.LanguagePython, []string{"projects/**/__pycache__/**", "projects/**/*.pyc"}},
		{"pnpm", builder.LanguagePnpm, []string{"projects/**/node_modules/**", "projects/**/dist/**", "projects/**/coverage/**", "projects/**/.pnpm-store/**"}},
		{"unknown", builder.LanguageUnknown, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := languageExclusions("projects", tt.lang)
			if !slices.Equal(got, tt.want) {
				t.Errorf("languageExclusions(%q) = %v, want %v", tt.lang, got, tt.want)
			}
		})
	}
}

func TestSonarGeneratorExclusionsAreLanguageAware(t *testing.T) {
	// marker maps a project name to the language-marker file that
	// DetectProjectLanguage keys off.
	type proj struct{ name, marker, content string }

	tests := []struct {
		name         string
		projects     []proj
		wantContains []string
		wantAbsent   []string
		wantNoKey    bool
	}{
		{
			name:         "go only emits go globs",
			projects:     []proj{{"api", "go.mod", "module example.com/api\n"}},
			wantContains: []string{"projects/**/*_test.go", "projects/**/*_mock.go", "projects/**/testdata/**"},
			wantAbsent:   []string{"target/**", "__pycache__", "bin/**", "obj/**"},
		},
		{
			// Regression: a non-Go repo must never inherit Go exclusion globs.
			name:         "python only emits python globs and no go globs",
			projects:     []proj{{"svc", "requirements.txt", "flask\n"}},
			wantContains: []string{"projects/**/__pycache__/**", "projects/**/*.pyc"},
			wantAbsent:   []string{"*_test.go", "*_mock.go", "testdata/**", "target/**"},
		},
		{
			name:         "java only emits target glob and no go globs",
			projects:     []proj{{"svc", "pom.xml", "<project></project>"}},
			wantContains: []string{"projects/**/target/**"},
			wantAbsent:   []string{"*_test.go", "__pycache__"},
		},
		{
			name:         "dotnet only emits bin and obj globs",
			projects:     []proj{{"svc", "app.csproj", "<Project></Project>"}},
			wantContains: []string{"projects/**/bin/**", "projects/**/obj/**"},
			wantAbsent:   []string{"*_test.go", "target/**"},
		},
		{
			name: "mixed go and java unions both groups",
			projects: []proj{
				{"api", "go.mod", "module example.com/api\n"},
				{"svc", "pom.xml", "<project></project>"},
			},
			wantContains: []string{"projects/**/*_test.go", "projects/**/target/**"},
		},
		{
			name:      "unknown language omits the exclusions key",
			projects:  []proj{{"misc", "README.md", "# misc\n"}},
			wantNoKey: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			withStubbedOriginRemote(t, "")
			names := make([]string, 0, len(tt.projects))
			for _, p := range tt.projects {
				mkProject(t, root, p.name, p.marker, p.content)
				names = append(names, p.name)
			}

			if err := newSonarGen(t, root, names).Generate(root); err != nil {
				t.Fatalf("Generate: %v", err)
			}
			content := readFileStr(t, filepath.Join(root, sonarPropertiesFile))

			if tt.wantNoKey && strings.Contains(content, "sonar.exclusions") {
				t.Errorf("expected no sonar.exclusions key, got:\n%s", content)
			}
			for _, want := range tt.wantContains {
				assertContains(t, content, want)
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(content, absent) {
					t.Errorf("exclusions unexpectedly contained %q:\n%s", absent, content)
				}
			}
		})
	}
}

func TestSonarGeneratorCreate_NoRemoteFallsBackToDirName(t *testing.T) {
	root := t.TempDir()
	withStubbedOriginRemote(t, "")
	mkProject(t, root, "api", "go.mod", "module example.com/api\n")

	if err := newSonarGen(t, root, []string{"api"}).Generate(root); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	content := readFileStr(t, filepath.Join(root, sonarPropertiesFile))
	assertContains(t, content, "sonar.projectKey="+filepath.Base(root)+"\n")
}

func TestSonarGeneratorCreate_NoGoProjectsOmitsCoverage(t *testing.T) {
	root := t.TempDir()
	withStubbedOriginRemote(t, "")
	mkProject(t, root, "svc", "pom.xml", "<project></project>")

	if err := newSonarGen(t, root, []string{"svc"}).Generate(root); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	content := readFileStr(t, filepath.Join(root, sonarPropertiesFile))
	if strings.Contains(content, "sonar.go.coverage.reportPaths") {
		t.Error("coverage key should be omitted when no Go projects exist")
	}
}

func TestTsCoveragePaths(t *testing.T) {
	tests := []struct {
		name     string
		projects []struct{ name, marker, content string }
		wantKey  bool
		wantPath string
	}{
		{
			name: "single pnpm project emits lcov path",
			projects: []struct{ name, marker, content string }{
				{"ui", "pnpm-lock.yaml", ""},
			},
			wantKey:  true,
			wantPath: "artifacts/projects/ui/test-results/lcov.info",
		},
		{
			name: "two pnpm projects comma-join paths",
			projects: []struct{ name, marker, content string }{
				{"ui", "pnpm-lock.yaml", ""},
				{"admin", "package.json", "{}"},
			},
			wantKey:  true,
			wantPath: "artifacts/projects/ui/test-results/lcov.info,artifacts/projects/admin/test-results/lcov.info",
		},
		{
			name: "no pnpm project omits the key",
			projects: []struct{ name, marker, content string }{
				{"api", "go.mod", "module x\n"},
			},
			wantKey: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			withStubbedOriginRemote(t, "")
			names := make([]string, 0, len(tt.projects))
			for _, p := range tt.projects {
				mkProject(t, root, p.name, p.marker, p.content)
				names = append(names, p.name)
			}

			if err := newSonarGen(t, root, names).Generate(root); err != nil {
				t.Fatalf("Generate: %v", err)
			}
			content := readFileStr(t, filepath.Join(root, sonarPropertiesFile))

			if !tt.wantKey {
				if strings.Contains(content, "sonar.javascript.lcov.reportPaths") {
					t.Errorf("expected no sonar.javascript.lcov.reportPaths key, got:\n%s", content)
				}
				return
			}
			assertContains(t, content, "sonar.javascript.lcov.reportPaths="+tt.wantPath)
		})
	}
}

func TestSonarGeneratorCreate_PnpmProjectEmitsExclusionsAndCoverage(t *testing.T) {
	root := t.TempDir()
	withStubbedOriginRemote(t, "https://github.com/duplicateguid/golem.git")
	mkProject(t, root, "ui", "pnpm-lock.yaml", "")

	if err := newSonarGen(t, root, []string{"ui"}).Generate(root); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	content := readFileStr(t, filepath.Join(root, sonarPropertiesFile))
	assertContains(t, content, "projects/**/node_modules/**")
	assertContains(t, content, "projects/**/dist/**")
	assertContains(t, content, "projects/**/coverage/**")
	assertContains(t, content, "sonar.javascript.lcov.reportPaths=artifacts/projects/ui/test-results/lcov.info")
	if strings.Contains(content, "sonar.go.coverage.reportPaths") {
		t.Error("go coverage key should be omitted for pnpm-only repo")
	}
}

func TestSonarGeneratorMerge_PreservesExistingAppendsMissing(t *testing.T) {
	root := t.TempDir()
	withStubbedOriginRemote(t, "https://github.com/duplicateguid/golem")
	mkProject(t, root, "api", "go.mod", "module example.com/api\n")

	existing := `# My custom header
sonar.projectKey=custom:key
sonar.sources=projects/old
sonar.exclusions=\
  projects/**/legacy/**,\
  projects/**/*_test.go
sonar.custom.flag=keepme
`
	path := filepath.Join(root, sonarPropertiesFile)
	if err := os.WriteFile(path, []byte(existing), 0644); err != nil {
		t.Fatal(err)
	}

	if err := newSonarGen(t, root, []string{"api"}).Generate(root); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	content := readFileStr(t, path)
	// Everything already in the file is preserved verbatim, including managed
	// keys the user has customised.
	assertContains(t, content, "# My custom header")
	assertContains(t, content, "sonar.projectKey=custom:key")
	assertContains(t, content, "sonar.custom.flag=keepme")
	assertContains(t, content, "sonar.sources=projects/old")
	assertContains(t, content, "projects/**/legacy/**")
	if strings.Contains(content, "sonar.sources=projects/api") {
		t.Error("existing sonar.sources must not be overwritten")
	}
	// Managed keys that were missing are appended in a golem:generated section.
	assertContains(t, content, "# golem:generated "+sonarSectionName)
	assertContains(t, content, "sonar.tests=projects/api")
	assertContains(t, content, "sonar.go.coverage.reportPaths=artifacts/projects/api/test-results/*coverage.out")
}

func TestSonarGeneratorMerge_FullyConfiguredFileIsNoOp(t *testing.T) {
	root := t.TempDir()
	withStubbedOriginRemote(t, "https://github.com/duplicateguid/golem")
	mkProject(t, root, "api", "go.mod", "module example.com/api\n")
	mkProject(t, root, "svc", "pom.xml", "<project></project>")

	existing := `sonar.sources=projects/svc,projects/api
sonar.tests=projects/svc/src/test,projects/api
sonar.exclusions=\
  projects/svc/src/test/**/*,\
  # Exclude generated classes
  projects/**/*_test.go,\
  projects/**/*_mock.go
sonar.go.coverage.reportPaths=artifacts/agent/test-results/*coverage.out
sonar.projectKey=acme:custom
`
	path := filepath.Join(root, sonarPropertiesFile)
	if err := os.WriteFile(path, []byte(existing), 0644); err != nil {
		t.Fatal(err)
	}

	if err := newSonarGen(t, root, []string{"svc", "api"}).Generate(root); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	got := readFileStr(t, path)
	if got != existing {
		t.Errorf("a fully-configured file must be left unchanged.\n--- got ---\n%s\n--- want ---\n%s", got, existing)
	}
}

func TestSonarGeneratorSkipWhenNotConfirmed(t *testing.T) {
	root := t.TempDir()
	mkProject(t, root, "api", "go.mod", "module example.com/api\n")
	ctx := &WizardContext{Root: root, Projects: []string{"api"}, Mapping: make(ArtifactMapping)}
	g := NewSonarGenerator(ctx) // not confirmed

	if err := g.Generate(root); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if FileExists(filepath.Join(root, sonarPropertiesFile)) {
		t.Error("file should not be created when generator is not confirmed")
	}
}

func TestRepoFromRemote(t *testing.T) {
	tests := map[string]string{
		"https://github.com/duplicateguid/golem.git": "golem",
		"https://github.com/duplicateguid/golem":     "golem",
		"git@github.com:duplicateguid/golem.git":     "golem",
		"git@github.com:duplicateguid/golem":         "golem",
		"":                                           "",
	}
	for in, want := range tests {
		if got := repoFromRemote(in); got != want {
			t.Errorf("repoFromRemote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOwnerFromRemote(t *testing.T) {
	const owner = "acme"
	tests := []struct {
		name   string
		remote string
		want   string
	}{
		{name: "https", remote: "https://github.com/acme/app.git", want: owner},
		{name: "https trailing slash", remote: "https://github.com/acme/app.git/", want: owner},
		{name: "scp", remote: "git@github.com:acme/app.git", want: owner},
		{name: "ssh URL with port", remote: "ssh://git@github.com:22/acme/app", want: owner},
		{name: "nested group", remote: "https://gitlab.example.com/top/acme/app", want: owner},
		{name: "no remote", remote: ""},
		{name: "repository at host root", remote: "https://example.com/app.git"},
		{name: "scp without owner", remote: "git@example.com:app.git"},
		{name: "local path", remote: "/srv/git/app.git"},
		{name: "relative path", remote: "../mirrors/app"},
		{name: "file URL", remote: "file:///srv/git/app.git"},
		{name: "bare name", remote: "app"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ownerFromRemote(tt.remote); got != tt.want {
				t.Errorf("ownerFromRemote(%q) = %q, want %q", tt.remote, got, tt.want)
			}
		})
	}
}

func TestDeriveProjectKey(t *testing.T) {
	const root = "/work/checkout"
	tests := []struct {
		name   string
		remote string
		want   string
	}{
		{name: "owner and repository", remote: "git@github.com:acme/app.git", want: "acme:app"},
		{name: "remote without owner", remote: "/srv/git/app.git", want: "app"},
		{name: "no remote", remote: "", want: "checkout"},
		{name: "unparseable remote", remote: "app", want: "checkout"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withStubbedOriginRemote(t, tt.remote)
			g := NewSonarGenerator(&WizardContext{})
			if got := g.deriveProjectKey(root); got != tt.want {
				t.Errorf("deriveProjectKey(%q) with remote %q = %q, want %q", root, tt.remote, got, tt.want)
			}
		})
	}
}
