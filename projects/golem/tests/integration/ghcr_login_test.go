//go:build integration && linux

package integration

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Golem's own jobs log in to ghcr.io with the run's token before they pull a
// private build image. These tests hold the login script to never failing and
// never printing the token, and the workflows to the wiring and permissions
// that make the login work without breaking a consumer.

const (
	ghcrLoginScript = "ghcr-login.sh"
	ghcrLoginStep   = "Log in to ghcr.io with the run token"
	ghcrTokenEnv    = "GHCR_TOKEN"
	runTokenExpr    = "${{ github.token }}"
	packagesScope   = "packages"
	readLevel       = "read"
	loginWarning    = "::warning title=ghcr.io login skipped::"
	fakeToken       = "fake-token-value-for-test"

	localWorkflowPrefix = "$/" + contractWorkflowsDir + "/"
)

// fakeLoginDocker records its arguments and its stdin, and exits $LOGIN_EXIT.
const fakeLoginDocker = `#!/bin/sh
printf '%s\n' "$*" >> "$DOCKER_LOG"
cat > "$DOCKER_STDIN"
exit "$LOGIN_EXIT"
`

type loginRun struct {
	output string
	err    error
	calls  []string
	stdin  string
}

func runGhcrLogin(t *testing.T, loginExit string, env ...string) loginRun {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(fakeLoginDocker), 0o700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "docker.log")
	stdin := filepath.Join(dir, "stdin")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", guardScript(t, ghcrLoginScript))
	cmd.Env = append([]string{
		"PATH=" + bin + ":/usr/bin:/bin",
		"HOME=" + dir,
		"DOCKER_LOG=" + log,
		"DOCKER_STDIN=" + stdin,
		"LOGIN_EXIT=" + loginExit,
	}, env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	run := loginRun{err: cmd.Run(), output: out.String()}
	if raw, err := os.ReadFile(log); err == nil { //nolint:gosec // test temp file
		run.calls = strings.Split(strings.TrimSpace(string(raw)), "\n")
	}
	if raw, err := os.ReadFile(stdin); err == nil { //nolint:gosec // test temp file
		run.stdin = string(raw)
	}
	return run
}

func TestGhcrLoginNeverFailsAndNeverPrintsTheToken(t *testing.T) {
	cases := []struct {
		name      string
		loginExit string
		env       []string
		wantCall  string
		wantWarn  bool
	}{
		{
			name: "login succeeds", loginExit: "0",
			env:      []string{ghcrTokenEnv + "=" + fakeToken, "GITHUB_ACTOR=octo"},
			wantCall: "login ghcr.io --username octo --password-stdin",
		},
		{
			name: "explicit user wins", loginExit: "0",
			env:      []string{ghcrTokenEnv + "=" + fakeToken, "GHCR_USER=bot", "GITHUB_ACTOR=octo"},
			wantCall: "login ghcr.io --username bot --password-stdin",
		},
		{
			name: "no actor falls back to a fixed name", loginExit: "0",
			env:      []string{ghcrTokenEnv + "=" + fakeToken},
			wantCall: "login ghcr.io --username github-actions --password-stdin",
		},
		{
			name: "login fails", loginExit: "1",
			env:      []string{ghcrTokenEnv + "=" + fakeToken, "GITHUB_ACTOR=octo"},
			wantCall: "login ghcr.io --username octo --password-stdin",
			wantWarn: true,
		},
		{name: "no token", loginExit: "0", wantWarn: true},
		{name: "empty token", loginExit: "0", env: []string{ghcrTokenEnv + "="}, wantWarn: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := runGhcrLogin(t, tc.loginExit, tc.env...)
			if run.err != nil {
				t.Fatalf("script failed: %v\n%s", run.err, run.output)
			}
			if strings.Contains(run.output, fakeToken) {
				t.Errorf("output prints the token: %q", run.output)
			}
			if got := strings.Contains(run.output, loginWarning); got != tc.wantWarn {
				t.Errorf("warning = %v, want %v; output %q", got, tc.wantWarn, run.output)
			}
			requireLoginCall(t, run, tc.wantCall)
		})
	}
}

func requireLoginCall(t *testing.T, run loginRun, want string) {
	t.Helper()
	if want == "" {
		if len(run.calls) != 0 {
			t.Errorf("docker calls = %q, want none", run.calls)
		}
		return
	}
	if len(run.calls) != 1 || run.calls[0] != want {
		t.Errorf("docker calls = %q, want %q", run.calls, want)
	}
	if run.stdin != fakeToken {
		t.Errorf("docker stdin = %q, want the token", run.stdin)
	}
}

// loginWiring is one job that logs in before the step that pulls the image.
type loginWiring struct {
	file, job, before string
}

// TestJobsLogInBeforeTheyPull holds every Golem job that pulls a first-party
// image to a best-effort token login before the pull, and to packages: read.
func TestJobsLogInBeforeTheyPull(t *testing.T) {
	cases := []loginWiring{
		{"build_golem.yml", "build", ensureGoImageStep},
		{"build_plugin.yaml", "build", ensureGoImageStep},
		{"integration_tests.yml", "integration", ensureGoImageStep},
		// The token login precedes the REGISTRY_PAT login, which replaces it.
		{"integration_tests.yml", "python_e2e", "Log in to ghcr.io"},
		{"integration_tests.yml", "pnpm_e2e", "Log in to ghcr.io"},
		{"integration_tests.yml", "blood_e2e", "Log in to ghcr.io"},
		{"integration_tests.yml", "python_e2e", "Ensure the hardened python image is present"},
		{"integration_tests.yml", "pnpm_e2e", "Ensure the hardened pnpm image is present"},
		{"integration_tests.yml", "blood_e2e", "Ensure the hardened blood image is present"},
	}
	for _, tc := range cases {
		t.Run(tc.file+"/"+tc.job+"/"+tc.before, func(t *testing.T) {
			job := readWorkflowJob(t, tc.file, tc.job)
			login := findJobStep(t, job, "the token login", stepNamed(ghcrLoginStep))
			before := findJobStep(t, job, "the later step", stepNamed(tc.before))
			if login.index >= before.index {
				t.Errorf("%q must run before %q", ghcrLoginStep, tc.before)
			}
			requireTokenLogin(t, login.step)
			if job.Permissions[packagesScope] != readLevel {
				t.Errorf("job permissions = %v, want %s: %s", job.Permissions, packagesScope, readLevel)
			}
		})
	}
}

func requireTokenLogin(t *testing.T, step jobStep) {
	t.Helper()
	if step.Env[ghcrTokenEnv] != runTokenExpr {
		t.Errorf("%s = %q, want %q", ghcrTokenEnv, step.Env[ghcrTokenEnv], runTokenExpr)
	}
	if strings.Contains(step.Run, "${{") {
		t.Errorf("run interpolates an expression; the token must come through env")
	}
	if !strings.Contains(step.Run, ghcrLoginScript) {
		t.Errorf("run = %q, want %s", step.Run, ghcrLoginScript)
	}
	if step.If != "" || step.continuesOnError() {
		t.Errorf("if %q, continue-on-error %v; the script itself never fails", step.If, step.ContinueOnError)
	}
}

// TestCallersGrantPackagesRead holds every job that calls a local workflow to
// granting what the called jobs ask for, packages: read among it: a called job
// cannot exceed its caller's grant, and the run fails at startup when it tries.
func TestCallersGrantPackagesRead(t *testing.T) {
	root := repoRootForGuards(t)
	for _, caller := range []string{ciWorkflow, contractSmokeWorkflow} {
		t.Run(caller, func(t *testing.T) {
			if assertLocalCallGrants(t, root, caller) == 0 {
				t.Errorf("%s calls no local workflow; this guard checked nothing", caller)
			}
		})
	}
}

// assertLocalCallGrants checks the grant of every job in caller that calls a
// workflow of this repository, and returns how many it found.
func assertLocalCallGrants(t *testing.T, root, caller string) int {
	t.Helper()
	wf := readContractWorkflowFile(t, root, caller)
	calls := 0
	for jobName, job := range wf.Jobs {
		called, ok := strings.CutPrefix(job.Uses, localWorkflowPrefix)
		if !ok {
			continue
		}
		calls++
		granted := job.Permissions
		if granted == nil {
			granted = wf.Permissions
		}
		callee := contractCallee{jobs: readContractWorkflowFile(t, root, called).Jobs}
		assertContractPermissions(t, caller+" job "+jobName, granted, callee, job.Uses)
	}
	return calls
}

func readContractWorkflowFile(t *testing.T, root, name string) contractWorkflow {
	t.Helper()
	return parseContractWorkflow(t, name, readRepoText(t, root, path.Join(contractWorkflowsDir, name)))
}

// TestConsumerHelmBuildAsksForNoPackages keeps golem-build-helm.yaml callable
// by a consumer's ejected ci.yaml, which grants its helm job no packages.
func TestConsumerHelmBuildAsksForNoPackages(t *testing.T) {
	job := readWorkflowJob(t, "golem-build-helm.yaml", "build")
	if level, ok := job.Permissions[packagesScope]; ok {
		t.Errorf("build job asks for %s: %s, which a consumer caller does not grant", packagesScope, level)
	}
}
