//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	bloodProject  = "tool"
	bloodProgram  = "Package {\n    name: \"tool\"\n    entry: \"tool.main\"\n}\n"
	bloodLibrary  = "Package {\n    name: \"tool\"\n}\n"
	bloodUpdateIt = "-e BLOOD_UPDATE=1"
)

// bloodDockerStub records the docker arguments and, like the build image,
// writes the program into the project mounted at /app when writesProgram is
// set and the build step is requested.
func bloodDockerStub(t *testing.T, writesProgram bool) (stubDir, logFile string) {
	t.Helper()
	logFile = filepath.Join(t.TempDir(), "docker.log")
	script := fmt.Sprintf(`echo "$@" >> %q
src=""
commands=""
name=""
while [ $# -gt 0 ]; do
  case "$1" in
    --mount) case "$2" in *,dst=/app) src=${2#*src=}; src=${src%%%%,*};; esac; shift 2;;
    --commands) commands="$2"; shift 2;;
    --name) name="$2"; shift 2;;
    *) shift 1;;
  esac
done
[ -n "$src" ] && [ %t = true ] || exit 0
case "$commands" in *build*) mkdir -p "$src/artifacts"; printf bin > "$src/artifacts/$name";; esac
exit 0`, logFile, writesProgram)
	return stubToolScript(t, "docker", script), logFile
}

// bloodFixtureRepo is a golem repo with one Blood project under projects/.
func bloodFixtureRepo(files map[string]string) repoFixture {
	projectFiles := make(map[string]string, len(files))
	for name, content := range files {
		projectFiles[filepath.Join("projects", bloodProject, name)] = content
	}
	return repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{filepath.Join("projects", bloodProject)},
		files:       projectFiles,
	}
}

// isolateBloodHost keeps the build away from the developer's Blood install,
// packages and caches. golem runs with HOME inside the fixture, so only the
// variables that could point elsewhere are moved or cleared, and a stand-in
// install is put first on PATH, where golem looks before anywhere else. It
// returns the stand-in's root.
func isolateBloodHost(t *testing.T, ci string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeStandInBlood(t, root)
	t.Setenv("PATH", filepath.Join(root, "bin")+string(filepath.ListSeparator)+os.Getenv("PATH"))
	t.Setenv("CI", ci)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	t.Setenv("BLOOD_PKG_CACHE", "")
	t.Setenv("BLOOD_CACHE_DIR", "")
	return root
}

// writeStandInBlood lays out root as Blood's installer would, with files that
// are only looked at: docker is stubbed, so nothing runs them.
func writeStandInBlood(t *testing.T, root string) {
	t.Helper()
	version := filepath.Join(root, "toolchains", "v0.0.28")
	for _, dir := range []string{filepath.Join(version, "std-store"), filepath.Join(root, "bin")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{filepath.Join(version, "blood"), filepath.Join(version, "std-store", "sysroot.k2")} {
		if err := os.WriteFile(file, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	links := map[string]string{
		filepath.Join(root, "default"):      filepath.Join("toolchains", "v0.0.28"),
		filepath.Join(root, "bin", "blood"): filepath.Join("..", "default", "blood"),
	}
	for link, target := range links {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBuildBlood(t *testing.T) {
	artifact := filepath.Join("artifacts", "projects", bloodProject, bloodProject)
	tests := []struct {
		name       string
		ci         string
		files      map[string]string
		args       []string
		wantOutput string
		wantArgs   []string
		notArgs    []string
		wantFiles  []string
	}{
		{
			name:       "executable",
			ci:         "false",
			files:      map[string]string{"package.blood": bloodProgram},
			args:       []string{"build", "blood", bloodProject},
			wantOutput: "Detected project type: executable",
			wantArgs: []string{
				"--commands check,test,lint,build", "--name " + bloodProject,
				"-e HOME=/tmp", "-e BLOOD_CACHE_DIR=/tmp/blood-cache", "-e BLOOD_TOOLCHAIN_AUTO=1",
				"dst=/tmp/.blood", "dst=/tmp/blood-check", "dst=/tmp/blood-pkgs",
				"build-blood:1-latest",
			},
			notArgs:   []string{bloodUpdateIt},
			wantFiles: []string{artifact},
		},
		{
			name:       "CI mounts nothing and uses the image's Blood",
			ci:         "true",
			files:      map[string]string{"package.blood": bloodProgram},
			args:       []string{"build", "blood", bloodProject},
			wantOutput: "Blood build complete",
			wantArgs:   []string{"-e HOME=/tmp"},
			notArgs:    []string{bloodUpdateIt, "dst=/tmp/.blood", "blood-pkgs"},
			wantFiles:  []string{artifact},
		},
		{
			name:       "CI looks for a newer Blood only on --update-blood",
			ci:         "true",
			files:      map[string]string{"package.blood": bloodProgram},
			args:       []string{"build", "blood", bloodProject, "--update-blood"},
			wantOutput: "Blood build complete",
			wantArgs:   []string{bloodUpdateIt},
			notArgs:    []string{"dst=/tmp/.blood"},
			wantFiles:  []string{artifact},
		},
		{
			name:       "library",
			ci:         "false",
			files:      map[string]string{"package.blood": bloodLibrary},
			args:       []string{"build", "blood", bloodProject, "--update-blood"},
			wantOutput: "has no entry field",
			wantArgs:   []string{"--commands check,test,lint ", bloodUpdateIt},
		},
		{
			name:       "workspace member by entry",
			ci:         "false",
			files:      map[string]string{"workspace.blood": "Workspace {}\n"},
			args:       []string{"build", "blood", bloodProject, "--entry", "app.main", "--skip-lint", "--blood-dir", ""},
			wantOutput: "--entry is given",
			wantArgs:   []string{"--commands check,test,build", "--entry app.main"},
			notArgs:    []string{"dst=/tmp/.blood"},
			wantFiles:  []string{artifact},
		},
		{
			name:       "workspace root",
			ci:         "false",
			files:      map[string]string{"workspace.blood": "Workspace {}\n"},
			args:       []string{"build", "blood", bloodProject, "--skip-validation"},
			wantOutput: "--entry builds one of its programs",
			wantArgs:   []string{"--commands check "},
		},
		{
			name:       "detected by build projects",
			ci:         "false",
			files:      map[string]string{"package.blood": bloodProgram, "requirements.txt": "requests\n"},
			args:       []string{"build", "projects"},
			wantOutput: "gol build blood " + bloodProject,
			wantArgs:   []string{"--commands check,test,lint,build"},
			wantFiles:  []string{artifact},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			standIn := isolateBloodHost(t, tt.ci)
			dir := bloodFixtureRepo(tt.files).scaffold(t)
			stubDir, logFile := bloodDockerStub(t, true)

			out, exitCode := runGolemWithStubs(t, dir, []string{stubDir, taskListAllStubDir(t)}, tt.args...)
			assertExitCode(t, exitCode, 0)
			assertNoPanic(t, out)
			assertOutputContains(t, out, []string{tt.wantOutput})

			log := readDockerLog(t, logFile)
			// Only x86-64 Linux looks on PATH; other hosts mount golem's cache folder.
			if runtime.GOARCH == "amd64" && strings.Contains(log, "dst=/tmp/.blood") &&
				!strings.Contains(log, "src="+standIn+",dst=/tmp/.blood") {
				t.Errorf("mounted an install other than the stand-in\nlog: %s", log)
			}
			for _, want := range tt.wantArgs {
				if !strings.Contains(log, want) {
					t.Errorf("docker args missing %q\nlog: %s", want, log)
				}
			}
			for _, not := range tt.notArgs {
				if strings.Contains(log, not) {
					t.Errorf("docker args have %q\nlog: %s", not, log)
				}
			}
			assertFilesExist(t, dir, tt.wantFiles)
		})
	}
}

// An executable build that leaves no program must fail.
func TestBuildBlood_NoProgramFails(t *testing.T) {
	isolateBloodHost(t, "false")
	dir := bloodFixtureRepo(map[string]string{"package.blood": bloodProgram}).scaffold(t)
	stubDir, _ := bloodDockerStub(t, false)

	out, exitCode := runGolemWithStubs(t, dir, []string{stubDir}, "build", "blood", bloodProject)
	assertExitCode(t, exitCode, 1)
	assertOutputContains(t, out, []string{"produced no"})
}
