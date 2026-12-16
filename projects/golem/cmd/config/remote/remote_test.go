package remote

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"charm.land/huh/v2"
	iconfig "github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/spf13/cobra"
)

// ---------------------------------------------------------------------------
// Test helpers
// ---------------------------------------------------------------------------

// stubGuard saves and restores a package-level variable. The returned func
// must be deferred (or registered via t.Cleanup) to restore the original.
func stubGuard[T any](target *T, replacement T) func() {
	orig := *target
	*target = replacement
	return func() { *target = orig }
}

// execCmd creates a fresh NewRemoteCmd(), wires output buffers, and executes.
func execCmd(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := NewRemoteCmd()
	outBuf := &bytes.Buffer{}
	errBuf := &bytes.Buffer{}
	cmd.SetOut(outBuf)
	cmd.SetErr(errBuf)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return outBuf.String(), errBuf.String(), err
}

// stubAllFnVars saves every seam variable in remote.go and add.go, sets
// sensible no-op defaults, and registers cleanup via t.Cleanup.
func stubAllFnVars(t *testing.T) {
	t.Helper()

	// remote.go seams
	t.Cleanup(stubGuard(&helmRemoteNamesFn, func() []string { return nil }))
	t.Cleanup(stubGuard(&dockerRemoteNamesFn, func() []string { return nil }))
	t.Cleanup(stubGuard(&getHelmRemoteFn, func(string) (*iconfig.HelmRemoteConfig, error) {
		return nil, fmt.Errorf("not stubbed")
	}))
	t.Cleanup(stubGuard(&getDockerRemoteFn, func(string) (*iconfig.DockerRemoteConfig, error) {
		return nil, fmt.Errorf("not stubbed")
	}))
	t.Cleanup(stubGuard(&addHelmRemoteFn, func(string, iconfig.HelmRemoteConfig) error {
		return nil
	}))
	t.Cleanup(stubGuard(&addDockerRemoteFn, func(string, iconfig.DockerRemoteConfig) error {
		return nil
	}))
	t.Cleanup(stubGuard(&removeHelmRemoteFn, func(string) error { return nil }))
	t.Cleanup(stubGuard(&removeDockerRemoteFn, func(string) error { return nil }))
	t.Cleanup(stubGuard(&execCommandFn, func(name string, args ...string) *exec.Cmd {
		return exec.Command("echo", "mock")
	}))

	// add.go seams
	t.Cleanup(stubGuard(&askRemoteTypeFn, func(*addResult) error { return nil }))
	t.Cleanup(stubGuard(&askRemoteNameFn, func(*addResult) error { return nil }))
	t.Cleanup(stubGuard(&askRemoteURLFn, func(*addResult) error { return nil }))
	t.Cleanup(stubGuard(&askOverwriteConfirmFn, func(*addResult) error { return nil }))
}

// ---------------------------------------------------------------------------
// TestRemoteCmd_HasAllSubcommands
// ---------------------------------------------------------------------------

func TestRemoteCmd_HasAllSubcommands(t *testing.T) {
	cmd := NewRemoteCmd()
	want := map[string]bool{"add": false, "list": false, "show": false, "remove": false}

	for _, sub := range cmd.Commands() {
		if _, ok := want[sub.Name()]; ok {
			want[sub.Name()] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("expected subcommand %q not found", name)
		}
	}
}

// ---------------------------------------------------------------------------
// TestListRemotes
// ---------------------------------------------------------------------------

func TestListRemotes(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantOut    []string // substrings that must appear in stdout
		wantNotOut []string // substrings that must NOT appear in stdout
		wantErr    bool
	}{
		{
			name: "no_filter_shows_both",
			args: []string{"list"},
			wantOut: []string{
				"TYPE", "NAME", "URL",
				"helm", "artifactory", "https://example.com/helm",
				"docker", "artifactory", "https://example.com/docker",
				"docker", "prerelease", "https://example.com/prerelease",
			},
		},
		{
			name: "filter_helm",
			args: []string{"list", "helm"},
			wantOut: []string{
				"helm", "artifactory", "https://example.com/helm",
			},
			wantNotOut: []string{"docker"},
		},
		{
			name: "filter_docker",
			args: []string{"list", "docker"},
			wantOut: []string{
				"docker", "artifactory", "https://example.com/docker",
			},
			wantNotOut: []string{"helm  artifactory"},
		},
		{
			name:    "invalid_type",
			args:    []string{"list", "invalid"},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubAllFnVars(t)

			helmRemoteNamesFn = func() []string { return []string{"artifactory"} }
			getHelmRemoteFn = func(name string) (*iconfig.HelmRemoteConfig, error) {
				return &iconfig.HelmRemoteConfig{URL: "https://example.com/helm"}, nil
			}
			dockerRemoteNamesFn = func() []string { return []string{"artifactory", "prerelease"} }
			getDockerRemoteFn = func(name string) (*iconfig.DockerRemoteConfig, error) {
				urls := map[string]string{
					"artifactory": "https://example.com/docker",
					"prerelease":  "https://example.com/prerelease",
				}
				return &iconfig.DockerRemoteConfig{URL: urls[name]}, nil
			}

			stdout, _, err := execCmd(t, tc.args...)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			for _, s := range tc.wantOut {
				if !strings.Contains(stdout, s) {
					t.Errorf("stdout missing %q\ngot:\n%s", s, stdout)
				}
			}
			for _, s := range tc.wantNotOut {
				if strings.Contains(stdout, s) {
					t.Errorf("stdout should not contain %q\ngot:\n%s", s, stdout)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// TestShowRemote
// ---------------------------------------------------------------------------

func TestShowRemote(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantOut []string
		wantErr bool
		errMsg  string
	}{
		{
			name: "helm_detail",
			args: []string{"show", "helm", "artifactory"},
			wantOut: []string{
				"Remote: artifactory",
				"Type:  helm",
				"URL:   https://example.com/helm",
			},
		},
		{
			name: "docker_detail",
			args: []string{"show", "docker", "artifactory"},
			wantOut: []string{
				"Remote: artifactory",
				"Type:  docker",
				"URL:   https://example.com/docker",
			},
		},
		{
			name:    "invalid_type",
			args:    []string{"show", "invalid", "foo"},
			wantErr: true,
			errMsg:  "invalid type",
		},
		{
			name:    "helm_nonexistent",
			args:    []string{"show", "helm", "nonexistent"},
			wantErr: true,
			errMsg:  "not found",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubAllFnVars(t)

			getHelmRemoteFn = func(name string) (*iconfig.HelmRemoteConfig, error) {
				if name == "artifactory" {
					return &iconfig.HelmRemoteConfig{URL: "https://example.com/helm"}, nil
				}
				return nil, fmt.Errorf("helm remote %q not found", name)
			}
			getDockerRemoteFn = func(name string) (*iconfig.DockerRemoteConfig, error) {
				if name == "artifactory" {
					return &iconfig.DockerRemoteConfig{URL: "https://example.com/docker"}, nil
				}
				return nil, fmt.Errorf("docker remote %q not found", name)
			}

			stdout, _, err := execCmd(t, tc.args...)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if tc.errMsg != "" && !strings.Contains(err.Error(), tc.errMsg) {
					t.Errorf("error %q should contain %q", err.Error(), tc.errMsg)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			for _, s := range tc.wantOut {
				if !strings.Contains(stdout, s) {
					t.Errorf("stdout missing %q\ngot:\n%s", s, stdout)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// TestRemoveRemote
// ---------------------------------------------------------------------------

func TestRemoveRemote(t *testing.T) {
	tests := []struct {
		name          string
		args          []string
		removeFail    bool
		wantErr       bool
		errMsg        string
		wantHelmExec  bool // expect helm repo remove to be called
		wantOutSubstr string
	}{
		{
			name:          "helm_success",
			args:          []string{"remove", "helm", "myrepo"},
			wantHelmExec:  true,
			wantOutSubstr: "helm remote \"myrepo\" removed",
		},
		{
			name:          "docker_success",
			args:          []string{"remove", "docker", "myregistry"},
			wantHelmExec:  false,
			wantOutSubstr: "docker remote \"myregistry\" removed",
		},
		{
			name:    "invalid_type",
			args:    []string{"remove", "invalid", "foo"},
			wantErr: true,
			errMsg:  "invalid type",
		},
		{
			name:       "helm_nonexistent",
			args:       []string{"remove", "helm", "nonexistent"},
			removeFail: true,
			wantErr:    true,
			errMsg:     "not found",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubAllFnVars(t)

			var mu sync.Mutex
			var execCalls [][]string

			removeHelmRemoteFn = func(name string) error {
				if tc.removeFail {
					return fmt.Errorf("helm remote %q not found", name)
				}
				return nil
			}
			removeDockerRemoteFn = func(name string) error {
				if tc.removeFail {
					return fmt.Errorf("docker remote %q not found", name)
				}
				return nil
			}
			execCommandFn = func(name string, args ...string) *exec.Cmd {
				mu.Lock()
				execCalls = append(execCalls, append([]string{name}, args...))
				mu.Unlock()
				return exec.Command("echo", "mock")
			}

			stdout, _, err := execCmd(t, tc.args...)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if tc.errMsg != "" && !strings.Contains(err.Error(), tc.errMsg) {
					t.Errorf("error %q should contain %q", err.Error(), tc.errMsg)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantOutSubstr != "" && !strings.Contains(stdout, tc.wantOutSubstr) {
				t.Errorf("stdout missing %q\ngot:\n%s", tc.wantOutSubstr, stdout)
			}

			mu.Lock()
			defer mu.Unlock()
			if tc.wantHelmExec {
				found := false
				for _, call := range execCalls {
					if len(call) >= 4 && call[0] == "helm" && call[1] == "repo" && call[2] == "remove" {
						found = true
						break
					}
				}
				if !found {
					t.Error("expected helm repo remove call, but none recorded")
				}
			} else {
				for _, call := range execCalls {
					if len(call) >= 4 && call[0] == "helm" && call[1] == "repo" && call[2] == "remove" {
						t.Error("unexpected helm repo remove call")
					}
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// TestShowRemote_ShellCompletion
// ---------------------------------------------------------------------------

func TestShowRemote_ShellCompletion(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantComp []string
	}{
		{
			name:     "zero_args_returns_types",
			args:     []string{},
			wantComp: []string{"helm", "docker"},
		},
		{
			name:     "one_arg_helm_returns_names",
			args:     []string{"helm"},
			wantComp: []string{"artifactory", "stable"},
		},
		{
			name:     "one_arg_docker_returns_names",
			args:     []string{"docker"},
			wantComp: []string{"registry1", "registry2"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubAllFnVars(t)

			helmRemoteNamesFn = func() []string { return []string{"artifactory", "stable"} }
			dockerRemoteNamesFn = func() []string { return []string{"registry1", "registry2"} }

			completions, dir := completeRemoteArgs(tc.args)
			if dir != cobra.ShellCompDirectiveNoFileComp {
				t.Errorf("expected ShellCompDirectiveNoFileComp, got %v", dir)
			}
			if len(completions) != len(tc.wantComp) {
				t.Fatalf("got %d completions, want %d: %v", len(completions), len(tc.wantComp), completions)
			}
			for i, want := range tc.wantComp {
				if completions[i] != want {
					t.Errorf("completion[%d] = %q, want %q", i, completions[i], want)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// TestAddWizard_HelmSuccess
// ---------------------------------------------------------------------------

func TestAddWizard_HelmSuccess(t *testing.T) {
	stubAllFnVars(t)

	askRemoteTypeFn = func(r *addResult) error { r.remoteType = "helm"; return nil }
	askRemoteNameFn = func(r *addResult) error { r.name = "test-repo"; return nil }
	askRemoteURLFn = func(r *addResult) error { r.url = "https://test.example.com"; return nil }

	helmRemoteNamesFn = func() []string { return nil } // no existing
	addHelmRemoteFn = func(name string, cfg iconfig.HelmRemoteConfig) error {
		if name != "test-repo" {
			t.Errorf("addHelmRemoteFn name = %q, want %q", name, "test-repo")
		}
		if cfg.URL != "https://test.example.com" {
			t.Errorf("addHelmRemoteFn URL = %q, want %q", cfg.URL, "https://test.example.com")
		}
		return nil
	}

	var execCalls [][]string
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		execCalls = append(execCalls, append([]string{name}, args...))
		return exec.Command("echo", "mock")
	}

	stdout, _, err := execCmd(t, "add")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(stdout, "✓") {
		t.Errorf("stdout missing success marker\ngot:\n%s", stdout)
	}
	if !strings.Contains(stdout, "helm remote") {
		t.Errorf("stdout missing 'helm remote'\ngot:\n%s", stdout)
	}

	// Verify helm repo add was called with --force-update.
	found := false
	for _, call := range execCalls {
		if len(call) >= 5 && call[0] == "helm" && call[1] == "repo" && call[2] == "add" && call[3] == "--force-update" {
			found = true
			if call[4] != "test-repo" {
				t.Errorf("helm repo add name = %q, want %q", call[4], "test-repo")
			}
		}
	}
	if !found {
		t.Error("expected helm repo add call, but none recorded")
	}
}

// ---------------------------------------------------------------------------
// TestAddWizard_DockerSuccess
// ---------------------------------------------------------------------------

func TestAddWizard_DockerSuccess(t *testing.T) {
	stubAllFnVars(t)

	askRemoteTypeFn = func(r *addResult) error { r.remoteType = "docker"; return nil }
	askRemoteNameFn = func(r *addResult) error { r.name = "my-registry"; return nil }
	askRemoteURLFn = func(r *addResult) error { r.url = "https://docker.example.com"; return nil }

	dockerRemoteNamesFn = func() []string { return nil } // no existing
	addDockerRemoteFn = func(name string, cfg iconfig.DockerRemoteConfig) error {
		if name != "my-registry" {
			t.Errorf("addDockerRemoteFn name = %q, want %q", name, "my-registry")
		}
		if cfg.URL != "https://docker.example.com" {
			t.Errorf("addDockerRemoteFn URL = %q, want %q", cfg.URL, "https://docker.example.com")
		}
		return nil
	}

	var execCalls [][]string
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		execCalls = append(execCalls, append([]string{name}, args...))
		return exec.Command("echo", "mock")
	}

	stdout, _, err := execCmd(t, "add")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(stdout, "✓") {
		t.Errorf("stdout missing success marker\ngot:\n%s", stdout)
	}
	if !strings.Contains(stdout, "docker remote") {
		t.Errorf("stdout missing 'docker remote'\ngot:\n%s", stdout)
	}

	// No helm repo add call expected for docker type.
	for _, call := range execCalls {
		if len(call) >= 3 && call[0] == "helm" && call[1] == "repo" && call[2] == "add" {
			t.Error("unexpected helm repo add call for docker remote")
		}
	}
}

// ---------------------------------------------------------------------------
// TestAddWizard_OverwriteDeclined
// ---------------------------------------------------------------------------

func TestAddWizard_OverwriteDeclined(t *testing.T) {
	stubAllFnVars(t)

	askRemoteTypeFn = func(r *addResult) error { r.remoteType = "helm"; return nil }
	askRemoteNameFn = func(r *addResult) error { r.name = "existing-repo"; return nil }
	askRemoteURLFn = func(r *addResult) error { r.url = "https://test.example.com"; return nil }
	askOverwriteConfirmFn = func(r *addResult) error { r.overwrite = false; return nil }

	helmRemoteNamesFn = func() []string { return []string{"existing-repo"} }

	stdout, _, err := execCmd(t, "add")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(stdout, "Aborted") {
		t.Errorf("stdout missing 'Aborted'\ngot:\n%s", stdout)
	}
}

// ---------------------------------------------------------------------------
// TestAddWizard_PersistError
// ---------------------------------------------------------------------------

func TestAddWizard_PersistError(t *testing.T) {
	stubAllFnVars(t)

	askRemoteTypeFn = func(r *addResult) error { r.remoteType = "helm"; return nil }
	askRemoteNameFn = func(r *addResult) error { r.name = "fail-repo"; return nil }
	askRemoteURLFn = func(r *addResult) error { r.url = "https://test.example.com"; return nil }

	helmRemoteNamesFn = func() []string { return nil }
	addHelmRemoteFn = func(string, iconfig.HelmRemoteConfig) error {
		return fmt.Errorf("disk full")
	}

	_, _, err := execCmd(t, "add")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "disk full") {
		t.Errorf("error %q should contain %q", err.Error(), "disk full")
	}
}

// ---------------------------------------------------------------------------
// TestAddWizard_HelmRepoAddFails
// ---------------------------------------------------------------------------

func TestAddWizard_HelmRepoAddFails(t *testing.T) {
	stubAllFnVars(t)

	askRemoteTypeFn = func(r *addResult) error { r.remoteType = "helm"; return nil }
	askRemoteNameFn = func(r *addResult) error { r.name = "bad-repo"; return nil }
	askRemoteURLFn = func(r *addResult) error { r.url = "https://bad.example.com"; return nil }

	helmRemoteNamesFn = func() []string { return nil }
	addHelmRemoteFn = func(string, iconfig.HelmRemoteConfig) error { return nil }

	// Stub exec to return a command that will fail.
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		return exec.Command("false")
	}

	stdout, stderr, err := execCmd(t, "add")
	if err != nil {
		t.Fatalf("add should succeed even when helm repo add fails, got: %v", err)
	}
	if !strings.Contains(stdout, "✓") {
		t.Errorf("stdout should contain success marker, got:\n%s", stdout)
	}
	if !strings.Contains(stderr, "helm repo add failed") {
		t.Errorf("stderr should contain helm repo add failure warning, got:\n%s", stderr)
	}
}

// ---------------------------------------------------------------------------
// TestAddWizard_WizardStepErrors
// ---------------------------------------------------------------------------

func TestAddWizard_WizardStepErrors(t *testing.T) {
	tests := []struct {
		name       string
		typeErr    error
		nameErr    error
		urlErr     error
		confirmErr error
		wantErr    string
	}{
		{
			name:    "type step error aborts wizard",
			typeErr: fmt.Errorf("user cancelled type selection"),
			wantErr: "user cancelled type selection",
		},
		{
			name:    "name step error aborts wizard",
			nameErr: fmt.Errorf("user cancelled name input"),
			wantErr: "user cancelled name input",
		},
		{
			name:    "url step error aborts wizard",
			urlErr:  fmt.Errorf("user cancelled url input"),
			wantErr: "user cancelled url input",
		},
		{
			name:       "overwrite confirm error aborts wizard",
			confirmErr: fmt.Errorf("user cancelled confirm"),
			wantErr:    "user cancelled confirm",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stubAllFnVars(t)

			askRemoteTypeFn = func(r *addResult) error {
				if tc.typeErr != nil {
					return tc.typeErr
				}
				r.remoteType = "helm"
				return nil
			}
			askRemoteNameFn = func(r *addResult) error {
				if tc.nameErr != nil {
					return tc.nameErr
				}
				r.name = "existing-repo"
				return nil
			}
			askRemoteURLFn = func(r *addResult) error {
				if tc.urlErr != nil {
					return tc.urlErr
				}
				r.url = "https://test.example.com"
				return nil
			}
			askOverwriteConfirmFn = func(r *addResult) error {
				if tc.confirmErr != nil {
					return tc.confirmErr
				}
				r.overwrite = true
				return nil
			}

			// Only wire up the existing-repo lookup for the confirm error case.
			if tc.confirmErr != nil {
				helmRemoteNamesFn = func() []string { return []string{"existing-repo"} }
			}

			_, _, err := execCmd(t, "add")
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q should contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// TestAddWizard_OverwriteAccepted
// ---------------------------------------------------------------------------

func TestAddWizard_OverwriteAccepted(t *testing.T) {
	stubAllFnVars(t)

	askRemoteTypeFn = func(r *addResult) error { r.remoteType = "docker"; return nil }
	askRemoteNameFn = func(r *addResult) error { r.name = "existing-reg"; return nil }
	askRemoteURLFn = func(r *addResult) error { r.url = "docker.example.com"; return nil }
	askOverwriteConfirmFn = func(r *addResult) error { r.overwrite = true; return nil }

	dockerRemoteNamesFn = func() []string { return []string{"existing-reg"} }

	var persisted bool
	addDockerRemoteFn = func(name string, cfg iconfig.DockerRemoteConfig) error {
		persisted = true
		if name != "existing-reg" {
			t.Errorf("name = %q, want %q", name, "existing-reg")
		}
		if cfg.URL != "docker.example.com" {
			t.Errorf("URL = %q, want %q", cfg.URL, "docker.example.com")
		}
		return nil
	}

	stdout, _, err := execCmd(t, "add")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !persisted {
		t.Error("expected docker remote to be persisted after overwrite accept")
	}
	if !strings.Contains(stdout, "docker remote") {
		t.Errorf("stdout missing 'docker remote'\ngot:\n%s", stdout)
	}
}

// ---------------------------------------------------------------------------
// TestRemoteExists_Docker
// ---------------------------------------------------------------------------

func TestRemoteExists_Docker(t *testing.T) {
	stubAllFnVars(t)

	dockerRemoteNamesFn = func() []string { return []string{"my-registry", "other"} }

	if !remoteExists("docker", "my-registry") {
		t.Error("expected remoteExists to return true for existing docker remote")
	}
	if remoteExists("docker", "nonexistent") {
		t.Error("expected remoteExists to return false for nonexistent docker remote")
	}
	if remoteExists("unknown-type", "anything") {
		t.Error("expected remoteExists to return false for unknown type")
	}
}

// ---------------------------------------------------------------------------
// TestPersistRemote_UnknownType
// ---------------------------------------------------------------------------

func TestPersistRemote_UnknownType(t *testing.T) {
	r := &addResult{remoteType: "ftp", name: "bad", url: "ftp://example.com"}
	err := persistRemote(r)
	if err == nil {
		t.Fatal("expected error for unknown remote type, got nil")
	}
	if !strings.Contains(err.Error(), "unknown remote type") {
		t.Errorf("error %q should contain 'unknown remote type'", err.Error())
	}
}

// ---------------------------------------------------------------------------
// TestAddWizard_DockerPersistError
// ---------------------------------------------------------------------------

func TestAddWizard_DockerPersistError(t *testing.T) {
	stubAllFnVars(t)

	askRemoteTypeFn = func(r *addResult) error { r.remoteType = "docker"; return nil }
	askRemoteNameFn = func(r *addResult) error { r.name = "fail-reg"; return nil }
	askRemoteURLFn = func(r *addResult) error { r.url = "docker.example.com"; return nil }

	dockerRemoteNamesFn = func() []string { return nil }
	addDockerRemoteFn = func(string, iconfig.DockerRemoteConfig) error {
		return fmt.Errorf("permission denied")
	}

	_, _, err := execCmd(t, "add")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("error %q should contain 'permission denied'", err.Error())
	}
}

// ---------------------------------------------------------------------------
// TestValidateRemoteURL
// ---------------------------------------------------------------------------

func TestValidateRemoteURL(t *testing.T) {
	tests := []struct {
		name       string
		remoteType string
		url        string
		wantErr    bool
		errSubstr  string
	}{
		{
			name:       "docker with https scheme rejected",
			remoteType: "docker",
			url:        "https://registry.example.com",
			wantErr:    true,
			errSubstr:  "should not include a scheme",
		},
		{
			name:       "docker with http scheme rejected",
			remoteType: "docker",
			url:        "http://registry.example.com",
			wantErr:    true,
			errSubstr:  "should not include a scheme",
		},
		{
			name:       "docker with bare host accepted",
			remoteType: "docker",
			url:        "registry.example.com",
		},
		{
			name:       "helm with https accepted",
			remoteType: "helm",
			url:        "https://charts.example.com",
		},
		{
			name:       "empty url rejected for helm",
			remoteType: "helm",
			url:        "",
			wantErr:    true,
			errSubstr:  "URL cannot be empty",
		},
		{
			name:       "empty url rejected for docker",
			remoteType: "docker",
			url:        "",
			wantErr:    true,
			errSubstr:  "URL cannot be empty",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateRemoteURL(tc.remoteType, tc.url)

			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.errSubstr)
				}
				if !strings.Contains(err.Error(), tc.errSubstr) {
					t.Errorf("error %q should contain %q", err.Error(), tc.errSubstr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// TestListRemotes_HelmError
// ---------------------------------------------------------------------------

func TestListRemotes_HelmError(t *testing.T) {
	stubAllFnVars(t)

	helmRemoteNamesFn = func() []string { return []string{"broken"} }
	getHelmRemoteFn = func(string) (*iconfig.HelmRemoteConfig, error) {
		return nil, fmt.Errorf("config corrupted")
	}

	_, _, err := execCmd(t, "list")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "config corrupted") {
		t.Errorf("error %q should contain %q", err.Error(), "config corrupted")
	}
}

// ---------------------------------------------------------------------------
// TestListRemotes_DockerError
// ---------------------------------------------------------------------------

func TestListRemotes_DockerError(t *testing.T) {
	stubAllFnVars(t)

	helmRemoteNamesFn = func() []string { return nil }
	dockerRemoteNamesFn = func() []string { return []string{"broken"} }
	getDockerRemoteFn = func(string) (*iconfig.DockerRemoteConfig, error) {
		return nil, fmt.Errorf("docker config corrupted")
	}

	_, _, err := execCmd(t, "list")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "docker config corrupted") {
		t.Errorf("error %q should contain %q", err.Error(), "docker config corrupted")
	}
}

// ---------------------------------------------------------------------------
// TestRunHelmRepoRemove_Success
// ---------------------------------------------------------------------------

func TestRunHelmRepoRemove_Success(t *testing.T) {
	stubAllFnVars(t)

	removeHelmRemoteFn = func(string) error { return nil }
	execCommandFn = func(name string, args ...string) *exec.Cmd {
		return exec.Command("echo", "mock") // exits 0
	}

	stdout, stderr, err := execCmd(t, "remove", "helm", "myrepo")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(stdout, "helm remote \"myrepo\" removed") {
		t.Errorf("stdout missing expected message, got:\n%s", stdout)
	}
	if strings.Contains(stderr, "helm repo remove failed") {
		t.Errorf("stderr should not contain failure warning, got:\n%s", stderr)
	}
}

// ---------------------------------------------------------------------------
// TestCompleteRemoteArgs_TwoOrMoreArgs
// ---------------------------------------------------------------------------

func TestCompleteRemoteArgs_TwoOrMoreArgs(t *testing.T) {
	stubAllFnVars(t)

	completions, dir := completeRemoteArgs([]string{"helm", "artifactory"})
	if dir != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("expected ShellCompDirectiveNoFileComp, got %v", dir)
	}
	if len(completions) != 0 {
		t.Errorf("expected 0 completions for 2+ args, got %d: %v", len(completions), completions)
	}
}

// ---------------------------------------------------------------------------
// TestNamesForType_UnknownType
// ---------------------------------------------------------------------------

func TestNamesForType_UnknownType(t *testing.T) {
	stubAllFnVars(t)

	names := namesForType("unknown")
	if names != nil {
		t.Errorf("expected nil for unknown type, got %v", names)
	}
}

// ---------------------------------------------------------------------------
// TestRunForm_WithInput
// ---------------------------------------------------------------------------

func TestRunForm_WithInput(t *testing.T) {
	// Test that runForm applies the huhFormInput override when set.
	orig := huhFormInput
	t.Cleanup(func() { huhFormInput = orig })

	huhFormInput = strings.NewReader("test-value\n")

	var value string
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title("Test").
				Value(&value),
		),
	)

	err := runForm(form)
	if err != nil {
		t.Fatalf("runForm error: %v", err)
	}
	if value != "test-value" {
		t.Errorf("value = %q, want %q", value, "test-value")
	}
}

// ---------------------------------------------------------------------------
// TestAskRemoteType_ViaHuhInput
// ---------------------------------------------------------------------------

func TestAskRemoteType_ViaHuhInput(t *testing.T) {
	orig := huhFormInput
	t.Cleanup(func() { huhFormInput = orig })

	// In accessible mode, select expects the option number (1-based).
	huhFormInput = strings.NewReader("2\n")

	r := &addResult{}
	err := askRemoteType(r)
	if err != nil {
		t.Fatalf("askRemoteType error: %v", err)
	}
	if r.remoteType != "docker" {
		t.Errorf("remoteType = %q, want %q", r.remoteType, "docker")
	}
}

// ---------------------------------------------------------------------------
// TestAskRemoteName_ViaHuhInput
// ---------------------------------------------------------------------------

func TestAskRemoteName_ViaHuhInput(t *testing.T) {
	orig := huhFormInput
	t.Cleanup(func() { huhFormInput = orig })

	huhFormInput = strings.NewReader("my-repo\n")

	r := &addResult{}
	err := askRemoteName(r)
	if err != nil {
		t.Fatalf("askRemoteName error: %v", err)
	}
	if r.name != "my-repo" {
		t.Errorf("name = %q, want %q", r.name, "my-repo")
	}
}

// ---------------------------------------------------------------------------
// TestAskRemoteURL_ViaHuhInput
// ---------------------------------------------------------------------------

func TestAskRemoteURL_ViaHuhInput(t *testing.T) {
	tests := []struct {
		name       string
		remoteType string
		input      string
		wantURL    string
	}{
		{
			name:       "helm URL",
			remoteType: "helm",
			input:      "https://charts.example.com\n",
			wantURL:    "https://charts.example.com",
		},
		{
			name:       "docker host",
			remoteType: "docker",
			input:      "registry.example.com\n",
			wantURL:    "registry.example.com",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			orig := huhFormInput
			t.Cleanup(func() { huhFormInput = orig })

			huhFormInput = strings.NewReader(tc.input)

			r := &addResult{remoteType: tc.remoteType}
			err := askRemoteURL(r)
			if err != nil {
				t.Fatalf("askRemoteURL error: %v", err)
			}
			if r.url != tc.wantURL {
				t.Errorf("url = %q, want %q", r.url, tc.wantURL)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// TestAskOverwriteConfirm_ViaHuhInput
// ---------------------------------------------------------------------------

func TestAskOverwriteConfirm_ViaHuhInput(t *testing.T) {
	tests := []struct {
		name          string
		input         string
		wantOverwrite bool
	}{
		{name: "confirm yes", input: "y\n", wantOverwrite: true},
		{name: "confirm no", input: "n\n", wantOverwrite: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			orig := huhFormInput
			t.Cleanup(func() { huhFormInput = orig })

			huhFormInput = strings.NewReader(tc.input)

			r := &addResult{name: "existing"}
			err := askOverwriteConfirm(r)
			if err != nil {
				t.Fatalf("askOverwriteConfirm error: %v", err)
			}
			if r.overwrite != tc.wantOverwrite {
				t.Errorf("overwrite = %v, want %v", r.overwrite, tc.wantOverwrite)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// TestShowRemote_DockerNotFound
// ---------------------------------------------------------------------------

func TestShowRemote_DockerNotFound(t *testing.T) {
	stubAllFnVars(t)

	getDockerRemoteFn = func(string) (*iconfig.DockerRemoteConfig, error) {
		return nil, fmt.Errorf("docker remote %q not found", "nonexistent")
	}

	_, _, err := execCmd(t, "show", "docker", "nonexistent")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("error %q should contain %q", err.Error(), "not found")
	}
}

// ---------------------------------------------------------------------------
// TestRemoveRemote_DockerFail
// ---------------------------------------------------------------------------

func TestRemoveRemote_DockerFail(t *testing.T) {
	stubAllFnVars(t)

	removeDockerRemoteFn = func(string) error {
		return fmt.Errorf("docker remote %q not found", "nonexistent")
	}

	_, _, err := execCmd(t, "remove", "docker", "nonexistent")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("error %q should contain %q", err.Error(), "not found")
	}
}
