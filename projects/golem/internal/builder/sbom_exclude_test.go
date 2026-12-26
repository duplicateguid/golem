package builder

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/log"
	"github.com/spf13/viper"

	"udit.ca/golem/internal/artifactmanifest"
	"udit.ca/golem/internal/layout"
)

const (
	testSBOMRepo    = "repo"
	testSBOMVersion = "1.0.0"
	testAppDir      = "artifacts/projects/app/"
	testGoMod       = "go.mod"
)

// writeSBOMTestFile writes content to rel below root, creating its directory.
func writeSBOMTestFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	name := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return name
}

func gitInSBOMTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{
		"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false",
	}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// captureSBOMLog returns everything logged at the given level and above.
func captureSBOMLog(t *testing.T, at log.Level) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	level := log.GetLevel()
	log.SetOutput(&out)
	log.SetLevel(at)
	t.Cleanup(func() {
		log.SetOutput(os.Stderr)
		log.SetLevel(level)
	})
	return &out
}

// captureSBOMStdout returns what run prints to stdout.
func captureSBOMStdout(t *testing.T, run func()) string {
	t.Helper()
	out, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = out
	defer func() { os.Stdout = stdout }()

	run()

	if _, err := out.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	printed, err := io.ReadAll(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(printed)
}

// excludesOf runs GenerateRepoSBOM against a fake syft and returns the values of
// its --exclude flags.
func excludesOf(t *testing.T, root, outputDir string) []string {
	t.Helper()
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()
	if err := GenerateRepoSBOM(root, testSBOMRepo, testSBOMVersion, outputDir); err != nil {
		t.Fatalf("GenerateRepoSBOM: %v", err)
	}
	if len(fake.Args) != 1 {
		t.Fatalf("got %d commands, want 1", len(fake.Args))
	}
	var excludes []string
	for i, arg := range fake.Args[0] {
		if arg == "--exclude" {
			excludes = append(excludes, fake.Args[0][i+1])
		}
	}
	return excludes
}

func assertExcludes(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("excludes = %q, want %q", got, want)
	}
}

func TestGenerateRepoSBOM_ExcludesWorktreeAndStaleArtifacts(t *testing.T) {
	root := t.TempDir()
	writeSBOMTestFile(t, root, testGoMod, "module example.com/app\n")
	gitInSBOMTest(t, root, "init", "-q")
	gitInSBOMTest(t, root, "add", testGoMod)
	gitInSBOMTest(t, root, "commit", "-q", "-m", "init")
	gitInSBOMTest(t, root, "worktree", "add", "-q", "--detach", "trees/old")

	stale := writeSBOMTestFile(t, root, testAppDir+"app-old", "old")
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(stale, past, past); err != nil {
		t.Fatal(err)
	}
	writeSBOMTestFile(t, root, testAppDir+"app", "current")
	writeSBOMTestFile(t, root, testAppDir+artifactmanifest.FileName, `{"version":1,"entries":["app"]}`)
	logged := captureSBOMLog(t, log.DebugLevel)

	var got []string
	printed := captureSBOMStdout(t, func() {
		got = excludesOf(t, root, filepath.Join(root, SBOMOutputDir))
	})

	assertExcludes(t, got, []string{
		"./.git/**", "./artifacts/projects/app/app-old", "./artifacts/sboms/**", "./trees/old/**",
	})
	if want := "Skipping 4 path(s) in the repository SBOM\n"; !strings.Contains(printed, want) {
		t.Errorf("stdout misses %q:\n%s", want, printed)
	}
	if want := "path=trees/old"; !strings.Contains(logged.String(), want) {
		t.Errorf("log misses %q:\n%s", want, logged)
	}
}

func TestGenerateRepoSBOM_WarnsWhenExclusionsUnreliable(t *testing.T) {
	const warning = "syft ignores exclusions"
	tests := []struct {
		name string
		dir  string
		want bool
	}{
		{"plain root", "plain", false},
		{"pattern syntax in root", "re[po]", true},
		{"lone closing bracket and brace in root", "re]po}", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), tt.dir)
			writeSBOMTestFile(t, root, testGoMod, "module example.com/app\n")
			// The level `gol build` sets without --verbose.
			logged := captureSBOMLog(t, log.ErrorLevel)

			excludesOf(t, root, filepath.Join(root, SBOMOutputDir))

			if got := strings.Contains(logged.String(), warning); got != tt.want {
				t.Errorf("warned = %v, want %v:\n%s", got, tt.want, logged)
			}
		})
	}
}

func TestGenerateRepoSBOM_UserConfigExclusions(t *testing.T) {
	const (
		added    = "vendor"
		seededIn = "artifacts/sboms"
		perPath  = "Skipped in the repository SBOM: "
		addedRow = perPath + added + " (" + layout.ScanExcludeKey + " in "
	)
	tests := []struct {
		name string
		dir  string
		// exclude is the value of scan.exclude in the user config.
		exclude any
		printed []string
		logged  []string
		// unprinted are texts stdout must not hold.
		unprinted []string
	}{
		{"added path beside a seeded one", testSBOMRepo, []string{seededIn, added},
			[]string{addedRow}, nil, []string{perPath + seededIn}},
		{"invalid entry", testSBOMRepo, []string{"../other", added},
			[]string{addedRow}, []string{"invalid entry", "../other"}, nil},
		{"value is not a list", testSBOMRepo, added,
			nil, []string{"is not a list"}, []string{perPath}},
		{"exclusions unreliable", "re[po]", []string{added},
			nil, []string{"syft ignores exclusions"}, []string{perPath}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), tt.dir)
			writeSBOMTestFile(t, root, added+"/"+testGoMod, "module example.com/old\n")
			writeSBOMTestFile(t, root, seededIn+"/old"+SPDXFileSuffix, "")
			viper.Set(layout.ScanExcludeKey, tt.exclude)
			t.Cleanup(viper.Reset)
			// The level `gol build` sets without --verbose.
			logged := captureSBOMLog(t, log.ErrorLevel)

			printed := captureSBOMStdout(t, func() {
				excludesOf(t, root, filepath.Join(root, SBOMOutputDir))
			})

			for _, want := range tt.printed {
				if !strings.Contains(printed, want) {
					t.Errorf("stdout misses %q:\n%s", want, printed)
				}
			}
			for _, unwanted := range tt.unprinted {
				if strings.Contains(printed, unwanted) {
					t.Errorf("stdout holds %q:\n%s", unwanted, printed)
				}
			}
			for _, want := range tt.logged {
				if !strings.Contains(logged.String(), want) {
					t.Errorf("log misses %q:\n%s", want, logged)
				}
			}
		})
	}
}
