package builder

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/charmbracelet/log"
	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/descriptor"
)

// PluginBuildOptions configures a plugin build.
type PluginBuildOptions struct {
	// ProjectDir is the path to the plugin project directory.
	ProjectDir string
	// PluginName is the plugin name (e.g., "setup-dev").
	PluginName string
	// ArtifactDir is the output directory for the tar.gz and test-results.
	ArtifactDir string
	// SkipBuild skips running the plugin's Taskfile build task.
	SkipBuild bool
	// SkipValidation passes --skip-validation to build commands (skip tests/vet).
	SkipValidation bool
	// NoDescriptor writes neither the repository's golem-plugins.yaml nor the
	// release fragment in the artifact dir.
	NoDescriptor bool
}

// Viper / map-literal keys extracted to avoid duplicate string literals
// (SonarQube S1192).
const (
	keyVersion = "version"
)

// pluginManifestVersion is the minimal struct for reading/writing the version
// field in plugin.yaml without disturbing other fields.
type pluginManifestVersion struct {
	Version string `yaml:"version"`
}

// Exclude patterns for tar.gz packaging. Files matching these are not included.
var pluginExcludePatterns = []string{
	"version.yaml",
	"*.tar.gz",
	dirTestResults,
	".git",
	"go.mod",
	"go.sum",
	"*.go",
	"artifacts",
	// The repo descriptor, present when the plugin is at the repository root.
	descriptor.FileName,
}

// Package-level function variables for test stubbing.
var (
	runPluginBuildTaskFn func(string, bool) error = runPluginBuildTask
	readVersionYAMLFn                             = readVersionYAML
	getwdPluginFn                                 = os.Getwd
)

// BuildPlugin builds a plugin: runs its Taskfile build task, stamps the version
// into plugin.yaml, and creates a distributable tar.gz in the artifact dir.
func BuildPlugin(opts PluginBuildOptions) error {
	if err := validatePluginOpts(opts); err != nil {
		return err
	}

	version, err := readVersionYAMLFn(opts.ProjectDir)
	if err != nil {
		return fmt.Errorf("reading plugin version: %w", err)
	}

	if !opts.SkipBuild {
		log.Info("running plugin build task", "plugin", opts.PluginName)
		if err := runPluginBuildTaskFn(opts.ProjectDir, opts.SkipValidation); err != nil {
			return fmt.Errorf("plugin build task failed: %w", err)
		}
	}

	manifestPath := filepath.Join(opts.ProjectDir, "plugin.yaml")
	if err := stampPluginVersion(manifestPath, version); err != nil {
		return fmt.Errorf("stamping plugin version: %w", err)
	}
	if err := checkManifestName(manifestPath, opts.PluginName); err != nil {
		return err
	}

	if err := os.MkdirAll(opts.ArtifactDir, 0755); err != nil {
		return fmt.Errorf("creating artifact dir: %w", err)
	}

	// Remove only the raw binaries the preceding go build recorded here.
	if err := cleanArtifactBinaries(opts.ArtifactDir); err != nil {
		return fmt.Errorf("cleaning artifact dir: %w", err)
	}

	tarName := fmt.Sprintf("golem-plugin-%s-%s-%s.tar.gz",
		opts.PluginName, runtime.GOOS, runtime.GOARCH)
	tarPath := filepath.Join(opts.ArtifactDir, tarName)

	manifest, err := packagedManifest(opts.ProjectDir)
	if err != nil {
		return fmt.Errorf("preparing packaged manifest: %w", err)
	}
	if err := createPackageTarGz(opts.ProjectDir, tarPath, manifest); err != nil {
		return fmt.Errorf("creating tar.gz: %w", err)
	}

	copyTestResults(opts.ProjectDir, opts.ArtifactDir)

	artifacts := []string{tarName}
	if !opts.NoDescriptor {
		written, err := writePluginDescriptors(opts, version)
		if err != nil {
			return fmt.Errorf("writing plugin descriptors: %w", err)
		}
		artifacts = append(artifacts, written...)
	}

	if err := recordPluginArtifacts(opts.ArtifactDir, artifacts); err != nil {
		return err
	}

	log.Info("plugin build complete",
		"plugin", opts.PluginName,
		keyVersion, version,
		"artifact", tarPath)

	return nil
}

func validatePluginOpts(opts PluginBuildOptions) error {
	if opts.ProjectDir == "" {
		return fmt.Errorf("project directory is required")
	}
	if opts.PluginName == "" {
		return fmt.Errorf("plugin name is required")
	}
	if opts.ArtifactDir == "" {
		return fmt.Errorf("artifact directory is required")
	}
	// Validated here, before the build task runs, so an unsafe destination is
	// refused before anything is written or removed.
	if err := ValidateCleanTargetDir(opts.ArtifactDir); err != nil {
		return fmt.Errorf("artifact directory is not usable: %w", err)
	}
	return nil
}

// recordPluginArtifacts records what this plugin build placed in the artifact
// dir, so the next build removes exactly these entries and nothing else.
func recordPluginArtifacts(artifactDir string, entries []string) error {
	if _, err := os.Stat(filepath.Join(artifactDir, dirTestResults)); err == nil {
		entries = append(entries, dirTestResults)
	}
	if err := writeArtifactManifest(artifactDir, entries); err != nil {
		return fmt.Errorf("recording plugin artifacts: %w", err)
	}
	return nil
}

// readVersionYAML reads version.yaml from the project dir and returns "major.minor.patch".
func readVersionYAML(projectDir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(projectDir, "version.yaml"))
	if err != nil {
		return "", fmt.Errorf("reading version.yaml: %w", err)
	}

	var info struct {
		Major int `yaml:"major"`
		Minor int `yaml:"minor"`
		Patch int `yaml:"patch"`
	}
	if err := yaml.Unmarshal(data, &info); err != nil {
		return "", fmt.Errorf("parsing version.yaml: %w", err)
	}

	return fmt.Sprintf("%d.%d.%d", info.Major, info.Minor, info.Patch), nil
}

// stampPluginVersion reads plugin.yaml, updates the version field, and writes it back.
// It preserves all other fields by doing a map-based round-trip.
func stampPluginVersion(manifestPath, version string) error {
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return fmt.Errorf("reading manifest: %w", err)
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("parsing manifest: %w", err)
	}

	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return fmt.Errorf("invalid manifest structure")
	}

	mapping := doc.Content[0]
	if mapping.Kind != yaml.MappingNode {
		return fmt.Errorf("manifest root is not a mapping")
	}

	updated := false
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		if mapping.Content[i].Value == keyVersion {
			mapping.Content[i+1].Value = version
			updated = true
			break
		}
	}

	if !updated {
		return fmt.Errorf("version field not found in manifest")
	}

	out, err := yaml.Marshal(&doc)
	if err != nil {
		return fmt.Errorf("marshaling manifest: %w", err)
	}

	if err := os.WriteFile(manifestPath, out, 0644); err != nil {
		return fmt.Errorf("writing manifest: %w", err)
	}

	log.Debug("stamped plugin version", "path", manifestPath, keyVersion, version)
	return nil
}

// manifestPrebuiltKey is the plugin.yaml key that marks a package as holding
// its compiled command (plugin.PluginManifest.Prebuilt).
const manifestPrebuiltKey = "prebuilt"

// packagedManifest returns the plugin.yaml the package ships in place of the
// project's own, or nil to ship the project's unchanged.
//
// When the build left the plugin's command in the project, executable and in a
// path the package keeps, the package holds a working plugin, and its manifest
// says so with `prebuilt: true`: installing it then skips the hooks that would
// build the command again, which need Go and task. The marker goes into the
// package only. Written into the project's plugin.yaml it would make an install
// from the source tree skip the build and run whatever stale binary is there.
func packagedManifest(projectDir string) ([]byte, error) {
	manifestPath := filepath.Join(projectDir, plugin.ManifestFileName)
	if !packagesBuiltCommand(projectDir, manifestPath) {
		return nil, nil
	}
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("reading manifest: %w", err)
	}
	return setManifestBool(data, manifestPrebuiltKey, true)
}

// packagesBuiltCommand reports whether the package built from projectDir will
// hold the plugin's executable command.
func packagesBuiltCommand(projectDir, manifestPath string) bool {
	m, err := plugin.ParseManifest(manifestPath)
	if err != nil {
		log.Debug("not marking the package prebuilt: manifest does not parse", "err", err)
		return false
	}
	command, err := m.ResolveCommand(projectDir)
	if err != nil {
		log.Warn("the plugin command was not built, so the package will build it on install",
			"plugin", m.Name, "err", err)
		return false
	}
	absProject, err := filepath.Abs(projectDir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(absProject, command)
	if err != nil || shouldExclude(rel, false) || hasSymlink(absProject, rel) {
		log.Warn("the plugin command is not packaged, so the package will build it on install",
			"plugin", m.Name, "command", rel)
		return false
	}
	return true
}

// hasSymlink reports whether rel, under root, is or passes through a symlink
// (or cannot be inspected). The package skips symlinks, so a command reached
// through one would be missing from it.
func hasSymlink(root, rel string) bool {
	path := root
	for _, part := range strings.Split(filepath.Clean(rel), string(filepath.Separator)) {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// setManifestBool sets a top-level boolean key in a plugin.yaml document,
// adding it when absent, and preserves every other field.
func setManifestBool(data []byte, key string, value bool) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing manifest: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("manifest root is not a mapping")
	}
	mapping := doc.Content[0]
	val := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: fmt.Sprintf("%t", value)}
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content[i+1] = val
			return yaml.Marshal(&doc)
		}
	}
	mapping.Content = append(mapping.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, val)
	return yaml.Marshal(&doc)
}

// createPackageTarGz creates a tar.gz of the plugin directory, excluding
// source code, build artifacts, and other non-runtime files. A non-nil
// manifest is shipped as plugin.yaml in place of the project's own.
func createPackageTarGz(pluginDir, outputPath string, manifest []byte) error {
	f, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("creating tar file: %w", err)
	}
	defer f.Close()

	gzw := gzip.NewWriter(f)
	defer gzw.Close()

	tw := tar.NewWriter(gzw)
	defer tw.Close()

	return filepath.Walk(pluginDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		relPath, err := filepath.Rel(pluginDir, path)
		if err != nil {
			return err
		}

		if relPath == "." {
			return nil
		}

		if shouldExclude(relPath, info.IsDir()) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if manifest != nil && relPath == plugin.ManifestFileName {
			return addBytesToTar(tw, relPath, info, manifest)
		}
		return addToTar(tw, path, relPath, info)
	})
}

// addBytesToTar writes content to the archive under relPath, with info's
// metadata.
func addBytesToTar(tw *tar.Writer, relPath string, info os.FileInfo, content []byte) error {
	header, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return fmt.Errorf("creating tar header for %s: %w", relPath, err)
	}
	header.Name = filepath.ToSlash(relPath)
	header.Size = int64(len(content))
	if err := tw.WriteHeader(header); err != nil {
		return fmt.Errorf("writing tar header for %s: %w", relPath, err)
	}
	if _, err := tw.Write(content); err != nil {
		return fmt.Errorf("writing %s to tar: %w", relPath, err)
	}
	return nil
}

// shouldExclude returns true if the file/dir should be excluded from the tar.gz.
func shouldExclude(relPath string, isDir bool) bool {
	base := filepath.Base(relPath)
	topLevel := strings.SplitN(relPath, string(filepath.Separator), 2)[0]

	for _, pattern := range pluginExcludePatterns {
		if strings.ContainsAny(pattern, "*?[") {
			if matched, _ := filepath.Match(pattern, base); matched && !isDir {
				return true
			}
			continue
		}
		if base == pattern || topLevel == pattern {
			return true
		}
	}
	return false
}

func addToTar(tw *tar.Writer, absPath, relPath string, info os.FileInfo) error {
	// Skip symlinks to avoid following links outside the plugin directory.
	if info.Mode()&os.ModeSymlink != 0 {
		return nil
	}

	header, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return fmt.Errorf("creating tar header for %s: %w", relPath, err)
	}
	header.Name = filepath.ToSlash(relPath)

	if err := tw.WriteHeader(header); err != nil {
		return fmt.Errorf("writing tar header for %s: %w", relPath, err)
	}

	if info.IsDir() {
		return nil
	}

	file, err := os.Open(absPath)
	if err != nil {
		return fmt.Errorf("opening %s: %w", relPath, err)
	}
	defer file.Close()

	if _, err := io.Copy(tw, file); err != nil {
		return fmt.Errorf("writing %s to tar: %w", relPath, err)
	}

	return nil
}

// cleanArtifactBinaries removes the raw binaries a preceding "gol build go"
// recorded in the artifact dir, so the final output holds only the tar.gz and
// test-results.
//
// It removes only entries named in that build's manifest: the artifact dir is a
// user-supplied path, and removing whatever happens to occupy it destroyed user
// files and, for "--artifact-dir .", repositories. test-results is kept because
// the coverage data it holds is published separately.
func cleanArtifactBinaries(artifactDir string) error {
	if err := ValidateCleanTargetDir(artifactDir); err != nil {
		return err
	}
	if _, err := os.ReadDir(artifactDir); err != nil {
		return nil
	}
	for _, name := range ownedArtifactNames(nil, readArtifactManifest(artifactDir)) {
		if name == dirTestResults {
			continue
		}
		if err := safeRemoveAll(filepath.Join(artifactDir, name)); err != nil {
			return fmt.Errorf("removing build output %s: %w", name, err)
		}
	}
	return nil
}

// copyTestResults copies test-results/ from the project dir to the artifact dir
// if it exists. This preserves coverage data for SonarQube without including it
// in the distributable tar.gz.
func copyTestResults(projectDir, artifactDir string) {
	srcDir := filepath.Join(projectDir, dirTestResults)
	if _, err := os.Stat(srcDir); err != nil {
		return
	}

	dstDir := filepath.Join(artifactDir, dirTestResults)
	if err := os.MkdirAll(dstDir, 0755); err != nil {
		log.Warn("failed to create test-results dir", "error", err)
		return
	}

	entries, err := os.ReadDir(srcDir)
	if err != nil {
		log.Warn("failed to read test-results", "error", err)
		return
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		src := filepath.Join(srcDir, entry.Name())
		dst := filepath.Join(dstDir, entry.Name())
		data, readErr := os.ReadFile(src)
		if readErr != nil {
			log.Warn("failed to read test result file", "file", entry.Name(), "error", readErr)
			continue
		}
		if writeErr := os.WriteFile(dst, data, 0644); writeErr != nil {
			log.Warn("failed to copy test result file", "file", entry.Name(), "error", writeErr)
		}
	}
}

// runPluginBuildTask runs the plugin's Taskfile build task.
// It runs from the current working directory (repo root) so that plugin build
// tasks can invoke gol build go <name> which requires repo root context.
func runPluginBuildTask(projectDir string, skipValidation bool) error {
	absDir, err := filepath.Abs(projectDir)
	if err != nil {
		return fmt.Errorf("resolving project dir: %w", err)
	}

	taskfilePath := filepath.Join(absDir, "Taskfile.yml")
	if _, err := os.Stat(taskfilePath); err != nil {
		return fmt.Errorf("Taskfile.yml not found in %s", projectDir)
	}

	workDir, err := getwdPluginFn()
	if err != nil {
		return fmt.Errorf("getting working directory: %w", err)
	}

	cmd := exec.Command("task", "-t", taskfilePath, "--dir", workDir, "build")

	env := os.Environ()
	if skipValidation {
		env = append(env, "SKIP_VALIDATION_ARG=--skip-validation")
	}
	// The Taskfile starts another golem, which only learns a --config
	// selection through GOLEM_CONFIG_DIR.
	env, err = plugin.AppendConfigDir(env)
	if err != nil {
		return err
	}
	cmd.Env = env

	return Runner.RunCmd("task build (plugin)", cmd)
}
