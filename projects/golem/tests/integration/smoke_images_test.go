//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"udit.ca/golem/internal/builder"
)

const (
	smokeImagesScript = "smoke-test-images.sh"
	smokeImagesStep   = "Smoke test the images"
	bloodArgsStep     = "Test the Blood image's compiler selection"
	bloodArgsTest     = "images/_shared/tests/blood-args.test.sh"
	freeDiskStep      = "Free runner disk space"
	imageSmokeTest    = "tests/smoke.sh"
	runnerImage       = "golem-runner"
)

// TestBuildDockerSmokeTestsImagesBeforePublish pins the gate that keeps an
// image that does not work from being published: the weekly refresh pull request
// merges itself when CI passes, and the bases follow their tags, so nothing else
// looks at a published image before its users do.
func TestBuildDockerSmokeTestsImagesBeforePublish(t *testing.T) {
	where := buildDockerWorkflow + " build"
	job := readWorkflowJob(t, buildDockerWorkflow, "build")
	smoke := findJobStep(t, job, "the smoke tests", stepNamed(smokeImagesStep))
	blood := findJobStep(t, job, "the Blood argument tests", stepNamed(bloodArgsStep))
	free := findJobStep(t, job, "the disk cleanup", stepNamed(freeDiskStep))
	publish := findJobStep(t, job, "the image publish", stepNamed(runnerPublishStep))

	var conditions []string
	for _, name := range runnerBuildSteps {
		build := findJobStep(t, job, "the image build", stepNamed(name))
		requireBefore(t, where, build, free)
		requireBefore(t, where, build, smoke)
		conditions = append(conditions, build.step.If)
	}
	if want := strings.Join(conditions, " || "); normalizeSpace(smoke.step.If) != want {
		t.Errorf("%s: %q runs `if: %s`, want `if: %s` so it runs whenever an image is built",
			where, smokeImagesStep, smoke.step.If, want)
	}
	requireBefore(t, where, free, smoke)
	requireBefore(t, where, smoke, publish)
	requireBefore(t, where, blood, publish)
	requireFailsTheJob(t, where, smoke)
	requireUnconditional(t, where, blood)
	requireUnconditional(t, where, free)
	requireOnlyCommand(t, where, smoke, ".github/scripts/"+smokeImagesScript)
	requireOnlyCommand(t, where, blood, bloodArgsTest)
}

// requireOnlyCommand fails unless the step runs that command and nothing else,
// so no later command can hide its failure.
func requireOnlyCommand(t *testing.T, where string, s indexedStep, want string) {
	t.Helper()
	if cmds := s.step.commands(); !slices.Equal(cmds, []string{want}) {
		t.Errorf("%s: %q runs %q, want %q alone", where, s.step.label(), cmds, want)
	}
}

// Every image of this repository needs a smoke test, and the script runs it
// directly, so it must be executable. golem-runner's is baked into its image.
func TestEveryImageHasAnExecutableSmokeTest(t *testing.T) {
	root := repoRootForGuards(t)
	images, err := builder.DiscoverDockerfiles(filepath.Join(root, "images"))
	if err != nil {
		t.Fatal(err)
	}
	if len(images) == 0 {
		t.Fatal("no images found, so nothing is checked")
	}
	for _, image := range images {
		t.Run(image.Name, func(t *testing.T) {
			if image.Name == runnerImage {
				t.Skip("its smoke test is run by the " + runnerVerifyStep + " step")
			}
			info, err := os.Stat(filepath.Join(image.Dir, imageSmokeTest))
			if err != nil {
				t.Fatalf("images/%s has no smoke test: %v", image.Name, err)
			}
			if info.Mode().Perm()&0o111 == 0 {
				t.Errorf("images/%s/%s is not executable", image.Name, imageSmokeTest)
			}
		})
	}
}

// fakeImagesDocker answers `docker images --quiet <name>` with the IDs in
// $FAKE_IDS/<name>, and fails when $FAKE_DOCKER_FAILS is set.
const fakeImagesDocker = `#!/bin/sh
[ "$1 $2" = "images --quiet" ] || exit 98
[ -z "$FAKE_DOCKER_FAILS" ] || exit 1
[ ! -f "$FAKE_IDS/$3" ] || cat "$FAKE_IDS/$3"
`

// fakeImage is one image of the fake repository.
type fakeImage struct {
	name string
	// ids is what docker lists for it, newest first; empty when not built.
	ids string
	// noTest leaves out the smoke test, and notExecutable its execute bit.
	noTest, notExecutable bool
	// status is what its smoke test exits with.
	status int
}

// runSmokeImages runs the script in a repository holding the images, and returns
// its output, the tests it ran as "<name> <image>" lines, and its error.
func runSmokeImages(t *testing.T, images []fakeImage, env ...string) (string, []string, error) {
	t.Helper()
	dir := t.TempDir()
	repo, bin, ids := filepath.Join(dir, "repo"), filepath.Join(dir, "bin"), filepath.Join(dir, "ids")
	log := filepath.Join(dir, "log")
	script := filepath.Join(repo, ".github", "scripts", smokeImagesScript)
	for _, path := range []string{filepath.Dir(script), filepath.Join(repo, "images"), bin, ids} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, script, readFile(t, guardScript(t, smokeImagesScript)))
	writeJQFixtureExecutable(t, filepath.Join(bin, "docker"), fakeImagesDocker)
	for _, image := range images {
		writeFakeImage(t, filepath.Join(repo, "images", image.name), filepath.Join(ids, image.name), image)
	}

	cmd := exec.Command("bash", script)
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_IDS="+ids, "SMOKE_LOG="+log, "FAKE_DOCKER_FAILS=")
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	var ran []string
	if raw, readErr := os.ReadFile(log); readErr == nil {
		ran = strings.Split(strings.TrimSpace(string(raw)), "\n")
	}
	return string(out), ran, err
}

func writeFakeImage(t *testing.T, imageDir, idsFile string, image fakeImage) {
	t.Helper()
	for _, path := range []string{filepath.Join(imageDir, "tests"), filepath.Dir(idsFile)} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(imageDir, "Dockerfile"), "FROM scratch\n")
	if image.ids != "" {
		writeFile(t, idsFile, image.ids)
	}
	if image.noTest {
		return
	}
	mode := os.FileMode(0o755)
	if image.notExecutable {
		mode = 0o644
	}
	test := "#!/bin/sh\necho \"" + image.name + " $1\" >> \"$SMOKE_LOG\"\nexit " + strconv.Itoa(image.status) + "\n"
	if err := os.WriteFile(filepath.Join(imageDir, imageSmokeTest), []byte(test), mode); err != nil {
		t.Fatal(err)
	}
}

func TestSmokeTestImages(t *testing.T) {
	first := fakeImage{name: "build-a", ids: "aaa\nold\n"}
	second := fakeImage{name: "build-b", ids: "bbb\n"}
	cases := []struct {
		name     string
		images   []fakeImage
		env      []string
		wantFail bool
		wantOut  string
		wantRan  []string
	}{
		{
			name:    "every image with its newest ID, golem-runner excepted",
			images:  []fakeImage{first, second, {name: runnerImage, noTest: true}},
			wantRan: []string{"build-a aaa", "build-b bbb"},
		},
		{
			name:    "a nested image",
			images:  []fakeImage{{name: "team/go", ids: "ccc\n"}},
			wantRan: []string{"team/go ccc"},
		},
		{
			name:     "an image without a smoke test stops the run before any test",
			images:   []fakeImage{first, {name: "build-b", ids: "bbb\n", noTest: true}},
			wantFail: true, wantOut: "images/build-b has no executable tests/smoke.sh",
		},
		{
			name:     "a smoke test that is not executable",
			images:   []fakeImage{{name: "build-a", ids: "aaa\n", notExecutable: true}},
			wantFail: true, wantOut: "images/build-a has no executable tests/smoke.sh",
		},
		{
			name:     "an image that was not built",
			images:   []fakeImage{{name: "build-a"}},
			wantFail: true, wantOut: "no build-a image was built",
		},
		{
			name:     "a failing smoke test stops the run",
			images:   []fakeImage{{name: "build-a", ids: "aaa\n", status: 3}, second},
			wantFail: true, wantOut: "the smoke test of build-a failed with exit status 3",
			wantRan: []string{"build-a aaa"},
		},
		{
			name: "docker fails", images: []fakeImage{first},
			env: []string{"FAKE_DOCKER_FAILS=1"}, wantFail: true,
		},
		{
			name:     "only golem-runner",
			images:   []fakeImage{{name: runnerImage, noTest: true}},
			wantFail: true, wantOut: "no image to test",
		},
		{name: "no image at all", wantFail: true, wantOut: "no image to test"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, ran, err := runSmokeImages(t, tc.images, tc.env...)
			if (err != nil) != tc.wantFail {
				t.Fatalf("error = %v, want failure %v\n%s", err, tc.wantFail, out)
			}
			if !strings.Contains(out, tc.wantOut) {
				t.Errorf("output does not contain %q:\n%s", tc.wantOut, out)
			}
			if !slices.Equal(ran, tc.wantRan) {
				t.Errorf("tests run = %q, want %q", ran, tc.wantRan)
			}
		})
	}
}

// The weekly refresh workflow rewrites these two lines of the Blood image's
// Dockerfile, so each must be there once, as a version and a sha256.
func TestBloodDockerfileNamesItsReleaseOnce(t *testing.T) {
	content := readFile(t, filepath.Join(repoRootForGuards(t), filepath.FromSlash(refreshDockerfile)))
	lines := strings.Split(content, "\n")
	cases := []struct{ argument, value string }{
		{envBloodRelease, `(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)`},
		{envBloodSHA256, `[0-9a-f]{64}`},
	}
	for _, tc := range cases {
		t.Run(tc.argument, func(t *testing.T) {
			prefix := "ARG " + tc.argument + "="
			var found []string
			for _, line := range lines {
				if strings.HasPrefix(line, prefix) {
					found = append(found, line)
				}
			}
			if len(found) != 1 {
				t.Fatalf("%s has %d lines starting %q, want one: %q", refreshDockerfile, len(found), prefix, found)
			}
			if form := regexp.MustCompile("^" + prefix + tc.value + "$"); !form.MatchString(found[0]) {
				t.Errorf("%s: %q does not match %s", refreshDockerfile, found[0], form)
			}
		})
	}
}
