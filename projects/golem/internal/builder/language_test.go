package builder

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestDetectProjectLanguage(t *testing.T) {
	tests := []struct {
		name  string
		files map[string]string
		want  BuildLanguage
	}{
		{
			name:  "go module",
			files: map[string]string{"go.mod": "module example.com/api\n"},
			want:  LanguageGo,
		},
		{
			name:  "java maven",
			files: map[string]string{"pom.xml": "<project></project>"},
			want:  LanguageJava,
		},
		{
			name:  "dotnet root sln",
			files: map[string]string{"App.sln": ""},
			want:  LanguageDotnet,
		},
		{
			name:  "dotnet root csproj",
			files: map[string]string{"App.csproj": "<Project></Project>"},
			want:  LanguageDotnet,
		},
		{
			name:  "dotnet nested csproj under root sln",
			files: map[string]string{"App.sln": "", "src/App/App.csproj": "<Project></Project>"},
			want:  LanguageDotnet,
		},
		{
			name:  "dotnet nested csproj only",
			files: map[string]string{"src/App/App.csproj": "<Project></Project>"},
			want:  LanguageDotnet,
		},
		{
			name:  "python pyproject",
			files: map[string]string{"pyproject.toml": "[project]\nname='svc'\n"},
			want:  LanguagePython,
		},
		{
			name:  "python requirements",
			files: map[string]string{"requirements.txt": "requests\n"},
			want:  LanguagePython,
		},
		{
			name:  "blood package",
			files: map[string]string{"package.blood": "Package {}\n"},
			want:  LanguageBlood,
		},
		{
			name:  "blood workspace",
			files: map[string]string{"workspace.blood": "Workspace {}\n"},
			want:  LanguageBlood,
		},
		{
			name:  "blood takes precedence over python and pnpm markers",
			files: map[string]string{"package.blood": "Package {}\n", "requirements.txt": "requests\n", "package.json": "{}"},
			want:  LanguageBlood,
		},
		{
			name:  "dotnet takes precedence over blood",
			files: map[string]string{"App.sln": "", "package.blood": "Package {}\n"},
			want:  LanguageDotnet,
		},
		{
			name:  "unknown empty dir",
			files: map[string]string{},
			want:  LanguageUnknown,
		},
		{
			name:  "csproj only in skipped dir is ignored",
			files: map[string]string{"obj/Generated/App.csproj": "<Project></Project>"},
			want:  LanguageUnknown,
		},
		{
			name:  "go takes precedence over python markers",
			files: map[string]string{"go.mod": "module x\n", "requirements.txt": "requests\n"},
			want:  LanguageGo,
		},
		// pnpm detection — checked last so compiled projects embedding a frontend
		// (e.g. Go + embedded Vite output) still resolve as Go, not pnpm.
		{
			name:  "pnpm lockfile only",
			files: map[string]string{"pnpm-lock.yaml": "lockfileVersion: '9.0'\n"},
			want:  LanguagePnpm,
		},
		{
			name: "pnpm lockfile and package.json",
			files: map[string]string{
				"pnpm-lock.yaml": "lockfileVersion: '9.0'\n",
				"package.json":   `{"name":"app"}`,
			},
			want: LanguagePnpm,
		},
		{
			// package.json alone (no lockfile) still resolves as pnpm — the project
			// is clearly Node-based even if the lockfile is absent or gitignored.
			name:  "package.json alone without lockfile",
			files: map[string]string{"package.json": `{"name":"app"}`},
			want:  LanguagePnpm,
		},
		{
			// A Go service that embeds a Vite frontend has both go.mod and
			// pnpm-lock.yaml; Go wins because compiled languages are checked first.
			name: "go takes precedence over pnpm lockfile",
			files: map[string]string{
				"go.mod":         "module example.com/svc\n",
				"pnpm-lock.yaml": "lockfileVersion: '9.0'\n",
				"package.json":   `{"name":"ui"}`,
			},
			want: LanguageGo,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for rel, content := range tt.files {
				writeFile(t, filepath.Join(dir, rel), content)
			}
			got, reason := DetectProjectLanguage(dir)
			if got != tt.want {
				t.Errorf("DetectProjectLanguage() = %q (%s), want %q", got, reason, tt.want)
			}
		})
	}
}

func TestDetectProjectLanguage_MissingDir(t *testing.T) {
	got, _ := DetectProjectLanguage(filepath.Join(t.TempDir(), "does-not-exist"))
	if got != LanguageUnknown {
		t.Errorf("DetectProjectLanguage() = %q, want unknown for missing dir", got)
	}
}
