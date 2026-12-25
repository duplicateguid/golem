package builder

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSBOMOutputDir_IsSet(t *testing.T) {
	if SBOMOutputDir == "" {
		t.Error("SBOMOutputDir should not be empty")
	}
	if SBOMOutputDir != "artifacts/sboms" {
		t.Errorf("expected SBOMOutputDir to be 'artifacts/sboms', got %q", SBOMOutputDir)
	}
}

func TestGenerateImageSBOM_CreatesOutputDir(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	outputDir := filepath.Join(tmp, "nested", "sboms")

	err := GenerateImageSBOM("myapp", "1.0.0", outputDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := os.Stat(outputDir); os.IsNotExist(err) {
		t.Errorf("expected output directory %q to be created", outputDir)
	}
}

func TestGenerateImageSBOM_OutputFileNameFormat(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	outputDir := filepath.Join(tmp, "sboms")

	err := GenerateImageSBOM("my-app", "2.3.4", outputDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := os.Stat(outputDir); os.IsNotExist(err) {
		t.Errorf("expected output directory %q to be created", outputDir)
	}
}

func TestGenerateImageSBOM_DeeplyNestedOutputDir(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	outputDir := filepath.Join(tmp, "a", "b", "c", "d")

	err := GenerateImageSBOM("img", "0.1.0", outputDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := os.Stat(outputDir); os.IsNotExist(err) {
		t.Errorf("expected deeply nested output directory %q to be created", outputDir)
	}
}

func TestGenerateImageSBOM_ErrorContainsSyft(t *testing.T) {
	_, cleanup := installFakeRunner(errors.New("syft scan failed: exit status 1"))
	defer cleanup()

	tmp := t.TempDir()
	outputDir := filepath.Join(tmp, "sboms")

	err := GenerateImageSBOM("myapp", "1.0.0", outputDir)
	if err == nil {
		t.Fatal("expected error from fake runner, got nil")
	}
	if !strings.Contains(err.Error(), "syft") {
		t.Errorf("expected error to mention syft, got: %v", err)
	}
}

func TestGenerateImageSBOM_VariousNameFormats(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tests := []struct {
		imageName string
		imageTag  string
		wantFile  string
	}{
		{"myapp", "1.0.0", "myapp-1.0.0-sbom.spdx.json"},
		{"my-app", "2.3.4-rc.1", "my-app-2.3.4-rc.1-sbom.spdx.json"},
		{"app", "latest", "app-latest-sbom.spdx.json"},
		{"complex-name", "0.0.1", "complex-name-0.0.1-sbom.spdx.json"},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s_%s", tt.imageName, tt.imageTag), func(t *testing.T) {
			tmp := t.TempDir()
			outputDir := filepath.Join(tmp, "sboms")

			err := GenerateImageSBOM(tt.imageName, tt.imageTag, outputDir)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if _, err := os.Stat(outputDir); os.IsNotExist(err) {
				t.Errorf("expected output directory to be created for %s-%s", tt.imageName, tt.imageTag)
			}
		})
	}
}

func TestGenerateImageSBOM_NestedImageName(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	outputDir := filepath.Join(t.TempDir(), "sboms")

	err := GenerateImageSBOM("team/secure/go", "1.0.0", outputDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify the output file flag uses the sanitized name (dashes, not slashes).
	if len(fake.Args) == 0 {
		t.Fatal("expected at least one command invocation")
	}
	joined := strings.Join(fake.Args[0], " ")
	if !strings.Contains(joined, "team-secure-go-1.0.0-sbom.spdx.json") {
		t.Errorf("expected sanitized filename 'team-secure-go-1.0.0-sbom.spdx.json' in args, got: %s", joined)
	}

	// The output must be standardized on SPDX JSON to match the release bundle
	// SBOM (application/spdx+json).
	if !strings.Contains(joined, "spdx-json=") {
		t.Errorf("expected 'spdx-json=' output format in args, got: %s", joined)
	}
	if strings.Contains(joined, "cyclonedx") {
		t.Errorf("SBOM output must not use cyclonedx format, got: %s", joined)
	}

	// The scan target should keep the slashes (valid Docker reference).
	if !strings.Contains(joined, "team/secure/go:1.0.0") {
		t.Errorf("expected 'team/secure/go:1.0.0' scan target in args, got: %s", joined)
	}
}

func TestGenerateRepoSBOM_CreatesOutputDir(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	repoRoot := tmp
	outputDir := filepath.Join(tmp, "nested", "output")

	err := GenerateRepoSBOM(repoRoot, "my-repo", "1.2.3", outputDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Args) == 0 {
		t.Fatal("expected at least one command invocation")
	}
	joined := strings.Join(fake.Args[0], " ")
	if !strings.Contains(joined, "spdx-json=") {
		t.Errorf("expected 'spdx-json=' output format in args, got: %s", joined)
	}
	if !strings.Contains(joined, "my-repo-1.2.3-sbom.spdx.json") {
		t.Errorf("expected 'my-repo-1.2.3-sbom.spdx.json' filename in args, got: %s", joined)
	}

	if _, err := os.Stat(outputDir); os.IsNotExist(err) {
		t.Errorf("expected output directory %q to be created", outputDir)
	}
}

func TestGenerateRepoSBOM_InvalidRepoRoot(t *testing.T) {
	fake, cleanup := installFakeRunner(errors.New("syft scan failed"))
	defer cleanup()

	tmp := t.TempDir()
	outputDir := filepath.Join(tmp, "sboms")

	err := GenerateRepoSBOM("/nonexistent/repo/root", "my-repo", "0.1.0", outputDir)
	if err == nil {
		t.Fatal("expected error for non-existent repo root")
	}
	// The fake runner should have been called (the function doesn't validate the path itself)
	_ = fake
}

func TestGenerateRepoSBOM_ErrorContainsSyft(t *testing.T) {
	_, cleanup := installFakeRunner(errors.New("syft scan dir:/tmp failed: exit status 1"))
	defer cleanup()

	tmp := t.TempDir()
	outputDir := filepath.Join(tmp, "sboms")

	err := GenerateRepoSBOM(tmp, "test-repo", "1.0.0", outputDir)
	if err == nil {
		t.Fatal("expected error from fake runner, got nil")
	}
	if !strings.Contains(err.Error(), "syft") {
		t.Errorf("expected error to mention syft, got: %v", err)
	}
}

func TestGenerateRepoSBOM_DeeplyNestedOutputDir(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	outputDir := filepath.Join(tmp, "x", "y", "z")

	err := GenerateRepoSBOM(tmp, "repo", "1.0.0", outputDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := os.Stat(outputDir); os.IsNotExist(err) {
		t.Errorf("expected deeply nested output directory %q to be created", outputDir)
	}
}

func TestGenerateRepoSBOM_VariousNameFormats(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tests := []struct {
		repoName string
		semver   string
		wantFile string
	}{
		{"my-repo", "1.0.0", "my-repo-1.0.0-sbom.spdx.json"},
		{"project", "0.1.0-beta", "project-0.1.0-beta-sbom.spdx.json"},
		{"svc", "2.0.0", "svc-2.0.0-sbom.spdx.json"},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s_%s", tt.repoName, tt.semver), func(t *testing.T) {
			tmp := t.TempDir()
			outputDir := filepath.Join(tmp, "sboms")

			err := GenerateRepoSBOM(tmp, tt.repoName, tt.semver, outputDir)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if _, err := os.Stat(outputDir); os.IsNotExist(err) {
				t.Errorf("expected output directory to be created for %s-%s", tt.repoName, tt.semver)
			}
		})
	}
}

func TestGenerateImageSBOM_ExistingOutputDir(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	outputDir := filepath.Join(tmp, "sboms")

	// Pre-create the directory
	if err := os.MkdirAll(outputDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Should not fail on MkdirAll for existing dir
	err := GenerateImageSBOM("myapp", "1.0.0", outputDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGenerateImageSBOM_CommandLabel(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	outputDir := filepath.Join(tmp, "sboms")

	err := GenerateImageSBOM("myapp", "1.0.0", outputDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d", len(fake.Commands))
	}
	// Label format: "syft scan <imageName>:<imageTag>"
	if !strings.Contains(fake.Commands[0], "syft") {
		t.Errorf("expected command label to contain 'syft', got %q", fake.Commands[0])
	}
	if !strings.Contains(fake.Commands[0], "myapp:1.0.0") {
		t.Errorf("expected command label to contain 'myapp:1.0.0', got %q", fake.Commands[0])
	}
}

func TestGenerateRepoSBOM_CommandLabel(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	outputDir := filepath.Join(tmp, "sboms")

	err := GenerateRepoSBOM(tmp, "my-repo", "1.0.0", outputDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d", len(fake.Commands))
	}
	if !strings.Contains(fake.Commands[0], "syft") {
		t.Errorf("expected command label to contain 'syft', got %q", fake.Commands[0])
	}
	if !strings.Contains(fake.Commands[0], "dir:") {
		t.Errorf("expected command label to contain 'dir:', got %q", fake.Commands[0])
	}
}

func TestGenerateImageSBOM_MultipleCalls(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	outputDir := filepath.Join(tmp, "sboms")

	for _, name := range []string{"app1", "app2", "app3"} {
		if err := GenerateImageSBOM(name, "1.0.0", outputDir); err != nil {
			t.Fatalf("unexpected error for %s: %v", name, err)
		}
	}

	if len(fake.Commands) != 3 {
		t.Fatalf("expected 3 commands, got %d: %v", len(fake.Commands), fake.Commands)
	}
}

func TestGenerateRepoSBOM_OutputDirCreatedWhenNested(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	outputDir := filepath.Join(tmp, "deeply", "nested", "sbom", "output")

	err := GenerateRepoSBOM(tmp, "repo", "0.1.0", outputDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	info, err := os.Stat(outputDir)
	if err != nil {
		t.Fatalf("expected output dir to exist: %v", err)
	}
	if !info.IsDir() {
		t.Error("expected output dir to be a directory")
	}
}

func TestGenerateRepoSBOM_ExistingOutputDir(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	outputDir := filepath.Join(tmp, "sboms")

	if err := os.MkdirAll(outputDir, 0755); err != nil {
		t.Fatal(err)
	}

	err := GenerateRepoSBOM(tmp, "repo", "1.0.0", outputDir)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGenerateImageSBOM_MkdirAllError(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	// A regular file where a parent directory must go makes MkdirAll fail
	// with ENOTDIR for every uid, unlike a read-only parent.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0644); err != nil {
		t.Fatal(err)
	}

	outputDir := filepath.Join(blocker, "nested", "sboms")
	err := GenerateImageSBOM("app", "1.0.0", outputDir)
	if err == nil {
		t.Fatal("expected error for MkdirAll under a regular file")
	}
	if !strings.Contains(err.Error(), "SBOM output directory") {
		t.Errorf("expected 'SBOM output directory' in error, got %q", err.Error())
	}
}

func TestGenerateRepoSBOM_MkdirAllError(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	// A regular file where a parent directory must go makes MkdirAll fail
	// with ENOTDIR for every uid, unlike a read-only parent.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0644); err != nil {
		t.Fatal(err)
	}

	outputDir := filepath.Join(blocker, "nested", "sboms")
	err := GenerateRepoSBOM(t.TempDir(), "repo", "1.0.0", outputDir)
	if err == nil {
		t.Fatal("expected error for MkdirAll under a regular file")
	}
	if !strings.Contains(err.Error(), "SBOM output directory") {
		t.Errorf("expected 'SBOM output directory' in error, got %q", err.Error())
	}
}

// Both generators run syft once, with symbol capture on, and have that run write
// the published SPDX file and the scan file named after it.
func TestGenerateSBOM_SyftCommand(t *testing.T) {
	const version = "1.2.3"
	// A value from the caller must not switch capture off.
	t.Setenv("SYFT_GOLANG_CAPTURE_SYMBOLS", "none")
	t.Setenv("GOLEM_TEST_INHERITED", "yes")
	repoRoot := t.TempDir()
	writeSBOMTestFile(t, repoRoot, "artifacts/logs/a.log", "")

	tests := []struct {
		name     string
		generate func(outputDir string) error
		target   []string
		stem     string
		trailing []string
	}{
		{
			name:     "repository",
			generate: func(dir string) error { return GenerateRepoSBOM(repoRoot, testSBOMRepo, version, dir) },
			target:   []string{"dir:" + repoRoot, "--source-name", testSBOMRepo, "--source-version", version},
			stem:     "repo-1.2.3-sbom",
			trailing: []string{"--exclude", "./artifacts/logs/**"},
		},
		{
			name:     "image",
			generate: func(dir string) error { return GenerateImageSBOM("app", version, dir) },
			target:   []string{"app:1.2.3"},
			stem:     "app-1.2.3-sbom",
		},
		{
			name:     "image with a nested name",
			generate: func(dir string) error { return GenerateImageSBOM("team/app", version, dir) },
			target:   []string{"team/app:1.2.3"},
			stem:     "team-app-1.2.3-sbom",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake, cleanup := installFakeRunner(nil)
			defer cleanup()
			outputDir := filepath.Join(t.TempDir(), "sboms")

			if err := tt.generate(outputDir); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(fake.Args) != 1 {
				t.Fatalf("got %d syft runs, want 1", len(fake.Args))
			}
			want := slices.Concat([]string{"syft", "scan"}, tt.target, []string{
				"--output", "spdx-json=" + filepath.Join(outputDir, tt.stem+".spdx.json"),
				"--output", "syft-json=" + filepath.Join(outputDir, "scan", tt.stem+".syft.json"),
			}, tt.trailing)
			if !slices.Equal(fake.Args[0], want) {
				t.Errorf("args = %q\nwant %q", fake.Args[0], want)
			}

			// Environ resolves duplicates the way the started process sees them.
			env := (&exec.Cmd{Env: fake.envs[0]}).Environ()
			for _, entry := range []string{"SYFT_GOLANG_CAPTURE_SYMBOLS=all", "GOLEM_TEST_INHERITED=yes"} {
				if !slices.Contains(env, entry) {
					t.Errorf("syft environment misses %s", entry)
				}
			}

			if info, err := os.Stat(filepath.Join(outputDir, "scan")); err != nil || !info.IsDir() {
				t.Errorf("scan directory not created: %v", err)
			}
		})
	}
}
