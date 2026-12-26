package scanpaths

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/log"
	"github.com/spf13/viper"

	"udit.ca/golem/internal/config"
	"udit.ca/golem/internal/layout"
)

// loadedRunner loads the config, which has no file, before the tests run, so
// that the seeded exclusions come from its defaults as in a command.
type loadedRunner struct{ *testing.M }

func (r loadedRunner) Run() int {
	if err := config.InitConfig(); err != nil {
		panic(err)
	}
	return r.M.Run()
}

func TestMain(m *testing.M) {
	os.Exit(config.RunIsolated(loadedRunner{m}))
}

// loadUserConfig loads a config.yaml with content for the rest of the test.
func loadUserConfig(t *testing.T, content string) {
	t.Helper()
	configDir := t.TempDir()
	write(t, configDir, map[string]string{config.FileName: content})
	load := func(dir string) {
		viper.Reset()
		config.SetConfigDir(dir)
		if err := config.InitConfig(); err != nil {
			t.Fatal(err)
		}
	}
	load(configDir)
	t.Cleanup(func() { load("") })
}

func added(rel string) Path { return Path{Rel: rel, IsDir: true, UserAdded: true} }

func TestResolveUserConfig(t *testing.T) {
	const seed = ".git, artifacts/sboms, artifacts/sarif, artifacts/logs"
	seedPaths := []Path{dir(".git"), dir("artifacts/logs"), dir("artifacts/sarif"), dir("artifacts/sboms")}
	files := map[string]string{
		".git/HEAD":                    "",
		"artifacts/sboms/a.json":       "",
		"artifacts/sarif/a.sarif":      "",
		"artifacts/logs/a.log":         "",
		"artifacts/test-results/a.xml": "",
		"vendor/old/go.mod":            "",
		sourceFile:                     "",
	}
	results := dir("artifacts/test-results")
	tests := []struct {
		name string
		// user and repository are the two lists, as the inside of a YAML list.
		user, repository string
		want             []Path
	}{
		{"seed alone", seed, "", append(slices.Clone(seedPaths), results)},
		{"entry added to the seed", seed + ", vendor/old", "", append(slices.Clone(seedPaths), results, added("vendor/old"))},
		{"seeded entry removed", "artifacts/sboms, artifacts/sarif, artifacts/logs", "", append(slices.Clone(seedPaths[1:]), results)},
		{"emptied list leaves the computed rules", "", "", []Path{results}},
		{"duplicate of a repository entry", "vendor", "vendor", []Path{results, dir("vendor")}},
		{"duplicate of a computed path", "artifacts/test-results", "", []Path{results}},
		{"repeated entry", "vendor, vendor/", "", []Path{results, added("vendor")}},
		{"inside a repository entry", "vendor/old", "vendor", []Path{results, dir("vendor")}},
		{"around a repository entry", "vendor", "vendor/old", []Path{results, added("vendor")}},
		{"around seeded and computed paths", seed + ", artifacts", "", []Path{dir(".git"), added("artifacts")}},
		{"missing path", "absent", "", []Path{results}},
		{"invalid entry beside a valid one", "../other, vendor", "", []Path{results, added("vendor")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("GIT_CEILING_DIRECTORIES", os.TempDir())
			loadUserConfig(t, "scan:\n  exclude: ["+tt.user+"]\n")
			root := repo(t, files)
			write(t, root, map[string]string{layout.FileName: "scan:\n  exclude: [" + tt.repository + "]\n"})
			want := slices.Clone(tt.want)
			slices.SortFunc(want, func(a, b Path) int { return strings.Compare(a.Rel, b.Rel) })
			assertPaths(t, Resolve(root), want...)
		})
	}
}

func TestResolveUserConfigKeepsPnpmStore(t *testing.T) {
	const modules = "projects/a/" + nodeModulesDir
	files := map[string]string{
		"projects/a/" + PnpmStoreDir + "/v11/files/00/a": "",
		modules + "/" + modulesFile:                      `{"virtualStoreDir":".pnpm"}`,
		modules + "/.pnpm/a":                             "",
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", os.TempDir())
	loadUserConfig(t, "scan:\n  exclude: ["+modules+"]\n")
	assertPaths(t, Resolve(repo(t, files)), added(modules))
}

func TestLogSkipped(t *testing.T) {
	loadUserConfig(t, "")
	var out bytes.Buffer
	level := log.GetLevel()
	log.SetOutput(&out)
	log.SetLevel(log.InfoLevel)
	t.Cleanup(func() {
		log.SetOutput(os.Stderr)
		log.SetLevel(level)
	})
	paths := []Path{dir(".git"), added("vendor")}

	LogSkipped("Skipped", paths)
	got := out.String()
	for _, want := range []string{"path=vendor", layout.ScanExcludeKey, filepath.Base(config.ConfigFilePath())} {
		if !strings.Contains(got, want) {
			t.Errorf("log misses %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "path=.git") {
		t.Errorf("a path the user did not add is logged at info level:\n%s", got)
	}

	log.SetLevel(log.DebugLevel)
	LogSkipped("Skipped", paths)
	if !strings.Contains(out.String(), "path=.git") {
		t.Errorf("debug log misses .git:\n%s", out.String())
	}
}
