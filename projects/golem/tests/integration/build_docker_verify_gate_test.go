//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

const (
	buildDockerWorkflow = "build_docker.yml"
	runnerVerifyStep    = "Verify golem-runner image"
	runnerPublishStep   = "Publish Docker images"
	smokeEntrypoint     = "golem-runner-smoke"
	smokeImageArg       = `"$image"`
)

// runnerBuildSteps are the steps that build the golem-runner image. The
// verify gate must run whenever either of them does.
var runnerBuildSteps = []string{"Build Docker images (PR)", "Build Docker images (publish)"}

// TestBuildDockerVerifiesRunnerImageBeforePublish pins the runner-image gate
// by decoding the step, not by finding its text. The gate is the only
// thing between a stale or broken golem-runner and every consumer pipeline,
// and each of these would ship one while CI stays green: deleting the step,
// gating it off, tolerating its failure, moving it after the publish, dropping
// either gate from its script, or running the smoke test without the flags
// that make it strict.
//
// --network=none and --require-offline are part of the gate. Docker's
// default seccomp profile denies the unshare sandbox, so without --network=none
// the smoke test runs mintaka WITH network, where a shim that installs itself
// passes; --require-offline turns that fallback into a failure.
func TestBuildDockerVerifiesRunnerImageBeforePublish(t *testing.T) {
	where := buildDockerWorkflow + " build"
	job := readWorkflowJob(t, buildDockerWorkflow, "build")

	verify := findJobStep(t, job, "the runner image gate", stepNamed(runnerVerifyStep))
	publish := findJobStep(t, job, "the image publish", stepNamed(runnerPublishStep))
	requireFailsTheJob(t, where, verify)
	if verify.step.Shell != "bash" {
		t.Errorf("%s: %q declares `shell: %s`, want bash so `set -euo pipefail` stops it at the first failed gate",
			where, runnerVerifyStep, verify.step.Shell)
	}

	var conditions []string
	for _, name := range runnerBuildSteps {
		build := findJobStep(t, job, "the image build", stepNamed(name))
		requireBefore(t, where, build, verify)
		conditions = append(conditions, build.step.If)
	}
	if want := strings.Join(conditions, " || "); normalizeSpace(verify.step.If) != want {
		t.Errorf("%s: %q runs `if: %s`, want `if: %s` so it runs whenever an image is built",
			where, runnerVerifyStep, verify.step.If, want)
	}
	for i, s := range job.Steps {
		if commandsMention(s.commands(), "gol publish images") && i < verify.index {
			t.Errorf("%s: step %q publishes images before %q verifies them", where, s.label(), runnerVerifyStep)
		}
	}
	requireBefore(t, where, verify, publish)
	requireVerifyScript(t, where, verify.step.commands())
}

// requireVerifyScript checks the gate's script runs both gates, strictly, and
// stops at the first failure.
func requireVerifyScript(t *testing.T, where string, cmds []string) {
	t.Helper()
	if len(cmds) == 0 || cmds[0] != "set -euo pipefail" {
		t.Errorf("%s: %q must start with `set -euo pipefail` so a failed gate stops the step: %q", where, runnerVerifyStep, cmds)
	}
	for _, c := range cmds {
		if tolerance := failureTolerance(c); tolerance != "" {
			t.Errorf("%s: %q tolerates a failure with %q in %q", where, runnerVerifyStep, tolerance, c)
		}
	}
	if !hasCommand(cmds, `containers/golem-runner/tests/verify-manifest-current.sh "$image"`) {
		t.Errorf("%s: %q no longer runs the staleness gate against the built image: %q", where, runnerVerifyStep, cmds)
	}
	smokeArgs := requireStrictSmokeRun(t, where, cmds)
	requireSmokeParses(t, smokeArgs)
}

// failureTolerances are the shell constructs that let a failed command leave
// the step green under `set -e`.
// Every command but the last of an && list, compound commands included, runs
// with errexit ignored.
var failureTolerances = []string{"||", "&&", "set +e", "set +o errexit"}

// failureTolerance returns the first construct in cmd that tolerates a failure,
// wherever it appears in the command, or "".
func failureTolerance(cmd string) string {
	for _, tolerance := range failureTolerances {
		if strings.Contains(cmd, tolerance) {
			return tolerance
		}
	}
	return ""
}

// requireStrictSmokeRun finds the `docker run` of the smoke test in cmds,
// checks the docker-side flags, and returns the arguments passed to the smoke
// test itself.
func requireStrictSmokeRun(t *testing.T, where string, cmds []string) []string {
	t.Helper()
	i := slices.IndexFunc(cmds, func(c string) bool {
		return strings.HasPrefix(c, "docker run ") && strings.Contains(c, smokeEntrypoint)
	})
	if i < 0 {
		t.Fatalf("%s: %q does not run %s: %q", where, runnerVerifyStep, smokeEntrypoint, cmds)
	}
	// One simple command: after a separator, the flags checked below would
	// belong to some other command, not the smoke test.
	if strings.ContainsAny(cmds[i], ";&|") {
		t.Fatalf("%s: the smoke test's docker run is chained with another command: %q", where, cmds[i])
	}
	fields := strings.Fields(cmds[i])
	image := slices.Index(fields, smokeImageArg)
	if image < 0 {
		t.Fatalf("%s: the smoke test does not run the image just built (%s): %q", where, smokeImageArg, cmds[i])
	}
	dockerArgs, smokeArgs := fields[:image], fields[image+1:]
	for _, want := range [][]string{{"--network=none"}, {"--user", "65532:65532"}, {"--entrypoint", smokeEntrypoint}} {
		if !containsRun(dockerArgs, want) {
			t.Errorf("%s: the smoke test's docker run lacks %q before the image: %q", where, strings.Join(want, " "), cmds[i])
		}
	}
	for _, flag := range []string{"--require-mintaka", "--require-offline"} {
		if !slices.Contains(smokeArgs, flag) {
			t.Errorf("%s: the smoke test runs without %s: %q", where, flag, cmds[i])
		}
	}
	return smokeArgs
}

// requireSmokeParses sources smoke.sh with the workflow's own arguments and
// checks it reads them as intended: a flag the script does not recognise, or
// one it recognises under another name, would make the gate weaker than the
// workflow reads.
func requireSmokeParses(t *testing.T, args []string) {
	t.Helper()
	script := filepath.Join(repoRootForGuards(t), "containers", "golem-runner", "tests", "smoke.sh")
	out, err := sourceSmoke(script, args)
	if err != nil {
		t.Fatalf("smoke.sh refuses the workflow's arguments %q: %v\n%s", args, err, out)
	}
	if got, want := strings.TrimSpace(string(out)), "true true false false false"; got != want {
		t.Errorf("smoke.sh reads %q as REQUIRE_MINTAKA REQUIRE_OFFLINE BUILD_MODE ALLOW_ROOT CONFIG_DIR_ONLY = %q, want %q", args, got, want)
	}
}

// sourceSmoke sources smoke.sh with args, which parses them without running
// any check, and prints the five flags it sets.
func sourceSmoke(script string, args []string) ([]byte, error) {
	driver := `source "$SMOKE_SCRIPT" "$@"; echo "$REQUIRE_MINTAKA $REQUIRE_OFFLINE $BUILD_MODE $ALLOW_ROOT $CONFIG_DIR_ONLY"`
	cmd := exec.Command("bash", append([]string{"-c", driver, "smoke-driver"}, args...)...)
	cmd.Env = append(os.Environ(), "SMOKE_SCRIPT="+script)
	return cmd.CombinedOutput()
}

// containsRun reports whether want occurs in fields as consecutive elements.
func containsRun(fields, want []string) bool {
	for i := 0; i+len(want) <= len(fields); i++ {
		if slices.Equal(fields[i:i+len(want)], want) {
			return true
		}
	}
	return false
}

// normalizeSpace collapses runs of whitespace, so a folded `if:` compares equal
// to its one-line form.
func normalizeSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func TestFailureTolerance(t *testing.T) {
	cases := []struct {
		cmd  string
		want string
	}{
		{cmd: `containers/golem-runner/tests/verify-manifest-current.sh "$image"`},
		{cmd: "set -euo pipefail"},
		{cmd: "gate || true", want: "||"},
		{cmd: "set +e", want: "set +e"},
		{cmd: "echo weakening; set +e", want: "set +e"},
		{cmd: "set +euo pipefail", want: "set +e"},
		{cmd: "set +o errexit", want: "set +o errexit"},
		{cmd: "} && :", want: "&&"},
	}
	for _, tc := range cases {
		t.Run(tc.cmd, func(t *testing.T) {
			if got := failureTolerance(tc.cmd); got != tc.want {
				t.Fatalf("failureTolerance(%q) = %q, want %q", tc.cmd, got, tc.want)
			}
		})
	}
}

// toolchainManifestBakedDir is where golem-runner bakes the toolchain
// manifest. toolchainManifestUserDir is Golem's config dir in the image, which
// holds the user's configuration, so the image must never put a manifest there.
const (
	toolchainManifestBakedDir = "/opt/aqua/config"
	toolchainManifestUserDir  = "/opt/config/golem"
)

// toolchainManifestFiles are the files the image bakes from
// projects/golem-tools/manifest. They land in one directory because the
// manifest and policy name the registry by a relative path.
var toolchainManifestFiles = []string{"aqua.yaml", "registry.yaml", "aqua-policy.yaml"}

// dockerfileInstructions returns the Dockerfile's instructions with comments
// dropped and backslash continuations joined, one instruction per element.
func dockerfileInstructions(content string) []string {
	var out []string
	var cur strings.Builder
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") || (trimmed == "" && cur.Len() == 0) {
			continue
		}
		body, continued := strings.CutSuffix(trimmed, `\`)
		cur.WriteString(body)
		cur.WriteString(" ")
		if continued {
			continue
		}
		out = append(out, normalizeSpace(cur.String()))
		cur.Reset()
	}
	if cur.Len() > 0 {
		out = append(out, normalizeSpace(cur.String()))
	}
	return out
}

// TestRunnerImageBakesTheToolchainManifestOutsideGolemConfig pins the image
// layout the manifest moved to: every manifest file is COPYed into
// /opt/aqua/config, aqua is pointed at it, and nothing in the image targets
// Golem's config dir, which holds the user's configuration only.
func TestRunnerImageBakesTheToolchainManifestOutsideGolemConfig(t *testing.T) {
	path := filepath.Join(repoRootForGuards(t), "containers", "golem-runner", "Dockerfile")
	instructions := dockerfileInstructions(readFile(t, path))

	copied := map[string]string{}
	var envFields []string
	for _, ins := range instructions {
		fields := strings.Fields(ins)
		switch strings.ToUpper(fields[0]) {
		case "COPY":
			if len(fields) == 3 {
				copied[filepath.Base(fields[1])] = fields[2]
			}
		case "ENV":
			envFields = append(envFields, fields[1:]...)
		}
		if strings.Contains(ins, toolchainManifestUserDir) {
			t.Errorf("Dockerfile instruction targets %s, Golem's config dir: %q",
				toolchainManifestUserDir, ins)
		}
	}
	for _, name := range toolchainManifestFiles {
		if want := toolchainManifestBakedDir + "/" + name; copied[name] != want {
			t.Errorf("Dockerfile copies %s to %q, want %q", name, copied[name], want)
		}
	}
	for _, want := range []string{
		"AQUA_GLOBAL_CONFIG=" + toolchainManifestBakedDir + "/aqua.yaml",
		"AQUA_POLICY_CONFIG=" + toolchainManifestBakedDir + "/aqua-policy.yaml",
	} {
		if !slices.Contains(envFields, want) {
			t.Errorf("Dockerfile ENV lacks %s: %q", want, envFields)
		}
	}
}

func TestDockerfileInstructions(t *testing.T) {
	got := dockerfileInstructions("# c\nFROM x\n\nENV A=1 \\\n    # inner comment\n    B=2\nCOPY ./a /b\n")
	want := []string{"FROM x", "ENV A=1 B=2", "COPY ./a /b"}
	if !slices.Equal(got, want) {
		t.Fatalf("dockerfileInstructions() = %q, want %q", got, want)
	}
}

// fakeRunnerDocker stands in for `docker run --rm --entrypoint <ep> <image>
// args...` against an image whose filesystem is $FAKE_IMAGE_ROOT.
const fakeRunnerDocker = `#!/bin/sh
[ "$1 $2 $3" = "run --rm --entrypoint" ] || exit 98
ep="$4"; shift 5
case "$ep" in
  cat) exec cat "$FAKE_IMAGE_ROOT$1" ;;
  aqua) echo "aqua version $FAKE_AQUA_VERSION" ;;
  *) exit 99 ;;
esac
`

// TestVerifyManifestCurrentGatesTheBakedManifest runs the staleness gate
// against a fake image: it must pass only when all three manifest files under
// /opt/aqua/config and the baked aqua match projects/golem-tools/manifest.
func TestVerifyManifestCurrentGatesTheBakedManifest(t *testing.T) {
	cases := []struct {
		name         string
		mutate       func(t *testing.T, imageRoot string)
		aquaVersion  string
		wantOK       bool
		wantContains string
	}{
		{name: "current image", wantOK: true, wantContains: "IMAGE IS CURRENT"},
		{name: "stale aqua.yaml", wantContains: "aqua.yaml in image fake-image is OUT OF DATE",
			mutate: appendBaked("aqua.yaml")},
		{name: "stale registry.yaml", wantContains: "registry.yaml in image fake-image is OUT OF DATE",
			mutate: appendBaked("registry.yaml")},
		{name: "stale aqua-policy.yaml", wantContains: "aqua-policy.yaml in image fake-image is OUT OF DATE",
			mutate: appendBaked("aqua-policy.yaml")},
		{name: "drifted aqua", aquaVersion: "0.0.1", wantContains: "aqua in image fake-image is OUT OF DATE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := runVerifyManifestCurrent(t, tc.mutate, tc.aquaVersion)
			if (err == nil) != tc.wantOK {
				t.Fatalf("verify-manifest-current.sh error = %v, want success %t\n%s", err, tc.wantOK, out)
			}
			if !strings.Contains(out, tc.wantContains) {
				t.Fatalf("output does not contain %q:\n%s", tc.wantContains, out)
			}
		})
	}
}

// appendBaked returns a mutation that makes one baked manifest file differ.
func appendBaked(name string) func(t *testing.T, imageRoot string) {
	return func(t *testing.T, imageRoot string) {
		path := filepath.Join(imageRoot, filepath.FromSlash(toolchainManifestBakedDir), name)
		writeFile(t, path, readFile(t, path)+"# drift\n")
	}
}

// runVerifyManifestCurrent lays out a copy of the repository's gate, its aqua
// version reader and the toolchain manifest in a temp dir, bakes a matching fake
// image, applies mutate, and runs the gate with a fake docker on PATH. An empty
// aquaVersion bakes the pinned aqua.
func runVerifyManifestCurrent(t *testing.T, mutate func(*testing.T, string), aquaVersion string) (string, error) {
	t.Helper()
	root := repoRootForGuards(t)
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	imageRoot := filepath.Join(dir, "image")
	bin := filepath.Join(dir, "bin")
	manifestDir := filepath.Dir(filepath.FromSlash(harness.ToolchainManifestRelPath))
	baked := filepath.Join(imageRoot, filepath.FromSlash(toolchainManifestBakedDir))
	for _, d := range []string{
		filepath.Join(repo, ".github", "scripts"), filepath.Join(repo, "containers", "golem-runner", "tests"),
		filepath.Join(repo, manifestDir), baked, bin,
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gate := filepath.Join("containers", "golem-runner", "tests", "verify-manifest-current.sh")
	writeFile(t, filepath.Join(repo, gate), readFile(t, filepath.Join(root, gate)))
	aquaVersionScript := filepath.Join(".github", "scripts", "aqua-version.sh")
	// The gate executes the reader directly, as in the repository.
	writeJQFixtureExecutable(t, filepath.Join(repo, aquaVersionScript), readFile(t, filepath.Join(root, aquaVersionScript)))
	aquaVersionPin := filepath.Join(manifestDir, "aqua-version.txt")
	writeFile(t, filepath.Join(repo, aquaVersionPin), readFile(t, filepath.Join(root, aquaVersionPin)))
	for _, name := range toolchainManifestFiles {
		body := readFile(t, filepath.Join(root, manifestDir, name))
		writeFile(t, filepath.Join(repo, manifestDir, name), body)
		writeFile(t, filepath.Join(baked, name), body)
	}
	if aquaVersion == "" {
		aquaVersion = strings.TrimPrefix(strings.TrimSpace(readFile(t, filepath.Join(root, aquaVersionPin))), "v")
	}
	if mutate != nil {
		mutate(t, imageRoot)
	}
	writeJQFixtureExecutable(t, filepath.Join(bin, "docker"), fakeRunnerDocker)

	cmd := exec.Command("bash", filepath.Join(repo, gate), "fake-image")
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_IMAGE_ROOT="+imageRoot,
		"FAKE_AQUA_VERSION="+aquaVersion,
		"TMPDIR="+dir,
	)
	out, err := cmd.CombinedOutput()
	return string(out), err
}
