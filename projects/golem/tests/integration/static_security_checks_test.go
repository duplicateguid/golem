//go:build integration && linux

package integration

// Behaviour tests for pr-conventions.yml, security-scanning.yml and zizmor.yml: the scripts
// they call in .github/scripts, and their own `run:` blocks against fake `gh`,
// `curl`, `docker` and `trivy`, so no network, token or scanner is needed. The
// docs-only classifier step has its own file, static_checks_docs_only_test.go.

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	securityWorkflow = "security-scanning.yml"
	zizmorWorkflow   = "zizmor.yml"

	staticChecksJob = "pr-conventions"
	semgrepJob      = "semgrep"
	trivyJob        = "trivy-fs"
	zizmorJob       = "zizmor"
	summaryJob      = "summary"
	scanStepID      = "scan"

	versionEnforceScript = "version-yaml-enforce.sh"
	versionFetchScript   = "version-yaml-fetch-base.sh"
	prTitleScript        = "check-pr-title.sh"
	summaryScript        = "write-check-summary.sh"
	installTrivyScript   = "install-trivy.sh"

	resultSuccess = "success"

	envGithubOutput  = "GITHUB_OUTPUT"
	envStepSummary   = "GITHUB_STEP_SUMMARY"
	envRunnerTemp    = "RUNNER_TEMP"
	envPRTitle       = "PR_TITLE"
	envTrivyVersion  = "TRIVY_VERSION"
	envTrivySHA256   = "TRIVY_SHA256"
	sameRepoGate     = "github.event.pull_request.head.repo.full_name == github.repository"
	notBumpedMessage = "was not bumped"
)

// runBash runs args under bash with env added to the host environment, from dir.
func runBash(t *testing.T, dir string, env map[string]string, args ...string) (string, error) {
	t.Helper()

	cmd := exec.Command("bash", args...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	for name, value := range env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// requireOutcome fails unless the run failed exactly when wantFail and its
// output holds want.
func requireOutcome(t *testing.T, out string, err error, wantFail bool, want string) {
	t.Helper()

	if (err != nil) != wantFail {
		t.Fatalf("err = %v, want failure %v\n%s", err, wantFail, out)
	}
	if !strings.Contains(out, want) {
		t.Errorf("output does not contain %q:\n%s", want, out)
	}
}

// versionYAML renders a version.yaml for core "X.Y.Z" and an optional name line.
func versionYAML(core, nameLine string) string {
	parts := strings.SplitN(core, ".", 3)
	return "major: " + parts[0] + "\nminor: " + parts[1] + "\npatch: " + parts[2] + "\n" + nameLine + "\n"
}

func TestVersionYAMLEnforce(t *testing.T) {
	script := guardScript(t, versionEnforceScript)
	release := func(core string) string { return versionYAML(core, "") }
	pre := func(core, name string) string { return versionYAML(core, "name: "+name) }

	cases := []struct {
		name     string
		head     string
		base     string
		wantFail bool
		want     string
	}{
		{name: "patch bumped", head: release("1.2.4"), base: release("1.2.3"), want: "Version increased 1.2.3 -> 1.2.4"},
		{name: "minor bumped", head: release("1.3.0"), base: release("1.2.9"), want: "Version increased"},
		{name: "major bumped", head: release("2.0.0"), base: release("1.9.9"), want: "Version increased"},
		{name: "patch compares as a number", head: release("1.2.10"), base: release("1.2.9"), want: "Version increased"},
		{name: "unchanged release", head: release("1.2.3"), base: release("1.2.3"), wantFail: true, want: notBumpedMessage},
		{name: "lower release", head: release("1.2.2"), base: release("1.2.3"), wantFail: true, want: "goes down from 1.2.3 to 1.2.2"},
		{name: "prerelease of a released base", head: pre("1.2.3", "alpha"), base: release("1.2.3"), wantFail: true,
			want: "keep name: alpha"},
		{name: "release of a prerelease base", head: release("1.2.3"), base: pre("1.2.3", "alpha"), want: "Version increased 1.2.3-alpha -> 1.2.3"},
		{name: "same prerelease line", head: pre("5.0.0", "alpha"), base: pre("5.0.0", "alpha"), want: "no bump required"},
		{name: "prerelease advances", head: pre("1.2.3", "rc"), base: pre("1.2.3", "beta"), want: "Version increased"},
		{name: "numeric identifiers compare numerically", head: pre("1.2.3", "rc.10"), base: pre("1.2.3", "rc.9"), want: "Version increased"},
		{name: "word sorts above number", head: pre("1.2.3", "alpha"), base: pre("1.2.3", "1"), want: "Version increased"},
		{name: "number sorts below word", head: pre("1.2.3", "1"), base: pre("1.2.3", "alpha"), wantFail: true, want: "goes down"},
		{name: "more identifiers", head: pre("1.2.3", "alpha.1"), base: pre("1.2.3", "alpha"), want: "Version increased"},
		{name: "fewer identifiers", head: pre("1.2.3", "alpha"), base: pre("1.2.3", "alpha.1"), wantFail: true,
			want: "match the base's 1.2.3-alpha.1"},
		{name: "lower than a prerelease base", head: release("1.2.2"), base: pre("1.2.3", "alpha"), wantFail: true,
			want: "release 1.2.3 (remove name)"},
		{name: "quoted name with comment", head: pre("1.2.3", `"alpha" # line`), base: pre("1.2.3", "'alpha'"), want: "no bump required"},
		{name: "comment-only name is a release", head: versionYAML("1.2.3", "name:   # none"), base: release("1.2.3"),
			wantFail: true, want: notBumpedMessage},
		{name: "null name is a release", head: pre("1.2.3", "~"), base: release("1.2.3"), wantFail: true, want: notBumpedMessage},
		{name: "commented number", head: "major: 1 # m\nminor: 2\npatch: 4\r\n", base: release("1.2.3"), want: "Version increased"},
		{name: "odd name warns", head: pre("1.2.4", "a_b"), base: release("1.2.3"), want: "::warning::"},
		{name: "no base file content", head: release("1.0.0"), base: "", want: "treating 1.0.0 as new"},
		{name: "unparseable base", head: release("1.2.4"), base: "major: x\n", wantFail: true, want: "base ref's version.yaml"},
		{name: "missing head field", head: "major: 1\nminor: 2\n", base: release("1.2.3"), wantFail: true, want: "unable to parse"},
		{name: "repeated major in head", head: release("1.2.4") + "major: 0\n", base: release("1.2.3"), wantFail: true,
			want: "major appears more than once at top level in head.yaml"},
		{name: "repeated minor in head", head: release("1.2.4") + "minor: 9\n", base: release("1.2.3"), wantFail: true,
			want: "minor appears more than once"},
		{name: "repeated patch in head", head: release("1.2.4") + "patch: 0\n", base: release("1.2.3"), wantFail: true,
			want: "patch appears more than once"},
		{name: "repeated quoted key in head", head: release("1.2.4") + "\"patch\" : 0\n", base: release("1.2.3"), wantFail: true,
			want: "patch appears more than once"},
		{name: "repeated name in head", head: pre("1.2.4", "rc") + "name: alpha\n", base: release("1.2.3"), wantFail: true,
			want: "name appears more than once"},
		{name: "repeated patch in base", head: release("1.2.4"), base: release("1.2.3") + "patch: 9\n", wantFail: true,
			want: "patch appears more than once at top level in the base ref's version.yaml"},
		{name: "repeated name in base", head: release("1.2.4"), base: pre("1.2.3", "rc") + "name: rc\n", wantFail: true,
			want: "name appears more than once"},
		{name: "nested keys may repeat", head: release("1.2.4") + "extra:\n  patch: 1\n  name: x\n", base: release("1.2.3"),
			want: "Version increased"},
		{name: "leading zero in head", head: release("1.02.3"), base: release("1.2.3"), wantFail: true, want: "unable to parse"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, "head.yaml"), tc.head)
			writeFile(t, filepath.Join(dir, "base.yaml"), tc.base)
			out, err := runBash(t, dir, nil, script, "head.yaml", "base.yaml")
			requireOutcome(t, out, err, tc.wantFail, tc.want)
		})
	}
}

func TestVersionYAMLEnforceRefusesBadArguments(t *testing.T) {
	script := guardScript(t, versionEnforceScript)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "v.yaml"), versionYAML("1.0.0", ""))

	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"one argument": {args: []string{"v.yaml"}, want: "usage:"},
		"no head":      {args: []string{"none.yaml", "v.yaml"}, want: "none.yaml does not exist"},
		"no base":      {args: []string{"v.yaml", "none.yaml"}, want: "base file none.yaml does not exist"},
	} {
		t.Run(name, func(t *testing.T) {
			out, err := runBash(t, dir, nil, append([]string{script}, tc.args...)...)
			requireOutcome(t, out, err, true, tc.want)
		})
	}
}

// fakeContentsGh answers `gh api -X GET <path>`: FILE_MODE and ROOT_MODE pick
// the reply for version.yaml and for the contents root (ok, 404, 500, noauth).
const fakeContentsGh = `#!/usr/bin/env bash
printf '%s\n' "$*" >> "$GH_LOG"
case "$4" in
  */contents/) mode="${ROOT_MODE:-ok}" ;;
  *) mode="${FILE_MODE:-ok}" ;;
esac
case "$mode" in
  ok) printf '%b' "${FILE_BODY-major: 1\nminor: 0\npatch: 0\n}" ;;
  404) echo "gh: Not Found (HTTP 404)" >&2; exit 1 ;;
  500) echo "gh: Server Error (HTTP 500)" >&2; exit 1 ;;
  noauth) echo "gh: set the GH_TOKEN environment variable" >&2; exit 4 ;;
esac
`

// fakeBin writes one executable into a new directory and returns that directory.
func fakeBin(t *testing.T, name, body string) string {
	t.Helper()
	dir := t.TempDir()
	writeExecutable(t, filepath.Join(dir, name), body)
	return dir
}

// withPath prefixes dir to the host PATH.
func withPath(dir string) string {
	return dir + string(os.PathListSeparator) + os.Getenv("PATH")
}

func TestVersionYAMLFetchBase(t *testing.T) {
	script := guardScript(t, versionFetchScript)
	ghDir := fakeBin(t, "gh", fakeContentsGh)

	cases := []struct {
		name     string
		env      map[string]string
		wantFail bool
		want     string
		wantFile string
		wantCall string
	}{
		{name: "present", wantFile: "major: 1\nminor: 0\npatch: 0\n", wantCall: "-f ref=release/1.x#2+rc"},
		{name: "default branch sends no ref", env: map[string]string{"BASE_REF": ""}, wantFile: "major: 1\nminor: 0\npatch: 0\n"},
		{name: "absent", env: map[string]string{"FILE_MODE": "404"}, want: "does not exist on base ref"},
		{name: "404 and unreadable root", env: map[string]string{"FILE_MODE": "404", "ROOT_MODE": "404"},
			wantFail: true, want: "needs 'contents: read'"},
		{name: "server error", env: map[string]string{"FILE_MODE": "500"}, wantFail: true, want: "HTTP 500"},
		{name: "no status", env: map[string]string{"FILE_MODE": "noauth"}, wantFail: true, want: "GH_TOKEN"},
		{name: "empty file", env: map[string]string{"FILE_BODY": ""}, wantFail: true, want: "is empty"},
		{name: "no repo", env: map[string]string{"REPO": ""}, wantFail: true, want: "REPO is not set"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			env := map[string]string{
				"PATH": withPath(ghDir), "GH_LOG": filepath.Join(dir, "calls"),
				"REPO": "duplicateguid/example", "BASE_REF": "release/1.x#2+rc",
			}
			for name, value := range tc.env {
				env[name] = value
			}
			out, err := runBash(t, dir, env, script, "base.yaml")
			requireOutcome(t, out, err, tc.wantFail, tc.want)
			requireBaseFile(t, filepath.Join(dir, "base.yaml"), tc.wantFail, tc.wantFile)
			requireCall(t, env["GH_LOG"], env["BASE_REF"], tc.wantCall)
		})
	}
}

// requireBaseFile fails unless a failed fetch left no file, and a successful one
// left exactly want.
func requireBaseFile(t *testing.T, path string, failed bool, want string) {
	t.Helper()
	got, err := os.ReadFile(path) //nolint:gosec // test temp file
	if failed {
		if err == nil {
			t.Errorf("a failed fetch must leave no base file, got %q", got)
		}
		return
	}
	if err != nil || string(got) != want {
		t.Errorf("base file = %q (%v), want %q", got, err, want)
	}
}

// requireCall checks the logged gh arguments for want, and that an empty ref
// was never sent as a parameter.
func requireCall(t *testing.T, log, ref, want string) {
	t.Helper()
	calls := readIfPresent(log)
	if !strings.Contains(calls, want) {
		t.Errorf("gh calls do not contain %q:\n%s", want, calls)
	}
	if ref == "" && strings.Contains(calls, "ref=") {
		t.Errorf("an empty BASE_REF must send no ref parameter:\n%s", calls)
	}
}

func TestVersionYAMLFetchBaseNeedsArgumentsAndGh(t *testing.T) {
	script := guardScript(t, versionFetchScript)

	out, err := runBash(t, t.TempDir(), map[string]string{"REPO": "o/r"}, script)
	requireOutcome(t, out, err, true, "usage:")

	bash, lookErr := exec.LookPath("bash")
	if lookErr != nil {
		t.Fatal(lookErr)
	}
	cmd := exec.Command(bash, script, "base.yaml")
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"REPO=o/r", "PATH=" + t.TempDir()}
	noGh, err := cmd.CombinedOutput()
	requireOutcome(t, string(noGh), err, true, "gh CLI is not on PATH")
}

func TestCheckPRTitle(t *testing.T) {
	script := guardScript(t, prTitleScript)

	good := []string{
		"feat: add pagination", "fix: correct the parser", "docs: explain it",
		"chore(deps): bump checkout", "refactor!: drop the old source", "ci(lint): run it", "wip: draft",
	}
	bad := []string{
		"add pagination", "feature: not a type", "fix - correct", "feat:missing space",
		"FIX: uppercase", "chore: ", "", `x"; exit 0; "feat: y`,
	}
	for _, title := range good {
		out, err := runBash(t, t.TempDir(), map[string]string{envPRTitle: title}, script)
		if err != nil {
			t.Errorf("title %q refused: %v\n%s", title, err, out)
		}
	}
	for _, title := range bad {
		out, err := runBash(t, t.TempDir(), map[string]string{envPRTitle: title}, script)
		if err == nil || !strings.Contains(out, "PR title check failed") {
			t.Errorf("title %q accepted: %v\n%s", title, err, out)
		}
	}
}

// commandFiles returns env holding fresh runner command files, and their paths.
func commandFiles(t *testing.T) map[string]string {
	t.Helper()
	dir := t.TempDir()
	return map[string]string{
		envGithubOutput: filepath.Join(dir, "output"),
		envStepSummary:  filepath.Join(dir, "step-summary"),
		envRunnerTemp:   dir,
	}
}

func TestWriteCheckSummary(t *testing.T) {
	script := guardScript(t, summaryScript)

	cases := []struct {
		name        string
		needsFailed string
		args        []string
		wantFailed  string
		wantLines   []string
		wantAbsent  string
	}{
		{name: "all pass", args: []string{"false", "A broke", "", "B broke"}, wantFailed: "failed=false", wantAbsent: "broke"},
		{name: "one failed", needsFailed: "true", args: []string{"true", "A broke", "false", "B broke"},
			wantFailed: "failed=true", wantLines: []string{"A broke"}, wantAbsent: "B broke"},
		{name: "both failed", args: []string{"true", "A broke", "true", "B broke"},
			wantFailed: "failed=true", wantLines: []string{"A broke\nB broke\n"}},
		{name: "a job failed without a flag", needsFailed: "true", args: []string{"false", "A broke"},
			wantFailed: "failed=true", wantLines: []string{"review the logs"}, wantAbsent: "A broke"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := commandFiles(t)
			env["NEEDS_FAILED"] = tc.needsFailed
			out, err := runBash(t, t.TempDir(), env, append([]string{script}, tc.args...)...)
			requireOutcome(t, out, err, false, "")
			output := readIfPresent(env[envGithubOutput])
			requireContains(t, "GITHUB_OUTPUT", output, append(tc.wantLines, tc.wantFailed)...)
			requireContains(t, "step summary", readIfPresent(env[envStepSummary]), tc.wantLines...)
			if tc.wantAbsent != "" && strings.Contains(output, tc.wantAbsent) {
				t.Errorf("GITHUB_OUTPUT holds %q:\n%s", tc.wantAbsent, output)
			}
		})
	}

	out, err := runBash(t, t.TempDir(), commandFiles(t), script, "true")
	requireOutcome(t, out, err, true, "pairs")
}

func requireContains(t *testing.T, where, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s does not contain %q:\n%s", where, want, text)
		}
	}
}

// fakeCurl copies FAKE_ARCHIVE to the -o path and logs its arguments.
const fakeCurl = `#!/usr/bin/env bash
printf '%s\n' "$*" >> "$CURL_LOG"
[ -z "${CURL_FAIL:-}" ] || exit 22
while [ $# -gt 0 ]; do
  [ "$1" != "-o" ] || out="$2"
  shift
done
cp "$FAKE_ARCHIVE" "$out"
`

// fakeTrivyArchive builds a release archive holding a fake trivy and returns its
// path and sha256.
func fakeTrivyArchive(t *testing.T) (path, sum string) {
	t.Helper()
	dir := t.TempDir()
	writeExecutable(t, filepath.Join(dir, "trivy"), "#!/bin/sh\necho fake-trivy \"$@\"\n")
	writeFile(t, filepath.Join(dir, "LICENSE"), "text\n")
	path = filepath.Join(dir, "trivy.tar.gz")
	out, err := exec.Command("tar", "-czf", path, "-C", dir, "trivy", "LICENSE").CombinedOutput()
	if err != nil {
		t.Fatalf("tar: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(path) //nolint:gosec // test temp file
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	return path, hex.EncodeToString(digest[:])
}

// trivyEnv is the environment of an install against the fake release.
func trivyEnv(t *testing.T) map[string]string {
	t.Helper()
	archive, sum := fakeTrivyArchive(t)
	env := commandFiles(t)
	env["PATH"] = withPath(fakeBin(t, "curl", fakeCurl))
	env["CURL_LOG"] = filepath.Join(t.TempDir(), "curl-log")
	env["FAKE_ARCHIVE"] = archive
	env[envTrivyVersion] = "9.9.9"
	env[envTrivySHA256] = sum
	return env
}

func TestInstallTrivy(t *testing.T) {
	script := guardScript(t, installTrivyScript)

	cases := []struct {
		name     string
		env      map[string]string
		wantFail bool
		want     string
	}{
		{name: "verified"},
		{name: "checksum mismatch", env: map[string]string{envTrivySHA256: strings.Repeat("0", 64)}, wantFail: true, want: "sha256 mismatch"},
		{name: "download fails", env: map[string]string{"CURL_FAIL": "1"}, wantFail: true},
		{name: "no version", env: map[string]string{envTrivyVersion: ""}, wantFail: true, want: "TRIVY_VERSION is not set"},
		{name: "no checksum", env: map[string]string{envTrivySHA256: ""}, wantFail: true, want: "TRIVY_SHA256 is not set"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := trivyEnv(t)
			for name, value := range tc.env {
				env[name] = value
			}
			bin := filepath.Join(t.TempDir(), "bin")
			out, err := runBash(t, t.TempDir(), env, script, bin)
			requireOutcome(t, out, err, tc.wantFail, tc.want)
			_, statErr := os.Stat(filepath.Join(bin, "trivy"))
			if installed := statErr == nil; installed == tc.wantFail {
				t.Errorf("trivy installed = %v after failure = %v", installed, tc.wantFail)
			}
		})
	}

	out, err := runBash(t, t.TempDir(), trivyEnv(t), script)
	requireOutcome(t, out, err, true, "usage:")
}

// checksDoc is the part of the two workflows these tests read.
type checksDoc struct {
	On          map[string]any    `yaml:"on"`
	Permissions map[string]string `yaml:"permissions"`
	Jobs        map[string]struct {
		Permissions map[string]string `yaml:"permissions"`
		Outputs     map[string]string `yaml:"outputs"`
		Env         map[string]string `yaml:"env"`
		Steps       []jobStep         `yaml:"steps"`
	} `yaml:"jobs"`
}

func readChecksDoc(t *testing.T, file string) checksDoc {
	t.Helper()
	var doc checksDoc
	path := filepath.Join(repoRootForGuards(t), ".github", "workflows", file)
	if err := yaml.Unmarshal([]byte(readFile(t, path)), &doc); err != nil {
		t.Fatalf("parsing %s: %v", file, err)
	}
	return doc
}

// stepByName returns the step of job called name.
func (d checksDoc) stepByName(t *testing.T, job, name string) jobStep {
	t.Helper()
	for _, step := range d.Jobs[job].Steps {
		if step.Name == name {
			return step
		}
	}
	t.Fatalf("job %q has no step %q", job, name)
	return jobStep{}
}

// runStep executes a step's run: block as the runner would, from a directory
// holding the repository's .github/scripts and a version.yaml.
func runStep(t *testing.T, step jobStep, env map[string]string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".github"), 0o750); err != nil {
		t.Fatal(err)
	}
	scripts := filepath.Join(repoRootForGuards(t), ".github", "scripts")
	if err := os.Symlink(scripts, filepath.Join(dir, ".github", "scripts")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "version.yaml"), versionYAML("1.0.1", ""))
	writeFile(t, filepath.Join(dir, "step.sh"), step.Run)
	return runBash(t, dir, env, "--noprofile", "--norc", "-eo", "pipefail", "step.sh")
}

func TestStaticCheckStepsRun(t *testing.T) {
	doc := readChecksDoc(t, staticChecksWorkflow)
	env := commandFiles(t)
	env["PATH"] = withPath(fakeBin(t, "gh", fakeContentsGh))
	env["GH_LOG"] = filepath.Join(env[envRunnerTemp], "calls")
	env["REPO"] = "duplicateguid/example"
	env["BASE_REF"] = "main"

	out, err := runStep(t, doc.stepByName(t, staticChecksJob, "Enforce version.yaml update"), env)
	requireOutcome(t, out, err, false, "Version increased 1.0.0 -> 1.0.1")

	env[envPRTitle] = "nope"
	out, err = runStep(t, doc.stepByName(t, staticChecksJob, "Enforce conventional PR title"), env)
	requireOutcome(t, out, err, true, "PR title check failed")
}

func TestSecurityScanStepsRun(t *testing.T) {
	doc := readChecksDoc(t, securityWorkflow)

	t.Run("semgrep", func(t *testing.T) {
		env := commandFiles(t)
		env["PATH"] = withPath(fakeBin(t, "docker", "#!/bin/sh\necho \"$@\"\n"))
		env["GITHUB_WORKSPACE"] = "/work"
		env["SEMGREP_IMAGE"] = doc.Jobs[semgrepJob].Env["SEMGREP_IMAGE"]
		out, err := runStep(t, doc.stepByName(t, semgrepJob, "Run Semgrep"), env)
		requireOutcome(t, out, err, false, env["SEMGREP_IMAGE"])
		requireContains(t, "docker arguments", out, "/work:/src:ro", "semgrep scan --error",
			"--config p/default", "--config p/golang", "--config p/github-actions")
	})

	t.Run("trivy", func(t *testing.T) {
		env := trivyEnv(t)
		out, err := runStep(t, doc.stepByName(t, trivyJob, "Install Trivy"), env)
		requireOutcome(t, out, err, false, "")
		requireContains(t, "download", readIfPresent(env["CURL_LOG"]),
			"releases/download/v9.9.9/trivy_9.9.9_Linux-64bit.tar.gz")
		out, err = runStep(t, doc.stepByName(t, trivyJob, "Run Trivy"), env)
		requireOutcome(t, out, err, false, "fake-trivy fs --exit-code 1")
	})

}

// evalExpression evaluates the subset of GitHub's expression language the two
// workflows use for results and outputs: `ref == 'x'` and `ref != 'x'` joined
// by && and ||, without parentheses. A ref missing from refs is empty.
func evalExpression(t *testing.T, expression string, refs map[string]string) string {
	t.Helper()
	body, ok := strings.CutPrefix(expression, "${{ ")
	body, closed := strings.CutSuffix(body, " }}")
	if !ok || !closed {
		t.Fatalf("not an expression: %q", expression)
	}
	comparison := regexp.MustCompile(`^([\w.-]+) (==|!=) '([^']*)'$`)
	holds := func(term string) bool {
		m := comparison.FindStringSubmatch(term)
		if m == nil {
			t.Fatalf("unsupported term %q in %q", term, expression)
		}
		return (refs[m[1]] == m[3]) == (m[2] == "==")
	}
	result := slices.ContainsFunc(strings.Split(body, " || "), func(alternative string) bool {
		return !slices.ContainsFunc(strings.Split(alternative, " && "), func(term string) bool { return !holds(term) })
	})
	return strconv.FormatBool(result)
}

// summarize runs the summary step of file with its env evaluated against refs,
// and returns what it wrote to GITHUB_OUTPUT.
func summarize(t *testing.T, file, stepName string, refs map[string]string) (string, map[string]string) {
	t.Helper()
	doc := readChecksDoc(t, file)
	step := doc.stepByName(t, summaryJob, stepName)
	env := commandFiles(t)
	headings := doc.Jobs[summaryJob].Env
	for name, value := range headings {
		env[name] = value
	}
	for name, expression := range step.Env {
		env[name] = evalExpression(t, expression, refs)
	}
	out, err := runStep(t, step, env)
	requireOutcome(t, out, err, false, "")
	return readIfPresent(env[envGithubOutput]), headings
}

// requireHeadings fails unless output reports exactly the wanted headings, and
// failed=false only when nothing at all is wrong.
func requireHeadings(t *testing.T, output string, headings map[string]string, wantFailed bool, want ...string) {
	t.Helper()
	requireContains(t, "GITHUB_OUTPUT", output, "failed="+strconv.FormatBool(wantFailed))
	for name, heading := range headings {
		if !strings.HasPrefix(name, "ERR_") {
			continue
		}
		requireContains(t, name, heading, "failed or did not complete")
		if got := strings.Contains(output, heading); got != slices.Contains(want, name) {
			t.Errorf("%s reported = %v, want %v:\n%s", name, got, !got, output)
		}
	}
}

func TestSecuritySummaryReportsIncompleteJobs(t *testing.T) {
	const semgrep, trivy = "ERR_SEMGREP", "ERR_TRIVYFS"
	cases := []struct {
		name          string
		semgrepResult string
		trivyResult   string
		trivyScan     string
		want          []string
	}{
		{name: "all pass", semgrepResult: resultSuccess, trivyResult: resultSuccess, trivyScan: "false"},
		{name: "advisory finding", semgrepResult: resultSuccess, trivyResult: resultSuccess, trivyScan: "true", want: []string{trivy}},
		{name: "crash before the scan", semgrepResult: resultSuccess, trivyResult: "failure", want: []string{trivy}},
		{name: "timeout", semgrepResult: "cancelled", trivyResult: resultSuccess, trivyScan: "false", want: []string{semgrep}},
		{name: "both incomplete", semgrepResult: "failure", trivyResult: "cancelled", want: []string{semgrep, trivy}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			output, headings := summarize(t, securityWorkflow, "Build security scanning summary", map[string]string{
				"needs.semgrep.result":               tc.semgrepResult,
				"needs.semgrep.outputs.scan_failed":  "false",
				"needs.trivy-fs.result":              tc.trivyResult,
				"needs.trivy-fs.outputs.scan_failed": tc.trivyScan,
			})
			requireHeadings(t, output, headings, len(tc.want) > 0, tc.want...)
		})
	}
}

func TestStaticSummaryReportsIncompleteJobs(t *testing.T) {
	const version, title = "ERR_VERSION_YAML", "ERR_PR_TITLE"
	outputs := readChecksDoc(t, staticChecksWorkflow).Jobs[staticChecksJob].Outputs
	cases := []struct {
		name           string
		result         string
		versionOutcome string
		titleOutcome   string
		wantFailed     bool
		want           []string
	}{
		{name: "all pass", result: resultSuccess, versionOutcome: resultSuccess, titleOutcome: resultSuccess},
		{name: "docs-only skip", result: resultSuccess, versionOutcome: "skipped", titleOutcome: resultSuccess},
		{name: "title alone", result: "failure", versionOutcome: resultSuccess, titleOutcome: "failure",
			wantFailed: true, want: []string{title}},
		{name: "title on a docs-only PR", result: "failure", versionOutcome: "skipped", titleOutcome: "failure",
			wantFailed: true, want: []string{title}},
		{name: "version alone", result: "failure", versionOutcome: "failure", titleOutcome: resultSuccess,
			wantFailed: true, want: []string{version}},
		{name: "checkout crashed", result: "failure", versionOutcome: "skipped", titleOutcome: "skipped",
			wantFailed: true, want: []string{version, title}},
		{name: "timeout before any check", result: "cancelled", wantFailed: true, want: []string{version, title}},
		{name: "timeout after the checks", result: "cancelled", versionOutcome: resultSuccess, titleOutcome: resultSuccess,
			wantFailed: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			steps := map[string]string{
				"steps.version-check.outcome":  tc.versionOutcome,
				"steps.pr-title-check.outcome": tc.titleOutcome,
			}
			refs := map[string]string{"needs.pr-conventions.result": tc.result}
			for name, expression := range outputs {
				refs["needs.pr-conventions.outputs."+name] = evalExpression(t, expression, steps)
			}
			output, headings := summarize(t, staticChecksWorkflow, "Build PR conventions summary", refs)
			requireHeadings(t, output, headings, tc.wantFailed, tc.want...)
		})
	}
}

func TestSecurityScansAreAdvisoryAndPinned(t *testing.T) {
	doc := readChecksDoc(t, securityWorkflow)

	for _, job := range []string{semgrepJob, trivyJob} {
		var scans int
		for _, step := range doc.Jobs[job].Steps {
			if step.ID == scanStepID {
				scans++
				if step.ContinueOnError != true {
					t.Errorf("%s: the scan must be advisory (continue-on-error: true)", job)
				}
			}
		}
		if scans != 1 {
			t.Errorf("%s has %d scan steps, want 1", job, scans)
		}
		if got := doc.Jobs[job].Outputs["scan_failed"]; got != "${{ steps.scan.outcome == 'failure' }}" {
			t.Errorf("%s: output scan_failed = %q", job, got)
		}
	}

	digest := regexp.MustCompile(`^semgrep/semgrep@sha256:[0-9a-f]{64}$`)
	if image := doc.Jobs[semgrepJob].Env["SEMGREP_IMAGE"]; !digest.MatchString(image) {
		t.Errorf("SEMGREP_IMAGE = %q, want the official image pinned by digest", image)
	}
	env := doc.Jobs[trivyJob].Env
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(env[envTrivyVersion]) ||
		!regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(env[envTrivySHA256]) {
		t.Errorf("trivy pin = %q %q, want a version and a sha256", env[envTrivyVersion], env[envTrivySHA256])
	}
}

// TestZizmorBlocksAndIsPinned holds the workflow scan to what makes it a gate:
// a finding fails the job, and what is installed is the pinned wheel.
func TestZizmorBlocksAndIsPinned(t *testing.T) {
	doc := readChecksDoc(t, zizmorWorkflow)
	job := doc.Jobs[zizmorJob]

	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(job.Env["ZIZMOR_VERSION"]) ||
		!regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(job.Env["ZIZMOR_SHA256"]) {
		t.Errorf("zizmor pin = %q %q, want a version and a sha256", job.Env["ZIZMOR_VERSION"], job.Env["ZIZMOR_SHA256"])
	}
	for _, step := range job.Steps {
		if step.ContinueOnError == true || step.If != "" {
			t.Errorf("step %q may be skipped or fail unseen", step.label())
		}
	}
	requireContains(t, "install", doc.stepByName(t, zizmorJob, "Install zizmor").Run,
		"--require-hashes", "zizmor==${ZIZMOR_VERSION} --hash=sha256:${ZIZMOR_SHA256}")

	env := commandFiles(t)
	bin := filepath.Join(env[envRunnerTemp], "zizmor", "bin")
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(bin, "zizmor"), "#!/bin/sh\necho \"$@\"\nexit 13\n")
	out, err := runStep(t, doc.stepByName(t, zizmorJob, "Run zizmor"), env)
	requireOutcome(t, out, err, true, "--config .github/zizmor.yml --persona pedantic .github")
}

// TestCheckWorkflowsAreSafeOnPullRequests pins what keeps these pull_request
// workflows safe and usable: no expression is spliced into a script, only the
// summary job may write, and it does not try to on a fork.
func TestCheckWorkflowsAreSafeOnPullRequests(t *testing.T) {
	for _, file := range []string{staticChecksWorkflow, securityWorkflow, zizmorWorkflow} {
		t.Run(file, func(t *testing.T) {
			doc := readChecksDoc(t, file)
			if _, ok := doc.On["pull_request"]; !ok || len(doc.On) != 1 {
				t.Errorf("on = %v, want pull_request only", doc.On)
			}
			requireReadOnly(t, "workflow", doc.Permissions)
			for name, job := range doc.Jobs {
				if name == summaryJob {
					want := map[string]string{"contents": "read", "pull-requests": "write"}
					if !maps.Equal(job.Permissions, want) {
						t.Errorf("%s permissions = %v, want %v", name, job.Permissions, want)
					}
				} else {
					requireReadOnly(t, name, job.Permissions)
				}
				for _, step := range job.Steps {
					requireSafeStep(t, step)
				}
			}
		})
	}
}

func requireReadOnly(t *testing.T, where string, permissions map[string]string) {
	t.Helper()
	if len(permissions) == 0 {
		t.Errorf("%s declares no permissions", where)
	}
	for scope, level := range permissions {
		if level != "read" {
			t.Errorf("%s grants %s: %s", where, scope, level)
		}
	}
}

func requireSafeStep(t *testing.T, step jobStep) {
	t.Helper()
	if strings.Contains(step.Run, "${{") {
		t.Errorf("step %q interpolates ${{ }} inside run:; pass values through env:", step.label())
	}
	if strings.HasPrefix(step.Uses, "actions/checkout@") && step.With["persist-credentials"] != "false" {
		t.Errorf("step %q must set persist-credentials: false", step.label())
	}
	if strings.HasPrefix(step.Uses, "marocchino/") && !strings.Contains(step.If, sameRepoGate) {
		t.Errorf("step %q comments on fork pull requests, whose token cannot", step.label())
	}
}

// TestStaticChecksBlockThroughTheFinalStep pins the gate: both checks continue
// so that both report, and the last step then fails the job for either.
func TestStaticChecksBlockThroughTheFinalStep(t *testing.T) {
	doc := readChecksDoc(t, staticChecksWorkflow)
	gate := doc.stepByName(t, staticChecksJob, "Fail if any check failed")
	for _, id := range []string{"version-check", "pr-title-check"} {
		requireContains(t, "final step condition", gate.If, "steps."+id+".outcome == 'failure'")
	}
	title := doc.stepByName(t, staticChecksJob, "Enforce conventional PR title")
	if got := title.Env[envPRTitle]; got != "${{ github.event.pull_request.title }}" {
		t.Errorf("PR_TITLE = %q", got)
	}
}
