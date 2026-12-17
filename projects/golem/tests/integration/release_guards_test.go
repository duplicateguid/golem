//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/descriptor"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// releaseStepShell is the only `shell:` a tested release step may declare. The
// tests execute each script with bash, and GitHub's built-in `bash` template
// is what makes that faithful. An unset step shell is refused rather than
// assumed to be bash: it falls back to job- and workflow-level
// `defaults.run.shell`, which this model does not read, and a custom template
// there (`bash +e {0}`, `true {0}`, `sh {0}`) could let the guard's failure pass.
const releaseStepShell = "bash"

func releaseWorkflowScript(t *testing.T, file, job, step string) string {
	t.Helper()
	return releaseWorkflowStep(t, file, job, step).Run
}

// releaseGuardScript returns the script of a refusal guard, failing unless the
// step runs unconditionally: an `if:` would let the release proceed without it.
func releaseGuardScript(t *testing.T, file, job, step string) string {
	t.Helper()
	s := releaseWorkflowStep(t, file, job, step)
	if s.If != "" {
		t.Fatalf("%s job %s: guard %q only runs `if: %s`; a refusal guard must run on every release",
			file, job, step, s.If)
	}
	return s.Run
}

// releaseWorkflowStep returns an executable step, failing unless the script
// these tests run is what the workflow runs: an explicit bash shell, and a
// failure that fails the job. A step that may fail without failing the job, or
// runs under a shell other than the bash these tests execute it with, keeps a
// green script test while guarding nothing.
func releaseWorkflowStep(t *testing.T, file, job, step string) jobStep {
	t.Helper()
	for _, candidate := range readWorkflowJob(t, file, job).Steps {
		if candidate.Name != step || candidate.Run == "" {
			continue
		}
		if candidate.Shell != releaseStepShell {
			t.Fatalf("%s job %s: step %q declares `shell: %s`, want an explicit `shell: %s`; these tests "+
				"execute its script with bash, so they prove nothing about how any other shell handles its failure",
				file, job, step, candidate.Shell, releaseStepShell)
		}
		if candidate.continuesOnError() {
			t.Fatalf("%s job %s: step %q sets continue-on-error: %v, so its failure cannot stop the "+
				"job and testing its script proves nothing about the release", file, job, step, candidate.ContinueOnError)
		}
		return candidate
	}
	t.Fatalf("missing executable step %q in %s job %s", step, file, job)
	return jobStep{}
}

func TestReleaseVersionShapeGuards(t *testing.T) {
	guards := []struct {
		file string
		job  string
		step string
	}{
		{"ci.yaml", "assert_main_pr_is_ga_shaped", "Refuse a prerelease-shaped version.yaml on a main-bound PR"},
		{"publish_release.yml", "create_release", "Refuse to publish a prerelease-shaped version.yaml from main"},
	}
	cases := []struct {
		name    string
		version string
		missing bool
		pass    bool
	}{
		{name: "stable 5.0.0", version: "major: 5\nminor: 0\npatch: 0\n", pass: true},
		{name: "release candidate", version: "major: 5\nminor: 0\npatch: 0\nname: rc1\n"},
		{name: "other prerelease", version: "major: 5\nminor: 0\npatch: 0\nname: alpha\n"},
		{name: "comment is not a marker", version: "major: 5\nminor: 0\npatch: 0\n# name: rc1\n", pass: true},
		{name: "missing version file", missing: true},
	}
	for _, guard := range guards {
		t.Run(guard.file, func(t *testing.T) {
			script := releaseGuardScript(t, guard.file, guard.job, guard.step)
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					dir := t.TempDir()
					if !tc.missing {
						if err := os.WriteFile(filepath.Join(dir, "version.yaml"), []byte(tc.version), 0o600); err != nil {
							t.Fatal(err)
						}
					}
					cmd := exec.Command("bash", "-c", script)
					cmd.Dir = dir
					out, err := cmd.CombinedOutput()
					if (err == nil) != tc.pass {
						t.Fatalf("success = %t, want %t: %v\n%s", err == nil, tc.pass, err, out)
					}
					if !tc.pass && !strings.Contains(string(out), "::error") {
						t.Fatalf("refusal must explain the error:\n%s", out)
					}
				})
			}
		})
	}
}

func TestReleaseRefGuard(t *testing.T) {
	const refGuard = "Refuse to publish from a non-release ref"
	script := releaseGuardScript(t, "publish_release.yml", "create_release", refGuard)
	// The cases below inject PUBLISH_REF themselves, so they only describe CI if
	// the workflow binds it to the ref actually being published.
	const wantRef = "${{ github.ref }}"
	step := releaseWorkflowStep(t, "publish_release.yml", "create_release", refGuard)
	if got := step.Env["PUBLISH_REF"]; got != wantRef {
		t.Fatalf("%q binds PUBLISH_REF to %q, want %s", refGuard, got, wantRef)
	}
	cases := []struct {
		ref  string
		pass bool
	}{
		{"refs/heads/main", true},
		{"refs/heads/master", false},
		{"refs/heads/v5", false},
		{"refs/heads/feature/v5", false},
		{"refs/heads/yannick-robert-golem-v5-release", false},
		{"refs/pull/1052/merge", false},
		{"refs/tags/v5", false},
		{"", false},
	}
	for _, tc := range cases {
		t.Run(tc.ref, func(t *testing.T) {
			cmd := exec.Command("bash", "-c", script)
			cmd.Dir = t.TempDir()
			cmd.Env = append(os.Environ(), "PUBLISH_REF="+tc.ref)
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.pass {
				t.Fatalf("success = %t, want %t: %v\n%s", err == nil, tc.pass, err, out)
			}
		})
	}
}

func TestFloatingMajorPublicationUsesExplicitTagRef(t *testing.T) {
	script := releaseWorkflowScript(t, "publish_release.yml", "create_release", "Update floating major-version tag")
	dir := t.TempDir()
	trace := filepath.Join(dir, "git-args")
	stub := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> \"$GIT_TRACE_ARGS\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GIT_TRACE_ARGS="+trace, "VERSION_TAG=5.0.0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("floating-tag script failed: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"tag", "-f", "v5", "push", "origin", "refs/tags/v5:refs/tags/v5", "--force"}
	if got := strings.Split(strings.TrimSpace(string(raw)), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("git arguments = %q, want %q", got, want)
	}
}

const (
	attestAction  = "actions/attest-build-provenance@"
	releaseAction = "./.github/actions/golem-release"
	// releaseArtifactDir is where create_release downloads the binaries, and so
	// the directory every attested subject and every released file lives in.
	releaseArtifactDir = "./artifacts"
	// releaseBinariesArtifact is the workflow artifact carrying the built CLI,
	// named after its project like the coverage artifact.
	releaseBinariesArtifact = "golem"
	isReleaseGuard          = "Refuse when the build's is_release disagrees with the release path"
	// attestVisibilityStep decides whether the release is attested, and
	// attestCondition is the only `if:` the attest step may carry.
	attestVisibilityStep = "Decide whether the release is attested"
	attestCondition      = "steps.visibility.outputs.attest == 'true'"
	// requiredAssetsGuard refuses a release missing any file a client fetches.
	requiredAssetsGuard = "Refuse a release missing a required asset"
	// releasePluginDir is where create_release downloads the first-party
	// plugin packages.
	releasePluginDir = releaseArtifactDir + "/plugins"
	// releasePluginPlatform is the one platform first-party plugins are
	// published for, matching the published `gol` binary.
	releasePluginPlatform = "linux-amd64"
)

// releasePluginArtifact is the CI artifact build_plugin.yaml uploads for a
// plugin, and that create_release downloads.
func releasePluginArtifact(name string) string {
	return "build-golem-" + name
}

// releasePluginPackage is the released file of first-party plugin name: the
// asset `gol plugin install <name>` resolves on the core release.
func releasePluginPackage(name string) string {
	return releasePluginDir + "/golem-plugin-" + name + "-" + releasePluginPlatform + ".tar.gz"
}

// downloadsArtifact matches an actions/download-artifact step for name.
func downloadsArtifact(name string) func(jobStep) bool {
	return func(s jobStep) bool {
		return strings.HasPrefix(s.Uses, "actions/download-artifact@") && s.With["name"] == name
	}
}

// uploadsArtifact matches an actions/upload-artifact step for name.
func uploadsArtifact(name string) func(jobStep) bool {
	return func(s jobStep) bool {
		return strings.HasPrefix(s.Uses, "actions/upload-artifact@") && s.With["name"] == name
	}
}

// TestReleaseBinariesAreAttested pins the producer half of `gol update`'s
// integrity check. The client accepts only an attestation whose signer
// is exactly duplicateguid/golem/.github/workflows/publish_release.yml@refs/heads/main
// (internal/updater/verify.go), so the attestation must be produced by that
// file, for every binary the release ships, before the release is created, and
// with the permissions to sign. Any one of these drifting makes every future
// release uninstallable by `gol update` while CI stays green.
//
// The attestation is also a gate: a failure-tolerant (`continue-on-error`)
// attest step lets the release publish binaries no client will accept, and
// attesting before the binaries are downloaded attests nothing. Its only
// permitted condition is the visibility decision (see
// TestReleaseAttestationVisibilityDecision), which itself runs unconditionally
// and fails on anything but a clear answer.
func TestReleaseBinariesAreAttested(t *testing.T) {
	const where = "publish_release.yml create_release"
	job := readWorkflowJob(t, "publish_release.yml", "create_release")
	assertCanAttest(t, where, job.Permissions)
	assertCanAttest(t, "ci.yaml publish_release (caller)", readWorkflowJob(t, "ci.yaml", "publish_release").Permissions)

	download := findJobStep(t, job, "the download of the CLI binaries", downloadsArtifact(releaseBinariesArtifact))
	attest := findJobStep(t, job, "the provenance attestation", stepUses(attestAction))
	publish := findJobStep(t, job, "the release", stepUses(releaseAction))
	visibility := findJobStep(t, job, "the attestation visibility decision", stepNamed(attestVisibilityStep))
	for _, s := range []indexedStep{download, visibility, publish} {
		requireUnconditional(t, where, s)
	}
	if attest.step.If != attestCondition {
		t.Errorf("%s: attest step runs `if: %s`, want `if: %s`: only the visibility decision may skip it",
			where, attest.step.If, attestCondition)
	}
	if visibility.step.ID != "visibility" {
		t.Errorf("%s: %q has id %q, want \"visibility\", which the attest condition reads", where, attestVisibilityStep, visibility.step.ID)
	}
	requireFailsTheJob(t, where, attest)
	requireBefore(t, where, download, attest)
	requireBefore(t, where, visibility, attest)
	requireBefore(t, where, attest, publish)

	if p := download.step.With["path"]; p != releaseArtifactDir {
		t.Errorf("CLI binaries are downloaded to %q, want %q, where the attest subjects and release files point", p, releaseArtifactDir)
	}
	requireReleaseActionDownloadsNothing(t)

	// The client requires the attested subject name to be the asset's file
	// name, which is the action's default; an override would rename every
	// subject and make every release uninstallable.
	if n := attest.step.With["subject-name"]; n != "" {
		t.Errorf("attest step overrides subject-name (%q); gol update matches subjects by asset file name", n)
	}
	subjects := strings.Fields(attest.step.With["subject-path"])
	released := strings.Fields(publish.step.With["files"])
	for _, bin := range []string{releaseArtifactDir + "/gol", releaseArtifactDir + "/gol.exe"} {
		if !slices.Contains(released, bin) {
			t.Errorf("release no longer ships %s; update this guard and the attest subjects together", bin)
		}
		if !slices.Contains(subjects, bin) {
			t.Errorf("released binary %s is not attested (subject-path = %q)", bin, subjects)
		}
	}
	requirePluginPackagesAttested(t, where, job, attest, publish)
}

// requirePluginPackagesAttested extends the binaries' contract to every
// first-party plugin package: `gol plugin install <name>` installs
// it from this release, so it is downloaded before the attestation, by a step
// that cannot be skipped or fail quietly, then attested and released from the
// same path. It is not optional: a release missing it breaks the bare-name
// install for that version.
func requirePluginPackagesAttested(t *testing.T, where string, job workflowJob, attest, publish indexedStep) {
	t.Helper()
	subjects := strings.Fields(attest.step.With["subject-path"])
	released := strings.Fields(publish.step.With["files"])
	for _, name := range plugin.BuiltInPlugins(index.TrackCore) {
		download := findJobStep(t, job, "the download of the "+name+" plugin package",
			downloadsArtifact(releasePluginArtifact(name)))
		requireUnconditional(t, where, download)
		requireBefore(t, where, download, attest)
		if p := download.step.With["path"]; p != releasePluginDir {
			t.Errorf("%s: the %s plugin package is downloaded to %q, want %q, where its attest subject and release file point",
				where, name, p, releasePluginDir)
		}
		pkg := releasePluginPackage(name)
		if !slices.Contains(released, pkg) {
			t.Errorf("%s: release does not ship %s; `gol plugin install %s` resolves it on the core release", where, pkg, name)
		}
		if !slices.Contains(subjects, pkg) {
			t.Errorf("%s: released plugin package %s is not attested (subject-path = %q)", where, pkg, subjects)
		}
	}
}

// releaseStreamVars are the two values that decide what a release is called
// and which stream it goes to. version.env, produced by build_golem, is their
// only legitimate source on the release path.
var releaseStreamVars = []string{"IS_RELEASE", "VERSION_TAG"}

// TestReleasePublishesTheValuesItsGuardVetted pins where the is_release
// reconciliation guard sits, not just what its script does. The script
// test below proves the guard refuses a bad IS_RELEASE or VERSION_TAG; that
// proves nothing about the release unless the guard reads the values from
// version.env, runs before golem-release, and golem-release publishes those
// same values. A guard moved after the release, or an `env:` or $GITHUB_ENV
// write that rebinds either variable, would leave the script test green while
// the release publishes something the guard never saw.
func TestReleasePublishesTheValuesItsGuardVetted(t *testing.T) {
	const file, jobName = "publish_release.yml", "create_release"
	where := file + " " + jobName
	workflow := readWorkflowFile(t, file)
	job, ok := workflow.Jobs[jobName]
	if !ok {
		t.Fatalf("missing job %q in %s", jobName, file)
	}

	fetch := findJobStep(t, job, "the download of version-info", downloadsArtifact("version-info"))
	load := findJobStep(t, job, "the load of version.env", stepNamed("Load version info"))
	guard := findJobStep(t, job, "the is_release guard", stepNamed(isReleaseGuard))
	publish := findJobStep(t, job, "the release", stepUses(releaseAction))
	for _, s := range []indexedStep{fetch, load, guard, publish} {
		requireUnconditional(t, where, s)
	}
	requireBefore(t, where, fetch, load)
	requireBefore(t, where, load, guard)
	requireBefore(t, where, guard, publish)

	// Exactly this command: the step is exempt from the $GITHUB_ENV check
	// below, so anything else it ran could rebind the values unseen.
	if got, want := load.step.commands(), []string{`cat version.env >> "$GITHUB_ENV"`}; !slices.Equal(got, want) {
		t.Errorf("%s: %q runs %q, want exactly %q", where, load.step.label(), got, want)
	}
	for input, want := range map[string]string{
		"version_tag": "${{ env.VERSION_TAG }}",
		"is_release":  "${{ env.IS_RELEASE }}",
	} {
		if got := publish.step.With[input]; got != want {
			t.Errorf("%s: golem-release %s = %q, want %q, the value the guard vetted", where, input, got, want)
		}
	}

	// First-party plugin packages are published by that same step, so
	// under the vetted tag. A second channel (`gh release upload`, another
	// release action) could publish them under a tag the guard never saw;
	// findJobStep above already refuses a second golem-release step.
	released := strings.Fields(publish.step.With["files"])
	for _, name := range plugin.BuiltInPlugins(index.TrackCore) {
		if pkg := releasePluginPackage(name); !slices.Contains(released, pkg) {
			t.Errorf("%s: golem-release does not publish %s under the vetted tag", where, pkg)
		}
	}
	for _, s := range job.Steps {
		if commandsMention(s.commands(), "gh release") {
			t.Errorf("%s: step %q runs `gh release`; release assets must be published only by golem-release, "+
				"under the tag the guard vetted", where, s.label())
		}
	}

	requireNoStreamOverride(t, file+" (workflow env)", workflow.Env)
	requireNoStreamOverride(t, where+" (job env)", job.Env)
	for i, s := range job.Steps {
		requireNoStreamOverride(t, fmt.Sprintf("%s step %q (env)", where, s.label()), s.Env)
		if i != load.index && commandsMention(s.commands(), "GITHUB_ENV") {
			t.Errorf("%s: step %q writes $GITHUB_ENV; only %q may, or the release could publish values the guard never checked",
				where, s.label(), load.step.label())
		}
	}
}

// requireNoStreamOverride fails when env binds a release-stream variable.
func requireNoStreamOverride(t *testing.T, where string, env map[string]string) {
	t.Helper()
	for _, name := range releaseStreamVars {
		if v, ok := env[name]; ok {
			t.Errorf("%s binds %s=%q; it must come only from version.env, which the is_release guard vets", where, name, v)
		}
	}
}

// TestReleaseTagIsTheBinarysVersion pins the agreement `gol update` demands
// of every release: the binary's own `gol version` must equal the release
// tag exactly (internal/updater/verify.go, checkReportedVersion). The producer
// keeps that true by construction, not by a check: build_golem computes
// VERSION_TAG with the golem-version action and builds the binary in the very
// next step, from one checkout, both from `gol repo-version --json`'s
// version_tag; the job ships them as the version-info and golem artifacts; and
// golem-release tags the release with that VERSION_TAG (pinned by
// TestReleasePublishesTheValuesItsGuardVetted). Splitting the two across jobs,
// or putting a step between them that could move HEAD, would let the tag and
// the stamped version come from different computations. That the action
// writes version.env from version_tag is pinned by its behaviour tests
// (golem_version_action_test.go).
//
// This is also why the is_release guard accepts an optional leading "v": the
// tag and the version are the same string, so a prefix is on both and the
// exact match still holds, and the updater's semver parsing tolerates it.
func TestReleaseTagIsTheBinarysVersion(t *testing.T) {
	const file, jobName = "build_golem.yml", "build"
	where := file + " " + jobName
	job := readWorkflowJob(t, file, jobName)

	version := findJobStep(t, job, "the golem-version step", stepUses(golemVersionAction))
	requireUnconditional(t, where, version)
	if name, set := version.step.With["artifact-name"]; set && name != "version-info" {
		t.Errorf("%s: golem-version uploads version.env as %q, want the version-info artifact", where, name)
	}
	build := findJobStep(t, job, "the build of the released binary", func(s jobStep) bool {
		return slices.Contains(s.commands(), `gol build go golem --binary-name gol --build-image "$GO_BUILD_IMAGE"`)
	})
	requireUnconditional(t, where, build)
	if build.index != version.index+1 {
		t.Errorf("%s: %q (index %d) must run immediately after %q (index %d), so the tag and the stamped "+
			"version come from one computation", where, build.step.label(), build.index, version.step.label(), version.index)
	}

	upload := findJobStep(t, job, "the upload of "+releaseBinariesArtifact, uploadsArtifact(releaseBinariesArtifact))
	requireUnconditional(t, where, upload)
	requireBefore(t, where, build, upload)
	if got, want := upload.step.With["path"], "artifacts/projects/golem"; got != want {
		t.Errorf("%s: artifact %s uploads %q, want %q", where, releaseBinariesArtifact, got, want)
	}
	if n := len(slices.DeleteFunc(slices.Clone(job.Steps), func(s jobStep) bool { return !uploadsArtifact("version-info")(s) })); n != 0 {
		t.Errorf("%s: %d step(s) upload version-info besides golem-version; the artifact name would collide", where, n)
	}
}

// golemVersionAction is how Golem's own workflows call the version action.
const golemVersionAction = "./.github/actions/golem-version"

// requireReleaseActionDownloadsNothing pins that golem-release publishes the
// bytes publish_release downloaded and attested: it may neither download
// artifacts of its own nor check out (which wipes pre-staged files).
func requireReleaseActionDownloadsNothing(t *testing.T) {
	t.Helper()
	action := readCompositeAction(t, "golem-release")
	for _, input := range []string{"checkout", "artifact_pattern", "artifact_path"} {
		if _, ok := action.Inputs[input]; ok {
			t.Errorf("golem-release declares input %q; it must not fetch or check out anything", input)
		}
	}
	for _, s := range action.Runs.Steps {
		if strings.HasPrefix(s.Uses, "actions/download-artifact@") || strings.HasPrefix(s.Uses, "actions/checkout@") {
			t.Errorf("golem-release step %q uses %s; the uploaded bytes would not be the attested ones", s.label(), s.Uses)
		}
	}
}

// assertCanAttest checks a job grants what signing an attestation needs. A
// called workflow cannot exceed its caller, so both must grant it.
func assertCanAttest(t *testing.T, where string, perms map[string]string) {
	t.Helper()
	for _, p := range []string{"id-token", "attestations"} {
		if perms[p] != "write" {
			t.Errorf("%s: permission %s = %q, want write", where, p, perms[p])
		}
	}
}

// The release path's policy answer (guards 1 and 2: main, GA-shaped
// version.yaml) and the build's answer (IS_RELEASE in version.env) must agree
// before publishing, and a non-boolean IS_RELEASE must never be read as
// "prerelease".
//
// A leading "v" is accepted on purpose; TestReleaseTagIsTheBinarysVersion says
// why. Anything else around MAJOR.MINOR.PATCH is refused.
func TestReleaseIsReleaseReconciliationGuard(t *testing.T) {
	script := releaseGuardScript(t, "publish_release.yml", "create_release", isReleaseGuard)
	cases := []struct {
		name      string
		isRelease *string
		tag       string
		pass      bool
	}{
		{name: "release with plain tag", isRelease: strPtr("true"), tag: "5.0.0", pass: true},
		{name: "release with v-prefixed tag", isRelease: strPtr("true"), tag: "v5.1.2", pass: true},
		{name: "the build says prerelease", isRelease: strPtr("false"), tag: "5.0.0"},
		{name: "jq null", isRelease: strPtr("null"), tag: "5.0.0"},
		{name: "empty", isRelease: strPtr(""), tag: "5.0.0"},
		{name: "unset", tag: "5.0.0"},
		{name: "not lowercase", isRelease: strPtr("True"), tag: "5.0.0"},
		{name: "release with prerelease tag", isRelease: strPtr("true"), tag: "5.0.0-rc1.3.h1234abcd"},
		{name: "release with empty tag", isRelease: strPtr("true"), tag: ""},
		{name: "release with doubled v prefix", isRelease: strPtr("true"), tag: "vv5.1.2"},
		{name: "release with uppercase V prefix", isRelease: strPtr("true"), tag: "V5.1.2"},
		{name: "release with two-part tag", isRelease: strPtr("true"), tag: "5.1"},
		{name: "release with floating major tag", isRelease: strPtr("true"), tag: "v5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := []string{"VERSION_TAG=" + tc.tag}
			for _, kv := range os.Environ() {
				if !strings.HasPrefix(kv, "IS_RELEASE=") && !strings.HasPrefix(kv, "VERSION_TAG=") {
					env = append(env, kv)
				}
			}
			if tc.isRelease != nil {
				env = append(env, "IS_RELEASE="+*tc.isRelease)
			}
			cmd := exec.Command("bash", "-c", script)
			cmd.Dir = t.TempDir()
			cmd.Env = env
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.pass {
				t.Fatalf("success = %t, want %t: %v\n%s", err == nil, tc.pass, err, out)
			}
			if !tc.pass && !strings.Contains(string(out), "::error") {
				t.Fatalf("refusal must explain the error:\n%s", out)
			}
		})
	}
}

func strPtr(s string) *string { return &s }

// releasePluginProducerWorkflow is the subset of ci.yaml that decides which
// jobs produce the first-party plugin packages and whether the release waits
// for them.
type releasePluginProducerWorkflow struct {
	Jobs map[string]struct {
		Needs any               `yaml:"needs"`
		Uses  string            `yaml:"uses"`
		With  map[string]string `yaml:"with"`
	} `yaml:"jobs"`
}

// releasePluginNeeds returns a job's needs, which YAML allows as one name or
// a list.
func releasePluginNeeds(needs any) []string {
	switch v := needs.(type) {
	case string:
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, n := range v {
			if s, ok := n.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// releasePluginWaits returns every job that job waits for, directly or
// through another job.
func releasePluginWaits(ci releasePluginProducerWorkflow, job string) map[string]bool {
	waits := map[string]bool{}
	pending := releasePluginNeeds(ci.Jobs[job].Needs)
	for len(pending) > 0 {
		next := pending[0]
		pending = pending[1:]
		if !waits[next] {
			waits[next] = true
			pending = append(pending, releasePluginNeeds(ci.Jobs[next].Needs)...)
		}
	}
	return waits
}

// releasePluginProducers returns the ci.yaml jobs that build plugin name with
// build_plugin.yaml, which uploads it as releasePluginArtifact(name).
func releasePluginProducers(ci releasePluginProducerWorkflow, name string) []string {
	var producers []string
	for id, job := range ci.Jobs {
		if job.Uses == "./.github/workflows/build_plugin.yaml" && job.With["plugin-name"] == name {
			producers = append(producers, id)
		}
	}
	slices.Sort(producers)
	return producers
}

// TestReleasePluginPackagesHaveAProducer pins the producer half of the
// first-party plugin packages. create_release downloads each one as a
// required artifact, so ci.yaml must build it with build_plugin.yaml, and the
// release must wait for that build: a release that starts first downloads
// nothing and fails at the cut instead of in review.
func TestReleasePluginPackagesHaveAProducer(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRootForGuards(t), ".github", "workflows", "ci.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var ci releasePluginProducerWorkflow
	if err := yaml.Unmarshal(raw, &ci); err != nil {
		t.Fatalf("parsing ci.yaml: %v", err)
	}
	if _, ok := ci.Jobs["publish_release"]; !ok {
		t.Fatal("ci.yaml has no publish_release job")
	}

	waits := releasePluginWaits(ci, "publish_release")
	for _, name := range plugin.BuiltInPlugins(index.TrackCore) {
		producers := releasePluginProducers(ci, name)
		if len(producers) != 1 {
			t.Errorf("ci.yaml: %d jobs build plugin %q with build_plugin.yaml (%q), want exactly one; "+
				"it produces the %s artifact the release downloads", len(producers), name, producers, releasePluginArtifact(name))
			continue
		}
		if !waits[producers[0]] {
			t.Errorf("ci.yaml: publish_release does not wait for %s, which produces the %s plugin package it releases",
				producers[0], name)
		}
	}

	// build_plugin.yaml uploads the plugin's artifact dir under the name and
	// layout create_release downloads it with.
	build := readWorkflowJob(t, "build_plugin.yaml", "build")
	upload := findJobStep(t, build, "the upload of the plugin package",
		uploadsArtifact("build-golem-${{ inputs.plugin-name }}"))
	requireUnconditional(t, "build_plugin.yaml build", upload)
	if got, want := upload.step.With["path"], "artifacts/projects/golem-${{ inputs.plugin-name }}/"; got != want {
		t.Errorf("build_plugin.yaml uploads %q, want %q: the package must sit at the artifact root", got, want)
	}
}

// runReleaseScript runs a release step's script in dir with extra env and
// returns its output and the GITHUB_OUTPUT it wrote.
func runReleaseScript(t *testing.T, script, dir string, env ...string) (string, string, error) {
	t.Helper()
	outFile := filepath.Join(t.TempDir(), "github_output")
	cmd := exec.Command("bash", "-c", script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), append(env, "GITHUB_OUTPUT="+outFile, "GITHUB_REPOSITORY=owner/repo")...)
	out, err := cmd.CombinedOutput()
	written, _ := os.ReadFile(outFile)
	return string(out), string(written), err
}

// TestReleaseAttestationVisibilityDecision runs the step that decides whether
// a release is attested. Only an explicit private answer skips attestation,
// with a warning; public requires it; any other value refuses the publish so a
// missing payload field can never skip it silently. This mirrors the client,
// which accepts an unattested download only from a private repository.
func TestReleaseAttestationVisibilityDecision(t *testing.T) {
	step := releaseWorkflowStep(t, "publish_release.yml", "create_release", attestVisibilityStep)
	if step.If != "" {
		t.Fatalf("%q only runs `if: %s`; it must decide on every release", attestVisibilityStep, step.If)
	}
	if got, want := step.Env["REPO_PRIVATE"], "${{ github.event.repository.private }}"; got != want {
		t.Fatalf("%q binds REPO_PRIVATE to %q, want %s", attestVisibilityStep, got, want)
	}
	cases := []struct {
		name, value string
		unset       bool
		wantOutput  string
		wantWarning bool
		pass        bool
	}{
		{name: "private", value: "true", wantOutput: "attest=false", wantWarning: true, pass: true},
		{name: "public", value: "false", wantOutput: "attest=true", pass: true},
		{name: "empty", value: ""},
		{name: "unset", unset: true},
		{name: "not lowercase", value: "True"},
		{name: "null", value: "null"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var env []string
			if !tc.unset {
				env = append(env, "REPO_PRIVATE="+tc.value)
			}
			out, written, err := runReleaseScript(t, step.Run, t.TempDir(), env...)
			if (err == nil) != tc.pass {
				t.Fatalf("success = %t, want %t: %v\n%s", err == nil, tc.pass, err, out)
			}
			if !tc.pass {
				if !strings.Contains(out, "::error") || strings.Contains(written, "attest=") {
					t.Fatalf("refusal must explain itself and decide nothing:\n%s\noutput: %q", out, written)
				}
				return
			}
			if strings.TrimSpace(written) != tc.wantOutput {
				t.Fatalf("GITHUB_OUTPUT = %q, want %q", written, tc.wantOutput)
			}
			if got := strings.Contains(out, "::warning::") && strings.Contains(out, "no attestation"); got != tc.wantWarning {
				t.Fatalf("warning naming the missing attestation = %t, want %t:\n%s", got, tc.wantWarning, out)
			}
		})
	}
}

// releaseRequiredAssets is every file a client fetches by name from a
// release: the CLI binaries, each first-party plugin package and the
// descriptor of those packages.
func releaseRequiredAssets() []string {
	assets := []string{releaseArtifactDir + "/gol", releaseArtifactDir + "/gol.exe"}
	for _, name := range plugin.BuiltInPlugins(index.TrackCore) {
		assets = append(assets, releasePluginPackage(name))
	}
	return append(assets, releasePluginDir+"/"+descriptor.FileName)
}

// TestReleaseMergesThePluginDescriptors pins the path of the release's
// golem-plugins.yaml: every plugin build uploads its fragment, and the release
// merges them, with the golem this run built, before the asset guard. Each
// plugin package artifact also holds a fragment under the same name, so
// without the merge the guard would still find a file: one plugin's.
func TestReleaseMergesThePluginDescriptors(t *testing.T) {
	const (
		where    = "publish_release.yml create_release"
		fragment = "descriptor-golem-"
		dir      = releaseArtifactDir + "/descriptors"
	)
	build := readWorkflowJob(t, "build_plugin.yaml", "build")
	upload := findJobStep(t, build, "the upload of the descriptor fragment",
		uploadsArtifact(fragment+"${{ inputs.plugin-name }}"))
	requireUnconditional(t, "build_plugin.yaml build", upload)
	want := "artifacts/projects/golem-${{ inputs.plugin-name }}/" + descriptor.FileName
	if got := upload.step.With["path"]; got != want {
		t.Errorf("build_plugin.yaml uploads %q as the fragment, want %q", got, want)
	}
	if got := upload.step.With["if-no-files-found"]; got != "error" {
		t.Errorf("fragment upload has if-no-files-found %q, want error: a release would drop the plugin", got)
	}

	job := readWorkflowJob(t, "publish_release.yml", "create_release")
	download := findJobStep(t, job, "the download of the fragments", func(s jobStep) bool {
		return strings.HasPrefix(s.Uses, "actions/download-artifact@") && s.With["pattern"] == fragment+"*"
	})
	merge := findJobStep(t, job, "the descriptor merge", stepNamed("Merge the plugin descriptors"))
	guard := findJobStep(t, job, "the required-asset guard", stepNamed(requiredAssetsGuard))
	cli := findJobStep(t, job, "the download of the CLI binaries", downloadsArtifact(releaseBinariesArtifact))
	for _, s := range []indexedStep{download, merge} {
		requireUnconditional(t, where, s)
	}
	requireBefore(t, where, cli, merge)
	requireBefore(t, where, download, merge)
	requireBefore(t, where, merge, guard)
	for _, name := range plugin.BuiltInPlugins(index.TrackCore) {
		// A later package download would overwrite the merged file.
		requireBefore(t, where, findJobStep(t, job, "the download of the "+name+" plugin package",
			downloadsArtifact(releasePluginArtifact(name))), merge)
	}
	if got := download.step.With["path"]; got != dir {
		t.Errorf("%s: fragments are downloaded to %q, want %q", where, got, dir)
	}
	if got := download.step.With["merge-multiple"]; got != "" {
		t.Errorf("%s: fragments are downloaded with merge-multiple %q; they share one file name", where, got)
	}
	command := releaseArtifactDir + "/gol build plugin-descriptor --out " +
		releasePluginDir + "/" + descriptor.FileName + " " + dir
	if !slices.Contains(scriptCommands(merge.step.Run), command) {
		t.Errorf("%s: the merge step does not run %q:\n%s", where, command, merge.step.Run)
	}
}

// TestReleaseRequiredAssetsGuard pins the guard that refuses a release missing
// any required asset. golem-release only refuses when nothing matches, so a
// release missing gol.exe or one plugin package would otherwise ship. The
// guard's list must be exactly the required assets, every one released and
// attested, and it must run before attestation and the release.
func TestReleaseRequiredAssetsGuard(t *testing.T) {
	const where = "publish_release.yml create_release"
	job := readWorkflowJob(t, "publish_release.yml", "create_release")
	guard := findJobStep(t, job, "the required-asset guard", stepNamed(requiredAssetsGuard))
	attest := findJobStep(t, job, "the provenance attestation", stepUses(attestAction))
	publish := findJobStep(t, job, "the release", stepUses(releaseAction))
	requireUnconditional(t, where, guard)
	requireBefore(t, where, guard, attest)
	requireBefore(t, where, guard, publish)
	for _, name := range plugin.BuiltInPlugins(index.TrackCore) {
		requireBefore(t, where, findJobStep(t, job, "the download of the "+name+" plugin package",
			downloadsArtifact(releasePluginArtifact(name))), guard)
	}
	requireBefore(t, where, findJobStep(t, job, "the download of the CLI binaries",
		downloadsArtifact(releaseBinariesArtifact)), guard)

	want := releaseRequiredAssets()
	listed := strings.Fields(guard.step.Env["REQUIRED_ASSETS"])
	if !slices.Equal(listed, want) {
		t.Errorf("%s: REQUIRED_ASSETS = %q, want %q", where, listed, want)
	}
	released := strings.Fields(publish.step.With["files"])
	subjects := strings.Fields(attest.step.With["subject-path"])
	if !slices.Equal(subjects, want) {
		t.Errorf("%s: attest subjects = %q, want the required assets %q", where, subjects, want)
	}
	for _, f := range released {
		if !strings.Contains(f, "/sboms/") && !slices.Contains(want, f) {
			t.Errorf("%s: released file %s is neither a required asset nor an SBOM", where, f)
		}
	}

	script := releaseWorkflowScript(t, "publish_release.yml", "create_release", requiredAssetsGuard)
	assetList := "REQUIRED_ASSETS=" + strings.Join(want, "\n") + "\n"
	cases := []struct {
		name  string
		setup func(dir string)
		env   string
		pass  bool
	}{
		{name: "all present", pass: true},
		{name: "gol.exe missing", setup: func(dir string) { mustRemove(t, filepath.Join(dir, "artifacts", "gol.exe")) }},
		{name: "one plugin missing", setup: func(dir string) {
			mustRemove(t, filepath.Join(dir, releasePluginPackage(plugin.BuiltInPlugins(index.TrackCore)[0])))
		}},
		{name: "empty gol", setup: func(dir string) { mustWrite(t, filepath.Join(dir, "artifacts", "gol"), "") }},
		{name: "directory in place of gol", setup: func(dir string) {
			p := filepath.Join(dir, "artifacts", "gol")
			mustRemove(t, p)
			if err := os.Mkdir(p, 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "empty list", env: "REQUIRED_ASSETS="},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, a := range want {
				p := filepath.Join(dir, a)
				if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
					t.Fatal(err)
				}
				mustWrite(t, p, "x")
			}
			if tc.setup != nil {
				tc.setup(dir)
			}
			env := assetList
			if tc.env != "" {
				env = tc.env
			}
			out, _, err := runReleaseScript(t, script, dir, env)
			if (err == nil) != tc.pass {
				t.Fatalf("success = %t, want %t: %v\n%s", err == nil, tc.pass, err, out)
			}
			if !tc.pass && !strings.Contains(out, "::error") {
				t.Fatalf("refusal must explain the error:\n%s", out)
			}
		})
	}
}

func mustRemove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
