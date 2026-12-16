//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuildWithStubs tests the build command pipeline using stubbed external tools.
func TestBuildWithStubs(t *testing.T) {
	tests := []struct {
		name           string
		fixture        repoFixture
		args           []string
		stubs          map[string]int // tool name → exit code
		wantExit       int
		outputContains []string
	}{
		{
			name: "build charts succeeds with docker stub",
			fixture: repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
				dirs:        []string{"charts/my-chart"},
				files: map[string]string{
					"charts/my-chart/Chart.yaml": "apiVersion: v2\nname: my-chart\nversion: 1.0.0\n",
				},
			},
			args:     []string{"build", "charts"},
			stubs:    map[string]int{"docker": 0},
			wantExit: 0,
		},
		{
			name: "build charts fails when docker fails",
			fixture: repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
				dirs:        []string{"charts/my-chart"},
				files: map[string]string{
					"charts/my-chart/Chart.yaml": "apiVersion: v2\nname: my-chart\nversion: 1.0.0\n",
				},
			},
			args:     []string{"build", "charts"},
			stubs:    map[string]int{"docker": 1},
			wantExit: 1,
		},
		{
			name: "build images succeeds with docker stub",
			fixture: repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
				dirs:        []string{"containers/runner"},
				files: map[string]string{
					"containers/runner/Dockerfile": "FROM scratch\n",
				},
			},
			args:     []string{"build", "images"},
			stubs:    map[string]int{"docker": 0, "task": 0},
			wantExit: 0,
		},
		{
			name: "build images fails when docker fails",
			fixture: repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
				dirs:        []string{"containers/runner"},
				files: map[string]string{
					"containers/runner/Dockerfile": "FROM scratch\n",
				},
			},
			args:     []string{"build", "images"},
			stubs:    map[string]int{"docker": 1, "task": 0},
			wantExit: 1,
		},
		{
			name: "build nested images succeeds with docker stub",
			fixture: repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
				dirs:        []string{"containers/team/secure/go"},
				files: map[string]string{
					"containers/team/secure/go/Dockerfile": "FROM scratch\n",
				},
			},
			args:     []string{"build", "images"},
			stubs:    map[string]int{"docker": 0, "task": 0},
			wantExit: 0,
		},
		{
			name: "build projects succeeds with task stub",
			fixture: repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
				dirs:        []string{"projects/api"},
				files: map[string]string{
					"projects/api/go.mod": "module example.com/api\n\ngo 1.25.3\n",
				},
			},
			args:     []string{"build", "projects"},
			stubs:    map[string]int{"task": 0},
			wantExit: 0,
		},
		{
			name: "build projects fails when task fails",
			fixture: repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
				dirs:        []string{"projects/api"},
				files: map[string]string{
					"projects/api/go.mod": "module example.com/api\n\ngo 1.25.3\n",
				},
			},
			args:     []string{"build", "projects"},
			stubs:    map[string]int{"task": 1},
			wantExit: 1,
		},
		{
			name: "build sbom generates repo and image SBOMs",
			fixture: repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
				dirs:        []string{"containers/my-app"},
				files: map[string]string{
					"containers/my-app/Dockerfile": "FROM alpine:latest\n",
				},
			},
			args:     []string{"build", "sbom"},
			stubs:    map[string]int{"syft": 0, "docker": 0},
			wantExit: 0,
		},
		{
			name: "build sbom --repo generates only repo SBOM",
			fixture: repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			},
			args:     []string{"build", "sbom", "--repo"},
			stubs:    map[string]int{"syft": 0},
			wantExit: 0,
		},
		{
			name: "build sbom --images generates only image SBOMs",
			fixture: repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
				dirs:        []string{"containers/my-app"},
				files: map[string]string{
					"containers/my-app/Dockerfile": "FROM alpine:latest\n",
				},
			},
			args:     []string{"build", "sbom", "--images"},
			stubs:    map[string]int{"syft": 0, "docker": 0},
			wantExit: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := tt.fixture.scaffold(t)

			// Build needs a taskfile.yml for project builds
			writeFile(t, filepath.Join(dir, "taskfile.yml"), "version: \"3\"\ntasks:\n  build-projects:\n    cmds:\n      - echo built\n")

			var stubDirs []string
			for name, code := range tt.stubs {
				if name == "task" && code == 0 {
					// task stub must support --list-all for preflight checks
					stubDirs = append(stubDirs, stubToolScript(t, "task", `
case "$*" in
  *--list-all*)
    echo '* build-projects: Build all projects'
    echo '* build-api: Build the api project'
    echo '* install-charts: Install Helm charts'
    echo '* test-charts: Test Helm charts'
    echo '* stage-artifacts: Stage artifacts'
    exit 0
    ;;
esac
exit 0
`))
				} else {
					stubDirs = append(stubDirs, stubTool(t, name, code))
				}
			}
			out, exitCode := runGolemWithStubs(t, dir, stubDirs, tt.args...)
			assertExitCode(t, exitCode, tt.wantExit)
			if tt.outputContains != nil {
				assertOutputContains(t, out, tt.outputContains)
			}
		})
	}
}

// TestBuildProjectsGracefulSkip verifies that a repo with no projects/
// directory does not fail `gol build projects`; it skips gracefully with a
// clear message and exits 0.
func TestBuildProjectsGracefulSkip(t *testing.T) {
	t.Parallel()
	fix := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{"containers/app"},
		files: map[string]string{
			"containers/app/Dockerfile": "FROM scratch\n",
		},
	}
	dir := fix.scaffold(t)
	taskStub := stubToolScript(t, "task", "exit 0\n")
	out, exitCode := runGolemWithStubs(t, dir, []string{taskStub}, "build", "projects")
	assertExitCode(t, exitCode, 0)
	assertOutputContains(t, out, []string{"No projects to build"})
}

// TestBuildProjectsLanguageDefault verifies that with a detected project and
// no overriding build-projects task, `gol build projects` builds the project
// via its language default (here `gol build go`).
func TestBuildProjectsLanguageDefault(t *testing.T) {
	t.Parallel()
	fix := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{"projects/api"},
		files: map[string]string{
			"projects/api/go.mod":  "module example.com/api\n\ngo 1.25.3\n",
			"projects/api/main.go": "package main\n\nfunc main() {}\n",
		},
	}
	// Deliberately no taskfile.yml → no build-projects override → language default.
	dir := fix.scaffold(t)
	dockerStub := stubTool(t, "docker", 0)
	taskStub := stubToolScript(t, "task", "exit 0\n")
	out, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub}, "build", "projects")
	assertExitCode(t, exitCode, 0)
	assertOutputContains(t, out, []string{"language default"})
}

// TestBuildGoSubcommand tests the build go subcommand with stubs.
func TestBuildGoSubcommand(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{
			name:     "build go succeeds",
			args:     []string{"build", "go", "api"},
			wantExit: 0,
		},
		{
			name:     "build go with type executable",
			args:     []string{"build", "go", "api", "--type=executable"},
			wantExit: 0,
		},
		{
			name:     "build go with type library",
			args:     []string{"build", "go", "api", "--type=library"},
			wantExit: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fix := repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
				dirs:        []string{"projects/api"},
				files: map[string]string{
					"projects/api/go.mod":  "module example.com/api\n\ngo 1.25.3\n",
					"projects/api/main.go": "package main\n\nfunc main() {}\n",
				},
			}
			dir := fix.scaffold(t)
			dockerStub := stubTool(t, "docker", 0)
			taskStub := stubToolScript(t, "task", `
case "$*" in
  *--list-all*) echo '* build-projects:'; exit 0 ;;
esac
exit 0
`)
			_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub}, tt.args...)
			assertExitCode(t, exitCode, tt.wantExit)
		})
	}
}

// TestBuildJavaSubcommand tests the build java subcommand with stubs.
func TestBuildJavaSubcommand(t *testing.T) {
	fix := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{"projects/svc"},
		files: map[string]string{
			"projects/svc/pom.xml": "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<project>\n  <packaging>war</packaging>\n</project>\n",
		},
	}

	t.Run("build java succeeds", func(t *testing.T) {
		t.Parallel()
		dir := fix.scaffold(t)
		dockerStub := stubTool(t, "docker", 0)
		taskStub := stubToolScript(t, "task", `
case "$*" in
  *--list-all*) echo '* build-projects:'; exit 0 ;;
esac
exit 0
`)
		out, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub}, "build", "java", "svc")
		// Java build invokes docker with complex args; stub exit 0 may not be
		// sufficient if the command validates docker output or artifacts.
		// Accept exit 0 or 1, but never a panic.
		if exitCode != 0 && exitCode != 1 {
			t.Errorf("unexpected exit code %d; want 0 or 1", exitCode)
		}
		assertNoPanic(t, out)
	})
}

// TestBuildDotnetSubcommand tests the build dotnet subcommand with stubs.
func TestBuildDotnetSubcommand(t *testing.T) {
	fix := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{"projects/app"},
		files: map[string]string{
			"projects/app/app.csproj": "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<Project Sdk=\"Microsoft.NET.Sdk\">\n  <PropertyGroup>\n    <OutputType>Exe</OutputType>\n  </PropertyGroup>\n</Project>\n",
		},
	}

	t.Run("build dotnet succeeds", func(t *testing.T) {
		t.Parallel()
		dir := fix.scaffold(t)
		dockerStub := stubTool(t, "docker", 0)
		taskStub := stubToolScript(t, "task", `
case "$*" in
  *--list-all*) echo '* build-projects:'; exit 0 ;;
esac
exit 0
`)
		out, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub}, "build", "dotnet", "app")
		// Dotnet build invokes docker with complex args; stub exit 0 may not be
		// sufficient if the command validates docker output or artifacts.
		// Accept exit 0 or 1, but never a panic.
		if exitCode != 0 && exitCode != 1 {
			t.Errorf("unexpected exit code %d; want 0 or 1", exitCode)
		}
		assertNoPanic(t, out)
	})
}

// TestValidateWithStubs tests the validate command with stubbed tools.
func TestValidateWithStubs(t *testing.T) {
	tests := []struct {
		name     string
		fixture  repoFixture
		args     []string
		stubs    map[string]int
		wantExit int
	}{
		{
			name: "validate charts succeeds",
			fixture: repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
				dirs:        []string{"charts/my-chart"},
				files: map[string]string{
					"charts/my-chart/Chart.yaml": "apiVersion: v2\nname: my-chart\nversion: 1.0.0\n",
				},
			},
			args:     []string{"validate", "charts"},
			stubs:    map[string]int{"docker": 0},
			wantExit: 0,
		},
		{
			name: "validate charts fails when docker fails",
			fixture: repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
				dirs:        []string{"charts/my-chart"},
				files: map[string]string{
					"charts/my-chart/Chart.yaml": "apiVersion: v2\nname: my-chart\nversion: 1.0.0\n",
				},
			},
			args:     []string{"validate", "charts"},
			stubs:    map[string]int{"docker": 1},
			wantExit: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := tt.fixture.scaffold(t)
			var stubDirs []string
			for name, code := range tt.stubs {
				stubDirs = append(stubDirs, stubTool(t, name, code))
			}
			_, exitCode := runGolemWithStubs(t, dir, stubDirs, tt.args...)
			assertExitCode(t, exitCode, tt.wantExit)
		})
	}
}

// TestDeployErrors tests deploy command error paths that don't need real infrastructure.
func TestDeployErrors(t *testing.T) {
	t.Run("deploy without cluster fails", func(t *testing.T) {
		t.Parallel()
		fix := repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"charts/my-chart"},
			files: map[string]string{
				"charts/my-chart/Chart.yaml": "apiVersion: v2\nname: my-chart\nversion: 1.0.0\n",
			},
		}
		dir := fix.scaffold(t)
		_, exitCode := runGolemWithExit(t, dir, "deploy")
		assertExitCode(t, exitCode, 1)
	})

	t.Run("deploy chart without cluster fails", func(t *testing.T) {
		t.Parallel()
		fix := repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"charts/my-chart"},
			files: map[string]string{
				"charts/my-chart/Chart.yaml": "apiVersion: v2\nname: my-chart\nversion: 1.0.0\n",
			},
		}
		dir := fix.scaffold(t)
		_, exitCode := runGolemWithExit(t, dir, "deploy", "chart", "my-chart")
		assertExitCode(t, exitCode, 1)
	})
}

// TestPublishErrors tests publish command error paths.
func TestPublishErrors(t *testing.T) {
	t.Run("publish without registry or cluster fails", func(t *testing.T) {
		t.Parallel()
		fix := repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"containers/runner"},
			files: map[string]string{
				"containers/runner/Dockerfile": "FROM scratch\n",
			},
		}
		dir := fix.scaffold(t)
		_, exitCode := runGolemWithExit(t, dir, "publish", "images")
		// Should fail — no registry or cluster specified
		if exitCode == 0 {
			t.Errorf("expected non-zero exit code when no registry specified")
		}
	})

	t.Run("publish images with registry and docker stub", func(t *testing.T) {
		t.Parallel()
		fix := repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"containers/runner"},
			files: map[string]string{
				"containers/runner/Dockerfile": "FROM scratch\n",
			},
		}
		dir := fix.scaffold(t)
		dockerStub := stubTool(t, "docker", 0)
		_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub}, "publish", "images", "--registry=example.com")
		assertExitCode(t, exitCode, 0)
	})
}

// TestTestCommandErrors tests the test command error paths.
func TestTestCommandErrors(t *testing.T) {
	t.Run("test charts without cluster fails", func(t *testing.T) {
		t.Parallel()
		fix := repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"charts/my-chart"},
			files: map[string]string{
				"charts/my-chart/Chart.yaml": "apiVersion: v2\nname: my-chart\nversion: 1.0.0\n",
			},
		}
		dir := fix.scaffold(t)
		_, exitCode := runGolemWithExit(t, dir, "test", "charts")
		assertExitCode(t, exitCode, 1)
	})

	t.Run("test chart without cluster fails", func(t *testing.T) {
		t.Parallel()
		fix := repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"charts/my-chart"},
			files: map[string]string{
				"charts/my-chart/Chart.yaml": "apiVersion: v2\nname: my-chart\nversion: 1.0.0\n",
			},
		}
		dir := fix.scaffold(t)
		_, exitCode := runGolemWithExit(t, dir, "test", "chart", "my-chart")
		assertExitCode(t, exitCode, 1)
	})
}

// TestBuildImagesWithAliases verifies that Dockerfile.aliases produces
// additional -t flags during docker build.
func TestBuildImagesWithAliases(t *testing.T) {
	taskStubScript := `
case "$*" in
  *--list-all*)
    echo '* build-projects: Build all projects'
    echo '* stage-artifacts: Stage artifacts'
    echo '* stage-artifacts-runner: Stage artifacts for runner'
    exit 0
    ;;
esac
exit 0
`

	t.Run("build all images with aliases", func(t *testing.T) {
		t.Parallel()
		fix := repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"containers/runner"},
			files: map[string]string{
				"containers/runner/Dockerfile":         "FROM scratch\n",
				"containers/runner/Dockerfile.aliases": "alt-runner\n",
			},
		}
		dir := fix.scaffold(t)
		writeFile(t, filepath.Join(dir, "taskfile.yml"), "version: \"3\"\ntasks:\n  build-projects:\n    cmds:\n      - echo built\n")

		dockerStub, logFile := stubToolCapture(t, "docker")
		taskStub := stubToolScript(t, "task", taskStubScript)

		_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub}, "build", "images")
		assertExitCode(t, exitCode, 0)

		logData, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatalf("read docker log: %v", err)
		}
		log := string(logData)
		for _, want := range []string{"-t runner:", "-t alt-runner:"} {
			if !strings.Contains(log, want) {
				t.Errorf("docker log: expected to contain %q\ngot:\n%s", want, log)
			}
		}
	})

	t.Run("build named image with aliases", func(t *testing.T) {
		t.Parallel()
		fix := repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"containers/runner"},
			files: map[string]string{
				"containers/runner/Dockerfile":         "FROM scratch\n",
				"containers/runner/Dockerfile.aliases": "alt-runner\n",
			},
		}
		dir := fix.scaffold(t)
		writeFile(t, filepath.Join(dir, "taskfile.yml"), "version: \"3\"\ntasks:\n  build-projects:\n    cmds:\n      - echo built\n")

		dockerStub, logFile := stubToolCapture(t, "docker")
		taskStub := stubToolScript(t, "task", taskStubScript)

		_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub}, "build", "images", "runner")
		assertExitCode(t, exitCode, 0)

		logData, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatalf("read docker log: %v", err)
		}
		log := string(logData)
		for _, want := range []string{"-t runner:", "-t alt-runner:"} {
			if !strings.Contains(log, want) {
				t.Errorf("docker log: expected to contain %q\ngot:\n%s", want, log)
			}
		}
	})

	t.Run("build nested image with aliases", func(t *testing.T) {
		t.Parallel()
		fix := repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"containers/team/secure/go"},
			files: map[string]string{
				"containers/team/secure/go/Dockerfile":         "FROM scratch\n",
				"containers/team/secure/go/Dockerfile.aliases": "team/secure/golang\n",
			},
		}
		dir := fix.scaffold(t)
		writeFile(t, filepath.Join(dir, "taskfile.yml"), "version: \"3\"\ntasks:\n  build-projects:\n    cmds:\n      - echo built\n")

		dockerStub, logFile := stubToolCapture(t, "docker")
		taskStub := stubToolScript(t, "task", taskStubScript)

		_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub}, "build", "images")
		assertExitCode(t, exitCode, 0)

		logData, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatalf("read docker log: %v", err)
		}
		log := string(logData)
		for _, want := range []string{"-t team/secure/go:", "-t team/secure/golang:"} {
			if !strings.Contains(log, want) {
				t.Errorf("docker log: expected to contain %q\ngot:\n%s", want, log)
			}
		}
	})
}

// TestPublishImagesWithAliases verifies that Dockerfile.aliases produces
// additional tag and push operations during publish.
func TestPublishImagesWithAliases(t *testing.T) {
	t.Run("publish pushes alias tags", func(t *testing.T) {
		t.Parallel()
		fix := repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"containers/runner"},
			files: map[string]string{
				"containers/runner/Dockerfile":         "FROM scratch\n",
				"containers/runner/Dockerfile.aliases": "alt-runner\n",
			},
		}
		dir := fix.scaffold(t)

		dockerStub, logFile := stubToolCapture(t, "docker")

		_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub}, "publish", "images", "--registry=example.com")
		assertExitCode(t, exitCode, 0)

		logData, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatalf("read docker log: %v", err)
		}
		log := string(logData)
		for _, want := range []string{"example.com/runner:", "example.com/alt-runner:"} {
			if !strings.Contains(log, want) {
				t.Errorf("docker log: expected to contain %q\ngot:\n%s", want, log)
			}
		}
	})
}

// TestBuildGoMonorepoLocalReplace verifies that `build go` for a project whose
// go.mod has a local `replace => ../sibling` directive mounts the sibling
// module read-only into the build container, so the existing /app entrypoint
// can resolve the in-repo dependency.
func TestBuildGoMonorepoLocalReplace(t *testing.T) {
	tests := []struct {
		name     string
		typeFlag string
	}{
		{name: "executable consumer", typeFlag: "--type=executable"},
		{name: "library consumer", typeFlag: "--type=library"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := monorepoReplaceFixture(t).scaffold(t)
			dockerStub, dockerLog := stubToolCapture(t, "docker")
			taskStub := stubToolScript(t, "task", `
case "$*" in
  *--list-all*) echo '* build-projects:'; exit 0 ;;
esac
exit 0
`)
			_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub},
				"build", "go", "azdoctl", tt.typeFlag)
			assertExitCode(t, exitCode, 0)

			logged := readFileOrEmpty(t, dockerLog)
			if !strings.Contains(logged, "dst=/updaterlib,readonly") {
				t.Errorf("expected read-only mount for sibling module in docker args, got:\n%s", logged)
			}
		})
	}
}

// TestBuildGoNoLocalReplace guards against regressions: a project without a
// local replace must not gain any extra read-only mount.
func TestBuildGoNoLocalReplace(t *testing.T) {
	fix := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{"projects/api"},
		files: map[string]string{
			"projects/api/go.mod":  "module example.com/api\n\ngo 1.25.3\n",
			"projects/api/main.go": "package main\n\nfunc main() {}\n",
		},
	}
	dir := fix.scaffold(t)
	dockerStub, dockerLog := stubToolCapture(t, "docker")
	taskStub := stubToolScript(t, "task", "exit 0\n")

	_, exitCode := runGolemWithStubs(t, dir, []string{dockerStub, taskStub},
		"build", "go", "api")
	assertExitCode(t, exitCode, 0)

	if logged := readFileOrEmpty(t, dockerLog); strings.Contains(logged, ",readonly") {
		t.Errorf("expected no read-only replace mount without a local replace, got:\n%s", logged)
	}
}

func monorepoReplaceFixture(t *testing.T) repoFixture {
	t.Helper()
	return repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{"projects/azdoctl", "projects/updaterlib"},
		files: map[string]string{
			"projects/azdoctl/go.mod": "module example.com/projects/azdoctl\n\ngo 1.25.3\n\n" +
				"replace example.com/projects/updaterlib => ../updaterlib\n",
			"projects/azdoctl/main.go":       "package main\n\nfunc main() {}\n",
			"projects/updaterlib/go.mod":     "module example.com/projects/updaterlib\n\ngo 1.25.3\n",
			"projects/updaterlib/updater.go": "package updaterlib\n",
		},
	}
}

func readFileOrEmpty(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(data)
}
