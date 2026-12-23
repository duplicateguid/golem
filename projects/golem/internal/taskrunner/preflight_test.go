package taskrunner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// ---------- helpers ----------

// fakeTaskBin creates a shell script named "task" in a temp dir and prepends
// it to PATH via t.Setenv. Returns the bin dir.
func fakeTaskBin(t *testing.T, script string) string {
	t.Helper()
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "task"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	origPath := os.Getenv("PATH")
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+origPath)
	return binDir
}

// ---------- CheckTaskInstalled ----------

func TestCheckTaskInstalled_Found(t *testing.T) {
	fakeTaskBin(t, "#!/bin/sh\n")
	if err := CheckTaskInstalled(); err != nil {
		t.Errorf("expected nil when task is on PATH, got %v", err)
	}
}

func TestCheckTaskInstalled_NotFound(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	err := CheckTaskInstalled()
	if err == nil {
		t.Fatal("expected error when task is not on PATH")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("error should mention 'not found', got: %v", err)
	}
}

func TestCheckTaskInstalled_UsesExecLookPath(t *testing.T) {
	_, err := exec.LookPath("task")
	lookPathAvail := err == nil

	gotErr := CheckTaskInstalled()
	if lookPathAvail && gotErr != nil {
		t.Errorf("task is on PATH but CheckTaskInstalled returned error: %v", gotErr)
	}
	if !lookPathAvail && gotErr == nil {
		t.Error("task is NOT on PATH but CheckTaskInstalled returned nil")
	}
}

// ---------- CheckTaskfileExists ----------

func TestCheckTaskfileExists(t *testing.T) {
	tests := []struct {
		name    string
		files   []string // files to create in temp dir
		wantErr bool
	}{
		{name: "taskfile.yml", files: []string{"taskfile.yml"}},
		{name: "Taskfile.yml", files: []string{"Taskfile.yml"}},
		{name: "taskfile.yaml", files: []string{"taskfile.yaml"}},
		{name: "Taskfile.yaml", files: []string{"Taskfile.yaml"}},
		{name: "empty dir", files: nil, wantErr: true},
		{name: "wrong filename", files: []string{"tasks.yml"}, wantErr: true},
		{name: "empty taskfile content", files: []string{"taskfile.yml"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, f), []byte(""), 0644); err != nil {
					t.Fatal(err)
				}
			}
			err := CheckTaskfileExists(dir)
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected nil, got %v", err)
			}
			if tt.wantErr && err != nil && !strings.Contains(err.Error(), "No taskfile found") {
				t.Errorf("error should mention missing taskfile, got: %v", err)
			}
		})
	}
}

// ---------- CheckTaskExists ----------

func TestCheckTaskExists_JSON(t *testing.T) {
	fakeTaskBin(t, `#!/bin/sh
echo '{"tasks":{"build":{"name":"build"}}}'
`)
	if err := CheckTaskExists(t.TempDir(), "build"); err != nil {
		t.Errorf("expected nil when task found via JSON, got %v", err)
	}
}

func TestCheckTaskExists_TextFallback(t *testing.T) {
	tests := []struct {
		name     string
		script   string
		taskName string
		wantErr  bool
	}{
		{
			name: "star prefix",
			script: `#!/bin/sh
if echo "$@" | grep -q -- '--json'; then exit 1; fi
echo "* build: Build the project"
`,
			taskName: "build",
		},
		{
			name: "dash prefix",
			script: `#!/bin/sh
if echo "$@" | grep -q -- '--json'; then exit 1; fi
echo "- deploy: Deploy the app"
`,
			taskName: "deploy",
		},
		{
			name: "task not listed",
			script: `#!/bin/sh
if echo "$@" | grep -q -- '--json'; then exit 1; fi
echo "* other-task: does something"
`,
			taskName: "build",
			wantErr:  true,
		},
		{
			name: "both paths fail passes through",
			script: `#!/bin/sh
exit 1
`,
			taskName: "build",
			wantErr:  false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeTaskBin(t, tt.script)
			err := CheckTaskExists(t.TempDir(), tt.taskName)
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected nil, got %v", err)
			}
		})
	}
}

func TestCheckTaskExists_CmdDir(t *testing.T) {
	fakeTaskBin(t, `#!/bin/sh
echo '{"tasks":{"mytask":{"name":"mytask"}}}'
`)
	dir := t.TempDir()
	if err := CheckTaskExists(dir, "mytask"); err != nil {
		t.Errorf("expected nil, got %v", err)
	}
}

// ---------- RunPreflight ----------

func TestRunPreflight(t *testing.T) {
	tests := []struct {
		name      string
		setup     func(t *testing.T) string // returns working dir
		taskName  string
		wantErr   bool
		errSubstr string
	}{
		{
			name: "task not installed",
			setup: func(t *testing.T) string {
				t.Helper()
				t.Setenv("PATH", t.TempDir())
				return t.TempDir()
			},
			taskName:  "build",
			wantErr:   true,
			errSubstr: "not found",
		},
		{
			name: "no taskfile",
			setup: func(t *testing.T) string {
				t.Helper()
				fakeTaskBin(t, "#!/bin/sh\n")
				return t.TempDir()
			},
			taskName:  "build",
			wantErr:   true,
			errSubstr: "No taskfile found",
		},
		{
			name: "task missing from taskfile",
			setup: func(t *testing.T) string {
				t.Helper()
				fakeTaskBin(t, `#!/bin/sh
if echo "$@" | grep -q -- '--json'; then exit 1; fi
echo "* other: do other"
`)
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte("version: '3'\n"), 0644); err != nil {
					t.Fatal(err)
				}
				return dir
			},
			taskName:  "build",
			wantErr:   true,
			errSubstr: "not found in taskfile",
		},
		{
			name: "all pass",
			setup: func(t *testing.T) string {
				t.Helper()
				fakeTaskBin(t, `#!/bin/sh
echo '{"tasks":{"build":{"name":"build"}}}'
`)
				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte("version: '3'\n"), 0644); err != nil {
					t.Fatal(err)
				}
				return dir
			},
			taskName: "build",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := tt.setup(t)
			err := RunPreflight(dir, tt.taskName)
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected nil, got %v", err)
			}
			if tt.errSubstr != "" && err != nil && !strings.Contains(err.Error(), tt.errSubstr) {
				t.Errorf("error %q should contain %q", err, tt.errSubstr)
			}
		})
	}
}

// ---------- CheckGolemRepo ----------

func TestCheckGolemRepo(t *testing.T) {
	tests := []struct {
		name    string
		files   []string
		wantErr bool
	}{
		{name: "version.yaml present", files: []string{"version.yaml"}},
		{name: "no version.yaml", files: nil, wantErr: true},
		{name: "other yaml only", files: []string{"config.yaml"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range tt.files {
				if err := os.WriteFile(filepath.Join(dir, f), []byte("major: 1\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			err := CheckGolemRepo(dir)
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected nil, got %v", err)
			}
			if tt.wantErr && err != nil && !strings.Contains(err.Error(), "version.yaml") {
				t.Errorf("error should mention version.yaml, got: %v", err)
			}
		})
	}
}

// ---------- CheckBuildable ----------

func TestCheckBuildable(t *testing.T) {
	tests := []struct {
		name    string
		dirs    []string // subdirs to create (e.g. "projects/myapp")
		wantErr bool
	}{
		{name: "projects subdir", dirs: []string{"projects/myapp"}},
		{name: "containers subdir", dirs: []string{"images/api"}},
		{name: "charts subdir", dirs: []string{"helm-charts/mychart"}},
		{name: "multiple dirs", dirs: []string{"projects/a", "helm-charts/b"}},
		{name: "empty root", dirs: nil, wantErr: true},
		{name: "empty projects dir", dirs: []string{"projects"}, wantErr: true},
		{name: "only files in projects", dirs: nil, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, d := range tt.dirs {
				if err := os.MkdirAll(filepath.Join(dir, d), 0755); err != nil {
					t.Fatal(err)
				}
			}
			// For the "empty projects dir" case, the dir was already created by MkdirAll
			// For the "only files" case, create a file in projects/
			if tt.name == "only files in projects" {
				pDir := filepath.Join(dir, "projects")
				if err := os.MkdirAll(pDir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(pDir, "README.md"), []byte("hi"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			err := CheckBuildable(dir)
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected nil, got %v", err)
			}
			if tt.wantErr && err != nil && !strings.Contains(err.Error(), "Nothing to build") {
				t.Errorf("error should mention 'Nothing to build', got: %v", err)
			}
		})
	}
}

// ---------- Concurrent preflight ----------

func TestRunPreflight_Concurrent(t *testing.T) {
	fakeTaskBin(t, `#!/bin/sh
echo '{"tasks":{"build":{"name":"build"}}}'
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte("version: '3'\n"), 0644); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make([]error, 10)
	for i := range errs {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs[idx] = RunPreflight(dir, "build")
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("goroutine %d: unexpected error: %v", i, err)
		}
	}
}
