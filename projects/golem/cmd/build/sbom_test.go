package build

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

func TestBuildSbomCmd_Exists(t *testing.T) {
	cmd := findSubCmd(newTestCmd(), "sbom")
	if cmd == nil {
		t.Error("sbom sub-command should exist")
	}
}

func TestBuildSbomCmd_UseField(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "sbom")
	if cmd.Use != "sbom" {
		t.Errorf("expected Use to be %q, got %q", "sbom", cmd.Use)
	}
}

func TestBuildSbomCmd_ShortDescription(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "sbom")
	if cmd.Short == "" {
		t.Error("sbom.Short should not be empty")
	}
}

func TestBuildSbomCmd_LongDescription(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "sbom")
	if cmd.Long == "" {
		t.Error("sbom.Long should not be empty")
	}
}

func TestBuildSbomCmd_RejectsArgs(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "sbom")
	if err := cmd.Args(cmd, []string{"extra"}); err == nil {
		t.Error("sbom should reject positional args")
	}
}

func TestBuildSbomCmd_HasOutputDirFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "sbom")
	flag := cmd.Flags().Lookup("output-dir")
	if flag == nil {
		t.Fatal("sbom should have --output-dir flag")
	}
	if flag.DefValue != builder.SBOMOutputDir {
		t.Errorf("expected --output-dir default %q, got %q", builder.SBOMOutputDir, flag.DefValue)
	}
}

func TestBuildSbomCmd_HasContainerDirFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "sbom")
	flag := cmd.Flags().Lookup("container-dir")
	if flag == nil {
		t.Fatal("sbom should have --container-dir flag")
	}
	if flag.DefValue != "./containers" {
		t.Errorf("expected --container-dir default './containers', got %q", flag.DefValue)
	}
}

func TestBuildSbomCmd_HasCleanFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "sbom")
	flag := cmd.Flags().Lookup("clean")
	if flag == nil {
		t.Fatal("sbom should have --clean flag")
	}
	if flag.DefValue != "true" {
		t.Errorf("expected --clean default 'true', got %q", flag.DefValue)
	}
}

func TestExecuteSbomGeneration_RepoAndImages(t *testing.T) {
	initTestDeps(t)

	var repoSBOMCalled bool
	generateRepoSBOMFn = func(string, string, string, string) error {
		repoSBOMCalled = true
		return nil
	}

	var imageSBOMNames []string
	discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) {
		return []builder.DockerImage{
			{Name: "app1"},
			{Name: "app2"},
		}, nil
	}
	dockerImageExistsFn = func(string, string) (bool, error) { return true, nil }
	generateImageSBOMFn = func(name, semver, outputDir string) error {
		imageSBOMNames = append(imageSBOMNames, name)
		return nil
	}

	err := executeSbomGeneration(t.TempDir(), "./containers", false, false, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !repoSBOMCalled {
		t.Error("expected repo SBOM to be generated")
	}
	if len(imageSBOMNames) != 2 {
		t.Fatalf("expected 2 image SBOMs, got %d", len(imageSBOMNames))
	}
	if imageSBOMNames[0] != "app1" || imageSBOMNames[1] != "app2" {
		t.Errorf("unexpected image names: %v", imageSBOMNames)
	}
}

func TestExecuteSbomGeneration_ImagesNotBuilt(t *testing.T) {
	initTestDeps(t)

	var repoSBOMCalled bool
	generateRepoSBOMFn = func(string, string, string, string) error {
		repoSBOMCalled = true
		return nil
	}

	discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) {
		return []builder.DockerImage{{Name: "app1"}}, nil
	}
	dockerImageExistsFn = func(string, string) (bool, error) { return false, nil }

	var imageSBOMCalled bool
	generateImageSBOMFn = func(string, string, string) error {
		imageSBOMCalled = true
		return nil
	}

	err := executeSbomGeneration(t.TempDir(), "./containers", false, false, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !repoSBOMCalled {
		t.Error("expected repo SBOM to be generated")
	}
	if imageSBOMCalled {
		t.Error("expected image SBOM NOT to be called when image does not exist")
	}
}

func TestExecuteSbomGeneration_PartialImages(t *testing.T) {
	initTestDeps(t)

	var repoSBOMCalled bool
	generateRepoSBOMFn = func(string, string, string, string) error {
		repoSBOMCalled = true
		return nil
	}

	discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) {
		return []builder.DockerImage{
			{Name: "app1"},
			{Name: "app2"},
		}, nil
	}
	dockerImageExistsFn = func(name, _ string) (bool, error) { return name == "app1", nil }

	var imageSBOMNames []string
	generateImageSBOMFn = func(name, semver, outputDir string) error {
		imageSBOMNames = append(imageSBOMNames, name)
		return nil
	}

	err := executeSbomGeneration(t.TempDir(), "./containers", false, false, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !repoSBOMCalled {
		t.Error("expected repo SBOM to be generated")
	}
	if len(imageSBOMNames) != 1 {
		t.Fatalf("expected 1 image SBOM, got %d", len(imageSBOMNames))
	}
	if imageSBOMNames[0] != "app1" {
		t.Errorf("expected image SBOM for app1, got %q", imageSBOMNames[0])
	}
}

func TestExecuteSbomGeneration_NoContainersDir(t *testing.T) {
	initTestDeps(t)

	var repoSBOMCalled bool
	generateRepoSBOMFn = func(string, string, string, string) error {
		repoSBOMCalled = true
		return nil
	}

	discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) {
		return nil, os.ErrNotExist
	}

	err := executeSbomGeneration(t.TempDir(), "./containers", false, false, false)
	if err != nil {
		t.Fatalf("expected no error when containers dir missing, got %v", err)
	}
	if !repoSBOMCalled {
		t.Error("expected repo SBOM to still be generated")
	}
}

func TestExecuteSbomGeneration_NoDockerfiles(t *testing.T) {
	initTestDeps(t)

	var repoSBOMCalled bool
	generateRepoSBOMFn = func(string, string, string, string) error {
		repoSBOMCalled = true
		return nil
	}

	discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) {
		return []builder.DockerImage{}, nil
	}

	err := executeSbomGeneration(t.TempDir(), "./containers", false, false, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !repoSBOMCalled {
		t.Error("expected repo SBOM to be generated")
	}
}

func TestExecuteSbomGeneration_CleanOutputDir(t *testing.T) {
	initTestDeps(t)

	var removeAllCalled bool
	removeAllFn = func(path string) error {
		removeAllCalled = true
		return nil
	}

	err := executeSbomGeneration(t.TempDir(), "./containers", true, false, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !removeAllCalled {
		t.Error("expected removeAll to be called when clean=true")
	}
}

func TestExecuteSbomGeneration_NoClean(t *testing.T) {
	initTestDeps(t)

	var removeAllCalled bool
	removeAllFn = func(path string) error {
		removeAllCalled = true
		return nil
	}

	err := executeSbomGeneration(t.TempDir(), "./containers", false, false, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if removeAllCalled {
		t.Error("expected removeAll NOT to be called when clean=false")
	}
}

func TestExecuteSbomGeneration_RepoSBOMError(t *testing.T) {
	initTestDeps(t)

	generateRepoSBOMFn = func(string, string, string, string) error {
		return fmt.Errorf("syft crashed")
	}

	err := executeSbomGeneration(t.TempDir(), "./containers", false, false, false)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "failed to generate repo SBOM") {
		t.Errorf("expected repo SBOM error, got %q", err.Error())
	}
}

func TestExecuteSbomGeneration_ImageSBOMError(t *testing.T) {
	initTestDeps(t)

	discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) {
		return []builder.DockerImage{{Name: "app1"}}, nil
	}
	dockerImageExistsFn = func(string, string) (bool, error) { return true, nil }
	generateImageSBOMFn = func(string, string, string) error {
		return fmt.Errorf("image scan failed")
	}

	err := executeSbomGeneration(t.TempDir(), "./containers", false, false, false)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "failed to generate image SBOM") {
		t.Errorf("expected image SBOM error, got %q", err.Error())
	}
}

func TestExecuteSbomGeneration_GetwdError(t *testing.T) {
	initTestDeps(t)

	getwdFn = func() (string, error) { return "", fmt.Errorf("no cwd") }

	err := executeSbomGeneration(t.TempDir(), "./containers", false, false, false)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "failed to get working directory") {
		t.Errorf("expected getwd error, got %q", err.Error())
	}
}

func TestExecuteSbomGeneration_VersionError(t *testing.T) {
	initTestDeps(t)

	deps.ResolveVersion = func(string) (*version.VersionResult, error) {
		return nil, fmt.Errorf("bad version")
	}

	err := executeSbomGeneration(t.TempDir(), "./containers", false, false, false)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "failed to compute version") {
		t.Errorf("expected version error, got %q", err.Error())
	}
}

func TestExecuteSbomGeneration_RepoModeOnly(t *testing.T) {
	initTestDeps(t)

	var repoSBOMCalled bool
	generateRepoSBOMFn = func(string, string, string, string) error {
		repoSBOMCalled = true
		return nil
	}

	discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) {
		return nil, fmt.Errorf("should not be called")
	}

	var imageSBOMCalled bool
	generateImageSBOMFn = func(string, string, string) error {
		imageSBOMCalled = true
		return nil
	}

	err := executeSbomGeneration(t.TempDir(), "./containers", false, true, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !repoSBOMCalled {
		t.Error("expected repo SBOM to be generated")
	}
	if imageSBOMCalled {
		t.Error("expected image SBOM NOT to be generated in repo-only mode")
	}
}

func TestExecuteSbomGeneration_ImagesModeOnly(t *testing.T) {
	initTestDeps(t)

	generateRepoSBOMFn = func(string, string, string, string) error {
		return fmt.Errorf("should not be called")
	}

	var imageSBOMNames []string
	discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) {
		return []builder.DockerImage{
			{Name: "img1"},
			{Name: "img2"},
		}, nil
	}
	dockerImageExistsFn = func(string, string) (bool, error) { return true, nil }
	generateImageSBOMFn = func(name, semver, outputDir string) error {
		imageSBOMNames = append(imageSBOMNames, name)
		return nil
	}

	err := executeSbomGeneration(t.TempDir(), "./containers", false, false, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(imageSBOMNames) != 2 {
		t.Fatalf("expected 2 image SBOMs, got %d", len(imageSBOMNames))
	}
	if imageSBOMNames[0] != "img1" || imageSBOMNames[1] != "img2" {
		t.Errorf("unexpected image names: %v", imageSBOMNames)
	}
}

func TestExecuteSbomGeneration_BothModesExplicit(t *testing.T) {
	initTestDeps(t)

	var repoSBOMCalled bool
	generateRepoSBOMFn = func(string, string, string, string) error {
		repoSBOMCalled = true
		return nil
	}

	var imageSBOMNames []string
	discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) {
		return []builder.DockerImage{
			{Name: "svc1"},
		}, nil
	}
	dockerImageExistsFn = func(string, string) (bool, error) { return true, nil }
	generateImageSBOMFn = func(name, semver, outputDir string) error {
		imageSBOMNames = append(imageSBOMNames, name)
		return nil
	}

	err := executeSbomGeneration(t.TempDir(), "./containers", false, true, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !repoSBOMCalled {
		t.Error("expected repo SBOM to be generated")
	}
	if len(imageSBOMNames) != 1 {
		t.Fatalf("expected 1 image SBOM, got %d", len(imageSBOMNames))
	}
	if imageSBOMNames[0] != "svc1" {
		t.Errorf("expected image SBOM for svc1, got %q", imageSBOMNames[0])
	}
}

func TestBuildSbomCmd_HasRepoFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "sbom")
	flag := cmd.Flags().Lookup("repo")
	if flag == nil {
		t.Fatal("sbom should have --repo flag")
	}
	if flag.DefValue != "false" {
		t.Errorf("expected --repo default 'false', got %q", flag.DefValue)
	}
}

func TestBuildSbomCmd_HasImagesFlag(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "sbom")
	flag := cmd.Flags().Lookup("images")
	if flag == nil {
		t.Fatal("sbom should have --images flag")
	}
	if flag.DefValue != "false" {
		t.Errorf("expected --images default 'false', got %q", flag.DefValue)
	}
}

func TestGenerateImageSBOMs_NoImages(t *testing.T) {
	initTestDeps(t)

	discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) {
		return nil, nil
	}

	err := generateImageSBOMs("./containers", "1.0.0", t.TempDir())
	if err != nil {
		t.Fatalf("expected nil error for no images, got %v", err)
	}
}

func TestGenerateImageSBOMs_DiscoverError(t *testing.T) {
	initTestDeps(t)

	discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) {
		return nil, fmt.Errorf("walk failed")
	}

	err := generateImageSBOMs("./containers", "1.0.0", t.TempDir())
	if err == nil {
		t.Fatal("expected error when discovery fails with non-NotExist error, got nil")
	}
	if !strings.Contains(err.Error(), "failed to discover container images") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestGenerateImageSBOMs_DiscoverNotExist(t *testing.T) {
	initTestDeps(t)

	discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) {
		return nil, os.ErrNotExist
	}

	err := generateImageSBOMs("./containers", "1.0.0", t.TempDir())
	if err != nil {
		t.Fatalf("expected nil error when container dir does not exist, got %v", err)
	}
}

func TestGenerateImageSBOMs_DockerNotAvailable(t *testing.T) {
	initTestDeps(t)

	discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) {
		return []builder.DockerImage{{Name: "app1"}}, nil
	}
	dockerImageExistsFn = func(string, string) (bool, error) {
		return false, fmt.Errorf("docker is not installed")
	}

	err := generateImageSBOMs("./containers", "1.0.0", t.TempDir())
	if err == nil {
		t.Fatal("expected error when docker is unavailable, got nil")
	}
	if !strings.Contains(err.Error(), "failed to check Docker image") {
		t.Errorf("unexpected error message: %v", err)
	}
}

func TestValidateCleanPath(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		wantErr bool
	}{
		{name: "valid relative path", path: "artifacts/sboms", wantErr: false},
		{name: "valid nested relative", path: "./out/sboms", wantErr: false},
		{name: "valid absolute nested", path: "/tmp/build/sboms", wantErr: false},
		{name: "empty string", path: "", wantErr: true},
		{name: "dot", path: ".", wantErr: true},
		{name: "root slash", path: "/", wantErr: true},
		{name: "dotdot", path: "..", wantErr: true},
		{name: "parent escape", path: "../..", wantErr: true},
		{name: "parent escape nested", path: "../../foo", wantErr: true},
		{name: "relative with parent inside", path: "foo/../bar", wantErr: false},
		{name: "dotdot-prefixed name is valid", path: "..sboms", wantErr: false},
		{name: "home directory", path: mustHomeDir(t), wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateCleanPath(tt.path)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateCleanPath(%q) error = %v, wantErr %v", tt.path, err, tt.wantErr)
			}
		})
	}
}

func TestExecuteSbomGeneration_UnsafeOutputDir(t *testing.T) {
	initTestDeps(t)

	err := executeSbomGeneration("/", "./containers", true, false, false)
	if err == nil {
		t.Fatal("expected error for unsafe output dir, got nil")
	}
	if !strings.Contains(err.Error(), "refusing to clean unsafe output directory") {
		t.Errorf("expected unsafe path error, got %q", err.Error())
	}
}

func mustHomeDir(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("cannot determine home directory: %v", err)
	}
	return home
}
