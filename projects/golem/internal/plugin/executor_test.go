package plugin

import (
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func stubExecCommand(t *testing.T, fn func(string, []string, []string) error) {
	t.Helper()
	orig := execCommandFn
	execCommandFn = fn
	t.Cleanup(func() { execCommandFn = orig })
}

func newTestPlugin() *DiscoveredPlugin {
	return &DiscoveredPlugin{
		Manifest:   &PluginManifest{Name: "test-plugin"},
		Dir:        "/test/dir",
		BinaryPath: "/test/dir/bin/test-plugin",
	}
}

func newTestEnv() ExecutionEnv {
	return ExecutionEnv{
		GolemVersion:  "1.2.3",
		ConfigDir:     "/home/user/.golem",
		ActiveCluster: "prod-us-east",
		Verbose:       true,
	}
}

func TestExecute(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		stubFn    func(string, []string, []string) error
		wantErr   bool
		wantExit  bool
		wantCode  int
		checkArgs bool
		checkEnv  bool
	}{
		{
			name: "success",
			args: []string{"--flag", "value"},
			stubFn: func(_ string, _ []string, _ []string) error {
				return nil
			},
			wantErr: false,
		},
		{
			name: "other_error",
			args: []string{},
			stubFn: func(_ string, _ []string, _ []string) error {
				return errors.New("connection refused")
			},
			wantErr: true,
		},
		{
			name:      "args_forwarded",
			args:      []string{"deploy", "--env", "staging", "--dry-run"},
			checkArgs: true,
			stubFn: func(_ string, _ []string, _ []string) error {
				return nil
			},
		},
		{
			name:     "env_vars_injected",
			args:     []string{},
			checkEnv: true,
			stubFn: func(_ string, _ []string, _ []string) error {
				return nil
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var capturedBinary string
			var capturedArgs []string
			var capturedEnv []string

			stubExecCommand(t, func(bin string, args, env []string) error {
				capturedBinary = bin
				capturedArgs = args
				capturedEnv = env
				return tc.stubFn(bin, args, env)
			})

			p := newTestPlugin()
			env := newTestEnv()
			err := Execute(p, tc.args, env)

			if tc.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tc.wantErr && !tc.wantExit && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if tc.checkArgs {
				if capturedBinary != p.BinaryPath {
					t.Errorf("binary = %q, want %q", capturedBinary, p.BinaryPath)
				}
				if len(capturedArgs) != len(tc.args) {
					t.Fatalf("args length = %d, want %d", len(capturedArgs), len(tc.args))
				}
				for i, arg := range tc.args {
					if capturedArgs[i] != arg {
						t.Errorf("args[%d] = %q, want %q", i, capturedArgs[i], arg)
					}
				}
			}

			if tc.checkEnv {
				assertEnvContains(t, capturedEnv, "GOLEM_VERSION=1.2.3")
				assertEnvContains(t, capturedEnv, "GOLEM_CONFIG_DIR=/home/user/.golem")
				assertEnvContains(t, capturedEnv, "GOLEM_ACTIVE_CLUSTER=prod-us-east")
				assertEnvContains(t, capturedEnv, "GOLEM_VERBOSE=true")
				assertEnvContains(t, capturedEnv, "GOLEM_PLUGIN_NAME=test-plugin")
				assertEnvContains(t, capturedEnv, "GOLEM_PLUGIN_DIR=/test/dir")
			}
		})
	}
}

func TestExecute_ExitError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test requires sh, skipping on Windows")
	}
	// Create a real exec.ExitError by running a command that exits non-zero.
	realErr := exec.Command("sh", "-c", "exit 42").Run()
	if realErr == nil {
		t.Fatal("expected sh -c 'exit 42' to return an error")
		return
	}

	stubExecCommand(t, func(_ string, _ []string, _ []string) error {
		return realErr
	})

	p := newTestPlugin()
	env := newTestEnv()
	err := Execute(p, nil, env)
	if err == nil {
		t.Fatal("expected PluginExitError, got nil")
		return
	}

	var pluginErr *PluginExitError
	if !errors.As(err, &pluginErr) {
		t.Fatalf("expected *PluginExitError, got %T: %v", err, err)
		return
	}
	if pluginErr.ExitCode != 42 {
		t.Errorf("exit code = %d, want 42", pluginErr.ExitCode)
	}
	if pluginErr.PluginName != "test-plugin" {
		t.Errorf("plugin name = %q, want %q", pluginErr.PluginName, "test-plugin")
	}
}

func TestBuildEnvVars(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		verbose bool
		wantVal string
	}{
		{name: "verbose_true", verbose: true, wantVal: "true"},
		{name: "verbose_false", verbose: false, wantVal: "false"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			p := newTestPlugin()
			env := ExecutionEnv{
				GolemVersion:  "2.0.0",
				ConfigDir:     "/cfg",
				ActiveCluster: "dev",
				Verbose:       tc.verbose,
			}

			vars := buildEnvVars(p, env)

			expected := map[string]string{
				"GOLEM_VERSION":        "2.0.0",
				"GOLEM_CONFIG_DIR":     "/cfg",
				"GOLEM_ACTIVE_CLUSTER": "dev",
				"GOLEM_VERBOSE":        tc.wantVal,
				"GOLEM_PLUGIN_NAME":    "test-plugin",
				"GOLEM_PLUGIN_DIR":     "/test/dir",
			}

			// GOLEM_BIN is appended when the running binary can be located,
			// which under `go test` it can. Its value is the test binary and
			// is asserted separately, in TestGolemExecutablePath and
			// TestBuildEnvVarsExportsGolemBin; here it only has to be
			// accounted for so the exact-set check below stays exact.
			vars = withoutGolemBin(vars)

			if len(vars) != len(expected) {
				t.Fatalf("got %d env vars, want %d", len(vars), len(expected))
			}

			for _, v := range vars {
				parts := strings.SplitN(v, "=", 2)
				if len(parts) != 2 {
					t.Errorf("malformed env var: %q", v)
					continue
				}
				want, ok := expected[parts[0]]
				if !ok {
					t.Errorf("unexpected env var: %q", parts[0])
					continue
				}
				if parts[1] != want {
					t.Errorf("%s = %q, want %q", parts[0], parts[1], want)
				}
			}
		})
	}
}

func TestPluginExitError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		pluginName string
		exitCode   int
		wantMsg    string
	}{
		{
			name:       "standard_error",
			pluginName: "my-plugin",
			exitCode:   1,
			wantMsg:    `plugin "my-plugin" exited with code 1`,
		},
		{
			name:       "high_exit_code",
			pluginName: "deploy",
			exitCode:   127,
			wantMsg:    `plugin "deploy" exited with code 127`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			err := &PluginExitError{
				PluginName: tc.pluginName,
				ExitCode:   tc.exitCode,
			}

			if err.Error() != tc.wantMsg {
				t.Errorf("Error() = %q, want %q", err.Error(), tc.wantMsg)
			}
		})
	}
}

func TestExecute_GenericError_WrapsMessage(t *testing.T) {
	stubExecCommand(t, func(_ string, _ []string, _ []string) error {
		return errors.New("connection refused")
	})

	p := newTestPlugin()
	env := newTestEnv()
	err := Execute(p, []string{"arg1"}, env)
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	// Must NOT be a PluginExitError
	var pluginErr *PluginExitError
	if errors.As(err, &pluginErr) {
		t.Fatalf("expected generic wrapped error, got PluginExitError: %v", err)
	}

	// Verify the fmt.Errorf wrapping on line 43
	wantSubstr := `executing plugin "test-plugin"`
	if !strings.Contains(err.Error(), wantSubstr) {
		t.Errorf("error = %q, want substring %q", err.Error(), wantSubstr)
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("error = %q, want to contain original error", err.Error())
	}
}

func TestBuildEnvVars_AllFields(t *testing.T) {
	t.Parallel()

	p := &DiscoveredPlugin{
		Manifest:   &PluginManifest{Name: "deploy-tool"},
		Dir:        "/opt/plugins/deploy-tool",
		BinaryPath: "/opt/plugins/deploy-tool/bin/deploy",
	}
	env := ExecutionEnv{
		GolemVersion:  "3.1.4",
		ConfigDir:     "/home/ci/.golem",
		ActiveCluster: "staging-eu-west",
		Verbose:       false,
	}

	vars := buildEnvVars(p, env)

	expected := []string{
		"GOLEM_VERSION=3.1.4",
		"GOLEM_CONFIG_DIR=/home/ci/.golem",
		"GOLEM_ACTIVE_CLUSTER=staging-eu-west",
		"GOLEM_VERBOSE=false",
		"GOLEM_PLUGIN_NAME=deploy-tool",
		"GOLEM_PLUGIN_DIR=/opt/plugins/deploy-tool",
	}

	// See TestBuildEnvVars: GOLEM_BIN is appended after these six and is
	// asserted on its own, so drop it to keep this an ordered exact match.
	vars = withoutGolemBin(vars)

	if len(vars) != len(expected) {
		t.Fatalf("got %d env vars, want %d", len(vars), len(expected))
	}
	for i, want := range expected {
		if vars[i] != want {
			t.Errorf("vars[%d] = %q, want %q", i, vars[i], want)
		}
	}
}

// withoutGolemBin returns env with any GOLEM_BIN entry removed.
func withoutGolemBin(env []string) []string {
	kept := make([]string, 0, len(env))
	for _, v := range env {
		if strings.HasPrefix(v, GolemBinEnvVar+"=") {
			continue
		}
		kept = append(kept, v)
	}
	return kept
}

func assertEnvContains(t *testing.T, env []string, want string) {
	t.Helper()
	for _, v := range env {
		if v == want {
			return
		}
	}
	t.Errorf("env does not contain %q", want)
}
