package publish

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

func TestImagesCmd_UseField(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	if ciCmd.Use != "images" {
		t.Errorf("expected Use to be %q, got %q", "images", ciCmd.Use)
	}
}

func TestImagesCmd_ContainerDirDefault(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	flag := ciCmd.Flags().Lookup("container-dir")
	if flag == nil {
		t.Fatal("--container-dir flag not found")
	}
	if flag.DefValue != "./containers" {
		t.Errorf("expected default %q, got %q", "./containers", flag.DefValue)
	}
}

func TestImagesCmd_ContainerDirCustomValue(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	if err := ciCmd.Flags().Set("container-dir", "/custom/path"); err != nil {
		t.Fatalf("failed to set --container-dir: %v", err)
	}
	flag := ciCmd.Flags().Lookup("container-dir")
	if flag.Value.String() != "/custom/path" {
		t.Errorf("expected %q, got %q", "/custom/path", flag.Value.String())
	}
}

func TestImagesCmd_HasShortDescription(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	if ciCmd.Short == "" {
		t.Error("images command should have a short description")
	}
}

func TestImagesCmd_InheritsRegistryFlag(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	// Persistent flags from the parent should be accessible via InheritedFlags
	flag := ciCmd.InheritedFlags().Lookup("registry")
	if flag == nil {
		t.Error("images should inherit --registry persistent flag from parent")
	}
}

func TestImagesCmd_InheritsTokenFlag(t *testing.T) {
	cmd := newTestCmd()
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	flag := ciCmd.InheritedFlags().Lookup("token")
	if flag == nil {
		t.Error("images should inherit --token persistent flag from parent")
	}
}

// --- RunE execution tests for images subcommand ---

func TestImagesCmdRun(t *testing.T) {
	tests := []struct {
		name     string
		depsErr  error
		loginErr error
		pushErr  error
		wantExit bool
	}{
		{
			name: "success",
		},
		{
			name:     "deps error causes exit",
			depsErr:  fmt.Errorf("version failed"),
			wantExit: true,
		},
		{
			name:     "push error causes exit",
			pushErr:  fmt.Errorf("push failed"),
			wantExit: true,
		},
		{
			name:     "login error causes exit",
			loginErr: fmt.Errorf("login failed"),
			wantExit: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveFnVars(t)
			savePublishVars(t)

			tmp := t.TempDir()
			if err := os.WriteFile(filepath.Join(tmp, "version.yaml"), []byte("major: 0\nminor: 0\npatch: 0\n"), 0644); err != nil {
				t.Fatal(err)
			}
			origDir, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chdir(tmp); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chdir(origDir) })

			exitCalled := false
			osExitFn = func(code int) { exitCalled = true }
			dockerLoginFn = func(string, string, string) error { return tt.loginErr }
			pushAllFn = func(string, string, string, string, string, builder.PushOptions) error { return tt.pushErr }

			d := Deps{
				ResolveVersion: func(string) (*version.VersionResult, error) {
					if tt.depsErr != nil {
						return nil, tt.depsErr
					}
					return &version.VersionResult{VersionTag: "1.0.0", BaseVersion: "1.0.0", IsRelease: true}, nil
				},
				Verbose: func() bool { return false },
			}

			cmd := NewPublishCmd(d)
			ciCmd := findSubcommand(cmd, "images")
			if ciCmd == nil {
				t.Fatal("images sub-command not found")
			}

			// Set registry flag after NewPublishCmd (which resets it)
			publishRegistry = "reg.example.com"
			if tt.loginErr != nil || tt.pushErr != nil {
				publishUser = "user"
				publishToken = "tok"
			}

			ciCmd.Run(ciCmd, []string{})

			if exitCalled != tt.wantExit {
				t.Errorf("exit called = %v, want %v", exitCalled, tt.wantExit)
			}
		})
	}
}

func TestImagesCmdRun_CheckGolemRepoGuard(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	tmp := t.TempDir()
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origDir) })

	exitCalled := false
	osExitFn = func(code int) { exitCalled = true }

	d := Deps{
		ResolveVersion: func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
		},
		Verbose: func() bool { return false },
	}

	cmd := NewPublishCmd(d)
	ciCmd := findSubcommand(cmd, "images")
	if ciCmd == nil {
		t.Fatal("images sub-command not found")
	}
	publishRegistry = "reg.example.com"
	ciCmd.Run(ciCmd, []string{})

	if !exitCalled {
		t.Error("expected os.Exit when version.yaml is missing")
	}
}
