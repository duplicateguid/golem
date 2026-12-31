package build

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"udit.ca/golem/internal/builder"
)

func TestProjectsSkipReason(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(root string)
		wantSkip bool
	}{
		{
			name:     "absent projects dir skips",
			setup:    func(string) {},
			wantSkip: true,
		},
		{
			name:     "empty projects dir skips",
			setup:    func(root string) { os.MkdirAll(filepath.Join(root, "projects"), 0o755) },
			wantSkip: true,
		},
		{
			name:     "projects with a subdir does not skip",
			setup:    func(root string) { os.MkdirAll(filepath.Join(root, "projects", "api"), 0o755) },
			wantSkip: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			tt.setup(root)

			reason := projectsSkipReason(root)
			if got := reason != ""; got != tt.wantSkip {
				t.Fatalf("projectsSkipReason skip = %v (reason %q), want %v", got, reason, tt.wantSkip)
			}
		})
	}
}

func TestListProjectDirs(t *testing.T) {
	tests := []struct {
		name  string
		setup func(root string)
		want  []string
	}{
		{
			name:  "missing projects dir yields none",
			setup: func(string) {},
			want:  nil,
		},
		{
			name: "returns sorted subdir names and ignores files",
			setup: func(root string) {
				os.MkdirAll(filepath.Join(root, "projects", "worker"), 0o755)
				os.MkdirAll(filepath.Join(root, "projects", "api"), 0o755)
				os.WriteFile(filepath.Join(root, "projects", "README.md"), []byte("x"), 0o644)
			},
			want: []string{"api", "worker"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			tt.setup(root)

			got, err := listProjectDirs(root)
			if err != nil {
				t.Fatalf("listProjectDirs err = %v", err)
			}
			if len(got) == 0 && len(tt.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("listProjectDirs = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLanguageBuildCmd(t *testing.T) {
	tests := []struct {
		name    string
		lang    builder.BuildLanguage
		wantUse string
		wantErr bool
	}{
		{name: "go", lang: builder.LanguageGo, wantUse: "go"},
		{name: "java", lang: builder.LanguageJava, wantUse: "java"},
		{name: "dotnet", lang: builder.LanguageDotnet, wantUse: "dotnet"},
		{name: "python", lang: builder.LanguagePython, wantUse: "python"},
		{name: "pnpm", lang: builder.LanguagePnpm, wantUse: "pnpm"},
		{name: "blood", lang: builder.LanguageBlood, wantUse: "blood"},
		{name: "unknown errors", lang: builder.LanguageUnknown, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd, err := languageBuildCmd(tt.lang)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error for unrecognized language, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("languageBuildCmd err = %v", err)
			}
			if cmd == nil {
				t.Fatal("expected non-nil command")
			}
			if !strings.HasPrefix(cmd.Use, tt.wantUse) {
				t.Errorf("cmd.Use = %q, want prefix %q", cmd.Use, tt.wantUse)
			}
		})
	}
}

func TestBuildProjectsDefault(t *testing.T) {
	tests := []struct {
		name      string
		projects  []string
		buildErr  error
		wantBuilt []string
		wantErr   bool
	}{
		{
			name:      "builds every project in sorted order",
			projects:  []string{"worker", "api"},
			wantBuilt: []string{"api", "worker"},
		},
		{
			name:      "no projects builds nothing",
			projects:  nil,
			wantBuilt: nil,
		},
		{
			name:      "propagates build error and stops",
			projects:  []string{"api", "worker"},
			buildErr:  errors.New("boom"),
			wantBuilt: []string{"api"},
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for _, p := range tt.projects {
				os.MkdirAll(filepath.Join(root, "projects", p), 0o755)
			}

			var built []string
			orig := buildProjectByLangFn
			t.Cleanup(func() { buildProjectByLangFn = orig })
			buildProjectByLangFn = func(_, name string) error {
				built = append(built, name)
				return tt.buildErr
			}

			err := buildProjectsDefault(root)
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(built, tt.wantBuilt) {
				t.Errorf("built = %v, want %v", built, tt.wantBuilt)
			}
		})
	}
}

func TestRunBuildProjects_GracefulSkipWhenEmpty(t *testing.T) {
	root := t.TempDir() // no projects/ directory

	var builtinRan bool
	orig := buildProjectByLangFn
	t.Cleanup(func() { buildProjectByLangFn = orig })
	buildProjectByLangFn = func(_, _ string) error { builtinRan = true; return nil }

	if err := runBuildProjects(nil, root, false); err != nil {
		t.Fatalf("runBuildProjects err = %v; want graceful skip", err)
	}
	if builtinRan {
		t.Error("language-default build ran; expected a graceful skip")
	}
}

func TestRunBuildProjects_LanguageDefaultWhenNoOverride(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "projects", "api"), 0o755)
	// No taskfile → no build-projects override → language default runs.

	var built []string
	orig := buildProjectByLangFn
	t.Cleanup(func() { buildProjectByLangFn = orig })
	buildProjectByLangFn = func(_, name string) error { built = append(built, name); return nil }

	if err := runBuildProjects(nil, root, false); err != nil {
		t.Fatalf("runBuildProjects err = %v", err)
	}
	if !reflect.DeepEqual(built, []string{"api"}) {
		t.Errorf("built = %v, want [api]", built)
	}
}

func TestDefaultBuildProjectByLang_UnknownLanguageErrors(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "projects", "mystery"), 0o755)

	err := defaultBuildProjectByLang(root, "mystery")
	if err == nil {
		t.Fatal("expected error for unrecognized project language, got nil")
	}
	if !strings.Contains(err.Error(), "mystery") {
		t.Errorf("error should name the project; got %q", err.Error())
	}
}
