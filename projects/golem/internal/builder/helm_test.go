package builder

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestBuildCharts_NoChartsDir(t *testing.T) {
	tmp := t.TempDir()

	// No helm-charts/ directory exists — should return nil without error
	err := BuildCharts(tmp, "1.0.0", "", "")
	if err != nil {
		t.Errorf("expected nil error when no charts dir exists, got %v", err)
	}
}

func TestBuildCharts_CreatesArtifactsDir(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()

	// Create a charts directory so the function proceeds past the check
	chartsDir := filepath.Join(tmp, "helm-charts")
	if err := os.MkdirAll(chartsDir, 0755); err != nil {
		t.Fatal(err)
	}

	err := BuildCharts(tmp, "1.0.0", "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	artifactsDir := filepath.Join(tmp, "artifacts", "charts")
	if _, err := os.Stat(artifactsDir); os.IsNotExist(err) {
		t.Errorf("expected artifacts directory %q to be created", artifactsDir)
	}
}

func TestBuildCharts_DefaultImage(t *testing.T) {
	if !strings.Contains(DefaultHelmBuildImage, "golem-helm-build") {
		t.Errorf("expected DefaultHelmBuildImage to contain 'golem-helm-build', got %q", DefaultHelmBuildImage)
	}
}

func TestBuildCharts_CustomImage(t *testing.T) {
	tmp := t.TempDir()

	// No charts dir — function returns early without using the image,
	// but this verifies the function accepts a custom image without panic.
	err := BuildCharts(tmp, "1.0.0", "custom-image:latest", "")
	if err != nil {
		t.Errorf("expected nil error, got %v", err)
	}
}

func TestBuildCharts_WithChartsDir_CommandError(t *testing.T) {
	_, cleanup := installFakeRunner(errors.New("helm build exited with error: exit status 1"))
	defer cleanup()

	tmp := t.TempDir()

	chartsDir := filepath.Join(tmp, "helm-charts")
	if err := os.MkdirAll(chartsDir, 0755); err != nil {
		t.Fatal(err)
	}

	err := BuildCharts(tmp, "1.0.0", "test-image:latest", "")
	if err == nil {
		t.Fatal("expected error from fake runner, got nil")
	}
	if !strings.Contains(err.Error(), "helm") {
		t.Errorf("expected helm-related error, got: %v", err)
	}
}

func TestBuildCharts_ExistingArtifactsDir(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()

	chartsDir := filepath.Join(tmp, "helm-charts")
	if err := os.MkdirAll(chartsDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Pre-create the artifacts directory
	artifactsDir := filepath.Join(tmp, "artifacts", "charts")
	if err := os.MkdirAll(artifactsDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Should not fail on MkdirAll for existing dir
	err := BuildCharts(tmp, "1.0.0", "test-image:latest", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := os.Stat(artifactsDir); os.IsNotExist(err) {
		t.Errorf("artifacts directory should still exist")
	}
}

func TestBuildCharts_ImageSelection(t *testing.T) {
	tests := []struct {
		name, pull, image, want string
	}{
		{"unset without registry", "", "", DefaultHelmBuildImage},
		{"unset with registry", "registry.example.com", "", "registry.example.com/duplicateguid/golem/golem-helm-build:1-latest"},
		{"explicit custom", "registry.example.com", "custom.example/helm:v2", "custom.example/helm:v2"},
		{"explicit original default", "registry.example.com", DefaultHelmBuildImage, DefaultHelmBuildImage},
		{"explicit local", "registry.example.com", "golem-helm-build:local", "golem-helm-build:local"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			viper.Set("registries.pull", tt.pull)
			if got := ResolveHelmBuildImage(tt.image); got != tt.want {
				t.Fatalf("ResolveHelmBuildImage(%q) = %q, want %q", tt.image, got, tt.want)
			}
			fake, cleanup := installFakeRunner(nil)
			t.Cleanup(cleanup)
			dir := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dir, "helm-charts"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := BuildCharts(dir, "1.2.3", tt.image, "never"); err != nil {
				t.Fatal(err)
			}
			want := []string{"docker", "run", "--pull", "never", "--rm"}
			want = append(want, DockerUserFlag()...)
			want = append(want, SupplementaryGroupArgs()...)
			want = append(want, "--mount", "type=bind,src="+filepath.ToSlash(dir)+",dst=/app/repo",
				"-e", "SEMVER=1.2.3", tt.want, "build")
			if len(fake.Args) != 1 {
				t.Fatalf("expected one Docker command, got %v", fake.Args)
			}
			if !slices.Equal(fake.Args[0], want) {
				t.Errorf("Docker argv = %q, want %q", fake.Args[0], want)
			}
		})
	}
}

func TestBuildCharts_CustomImageWithChartsDir(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	chartsDir := filepath.Join(tmp, "helm-charts")
	if err := os.MkdirAll(chartsDir, 0755); err != nil {
		t.Fatal(err)
	}

	customImage := "my-custom-helm:v2"
	err := BuildCharts(tmp, "2.0.0", customImage, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d", len(fake.Commands))
	}
	if fake.Commands[0] != "helm build" {
		t.Errorf("expected command label 'helm build', got %q", fake.Commands[0])
	}
}

func TestBuildCharts_RunnerNotCalledWithoutCharts(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	// No charts directory created

	err := BuildCharts(tmp, "1.0.0", "some-image:latest", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Commands) != 0 {
		t.Errorf("expected no commands when charts dir is missing, got %d: %v", len(fake.Commands), fake.Commands)
	}
}

func TestBuildCharts_MultipleSemvers(t *testing.T) {
	tmp := t.TempDir()

	// No charts dir — returns nil for any semver
	for _, ver := range []string{"0.0.1", "1.0.0", "2.5.3-beta.1", "10.0.0"} {
		err := BuildCharts(tmp, ver, "", "")
		if err != nil {
			t.Errorf("expected nil error for version %q, got %v", ver, err)
		}
	}
}

func TestBuildCharts_DockerRunIncludesUserFlag(t *testing.T) {
	if os.Getuid() < 0 {
		t.Skip("skipping on platforms where os.Getuid() returns -1 (Windows)")
	}

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "helm-charts"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := BuildCharts(tmp, "1.0.0", "test-image:latest", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Args) == 0 {
		t.Fatal("expected at least one command to be recorded")
	}

	wantUserArg := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())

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

func TestBuildCharts_PullPolicyPassedToDocker(t *testing.T) {
	tests := []struct {
		name   string
		policy string
		want   string
	}{
		{"explicit always", "always", "always"},
		{"missing", "missing", "missing"},
		{"never", "never", "never"},
		{"empty defaults to always", "", DefaultPullPolicy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			tmp := t.TempDir()
			if err := os.MkdirAll(filepath.Join(tmp, "helm-charts"), 0755); err != nil {
				t.Fatal(err)
			}

			if err := BuildCharts(tmp, "1.0.0", "img:v1", tt.policy); err != nil {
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

func TestSupplementaryGroupArgs_ReturnsGroupAddFlags(t *testing.T) {
	gids, err := os.Getgroups()
	if err != nil {
		t.Fatalf("os.Getgroups: %v", err)
	}

	args := SupplementaryGroupArgs()

	// Each gid produces a pair: ["--group-add", "<gid>"]
	if len(args) != len(gids)*2 {
		t.Fatalf("len(SupplementaryGroupArgs()) = %d, want %d (2 * %d groups)", len(args), len(gids)*2, len(gids))
	}

	for i := 0; i < len(args); i += 2 {
		if args[i] != "--group-add" {
			t.Errorf("args[%d] = %q, want \"--group-add\"", i, args[i])
		}
	}
}

func TestBuildCharts_DockerRunIncludesGroupAddFlags(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "helm-charts"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := BuildCharts(tmp, "1.0.0", "test-image:latest", ""); err != nil {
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

func TestDockerUserFlag_ValidUID(t *testing.T) {
	defer stubGuard(&getUID, func() int { return 1000 })()
	defer stubGuard(&getGID, func() int { return 1000 })()

	flags := DockerUserFlag()
	if len(flags) != 2 || flags[0] != "-u" || flags[1] != "1000:1000" {
		t.Errorf("DockerUserFlag() = %v, want [\"-u\" \"1000:1000\"]", flags)
	}
}

func TestDockerUserFlag_WindowsUID(t *testing.T) {
	defer stubGuard(&getUID, func() int { return -1 })()
	defer stubGuard(&getGID, func() int { return -1 })()

	flags := DockerUserFlag()
	if len(flags) != 0 {
		t.Errorf("DockerUserFlag() = %v on Windows-like platform, want empty slice", flags)
	}
}

func TestDockerUserFlag_NegativeUID(t *testing.T) {
	defer stubGuard(&getUID, func() int { return -1 })()
	defer stubGuard(&getGID, func() int { return 100 })()

	flags := DockerUserFlag()
	if len(flags) != 0 {
		t.Errorf("DockerUserFlag() = %v when uid<0, want empty slice", flags)
	}
}

func TestDockerUserFlag_NegativeGID(t *testing.T) {
	defer stubGuard(&getUID, func() int { return 100 })()
	defer stubGuard(&getGID, func() int { return -1 })()

	flags := DockerUserFlag()
	if len(flags) != 0 {
		t.Errorf("DockerUserFlag() = %v when gid<0, want empty slice", flags)
	}
}

// TestDockerUserFlag_Table extends coverage with edge cases not addressed by the
// individual tests above: root user (uid=0/gid=0), mismatched root/non-root,
// and unusually large IDs.
func TestDockerUserFlag_Table(t *testing.T) {
	tests := []struct {
		name     string
		uid      int
		gid      int
		wantNil  bool
		wantFlag string
	}{
		{"root user uid=0 gid=0", 0, 0, false, "0:0"},
		{"root uid non-root gid", 0, 1000, false, "0:1000"},
		{"nobody uid=65534 gid=65534", 65534, 65534, false, "65534:65534"},
		{"very large uid and gid", 1000000, 1000000, false, "1000000:1000000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer stubGuard(&getUID, func() int { return tt.uid })()
			defer stubGuard(&getGID, func() int { return tt.gid })()

			flags := DockerUserFlag()

			if tt.wantNil {
				if len(flags) != 0 {
					t.Errorf("DockerUserFlag() = %v, want empty slice (uid=%d gid=%d)", flags, tt.uid, tt.gid)
				}
				return
			}
			if len(flags) != 2 || flags[0] != "-u" || flags[1] != tt.wantFlag {
				t.Errorf("DockerUserFlag() = %v, want [\"-u\" %q]", flags, tt.wantFlag)
			}
		})
	}
}

// TestBuildCharts_MountArgUsesForwardSlashes verifies that the --mount value
// passed to docker contains only forward slashes in the src= segment.
// On Windows, filepath.ToSlash converts backslashes; this test documents the
// contract and catches regressions if the ToSlash call is ever removed.
func TestBuildCharts_MountArgUsesForwardSlashes(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "helm-charts"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := BuildCharts(tmp, "1.0.0", "test-image:latest", ""); err != nil {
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

// TestBuildCharts_DockerRunExcludesUserFlagOnWindows verifies that the docker
// command does NOT include a -u flag when getUID/getGID return -1 (Windows).
// This is the complement to TestBuildCharts_DockerRunIncludesUserFlag.
func TestBuildCharts_DockerRunExcludesUserFlagOnWindows(t *testing.T) {
	defer stubGuard(&getUID, func() int { return -1 })()
	defer stubGuard(&getGID, func() int { return -1 })()

	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "helm-charts"), 0755); err != nil {
		t.Fatal(err)
	}

	if err := BuildCharts(tmp, "1.0.0", "test-image:latest", ""); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Args) == 0 {
		t.Fatal("expected at least one command to be recorded")
	}

	args := fake.Args[0]
	for _, arg := range args {
		if arg == "-u" {
			t.Errorf("expected docker args to NOT contain '-u' when uid/gid are negative, got %v", args)
			return
		}
	}
}
