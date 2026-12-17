package builder

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/charmbracelet/log"
	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/descriptor"
)

// majorRangeFormat is the version range a manifest's golemMajor stands for when
// it declares no golemVersion.
const majorRangeFormat = ">=%d.0.0-0 <%d.0.0-0"

// errOutsideRepo reports a plugin project that has no path relative to the
// repository root, so no descriptor entry can name it.
var errOutsideRepo = errors.New("the plugin project is outside the repository")

// describedManifest is what a repo descriptor takes from plugin.yaml.
type describedManifest struct {
	Name             string `yaml:"name"`
	ShortDescription string `yaml:"shortDescription"`
	GolemVersion     string `yaml:"golemVersion"`
	GolemMajor       int    `yaml:"golemMajor"`
}

// golemRange is the range of golem versions the plugin supports, "" when the
// manifest says nothing.
func (m describedManifest) golemRange() string {
	if m.GolemVersion != "" || m.GolemMajor <= 0 {
		return m.GolemVersion
	}
	return fmt.Sprintf(majorRangeFormat, m.GolemMajor, m.GolemMajor+1)
}

// checkManifestName requires plugin.yaml to name the plugin being built: the
// package is named after name, and the repo descriptor after the manifest, so a
// difference would describe a plugin that has no package.
func checkManifestName(manifestPath, name string) error {
	manifest, err := readDescribedManifest(manifestPath)
	if err != nil {
		return err
	}
	if manifest.Name != name {
		return fmt.Errorf("%s names the plugin %q, but the build is of %q: the two must be the same",
			manifestPath, manifest.Name, name)
	}
	return nil
}

// writePluginDescriptors records the plugin in the repository's root
// golem-plugins.yaml and writes its release fragment into the artifact dir. It
// returns the names it added to the artifact dir: none when the project lies
// outside the repository.
func writePluginDescriptors(opts PluginBuildOptions, version string) ([]string, error) {
	root, relPath, err := descriptorRoot(opts.ProjectDir)
	if errors.Is(err, errOutsideRepo) {
		log.Warn("not writing "+descriptor.FileName, "plugin", opts.PluginName, "err", err)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	manifest, err := readDescribedManifest(filepath.Join(opts.ProjectDir, plugin.ManifestFileName))
	if err != nil {
		return nil, err
	}

	entry, err := recordInRoot(filepath.Join(root, descriptor.FileName), descriptor.Plugin{
		Name:             manifest.Name,
		Path:             relPath,
		ShortDescription: manifest.ShortDescription,
	})
	if err != nil {
		return nil, err
	}

	entry.Version = version
	entry.GolemVersion = manifest.golemRange()
	entry.Platforms = []string{runtime.GOOS + "/" + runtime.GOARCH}
	data, err := descriptor.Marshal(&descriptor.Repo{Plugins: []descriptor.Plugin{entry}})
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(opts.ArtifactDir, descriptor.FileName), data, 0o644); err != nil {
		return nil, fmt.Errorf("writing the release descriptor: %w", err)
	}
	return []string{descriptor.FileName}, nil
}

// descriptorRoot returns the repository root of projectDir, which is its
// nearest ancestor holding .git, else the current directory, and projectDir's
// slash-separated path relative to it.
func descriptorRoot(projectDir string) (root, relPath string, err error) {
	absProject, err := filepath.Abs(projectDir)
	if err != nil {
		return "", "", fmt.Errorf("resolving project dir: %w", err)
	}

	root, ok := enclosingRepoRoot(absProject)
	if !ok {
		cwd, err := getwdPluginFn()
		if err != nil {
			return "", "", fmt.Errorf("getting working directory: %w", err)
		}
		root = resolveExistingSymlinks(cwd)
		absProject = resolveExistingSymlinks(absProject)
	}

	rel, err := filepath.Rel(root, absProject)
	if err != nil || !filepath.IsLocal(rel) {
		return "", "", fmt.Errorf("%w: %s is not under %s", errOutsideRepo, absProject, root)
	}
	return root, filepath.ToSlash(rel), nil
}

// enclosingRepoRoot returns dir or its nearest ancestor holding .git.
func enclosingRepoRoot(dir string) (string, bool) {
	for {
		if isRepositoryRoot(dir) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func readDescribedManifest(path string) (describedManifest, error) {
	var manifest describedManifest
	data, err := os.ReadFile(path)
	if err != nil {
		return manifest, fmt.Errorf("reading manifest: %w", err)
	}
	if err := yaml.Unmarshal(data, &manifest); err != nil {
		return manifest, fmt.Errorf("parsing manifest: %w", err)
	}
	return manifest, nil
}

// recordInRoot upserts p in the root descriptor and returns the entry it then
// holds, which keeps what the file already said, such as a tag pattern.
func recordInRoot(rootFile string, p descriptor.Plugin) (descriptor.Plugin, error) {
	var none descriptor.Plugin
	changed, err := descriptor.Upsert(rootFile, p)
	if err != nil {
		return none, fmt.Errorf("recording plugin %q: %w", p.Name, err)
	}
	if changed {
		log.Info("updated the repository descriptor; commit it", "path", rootFile, "plugin", p.Name)
	}

	data, err := os.ReadFile(rootFile)
	if err != nil {
		return none, fmt.Errorf("reading %s: %w", rootFile, err)
	}
	repo, err := descriptor.Parse(data)
	if err != nil {
		return none, fmt.Errorf("%s: %w", rootFile, err)
	}
	entry, ok := repo.Find(p.Name)
	if !ok {
		return none, fmt.Errorf("%s does not list plugin %q", rootFile, p.Name)
	}
	return *entry, nil
}
