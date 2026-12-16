package build

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
	"github.com/spf13/cobra"
)

// testDeps returns a minimal Deps suitable for unit tests that only inspect
// the command tree (flags, descriptions, sub-commands). None of the injected
// functions will be called during these tests.
func testDeps() Deps {
	return Deps{
		ResolveVersion: func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "0.0.0-test"}, nil
		},
		RunHelmValidation: func(string, string, string, string) error { return nil },
		Verbose:           func() bool { return false },
	}
}

func newTestCmd() *cobra.Command {
	return NewBuildCmd(testDeps())
}

// findSubCmd searches the immediate children of parent for a command whose
// Use field starts with the given prefix.
func findSubCmd(parent *cobra.Command, prefix string) *cobra.Command {
	for _, sub := range parent.Commands() {
		if len(sub.Use) >= len(prefix) && sub.Use[:len(prefix)] == prefix {
			return sub
		}
	}
	return nil
}

// mustFindSubCmd is like findSubCmd but calls t.Fatal if the sub-command is
// not found, avoiding nil-dereference warnings in tests that assume it exists.
func mustFindSubCmd(t *testing.T, parent *cobra.Command, prefix string) *cobra.Command {
	t.Helper()
	cmd := findSubCmd(parent, prefix)
	if cmd == nil {
		t.Fatalf("%s sub-command not found", prefix)
	}
	return cmd
}

// stubFnVars replaces all package-level function variables with no-op stubs
// and returns a cleanup function. Callers should defer cleanup or use
// t.Cleanup. Individual stubs can be overridden after calling this.
func stubFnVars(t *testing.T) {
	t.Helper()

	origGetwd := getwdFn
	origRemoveAll := removeAllFn
	origBuildCharts := buildChartsFn
	origBuildAll := buildAllFn
	origBuildImageLabels := buildImageLabelsFn
	origGenSBOM := generateRepoSBOMFn
	origTaskRunner := deps.TaskRunner
	origResolveProjDir := resolveProjectDirFn
	origFindOne := findOneFn
	origBuildOne := buildOneFn
	origDiscoverDockerfiles := discoverDockerfilesFn
	origBuildDotnet := buildDotnetProjectFn
	origBuildGo := buildGoProjectFn
	origDetectGo := detectGoProjectTypeFn
	origResolveBin := resolveGoBinaryNameFn
	origResolveArt := resolveGoArtifactDirFn
	origBuildJava := buildJavaProjectFn
	origDetectJava := detectJavaProjectTypeFn
	origBuildPython := buildPythonProjectFn
	origDetectPython := detectPythonBuildSystemFn
	origBuildPnpm := buildPnpmProjectFn
	origSkipVal := skipBuildValidation
	origGenSBOMFlag := generateSBOM
	origNewGitLabeler := newGitLabelerFn
	origHasSubdirs := hasSubdirsFn
	origGenImageSBOM := generateImageSBOMFn
	origDockerImageExists := dockerImageExistsFn
	origBuildProjectByLang := buildProjectByLangFn

	stubDir := t.TempDir()
	os.WriteFile(filepath.Join(stubDir, "version.yaml"), []byte("major: 0\nminor: 0\npatch: 0\n"), 0644)
	os.MkdirAll(filepath.Join(stubDir, "projects", "dummy"), 0755)
	os.MkdirAll(filepath.Join(stubDir, "charts", "dummy"), 0755)
	os.MkdirAll(filepath.Join(stubDir, "containers", "dummy"), 0755)
	// The stub taskfile defines the aggregate build-projects task so the eject
	// resolver routes the build-projects step to the (stubbed) task runner,
	// preserving the task-driven behaviour for full-build tests.
	os.WriteFile(filepath.Join(stubDir, "taskfile.yml"),
		[]byte("version: '3'\ntasks:\n  build-projects:\n    cmds:\n      - echo build-projects\n"), 0644)
	getwdFn = func() (string, error) { return stubDir, nil }
	removeAllFn = func(string) error { return nil }
	buildChartsFn = func(string, string, string, string) error { return nil }
	buildAllFn = func(string, string, string, string, bool, builder.ImageLabels) error { return nil }
	buildImageLabelsFn = func(string, string) builder.ImageLabels { return builder.ImageLabels{} }
	generateRepoSBOMFn = func(string, string, string, string) error { return nil }
	deps.TaskRunner = taskrunner.NewTestTaskRunner(func(string, *exec.Cmd) error { return nil })
	resolveProjectDirFn = func(name, _ string) string { return "./projects/" + name }
	findOneFn = func(_, name string) (*builder.DockerImage, error) {
		return &builder.DockerImage{Name: name}, nil
	}
	buildOneFn = func(string, string, string, string, string, bool, builder.ImageLabels) error { return nil }
	discoverDockerfilesFn = func(string) ([]builder.DockerImage, error) { return nil, nil }
	buildDotnetProjectFn = func(builder.DotnetBuildOptions) error { return nil }
	buildGoProjectFn = func(builder.GoBuildOptions) error { return nil }
	detectGoProjectTypeFn = func(string) (builder.ProjectType, string) {
		return builder.ProjectTypeExecutable, "test"
	}
	resolveGoBinaryNameFn = func(name, _ string) string { return name }
	resolveGoArtifactDirFn = func(name, _ string) string { return "./artifacts/" + name }
	buildJavaProjectFn = func(builder.JavaBuildOptions) error { return nil }
	detectJavaProjectTypeFn = func(string) (builder.ProjectType, string) {
		return builder.ProjectTypeExecutable, "test"
	}
	buildPythonProjectFn = func(builder.PythonBuildOptions) error { return nil }
	detectPythonBuildSystemFn = func(string) (builder.PythonBuildSystem, string) {
		return builder.PythonBuildAuto, "test"
	}
	buildPnpmProjectFn = func(builder.PnpmBuildOptions) error { return nil }
	skipBuildValidation = false
	generateSBOM = false
	newGitLabelerFn = func(string) gitLabeler { return &stubGitLabeler{} }
	generateImageSBOMFn = func(string, string, string) error { return nil }
	dockerImageExistsFn = func(string, string) (bool, error) { return true, nil }
	// Default the language-default dispatch to a no-op so bare-repo builds in
	// unit tests never shell out to a real language build. Tests exercising the
	// language-default path override this after initTestDeps.
	buildProjectByLangFn = func(string, string) error { return nil }

	t.Cleanup(func() {
		getwdFn = origGetwd
		removeAllFn = origRemoveAll
		buildChartsFn = origBuildCharts
		buildAllFn = origBuildAll
		buildImageLabelsFn = origBuildImageLabels
		generateRepoSBOMFn = origGenSBOM
		deps.TaskRunner = origTaskRunner
		resolveProjectDirFn = origResolveProjDir
		findOneFn = origFindOne
		buildOneFn = origBuildOne
		discoverDockerfilesFn = origDiscoverDockerfiles
		buildDotnetProjectFn = origBuildDotnet
		buildGoProjectFn = origBuildGo
		detectGoProjectTypeFn = origDetectGo
		resolveGoBinaryNameFn = origResolveBin
		resolveGoArtifactDirFn = origResolveArt
		buildJavaProjectFn = origBuildJava
		detectJavaProjectTypeFn = origDetectJava
		buildPythonProjectFn = origBuildPython
		detectPythonBuildSystemFn = origDetectPython
		buildPnpmProjectFn = origBuildPnpm
		skipBuildValidation = origSkipVal
		generateSBOM = origGenSBOMFlag
		newGitLabelerFn = origNewGitLabeler
		hasSubdirsFn = origHasSubdirs
		generateImageSBOMFn = origGenImageSBOM
		dockerImageExistsFn = origDockerImageExists
		buildProjectByLangFn = origBuildProjectByLang
	})
}

// initTestDeps wires deps with test stubs and returns. Callers can override
// deps fields after calling this.
func initTestDeps(t *testing.T) {
	t.Helper()
	_ = NewBuildCmd(testDeps())
	stubFnVars(t)
}

// stubTestRunnerFactory replaces newTaskRunnerForCmd with one that returns a
// no-op test runner (preserving the nil-on-cleanup contract). It returns a
// pointer to a bool that is set true when the factory wires a non-nil runner,
// letting callers assert the WrapRunE sink-wiring path executed.
func stubTestRunnerFactory(t *testing.T) *bool {
	t.Helper()
	wired := false
	orig := newTaskRunnerForCmd
	t.Cleanup(func() { newTaskRunnerForCmd = orig })
	newTaskRunnerForCmd = func(w io.Writer) *taskrunner.TaskRunner {
		if w == nil {
			return nil
		}
		wired = true
		return taskrunner.NewTestTaskRunner(func(string, *exec.Cmd) error { return nil })
	}
	return &wired
}

// stubGitLabeler is a test double for gitLabeler.
type stubGitLabeler struct {
	sha       string
	shaErr    error
	remoteURL string
	urlErr    error
}

func (s *stubGitLabeler) FullSHA() (string, error)   { return s.sha, s.shaErr }
func (s *stubGitLabeler) RemoteURL() (string, error) { return s.remoteURL, s.urlErr }

func TestBuildImageLabels_HappyPath(t *testing.T) {
	origFn := newGitLabelerFn
	defer func() { newGitLabelerFn = origFn }()
	newGitLabelerFn = func(string) gitLabeler {
		return &stubGitLabeler{sha: "abc123full", remoteURL: "https://github.com/org/repo"}
	}

	labels := BuildImageLabels("/fake", "1.2.3")
	if labels.Version != "1.2.3" {
		t.Errorf("expected Version '1.2.3', got %q", labels.Version)
	}
	if labels.Revision != "abc123full" {
		t.Errorf("expected Revision 'abc123full', got %q", labels.Revision)
	}
	if labels.Source != "https://github.com/org/repo" {
		t.Errorf("expected Source 'https://github.com/org/repo', got %q", labels.Source)
	}
	if labels.Created == "" {
		t.Error("expected Created to be non-empty")
	}
}

func TestBuildImageLabels_FullSHAError(t *testing.T) {
	origFn := newGitLabelerFn
	defer func() { newGitLabelerFn = origFn }()
	newGitLabelerFn = func(string) gitLabeler {
		return &stubGitLabeler{shaErr: fmt.Errorf("not a git repo"), remoteURL: "https://github.com/org/repo"}
	}

	labels := BuildImageLabels("/fake", "0.0.1")
	if labels.Revision != "" {
		t.Errorf("expected empty Revision on error, got %q", labels.Revision)
	}
	if labels.Source != "https://github.com/org/repo" {
		t.Errorf("expected Source to still be set, got %q", labels.Source)
	}
}

func TestBuildImageLabels_RemoteURLEmpty(t *testing.T) {
	origFn := newGitLabelerFn
	defer func() { newGitLabelerFn = origFn }()
	newGitLabelerFn = func(string) gitLabeler {
		return &stubGitLabeler{sha: "abc123", remoteURL: ""}
	}

	labels := BuildImageLabels("/fake", "0.0.1")
	if labels.Source != "" {
		t.Errorf("expected empty Source for empty URL, got %q", labels.Source)
	}
	if labels.Revision != "abc123" {
		t.Errorf("expected Revision 'abc123', got %q", labels.Revision)
	}
}

func TestBuildImageLabels_RemoteURLError(t *testing.T) {
	origFn := newGitLabelerFn
	defer func() { newGitLabelerFn = origFn }()
	newGitLabelerFn = func(string) gitLabeler {
		return &stubGitLabeler{sha: "abc123", urlErr: fmt.Errorf("no remote")}
	}

	labels := BuildImageLabels("/fake", "0.0.1")
	if labels.Source != "" {
		t.Errorf("expected empty Source on error, got %q", labels.Source)
	}
}

func TestBuildCmd_Exists(t *testing.T) {
	cmd := newTestCmd()
	if cmd == nil {
		t.Error("NewBuildCmd should return a non-nil command")
	}
}

func TestBuildCmd_UseField(t *testing.T) {
	cmd := newTestCmd()
	if cmd.Use != "build" {
		t.Errorf("expected Use to be 'build', got %q", cmd.Use)
	}
}

func TestBuildCmd_ShortDescription(t *testing.T) {
	cmd := newTestCmd()
	if cmd.Short == "" {
		t.Error("buildCmd.Short should not be empty")
	}
}

func TestBuildCmd_LongDescription(t *testing.T) {
	cmd := newTestCmd()
	if cmd.Long == "" {
		t.Error("buildCmd.Long should not be empty")
	}
}

func TestBuildCmd_HasSkipValidationFlag(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.PersistentFlags().Lookup("skip-validation")
	if flag == nil {
		t.Fatal("buildCmd should have a --skip-validation persistent flag")
	}
	if flag.DefValue != "false" {
		t.Errorf("expected --skip-validation default to be 'false', got %q", flag.DefValue)
	}
}

func TestBuildCmd_HasGenerateSBOMFlag(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.PersistentFlags().Lookup("generate-sbom")
	if flag == nil {
		t.Fatal("buildCmd should have a --generate-sbom persistent flag")
	}
	if flag.DefValue != "false" {
		t.Errorf("expected --generate-sbom default to be 'false', got %q", flag.DefValue)
	}
}

func TestBuildCmd_SkipValidationFlagType(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.PersistentFlags().Lookup("skip-validation")
	if flag == nil {
		t.Fatal("--skip-validation flag not found")
	}
	if flag.Value.Type() != "bool" {
		t.Errorf("expected --skip-validation to be bool, got %q", flag.Value.Type())
	}
}

func TestBuildCmd_GenerateSBOMFlagType(t *testing.T) {
	cmd := newTestCmd()
	flag := cmd.PersistentFlags().Lookup("generate-sbom")
	if flag == nil {
		t.Fatal("--generate-sbom flag not found")
	}
	if flag.Value.Type() != "bool" {
		t.Errorf("expected --generate-sbom to be bool, got %q", flag.Value.Type())
	}
}

func TestBuildCmd_SubcommandCount(t *testing.T) {
	cmd := newTestCmd()
	subs := cmd.Commands()
	if len(subs) == 0 {
		t.Error("buildCmd should have at least one sub-command")
	}
}

func TestBuildCmd_HasExpectedSubcommands(t *testing.T) {
	cmd := newTestCmd()
	expected := map[string]bool{
		"charts":   false,
		"dotnet":   false,
		"go":       false,
		"haul":     false,
		"images":   false,
		"java":     false,
		"projects": false,
	}

	for _, sub := range cmd.Commands() {
		for name := range expected {
			if len(sub.Use) >= len(name) && sub.Use[:len(name)] == name {
				expected[name] = true
			}
		}
	}

	for name, found := range expected {
		if !found {
			t.Errorf("buildCmd should have sub-command %q", name)
		}
	}
}

func TestBuildCmd_PersistentPreRunIsSet(t *testing.T) {
	cmd := newTestCmd()
	if cmd.PersistentPreRun == nil {
		t.Error("buildCmd.PersistentPreRun should be set")
	}
}

func TestBuildCmd_RunIsSet(t *testing.T) {
	cmd := newTestCmd()
	if cmd.RunE == nil {
		t.Error("buildCmd.RunE should be set")
	}
}

func TestBuildCmd_HelmImageVar(t *testing.T) {
	cmd := newTestCmd()
	helmCmd := findSubCmd(cmd, "charts")
	if helmCmd == nil {
		t.Fatal("charts sub-command not found")
	}
	flag := helmCmd.Flags().Lookup("helm-image")
	if flag == nil {
		t.Fatal("buildHelmChartsCmd should have a --helm-image flag")
	}
	if flag.DefValue != builder.DefaultHelmBuildImage {
		t.Errorf("expected --helm-image default to be %q, got %q", builder.DefaultHelmBuildImage, flag.DefValue)
	}
}

func TestBuildCmd_FlagDefaults(t *testing.T) {
	cmd := newTestCmd()

	tests := []struct {
		flagName string
		defValue string
	}{
		{"skip-validation", "false"},
		{"generate-sbom", "false"},
	}

	for _, tt := range tests {
		flag := cmd.PersistentFlags().Lookup(tt.flagName)
		if flag == nil {
			t.Errorf("--%s flag not found", tt.flagName)
			continue
		}
		if flag.DefValue != tt.defValue {
			t.Errorf("--%s: expected default %q, got %q", tt.flagName, tt.defValue, flag.DefValue)
		}
	}
}

func TestBuildCmd_ContainerDirAccessor(t *testing.T) {
	_ = newTestCmd()
	dir := ContainerDir()
	if dir != "./containers" {
		t.Errorf("expected ContainerDir() == './containers', got %q", dir)
	}
}

func TestBuildCmd_HelmBuildImageAccessor(t *testing.T) {
	_ = newTestCmd()
	img := HelmBuildImage()
	if img != "" {
		t.Errorf("expected unset HelmBuildImage() to remain empty, got %q", img)
	}
}

func TestBuildCmd_GenerateSBOMAccessor(t *testing.T) {
	_ = newTestCmd()
	if GenerateSBOM() {
		t.Error("expected GenerateSBOM() to be false by default")
	}
}

func TestRunFullBuild_Phases(t *testing.T) {
	tests := []struct {
		name           string
		skipValidation bool
		genSBOM        bool
		versionErr     error
		validationErr  error
		buildTaskErr   error
		sbomCleanErr   error
		sbomGenErr     error
		helmErr        error
		containerErr   error
		wantErr        string
		wantSemver     string
	}{
		{
			name:       "happy-path",
			wantSemver: "1.2.3",
		},
		{
			name:           "happy-path-with-skip-validation",
			skipValidation: true,
			wantSemver:     "1.2.3",
		},
		{
			name:       "happy-path-with-sbom",
			genSBOM:    true,
			wantSemver: "1.2.3",
		},
		{
			name:       "version-error",
			versionErr: fmt.Errorf("no version.yaml"),
			wantErr:    "failed to compute version",
		},
		{
			name:          "validation-error",
			validationErr: fmt.Errorf("helm lint failed"),
			wantErr:       "validation failed",
		},
		{
			name:         "build-task-error",
			buildTaskErr: fmt.Errorf("task failed"),
			wantErr:      "failed to build projects",
		},
		{
			name:         "sbom-clean-error",
			genSBOM:      true,
			sbomCleanErr: fmt.Errorf("permission denied"),
			wantErr:      "failed to clean SBOM output directory",
		},
		{
			name:       "sbom-generate-error",
			genSBOM:    true,
			sbomGenErr: fmt.Errorf("syft error"),
			wantErr:    "failed: repo SBOM",
		},
		{
			name:    "golem-helm-build-error",
			helmErr: fmt.Errorf("chart error"),
			wantErr: "failed to build Helm charts",
		},
		{
			name:         "container-build-error",
			containerErr: fmt.Errorf("docker error"),
			wantErr:      "failed to build container images",
		},
		{
			name:    "not-a-golem-repo",
			wantErr: "Not a golem-managed repository",
		},
		{
			name:    "nothing-to-build",
			wantErr: "Nothing to build",
		},
		{
			name:       "images-only-repo",
			wantSemver: "1.2.3",
		},
		{
			name:       "images-only-repo-with-aliases",
			wantSemver: "1.2.3",
		},
		{
			name:       "projects-only-repo",
			wantSemver: "1.2.3",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)

			if tt.name == "not-a-golem-repo" {
				emptyDir := t.TempDir()
				getwdFn = func() (string, error) { return emptyDir, nil }
			}
			if tt.name == "nothing-to-build" {
				bareDir := t.TempDir()
				os.WriteFile(filepath.Join(bareDir, "version.yaml"), []byte("major: 0\n"), 0644)
				getwdFn = func() (string, error) { return bareDir, nil }
			}
			if tt.name == "images-only-repo" {
				imagesDir := t.TempDir()
				os.WriteFile(filepath.Join(imagesDir, "version.yaml"), []byte("major: 0\n"), 0644)
				os.MkdirAll(filepath.Join(imagesDir, "containers", "myapp"), 0755)
				// No projects/, no taskfile — should succeed
				getwdFn = func() (string, error) { return imagesDir, nil }
			}
			if tt.name == "images-only-repo-with-aliases" {
				imagesDir := t.TempDir()
				os.WriteFile(filepath.Join(imagesDir, "version.yaml"), []byte("major: 0\n"), 0644)
				os.MkdirAll(filepath.Join(imagesDir, "containers", "myapp"), 0755)
				getwdFn = func() (string, error) { return imagesDir, nil }
			}
			if tt.name == "projects-only-repo" {
				projDir := t.TempDir()
				os.WriteFile(filepath.Join(projDir, "version.yaml"), []byte("major: 0\n"), 0644)
				os.MkdirAll(filepath.Join(projDir, "projects", "mylib"), 0755)
				os.WriteFile(filepath.Join(projDir, "taskfile.yml"), []byte("version: '3'\n"), 0644)
				// No containers/, no charts/ — should skip images and charts
				getwdFn = func() (string, error) { return projDir, nil }
			}

			// Override deps and stubs per test case
			if tt.versionErr != nil {
				deps.ResolveVersion = func(string) (*version.VersionResult, error) {
					return nil, tt.versionErr
				}
			} else {
				deps.ResolveVersion = func(string) (*version.VersionResult, error) {
					return &version.VersionResult{VersionTag: "1.2.3"}, nil
				}
			}
			if tt.validationErr != nil {
				deps.RunHelmValidation = func(string, string, string, string) error {
					return tt.validationErr
				}
			}
			if tt.buildTaskErr != nil {
				deps.TaskRunner = taskrunner.NewTestTaskRunner(func(string, *exec.Cmd) error {
					return tt.buildTaskErr
				})
			}
			if tt.sbomCleanErr != nil {
				removeAllFn = func(string) error { return tt.sbomCleanErr }
			}
			if tt.sbomGenErr != nil {
				generateRepoSBOMFn = func(string, string, string, string) error {
					return tt.sbomGenErr
				}
			}
			if tt.helmErr != nil {
				buildChartsFn = func(string, string, string, string) error { return tt.helmErr }
			}
			if tt.containerErr != nil {
				buildAllFn = func(string, string, string, string, bool, builder.ImageLabels) error { return tt.containerErr }
			}

			semver, err := RunFullBuild(deps.TaskRunner, tt.skipValidation, tt.genSBOM)

			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if semver != tt.wantSemver {
				t.Errorf("expected semver %q, got %q", tt.wantSemver, semver)
			}
		})
	}
}

func TestRunFullBuild_SkipsValidationFlag(t *testing.T) {
	initTestDeps(t)

	validationCalled := false
	deps.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0"}, nil
	}
	deps.RunHelmValidation = func(string, string, string, string) error {
		validationCalled = true
		return nil
	}

	_, err := RunFullBuild(deps.TaskRunner, true, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if validationCalled {
		t.Error("RunHelmValidation should not be called when skipValidation is true")
	}
}

func TestRunFullBuild_RunsValidationWhenNotSkipped(t *testing.T) {
	initTestDeps(t)

	validationCalled := false
	deps.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0"}, nil
	}
	deps.RunHelmValidation = func(string, string, string, string) error {
		validationCalled = true
		return nil
	}

	_, err := RunFullBuild(deps.TaskRunner, false, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !validationCalled {
		t.Error("RunHelmValidation should be called when skipValidation is false")
	}
}

func TestRunFullBuild_GetwdError(t *testing.T) {
	initTestDeps(t)

	getwdFn = func() (string, error) {
		return "", fmt.Errorf("no cwd")
	}

	_, err := RunFullBuild(deps.TaskRunner, false, false)
	if err == nil {
		t.Fatal("expected error when getwdFn fails")
	}
	if !strings.Contains(err.Error(), "failed to get working directory") {
		t.Errorf("unexpected error message: %v", err)
	}
}

// TestRunFullBuild_StageArtifactsAbsentIsNonFatal asserts that a repository
// defining no stage-artifacts task still completes a full build.
//
// Its stub returns an ErrTaskUnavailable rather than a bare error, which is the
// condition the test has always described. The bare-error form additionally
// asserted that a stage-artifacts task which runs and fails is ignored;
// TestStageArtifactsFatality now pins that half separately, and pins it the
// other way.
func TestRunFullBuild_StageArtifactsAbsentIsNonFatal(t *testing.T) {
	initTestDeps(t)

	deps.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0"}, nil
	}
	deps.TaskRunner = taskrunner.NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
		if len(cmd.Args) > 1 && cmd.Args[1] == "stage-artifacts" {
			return errTaskAbsent("stage-artifacts")
		}
		return nil
	})

	semver, err := RunFullBuild(deps.TaskRunner, true, false)
	if err != nil {
		t.Fatalf("an absent stage-artifacts task should be non-fatal, got: %v", err)
	}
	if semver != "1.0.0" {
		t.Errorf("expected semver 1.0.0, got %q", semver)
	}
}

// TestRunFullBuild_StageArtifactsRunsWithoutProjects verifies that stage-artifacts
// is invoked even when there is no projects/ directory — repos like demo-airflow have
// containers that need external sources staged into their build context but have no
// Go/dotnet/Java projects.
func TestRunFullBuild_StageArtifactsRunsWithoutProjects(t *testing.T) {
	initTestDeps(t)

	// Remove the projects/ subdir so hasProjects is false.
	dir, _ := getwdFn()
	os.RemoveAll(filepath.Join(dir, "projects"))

	deps.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "2.0.0"}, nil
	}

	staged := false
	deps.TaskRunner = taskrunner.NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
		if len(cmd.Args) > 1 && cmd.Args[1] == "stage-artifacts" {
			staged = true
		}
		return nil
	})

	semver, err := RunFullBuild(deps.TaskRunner, true, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if semver != "2.0.0" {
		t.Errorf("expected semver 2.0.0, got %q", semver)
	}
	if !staged {
		t.Error("stage-artifacts should be called even when projects/ does not exist")
	}
}

func TestRunBuildTask_Phases(t *testing.T) {
	tests := []struct {
		name           string
		taskName       string
		skipValidation bool
		getwdErr       error
		runErr         error
		wantErr        string
		wantVars       bool
	}{
		{
			name:     "success-no-skip",
			taskName: "build-projects",
		},
		{
			name:           "success-with-skip",
			taskName:       "build-projects",
			skipValidation: true,
			wantVars:       true,
		},
		{
			name:     "getwd-error",
			taskName: "build-projects",
			getwdErr: fmt.Errorf("no dir"),
			wantErr:  "failed to get working directory",
		},
		{
			name:     "runner-error",
			taskName: "build-myapp",
			runErr:   fmt.Errorf("task not found"),
			wantErr:  "task not found",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)

			if tt.getwdErr != nil {
				getwdFn = func() (string, error) { return "", tt.getwdErr }
			}

			var capturedVars map[string]string
			if tt.runErr != nil {
				deps.TaskRunner = taskrunner.NewTestTaskRunner(func(string, *exec.Cmd) error { return tt.runErr })
			} else {
				deps.TaskRunner = taskrunner.NewTestTaskRunner(func(_ string, cmd *exec.Cmd) error {
					// cmd.Args = ["task", taskName, "KEY=VALUE", ...]
					vars := make(map[string]string)
					for _, arg := range cmd.Args[2:] {
						if k, v, ok := strings.Cut(arg, "="); ok {
							vars[k] = v
						}
					}
					if len(vars) > 0 {
						capturedVars = vars
					}
					return nil
				})
			}

			err := runBuildTask(deps.TaskRunner, tt.taskName, tt.skipValidation)

			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.wantVars {
				if capturedVars == nil {
					t.Fatal("expected vars to be passed when skipValidation is true")
				}
				if capturedVars["SKIP_VALIDATION_ARG"] != "--skip-validation" {
					t.Errorf("expected SKIP_VALIDATION_ARG=--skip-validation, got %q", capturedVars["SKIP_VALIDATION_ARG"])
				}
				if len(capturedVars) != 1 {
					t.Errorf("expected exactly one task variable, got %v", capturedVars)
				}
			} else if capturedVars != nil {
				t.Error("expected nil vars when skipValidation is false")
			}
		})
	}
}

func TestBuildCmd_PersistentPreRun(t *testing.T) {
	tests := []struct {
		name    string
		verbose bool
	}{
		{"verbose", true},
		{"non-verbose", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)
			deps.Verbose = func() bool { return tt.verbose }
			cmd := NewBuildCmd(deps)
			// The build command's own pre-run only wires verbosity/log level; the
			// central preflight now runs from the root command's PersistentPreRunE.
			cmd.PersistentPreRun(cmd, nil)
		})
	}
}

func TestBuildCmd_RunSuccess(t *testing.T) {
	initTestDeps(t)
	deps.ResolveVersion = func(string) (*version.VersionResult, error) {
		return &version.VersionResult{VersionTag: "1.0.0"}, nil
	}
	// Exercise the real cobra entrypoint so the WrapRunE sink-wiring path
	// (setSinks creating deps.TaskRunner and wiring builder/validate runners)
	// is covered, using a stubbed no-op task runner.
	wired := stubTestRunnerFactory(t)

	cmd := NewBuildCmd(deps)
	if err := cmd.RunE(cmd, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !*wired {
		t.Error("expected newTaskRunnerForCmd to wire a runner via WrapRunE")
	}
	if deps.TaskRunner != nil {
		t.Error("expected deps.TaskRunner cleared to nil after command completion")
	}
}

func TestBuildSubCmd_RunSuccess(t *testing.T) {
	subCmds := []struct {
		prefix string
		args   []string
	}{
		{"images", nil},
		{"dotnet", []string{"myapp"}},
		{"go", []string{"myapp"}},
		{"charts", nil},
		{"java", []string{"myapp"}},
		{"python", []string{"myapp"}},
		{"projects", nil},
	}

	for _, sc := range subCmds {
		t.Run(sc.prefix, func(t *testing.T) {
			initTestDeps(t)
			deps.ResolveVersion = func(string) (*version.VersionResult, error) {
				return &version.VersionResult{VersionTag: "0.0.0-test"}, nil
			}
			// Drive every sub-command through its cobra RunE so the
			// WrapRunE sink-wiring path is exercised end-to-end.
			stubTestRunnerFactory(t)
			cmd := NewBuildCmd(deps)
			sub := mustFindSubCmd(t, cmd, sc.prefix)
			if err := sub.RunE(sub, sc.args); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestBuildPipeline_StepCount(t *testing.T) {
	stubFnVars(t)
	deps = testDeps()

	p, err := buildPipeline(deps.TaskRunner, false, false)
	if err != nil {
		t.Fatal(err)
	}

	if got := len(p.Steps); got != 5 {
		t.Errorf("expected 5 steps, got %d", got)
	}
}

func TestBuildPipeline_StepNames(t *testing.T) {
	stubFnVars(t)
	deps = testDeps()

	p, err := buildPipeline(deps.TaskRunner, false, false)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		"Validate Helm charts",
		"Build projects",
		"Generate SBOM",
		"Build Helm charts",
		"Build container images",
	}
	for i, step := range p.Steps {
		if step.Name != want[i] {
			t.Errorf("step %d: got name %q, want %q", i, step.Name, want[i])
		}
	}
}

func TestBuildPipeline_SkipValidation(t *testing.T) {
	stubFnVars(t)
	deps = testDeps()

	p, err := buildPipeline(deps.TaskRunner, true, false)
	if err != nil {
		t.Fatal(err)
	}

	// First step is "Validate Helm charts" — condition should be false when skip=true
	if p.Steps[0].Condition != nil && p.Steps[0].Condition() {
		t.Error("expected Validate step condition to be false when skipValidation=true")
	}
}

func TestBuildPipeline_SBOMCondition(t *testing.T) {
	stubFnVars(t)
	deps = testDeps()

	tests := []struct {
		name    string
		genSBOM bool
		want    bool
	}{
		{"sbom enabled", true, true},
		{"sbom disabled", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := buildPipeline(deps.TaskRunner, false, tt.genSBOM)
			if err != nil {
				t.Fatal(err)
			}
			// Step 2 (index 2) is "Generate SBOM"
			got := p.Steps[2].Condition != nil && p.Steps[2].Condition()
			if got != tt.want {
				t.Errorf("Generate SBOM condition = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBuildPipeline_Title(t *testing.T) {
	stubFnVars(t)
	deps = testDeps()

	p, err := buildPipeline(deps.TaskRunner, false, false)
	if err != nil {
		t.Fatal(err)
	}

	if p.Title != "gol build" {
		t.Errorf("got title %q, want %q", p.Title, "gol build")
	}
}
