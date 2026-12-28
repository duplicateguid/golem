//go:build golden && linux

package golden

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// goGoMod is a minimal Go module fixture file used across generate fixtures.
const goGoMod = "module example.com/api\n\ngo 1.25.3\n"

var goldenGenerateTests = []struct {
	name       string
	fixture    repoFixture
	args       []string // golem args, e.g. {"generate", "taskfile"}
	goldenDir  string   // relative to testdata/
	checkFiles []string // generated files to compare against golden
}{
	{
		name: "taskfile go",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/api"},
			files:       map[string]string{"projects/api/go.mod": goGoMod},
		},
		args:       []string{"generate", "taskfile"},
		goldenDir:  "generate-taskfile",
		checkFiles: []string{"taskfile.yml"},
	},
	{
		name: "gitignore",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/api"},
			files:       map[string]string{"projects/api/go.mod": goGoMod},
		},
		args:       []string{"generate", "gitignore"},
		goldenDir:  "generate-gitignore",
		checkFiles: []string{".gitignore"},
	},
	{
		name: "ci",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/api"},
			files:       map[string]string{"projects/api/go.mod": goGoMod},
		},
		args:       []string{"generate", "ci"},
		goldenDir:  "generate-ci",
		checkFiles: []string{".github/workflows/ci.yaml"},
	},
	{
		name: "docs workflow",
		fixture: repoFixture{
			versionYAML: "major: 1\nminor: 0\npatch: 0\n",
			dirs:        []string{"projects/api"},
			files:       map[string]string{"projects/api/go.mod": goGoMod},
		},
		args:       []string{"generate", "docs-workflow"},
		goldenDir:  "generate-docs-workflow",
		checkFiles: []string{".github/workflows/documentation.yaml"},
	},
}

func TestGenerateGolden(t *testing.T) {
	for _, tt := range goldenGenerateTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := tt.fixture.scaffold(t)
			_, exitCode := runGolemWithStubs(t, dir, nil, tt.args...)
			if exitCode != 0 {
				t.Fatalf("gol %v exited with %d", tt.args, exitCode)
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

// TestGenerateOverwriteGuard verifies that overwrite-style generators refuse to
// clobber an existing unmarked file without --update, and overwrite it with
// --update.
func TestGenerateOverwriteGuard(t *testing.T) {
	cases := []struct {
		name    string
		sub     string
		relPath string
	}{
		{"ci", "ci", ".github/workflows/ci.yaml"},
		{"docs-workflow", "docs-workflow", ".github/workflows/documentation.yaml"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fixture := repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
				dirs:        []string{"projects/api"},
				files: map[string]string{
					"projects/api/go.mod": goGoMod,
					tc.relPath:            "# user-edited workflow\n",
				},
			}
			dir := fixture.scaffold(t)
			target := filepath.Join(dir, tc.relPath)

			// Without --update: file must be left untouched, exit 0.
			_, code := runGolemWithStubs(t, dir, nil, "generate", tc.sub)
			if code != 0 {
				t.Fatalf("generate %s without --update exited %d", tc.sub, code)
			}
			if got := string(readFileBytes(t, target)); got != "# user-edited workflow\n" {
				t.Errorf("file was modified without --update:\n%s", got)
			}

			// With --update: file is overwritten from the template.
			_, code = runGolemWithStubs(t, dir, nil, "generate", tc.sub, "--update")
			if code != 0 {
				t.Fatalf("generate %s --update exited %d", tc.sub, code)
			}
			if got := string(readFileBytes(t, target)); got == "# user-edited workflow\n" {
				t.Error("file was not overwritten with --update")
			}
		})
	}
}

// TestGenerateDocsUpdateRunsHugoMod verifies that `generate docs --update` on a
// docs site of another theme leaves its layouts alone, says how to convert it
// and invokes the stubbed hugo binary with `mod get -u` / `mod tidy`.
func TestGenerateDocsUpdateRunsHugoMod(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "hugo-calls.log")
	hugoStubDir := stubHugoRecorder(t, logPath)

	// The version `generate docs --update` bumps docs/go.mod to is the Go
	// toolchain the golem artifact was built with. Learn it from the binary
	// under test rather than hardcoding a value that drifts with the build
	// container. floorGoVersion is a Go release far below any plausible build
	// toolchain, so a working bump must raise the directive up to the target
	// and a regressed (skipped/no-op) bump leaves it at the floor.
	const floorGoVersion = "1.21"
	target := targetGoVersion(t)
	if target == floorGoVersion {
		t.Fatalf("target Go %q must differ from the fixture floor %q for a meaningful bump assertion",
			target, floorGoVersion)
	}

	fixture := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{"docs/content/docs"},
		files: map[string]string{
			"docs/hugo.toml":                 "# user hugo config\n",
			"docs/go.mod":                    "module docs\n\ngo " + floorGoVersion + "\n",
			"docs/content/docs/_index.md":    "# user content\n",
			"docs/layouts/_default/old.html": "stale\n",
		},
	}
	dir := fixture.scaffold(t)

	// Pin the local Go the subprocess sees at or above the target so
	// bumpDocsGoVersion cannot legitimately skip on a version-skewed runner: it
	// refuses to raise the directive above the locally installed toolchain.
	goStubDir := stubGoVersion(t, "go1.99.0")

	out, code := runGolemWithStubs(t, dir, []string{hugoStubDir, goStubDir}, "generate", "docs", "--update")
	if code != 0 {
		t.Fatalf("generate docs --update exited %d", code)
	}

	// golem writes no layout; the site's own stay as they are.
	if _, err := os.Stat(filepath.Join(dir, "docs", "layouts", "_default", "baseof.html")); !os.IsNotExist(err) {
		t.Errorf("a layout was written into an existing site (err %v)", err)
	}
	if got := string(readFileBytes(t, filepath.Join(dir, "docs", "layouts", "_default", "old.html"))); got != "stale\n" {
		t.Errorf("a layout was changed: %q", got)
	}
	if !strings.Contains(out, "moving-an-existing-docs-site-to-arcane-docs") {
		t.Errorf("the output does not say how to convert the site:\n%s", out)
	}
	// User content and hugo.toml are untouched.
	if got := string(readFileBytes(t, filepath.Join(dir, "docs", "hugo.toml"))); got != "# user hugo config\n" {
		t.Errorf("hugo.toml was modified: %s", got)
	}
	if got := string(readFileBytes(t, filepath.Join(dir, "docs", "content", "docs", "_index.md"))); got != "# user content\n" {
		t.Errorf("user content was modified: %s", got)
	}
	// hugo mod commands were invoked.
	calls := string(readFileBytes(t, logPath))
	if !strings.Contains(calls, "mod get -u") || !strings.Contains(calls, "mod tidy") {
		t.Errorf("expected hugo mod get -u and mod tidy, got:\n%s", calls)
	}

	// docs/go.mod was bumped from the stale floor up to the target toolchain the
	// artifact reports. Asserting equality with the learned target (which we
	// checked differs from the floor) proves the directive both moved and landed
	// on the exact expected version, independent of which Go built the artifact.
	goMod := string(readFileBytes(t, filepath.Join(dir, "docs", "go.mod")))
	if got := goDirective(goMod); got != target {
		t.Errorf("docs/go.mod Go version = %q, want the target toolchain %q; full file:\n%s",
			got, target, goMod)
	}
}

// TestGenerateDocsUpdateOfArcaneSite verifies that `generate docs --update` on
// a site that imports arcane-docs raises the go directive, runs no Hugo module
// command and lists the unedited golem files that override the theme.
func TestGenerateDocsUpdateOfArcaneSite(t *testing.T) {
	t.Parallel()
	logPath := filepath.Join(t.TempDir(), "hugo-calls.log")
	hugoStubDir := stubHugoRecorder(t, logPath)
	const layout = "docs/layouts/index.html"
	previous := previousNameFiles(t)[layout]
	const config = "[[module.imports]]\npath = \"udit.ca/arcane-docs\"\n"

	fixture := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		files: map[string]string{
			"docs/hugo.toml": config,
			"docs/go.mod":    "module docs\n\ngo 1.21\n",
			layout:           previous,
		},
	}
	dir := fixture.scaffold(t)

	out, code := runGolemWithStubs(t, dir, []string{hugoStubDir, stubGoVersion(t, "go1.99.0")},
		"generate", "docs", "--update")
	if code != 0 {
		t.Fatalf("generate docs --update exited %d:\n%s", code, out)
	}
	if !strings.Contains(out, layout+" is an unedited golem file") {
		t.Errorf("the leftover layout is not listed:\n%s", out)
	}
	if calls, err := os.ReadFile(logPath); err == nil && strings.Contains(string(calls), "mod ") {
		t.Errorf("hugo mod ran on an arcane site:\n%s", calls)
	}
	if got := string(readFileBytes(t, filepath.Join(dir, layout))); got != previous {
		t.Errorf("the leftover layout was changed:\n%s", got)
	}
	if got := string(readFileBytes(t, filepath.Join(dir, "docs", "hugo.toml"))); got != config {
		t.Errorf("hugo.toml was rewritten: %q", got)
	}
	if got := goDirective(string(readFileBytes(t, filepath.Join(dir, "docs", "go.mod")))); got == "1.21" {
		t.Error("the go directive of docs/go.mod was not raised")
	}
	if _, err := os.Stat(filepath.Join(dir, "docs", "go.sum")); !os.IsNotExist(err) {
		t.Errorf("go.sum was written (err %v)", err)
	}
}

// targetGoVersion discovers the Go toolchain version the golem artifact under
// test stamps into a freshly scaffolded docs/go.mod. That value is exactly what
// `generate docs --update` bumps an existing docs/go.mod to, so learning it from
// the binary keeps the bump assertion independent of whichever Go built the
// artifact.
func targetGoVersion(t *testing.T) string {
	t.Helper()
	fixture := repoFixture{versionYAML: "major: 1\nminor: 0\npatch: 0\n"}
	dir := fixture.scaffold(t)
	if _, code := runGolemWithStubs(t, dir, nil, "generate", "docs"); code != 0 {
		t.Fatalf("generate docs (fresh scaffold) exited %d", code)
	}
	goMod := string(readFileBytes(t, filepath.Join(dir, "docs", "go.mod")))
	v := goDirective(goMod)
	if v == "" {
		t.Fatalf("freshly generated docs/go.mod has no go directive:\n%s", goMod)
	}
	return v
}

// goDirective returns the version from the module-level `go` directive in a
// go.mod file's contents (e.g. "1.27.1"), or "" when absent. It matches only a
// column-0 `go ` line, so tab-indented require-block entries are ignored.
func goDirective(goMod string) string {
	for _, line := range strings.Split(goMod, "\n") {
		if rest, ok := strings.CutPrefix(line, "go "); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// stubGoVersion writes a `go` stub that answers `go env GOVERSION` with the
// given version and delegates every other invocation to the real go toolchain,
// then returns the directory to prepend to PATH. Only `go env GOVERSION` is
// shelled during generate docs, so this deterministically controls the local Go
// version bumpDocsGoVersion compares against without disturbing anything else.
func stubGoVersion(t *testing.T, goVersion string) string {
	t.Helper()
	dir := t.TempDir()
	passthrough := "exit 0\n"
	if realGo, err := exec.LookPath("go"); err == nil {
		passthrough = "exec " + realGo + " \"$@\"\n"
	}
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = \"env\" ] && [ \"$2\" = \"GOVERSION\" ]; then\n" +
		"  echo \"" + goVersion + "\"\n" +
		"  exit 0\n" +
		"fi\n" + passthrough
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte(script), 0o755); err != nil {
		t.Fatalf("write go stub: %v", err)
	}
	return dir
}

// stubHugoRecorder writes a hugo stub that appends its arguments to logPath and
// exits 0, then returns the directory to prepend to PATH.
func stubHugoRecorder(t *testing.T, logPath string) string {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\necho \"$@\" >> \"" + logPath + "\"\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "hugo"), []byte(script), 0o755); err != nil {
		t.Fatalf("write hugo stub: %v", err)
	}
	return dir
}

// TestGenerateDocsKeepsAnExistingMiseToml verifies that a new docs site leaves a
// repository's own mise.toml alone and prints the lines to add to it, both from
// `generate docs` and from `generate all`.
func TestGenerateDocsKeepsAnExistingMiseToml(t *testing.T) {
	t.Parallel()
	const own = "[tools]\nnode = \"24\"\n"
	for _, args := range [][]string{{"generate", "docs"}, {"generate", "all"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			fixture := repoFixture{
				versionYAML: "major: 1\nminor: 0\npatch: 0\n",
				files:       map[string]string{"mise.toml": own},
			}
			dir := fixture.scaffold(t)

			out, code := runGolemWithStubs(t, dir, nil, args...)
			if code != 0 {
				t.Fatalf("%v exited %d:\n%s", args, code, out)
			}
			if got := string(readFileBytes(t, filepath.Join(dir, "mise.toml"))); got != own {
				t.Errorf("mise.toml was changed: %q", got)
			}
			for _, want := range []string{"mise.toml already exists", `hugo = "`, `"github:sass/dart-sass" = "`} {
				if !strings.Contains(out, want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "docs", "hugo.toml")); err != nil {
				t.Errorf("the site was not scaffolded: %v", err)
			}
		})
	}
}
