//go:build integration && linux

package integration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// This file holds the real-binary end-to-end coverage for three defects in which
// `gol build` reported something other than what it did:
//
//   - `gol build images` refused a repository `gol build` builds.
//   - concurrent builds of one project silently dropped a platform binary.
//   - a failed run never named what it therefore did not attempt.

// ---------- the two entry points must agree ----------

// TestBuildImagesAgreesWithPipelineOnStaging is the reproduction. A
// repository with containers and no taskfile builds through `gol build`; it
// must not be refused by `gol build images`.
//
// The assertion is on the staging phase rather than the final exit code, because
// the container build that follows needs a docker daemon this test does not
// require. What is pinned is what actually differed: one entry point treated an
// absent stage-artifacts task as fatal and the other did not.
func TestBuildImagesAgreesWithPipelineOnStaging(t *testing.T) {
	t.Parallel()
	dir := containersOnlyFixture().scaffold(t)

	pipelineOut, _ := runGolemWithExit(t, dir, "build", "--skip-validation")
	subcommandOut, _ := runGolemWithExit(t, dir, "build", "images")

	const refused = "stage-artifacts task failed"
	for name, out := range map[string]string{
		"gol build":        pipelineOut,
		"gol build images": subcommandOut,
	} {
		if strings.Contains(out, refused) {
			t.Errorf("%s refused a repository with no stage-artifacts task:\n%s", name, out)
		}
		if !strings.Contains(out, "No stage-artifacts task defined in this repository") {
			t.Errorf("%s did not report that staging was skipped:\n%s", name, out)
		}
	}
}

// TestBuildImagesReportsRealStagingFailure is the other half of that, and the
// half nobody filed: a stage-artifacts task that exists and fails must stop the
// build rather than be discarded. Both entry points must say so.
func TestBuildImagesReportsRealStagingFailure(t *testing.T) {
	requireTask(t)
	t.Parallel()
	dir := containersOnlyFixture().scaffold(t)
	materializeOverride(t, dir, "golem-build-tasks.yaml", "golem-build", map[string]string{
		"stage-artifacts": "sh -c 'echo STAGING_BROKE >&2; exit 7'",
	})

	pipelineOut, pipelineExit := runGolemWithExit(t, dir, "build", "--skip-validation")
	subcommandOut, subcommandExit := runGolemWithExit(t, dir, "build", "images")

	if pipelineExit == 0 {
		t.Errorf("`gol build` exited 0 with a failing stage-artifacts task:\n%s", pipelineOut)
	}
	if subcommandExit == 0 {
		t.Errorf("`gol build images` exited 0 with a failing stage-artifacts task:\n%s", subcommandOut)
	}
	for name, out := range map[string]string{
		"gol build":        pipelineOut,
		"gol build images": subcommandOut,
	} {
		if !strings.Contains(out, "stage-artifacts task failed") {
			t.Errorf("%s did not report the staging failure:\n%s", name, out)
		}
	}
}

// ---------- a failed run names what it did not attempt ----------

// unbuildableProjectsFixture is a repository with two projects, the first of
// which has no recognisable build language and therefore fails immediately. It
// needs no language toolchain, so the failure is the one under test rather than
// a missing compiler.
func unbuildableProjectsFixture() repoFixture {
	return repoFixture{
		versionYAML: golemVersionYAML,
		dirs:        []string{"projects/aaa", "projects/zzz"},
		files: map[string]string{
			"projects/aaa/README.md": "no build system here\n",
			"projects/zzz/go.mod":    "module example.com/zzz\n\ngo 1.21\n",
		},
	}
}

// TestBuildNamesUnattemptedProjects is the reproduction: with two projects
// and the first failing, `grep -c zzz` over the whole run returned 0.
func TestBuildNamesUnattemptedProjects(t *testing.T) {
	t.Parallel()
	dir := unbuildableProjectsFixture().scaffold(t)

	out, exit := runGolemWithExit(t, dir, "build", "--skip-validation")
	if exit == 0 {
		t.Fatalf("expected a non-zero exit for an unbuildable project:\n%s", out)
	}
	want := "1 of 2 projects not attempted after aaa failed: zzz"
	if !strings.Contains(out, want) {
		t.Errorf("run does not say what it did not attempt; want %q in:\n%s", want, out)
	}
}

// ---------- concurrent builds of one project ----------

// TestConcurrentGoBuildsKeepEveryPlatform is the reproduction, run against
// the real binary.
//
// It is corroboration, not the primary evidence: a race reproduced by repetition
// proves nothing on the runs where it happens not to interleave. The
// deterministic instrument is the forced-interleaving unit test in
// internal/builder (TestBuildGoExecutable_ConcurrentSameProjectKeepsEveryPlatform),
// which fails on every pre-fix run. This test exists because the reported
// symptom is two real processes, and that is worth exercising as filed.
func TestConcurrentGoBuildsKeepEveryPlatform(t *testing.T) {
	requireGoToolchain(t)
	t.Parallel()

	dir := standaloneGoAppFixture().scaffold(t)
	// Resolved here, on the test goroutine, because mintakaStubDir uses t.TempDir.
	stubDir := mintakaStubDir(t)
	const rounds = 3

	for round := 0; round < rounds; round++ {
		outA := filepath.Join(dir, "out-a")
		outB := filepath.Join(dir, "out-b")
		for _, p := range []string{outA, outB, filepath.Join(dir, "myapp", "artifacts")} {
			if err := os.RemoveAll(p); err != nil {
				t.Fatalf("cleaning %s: %v", p, err)
			}
		}

		results := runConcurrentBuilds(t, dir, stubDir, outA, outB)
		for i, res := range results {
			if res.err != nil {
				t.Fatalf("round %d build %d failed: %v\n%s", round, i, res.err, res.out)
			}
		}
		// The bug's signature: exit 0 with the linux/amd64 binary gone.
		for _, out := range []string{outA, outB} {
			assertArtifactDirComplete(t, out, "myapp", "myapp.exe")
		}
	}
}

// buildResult is one concurrent build's outcome.
type buildResult struct {
	out string
	err error
}

// runConcurrentBuilds starts two `gol build go` runs against the same project
// with different --artifact-dir values and waits for both.
//
// It drives exec directly rather than through runGolemWithExit because that
// helper reports failures with t.Fatalf, which is not safe off the test
// goroutine; every verdict here is reached on the caller's goroutine.
func runConcurrentBuilds(t *testing.T, dir, stubDir string, artifactDirs ...string) []buildResult {
	t.Helper()
	results := make([]buildResult, len(artifactDirs))
	var wg sync.WaitGroup
	for i, artifactDir := range artifactDirs {
		wg.Add(1)
		go func(idx int, out string) {
			defer wg.Done()
			results[idx] = runBuildGo(dir, stubDir, out)
		}(i, artifactDir)
	}
	wg.Wait()
	return results
}

// runBuildGo runs one `gol build go --local` against the fixture project.
//
// The environment mirrors runGolemWithExit, including the mintaka stub on PATH:
// golem delegates version resolution to mintaka, an external required tool and not
// present in the CI integration image. Omitting it makes this fail on a missing
// tool rather than on the property under test — and only in CI, where a
// developer machine's real mintaka would have hidden it.
func runBuildGo(dir, stubDir, artifactDir string) buildResult {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, golemBin,
		"build", "go",
		"--project-dir", "./myapp",
		"--binary-name", "myapp",
		"--local",
		"--skip-validation",
		"--artifact-dir", artifactDir,
	)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"NO_COLOR=1",
		"HOME="+dir,
		"XDG_CONFIG_HOME="+filepath.Join(dir, ".config"),
		// The XDG default above, pinned explicitly.
		"GOLEM_CONFIG_DIR="+filepath.Join(dir, ".config", "golem"),
		"PATH="+stubDir+string(filepath.ListSeparator)+os.Getenv("PATH"),
		"GOLEM_SKIP_PREFLIGHT=1",
	)
	out, err := cmd.CombinedOutput()
	return buildResult{out: string(out), err: err}
}

// standaloneGoAppFixture is a repository holding one buildable Go executable at
// its root, matching the --project-dir shape the original reproducer uses.
func standaloneGoAppFixture() repoFixture {
	return repoFixture{
		versionYAML: golemVersionYAML,
		dirs:        []string{"myapp"},
		files: map[string]string{
			"myapp/go.mod":  "module example.com/myapp\n\ngo 1.21\n",
			"myapp/main.go": "package main\n\nfunc main() { println(\"hi\") }\n",
		},
	}
}

// assertArtifactDirComplete fails when any expected binary is absent, listing
// what is present so a failure names the platform that was lost.
func assertArtifactDirComplete(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s is missing %s; it contains %v", dir, name, dirEntryNamesIn(t, dir))
		}
	}
}

// dirEntryNamesIn lists a directory for failure messages.
func dirEntryNamesIn(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{"<unreadable: " + err.Error() + ">"}
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// requireGoToolchain skips when no `go` binary is available for the --local
// build path.
func requireGoToolchain(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("`go` not found on PATH; skipping local Go build reproducer")
	}
}
