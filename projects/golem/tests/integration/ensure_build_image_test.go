//go:build integration && linux

package integration

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"udit.ca/golem/internal/builder"
)

// The images this repository builds from images/ are published only by a
// release. ensure-build-image.sh stands in for them in a job that cannot pull
// one, and these tests hold what it may and may not build, and that the jobs
// which need it use what it built.

const (
	ensureImageScript = "ensure-build-image.sh"
	// pullMissing is the only pull policy that finds an image built in the job.
	pullMissing       = "--pull-policy missing"
	ensureGoImageStep = "Ensure the Go build image is present"
)

// fakeEnsureDocker records each call, and for a build the staged context.
const fakeEnsureDocker = `#!/bin/sh
printf '%s\n' "$*" >> "$DOCKER_LOG"
case "$1" in
  pull) echo pulling; exit "$PULL_EXIT" ;;
  build)
    echo building
    for context; do :; done
    cp "$context/Dockerfile" "$CONTEXT_DOCKERFILE"
    [ ! -x "$context/entrypoint.sh" ] || : > "$CONTEXT_ENTRYPOINT"
    exit "$BUILD_EXIT"
    ;;
esac
exit 64
`

type ensureRun struct {
	stdout, stderr string
	err            error
	calls          []string
	// dockerfile is the Dockerfile of the built context, empty without a build.
	dockerfile string
	entrypoint bool
}

func runEnsureImage(t *testing.T, pullExit, buildExit string, args ...string) ensureRun {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	tmp := filepath.Join(dir, "tmp")
	for _, d := range []string{bin, tmp} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(fakeEnsureDocker), 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "docker.log")
	dockerfile := filepath.Join(dir, "Dockerfile")
	entrypoint := filepath.Join(dir, "entrypoint")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", append([]string{guardScript(t, ensureImageScript)}, args...)...)
	cmd.Env = append(os.Environ(),
		"PATH="+bin+":/usr/bin:/bin",
		"TMPDIR="+tmp,
		"DOCKER_LOG="+log,
		"CONTEXT_DOCKERFILE="+dockerfile,
		"CONTEXT_ENTRYPOINT="+entrypoint,
		"PULL_EXIT="+pullExit,
		"BUILD_EXIT="+buildExit,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	run := ensureRun{err: cmd.Run()}
	run.stdout, run.stderr = stdout.String(), stderr.String()

	if raw, err := os.ReadFile(log); err == nil { //nolint:gosec // test temp file
		run.calls = strings.Split(strings.TrimSpace(string(raw)), "\n")
	}
	if raw, err := os.ReadFile(dockerfile); err == nil { //nolint:gosec // test temp file
		run.dockerfile = string(raw)
	}
	_, err := os.Stat(entrypoint)
	run.entrypoint = err == nil

	if left, err := os.ReadDir(tmp); err != nil || len(left) != 0 {
		t.Errorf("staged build context not removed: %v %v", left, err)
	}
	return run
}

func requireEnsured(t *testing.T, run ensureRun, image string) {
	t.Helper()
	if run.err != nil {
		t.Fatalf("script failed: %v\n%s", run.err, run.stderr)
	}
	if run.stdout != image+"\n" {
		t.Fatalf("stdout = %q, want the reference only", run.stdout)
	}
	if len(run.calls) == 0 || run.calls[0] != "pull "+image {
		t.Fatalf("docker calls = %q, want a pull of %s first", run.calls, image)
	}
}

func TestEnsureBuildImagePullSucceeds(t *testing.T) {
	pin, err := exec.Command("bash", guardScript(t, goBuildImageScript)).Output() //nolint:gosec // repository script
	if err != nil {
		t.Fatalf("resolving the pin: %v", err)
	}
	cases := []struct {
		name  string
		args  []string
		image string
	}{
		{"named image", []string{builder.DefaultPythonBuildImage}, builder.DefaultPythonBuildImage},
		{"foreign image", []string{"registry.example.com/team/go:1.2.3"}, "registry.example.com/team/go:1.2.3"},
		{"no argument resolves the pin", nil, strings.TrimSpace(string(pin))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := runEnsureImage(t, "0", "0", tc.args...)
			requireEnsured(t, run, tc.image)
			if len(run.calls) != 1 {
				t.Errorf("docker calls = %q, want the pull alone", run.calls)
			}
		})
	}
}

func TestEnsureBuildImageBuildsWhenPullFails(t *testing.T) {
	cases := []struct {
		image      string
		dir        string
		entrypoint bool
	}{
		{builder.DefaultGoBuildImage, "build-go", true},
		{builder.DefaultDotnetBuildImage, "build-dotnet", true},
		{builder.DefaultJavaBuildImage, "build-maven", true},
		{builder.DefaultPythonBuildImage, "build-python", true},
		{builder.DefaultPnpmBuildImage, "build-pnpm", false},
		{builder.DefaultBloodBuildImage, "build-blood", true},
		{builder.DefaultHelmBuildImage, "golem-helm-build", false},
	}
	for _, tc := range cases {
		t.Run(tc.dir, func(t *testing.T) {
			run := runEnsureImage(t, "1", "0", tc.image)
			requireEnsured(t, run, tc.image)

			if len(run.calls) != 2 || !strings.HasPrefix(run.calls[1], "build --tag "+tc.image+" ") {
				t.Fatalf("docker calls = %q, want a build tagged %s", run.calls, tc.image)
			}
			source := readFile(t, filepath.Join(repoRootForGuards(t), "images", tc.dir, "Dockerfile"))
			if run.dockerfile != source {
				t.Errorf("built context is not images/%s", tc.dir)
			}
			if run.entrypoint != tc.entrypoint {
				t.Errorf("executable entrypoint staged = %v, want %v", run.entrypoint, tc.entrypoint)
			}
			if !strings.Contains(run.stderr, "::warning ") {
				t.Errorf("a source build must be announced, stderr = %q", run.stderr)
			}
		})
	}
}

// The published image is from the last release, so a job that tests this
// commit's gol against it asks for the source build outright.
func TestEnsureBuildImageFromSource(t *testing.T) {
	const flag = "--from-source"

	run := runEnsureImage(t, "0", "0", flag, builder.DefaultHelmBuildImage)
	if run.err != nil {
		t.Fatalf("script failed: %v\n%s", run.err, run.stderr)
	}
	if run.stdout != builder.DefaultHelmBuildImage+"\n" {
		t.Errorf("stdout = %q, want the reference only", run.stdout)
	}
	if len(run.calls) != 1 || !strings.HasPrefix(run.calls[0], "build --tag "+builder.DefaultHelmBuildImage+" ") {
		t.Errorf("docker calls = %q, want the build alone", run.calls)
	}
	if strings.Contains(run.stderr, "::warning ") {
		t.Errorf("a requested source build needs no warning, stderr = %q", run.stderr)
	}

	foreign := runEnsureImage(t, "0", "0", flag, "registry.example.com/team/go:1.2.3")
	if foreign.err == nil || len(foreign.calls) != 0 {
		t.Errorf("a foreign image must be refused without a docker call: err %v, calls %q", foreign.err, foreign.calls)
	}
}

func TestEnsureBuildImageRefusesToBuild(t *testing.T) {
	const (
		own = builder.ImageRegistryPrefix
		// The reasons the script gives, by the check that refused.
		notOurs  = "with a rolling <major>-latest tag is built from source"
		noSource = "has no Dockerfile"
		runner   = "golem-runner is not built here"
	)
	cases := []struct{ name, image, reason string }{
		{"foreign registry", "registry.example.com/team/go:1.2.3", notOurs},
		{"foreign owner of the same name",
			strings.Replace(builder.DefaultGoBuildImage, "duplicateguid", "someone", 1), notOurs},
		{"own registry without a source", own + "nope:1-latest", noSource},
		{"fixed version", own + "build-go:1.2.3", notOurs},
		{"moving tag that is not a major line", own + "build-go:latest", notOurs},
		{"minor line", own + "build-go:1.2-latest", notOurs},
		{"digest reference", own + "build-go@sha256:" + strings.Repeat("a", 64), notOurs},
		{"no tag", own + "build-go", notOurs},
		{"nested name", own + "x/build-go:1-latest", notOurs},
		{"path traversal", own + "..:1-latest", notOurs},
		{"runner image", own + "golem-runner:1-latest", runner},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := runEnsureImage(t, "1", "0", tc.image)
			if run.err == nil {
				t.Fatalf("script succeeded, want %s refused", tc.image)
			}
			if run.stdout != "" {
				t.Errorf("stdout = %q, want nothing", run.stdout)
			}
			if len(run.calls) != 1 {
				t.Errorf("docker calls = %q, want the pull alone", run.calls)
			}
			for _, want := range []string{"cannot pull " + tc.image, tc.reason} {
				if !strings.Contains(run.stderr, want) {
					t.Errorf("stderr = %q, want it to contain %q", run.stderr, want)
				}
			}
		})
	}
}

func TestEnsureBuildImageFailsWhenTheBuildFails(t *testing.T) {
	run := runEnsureImage(t, "1", "1", builder.DefaultGoBuildImage)
	if run.err == nil {
		t.Fatal("script succeeded although the build failed")
	}
	if run.stdout != "" {
		t.Errorf("stdout = %q, want nothing", run.stdout)
	}
}

// ensureWiring is one job's ensure step and a later step that runs the image.
type ensureWiring struct {
	file, job, ensure, consumer string
	// ensureID and ensureIf are the ensure step's `id:` and `if:`. An empty
	// ensureIf means it must run on every run, publishing runs included.
	ensureID, ensureIf     string
	ensureHas, consumerHas []string
	jobEnv, consumerEnv    map[string]string
}

func e2eWiring(language, image string) ensureWiring {
	return ensureWiring{
		file:     "integration_tests.yml",
		job:      language + "_e2e",
		ensure:   "Ensure the hardened " + language + " image is present",
		consumer: "Run " + language + " e2e suite against the real image",
		// The suite tests this commit's image, not the last published one.
		ensureHas: []string{ensureImageScript + ` --from-source "$E2E_IMAGE" >/dev/null`},
		// One reference per job: the image ensured is the image tested.
		jobEnv: map[string]string{"E2E_IMAGE": image},
		consumerEnv: map[string]string{
			"GOLEM_" + strings.ToUpper(language) + "_E2E_IMAGE": "${{ env.E2E_IMAGE }}",
		},
	}
}

func requireFragments(t *testing.T, step, run string, wants []string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(run, want) {
			t.Errorf("%q does not contain %q", step, want)
		}
	}
}

func requireEnv(t *testing.T, where string, env, want map[string]string) {
	t.Helper()
	for name, value := range want {
		if env[name] != value {
			t.Errorf("%s: %s = %q, want %q", where, name, env[name], value)
		}
	}
}

func requireEnsureWiring(t *testing.T, w ensureWiring) {
	t.Helper()
	job := readWorkflowJob(t, w.file, w.job)
	ensure := findJobStep(t, job, "ensure step", stepNamed(w.ensure))
	consumer := findJobStep(t, job, "consumer step", stepNamed(w.consumer))
	if ensure.index >= consumer.index {
		t.Errorf("%q must run before %q", w.ensure, w.consumer)
	}
	if ensure.step.ID != w.ensureID || ensure.step.If != w.ensureIf || ensure.step.continuesOnError() {
		t.Errorf("%q: id %q, if %q, continue-on-error %v; want id %q, if %q and a failure that fails the job",
			w.ensure, ensure.step.ID, ensure.step.If, ensure.step.ContinueOnError, w.ensureID, w.ensureIf)
	}
	// The source-built ::warning annotation is written to stderr.
	if strings.Contains(ensure.step.Run, "2>") {
		t.Errorf("%q redirects stderr, which would hide the source-built warning", w.ensure)
	}
	requireFragments(t, w.ensure, ensure.step.Run, append([]string{ensureImageScript}, w.ensureHas...))
	requireFragments(t, w.consumer, consumer.step.Run, w.consumerHas)
	requireEnv(t, w.job, job.Env, w.jobEnv)
	requireEnv(t, w.consumer, consumer.step.Env, w.consumerEnv)
}

// TestJobsUseTheEnsuredImage holds each job that needs a build image to the
// ensure step, before the step that runs the image, without pulling `always`.
func TestJobsUseTheEnsuredImage(t *testing.T) {
	cases := []ensureWiring{
		e2eWiring("python", builder.DefaultPythonBuildImage),
		e2eWiring("pnpm", builder.DefaultPnpmBuildImage),
		e2eWiring("blood", builder.DefaultBloodBuildImage),
		{
			file: "build_golem.yml", job: "build",
			ensure: ensureGoImageStep, consumer: "Build golem",
			consumerHas: []string{pullMissing},
		},
		{
			file: "build_golem.yml", job: "build",
			ensure: ensureGoImageStep, consumer: "Build coverage-instrumented binary",
			consumerHas: []string{"GO_BUILD_PULL=missing"},
		},
		{
			file: "build_plugin.yaml", job: "build",
			ensure: ensureGoImageStep, consumer: "Build plugin",
			ensureHas: []string{"GOLEM_BUILD_GO_ARGS=--build-image $image " + pullMissing},
		},
		{
			file: "golem-build-helm.yaml", job: "build",
			ensure: "Ensure the Helm build image is present", consumer: "Validate and package Helm charts",
			// Consumers skip the step, and so keep pulling `always`.
			ensureID:    "helm_image",
			ensureIf:    "${{ github.repository == 'duplicateguid/golem' }}",
			ensureHas:   []string{"--from-source " + builder.DefaultHelmBuildImage, "pull-policy=missing"},
			consumerHas: []string{`--pull-policy "$PULL_POLICY"`},
			consumerEnv: map[string]string{
				"PULL_POLICY": "${{ steps.helm_image.outputs.pull-policy || 'always' }}",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.file+"/"+tc.job+"/"+tc.consumer, func(t *testing.T) {
			requireEnsureWiring(t, tc)
		})
	}
}
