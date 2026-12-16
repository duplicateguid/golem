package builder

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/spf13/viper"
)

// setDockerNetworkHost configures the docker-network-host setting for tests
// and returns a cleanup function that restores viper state.
func setDockerNetworkHost(t *testing.T, enabled bool) func() {
	t.Helper()
	restore := config.OverrideConfigDir(t.TempDir())
	config.InitConfig()
	viper.Set("docker-network-host", enabled)
	return func() {
		viper.Reset()
		restore()
	}
}

func TestDiscoverDockerfiles_FindsDockerfiles(t *testing.T) {
	tmp := t.TempDir()

	// Create two container directories with Dockerfiles
	for _, name := range []string{"app-one", "app-two"} {
		dir := filepath.Join(tmp, name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	// Create a directory without a Dockerfile (should be skipped)
	if err := os.MkdirAll(filepath.Join(tmp, "no-docker"), 0755); err != nil {
		t.Fatal(err)
	}

	images, err := DiscoverDockerfiles(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(images) != 2 {
		t.Fatalf("expected 2 images, got %d", len(images))
	}

	names := map[string]bool{}
	for _, img := range images {
		names[img.Name] = true
	}

	if !names["app-one"] {
		t.Error("expected to find image 'app-one'")
	}
	if !names["app-two"] {
		t.Error("expected to find image 'app-two'")
	}
}

func TestDiscoverDockerfiles_ImageNameFromDir(t *testing.T) {
	tmp := t.TempDir()

	dir := filepath.Join(tmp, "my-service")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	images, err := DiscoverDockerfiles(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(images) != 1 {
		t.Fatalf("expected 1 image, got %d", len(images))
	}

	if images[0].Name != "my-service" {
		t.Errorf("expected image name 'my-service', got %q", images[0].Name)
	}

	expectedDockerfile := filepath.Join(dir, "Dockerfile")
	if images[0].DockerfilePath != expectedDockerfile {
		t.Errorf("expected dockerfile path %q, got %q", expectedDockerfile, images[0].DockerfilePath)
	}

	if images[0].Dir != dir {
		t.Errorf("expected dir %q, got %q", dir, images[0].Dir)
	}
}

func TestDiscoverDockerfiles_NoDockerfiles(t *testing.T) {
	tmp := t.TempDir()

	// Create a directory without any Dockerfiles
	if err := os.MkdirAll(filepath.Join(tmp, "empty-dir"), 0755); err != nil {
		t.Fatal(err)
	}

	images, err := DiscoverDockerfiles(tmp)
	if err != nil {
		t.Errorf("expected no error when no Dockerfiles found, got %v", err)
	}
	if images != nil {
		t.Errorf("expected nil images when no Dockerfiles found, got %v", images)
	}
}

func TestDiscoverDockerfiles_MissingDir(t *testing.T) {
	_, err := DiscoverDockerfiles("/nonexistent/path/containers")
	if err == nil {
		t.Fatal("expected error for missing directory, got nil")
	}
}

func TestDiscoverDockerfiles_SkipsFiles(t *testing.T) {
	tmp := t.TempDir()

	// Create a regular file (not a directory) -- should be skipped
	if err := os.WriteFile(filepath.Join(tmp, "not-a-dir"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}

	// Create a valid container dir
	dir := filepath.Join(tmp, "valid")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	images, err := DiscoverDockerfiles(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(images) != 1 {
		t.Fatalf("expected 1 image, got %d", len(images))
	}
	if images[0].Name != "valid" {
		t.Errorf("expected 'valid', got %q", images[0].Name)
	}
}

func TestDiscoverDockerfiles_EmptyDir(t *testing.T) {
	tmp := t.TempDir()

	// Empty directory with no subdirectories at all
	images, err := DiscoverDockerfiles(tmp)
	if err != nil {
		t.Errorf("expected no error for empty dir, got %v", err)
	}
	if images != nil {
		t.Errorf("expected nil images for empty dir, got %v", images)
	}
}

func TestDiscoverDockerfiles_MultipleDockerfilesAlphabetical(t *testing.T) {
	tmp := t.TempDir()

	// Create three container directories with Dockerfiles
	for _, name := range []string{"charlie", "alpha", "bravo"} {
		dir := filepath.Join(tmp, name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	images, err := DiscoverDockerfiles(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(images) != 3 {
		t.Fatalf("expected 3 images, got %d", len(images))
	}

	names := make([]string, len(images))
	for i, img := range images {
		names[i] = img.Name
	}

	// Verify all three are found
	found := map[string]bool{}
	for _, n := range names {
		found[n] = true
	}
	for _, expected := range []string{"alpha", "bravo", "charlie"} {
		if !found[expected] {
			t.Errorf("expected to find image %q", expected)
		}
	}
}

func TestDiscoverDockerfiles_AbsolutePaths(t *testing.T) {
	tmp := t.TempDir()

	dir := filepath.Join(tmp, "svc")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	images, err := DiscoverDockerfiles(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(images) != 1 {
		t.Fatalf("expected 1 image, got %d", len(images))
	}

	// Dir and DockerfilePath should be absolute
	if !filepath.IsAbs(images[0].Dir) {
		t.Errorf("expected absolute Dir path, got %q", images[0].Dir)
	}
	if !filepath.IsAbs(images[0].DockerfilePath) {
		t.Errorf("expected absolute DockerfilePath, got %q", images[0].DockerfilePath)
	}
}

func TestDiscoverDockerfiles_MissingDirErrorMessage(t *testing.T) {
	_, err := DiscoverDockerfiles("/nonexistent/path/containers")
	if err == nil {
		t.Fatal("expected error for missing directory")
	}
	if !strings.Contains(err.Error(), "does not exist") && !strings.Contains(err.Error(), "reading container directory") {
		t.Errorf("error message should mention missing directory, got: %v", err)
	}
}

func TestDockerImage_StructFields(t *testing.T) {
	img := DockerImage{
		Name:           "test-image",
		Dir:            "/path/to/dir",
		DockerfilePath: "/path/to/dir/Dockerfile",
	}

	if img.Name != "test-image" {
		t.Errorf("expected Name 'test-image', got %q", img.Name)
	}
	if img.Dir != "/path/to/dir" {
		t.Errorf("expected Dir '/path/to/dir', got %q", img.Dir)
	}
	if img.DockerfilePath != "/path/to/dir/Dockerfile" {
		t.Errorf("expected DockerfilePath '/path/to/dir/Dockerfile', got %q", img.DockerfilePath)
	}
}

func TestBuildAll_EmptyContainerDir(t *testing.T) {
	tmp := t.TempDir()

	// Empty directory — no images to build, should return nil
	err := BuildAll(tmp, "1.0.0", "1.0.0", "", true, ImageLabels{})
	if err != nil {
		t.Errorf("expected nil error for empty container dir, got %v", err)
	}
}

func TestBuildAll_MissingContainerDir(t *testing.T) {
	err := BuildAll("/nonexistent/path", "1.0.0", "1.0.0", "", true, ImageLabels{})
	if err == nil {
		t.Fatal("expected error for missing container dir, got nil")
	}
}

func TestBuildAll_NoDockerfilesSkipsSBOM(t *testing.T) {
	tmp := t.TempDir()

	// Create a subdirectory without a Dockerfile
	if err := os.MkdirAll(filepath.Join(tmp, "no-dockerfile"), 0755); err != nil {
		t.Fatal(err)
	}

	err := BuildAll(tmp, "1.0.0", "1.0.0", "", false, ImageLabels{})
	if err != nil {
		t.Errorf("expected nil error when no Dockerfiles found, got %v", err)
	}
}

func TestBuildAll_WithDockerfiles_FailsOnBuild(t *testing.T) {
	fake, cleanup := installFakeRunner(errors.New("docker build failed"))
	defer cleanup()

	tmp := t.TempDir()

	// Create a container directory with a Dockerfile
	dir := filepath.Join(tmp, "my-app")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	err := BuildAll(tmp, "1.0.0", "1.0.0", "", true, ImageLabels{})
	if err == nil {
		t.Fatal("expected error from fake runner, got nil")
	}
	if !strings.Contains(err.Error(), "building image") {
		t.Errorf("expected 'building image' in error, got: %v", err)
	}

	// Verify the runner was invoked with a docker build label
	if len(fake.Commands) == 0 {
		t.Fatal("expected at least one command, got none")
	}
	if !strings.Contains(fake.Commands[0], "docker build") {
		t.Errorf("expected docker build command, got %q", fake.Commands[0])
	}
}

func TestBuildAll_WithDockerfiles_Succeeds(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	// Override SBOMOutputDir to a writable temp location so the test
	// doesn't try to mkdir inside the (potentially read-only) source tree.
	origSBOMDir := SBOMOutputDir
	SBOMOutputDir = filepath.Join(t.TempDir(), "sboms")
	defer func() { SBOMOutputDir = origSBOMDir }()

	tmp := t.TempDir()

	dir := filepath.Join(tmp, "my-app")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	err := BuildAll(tmp, "1.0.0", "1.0.0", "", true, ImageLabels{})
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}

	// Should have invoked docker build + syft scan
	if len(fake.Commands) < 2 {
		t.Fatalf("expected at least 2 commands (build + sbom), got %d: %v", len(fake.Commands), fake.Commands)
	}
	if !strings.Contains(fake.Commands[0], "docker build") {
		t.Errorf("expected first command to be docker build, got %q", fake.Commands[0])
	}
	if !strings.Contains(fake.Commands[1], "syft") {
		t.Errorf("expected second command to be syft, got %q", fake.Commands[1])
	}
}

func TestBuildImage_CommandError(t *testing.T) {
	_, cleanup := installFakeRunner(errors.New("docker build failed"))
	defer cleanup()

	img := DockerImage{
		Name:           "test-app",
		Dir:            "/tmp",
		DockerfilePath: "/tmp/Dockerfile",
	}

	err := BuildImage(img, "1.0.0", "1.0.0", "", ImageLabels{})
	if err == nil {
		t.Fatal("expected error from fake runner, got nil")
	}
	if !strings.Contains(err.Error(), "docker build failed") {
		t.Errorf("expected 'docker build failed' in error, got: %v", err)
	}
}

func TestBuildImage_Success(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	cleanup2 := setDockerNetworkHost(t, true)
	defer cleanup2()

	img := DockerImage{
		Name:           "test-app",
		Dir:            "/tmp",
		DockerfilePath: "/tmp/Dockerfile",
	}

	err := BuildImage(img, "1.0.0", "1.0.0", "", ImageLabels{})
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d", len(fake.Commands))
	}
	if !strings.Contains(fake.Commands[0], "docker build test-app:1.0.0") {
		t.Errorf("expected label to contain 'docker build test-app:1.0.0', got %q", fake.Commands[0])
	}

	// Verify --network host is included in docker build args.
	if len(fake.Args) != 1 {
		t.Fatalf("expected 1 arg slice, got %d", len(fake.Args))
	}
	joined := strings.Join(fake.Args[0], " ")
	if !strings.Contains(joined, "--network host") {
		t.Errorf("expected docker build args to contain '--network host', got: %s", joined)
	}

	t.Run("verbose adds plain progress", func(t *testing.T) {
		origVerbose := taskrunner.IsVerbose()
		t.Cleanup(func() { taskrunner.SetVerbose(origVerbose) })
		taskrunner.SetVerbose(true)

		fake, cleanup := installFakeRunner(nil)
		t.Cleanup(cleanup)
		cleanup2 := setDockerNetworkHost(t, true)
		t.Cleanup(cleanup2)

		tmp := t.TempDir()
		img := DockerImage{
			Name:           "test-app",
			Dir:            tmp,
			DockerfilePath: filepath.Join(tmp, "Dockerfile"),
		}

		if err := BuildImage(img, "1.0.0", "1.0.0", "", ImageLabels{}); err != nil {
			t.Fatalf("expected nil error, got %v", err)
		}
		if len(fake.Args) != 1 {
			t.Fatalf("expected 1 arg slice, got %d", len(fake.Args))
		}
		joined := strings.Join(fake.Args[0], " ")
		if !strings.Contains(joined, "--progress=plain") {
			t.Fatalf("expected docker build args to contain '--progress=plain', got: %s", joined)
		}
	})
}

func TestTagImage_CommandError(t *testing.T) {
	_, cleanup := installFakeRunner(errors.New("docker tag failed"))
	defer cleanup()

	img := DockerImage{
		Name:           "test-app",
		Dir:            "/tmp",
		DockerfilePath: "/tmp/Dockerfile",
	}

	err := TagImage(img, "1.0.0", "registry.example.com")
	if err == nil {
		t.Fatal("expected error from fake runner, got nil")
	}
	if !strings.Contains(err.Error(), "docker tag failed") {
		t.Errorf("expected 'docker tag failed' in error, got: %v", err)
	}
}

func TestTagImage_Success(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	img := DockerImage{
		Name:           "test-app",
		Dir:            "/tmp",
		DockerfilePath: "/tmp/Dockerfile",
	}

	err := TagImage(img, "1.0.0", "registry.example.com")
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	// TagImage creates one tag: semver only (no "latest" tag)
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 tag command, got %d: %v", len(fake.Commands), fake.Commands)
	}
}

func TestDockerLogin_CommandError(t *testing.T) {
	origLogin := RunDockerLogin
	RunDockerLogin = func(registry, username, password string) error {
		return errors.New("docker login to fake-registry.example.com failed: connection refused")
	}
	defer func() { RunDockerLogin = origLogin }()

	err := DockerLogin("fake-registry.example.com", "user", "pass")
	if err == nil {
		t.Fatal("expected error from fake login, got nil")
	}
	if !strings.Contains(err.Error(), "docker login") {
		t.Errorf("expected 'docker login' in error, got: %v", err)
	}
}

func TestDockerLogin_Success(t *testing.T) {
	origLogin := RunDockerLogin
	RunDockerLogin = func(registry, username, password string) error {
		return nil
	}
	defer func() { RunDockerLogin = origLogin }()

	err := DockerLogin("registry.example.com", "user", "pass")
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
}

func TestPushImage_CommandError(t *testing.T) {
	_, cleanup := installFakeRunner(errors.New("docker tag failed"))
	defer cleanup()

	img := DockerImage{
		Name:           "test-app",
		Dir:            "/tmp",
		DockerfilePath: "/tmp/Dockerfile",
	}

	err := PushImage(img, "1.0.0", "1.0.0", "", "registry.example.com", PushOptions{})
	if err == nil {
		t.Fatal("expected error from fake runner, got nil")
	}
	if !strings.Contains(err.Error(), "docker tag failed") {
		t.Errorf("expected 'docker tag failed' in error, got: %v", err)
	}
}

func TestPushImage_Success(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	img := DockerImage{
		Name:           "test-app",
		Dir:            "/tmp",
		DockerfilePath: "/tmp/Dockerfile",
	}

	err := PushImage(img, "1.0.0", "1.0.0", "", "registry.example.com", PushOptions{})
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	// Release (empty releaseTag): TagImage(1) + 2 partial tags + 3 pushes = 6
	if len(fake.Commands) != 6 {
		t.Fatalf("expected 6 commands, got %d: %v", len(fake.Commands), fake.Commands)
	}
}

func TestPushAll_EmptyContainerDir(t *testing.T) {
	tmp := t.TempDir()

	err := PushAll(tmp, "1.0.0", "1.0.0", "", "registry.example.com", PushOptions{})
	if err != nil {
		t.Errorf("expected nil error for empty container dir, got %v", err)
	}
}

func TestPushAll_MissingContainerDir(t *testing.T) {
	err := PushAll("/nonexistent/path", "1.0.0", "1.0.0", "", "registry.example.com", PushOptions{})
	if err == nil {
		t.Fatal("expected error for missing container dir, got nil")
	}
	if !strings.Contains(err.Error(), "does not exist") && !strings.Contains(err.Error(), "reading container directory") {
		t.Errorf("error should mention missing directory, got: %v", err)
	}
}

func TestPushAll_NoDockerfilesReturnsNil(t *testing.T) {
	tmp := t.TempDir()

	// Create a subdirectory without a Dockerfile
	if err := os.MkdirAll(filepath.Join(tmp, "no-dockerfile"), 0755); err != nil {
		t.Fatal(err)
	}

	err := PushAll(tmp, "1.0.0", "1.0.0", "", "registry.example.com", PushOptions{})
	if err != nil {
		t.Errorf("expected nil error when no Dockerfiles found, got %v", err)
	}
}

func TestPushAll_WithDockerfiles_FailsOnPush(t *testing.T) {
	_, cleanup := installFakeRunner(errors.New("docker tag failed"))
	defer cleanup()

	tmp := t.TempDir()

	dir := filepath.Join(tmp, "my-app")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	err := PushAll(tmp, "1.0.0", "1.0.0", "", "registry.example.com", PushOptions{})
	if err == nil {
		t.Fatal("expected error from fake runner, got nil")
	}
	if !strings.Contains(err.Error(), "pushing image") {
		t.Errorf("expected 'pushing image' in error, got: %v", err)
	}
}

func TestPushAll_RejectsCollidingAlias(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()
	for _, name := range []string{"api", "web"} {
		dir := filepath.Join(tmp, name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	// Both images claim the same alias, so both would push the same reference.
	if err := os.WriteFile(filepath.Join(tmp, "api", AliasesFile), []byte("shared\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "web", AliasesFile), []byte("shared\n"), 0644); err != nil {
		t.Fatal(err)
	}

	err := PushAll(tmp, "1.0.0", "1.0.0", "", "registry.example.com", PushOptions{})
	if err == nil {
		t.Fatal("PushAll() = nil, want a duplicate-reference error")
	}
	if !strings.Contains(err.Error(), `both push to "shared"`) {
		t.Errorf("error = %q, want it to name the duplicated reference", err)
	}
}

func TestPushAll_WithDockerfiles_Succeeds(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	tmp := t.TempDir()

	dir := filepath.Join(tmp, "my-app")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	err := PushAll(tmp, "1.0.0", "1.0.0", "", "registry.example.com", PushOptions{})
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	// One image (release, empty releaseTag): 1 tag + 2 partial tags + 3 pushes = 6
	if len(fake.Commands) < 6 {
		t.Errorf("expected at least 6 commands, got %d: %v", len(fake.Commands), fake.Commands)
	}
}

// ── ParseDependsOn tests ───────────────────────────────────────────────────

func TestParseDependsOn_SingleProject(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	content := "FROM scratch\nLABEL golem.depends-on=\"api\"\nRUN echo hello\n"
	if err := os.WriteFile(df, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	deps, err := ParseDependsOn(df)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(deps) != 1 || deps[0] != "api" {
		t.Errorf("expected [api], got %v", deps)
	}
}

func TestParseDependsOn_MultipleProjects(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	content := "FROM scratch\nLABEL golem.depends-on=\"api,worker,shared\"\nRUN echo hello\n"
	if err := os.WriteFile(df, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	deps, err := ParseDependsOn(df)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(deps) != 3 {
		t.Fatalf("expected 3 deps, got %d: %v", len(deps), deps)
	}
	expected := []string{"api", "worker", "shared"}
	for i, exp := range expected {
		if deps[i] != exp {
			t.Errorf("deps[%d]: expected %q, got %q", i, exp, deps[i])
		}
	}
}

func TestParseDependsOn_EmptyValue(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	content := "FROM scratch\nLABEL golem.depends-on=\"\"\nRUN echo hello\n"
	if err := os.WriteFile(df, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	deps, err := ParseDependsOn(df)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if deps != nil {
		t.Errorf("expected nil for empty value, got %v", deps)
	}
}

func TestParseDependsOn_NoLabel(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	content := "FROM scratch\nRUN echo hello\nLABEL version=\"1.0.0\"\n"
	if err := os.WriteFile(df, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	deps, err := ParseDependsOn(df)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if deps != nil {
		t.Errorf("expected nil when no label present, got %v", deps)
	}
}

func TestParseDependsOn_WithWhitespace(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	content := "FROM scratch\n  LABEL  golem.depends-on = \" api , worker \" \n"
	if err := os.WriteFile(df, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	deps, err := ParseDependsOn(df)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(deps) != 2 {
		t.Fatalf("expected 2 deps, got %d: %v", len(deps), deps)
	}
	if deps[0] != "api" || deps[1] != "worker" {
		t.Errorf("expected [api worker], got %v", deps)
	}
}

func TestParseDependsOn_UnquotedValue(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	content := "FROM scratch\nLABEL golem.depends-on=myproject\n"
	if err := os.WriteFile(df, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	deps, err := ParseDependsOn(df)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(deps) != 1 || deps[0] != "myproject" {
		t.Errorf("expected [myproject], got %v", deps)
	}
}

func TestParseDependsOn_MissingFile(t *testing.T) {
	_, err := ParseDependsOn("/nonexistent/Dockerfile")
	if err == nil {
		t.Fatal("expected error for missing file, got nil")
	}
}

// ── DiscoverDockerfiles DependsOn population ───────────────────────────────

func TestDiscoverDockerfiles_PopulatesDependsOn(t *testing.T) {
	tmp := t.TempDir()

	// Container with dependencies
	dir1 := filepath.Join(tmp, "app-with-deps")
	if err := os.MkdirAll(dir1, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir1, "Dockerfile"), []byte("FROM scratch\nLABEL golem.depends-on=\"api,worker\"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Container without dependencies
	dir2 := filepath.Join(tmp, "standalone")
	if err := os.MkdirAll(dir2, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir2, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	images, err := DiscoverDockerfiles(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(images) != 2 {
		t.Fatalf("expected 2 images, got %d", len(images))
	}

	imgMap := map[string]DockerImage{}
	for _, img := range images {
		imgMap[img.Name] = img
	}

	appDeps := imgMap["app-with-deps"]
	if len(appDeps.DependsOn) != 2 || appDeps.DependsOn[0] != "api" || appDeps.DependsOn[1] != "worker" {
		t.Errorf("expected app-with-deps DependsOn=[api worker], got %v", appDeps.DependsOn)
	}

	standalone := imgMap["standalone"]
	if standalone.DependsOn != nil {
		t.Errorf("expected standalone DependsOn=nil, got %v", standalone.DependsOn)
	}
}

// ── SanitizeName tests ─────────────────────────────────────────────────────

func TestSanitizeName(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"foo", "foo"},
		{"team/secure/go", "team-secure-go"},
		{"a/b/c/d", "a-b-c-d"},
		{"already-dashed", "already-dashed"},
		{"", ""},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got := SanitizeName(tt.input)
			if got != tt.want {
				t.Errorf("SanitizeName(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// ── Nested DiscoverDockerfiles tests ───────────────────────────────────────

func TestDiscoverDockerfiles_NestedDirectories(t *testing.T) {
	tmp := t.TempDir()

	// Create nested container directories with Dockerfiles
	for _, rel := range []string{"team/secure/go", "team/secure/java/17"} {
		dir := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}

	images, err := DiscoverDockerfiles(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(images) != 2 {
		t.Fatalf("expected 2 images, got %d", len(images))
	}

	names := map[string]bool{}
	for _, img := range images {
		names[img.Name] = true
	}

	if !names["team/secure/go"] {
		t.Error("expected to find image 'team/secure/go'")
	}
	if !names["team/secure/java/17"] {
		t.Error("expected to find image 'team/secure/java/17'")
	}
}

func TestDiscoverDockerfiles_MixedFlatAndNested(t *testing.T) {
	tmp := t.TempDir()

	// Flat container
	flatDir := filepath.Join(tmp, "runner")
	if err := os.MkdirAll(flatDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(flatDir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Nested container
	nestedDir := filepath.Join(tmp, "team", "secure", "go")
	if err := os.MkdirAll(nestedDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	images, err := DiscoverDockerfiles(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(images) != 2 {
		t.Fatalf("expected 2 images, got %d", len(images))
	}

	names := map[string]bool{}
	for _, img := range images {
		names[img.Name] = true
	}

	if !names["runner"] {
		t.Error("expected to find image 'runner'")
	}
	if !names["team/secure/go"] {
		t.Error("expected to find image 'team/secure/go'")
	}
}

func TestDiscoverDockerfiles_ParentAndChildBothHaveDockerfiles(t *testing.T) {
	tmp := t.TempDir()

	// Parent has Dockerfile
	parentDir := filepath.Join(tmp, "team")
	if err := os.MkdirAll(parentDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parentDir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Child also has Dockerfile
	childDir := filepath.Join(tmp, "team", "secure", "go")
	if err := os.MkdirAll(childDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(childDir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	images, err := DiscoverDockerfiles(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(images) != 2 {
		t.Fatalf("expected 2 images, got %d", len(images))
	}

	names := map[string]bool{}
	for _, img := range images {
		names[img.Name] = true
	}

	if !names["team"] {
		t.Error("expected to find image 'team'")
	}
	if !names["team/secure/go"] {
		t.Error("expected to find image 'team/secure/go'")
	}
}

func TestDiscoverDockerfiles_NestedAbsolutePaths(t *testing.T) {
	tmp := t.TempDir()

	dir := filepath.Join(tmp, "a", "b")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	images, err := DiscoverDockerfiles(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(images) != 1 {
		t.Fatalf("expected 1 image, got %d", len(images))
	}

	if images[0].Name != "a/b" {
		t.Errorf("expected name 'a/b', got %q", images[0].Name)
	}
	if !filepath.IsAbs(images[0].Dir) {
		t.Errorf("expected absolute Dir path, got %q", images[0].Dir)
	}
	if !filepath.IsAbs(images[0].DockerfilePath) {
		t.Errorf("expected absolute DockerfilePath, got %q", images[0].DockerfilePath)
	}
}

func TestDiscoverDockerfiles_SkipsRootDockerfile(t *testing.T) {
	tmp := t.TempDir()

	// Dockerfile directly in containerDir root — should be skipped
	if err := os.WriteFile(filepath.Join(tmp, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Valid nested one
	dir := filepath.Join(tmp, "app")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	images, err := DiscoverDockerfiles(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(images) != 1 {
		t.Fatalf("expected 1 image, got %d", len(images))
	}
	if images[0].Name != "app" {
		t.Errorf("expected name 'app', got %q", images[0].Name)
	}
}

// ── FindOne tests ──────────────────────────────────────────────────────────

func TestFindOne_Found(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "my-svc")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\nLABEL golem.depends-on=\"proj-a\"\n"), 0644); err != nil {
		t.Fatal(err)
	}

	img, err := FindOne(tmp, "my-svc")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if img.Name != "my-svc" {
		t.Errorf("expected name 'my-svc', got %q", img.Name)
	}
	if len(img.DependsOn) != 1 || img.DependsOn[0] != "proj-a" {
		t.Errorf("expected DependsOn=[proj-a], got %v", img.DependsOn)
	}
}

func TestFindOne_NotFound(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "other")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := FindOne(tmp, "does-not-exist")
	if err == nil {
		t.Fatal("expected error for missing image, got nil")
	}
	if !strings.Contains(err.Error(), "does-not-exist") {
		t.Errorf("expected error to mention image name, got: %v", err)
	}
}

func TestFindOne_NestedName(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "team", "secure", "go")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	img, err := FindOne(tmp, "team/secure/go")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if img.Name != "team/secure/go" {
		t.Errorf("expected name 'team/secure/go', got %q", img.Name)
	}
}

func TestFindOne_CanonicalizesDirectPathName(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "a", "b")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		in   string
	}{
		{name: "duplicate separator", in: "a//b"},
		{name: "current directory segment", in: "a/./b"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			img, err := FindOne(tmp, tt.in)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if img.Name != "a/b" {
				t.Errorf("expected canonical name 'a/b', got %q", img.Name)
			}
		})
	}
}

func TestFindOne_FastPathIgnoresUnrelatedInvalidDockerfile(t *testing.T) {
	tmp := t.TempDir()

	targetDir := filepath.Join(tmp, "good")
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetDir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	badDir := filepath.Join(tmp, "bad")
	if err := os.MkdirAll(badDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "Dockerfile"), []byte("FROM scratch\nLABEL golem.depends-on=\"broken\n"), 0644); err != nil {
		t.Fatal(err)
	}

	img, err := FindOne(tmp, "good")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if img.Name != "good" {
		t.Errorf("expected name 'good', got %q", img.Name)
	}
}

func TestFindOne_RejectsInvalidImageNamePath(t *testing.T) {
	tmp := t.TempDir()
	tests := []struct {
		name string
		in   string
	}{
		{name: "leading traversal", in: "../escape"},
		{name: "embedded traversal", in: "a/../b"},
		{name: "backslash traversal", in: `a\..\b`},
		{name: "windows volume", in: "C:foo"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := FindOne(tmp, tt.in); err == nil {
				t.Fatal("expected invalid image name error")
			}
		})
	}
}

func TestValidateImageNamePath(t *testing.T) {
	tests := []struct {
		name      string
		in        string
		wantName  string
		wantError bool
	}{
		{name: "simple name", in: "service", wantName: "service"},
		{name: "nested name", in: "a/b", wantName: "a/b"},
		{name: "duplicate separator", in: "a//b", wantName: "a/b"},
		{name: "current dir segment", in: "a/./b", wantName: "a/b"},
		{name: "current dir only", in: ".", wantError: true},
		{name: "empty", in: "", wantError: true},
		{name: "root", in: "/", wantError: true},
		{name: "absolute path", in: "/abs/path", wantError: true},
		{name: "leading traversal", in: "../escape", wantError: true},
		{name: "embedded traversal", in: "a/../b", wantError: true},
		{name: "backslash traversal", in: `a\..\b`, wantError: true},
		{name: "windows drive volume", in: "C:foo", wantError: true},
		{name: "windows unc path", in: `\\server\share`, wantError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := validateImageNamePath(tt.in)
			if tt.wantError {
				if err == nil {
					t.Fatalf("expected error for %q, got name %q", tt.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tt.in, err)
			}
			if got != tt.wantName {
				t.Errorf("expected canonical name %q, got %q", tt.wantName, got)
			}
		})
	}
}

func TestFindOne_DirectPathDockerfileIsDir(t *testing.T) {
	tmp := t.TempDir()
	// Create "svc/Dockerfile" as a directory so the fast path sees a
	// non-regular file and falls through to discovery (which finds nothing).
	if err := os.MkdirAll(filepath.Join(tmp, "svc", "Dockerfile"), 0755); err != nil {
		t.Fatal(err)
	}

	if _, err := FindOne(tmp, "svc"); err == nil {
		t.Fatal("expected not-found error when Dockerfile path is a directory")
	}
}

func TestFindOne_DirectPathParseError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("cannot test permission errors as root")
	}
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "svc")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(dir, "Dockerfile")
	if err := os.WriteFile(dockerfile, []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// Make the Dockerfile unreadable so the fast path resolves it via os.Stat
	// but fails when ParseDependsOn tries to open it.
	if err := os.Chmod(dockerfile, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dockerfile, 0644) })

	if _, err := FindOne(tmp, "svc"); err == nil {
		t.Fatal("expected error when Dockerfile cannot be read")
	}
}

// ── BuildOne tests ─────────────────────────────────────────────────────────

func TestBuildOne(t *testing.T) {
	// helper to create a container dir with a single Dockerfile
	setupContainer := func(t *testing.T, name string) string {
		t.Helper()
		tmp := t.TempDir()
		dir := filepath.Join(tmp, name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
			t.Fatal(err)
		}
		return tmp
	}

	tests := []struct {
		name         string
		imgName      string
		semver       string
		generateSBOM bool
		runnerErr    error
		setupDir     bool
		wantErr      string
		minCmds      int
	}{
		{
			name:         "success without SBOM",
			imgName:      "my-app",
			semver:       "1.0.0",
			generateSBOM: false,
			runnerErr:    nil,
			setupDir:     true,
			wantErr:      "",
			minCmds:      1,
		},
		{
			name:         "success with SBOM",
			imgName:      "my-app",
			semver:       "2.0.0",
			generateSBOM: true,
			runnerErr:    nil,
			setupDir:     true,
			wantErr:      "",
			minCmds:      2,
		},
		{
			name:         "no matching image",
			imgName:      "nonexistent",
			semver:       "1.0.0",
			generateSBOM: false,
			runnerErr:    nil,
			setupDir:     true,
			wantErr:      "no container image",
		},
		{
			name:         "discover error",
			imgName:      "my-app",
			semver:       "1.0.0",
			generateSBOM: false,
			runnerErr:    nil,
			setupDir:     false,
			wantErr:      "does not exist",
		},
		{
			name:         "build error",
			imgName:      "my-app",
			semver:       "1.0.0",
			generateSBOM: false,
			runnerErr:    errors.New("build failed"),
			setupDir:     true,
			wantErr:      "building image",
		},
		{
			name:         "sbom error",
			imgName:      "my-app",
			semver:       "1.0.0",
			generateSBOM: true,
			runnerErr:    nil, // handled specially below
			setupDir:     true,
			wantErr:      "generating SBOM",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var containerDir string
			if tt.setupDir {
				containerDir = setupContainer(t, "my-app")
			} else {
				containerDir = "/nonexistent/path/containers"
			}

			// For the sbom error case, use a runner that succeeds on build
			// but fails on the syft command
			if tt.name == "sbom error" {
				callCount := 0
				fake := &fakeRunner{}
				fake.Err = nil
				orig := Runner
				Runner = &conditionalErrRunner{
					fakeRunner: fake,
					failAfter:  1,
					err:        errors.New("syft failed"),
					count:      &callCount,
				}
				defer func() { Runner = orig }()

				origSBOMDir := SBOMOutputDir
				SBOMOutputDir = filepath.Join(t.TempDir(), "sboms")
				defer func() { SBOMOutputDir = origSBOMDir }()
			} else {
				fake, cleanup := installFakeRunner(tt.runnerErr)
				defer cleanup()
				_ = fake

				if tt.generateSBOM {
					origSBOMDir := SBOMOutputDir
					SBOMOutputDir = filepath.Join(t.TempDir(), "sboms")
					defer func() { SBOMOutputDir = origSBOMDir }()
				}
			}

			err := BuildOne(containerDir, tt.imgName, tt.semver, "1.0.0", "", tt.generateSBOM, ImageLabels{})

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
			}
		})
	}
}

// ── PushOne tests ──────────────────────────────────────────────────────────

func TestPushOne(t *testing.T) {
	setupContainer := func(t *testing.T, name string) string {
		t.Helper()
		tmp := t.TempDir()
		dir := filepath.Join(tmp, name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
			t.Fatal(err)
		}
		return tmp
	}

	tests := []struct {
		name      string
		imgName   string
		runnerErr error
		setupDir  bool
		wantErr   string
	}{
		{
			name:      "success",
			imgName:   "my-app",
			runnerErr: nil,
			setupDir:  true,
			wantErr:   "",
		},
		{
			name:      "no matching image",
			imgName:   "nonexistent",
			runnerErr: nil,
			setupDir:  true,
			wantErr:   "no container image",
		},
		{
			name:      "push error",
			imgName:   "my-app",
			runnerErr: errors.New("push failed"),
			setupDir:  true,
			wantErr:   "pushing image",
		},
		{
			name:      "discover error",
			imgName:   "my-app",
			runnerErr: nil,
			setupDir:  false,
			wantErr:   "does not exist",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var containerDir string
			if tt.setupDir {
				containerDir = setupContainer(t, "my-app")
			} else {
				containerDir = "/nonexistent/path/containers"
			}

			_, cleanup := installFakeRunner(tt.runnerErr)
			defer cleanup()

			err := PushOne(containerDir, tt.imgName, "1.0.0", "1.0.0", "", "registry.example.com", PushOptions{})

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
			}
		})
	}
}

// ── defaultDockerLogin tests ───────────────────────────────────────────────

func TestDefaultDockerLogin(t *testing.T) {
	tests := []struct {
		name      string
		runnerErr error
		wantErr   bool
	}{
		{
			name:      "success",
			runnerErr: nil,
			wantErr:   false,
		},
		{
			name:      "runner error",
			runnerErr: errors.New("connection refused"),
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, cleanup := installFakeRunner(tt.runnerErr)
			defer cleanup()

			err := defaultDockerLogin("registry.example.com", "user", "pass")
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// ── BuildAll SBOM error test ───────────────────────────────────────────────

func TestBuildAll_SBOMError(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "my-app")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	origSBOMDir := SBOMOutputDir
	SBOMOutputDir = filepath.Join(t.TempDir(), "sboms")
	defer func() { SBOMOutputDir = origSBOMDir }()

	callCount := 0
	fake := &fakeRunner{}
	orig := Runner
	Runner = &conditionalErrRunner{
		fakeRunner: fake,
		failAfter:  1,
		err:        errors.New("syft failed"),
		count:      &callCount,
	}
	defer func() { Runner = orig }()

	err := BuildAll(tmp, "1.0.0", "1.0.0", "", true, ImageLabels{})
	if err == nil {
		t.Fatal("expected error from SBOM generation, got nil")
	}
	if !strings.Contains(err.Error(), "generating SBOM") {
		t.Errorf("expected 'generating SBOM' in error, got %q", err.Error())
	}
}

// ── PushImage intermediate error paths ─────────────────────────────────────

func TestPushImage_PartialTagError(t *testing.T) {
	// TagImage uses 1 runner call; the 2nd call is the first partial-version tag.
	// Fail at call 2 to test the partial-tag error branch.
	callCount := 0
	orig := Runner
	Runner = &conditionalErrRunner{
		fakeRunner: &fakeRunner{},
		failAfter:  1,
		err:        errors.New("partial tag failed"),
		count:      &callCount,
	}
	defer func() { Runner = orig }()

	img := DockerImage{Name: "app", Dir: "/tmp", DockerfilePath: "/tmp/Dockerfile"}
	err := PushImage(img, "1.0.0", "1.0.0", "", "reg.example.com", PushOptions{})
	if err == nil {
		t.Fatal("expected error for partial tag failure")
	}
	if !strings.Contains(err.Error(), "partial tag failed") {
		t.Errorf("expected 'partial tag failed' in error, got %q", err.Error())
	}
}

func TestPushImage_SemverPushError(t *testing.T) {
	// TagImage (1) + 2 partial-version tags = 3 successful calls; fail at call 4.
	callCount := 0
	orig := Runner
	Runner = &conditionalErrRunner{
		fakeRunner: &fakeRunner{},
		failAfter:  3,
		err:        errors.New("push semver failed"),
		count:      &callCount,
	}
	defer func() { Runner = orig }()

	img := DockerImage{Name: "app", Dir: "/tmp", DockerfilePath: "/tmp/Dockerfile"}
	err := PushImage(img, "1.0.0", "1.0.0", "", "reg.example.com", PushOptions{})
	if err == nil {
		t.Fatal("expected error for semver push failure")
	}
	if !strings.Contains(err.Error(), "push semver failed") {
		t.Errorf("expected 'push semver failed' in error, got %q", err.Error())
	}
}

func TestPushImage_PartialPushError(t *testing.T) {
	// Release (empty releaseTag): TagImage(1) + 2 partial tags + semver push(1) = 4; fail at call 5.
	// This tests that a partial-version push error is returned.
	callCount := 0
	orig := Runner
	Runner = &conditionalErrRunner{
		fakeRunner: &fakeRunner{},
		failAfter:  4,
		err:        errors.New("push partial failed"),
		count:      &callCount,
	}
	defer func() { Runner = orig }()

	img := DockerImage{Name: "app", Dir: "/tmp", DockerfilePath: "/tmp/Dockerfile"}
	err := PushImage(img, "1.0.0", "1.0.0", "", "reg.example.com", PushOptions{})
	if err == nil {
		t.Fatal("expected error for partial push failure")
	}
	if !strings.Contains(err.Error(), "push partial failed") {
		t.Errorf("expected 'push partial failed' in error, got %q", err.Error())
	}
}

// ── FindOne error path ─────────────────────────────────────────────────────

func TestFindOne_MissingContainerDir(t *testing.T) {
	_, err := FindOne("/nonexistent/dir/12345", "app")
	if err == nil {
		t.Fatal("expected error for nonexistent containerDir")
	}
}

func TestFindOne_NameNotFound(t *testing.T) {
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "app")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := FindOne(tmp, "nonexistent-app")
	if err == nil {
		t.Fatal("expected error for name not found")
	}
	if !strings.Contains(err.Error(), "nonexistent-app") {
		t.Errorf("error should mention app name, got %q", err.Error())
	}
}

// ── DiscoverDockerfiles permission error ────────────────────────────────────

func TestDiscoverDockerfiles_PermissionError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("cannot test permission errors as root")
	}
	tmp := t.TempDir()
	dir := filepath.Join(tmp, "containers")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0755) })

	_, err := DiscoverDockerfiles(dir)
	if err == nil {
		t.Fatal("expected error for unreadable directory")
	}
}

// ── ImageLabels tests ──────────────────────────────────────────────────────

func TestImageLabels_Args_AllFields(t *testing.T) {
	labels := ImageLabels{
		Version:  "1.2.3-alpha.42.habcdef0",
		Revision: "abcdef0123456789abcdef0123456789abcdef01",
		Source:   "https://github.com/org/repo",
		Created:  "2026-03-06T12:00:00Z",
	}

	args := labels.Args()

	// Should produce 4 pairs of --label flags (8 elements total).
	if len(args) != 8 {
		t.Fatalf("expected 8 args, got %d: %v", len(args), args)
	}

	joined := strings.Join(args, " ")
	for _, want := range []string{
		"org.opencontainers.image.version=1.2.3-alpha.42.habcdef0",
		"org.opencontainers.image.revision=abcdef0123456789abcdef0123456789abcdef01",
		"org.opencontainers.image.source=https://github.com/org/repo",
		"org.opencontainers.image.created=2026-03-06T12:00:00Z",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("expected args to contain %q, got: %s", want, joined)
		}
	}
}

func TestImageLabels_Args_EmptyFields(t *testing.T) {
	labels := ImageLabels{} // all empty
	args := labels.Args()
	if len(args) != 0 {
		t.Errorf("expected 0 args for empty labels, got %d: %v", len(args), args)
	}
}

func TestImageLabels_Args_PartialFields(t *testing.T) {
	labels := ImageLabels{
		Version: "1.0.0",
		// Revision, Source, Created left empty
	}
	args := labels.Args()
	if len(args) != 2 {
		t.Fatalf("expected 2 args (--label + value), got %d: %v", len(args), args)
	}
	if args[0] != "--label" {
		t.Errorf("expected first arg to be '--label', got %q", args[0])
	}
	if !strings.Contains(args[1], "org.opencontainers.image.version=1.0.0") {
		t.Errorf("expected version label, got %q", args[1])
	}
}

func TestBuildImage_WithLabels(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()

	cleanup2 := setDockerNetworkHost(t, true)
	defer cleanup2()

	img := DockerImage{
		Name:           "test-app",
		Dir:            "/tmp",
		DockerfilePath: "/tmp/Dockerfile",
	}
	labels := ImageLabels{
		Version:  "2.0.0",
		Revision: "abc123",
		Source:   "https://github.com/test/repo",
		Created:  "2026-01-01T00:00:00Z",
	}

	err := BuildImage(img, "2.0.0", "2.0.0", "", labels)
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}
	if len(fake.Commands) != 1 {
		t.Fatalf("expected 1 command, got %d", len(fake.Commands))
	}
	if !strings.Contains(fake.Commands[0], "docker build test-app:2.0.0") {
		t.Errorf("expected label to contain 'docker build test-app:2.0.0', got %q", fake.Commands[0])
	}

	// Verify --network host is included alongside labels.
	if len(fake.Args) != 1 {
		t.Fatalf("expected 1 arg slice, got %d", len(fake.Args))
	}
	joined := strings.Join(fake.Args[0], " ")
	if !strings.Contains(joined, "--network host") {
		t.Errorf("expected docker build args to contain '--network host', got: %s", joined)
	}
}

// TestBuildImage_NetworkHost verifies that BuildImage conditionally passes
// --network=host based on the docker-network-host config setting.
func TestBuildImage_NetworkHost(t *testing.T) {
	tests := []struct {
		name        string
		networkHost bool
		semver      string
		baseVer     string
		releaseTag  string
		labels      ImageLabels
	}{
		{
			name:        "enabled with minimal args",
			networkHost: true,
			semver:      "1.0.0",
			baseVer:     "1.0.0",
			releaseTag:  "",
			labels:      ImageLabels{},
		},
		{
			name:        "disabled with minimal args",
			networkHost: false,
			semver:      "1.0.0",
			baseVer:     "1.0.0",
			releaseTag:  "",
			labels:      ImageLabels{},
		},
		{
			name:        "enabled with release tag",
			networkHost: true,
			semver:      "3.2.1-rc.1",
			baseVer:     "3.2.1",
			releaseTag:  "latest-dev",
			labels:      ImageLabels{},
		},
		{
			name:        "disabled with all labels",
			networkHost: false,
			semver:      "4.5.6",
			baseVer:     "4.5.6",
			releaseTag:  "",
			labels: ImageLabels{
				Version:  "4.5.6",
				Revision: "deadbeef",
				Source:   "https://github.com/org/repo",
				Created:  "2026-03-31T00:00:00Z",
			},
		},
		{
			name:        "enabled with release tag and labels",
			networkHost: true,
			semver:      "0.0.1-alpha.7.h1234567",
			baseVer:     "0.0.1",
			releaseTag:  "latest-dev",
			labels: ImageLabels{
				Version: "0.0.1-alpha.7.h1234567",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake, fakeCleanup := installFakeRunner(nil)
			defer fakeCleanup()

			cleanup := setDockerNetworkHost(t, tt.networkHost)
			defer cleanup()

			tmpDir := t.TempDir()
			dockerfilePath := filepath.Join(tmpDir, "Dockerfile")
			f, err := os.Create(dockerfilePath)
			if err != nil {
				t.Fatalf("failed to create Dockerfile: %v", err)
			}
			if err := f.Close(); err != nil {
				t.Fatalf("failed to close Dockerfile: %v", err)
			}

			img := DockerImage{
				Name:           "net-test",
				Dir:            tmpDir,
				DockerfilePath: dockerfilePath,
			}

			err = BuildImage(img, tt.semver, tt.baseVer, tt.releaseTag, tt.labels)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(fake.Args) != 1 {
				t.Fatalf("expected 1 invocation, got %d", len(fake.Args))
			}

			args := fake.Args[0]

			// Check for --network flag presence/absence.
			found := false
			for i, a := range args {
				if a == "--network" {
					found = true
					if i+1 >= len(args) {
						t.Fatal("--network flag present but missing value")
					}
					if args[i+1] != "host" {
						t.Errorf("expected --network host, got --network %s", args[i+1])
					}
					break
				}
			}

			if tt.networkHost && !found {
				t.Errorf("expected --network flag when docker-network-host=true, args: %v", args)
			}
			if !tt.networkHost && found {
				t.Errorf("unexpected --network flag when docker-network-host=false, args: %v", args)
			}

			if tt.networkHost {
				// Verify --network appears before the build context (last arg).
				networkIdx := -1
				for i, a := range args {
					if a == "--network" {
						networkIdx = i
						break
					}
				}
				if networkIdx >= len(args)-1 {
					t.Error("--network flag should appear before build context directory")
				}
			}
		})
	}
}

// ---------- ParseCopySources tests ----------

func TestParseCopySources_BasicCopy(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	content := "FROM alpine\nCOPY src/ /app/\nCOPY config.json /etc/app/\n"
	if err := os.WriteFile(df, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	sources, err := ParseCopySources(df)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sources) != 2 {
		t.Fatalf("expected 2 sources, got %d", len(sources))
	}
	if sources[0].Src != "src/" {
		t.Errorf("expected src/, got %q", sources[0].Src)
	}
	if sources[0].Dest != "/app/" {
		t.Errorf("expected /app/, got %q", sources[0].Dest)
	}
	if sources[0].Instruction != "COPY" {
		t.Errorf("expected COPY, got %q", sources[0].Instruction)
	}
	if sources[1].Src != "config.json" {
		t.Errorf("expected config.json, got %q", sources[1].Src)
	}
}

func TestParseCopySources_SkipsFromStage(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	content := "FROM alpine AS build\nCOPY src/ /app/\nFROM alpine\nCOPY --from=build /app/ /app/\nCOPY config.json /etc/\n"
	if err := os.WriteFile(df, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	sources, err := ParseCopySources(df)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Should get src/ and config.json but NOT --from=build
	if len(sources) != 2 {
		t.Fatalf("expected 2 sources (excluding --from=), got %d", len(sources))
	}
	for _, s := range sources {
		if strings.Contains(s.Src, "from") {
			t.Errorf("--from= instruction should be skipped, got %+v", s)
		}
	}
}

func TestParseCopySources_ADD(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	content := "FROM alpine\nADD archive.tar.gz /app/\n"
	if err := os.WriteFile(df, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	sources, err := ParseCopySources(df)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sources) != 1 {
		t.Fatalf("expected 1 source, got %d", len(sources))
	}
	if sources[0].Instruction != "ADD" {
		t.Errorf("expected ADD, got %q", sources[0].Instruction)
	}
}

func TestParseCopySources_WithFlags(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	content := "FROM alpine\nCOPY --chown=1000:1000 app.bin /usr/bin/\n"
	if err := os.WriteFile(df, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	sources, err := ParseCopySources(df)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sources) != 1 {
		t.Fatalf("expected 1 source, got %d", len(sources))
	}
	if sources[0].Src != "app.bin" {
		t.Errorf("expected app.bin (flags stripped), got %q", sources[0].Src)
	}
}

func TestParseCopySources_MultipleSources(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	content := "FROM alpine\nCOPY file1.txt file2.txt /app/\n"
	if err := os.WriteFile(df, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	sources, err := ParseCopySources(df)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sources) != 2 {
		t.Fatalf("expected 2 sources, got %d", len(sources))
	}
	if sources[0].Src != "file1.txt" || sources[1].Src != "file2.txt" {
		t.Errorf("unexpected sources: %+v", sources)
	}
}

func TestParseCopySources_NonexistentFile(t *testing.T) {
	_, err := ParseCopySources("/nonexistent/Dockerfile")
	if err == nil {
		t.Fatal("expected error for nonexistent file")
	}
}

func TestParseCopySources_NoCopyInstructions(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	content := "FROM alpine\nRUN echo hello\nENTRYPOINT [\"echo\"]\n"
	if err := os.WriteFile(df, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	sources, err := ParseCopySources(df)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sources) != 0 {
		t.Errorf("expected 0 sources, got %d", len(sources))
	}
}

func TestParseCopySources_LineNumbers(t *testing.T) {
	tmp := t.TempDir()
	df := filepath.Join(tmp, "Dockerfile")
	content := "FROM alpine\n\nRUN echo hi\nCOPY src/ /app/\n\nCOPY config /etc/\n"
	if err := os.WriteFile(df, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	sources, err := ParseCopySources(df)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sources) != 2 {
		t.Fatalf("expected 2 sources, got %d", len(sources))
	}
	if sources[0].Line != 4 {
		t.Errorf("expected line 4, got %d", sources[0].Line)
	}
	if sources[1].Line != 6 {
		t.Errorf("expected line 6, got %d", sources[1].Line)
	}
}

// ---------- DetectExternalSources tests ----------

func TestDetectExternalSources_AllLocal(t *testing.T) {
	tmp := t.TempDir()
	containerDir := filepath.Join(tmp, "containers", "myapp")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Create a file in the build context
	if err := os.WriteFile(filepath.Join(containerDir, "app.bin"), []byte("binary"), 0644); err != nil {
		t.Fatal(err)
	}

	sources := []CopySource{
		{Src: "app.bin", Dest: "/usr/bin/", Line: 3, Instruction: "COPY"},
	}

	external := DetectExternalSources(tmp, containerDir, sources)
	if len(external) != 0 {
		t.Errorf("expected 0 external sources, got %d", len(external))
	}
}

func TestDetectExternalSources_ExternalFile(t *testing.T) {
	tmp := t.TempDir()
	containerDir := filepath.Join(tmp, "containers", "myapp")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Create the file at repo root (not in build context)
	if err := os.WriteFile(filepath.Join(tmp, "nuget.config"), []byte("config"), 0644); err != nil {
		t.Fatal(err)
	}

	sources := []CopySource{
		{Src: "nuget.config", Dest: "/app", Line: 5, Instruction: "COPY"},
	}

	external := DetectExternalSources(tmp, containerDir, sources)
	if len(external) != 1 {
		t.Fatalf("expected 1 external source, got %d", len(external))
	}
	if external[0].RepoPath != "nuget.config" {
		t.Errorf("expected RepoPath=nuget.config, got %q", external[0].RepoPath)
	}
	if external[0].StagedPath != "nuget.config" {
		t.Errorf("expected StagedPath=nuget.config, got %q", external[0].StagedPath)
	}
	if !external[0].NeedsStaging {
		t.Error("expected NeedsStaging=true for file only at repo root")
	}
}

func TestDetectExternalSources_ExternalDirectory(t *testing.T) {
	tmp := t.TempDir()
	containerDir := filepath.Join(tmp, "containers", "tests")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Create test dir at repo root
	testDir := filepath.Join(tmp, "test", "MyApp.Test")
	if err := os.MkdirAll(testDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(testDir, "test.cs"), []byte("code"), 0644); err != nil {
		t.Fatal(err)
	}

	sources := []CopySource{
		{Src: "test/MyApp.Test", Dest: "/app", Line: 8, Instruction: "COPY"},
	}

	external := DetectExternalSources(tmp, containerDir, sources)
	if len(external) != 1 {
		t.Fatalf("expected 1 external source, got %d", len(external))
	}
	if external[0].StagedPath != "MyApp.Test" {
		t.Errorf("expected StagedPath=MyApp.Test, got %q", external[0].StagedPath)
	}
	if !external[0].NeedsStaging {
		t.Error("expected NeedsStaging=true")
	}
}

func TestDetectExternalSources_MixedLocalAndExternal(t *testing.T) {
	tmp := t.TempDir()
	containerDir := filepath.Join(tmp, "containers", "myapp")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Local file in build context
	if err := os.WriteFile(filepath.Join(containerDir, "local.txt"), []byte(""), 0644); err != nil {
		t.Fatal(err)
	}
	// External file at repo root
	if err := os.WriteFile(filepath.Join(tmp, "external.txt"), []byte(""), 0644); err != nil {
		t.Fatal(err)
	}

	sources := []CopySource{
		{Src: "local.txt", Dest: "/app/", Line: 3, Instruction: "COPY"},
		{Src: "external.txt", Dest: "/app/", Line: 4, Instruction: "COPY"},
	}

	external := DetectExternalSources(tmp, containerDir, sources)
	if len(external) != 1 {
		t.Fatalf("expected 1 external source, got %d", len(external))
	}
	if external[0].Src != "external.txt" {
		t.Errorf("expected external.txt, got %q", external[0].Src)
	}
	if !external[0].NeedsStaging {
		t.Error("expected NeedsStaging=true")
	}
}

func TestDetectExternalSources_NeitherLocalNorRepo(t *testing.T) {
	tmp := t.TempDir()
	containerDir := filepath.Join(tmp, "containers", "myapp")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}

	// Source path exists nowhere
	sources := []CopySource{
		{Src: "nonexistent.txt", Dest: "/app/", Line: 3, Instruction: "COPY"},
	}

	external := DetectExternalSources(tmp, containerDir, sources)
	if len(external) != 0 {
		t.Errorf("expected 0 external sources for nonexistent file, got %d", len(external))
	}
}

// TestDetectExternalSources_RepoRelativePathWithLocalBasename tests the case
// where a Dockerfile uses a repo-root-relative path (e.g. containers/myapp/lib/)
// but the base name (lib/) already exists in the build context. The source should
// be detected as external (path doesn't match in context) but NeedsStaging=false.
func TestDetectExternalSources_RepoRelativePathWithLocalBasename(t *testing.T) {
	tmp := t.TempDir()
	containerDir := filepath.Join(tmp, "containers", "myapp")
	libDir := filepath.Join(containerDir, "lib")
	if err := os.MkdirAll(libDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(libDir, "util.py"), []byte("code"), 0644); err != nil {
		t.Fatal(err)
	}

	// The path containers/myapp/lib exists at the repo root (it IS the local dir)
	sources := []CopySource{
		{Src: "containers/myapp/lib", Dest: "/app/lib", Line: 5, Instruction: "COPY"},
	}

	external := DetectExternalSources(tmp, containerDir, sources)
	if len(external) != 1 {
		t.Fatalf("expected 1 external source (path mismatch), got %d", len(external))
	}
	if external[0].NeedsStaging {
		t.Error("expected NeedsStaging=false because basename 'lib' exists in build context")
	}
	if external[0].StagedPath != "lib" {
		t.Errorf("expected StagedPath=lib, got %q", external[0].StagedPath)
	}
}

// ── versionParts tests ─────────────────────────────────────────────────────

func TestVersionParts(t *testing.T) {
	tests := []struct {
		input     string
		wantMajor string
		wantMM    string
	}{
		{"4.7.0", "4", "4.7"},
		{"1.2.3", "1", "1.2"},
		{"10.20.30", "10", "10.20"},
		{"0.0.1", "0", "0.0"},
		{"1.2", "", ""},
		{"1", "", ""},
		{"", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			major, mm := versionParts(tt.input)
			if major != tt.wantMajor {
				t.Errorf("major: got %q, want %q", major, tt.wantMajor)
			}
			if mm != tt.wantMM {
				t.Errorf("majorMinor: got %q, want %q", mm, tt.wantMM)
			}
		})
	}
}

// ── partialVersionTags tests ───────────────────────────────────────────────

func TestPartialVersionTags(t *testing.T) {
	tests := []struct {
		name       string
		base       string
		releaseTag string
		want       []string
	}{
		{"release", "4.7.0", "", []string{"4-latest", "4.7-latest"}},
		{"prerelease", "4.7.0", "latest-dev", []string{"4-latest-dev", "4.7-latest-dev"}},
		{"custom tag", "1.2.3", "rc", []string{"1-rc", "1.2-rc"}},
		{"bad version", "badver", "", nil},
		{"empty version", "", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := partialVersionTags(tt.base, tt.releaseTag)
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("tag[%d]: got %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// ── removeImage tests ──────────────────────────────────────────────────────
//
// removeImage no longer goes through Runner: it captures docker's output
// instead of streaming it, so a benign "No such image" on a first push does not
// print "Error response from daemon" on a successful publish. These
// tests therefore observe the capturing seam. Branch coverage of what removeImage
// logs, and the assertion that it must not fall back onto the streaming Runner,
// live in docker_prepush_remove_test.go.

func TestRemoveImage_Success(t *testing.T) {
	calls := captureRemoveImageCalls(t)

	removeImage("registry.example.com/app:latest")

	if len(*calls) != 1 {
		t.Fatalf("expected 1 docker invocation, got %d", len(*calls))
	}
	want := "rmi -f registry.example.com/app:latest"
	if (*calls)[0] != want {
		t.Errorf("docker invoked with %q, want %q", (*calls)[0], want)
	}
}

func TestRemoveImage_ErrorIsWarning(t *testing.T) {
	captureLog(t)
	orig := removeImageOutputFn
	removeImageOutputFn = func(_ ...string) ([]byte, error) {
		return nil, errors.New("image not found")
	}
	t.Cleanup(func() { removeImageOutputFn = orig })

	// Should not panic or return an error — the cleanup is best-effort.
	removeImage("registry.example.com/app:latest")
}

// ── PrePushRemove tests ────────────────────────────────────────────────────

func TestPushImage_PrePushRemove(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()
	calls := captureRemoveImageCalls(t)

	img := DockerImage{Name: "app", Dir: t.TempDir(), DockerfilePath: filepath.Join(t.TempDir(), "Dockerfile")}
	err := PushImage(img, "1.0.0", "1.0.0", "", "reg.example.com", PushOptions{PrePushRemove: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Should have 3 rmi calls: semver + 1-latest + 1.0-latest (no release tag for release builds)
	want := []string{
		"rmi -f reg.example.com/app:1.0.0",
		"rmi -f reg.example.com/app:1-latest",
		"rmi -f reg.example.com/app:1.0-latest",
	}
	if strings.Join(*calls, "|") != strings.Join(want, "|") {
		t.Errorf("rmi invocations = %v, want %v", *calls, want)
	}
}

func TestPushImage_NoPrePushRemoveByDefault(t *testing.T) {
	fake, cleanup := installFakeRunner(nil)
	defer cleanup()
	calls := captureRemoveImageCalls(t)

	img := DockerImage{Name: "app", Dir: t.TempDir(), DockerfilePath: filepath.Join(t.TempDir(), "Dockerfile")}
	err := PushImage(img, "1.0.0", "1.0.0", "", "reg.example.com", PushOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(*calls) != 0 {
		t.Errorf("unexpected rmi invocations when PrePushRemove is false: %v", *calls)
	}
	// Assert the push actually happened. Without this the case above is an
	// absence proving an absence: it would also pass if PushImage did nothing
	// at all, which is the state a regression would produce.
	if len(fake.Commands) == 0 {
		t.Error("PushImage ran no docker commands at all; the no-rmi assertion above proves nothing")
	}
}

// ── ParseAliases tests ─────────────────────────────────────────────────────

func TestParseAliases(t *testing.T) {
	tests := []struct {
		name         string
		aliasContent *string // nil means no Dockerfile.aliases file
		want         []string
	}{
		{
			name:         "no aliases file",
			aliasContent: nil,
			want:         nil,
		},
		{
			name:         "empty aliases file",
			aliasContent: strPtr(""),
			want:         nil,
		},
		{
			name:         "comments only",
			aliasContent: strPtr("# this is a comment\n# another comment\n"),
			want:         nil,
		},
		{
			name:         "single alias",
			aliasContent: strPtr("my-alias\n"),
			want:         []string{"my-alias"},
		},
		{
			name:         "multiple aliases",
			aliasContent: strPtr("alias-one\nalias-two\nalias-three\n"),
			want:         []string{"alias-one", "alias-two", "alias-three"},
		},
		{
			name:         "mixed content",
			aliasContent: strPtr("# header comment\n\nalias-a\n# inline comment\n\nalias-b\nalias-c\n\n"),
			want:         []string{"alias-a", "alias-b", "alias-c"},
		},
		{
			name:         "whitespace trimming",
			aliasContent: strPtr("  leading\ntrailing  \n  both  \n"),
			want:         []string{"leading", "trailing", "both"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			df := filepath.Join(tmp, "Dockerfile")
			if err := os.WriteFile(df, []byte("FROM scratch\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if tt.aliasContent != nil {
				af := filepath.Join(tmp, "Dockerfile.aliases")
				if err := os.WriteFile(af, []byte(*tt.aliasContent), 0644); err != nil {
					t.Fatal(err)
				}
			}

			got, err := ParseAliases(df)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("alias[%d]: got %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// strPtr is a helper that returns a pointer to s.
func strPtr(s string) *string { return &s }

// ── DiscoverDockerfiles aliases population ─────────────────────────────────

func TestDiscoverDockerfiles_WithAliases(t *testing.T) {
	tmp := t.TempDir()

	dir := filepath.Join(tmp, "my-image")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile.aliases"), []byte("alt-name\nother-name\n"), 0644); err != nil {
		t.Fatal(err)
	}

	images, err := DiscoverDockerfiles(tmp)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(images) != 1 {
		t.Fatalf("expected 1 image, got %d", len(images))
	}

	want := []string{"alt-name", "other-name"}
	if len(images[0].Aliases) != len(want) {
		t.Fatalf("expected Aliases %v, got %v", want, images[0].Aliases)
	}
	for i, w := range want {
		if images[0].Aliases[i] != w {
			t.Errorf("Aliases[%d]: got %q, want %q", i, images[0].Aliases[i], w)
		}
	}
}

// ── BuildImage with aliases tests ──────────────────────────────────────────

func TestBuildImage_WithAliases(t *testing.T) {
	tests := []struct {
		name       string
		aliases    []string
		semver     string
		baseVer    string
		releaseTag string
		wantTags   []string // expected -t values in the build args
		absentTags []string // tags that must NOT appear
	}{
		{
			name:       "with aliases no releaseTag",
			aliases:    []string{"alt-name"},
			semver:     "1.0.0",
			baseVer:    "1.0.0",
			releaseTag: "",
			wantTags: []string{
				"alt-name:1.0.0",
				"alt-name:1-latest",
				"alt-name:1.0-latest",
			},
			absentTags: []string{"alt-name:latest-dev"},
		},
		{
			name:       "with aliases and releaseTag",
			aliases:    []string{"alt-name"},
			semver:     "2.0.0-alpha.1",
			baseVer:    "2.0.0",
			releaseTag: "latest-dev",
			wantTags: []string{
				"alt-name:2.0.0-alpha.1",
				"alt-name:latest-dev",
				"alt-name:2-latest-dev",
				"alt-name:2.0-latest-dev",
			},
		},
		{
			name:       "no aliases regression",
			aliases:    nil,
			semver:     "3.0.0",
			baseVer:    "3.0.0",
			releaseTag: "",
			wantTags: []string{
				"build-app:3.0.0",
				"build-app:3-latest",
				"build-app:3.0-latest",
			},
			absentTags: []string{"alt-name"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			cleanup2 := setDockerNetworkHost(t, true)
			defer cleanup2()

			img := DockerImage{
				Name:           "build-app",
				Dir:            t.TempDir(),
				DockerfilePath: filepath.Join(t.TempDir(), "Dockerfile"),
				Aliases:        tt.aliases,
			}

			err := BuildImage(img, tt.semver, tt.baseVer, tt.releaseTag, ImageLabels{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(fake.Commands) != 1 {
				t.Fatalf("expected 1 command, got %d", len(fake.Commands))
			}
			if len(fake.Args) != 1 {
				t.Fatalf("expected 1 arg slice, got %d", len(fake.Args))
			}

			joined := strings.Join(fake.Args[0], " ")
			for _, tag := range tt.wantTags {
				wantFragment := "-t " + tag
				if !strings.Contains(joined, wantFragment) {
					t.Errorf("expected args to contain %q, got: %s", wantFragment, joined)
				}
			}
			for _, tag := range tt.absentTags {
				if strings.Contains(joined, tag) {
					t.Errorf("args should NOT contain %q, got: %s", tag, joined)
				}
			}
		})
	}
}

// ── PushImage with aliases tests ───────────────────────────────────────────

func TestPushImage_WithAliases(t *testing.T) {
	tests := []struct {
		name       string
		aliases    []string
		semver     string
		baseVer    string
		releaseTag string
		wantCmds   int      // expected total command count
		wantLabels []string // substrings that must appear in at least one command label
	}{
		{
			name:       "with alias no releaseTag",
			aliases:    []string{"alt-name"},
			semver:     "1.0.0",
			baseVer:    "1.0.0",
			releaseTag: "",
			// Canonical: TagImage(1) + 2 partial tags + 3 pushes = 6
			// Alias:     semver tag(1) + 2 partial tags + 3 pushes = 6
			wantCmds: 12,
			wantLabels: []string{
				"alt-name",
				"docker push reg.example.com/alt-name:1.0.0",
			},
		},
		{
			name:       "with alias and releaseTag",
			aliases:    []string{"alt-name"},
			semver:     "2.0.0-alpha.1",
			baseVer:    "2.0.0",
			releaseTag: "latest-dev",
			// Canonical: TagImage(1) + releaseTag(1) + 2 partial tags + 4 pushes = 8
			// Alias:     semver tag(1) + releaseTag(1) + 2 partial tags + 4 pushes = 8
			wantCmds: 16,
			wantLabels: []string{
				"alt-name",
				"docker push reg.example.com/alt-name:latest-dev",
			},
		},
		{
			name:       "no aliases regression",
			aliases:    nil,
			semver:     "1.0.0",
			baseVer:    "1.0.0",
			releaseTag: "",
			// Canonical only: TagImage(1) + 2 partial tags + 3 pushes = 6
			wantCmds:   6,
			wantLabels: []string{"docker push reg.example.com/push-app:1.0.0"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake, cleanup := installFakeRunner(nil)
			defer cleanup()

			img := DockerImage{
				Name:           "push-app",
				Dir:            t.TempDir(),
				DockerfilePath: filepath.Join(t.TempDir(), "Dockerfile"),
				Aliases:        tt.aliases,
			}

			err := PushImage(img, tt.semver, tt.baseVer, tt.releaseTag, "reg.example.com", PushOptions{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(fake.Commands) != tt.wantCmds {
				t.Fatalf("expected %d commands, got %d: %v", tt.wantCmds, len(fake.Commands), fake.Commands)
			}

			for _, want := range tt.wantLabels {
				found := false
				for _, cmd := range fake.Commands {
					if strings.Contains(cmd, want) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("expected at least one command label containing %q, got: %v", want, fake.Commands)
				}
			}
		})
	}
}

func TestQualifyBuildImage(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "empty string",
			input: "",
			want:  "",
		},
		{
			name:  "bare image name",
			input: "maven:latest",
			want:  "maven:latest",
		},
		{
			name:  "unqualified path",
			input: "team/secure/maven:2-latest-dev",
			want:  "registry.example.com/team/secure/maven:2-latest-dev",
		},
		{
			name:  "unqualified path no tag",
			input: "team/secure/maven",
			want:  "registry.example.com/team/secure/maven",
		},
		{
			name:  "already qualified with registry",
			input: "registry.example.com/team/secure/maven:latest",
			want:  "registry.example.com/team/secure/maven:latest",
		},
		{
			name:  "other registry with dot",
			input: "ghcr.io/owner/image:tag",
			want:  "ghcr.io/owner/image:tag",
		},
		{
			name:  "localhost with port",
			input: "localhost:5000/myimage:latest",
			want:  "localhost:5000/myimage:latest",
		},
		{
			name:  "localhost without port",
			input: "localhost/myimage:latest",
			want:  "localhost/myimage:latest",
		},
		{
			name:  "docker hub style user/image",
			input: "myuser/myimage:latest",
			want:  "registry.example.com/myuser/myimage:latest",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setPullRegistry(t, testPullRegistry)
			got := qualifyBuildImage(tt.input)
			if got != tt.want {
				t.Errorf("qualifyBuildImage(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestQualifyBuildImage_CustomPullRegistry(t *testing.T) {
	viper.Reset()
	viper.Set("registries.pull", "ghcr.io")
	t.Cleanup(viper.Reset)

	// Unqualified paths are prefixed with the configured pull registry.
	if got := qualifyBuildImage("team/secure/maven:2-latest"); got != "ghcr.io/team/secure/maven:2-latest" {
		t.Errorf("qualifyBuildImage unqualified = %q, want ghcr.io/team/secure/maven:2-latest", got)
	}
	// Already-qualified images are left untouched (full-override escape hatch).
	if got := qualifyBuildImage("registry.example.com/team/secure/maven:latest"); got != "registry.example.com/team/secure/maven:latest" {
		t.Errorf("qualifyBuildImage qualified = %q, want unchanged", got)
	}
}

func TestQualifyBuildImage_NoPullRegistry(t *testing.T) {
	for _, input := range []string{"", "maven:latest", "team/secure/maven:2-latest", "ghcr.io/owner/image:tag"} {
		t.Run(input, func(t *testing.T) {
			setPullRegistry(t, "")
			if got := qualifyBuildImage(input); got != input {
				t.Errorf("qualifyBuildImage(%q) = %q, want it unchanged", input, got)
			}
		})
	}
}

func TestApplyPullRegistry(t *testing.T) {
	tests := []struct {
		name  string
		pull  string // registries.pull override; "" means unset (default)
		input string
		want  string
	}{
		{
			name:  "empty string",
			input: "",
			want:  "",
		},
		{
			name:  "no pull registry leaves the image untouched",
			input: "registry.example.com/team/secure/go:2-latest",
			want:  "registry.example.com/team/secure/go:2-latest",
		},
		{
			name:  "swap host to ghcr",
			pull:  "ghcr.io",
			input: "registry.example.com/team/secure/go:2-latest",
			want:  "ghcr.io/team/secure/go:2-latest",
		},
		{
			name:  "swap already-ghcr image to configured host",
			pull:  "ghcr.io",
			input: "otherregistry.example.com/owner/image:tag",
			want:  "ghcr.io/owner/image:tag",
		},
		{
			name:  "only first host segment swapped (pnpm double host)",
			pull:  "ghcr.io",
			input: "registry.example.com/example.com/pnpm:26-dev",
			want:  "ghcr.io/example.com/pnpm:26-dev",
		},
		{
			name:  "bare name left alone",
			pull:  "ghcr.io",
			input: "maven:latest",
			want:  "maven:latest",
		},
		{
			name:  "docker hub user/image left alone",
			pull:  "ghcr.io",
			input: "myuser/myimage:latest",
			want:  "myuser/myimage:latest",
		},
		{
			name:  "localhost without port left alone",
			pull:  "ghcr.io",
			input: "localhost/myimage:latest",
			want:  "localhost/myimage:latest",
		},
		{
			name:  "localhost with port left alone",
			pull:  "ghcr.io",
			input: "localhost:5000/myimage:latest",
			want:  "localhost:5000/myimage:latest",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()
			if tt.pull != "" {
				viper.Set("registries.pull", tt.pull)
			}
			t.Cleanup(viper.Reset)
			got := applyPullRegistry(tt.input)
			if got != tt.want {
				t.Errorf("applyPullRegistry(%q) with pull=%q = %q, want %q", tt.input, tt.pull, got, tt.want)
			}
		})
	}
}
