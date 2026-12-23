//go:build golden && linux

package golden

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// goldenGenerateAllTests port the former init-* golden cases onto the
// non-interactive `gol generate all` batch. Each case scaffolds a
// repo, runs `generate all`, and compares the requested files against the
// golden tree — byte-for-byte, since generate all writes exactly what the old
// init wizard's generation half did.
var goldenGenerateAllTests = []struct {
	name       string
	fixture    repoFixture
	goldenDir  string   // relative to testdata/
	checkFiles []string // which generated files to compare
}{
	{
		name: "full pipeline",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/api", "charts/my-chart", "containers/runner"},
			files: map[string]string{
				"projects/api/go.mod":                  "module example.com/api\n\ngo 1.25.3\n",
				"charts/my-chart/Chart.yaml":           "apiVersion: v2\nname: my-chart\nversion: 1.0.0\n",
				"containers/runner/Dockerfile":         "FROM scratch\nLABEL golem.depends-on=\"api\"\n",
				"containers/runner/Dockerfile.aliases": "legacy-runner\n",
			},
		},
		goldenDir:  "generate-all-full-pipeline",
		checkFiles: []string{"taskfile.yml", ".gitignore", ".github/workflows/ci.yaml"},
	},
	{
		// Regression net: `LanguagePnpm` is a first-class build language
		// (internal/builder/language.go), detected via pnpm-lock.yaml, yet no
		// golden pinned what `generate all` emits for it. This fails if the
		// taskfile generator stops emitting `gol build pnpm <project>` for a
		// pnpm project, mis-detects it as another language, or drops it from
		// build-projects' deps — none of which any existing fixture would catch.
		name: "pnpm only",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/web"},
			files: map[string]string{
				"projects/web/package.json":   "{\n  \"name\": \"web\",\n  \"version\": \"1.0.0\"\n}\n",
				"projects/web/pnpm-lock.yaml": "lockfileVersion: \"9.0\"\n",
			},
		},
		goldenDir:  "generate-all-pnpm",
		checkFiles: []string{"taskfile.yml", ".gitignore", ".github/workflows/ci.yaml"},
	},
	{
		name: "charts only",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"charts/my-chart"},
			files: map[string]string{
				"charts/my-chart/Chart.yaml": "apiVersion: v2\nname: my-chart\nversion: 1.0.0\n",
			},
		},
		goldenDir:  "generate-all-charts-only",
		checkFiles: []string{"taskfile.yml"},
	},
	{
		name: "go only",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/api"},
			files: map[string]string{
				"projects/api/go.mod": "module example.com/api\n\ngo 1.25.3\n",
			},
		},
		goldenDir:  "generate-all-go-only",
		checkFiles: []string{"taskfile.yml", ".gitignore"},
	},
	{
		name: "java only",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/svc"},
			files: map[string]string{
				"projects/svc/pom.xml": "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<project>\n  <packaging>war</packaging>\n</project>\n",
			},
		},
		goldenDir:  "generate-all-java-only",
		checkFiles: []string{"taskfile.yml", ".gitignore", ".github/workflows/ci.yaml"},
	},
	{
		name: "dotnet only",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/app"},
			files: map[string]string{
				"projects/app/app.csproj": "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<Project Sdk=\"Microsoft.NET.Sdk\">\n  <PropertyGroup>\n    <OutputType>Exe</OutputType>\n  </PropertyGroup>\n</Project>\n",
			},
		},
		goldenDir:  "generate-all-dotnet-only",
		checkFiles: []string{"taskfile.yml", ".gitignore", ".github/workflows/ci.yaml"},
	},
	{
		name: "python uv",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/svc"},
			files: map[string]string{
				"projects/svc/pyproject.toml": "[project]\nname = \"svc\"\nversion = \"0.0.0\"\n",
				"projects/svc/uv.lock":        "",
			},
		},
		goldenDir:  "generate-all-python-uv",
		checkFiles: []string{"taskfile.yml", ".gitignore", ".github/workflows/ci.yaml"},
	},
	{
		name: "python poetry",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/svc"},
			files: map[string]string{
				"projects/svc/pyproject.toml": "[tool.poetry]\nname = \"svc\"\nversion = \"0.0.0\"\n",
			},
		},
		goldenDir:  "generate-all-python-poetry",
		checkFiles: []string{"taskfile.yml", ".gitignore", ".github/workflows/ci.yaml"},
	},
	{
		name: "python requirements",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/svc"},
			files: map[string]string{
				"projects/svc/requirements.txt": "requests\n",
			},
		},
		goldenDir:  "generate-all-python-requirements",
		checkFiles: []string{"taskfile.yml", ".gitignore", ".github/workflows/ci.yaml"},
	},
	{
		name: "multi project",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/api", "projects/svc", "charts/my-chart", "containers/runner"},
			files: map[string]string{
				"projects/api/go.mod":          "module example.com/api\n\ngo 1.25.3\n",
				"projects/svc/pom.xml":         "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<project>\n  <packaging>war</packaging>\n</project>\n",
				"charts/my-chart/Chart.yaml":   "apiVersion: v2\nname: my-chart\nversion: 1.0.0\n",
				"containers/runner/Dockerfile": "FROM scratch\n",
			},
		},
		goldenDir:  "generate-all-multi-project",
		checkFiles: []string{"taskfile.yml", ".github/workflows/ci.yaml"},
	},
	{
		// A single repo exercising every supported project language at once
		// (Go, Java, .NET, Python) so the generated taskfile, CI workflow and
		// language-aware sonar exclusions are all covered together. The remote
		// URL gives the sonar generator a project key to emit.
		name: "all languages",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs: []string{
				"projects/go-api", "projects/java-svc",
				"projects/dotnet-app", "projects/py-svc",
			},
			files: map[string]string{
				"projects/go-api/go.mod":         "module example.com/go-api\n\ngo 1.25.3\n",
				"projects/java-svc/pom.xml":      "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<project>\n  <packaging>war</packaging>\n</project>\n",
				"projects/dotnet-app/app.csproj": "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<Project Sdk=\"Microsoft.NET.Sdk\">\n  <PropertyGroup>\n    <OutputType>Exe</OutputType>\n  </PropertyGroup>\n</Project>\n",
				"projects/py-svc/pyproject.toml": "[project]\nname = \"py-svc\"\nversion = \"0.0.0\"\n",
				"projects/py-svc/uv.lock":        "",
			},
			remoteURL: "git@github.com:duplicateguid/widget-service.git",
		},
		goldenDir: "generate-all-languages",
		checkFiles: []string{
			"taskfile.yml", ".gitignore",
			".github/workflows/ci.yaml", "sonar-project.properties",
		},
	},
	{
		name: "containers no projects",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"containers/nginx"},
			files: map[string]string{
				"containers/nginx/Dockerfile":         "FROM nginx:latest\n",
				"containers/nginx/Dockerfile.aliases": "web-server\n",
			},
		},
		goldenDir:  "generate-all-containers-no-deps",
		checkFiles: []string{".github/workflows/ci.yaml"},
	},
	{
		name: "sonar create",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/api", "projects/svc"},
			files: map[string]string{
				"projects/api/go.mod":  "module example.com/api\n\ngo 1.25.3\n",
				"projects/svc/pom.xml": "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<project>\n  <packaging>war</packaging>\n</project>\n",
			},
			remoteURL: "git@github.com:duplicateguid/widget-service.git",
		},
		goldenDir:  "generate-all-sonar-create",
		checkFiles: []string{"sonar-project.properties"},
	},
	{
		name: "sonar merge preserves valid file",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/api", "projects/svc"},
			files: map[string]string{
				"projects/api/go.mod":  "module example.com/api\n\ngo 1.25.3\n",
				"projects/svc/pom.xml": "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<project>\n  <packaging>war</packaging>\n</project>\n",
				// A realistic, hand-tuned file (go + java) modelled on a real
				// repo. Every managed key is already present, so generate all
				// must leave it byte-for-byte unchanged.
				"sonar-project.properties": "sonar.sources=projects/api,projects/svc\n" +
					"sonar.exclusions=\\\n" +
					"  projects/svc/src/test/**/*,\\\n" +
					"  # Exclude generated classes\n" +
					"  projects/**/*_test.go,\\\n" +
					"  projects/**/*_mock.go\n" +
					"sonar.tests=projects/svc/src/test,projects/api\n\n" +
					"# Java specific properties\n" +
					"sonar.java.binaries=projects/svc/target/classes\n" +
					"sonar.coverage.jacoco.xmlReportPaths=projects/svc/target/jacoco-report/jacoco.xml\n\n" +
					"sonar.projectKey=duplicateguid:widget-service\n" +
					"sonar.devops.platform=duplicateguid\n\n" +
					"# Go project configuration\n" +
					"sonar.go.coverage.reportPaths=artifacts/api/test-results/*coverage.out\n",
			},
		},
		goldenDir:  "generate-all-sonar-merge",
		checkFiles: []string{"sonar-project.properties"},
	},
}

// TestGenerateAllGolden runs `gol generate all` against each ported fixture
// and asserts the generated files match their golden counterparts. It is the
// batch analog of the per-sub TestGenerateGolden suite.
func TestGenerateAllGolden(t *testing.T) {
	for _, tt := range goldenGenerateAllTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := tt.fixture.scaffold(t)
			_, exitCode := runGolemWithStubs(t, dir, nil, "generate", "all")
			if exitCode != 0 {
				t.Fatalf("gol generate all exited with %d", exitCode)
			}
			for _, file := range tt.checkFiles {
				got := normalizeGolden(readFileBytes(t, filepath.Join(dir, file)))
				golden := filepath.Join("testdata", tt.goldenDir, file)
				if *update {
					writeGolden(t, golden, got)
					continue
				}
				want := normalizeGolden(readFileBytes(t, golden))
				if !bytes.Equal(got, want) {
					t.Errorf("%s drifted from golden:\n%s", file, diffText(want, got))
				}
			}
		})
	}
}

// TestGenerateAllCIThinUnionPermissions locks in the thin default's permissions
// resolution for thin repos (F7 / decision D5): the single meta-call job in the
// generated ci.yaml grants the explicit UNION of every leaf scope, since GitHub
// caps a called reusable workflow's token to its caller's grant transitively.
// The per-job least-privilege blocks for the fat orchestrator are asserted
// separately against the `gol eject ci` output (T4).
func TestGenerateAllCIThinUnionPermissions(t *testing.T) {
	t.Parallel()
	fixture := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{"projects/api"},
		files:       map[string]string{"projects/api/go.mod": goGoMod},
	}
	dir := fixture.scaffold(t)
	_, exitCode := runGolemWithStubs(t, dir, nil, "generate", "all")
	if exitCode != 0 {
		t.Fatalf("gol generate all exited with %d", exitCode)
	}

	ci := string(readFileBytes(t, filepath.Join(dir, ".github/workflows/ci.yaml")))

	// A single meta-call job that passes only the golem token.
	if !strings.Contains(ci, "uses: duplicateguid/golem/.github/workflows/golem-ci.yaml@") {
		t.Errorf("thin ci.yaml missing single meta-workflow call:\n%s", ci)
	}
	if !strings.Contains(ci, "    secrets:\n      GOLEM_TOKEN: ${{ secrets.GOLEM_TOKEN }}\n    permissions:\n") {
		t.Errorf("thin ci.yaml does not pass GOLEM_TOKEN alone:\n%s", ci)
	}

	// The single job declares the union permissions block (D5).
	union := "    permissions:\n      actions: write\n      contents: write\n      packages: write\n      pages: write\n      id-token: write"
	if !strings.Contains(ci, union) {
		t.Errorf("thin ci.yaml missing union permissions block:\n%s\n--- full ---\n%s", union, ci)
	}

	// The thin wrapper never inlines the fat orchestrator's leaf jobs.
	for _, absent := range []string{"set_version:", "build_projects:", "publish_release:"} {
		if strings.Contains(ci, absent) {
			t.Errorf("thin ci.yaml unexpectedly inlines fat job %q:\n%s", absent, ci)
		}
	}
}
