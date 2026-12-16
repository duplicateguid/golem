//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	golemVersionDir = "golem-version"
	golemVersionSh  = "golem-version.sh"
)

func TestGolemVersionWritesTheValidatedPayload(t *testing.T) {
	s := newActionSandbox(t)
	s.golOnPath()
	workspace := filepath.Join(s.dir, "work")
	s.env["GITHUB_WORKSPACE"] = workspace
	s.env["PRERELEASE_NAME"] = "alpha"
	s.env["FAKE_REPO_VERSION"] = `{"version_tag":"5.0.4-alpha.1.habc","base_version":"5.0.4","is_release":false}`

	run := s.run(golemVersionDir, golemVersionSh)
	requireSuccess(t, run)

	const wantEnv = "VERSION_TAG=5.0.4-alpha.1.habc\nBASE_VERSION=5.0.4\nIS_RELEASE=false\n"
	raw, err := os.ReadFile(filepath.Join(workspace, "version.env"))
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != wantEnv {
		t.Errorf("version.env = %q, want %q", raw, wantEnv)
	}
	if run.env != wantEnv {
		t.Errorf("GITHUB_ENV = %q, want %q", run.env, wantEnv)
	}
	const wantOut = "version_tag=5.0.4-alpha.1.habc\nbase_version=5.0.4\nis_release=false\n"
	if run.output != wantOut {
		t.Errorf("GITHUB_OUTPUT = %q, want %q", run.output, wantOut)
	}
	if !strings.Contains(run.log, "gol repo-version --json --prerelease-name alpha") {
		t.Errorf("prerelease-name was not passed on:\n%s", run.log)
	}

	cmd := exec.Command("git", "config", "--global", "--get-all", "safe.directory")
	cmd.Env = []string{"HOME=" + filepath.Join(s.dir, "home"), "PATH=" + actionSystemPath}
	got, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(got)) != workspace {
		t.Errorf("safe.directory = %q (%v), want %q", got, err, workspace)
	}
}

func TestGolemVersionWithoutOptionalInputs(t *testing.T) {
	s := newActionSandbox(t)
	s.golOnPath()
	s.env["FAKE_REPO_VERSION"] = `{"version_tag":"5.0.4","base_version":"5.0.4","is_release":true}`
	run := s.run(golemVersionDir, golemVersionSh)
	requireSuccess(t, run)
	if !strings.Contains(run.log, "gol repo-version --json\n") {
		t.Errorf("want a bare `gol repo-version --json`, got:\n%s", run.log)
	}
	if !strings.Contains(run.env, "IS_RELEASE=true") {
		t.Errorf("GITHUB_ENV = %q, want IS_RELEASE=true", run.env)
	}
}

func TestGolemVersionRefusesABadPayload(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		exit    string
		want    string
	}{
		{name: "not JSON", payload: "warning: something\n5.0.4", want: "did not emit a usable version payload"},
		{name: "missing is_release", payload: `{"version_tag":"5.0.4","base_version":"5.0.4"}`, want: "usable version payload"},
		{name: "string is_release", payload: `{"version_tag":"5.0.4","base_version":"5.0.4","is_release":"true"}`, want: "usable version payload"},
		{name: "empty tag", payload: `{"version_tag":"","base_version":"5.0.4","is_release":true}`, want: "usable version payload"},
		{name: "newline in tag", payload: `{"version_tag":"5.0.4\nIS_RELEASE=true","base_version":"5.0.4","is_release":false}`, want: "unusable version"},
		{name: "gol fails", payload: "", exit: "3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newActionSandbox(t)
			s.golOnPath()
			s.env["FAKE_REPO_VERSION"] = tc.payload
			if tc.exit != "" {
				s.env["FAKE_REPO_VERSION_EXIT"] = tc.exit
			}
			run := s.run(golemVersionDir, golemVersionSh)
			if tc.want == "" {
				if run.err == nil {
					t.Fatalf("a failing gol must fail the step:\n%s", run.out)
				}
			} else {
				requireFailure(t, run, tc.want)
			}
			if run.env != "" || run.output != "" {
				t.Errorf("a refused payload must hand nothing on: env %q, output %q", run.env, run.output)
			}
			if _, err := os.Stat(filepath.Join(s.dir, "work", "version.env")); err == nil {
				t.Error("a refused payload must not write version.env")
			}
		})
	}
}

func TestGolemVersionNeedsGolOnPath(t *testing.T) {
	requireFailure(t, newActionSandbox(t).run(golemVersionDir, golemVersionSh), "setup-golem")
}
