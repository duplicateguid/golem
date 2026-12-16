package builder

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHasScript(t *testing.T) {
	tests := []struct {
		name string
		pkg  *packageJSON
		want bool
	}{
		{"nil package", nil, false},
		{"nil scripts map", &packageJSON{}, false},
		{"script missing", &packageJSON{Scripts: map[string]string{"other": "x"}}, false},
		{"script is empty", &packageJSON{Scripts: map[string]string{"build": ""}}, false},
		{"script is whitespace only", &packageJSON{Scripts: map[string]string{"build": "  \t "}}, false},
		{"script is defined", &packageJSON{Scripts: map[string]string{"build": "vite build"}}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := hasScript(tt.pkg, "build"); got != tt.want {
				t.Errorf("hasScript() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLoadPackageJSON_Failures(t *testing.T) {
	tests := []struct {
		name    string
		write   bool
		content string
		wantErr string
	}{
		{"missing package.json", false, "", "reading package.json"},
		{"malformed package.json", true, "{not json", "parsing package.json"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.write {
				if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(tt.content), 0644); err != nil {
					t.Fatalf("setup: %v", err)
				}
			}

			_, err := loadPackageJSON(dir)
			if err == nil {
				t.Fatalf("loadPackageJSON() error = nil, want %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("loadPackageJSON() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestResolveMiseBinary(t *testing.T) {
	lookupErr := errors.New("not on PATH")

	tests := []struct {
		name        string
		lookPath    func(string) (string, error)
		fallback    func(t *testing.T) string
		wantPathSuf string
		wantErr     string
	}{
		{
			name:        "found on PATH",
			lookPath:    func(string) (string, error) { return "/usr/bin/mise", nil },
			fallback:    func(t *testing.T) string { return "" },
			wantPathSuf: "/usr/bin/mise",
		},
		{
			name:     "found at the user bin fallback",
			lookPath: func(string) (string, error) { return "", lookupErr },
			fallback: func(t *testing.T) string {
				path := filepath.Join(t.TempDir(), "mise")
				if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0755); err != nil {
					t.Fatalf("setup: %v", err)
				}
				return path
			},
			wantPathSuf: "mise",
		},
		{
			name:     "user bin path is unresolvable",
			lookPath: func(string) (string, error) { return "", lookupErr },
			fallback: func(t *testing.T) string { return "" },
			wantErr:  "mise not found",
		},
		{
			name:     "user bin path does not exist",
			lookPath: func(string) (string, error) { return "", lookupErr },
			fallback: func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent") },
			wantErr:  "mise not found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fallback := tt.fallback(t)
			defer stubGuard(&miseLookPath, tt.lookPath)()
			defer stubGuard(&miseUserBinPath, func() string { return fallback })()

			got, err := resolveMiseBinary()
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("resolveMiseBinary() = %q, want error %q", got, tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("resolveMiseBinary() error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveMiseBinary() error = %v", err)
			}
			if !strings.HasSuffix(got, tt.wantPathSuf) {
				t.Errorf("resolveMiseBinary() = %q, want it to end with %q", got, tt.wantPathSuf)
			}
		})
	}
}

func TestMiseUserBinPath_HomeUnresolvable(t *testing.T) {
	t.Setenv("HOME", "")

	if got := miseUserBinPath(); got != "" {
		t.Errorf("miseUserBinPath() = %q, want an empty string when HOME is unresolvable", got)
	}
}

func TestStagePnpmCoverage(t *testing.T) {
	const lcov = "SF:src/index.ts\nDA:1,1\nend_of_record\n"

	tests := []struct {
		name      string
		underProj bool
		writeSrc  bool
		destIsDir bool
		wantErr   string
		wantSF    string
	}{
		{name: "absent coverage is tolerated"},
		{name: "coverage is staged verbatim outside projects/", writeSrc: true, wantSF: "SF:src/index.ts"},
		{name: "coverage paths are rewritten under projects/", writeSrc: true, underProj: true, wantSF: "SF:projects/"},
		{name: "unwritable destination is reported", writeSrc: true, destIsDir: true, wantErr: "creating coverage output directory"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			absDir := stagePnpmCoverageDir(t, tt.underProj)
			if tt.writeSrc {
				covDir := filepath.Join(absDir, "coverage")
				if err := os.MkdirAll(covDir, 0755); err != nil {
					t.Fatalf("setup: %v", err)
				}
				if err := os.WriteFile(filepath.Join(covDir, "lcov.info"), []byte(lcov), 0644); err != nil {
					t.Fatalf("setup: %v", err)
				}
			}

			artifactDir := t.TempDir()
			if tt.destIsDir {
				artifactDir = blockedPath(t, "artifacts")
			}

			err := stagePnpmCoverage(absDir, artifactDir)
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("stagePnpmCoverage() error = nil, want %q", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("stagePnpmCoverage() error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("stagePnpmCoverage() error = %v", err)
			}
			if tt.wantSF == "" {
				return
			}

			data, readErr := os.ReadFile(filepath.Join(artifactDir, "test-results", "lcov.info"))
			if readErr != nil {
				t.Fatalf("reading staged coverage: %v", readErr)
			}
			if !strings.Contains(string(data), tt.wantSF) {
				t.Errorf("staged coverage = %q, want it to contain %q", data, tt.wantSF)
			}
		})
	}
}

// stagePnpmCoverageDir returns a project directory, optionally nested directly
// under a "projects" parent so the lcov rewrite branch is exercised.
func stagePnpmCoverageDir(t *testing.T, underProjects bool) string {
	t.Helper()
	base := t.TempDir()
	if !underProjects {
		return base
	}
	dir := filepath.Join(base, "projects", "web")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	return dir
}

func TestBuildPnpmProject_ValidationFailures(t *testing.T) {
	tests := []struct {
		name    string
		opts    func(t *testing.T) PnpmBuildOptions
		wantErr string
	}{
		{
			name:    "missing project directory",
			opts:    func(t *testing.T) PnpmBuildOptions { return PnpmBuildOptions{ArtifactDir: t.TempDir()} },
			wantErr: "project directory is required",
		},
		{
			name: "invalid project name",
			opts: func(t *testing.T) PnpmBuildOptions {
				return PnpmBuildOptions{
					ProjectDir:  t.TempDir(),
					ProjectName: "bad/name",
					ArtifactDir: t.TempDir(),
				}
			},
			wantErr: "invalid project name",
		},
		{
			name: "invalid environment variable",
			opts: func(t *testing.T) PnpmBuildOptions {
				return PnpmBuildOptions{
					ProjectDir:  t.TempDir(),
					ProjectName: "web",
					ArtifactDir: t.TempDir(),
					ExtraEnv:    []string{"1INVALID-KEY=value"},
				}
			},
			wantErr: "invalid environment variable",
		},
		{
			name: "invalid pull policy",
			opts: func(t *testing.T) PnpmBuildOptions {
				return PnpmBuildOptions{
					ProjectDir:  t.TempDir(),
					ProjectName: "web",
					ArtifactDir: t.TempDir(),
					PullPolicy:  "sometimes",
				}
			},
			wantErr: "pull policy",
		},
		{
			name: "project is missing package.json",
			opts: func(t *testing.T) PnpmBuildOptions {
				return PnpmBuildOptions{
					ProjectDir:  t.TempDir(),
					ProjectName: "web",
					ArtifactDir: t.TempDir(),
					Local:       true,
				}
			},
			wantErr: "package.json",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake, restore := installFakeRunner(nil)
			defer restore()

			err := BuildPnpmProject(tt.opts(t))
			if err == nil {
				t.Fatalf("BuildPnpmProject() error = nil, want %q", tt.wantErr)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tt.wantErr)) {
				t.Errorf("BuildPnpmProject() error = %v, want it to contain %q", err, tt.wantErr)
			}
			if len(fake.Commands) != 0 {
				t.Errorf("recorded commands %v, want validation to fail before running anything", fake.Commands)
			}
		})
	}
}
