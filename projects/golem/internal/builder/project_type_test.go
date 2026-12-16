package builder

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --- Go detection tests ---

func TestDetectGoProjectType_Executable(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	pt, reason := DetectGoProjectType(tmp)
	if pt != ProjectTypeExecutable {
		t.Errorf("expected executable, got %s (reason: %s)", pt, reason)
	}
}

func TestDetectGoProjectType_Library(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "mylib.go"), []byte("package mylib\n\nfunc Hello() string { return \"hi\" }\n"), 0644); err != nil {
		t.Fatal(err)
	}

	pt, reason := DetectGoProjectType(tmp)
	if pt != ProjectTypeLibrary {
		t.Errorf("expected library, got %s (reason: %s)", pt, reason)
	}
}

func TestDetectGoProjectType_NoGoFiles(t *testing.T) {
	tmp := t.TempDir()

	pt, reason := DetectGoProjectType(tmp)
	if pt != ProjectTypeLibrary {
		t.Errorf("expected library (no files), got %s (reason: %s)", pt, reason)
	}
}

func TestDetectGoProjectType_CommentBeforePackage(t *testing.T) {
	tmp := t.TempDir()
	content := "// Package main is the entry point.\npackage main\n\nfunc main() {}\n"
	if err := os.WriteFile(filepath.Join(tmp, "main.go"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	pt, reason := DetectGoProjectType(tmp)
	if pt != ProjectTypeExecutable {
		t.Errorf("expected executable with leading comment, got %s (reason: %s)", pt, reason)
	}
}

func TestDetectGoProjectType_CmdSubdirectory(t *testing.T) {
	tmp := t.TempDir()
	cmdDir := filepath.Join(tmp, "cmd")
	if err := os.MkdirAll(cmdDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cmdDir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	pt, reason := DetectGoProjectType(tmp)
	if pt != ProjectTypeExecutable {
		t.Errorf("expected executable (cmd/main.go), got %s (reason: %s)", pt, reason)
	}
}

func TestDetectGoProjectType_CmdSubdirectoryNoMainPackage(t *testing.T) {
	tmp := t.TempDir()
	cmdDir := filepath.Join(tmp, "cmd")
	if err := os.MkdirAll(cmdDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cmdDir, "helper.go"), []byte("package cmd\n\nfunc Run() {}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	pt, _ := DetectGoProjectType(tmp)
	if pt != ProjectTypeLibrary {
		t.Errorf("expected library (cmd/ has no main package), got %s", pt)
	}
}

func TestDetectGoBuildPackageType(t *testing.T) {
	const mainSrc = "package main\n\nfunc main() {}\n"
	const libSrc = "package cli\n\nfunc Run() {}\n"
	const goModSrc = "module example.com/app\n\ngo 1.22\n"
	tests := []struct {
		name         string
		files        map[string]string
		buildPackage string
		wantType     ProjectType
		wantErr      string
	}{
		{name: "empty falls back to root detection", files: map[string]string{"main.go": mainSrc}, wantType: ProjectTypeExecutable},
		{name: "dot falls back to root detection", files: map[string]string{"lib.go": libSrc}, buildPackage: ".", wantType: ProjectTypeLibrary},
		{name: "dot slash falls back to root detection", files: map[string]string{"main.go": mainSrc}, buildPackage: "./", wantType: ProjectTypeExecutable},
		{
			name:         "cmd name layout is executable",
			files:        map[string]string{"cmd/kit-lens/main.go": mainSrc, "internal/cli/cli.go": libSrc},
			buildPackage: "./cmd/kit-lens",
			wantType:     ProjectTypeExecutable,
		},
		{
			name:         "trailing slash is tolerated",
			files:        map[string]string{"cmd/app/main.go": mainSrc},
			buildPackage: "./cmd/app/",
			wantType:     ProjectTypeExecutable,
		},
		{
			name:         "non-main build package fails loudly",
			files:        map[string]string{"cmd/app/main.go": mainSrc, "internal/cli/cli.go": libSrc},
			buildPackage: "./internal/cli",
			wantErr:      "--build-package ./internal/cli cannot produce a binary",
		},
		{
			name:         "missing build package directory fails loudly",
			files:        map[string]string{"main.go": mainSrc},
			buildPackage: "./cmd/missing",
			wantErr:      "no Go files found",
		},
		{name: "main go file is executable", files: map[string]string{"main.go": mainSrc}, buildPackage: "./main.go", wantType: ProjectTypeExecutable},
		{name: "nested main go file is executable", files: map[string]string{"cmd/main.go": mainSrc}, buildPackage: "./cmd/main.go", wantType: ProjectTypeExecutable},
		{name: "non-main go file fails loudly", files: map[string]string{"lib.go": libSrc}, buildPackage: "./lib.go", wantErr: "no package main in lib.go"},
		{name: "missing go file fails loudly", files: map[string]string{"main.go": mainSrc}, buildPackage: "./missing.go", wantErr: "no package main in missing.go"},
		{
			name:         "module import path to main package is executable",
			files:        map[string]string{"go.mod": goModSrc, "cmd/app/main.go": mainSrc},
			buildPackage: "example.com/app/cmd/app",
			wantType:     ProjectTypeExecutable,
		},
		{
			name:         "module root import path falls back to root detection",
			files:        map[string]string{"go.mod": goModSrc, "main.go": mainSrc},
			buildPackage: "example.com/app",
			wantType:     ProjectTypeExecutable,
		},
		{
			name:         "module import path to non-main package fails loudly",
			files:        map[string]string{"go.mod": goModSrc, "internal/cli/cli.go": libSrc},
			buildPackage: "example.com/app/internal/cli",
			wantErr:      "--build-package example.com/app/internal/cli cannot produce a binary",
		},
		{
			name:         "sibling module prefix is not treated as in-module",
			files:        map[string]string{"go.mod": goModSrc, "main.go": mainSrc},
			buildPackage: "example.com/application/cmd",
			wantErr:      "cannot be inspected",
		},
		{name: "foreign import path requires explicit type", files: map[string]string{"go.mod": goModSrc, "main.go": mainSrc}, buildPackage: "other.org/tool/cmd/tool", wantErr: "cannot be inspected"},
		{name: "import path without go.mod requires explicit type", files: map[string]string{"main.go": mainSrc}, buildPackage: "example.com/app/cmd/app", wantErr: "cannot be inspected"},
		{name: "pattern requires explicit type", files: map[string]string{"cmd/app/main.go": mainSrc}, buildPackage: "./cmd/...", wantErr: "cannot be inspected"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			writeTestFiles(t, tmp, tt.files)

			pt, reason, err := DetectGoBuildPackageType(tmp, tt.buildPackage)
			if tt.wantErr != "" {
				assertBuildPackageErr(t, err, tt.wantErr)
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if pt != tt.wantType {
				t.Errorf("type = %s, want %s (reason: %s)", pt, tt.wantType, reason)
			}
		})
	}
}

// writeTestFiles writes each slash-separated relative path under root.
func writeTestFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// assertBuildPackageErr checks a detection error names the cause and points
// at the --type library escape hatch.
func assertBuildPackageErr(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", want)
	}
	if !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "--type library") {
		t.Fatalf("error %q should contain %q and mention --type library", err, want)
	}
}

// --- Java detection tests ---

func TestDetectJavaProjectType_Jar(t *testing.T) {
	tmp := t.TempDir()
	pomXML := `<project><packaging>jar</packaging></project>`
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte(pomXML), 0644); err != nil {
		t.Fatal(err)
	}

	pt, reason := DetectJavaProjectType(tmp)
	if pt != ProjectTypeLibrary {
		t.Errorf("expected library for jar packaging, got %s (reason: %s)", pt, reason)
	}
}

func TestDetectJavaProjectType_Pom(t *testing.T) {
	tmp := t.TempDir()
	pomXML := `<project><packaging>pom</packaging></project>`
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte(pomXML), 0644); err != nil {
		t.Fatal(err)
	}

	pt, reason := DetectJavaProjectType(tmp)
	if pt != ProjectTypeLibrary {
		t.Errorf("expected library for pom packaging, got %s (reason: %s)", pt, reason)
	}
}

func TestDetectJavaProjectType_War(t *testing.T) {
	tmp := t.TempDir()
	pomXML := `<project><packaging>war</packaging></project>`
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte(pomXML), 0644); err != nil {
		t.Fatal(err)
	}

	pt, reason := DetectJavaProjectType(tmp)
	if pt != ProjectTypeExecutable {
		t.Errorf("expected executable for war packaging, got %s (reason: %s)", pt, reason)
	}
}

func TestDetectJavaProjectType_NoPackaging(t *testing.T) {
	tmp := t.TempDir()
	pomXML := `<project><groupId>com.example</groupId></project>`
	if err := os.WriteFile(filepath.Join(tmp, "pom.xml"), []byte(pomXML), 0644); err != nil {
		t.Fatal(err)
	}

	pt, reason := DetectJavaProjectType(tmp)
	if pt != ProjectTypeLibrary {
		t.Errorf("expected library when packaging absent, got %s (reason: %s)", pt, reason)
	}
}

func TestDetectJavaProjectType_NoPomXml(t *testing.T) {
	tmp := t.TempDir()

	pt, reason := DetectJavaProjectType(tmp)
	if pt != ProjectTypeExecutable {
		t.Errorf("expected executable (no pom.xml), got %s (reason: %s)", pt, reason)
	}
}

// --- .NET detection tests ---

func TestDetectDotnetProjectType_Exe(t *testing.T) {
	tmp := t.TempDir()
	csproj := `<Project><PropertyGroup><OutputType>Exe</OutputType></PropertyGroup></Project>`
	if err := os.WriteFile(filepath.Join(tmp, "MyApp.csproj"), []byte(csproj), 0644); err != nil {
		t.Fatal(err)
	}

	pt, reason := DetectDotnetProjectType(tmp)
	if pt != ProjectTypeExecutable {
		t.Errorf("expected executable for Exe OutputType, got %s (reason: %s)", pt, reason)
	}
}

func TestDetectDotnetProjectType_Library(t *testing.T) {
	tmp := t.TempDir()
	csproj := `<Project><PropertyGroup><OutputType>Library</OutputType></PropertyGroup></Project>`
	if err := os.WriteFile(filepath.Join(tmp, "MyLib.csproj"), []byte(csproj), 0644); err != nil {
		t.Fatal(err)
	}

	pt, reason := DetectDotnetProjectType(tmp)
	if pt != ProjectTypeLibrary {
		t.Errorf("expected library for Library OutputType, got %s (reason: %s)", pt, reason)
	}
}

func TestDetectDotnetProjectType_NoOutputType(t *testing.T) {
	tmp := t.TempDir()
	csproj := `<Project><PropertyGroup><TargetFramework>net8.0</TargetFramework></PropertyGroup></Project>`
	if err := os.WriteFile(filepath.Join(tmp, "MyLib.csproj"), []byte(csproj), 0644); err != nil {
		t.Fatal(err)
	}

	pt, reason := DetectDotnetProjectType(tmp)
	if pt != ProjectTypeLibrary {
		t.Errorf("expected library when OutputType absent, got %s (reason: %s)", pt, reason)
	}
}

func TestDetectDotnetProjectType_NoCsprojFiles(t *testing.T) {
	tmp := t.TempDir()

	pt, reason := DetectDotnetProjectType(tmp)
	if pt != ProjectTypeLibrary {
		t.Errorf("expected library (no csproj), got %s (reason: %s)", pt, reason)
	}
}

func TestDetectDotnetProjectType_WinExe(t *testing.T) {
	tmp := t.TempDir()
	csproj := `<Project><PropertyGroup><OutputType>WinExe</OutputType></PropertyGroup></Project>`
	if err := os.WriteFile(filepath.Join(tmp, "MyApp.csproj"), []byte(csproj), 0644); err != nil {
		t.Fatal(err)
	}

	pt, reason := DetectDotnetProjectType(tmp)
	if pt != ProjectTypeExecutable {
		t.Errorf("expected executable for WinExe OutputType, got %s (reason: %s)", pt, reason)
	}
}

// --- Convention default tests ---

func TestResolveProjectDir_Convention(t *testing.T) {
	got := ResolveProjectDir("myapp", "")
	expected := filepath.Join("projects", "myapp")
	if got != expected {
		t.Errorf("expected %q, got %q", expected, got)
	}
}

func TestResolveProjectDir_ExplicitOverride(t *testing.T) {
	got := ResolveProjectDir("myapp", "/explicit/path")
	if got != "/explicit/path" {
		t.Errorf("expected /explicit/path, got %q", got)
	}
}

func TestResolveGoBinaryName_Convention(t *testing.T) {
	got := ResolveGoBinaryName("myapp", "")
	if got != "myapp" {
		t.Errorf("expected myapp, got %q", got)
	}
}

func TestResolveGoBinaryName_ExplicitOverride(t *testing.T) {
	got := ResolveGoBinaryName("myapp", "custom-name")
	if got != "custom-name" {
		t.Errorf("expected custom-name, got %q", got)
	}
}

func TestResolveGoArtifactDir_Convention(t *testing.T) {
	got := ResolveGoArtifactDir("myapp", "")
	expected := filepath.Join("artifacts", "projects", "myapp")
	if got != expected {
		t.Errorf("expected %q, got %q", expected, got)
	}
}

func TestResolveGoArtifactDir_ExplicitOverride(t *testing.T) {
	got := ResolveGoArtifactDir("myapp", "/custom/artifacts")
	if got != "/custom/artifacts" {
		t.Errorf("expected /custom/artifacts, got %q", got)
	}
}

// --- Python build-system detection tests ---

func TestDetectPythonBuildSystem(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  PythonBuildSystem
	}{
		{
			name:  "uv lock wins",
			files: map[string]string{"uv.lock": "", "pyproject.toml": "[project]\n"},
			want:  PythonBuildUv,
		},
		{
			name:  "poetry table",
			files: map[string]string{"pyproject.toml": "[tool.poetry]\nname='x'\n"},
			want:  PythonBuildPoetry,
		},
		{
			name:  "poetry lock",
			files: map[string]string{"poetry.lock": ""},
			want:  PythonBuildPoetry,
		},
		{
			name:  "requirements",
			files: map[string]string{"requirements.txt": "requests\n"},
			want:  PythonBuildRequirements,
		},
		{
			name:  "bare pep621 pyproject",
			files: map[string]string{"pyproject.toml": "[project]\nname='x'\n"},
			want:  PythonBuildAuto,
		},
		{
			name:  "no markers",
			files: map[string]string{},
			want:  PythonBuildAuto,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			for name, content := range tt.files {
				if err := os.WriteFile(filepath.Join(tmp, name), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			got, reason := DetectPythonBuildSystem(tmp)
			if got != tt.want {
				t.Errorf("DetectPythonBuildSystem() = %q (%s), want %q", got, reason, tt.want)
			}
		})
	}
}

func TestFileContains(t *testing.T) {
	tmp := t.TempDir()
	existing := filepath.Join(tmp, "file.txt")
	if err := os.WriteFile(existing, []byte("hello [tool.poetry] world"), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		path   string
		substr string
		want   bool
	}{
		{name: "match", path: existing, substr: "[tool.poetry]", want: true},
		{name: "no match", path: existing, substr: "[tool.uv]", want: false},
		{name: "empty substring matches readable file", path: existing, substr: "", want: true},
		{name: "missing path with non-empty substring", path: filepath.Join(tmp, "missing.txt"), substr: "x", want: false},
		{name: "missing path with empty substring", path: filepath.Join(tmp, "missing.txt"), substr: "", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fileContains(tt.path, tt.substr); got != tt.want {
				t.Errorf("fileContains(%q, %q) = %v, want %v", tt.path, tt.substr, got, tt.want)
			}
		})
	}
}

func TestStreamContains_ReadErrorSemantics(t *testing.T) {
	needle := []byte("[tool.poetry]")
	tests := []struct {
		name string
		r    io.Reader
		want bool
	}{
		{
			name: "non EOF error with matching data returns false",
			r:    errWithDataReader{data: append([]byte("prefix "), needle...), err: errors.New("boom")},
			want: false,
		},
		{
			name: "EOF with matching data returns true",
			r:    errWithDataReader{data: append([]byte("prefix "), needle...), err: io.EOF},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := streamContains(tt.r, needle); got != tt.want {
				t.Errorf("streamContains() = %v, want %v", got, tt.want)
			}
		})
	}
}

type errWithDataReader struct {
	data []byte
	err  error
}

func (r errWithDataReader) Read(p []byte) (int, error) {
	return copy(p, r.data), r.err
}

func TestFileContains_LargeFile(t *testing.T) {
	const chunkSize = 32 * 1024
	needle := "[tool.poetry]"

	tests := []struct {
		name   string
		prefix int    // bytes of filler written before the marker
		marker string // written into the file at the given offset
		suffix int    // bytes of filler written after the marker
		want   bool
	}{
		{name: "at very start", prefix: 0, marker: needle, suffix: 5000, want: true},
		{name: "beyond first chunk", prefix: 40000, marker: needle, suffix: 5000, want: true},
		{name: "straddles chunk boundary", prefix: chunkSize - len(needle)/2, marker: needle, suffix: 5000, want: true},
		{name: "ends at chunk boundary", prefix: chunkSize - len(needle), marker: needle, suffix: 5000, want: true},
		{name: "starts at chunk boundary", prefix: chunkSize, marker: needle, suffix: 5000, want: true},
		{name: "at very end", prefix: 40000, marker: needle, suffix: 0, want: true},
		{name: "absent from large file", prefix: 40000, marker: "[tool.uv]", suffix: 5000, want: false},
		{name: "smaller than one chunk", prefix: 16, marker: needle, suffix: 16, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := strings.Repeat("a", tt.prefix) + tt.marker + strings.Repeat("b", tt.suffix)
			path := filepath.Join(t.TempDir(), "large.txt")
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := fileContains(path, needle); got != tt.want {
				t.Errorf("fileContains(large, %q) = %v, want %v", needle, got, tt.want)
			}
		})
	}
}
