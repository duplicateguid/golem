package builder

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/descriptor"
)

const (
	describedVersion   = "5.1.0"
	describedProject   = "projects/golem-test-plugin"
	describedPluginDir = "projects"
	majorOneRange      = ">=1.0.0-0 <2.0.0-0"
)

// describedRepo is a repository holding one plugin, and an artifact dir outside
// the plugin.
type describedRepo struct {
	root, project, artifacts string
}

// newDescribedRepo lays out the fixture, marking its root with .git, and stubs
// the version and build steps.
func newDescribedRepo(t *testing.T) describedRepo {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(root, filepath.FromSlash(describedProject))
	setupTestPluginProject(t, project)
	stubReadVersionYAML(t, func(string) (string, error) { return describedVersion, nil })
	stubRunPluginBuildTask(t, func(string, bool) error { return nil })
	return describedRepo{root: root, project: project, artifacts: filepath.Join(root, "artifacts")}
}

func (r describedRepo) options() PluginBuildOptions {
	return PluginBuildOptions{ProjectDir: r.project, PluginName: "test-plugin", ArtifactDir: r.artifacts}
}

func (r describedRepo) rootFile() string { return filepath.Join(r.root, descriptor.FileName) }

func (r describedRepo) fragmentFile() string { return filepath.Join(r.artifacts, descriptor.FileName) }

// editManifest replaces old with replacement in the plugin's manifest.
func (r describedRepo) editManifest(t *testing.T, old, replacement string) {
	t.Helper()
	path := filepath.Join(r.project, "plugin.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(data), old, replacement, 1)
	if err := os.WriteFile(path, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
}

func buildDescribed(t *testing.T, opts PluginBuildOptions) {
	t.Helper()
	if err := BuildPlugin(opts); err != nil {
		t.Fatalf("BuildPlugin() error = %v", err)
	}
}

func readOnlyEntry(t *testing.T, path string) descriptor.Plugin {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := descriptor.Parse(data)
	if err != nil {
		t.Fatalf("parsing %s: %v\n%s", path, err, data)
	}
	if len(repo.Plugins) != 1 {
		t.Fatalf("%s lists %d plugins, want 1", path, len(repo.Plugins))
	}
	return repo.Plugins[0]
}

func assertAbsent(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s exists (%v), want it not written", path, err)
		}
	}
}

func TestBuildPluginWritesBothDescriptors(t *testing.T) {
	repo := newDescribedRepo(t)
	buildDescribed(t, repo.options())

	root := readOnlyEntry(t, repo.rootFile())
	want := descriptor.Plugin{Name: "test-plugin", Path: describedProject, ShortDescription: "A test plugin"}
	if root.Name != want.Name || root.Path != want.Path || root.ShortDescription != want.ShortDescription {
		t.Errorf("root entry = %+v, want %+v", root, want)
	}
	if root.Version != "" || root.GolemVersion != "" || root.Platforms != nil {
		t.Errorf("root entry holds release fields: %+v", root)
	}

	fragment := readOnlyEntry(t, repo.fragmentFile())
	platforms := []string{runtime.GOOS + "/" + runtime.GOARCH}
	if fragment.Path != describedProject || fragment.Version != describedVersion ||
		fragment.GolemVersion != majorOneRange || !slices.Equal(fragment.Platforms, platforms) {
		t.Errorf("fragment = %+v, want version %s, golemVersion %q, platforms %v",
			fragment, describedVersion, majorOneRange, platforms)
	}

	if !slices.Contains(readArtifactManifest(repo.artifacts), descriptor.FileName) {
		t.Errorf("artifact manifest %v does not record the fragment, so a rebuild would not clean it",
			readArtifactManifest(repo.artifacts))
	}
}

func TestBuildPluginGolemRange(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
		want     string
	}{
		{name: "from golemMajor", manifest: "golemMajor: 2\n", want: ">=2.0.0-0 <3.0.0-0"},
		{name: "golemVersion wins", manifest: "golemMajor: 1\ngolemVersion: \">=1.4.0 <2.0.0\"\n", want: ">=1.4.0 <2.0.0"},
		{name: "neither", manifest: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newDescribedRepo(t)
			repo.editManifest(t, "golemMajor: 1\n", tt.manifest)
			buildDescribed(t, repo.options())
			if got := readOnlyEntry(t, repo.fragmentFile()).GolemVersion; got != tt.want {
				t.Errorf("golemVersion = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBuildPluginKeepsTheRootDescriptor(t *testing.T) {
	repo := newDescribedRepo(t)
	const committed = `# hand-written
apiVersion: golem.udit.ca/v1
kind: PluginRepo
plugins:
  - name: test-plugin
    path: projects/golem-test-plugin
    tagPattern: "projects/golem-{name}/v{version}"
    shortDescription: A test plugin
`
	if err := os.WriteFile(repo.rootFile(), []byte(committed), 0o644); err != nil {
		t.Fatal(err)
	}
	buildDescribed(t, repo.options())

	data, err := os.ReadFile(repo.rootFile())
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != committed {
		t.Errorf("an up-to-date root descriptor was rewritten:\n%s", data)
	}
	if got := readOnlyEntry(t, repo.fragmentFile()).TagPattern; got != "projects/golem-{name}/v{version}" {
		t.Errorf("fragment tagPattern = %q, want the root entry's", got)
	}
}

func TestBuildPluginNoDescriptor(t *testing.T) {
	repo := newDescribedRepo(t)
	opts := repo.options()
	opts.NoDescriptor = true
	buildDescribed(t, opts)
	assertAbsent(t, repo.rootFile(), repo.fragmentFile())
}

// Without a .git anywhere above the project, the current directory is the root.
func TestBuildPluginDescriptorWithoutGit(t *testing.T) {
	tests := []struct {
		name   string
		inside bool
	}{
		{name: "project under the current directory", inside: true},
		{name: "project outside it is described nowhere"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newDescribedRepo(t)
			if err := os.Remove(filepath.Join(repo.root, ".git")); err != nil {
				t.Fatal(err)
			}
			cwd := t.TempDir()
			if tt.inside {
				cwd = repo.root
			}
			defer stubGuard(&getwdPluginFn, func() (string, error) { return cwd, nil })()
			buildDescribed(t, repo.options())

			if !tt.inside {
				assertAbsent(t, repo.rootFile(), repo.fragmentFile(), filepath.Join(cwd, descriptor.FileName))
				return
			}
			if got := readOnlyEntry(t, repo.rootFile()).Path; got != describedProject {
				t.Errorf("path = %q, want %q", got, describedProject)
			}
		})
	}
}

// A plugin at the repository root must not package the descriptor beside it.
func TestBuildPluginAtTheRepositoryRoot(t *testing.T) {
	repo := newDescribedRepo(t)
	if err := os.Mkdir(filepath.Join(repo.project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	opts := repo.options()
	opts.ArtifactDir = filepath.Join(t.TempDir(), "out")
	buildDescribed(t, opts)
	buildDescribed(t, opts)

	if got := readOnlyEntry(t, filepath.Join(repo.project, descriptor.FileName)).Path; got != "." {
		t.Errorf("path = %q, want %q", got, ".")
	}
	tarPath := filepath.Join(opts.ArtifactDir, "golem-plugin-test-plugin-"+runtime.GOOS+"-"+runtime.GOARCH+".tar.gz")
	if entries := listTarGzEntries(t, tarPath); slices.Contains(entries, descriptor.FileName) {
		t.Errorf("package holds the repo descriptor: %v", entries)
	}
}

func TestBuildPluginDescriptorErrors(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, repo describedRepo)
		wantErr string
	}{
		{
			name: "invalid root descriptor",
			setup: func(t *testing.T, repo describedRepo) {
				if err := os.WriteFile(repo.rootFile(), []byte("kind: Other\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: `recording plugin "test-plugin"`,
		},
		{
			name: "fragment cannot be written",
			setup: func(t *testing.T, repo describedRepo) {
				if err := os.MkdirAll(repo.fragmentFile(), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			wantErr: "writing the release descriptor",
		},
		{
			name: "no working directory and no repository",
			setup: func(t *testing.T, repo describedRepo) {
				if err := os.Remove(filepath.Join(repo.root, ".git")); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(stubGuard(&getwdPluginFn, func() (string, error) { return "", errors.New("gone") }))
			},
			wantErr: "getting working directory",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newDescribedRepo(t)
			tt.setup(t, repo)
			_, err := writePluginDescriptors(repo.options(), describedVersion)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("writePluginDescriptors() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestBuildPluginReportsADescriptorFailure(t *testing.T) {
	repo := newDescribedRepo(t)
	if err := os.WriteFile(repo.rootFile(), []byte("kind: Other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := BuildPlugin(repo.options())
	if err == nil || !strings.Contains(err.Error(), "writing plugin descriptors") {
		t.Errorf("BuildPlugin() error = %v, want a descriptor failure", err)
	}
}

func TestBuildPluginRefusesAMismatchedName(t *testing.T) {
	tests := []struct {
		name         string
		noDescriptor bool
	}{
		{name: "with a descriptor"},
		{name: "without a descriptor", noDescriptor: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newDescribedRepo(t)
			opts := repo.options()
			opts.PluginName, opts.NoDescriptor = "other-name", tt.noDescriptor

			err := BuildPlugin(opts)
			if err == nil || !strings.Contains(err.Error(), `names the plugin "test-plugin", but the build is of "other-name"`) {
				t.Fatalf("BuildPlugin() error = %v, want a name mismatch", err)
			}
			assertAbsent(t, repo.artifacts, repo.rootFile())
		})
	}
}

func TestCheckManifestName(t *testing.T) {
	dir := t.TempDir()
	manifest := filepath.Join(dir, "plugin.yaml")
	if err := os.WriteFile(manifest, []byte("name: tools\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ label, path, name, want string }{
		{label: "same name", path: manifest, name: "tools"},
		{label: "other name", path: manifest, name: "report", want: "must be the same"},
		{label: "no manifest", path: filepath.Join(dir, "none.yaml"), name: "tools", want: "reading manifest"},
	}
	for _, tt := range tests {
		t.Run(tt.label, func(t *testing.T) {
			err := checkManifestName(tt.path, tt.name)
			if tt.want == "" && err != nil {
				t.Errorf("checkManifestName() error = %v", err)
			}
			if tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("checkManifestName() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestReadDescribedManifestErrors(t *testing.T) {
	dir := t.TempDir()
	broken := filepath.Join(dir, "broken.yaml")
	if err := os.WriteFile(broken, []byte("golemMajor: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, path, want string }{
		{name: "missing", path: filepath.Join(dir, "none.yaml"), want: "reading manifest"},
		{name: "not yaml", path: broken, want: "parsing manifest"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := readDescribedManifest(tt.path); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("readDescribedManifest() error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestDescriptorRootIsTheNearestRepository(t *testing.T) {
	outer := t.TempDir()
	inner := filepath.Join(outer, "vendor", "inner")
	project := filepath.Join(inner, describedPluginDir, "p")
	for _, dir := range []string{filepath.Join(outer, ".git"), filepath.Join(inner, ".git"), project} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	root, rel, err := descriptorRoot(project)
	if err != nil || root != inner || rel != describedPluginDir+"/p" {
		t.Errorf("descriptorRoot() = %q, %q, %v; want %q, %q", root, rel, err, inner, describedPluginDir+"/p")
	}
}
