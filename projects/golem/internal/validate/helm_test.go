package validate

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/spf13/viper"
)

func TestValidateCharts_NoChartsDir(t *testing.T) {
	tmp := t.TempDir()

	// No helm-charts/ directory exists — should return nil without error
	err := ValidateCharts(tmp, "1.0.0", "", "")
	if err != nil {
		t.Errorf("expected nil error when no charts dir exists, got %v", err)
	}
}

func TestValidateCharts_DefaultImage(t *testing.T) {
	if !strings.Contains(builder.DefaultHelmBuildImage, "golem-helm-build") {
		t.Errorf("expected DefaultHelmBuildImage to contain 'golem-helm-build', got %q", builder.DefaultHelmBuildImage)
	}
}

func TestValidateCharts_WithChartsDir(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()

	chartsDir := filepath.Join(tmp, "helm-charts")
	if err := os.MkdirAll(chartsDir, 0755); err != nil {
		t.Fatal(err)
	}

	err := ValidateCharts(tmp, "1.0.0", "test-image:latest", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateCharts_CustomImage(t *testing.T) {
	tmp := t.TempDir()

	// No charts dir — returns early without using the image
	err := ValidateCharts(tmp, "1.0.0", "custom-image:v2", "")
	if err != nil {
		t.Errorf("expected nil error when no charts dir, got %v", err)
	}
}

func TestValidateCharts_ImageSelection(t *testing.T) {
	tests := []struct {
		name, pull, image, want string
	}{
		{"unset without registry", "", "", builder.DefaultHelmBuildImage},
		{"unset with registry", "registry.example.com", "", "registry.example.com/duplicateguid/golem/golem-helm-build:1-latest"},
		{"explicit custom", "registry.example.com", "custom.example/helm:v2", "custom.example/helm:v2"},
		{"explicit original default", "registry.example.com", builder.DefaultHelmBuildImage, builder.DefaultHelmBuildImage},
		{"explicit local", "registry.example.com", "golem-helm-build:local", "golem-helm-build:local"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// CI skips the local-image check, so the host's image store has no say.
			t.Setenv("CI", "true")
			viper.Reset()
			t.Cleanup(viper.Reset)
			viper.Set("registries.pull", tt.pull)
			fake, cleanup := installFakeRunner(nil)
			t.Cleanup(cleanup)
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, "helm-charts"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := ValidateCharts(dir, "1.2.3", tt.image, "never"); err != nil {
				t.Fatal(err)
			}
			want := []string{"docker", "run", "--pull", "never", "--rm"}
			want = append(want, builder.DockerUserFlag()...)
			want = append(want, builder.SupplementaryGroupArgs()...)
			want = append(want, "--mount", "type=bind,src="+filepath.ToSlash(dir)+",dst=/app/repo",
				"-e", "SEMVER=1.2.3", tt.want, "validate")
			if len(fake.Args) != 1 {
				t.Fatalf("expected one Docker command, got %v", fake.Args)
			}
			if !slices.Equal(fake.Args[0], want) {
				t.Errorf("Docker argv = %q, want %q", fake.Args[0], want)
			}
		})
	}
}

func TestValidateCharts_ErrorContainsHelmValidation(t *testing.T) {
	_, cleanup := installFakeRunner(errors.New("helm chart validation exited with error: exit status 1"))
	defer cleanup()

	tmp := t.TempDir()

	chartsDir := filepath.Join(tmp, "helm-charts")
	if err := os.MkdirAll(chartsDir, 0755); err != nil {
		t.Fatal(err)
	}

	err := ValidateCharts(tmp, "1.0.0", "fake-image:latest", "")
	if err == nil {
		t.Fatal("expected error from fake runner, got nil")
	}
	if !strings.Contains(err.Error(), "helm chart validation failed") {
		t.Errorf("expected error to contain 'helm chart validation failed', got: %v", err)
	}
}

func TestValidateCharts_MultipleSemvers(t *testing.T) {
	tmp := t.TempDir()

	// No charts dir — returns nil for any semver
	for _, ver := range []string{"0.0.1", "1.0.0", "2.5.3-beta.1", "10.0.0"} {
		err := ValidateCharts(tmp, ver, "", "")
		if err != nil {
			t.Errorf("expected nil error for version %q, got %v", ver, err)
		}
	}
}

func TestValidateCharts_RelativePath(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()

	// Create a charts dir and a subdir to test relative paths
	subdir := filepath.Join(tmp, "myproject")
	chartsDir := filepath.Join(subdir, "helm-charts")
	if err := os.MkdirAll(chartsDir, 0755); err != nil {
		t.Fatal(err)
	}

	err := ValidateCharts(subdir, "1.0.0", "fake-image:latest", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateCharts_RunnerReceivesCorrectLabel(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "helm-charts"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := ValidateCharts(tmp, "1.0.0", "test-image:latest", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Commands) == 0 {
		t.Fatal("expected at least one command to be recorded")
	}
	if fake.Commands[0] != "helm chart validation" {
		t.Errorf("command label = %q, want %q", fake.Commands[0], "helm chart validation")
	}
}

func TestValidateCharts_FailurePropagatesUnderlyingError(t *testing.T) {
	_, cleanup := installFakeRunner(errors.New("container exited with code 1"))
	defer cleanup()

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "helm-charts"), 0755); err != nil {
		t.Fatal(err)
	}

	err := ValidateCharts(tmp, "2.0.0", "test-image:latest", "")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "container exited with code 1") {
		t.Errorf("error should wrap underlying message, got: %v", err)
	}
}

func TestValidateCharts_EmptyChartsDir(t *testing.T) {
	// A helm-charts/ directory exists but is empty — validation should still run
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "helm-charts"), 0755); err != nil {
		t.Fatal(err)
	}

	err := ValidateCharts(tmp, "1.0.0", "test-image:latest", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(fake.Commands) != 1 {
		t.Errorf("expected 1 command run, got %d", len(fake.Commands))
	}
}

func TestValidateCharts_PreCreatesArtifactDirs(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "helm-charts"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := ValidateCharts(tmp, "1.0.0", "test-image:latest", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, sub := range []string{"charts", "semgrep"} {
		dir := filepath.Join(tmp, "artifacts", sub)
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("expected artifacts/%s directory to exist, got error: %v", sub, err)
			return
		}
		if !info.IsDir() {
			t.Errorf("expected artifacts/%s to be a directory", sub)
		}
	}
}

func TestValidateCharts_DockerRunIncludesUserFlag(t *testing.T) {
	if os.Getuid() < 0 {
		t.Skip("skipping on platforms where os.Getuid() returns -1 (Windows)")
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "helm-charts"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := ValidateCharts(tmp, "1.0.0", "test-image:latest", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Args) == 0 {
		t.Fatal("expected at least one command to be recorded")
	}

	u, err := user.Current()
	if err != nil {
		t.Fatalf("failed to get current user: %v", err)
	}
	wantUserArg := fmt.Sprintf("%s:%s", u.Uid, u.Gid)

	args := fake.Args[0]
	foundU := false
	for i, arg := range args {
		if arg == "-u" && i+1 < len(args) && args[i+1] == wantUserArg {
			foundU = true
			break
		}
	}
	if !foundU {
		t.Errorf("expected docker args to contain '-u %s', got %v", wantUserArg, args)
	}
}

func TestValidateCharts_PullPolicyPassedToDocker(t *testing.T) {
	tests := []struct {
		name   string
		policy string
		want   string
	}{
		{"explicit always", "always", "always"},
		{"missing", "missing", "missing"},
		{"never", "never", "never"},
		{"empty defaults to always", "", builder.DefaultPullPolicy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			tmp := t.TempDir()
			if err := os.MkdirAll(filepath.Join(tmp, "helm-charts"), 0755); err != nil {
				t.Fatal(err)
			}

			if err := ValidateCharts(tmp, "1.0.0", "img:v1", tt.policy); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(fake.Args) == 0 {
				t.Fatal("expected at least one command")
			}
			args := fake.Args[0]
			for i, arg := range args {
				if arg == "--pull" && i+1 < len(args) {
					if args[i+1] != tt.want {
						t.Errorf("--pull = %q, want %q", args[i+1], tt.want)
					}
					return
				}
			}
			t.Errorf("--pull flag not found in args: %v", args)
		})
	}
}

func TestValidateCharts_DockerRunIncludesGroupAddFlags(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "helm-charts"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := ValidateCharts(tmp, "1.0.0", "test-image:latest", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Args) == 0 {
		t.Fatal("expected at least one command to be recorded")
	}

	gids, err := os.Getgroups()
	if err != nil {
		t.Fatalf("os.Getgroups: %v", err)
	}
	if len(gids) == 0 {
		t.Skip("no supplementary groups to verify")
	}

	args := fake.Args[0]
	found := false
	for i, arg := range args {
		if arg == "--group-add" && i+1 < len(args) {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected docker args to contain '--group-add', got %v", args)
	}
}

// TestValidateCharts_DockerRunExcludesUserFlagOnNegativeUID is the complement
// to TestValidateCharts_DockerRunIncludesUserFlag. It only executes on platforms
// where os.Getuid() returns -1 (Windows / Rancher Desktop), where DockerUserFlag
// must return nil so that Docker does not receive a -u flag it cannot honour.
// On Linux/macOS this test is always skipped; it exists to document and guard
// the Windows code path.
func TestValidateCharts_DockerRunExcludesUserFlagOnNegativeUID(t *testing.T) {
	if os.Getuid() >= 0 {
		t.Skip("skipping: only meaningful on platforms where os.Getuid() returns -1 (Windows)")
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "helm-charts"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := ValidateCharts(tmp, "1.0.0", "test-image:latest", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Args) == 0 {
		t.Fatal("expected at least one command to be recorded")
	}

	args := fake.Args[0]
	for _, arg := range args {
		if arg == "-u" {
			t.Errorf("expected docker args to NOT contain '-u' on Windows (uid=-1), got %v", args)
			return
		}
	}
}

// TestValidateCharts_MountArgUsesForwardSlashes verifies that the --mount value
// passed to docker contains only forward slashes in the src= segment.
// On Windows, filepath.ToSlash converts backslashes; this test documents the
// contract and catches regressions if the ToSlash call is ever removed.
func TestValidateCharts_MountArgUsesForwardSlashes(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "helm-charts"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := ValidateCharts(tmp, "1.0.0", "test-image:latest", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Args) == 0 {
		t.Fatal("expected at least one command to be recorded")
	}

	args := fake.Args[0]
	for i, arg := range args {
		if arg == "--mount" && i+1 < len(args) {
			mountVal := args[i+1]
			if strings.Contains(mountVal, `\`) {
				t.Errorf("mount arg contains backslash, want forward slashes only: %q", mountVal)
			}
			if !strings.HasPrefix(mountVal, "type=bind,src=") {
				t.Errorf("mount arg has unexpected format: %q", mountVal)
			}
			return
		}
	}
	t.Error("--mount flag not found in docker args")
}
