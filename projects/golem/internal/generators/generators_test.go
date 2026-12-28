package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// ---------- WizardContext tests ----------

func TestNewWizardContext(t *testing.T) {
	tempDir := t.TempDir()
	mkdirs(t,
		filepath.Join(tempDir, "projects", "api"),
		filepath.Join(tempDir, "projects", "worker"),
		filepath.Join(tempDir, "images", "api-image"),
		filepath.Join(tempDir, "images", "infra-image"),
		filepath.Join(tempDir, "helm-charts", "my-chart"),
	)
	ctx := NewWizardContext(tempDir)
	assertSliceEqual(t, []string{"api", "worker"}, ctx.Projects, "projects")
	assertSliceEqual(t, []string{"api-image", "infra-image"}, ctx.Containers, "images")
	assertSliceEqual(t, []string{"my-chart"}, ctx.Charts, "charts")
}

func TestNewWizardContextEmpty(t *testing.T) {
	tempDir := t.TempDir()
	ctx := NewWizardContext(tempDir)
	if len(ctx.Projects) != 0 {
		t.Errorf("Expected no projects, got %v", ctx.Projects)
	}
	if len(ctx.Containers) != 0 {
		t.Errorf("Expected no containers, got %v", ctx.Containers)
	}
	if len(ctx.Charts) != 0 {
		t.Errorf("Expected no charts, got %v", ctx.Charts)
	}
}

// ---------- ParseMajorVersion tests ----------

func TestParseMajorVersion(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"4.8.0", "4"},
		{"5.0.0-alpha.1", "5"},
		{"10.2.3", "10"},
		{"1.0.0", "1"},
		{"dev", "dev"},
		{"", ""},
		{"3", "3"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := ParseMajorVersion(tt.input)
			if got != tt.want {
				t.Errorf("ParseMajorVersion(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// ---------- ArtifactMapping tests ----------

func TestArtifactMappingHasArtifacts(t *testing.T) {
	am := ArtifactMapping{}
	if am.HasArtifacts() {
		t.Error("Empty mapping should not have artifacts")
	}
	am["container1"] = []string{}
	if am.HasArtifacts() {
		t.Error("Mapping with empty slices should not have artifacts")
	}
	am["container1"] = []string{"project1"}
	if !am.HasArtifacts() {
		t.Error("Mapping with entries should have artifacts")
	}
}

func TestArtifactMappingAllProjects(t *testing.T) {
	am := ArtifactMapping{
		"container1": {"api", "worker"},
		"container2": {"api", "shared"},
	}
	projects := am.AllProjects()
	if len(projects) != 3 {
		t.Errorf("Expected 3 unique projects, got %d: %v", len(projects), projects)
	}
	for _, expected := range []string{"api", "worker", "shared"} {
		found := false
		for _, p := range projects {
			if p == expected {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Expected project %q in AllProjects result", expected)
		}
	}
}

// ---------- Helper function tests ----------

func TestDirExistsGenerator(t *testing.T) {
	dir := t.TempDir()
	if !DirExists(dir) {
		t.Error("DirExists should return true for existing directory")
	}
	if DirExists(filepath.Join(dir, "nonexistent")) {
		t.Error("DirExists should return false for nonexistent directory")
	}
}

func TestListSubdirs(t *testing.T) {
	dir := t.TempDir()
	mkdirs(t, filepath.Join(dir, "alpha"), filepath.Join(dir, "beta"))
	if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("hi"), 0644); err != nil {
		t.Fatal(err)
	}
	subs := listSubdirs(dir)
	assertSliceEqual(t, []string{"alpha", "beta"}, subs, "subdirs")
}

func TestListSubdirsNonexistent(t *testing.T) {
	subs := listSubdirs("/nonexistent/path")
	if subs != nil {
		t.Errorf("Expected nil for nonexistent dir, got %v", subs)
	}
}

func TestRenderTemplate(t *testing.T) {
	tmpl := `Hello {{.Name}}, items: {{join .Items ", "}}`
	data := struct {
		Name  string
		Items []string
	}{Name: "world", Items: []string{"a", "b", "c"}}
	result, err := RenderTemplate("test", tmpl, data)
	if err != nil {
		t.Fatalf("RenderTemplate failed: %v", err)
	}
	expected := "Hello world, items: a, b, c"
	if result != expected {
		t.Errorf("Expected %q, got %q", expected, result)
	}
}

func TestRenderTemplateInvalid(t *testing.T) {
	_, err := RenderTemplate("bad", "{{.Invalid", nil)
	if err == nil {
		t.Error("Expected error for invalid template")
	}
}

func TestWriteFileWithPromptCreatesNew(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "subdir", "file.txt")
	err := WriteFileWithPrompt(path, "hello world")
	if err != nil {
		t.Fatalf("WriteFileWithPrompt failed: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("Failed to read created file: %v", err)
	}
	if string(data) != "hello world" {
		t.Errorf("Expected hello world, got %q", string(data))
	}
}

// ---------- YAML merge helper tests ----------

func TestFindMappingValue(t *testing.T) {
	yamlStr := "tasks:\n  build:\n    cmds: []\nvars:\n  FOO: bar\n"
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(yamlStr), &doc); err != nil {
		t.Fatal(err)
	}
	root := doc.Content[0]
	tasks := findMappingValue(root, "tasks")
	if tasks == nil {
		t.Fatal("Expected to find tasks key")
	}
	vars := findMappingValue(root, "vars")
	if vars == nil {
		t.Fatal("Expected to find vars key")
	}
	nope := findMappingValue(root, "nonexistent")
	if nope != nil {
		t.Error("Expected nil for nonexistent key")
	}
}

func TestCollectMappingKeys(t *testing.T) {
	yamlStr := "build:\n  cmds: []\ntest:\n  cmds: []\ndeploy:\n  cmds: []\n"
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(yamlStr), &doc); err != nil {
		t.Fatal(err)
	}
	keys := collectMappingKeys(doc.Content[0])
	for _, expected := range []string{"build", "test", "deploy"} {
		if !keys[expected] {
			t.Errorf("Expected key %q", expected)
		}
	}
	if keys["nonexistent"] {
		t.Error("Should not have nonexistent key")
	}
}

// ---------- OutputSink tests ----------

func TestSetOutputRedirects(t *testing.T) {
	var buf strings.Builder
	SetOutput(&buf)
	defer ResetOutput()

	PrintInfo("hello from test")
	got := buf.String()
	if !strings.Contains(got, "hello from test") {
		t.Errorf("Expected output to contain 'hello from test', got %q", got)
	}
}

func TestResetOutputRestoresStdout(t *testing.T) {
	var buf strings.Builder
	SetOutput(&buf)
	ResetOutput()

	// After reset, output should go to os.Stdout (not buf)
	PrintInfo("after reset")
	if strings.Contains(buf.String(), "after reset") {
		t.Error("Output should not go to buf after ResetOutput()")
	}
}

func TestPrintStatusThroughSink(t *testing.T) {
	var buf strings.Builder
	SetOutput(&buf)
	defer ResetOutput()

	PrintStatus("file created")
	PrintSkip("file skipped")
	PrintWarn("warning msg")

	got := buf.String()
	if !strings.Contains(got, "file created") {
		t.Error("Expected 'file created' in output")
	}
	if !strings.Contains(got, "file skipped") {
		t.Error("Expected 'file skipped' in output")
	}
	if !strings.Contains(got, "warning msg") {
		t.Error("Expected 'warning msg' in output")
	}
}

// ---------- ConfirmOverwrite tests ----------

func TestConfirmOverwriteFileDoesNotExist(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nonexistent.txt")
	if !ConfirmOverwrite(path) {
		t.Error("ConfirmOverwrite should return true for non-existent file")
	}
}

func TestConfirmOverwriteAutoOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "existing.txt")
	if err := os.WriteFile(path, []byte("data"), 0644); err != nil {
		t.Fatal(err)
	}

	orig := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = orig }()

	if !ConfirmOverwrite(path) {
		t.Error("ConfirmOverwrite should return true when AutoOverwrite is set")
	}
}

func TestConfirmOverwriteAutoOverwriteFalseSkipped(t *testing.T) {
	// When file exists and AutoOverwrite is false, ConfirmOverwrite
	// attempts an interactive huh prompt that hangs in non-TTY environments.
	// This test documents the expected behavior without triggering the prompt.
	t.Skip("requires interactive TTY — tested via integration tests")
}

// ---------- WriteFileWithPrompt tests ----------

func TestWriteFileWithPromptAutoOverwrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.txt")
	if err := os.WriteFile(path, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}

	orig := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = orig }()

	if err := WriteFileWithPrompt(path, "new content"); err != nil {
		t.Fatal(err)
	}
	content := readFileStr(t, path)
	if content != "new content" {
		t.Errorf("expected 'new content', got %q", content)
	}
}

// ---------- Misc helper tests ----------

func TestContainsLine(t *testing.T) {
	tests := []struct {
		name string
		text string
		line string
		want bool
	}{
		{"found", "foo\nbar\nbaz", "bar", true},
		{"not found", "foo\nbar", "qux", false},
		{"with whitespace", "  artifacts/  \n", "artifacts/", true},
		{"empty text", "", "foo", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := containsLine(tt.text, tt.line)
			if got != tt.want {
				t.Errorf("containsLine(%q, %q) = %v, want %v", tt.text, tt.line, got, tt.want)
			}
		})
	}
}

func TestListWorkflowFiles(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"ci.yaml", "build.yml", "readme.md"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("test"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	mkdirs(t, filepath.Join(dir, "subdir"))
	files := listWorkflowFiles(dir)
	assertSliceEqual(t, []string{"build.yml", "ci.yaml"}, files, "workflow files")
}

func TestListWorkflowFilesNonexistent(t *testing.T) {
	files := listWorkflowFiles("/nonexistent/path")
	if files != nil {
		t.Errorf("expected nil for nonexistent dir, got %v", files)
	}
}

func TestIndentStr(t *testing.T) {
	tests := []struct {
		name  string
		n     int
		input string
		want  string
	}{
		{"basic", 2, "hello\nworld", "  hello\n  world"},
		{"empty lines preserved", 2, "hello\n\nworld", "  hello\n\n  world"},
		{"zero indent", 0, "hello", "hello"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := indentStr(tt.n, tt.input)
			if got != tt.want {
				t.Errorf("indentStr(%d, %q) = %q, want %q", tt.n, tt.input, got, tt.want)
			}
		})
	}
}

func TestArtifactMappingAllProjectsEmpty(t *testing.T) {
	am := ArtifactMapping{}
	projects := am.AllProjects()
	if len(projects) != 0 {
		t.Errorf("expected 0 projects, got %v", projects)
	}
}

func TestNewWizardContextWithWorkflows(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	mkdirs(t, wfDir)
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte("name: CI"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "build.yml"), []byte("name: Build"), 0644); err != nil {
		t.Fatal(err)
	}
	ctx := NewWizardContext(dir)
	if len(ctx.GHWorkflows) != 2 {
		t.Errorf("expected 2 workflows, got %v", ctx.GHWorkflows)
	}
}

func TestNewWizardContextWithDocs(t *testing.T) {
	dir := t.TempDir()
	mkdirs(t, filepath.Join(dir, "docs"))
	ctx := NewWizardContext(dir)
	if !ctx.HasDocs {
		t.Error("expected HasDocs=true")
	}
}

func TestWriteFileWithPromptCreatesDirectories(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a", "b", "c", "file.txt")
	if err := WriteFileWithPrompt(path, "nested content"); err != nil {
		t.Fatal(err)
	}
	content := readFileStr(t, path)
	if content != "nested content" {
		t.Errorf("expected 'nested content', got %q", content)
	}
}

func TestWriteFileWithPromptWriteError(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "file.txt")
	if err := os.MkdirAll(path, 0755); err != nil {
		t.Fatal(err)
	}

	orig := AutoOverwrite
	AutoOverwrite = true
	defer func() { AutoOverwrite = orig }()

	err := WriteFileWithPrompt(path, "content")
	if err == nil {
		t.Error("expected error when writing to a directory path")
	}
}

func mkdirs(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.MkdirAll(p, 0755); err != nil {
			t.Fatalf("Failed to create dir %s: %v", p, err)
		}
	}
}

func assertFileExists(t *testing.T, path string) {
	t.Helper()
	if !FileExists(path) {
		t.Errorf("Expected file to exist: %s", path)
	}
}

func assertContains(t *testing.T, content, substr string) {
	t.Helper()
	if !strings.Contains(content, substr) {
		t.Errorf("Expected content to contain %q, got:\n%s", substr, content)
	}
}

func assertNotContains(t *testing.T, content, substr string) {
	t.Helper()
	if strings.Contains(content, substr) {
		t.Errorf("Expected content NOT to contain %q, got:\n%s", substr, content)
	}
}

func assertSliceEqual(t *testing.T, expected, actual []string, label string) {
	t.Helper()
	if len(expected) != len(actual) {
		t.Errorf("%s: expected %v, got %v", label, expected, actual)
		return
	}
	for i := range expected {
		if expected[i] != actual[i] {
			t.Errorf("%s[%d]: expected %q, got %q", label, i, expected[i], actual[i])
		}
	}
}

func readFileStr(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("Failed to read %s: %v", path, err)
	}
	return string(data)
}

// ── RenderTemplate additional tests ────────────────────────────────────────
func TestRenderTemplateWithIndent(t *testing.T) {
	tmpl := `items:
{{indent 4 .Body}}`
	data := struct{ Body string }{Body: "line1\nline2\nline3"}
	result, err := RenderTemplate("indent-test", tmpl, data)
	if err != nil {
		t.Fatalf("RenderTemplate failed: %v", err)
	}
	assertContains(t, result, "    line1")
	assertContains(t, result, "    line2")
	assertContains(t, result, "    line3")
}

func TestRenderTemplateWithContains(t *testing.T) {
	tmpl := `{{if contains .Text "hello"}}found{{else}}not found{{end}}`
	data := struct{ Text string }{Text: "say hello world"}
	result, err := RenderTemplate("contains-test", tmpl, data)
	if err != nil {
		t.Fatalf("RenderTemplate failed: %v", err)
	}
	if result != "found" {
		t.Errorf("expected 'found', got %q", result)
	}
}

func TestRenderTemplateExecutionError(t *testing.T) {
	tmpl := `{{.NonExistentMethod}}`
	_, err := RenderTemplate("exec-err", tmpl, struct{}{})
	if err == nil {
		t.Error("expected error for invalid field access")
	}
}

func TestRenderTemplateEmptyData(t *testing.T) {
	tmpl := `static content only`
	result, err := RenderTemplate("static", tmpl, nil)
	if err != nil {
		t.Fatalf("RenderTemplate failed: %v", err)
	}
	if result != "static content only" {
		t.Errorf("expected 'static content only', got %q", result)
	}
}
