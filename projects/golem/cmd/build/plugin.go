package build

import (
	"fmt"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"

	"github.com/spf13/cobra"
)

// Package-level function variables for plugin build external calls.
var (
	buildPluginFn = builder.BuildPlugin
)

func newPluginCmd() *cobra.Command {
	var (
		pluginProjectDir   string
		pluginArtifactDir  string
		pluginNoDescriptor bool
	)

	cmd := &cobra.Command{
		Use:   "plugin <name>",
		Short: "Build a golem plugin",
		Long: `Build a golem plugin and package it as a distributable tar.gz.

This command orchestrates the full plugin build lifecycle:
  1. Reads the plugin's version.yaml to determine the version
  2. Runs the plugin's Taskfile 'build' task (compile, etc.)
  3. Stamps the computed version into plugin.yaml
  4. Creates a platform-specific tar.gz containing runtime files
  5. Places the tar.gz in the artifact directory
  6. Records the plugin in the repository's golem-plugins.yaml and writes the
     release descriptor to the artifact directory (skip with --no-descriptor)

The tar.gz includes plugin.yaml, bin/, README.md, Taskfile.yml, and other
runtime files. Source code (*.go), build files (go.mod, go.sum), and test
results are excluded from the archive. Test results are copied separately
to the artifact directory for SonarQube integration.

Examples:
  gol build plugin setup-dev
  gol build plugin plugin-manager
  gol build plugin repo-health --project-dir ./projects/golem-repo-health
  gol build plugin update-branches --artifact-dir ./out`,
		Args: cobra.ExactArgs(1),
		RunE: cmdlog.WrapRunE("build", wireRunners, func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if err := executePluginBuild(name, pluginProjectDir, pluginArtifactDir, pluginNoDescriptor); err != nil {
				return err
			}
			cmdlog.Println("Plugin build complete")
			return nil
		}),
	}

	cmd.Flags().StringVar(&pluginProjectDir, "project-dir", "", "Path to the plugin project directory (default: projects/golem-<name>)")
	cmd.Flags().StringVar(&pluginArtifactDir, "artifact-dir", "", "Artifact output directory (default: artifacts/projects/golem-<name>)")
	cmd.Flags().BoolVar(&pluginNoDescriptor, "no-descriptor", false, "Do not write the golem-plugins.yaml repository and release descriptors")

	return cmd
}

func executePluginBuild(name, projectDir, artifactDir string, noDescriptor bool) error {
	if projectDir == "" {
		projectDir = filepath.Join("projects", "golem-"+name)
	}
	if artifactDir == "" {
		artifactDir = filepath.Join("artifacts", "projects", "golem-"+name)
	}

	opts := builder.PluginBuildOptions{
		ProjectDir:     projectDir,
		PluginName:     name,
		ArtifactDir:    artifactDir,
		SkipValidation: skipBuildValidation,
		NoDescriptor:   noDescriptor,
	}

	cmdlog.Printf("Building plugin %s from %s\n", name, projectDir)

	if err := buildPluginFn(opts); err != nil {
		return fmt.Errorf("failed to build plugin: %w", err)
	}

	return nil
}
