package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------- InjectDependsOnLabels tests ----------

func TestInjectDependsOnLabelsUpdatesExisting(t *testing.T) {
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "images", "runner")
	mkdirs(t, containerDir)
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	if err := os.WriteFile(dockerfile, []byte("FROM alpine\nLABEL golem.depends-on=\"old\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	mapping := ArtifactMapping{"runner": {"api", "worker"}}
	if err := InjectDependsOnLabels(dir, []string{"runner"}, mapping); err != nil {
		t.Fatal(err)
	}
	content := readFileStr(t, dockerfile)
	assertContains(t, content, `LABEL golem.depends-on="api,worker"`)
}

func TestInjectDependsOnLabelsSkipsMissing(t *testing.T) {
	dir := t.TempDir()
	mapping := ArtifactMapping{"runner": {"api"}}
	// No Dockerfile exists — should not error
	if err := InjectDependsOnLabels(dir, []string{"runner"}, mapping); err != nil {
		t.Fatal(err)
	}
}

func TestInjectDependsOnLabelsInsertNew(t *testing.T) {
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "images", "runner")
	mkdirs(t, containerDir)
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	content := "FROM alpine\nRUN echo hello\n"
	if err := os.WriteFile(dockerfile, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	mapping := ArtifactMapping{"runner": {"api"}}
	if err := InjectDependsOnLabels(dir, []string{"runner"}, mapping); err != nil {
		t.Fatal(err)
	}
	result := readFileStr(t, dockerfile)
	assertContains(t, result, `LABEL golem.depends-on="api"`)
}

func TestInjectDependsOnLabelsWithVersionLabel(t *testing.T) {
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "images", "svc")
	mkdirs(t, containerDir)
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	content := "FROM alpine\nRUN echo hello\n# Version label\nARG version=latest\nLABEL version=$version\n"
	if err := os.WriteFile(dockerfile, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	mapping := ArtifactMapping{"svc": {"api", "worker"}}
	if err := InjectDependsOnLabels(dir, []string{"svc"}, mapping); err != nil {
		t.Fatal(err)
	}
	result := readFileStr(t, dockerfile)
	assertContains(t, result, `LABEL golem.depends-on="api,worker"`)
	assertContains(t, result, "LABEL version=")
}

func TestInjectDependsOnLabelsEmptyDeps(t *testing.T) {
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "images", "svc")
	mkdirs(t, containerDir)
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	if err := os.WriteFile(dockerfile, []byte("FROM alpine\n"), 0644); err != nil {
		t.Fatal(err)
	}
	mapping := ArtifactMapping{}
	if err := InjectDependsOnLabels(dir, []string{"svc"}, mapping); err != nil {
		t.Fatal(err)
	}
	result := readFileStr(t, dockerfile)
	assertContains(t, result, `LABEL golem.depends-on=""`)
}

func TestInjectDependsOnLabelsWithCommentBeforeVersion(t *testing.T) {
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "images", "svc")
	mkdirs(t, containerDir)
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	content := "FROM alpine\nRUN echo hello\n# Version label for tracking\nARG version=latest\nLABEL version=$version\n"
	if err := os.WriteFile(dockerfile, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	mapping := ArtifactMapping{"svc": {"api"}}
	if err := InjectDependsOnLabels(dir, []string{"svc"}, mapping); err != nil {
		t.Fatal(err)
	}
	result := readFileStr(t, dockerfile)
	assertContains(t, result, `LABEL golem.depends-on="api"`)
	// The depends-on label should come before the version comment block
	depIdx := strings.Index(result, "golem.depends-on")
	verIdx := strings.Index(result, "# Version label")
	if depIdx > verIdx {
		t.Error("expected depends-on label to be inserted before version comment block")
	}
}

func TestInjectDependsOnLabelsWriteError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("chmod does not constrain uid 0, so this permission-based failure cannot be produced")
	}
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "images", "svc")
	mkdirs(t, containerDir)
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	if err := os.WriteFile(dockerfile, []byte("FROM alpine\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// Make file read-only after writing
	if err := os.Chmod(dockerfile, 0444); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dockerfile, 0644) }()

	mapping := ArtifactMapping{"svc": {"api"}}
	err := InjectDependsOnLabels(dir, []string{"svc"}, mapping)
	if err == nil {
		t.Fatal("expected an error when the Dockerfile cannot be written")
	}
}

func TestInjectDependsOnLabelsUpdateExisting(t *testing.T) {
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "images", "svc")
	mkdirs(t, containerDir)
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	content := "FROM alpine\nLABEL golem.depends-on=\"old\"\nRUN echo hello\n"
	if err := os.WriteFile(dockerfile, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	mapping := ArtifactMapping{"svc": {"new-dep"}}
	if err := InjectDependsOnLabels(dir, []string{"svc"}, mapping); err != nil {
		t.Fatal(err)
	}
	result := readFileStr(t, dockerfile)
	assertContains(t, result, `LABEL golem.depends-on="new-dep"`)
	if strings.Contains(result, "old") {
		t.Error("expected old depends-on value to be replaced")
	}
}

func TestInjectDependsOnLabelsReadError(t *testing.T) {
	dir := t.TempDir()
	containerDir := filepath.Join(dir, "images", "svc")
	mkdirs(t, containerDir)
	// A directory named Dockerfile exists but cannot be read (EISDIR) for
	// every uid, unlike a mode-0000 file, which root reads anyway.
	mkdirs(t, filepath.Join(containerDir, "Dockerfile"))

	mapping := ArtifactMapping{"svc": {"api"}}
	err := InjectDependsOnLabels(dir, []string{"svc"}, mapping)
	if err == nil {
		t.Fatal("expected an error when the Dockerfile cannot be read")
	}
	assertContains(t, err.Error(), "reading Dockerfile")
}

// ── InjectDependsOnLabels tests ────────────────────────────────────────────
func TestInjectDependsOnLabels_InsertsLabel(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "images", "my-app")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\n\n# Always apply the version label last since it causes cache misses during the build process on each version change.\nARG   version=1.0.9999\nLABEL version=\"$version\"\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	mapping := ArtifactMapping{
		"my-app": {"api", "worker"},
	}
	err := InjectDependsOnLabels(root, []string{"my-app"}, mapping)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err := os.ReadFile(dockerfile)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	assertContains(t, content, `LABEL golem.depends-on="api,worker"`)
	assertContains(t, content, `LABEL version="$version"`)
}

func TestInjectDependsOnLabels_UpdatesExistingLabel(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "images", "my-app")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\nLABEL golem.depends-on=\"old-project\"\nLABEL version=\"$version\"\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	mapping := ArtifactMapping{
		"my-app": {"new-project"},
	}
	err := InjectDependsOnLabels(root, []string{"my-app"}, mapping)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err := os.ReadFile(dockerfile)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	assertContains(t, content, `LABEL golem.depends-on="new-project"`)
	// Old value should be gone
	if strings.Contains(content, "old-project") {
		t.Error("old label value should have been replaced")
	}
}

func TestInjectDependsOnLabels_EmptyMapping(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "images", "standalone")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\nLABEL version=\"$version\"\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	mapping := ArtifactMapping{} // no dependencies
	err := InjectDependsOnLabels(root, []string{"standalone"}, mapping)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err := os.ReadFile(dockerfile)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	assertContains(t, content, `LABEL golem.depends-on=""`)
}

func TestInjectDependsOnLabels_SkipsMissingDockerfile(t *testing.T) {
	root := t.TempDir()
	// Don't create any container directories

	mapping := ArtifactMapping{}
	err := InjectDependsOnLabels(root, []string{"nonexistent"}, mapping)
	if err != nil {
		t.Fatalf("expected no error for missing Dockerfile, got: %v", err)
	}
}

// ── InjectDockerfileLabels tests ───────────────────────────────────────────
func TestInjectDockerfileLabels_FullSet_InsertsAllLabels(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "images", "my-app")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\nENTRYPOINT [\"/bin/sh\"]\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	cl := ContainerLabels{
		Title:       "my-app",
		Description: "A test application",
		Vendor:      "acme-corp",
		DependsOn:   "api,worker",
	}
	err := InjectDockerfileLabels(root, "my-app", cl, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, _ := os.ReadFile(dockerfile)
	content := string(data)
	assertContains(t, content, `LABEL org.opencontainers.image.title="my-app"`)
	assertContains(t, content, `LABEL org.opencontainers.image.description="A test application"`)
	assertContains(t, content, `LABEL org.opencontainers.image.vendor="acme-corp"`)
	assertContains(t, content, `LABEL golem.depends-on="api,worker"`)
}

func TestInjectDockerfileLabels_FullSet_UpdatesExisting(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "images", "svc")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\nLABEL org.opencontainers.image.title=\"old-title\"\nLABEL org.opencontainers.image.vendor=\"old-vendor\"\nLABEL golem.depends-on=\"old\"\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	cl := ContainerLabels{
		Title:       "new-title",
		Description: "updated desc",
		Vendor:      "new-vendor",
		DependsOn:   "proj-a",
	}
	err := InjectDockerfileLabels(root, "svc", cl, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, _ := os.ReadFile(dockerfile)
	content := string(data)
	assertContains(t, content, `LABEL org.opencontainers.image.title="new-title"`)
	assertContains(t, content, `LABEL org.opencontainers.image.vendor="new-vendor"`)
	assertContains(t, content, `LABEL golem.depends-on="proj-a"`)
	assertContains(t, content, `LABEL org.opencontainers.image.description="updated desc"`)
	// Old values should be gone
	if strings.Contains(content, "old-title") {
		t.Error("old title should have been replaced")
	}
	if strings.Contains(content, "old-vendor") {
		t.Error("old vendor should have been replaced")
	}
}

func TestInjectDockerfileLabels_NotFullSet_OnlyDependsOn(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "images", "slim")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	cl := ContainerLabels{
		Title:     "should-be-ignored",
		Vendor:    "should-be-ignored",
		DependsOn: "only-this",
	}
	// fullSet=false means only golem.depends-on is injected.
	err := InjectDockerfileLabels(root, "slim", cl, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, _ := os.ReadFile(dockerfile)
	content := string(data)
	assertContains(t, content, `LABEL golem.depends-on="only-this"`)
	if strings.Contains(content, "org.opencontainers.image.title") {
		t.Error("title label should NOT be injected when fullSet=false")
	}
	if strings.Contains(content, "org.opencontainers.image.vendor") {
		t.Error("vendor label should NOT be injected when fullSet=false")
	}
}

func TestInjectDockerfileLabels_InsertsBeforeLegacyVersionBlock(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "images", "app")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\nENTRYPOINT [\"/bin/sh\"]\n\n# Always apply the version label last\nARG   version=1.0.9999\nLABEL version=\"$version\"\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	cl := ContainerLabels{
		Title:     "app",
		Vendor:    "test",
		DependsOn: "proj",
	}
	err := InjectDockerfileLabels(root, "app", cl, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, _ := os.ReadFile(dockerfile)
	content := string(data)

	// OCI labels should appear before the legacy version block.
	titleIdx := strings.Index(content, `org.opencontainers.image.title`)
	versionIdx := strings.Index(content, `LABEL version=`)
	if titleIdx < 0 || versionIdx < 0 {
		t.Fatalf("expected both title and version labels, got:\n%s", content)
	}
	if titleIdx > versionIdx {
		t.Errorf("OCI labels should appear before legacy version block")
	}
}

func TestInjectDockerfileLabels_DefaultTitleFromContainerName(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "images", "my-svc")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	if err := os.WriteFile(dockerfile, []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Title is empty — should default to container name.
	cl := ContainerLabels{Vendor: "v"}
	err := InjectDockerfileLabels(root, "my-svc", cl, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, _ := os.ReadFile(dockerfile)
	assertContains(t, string(data), `LABEL org.opencontainers.image.title="my-svc"`)
}

func TestInjectDockerfileLabels_PreservesExistingDescription(t *testing.T) {
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	root := t.TempDir()
	containerDir := filepath.Join(root, "images", "svc")
	if err := os.MkdirAll(containerDir, 0755); err != nil {
		t.Fatal(err)
	}
	dockerfile := filepath.Join(containerDir, "Dockerfile")
	original := "FROM scratch\nLABEL org.opencontainers.image.description=\"My important service\"\n"
	if err := os.WriteFile(dockerfile, []byte(original), 0644); err != nil {
		t.Fatal(err)
	}

	// Description is empty — should preserve existing value, not overwrite.
	cl := ContainerLabels{
		Title:     "svc",
		Vendor:    "acme",
		DependsOn: "api",
	}
	err := InjectDockerfileLabels(root, "svc", cl, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	data, err := os.ReadFile(dockerfile)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	assertContains(t, content, `LABEL org.opencontainers.image.description="My important service"`)
	if strings.Contains(content, `description=""`) {
		t.Error("existing description was overwritten with empty string")
	}
}

func TestNewWizardContext_SetsDefaultVendor(t *testing.T) {
	tests := []struct {
		name   string
		remote string
		want   string
	}{
		{name: "owner of the origin remote", remote: "git@github.com:acme/app.git", want: "acme"},
		{name: "no remote", remote: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withStubbedOriginRemote(t, tt.remote)
			if got := NewWizardContext(t.TempDir()).Vendor; got != tt.want {
				t.Errorf("Vendor = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBuildDesiredLabels_OmitsEmptyVendor(t *testing.T) {
	for _, lbl := range buildDesiredLabels("app", ContainerLabels{}, true) {
		if lbl.key == "org.opencontainers.image.vendor" {
			t.Errorf("an unknown vendor must not be written, got %q", lbl.value)
		}
	}
}
