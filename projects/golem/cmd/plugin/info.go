package plugin

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
)

func newInfoCmd() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:               "info <name>",
		Short:             "Show details about an installed plugin",
		Args:              nameArgs(cobra.ExactArgs(1), "", &jsonOutput, installedName),
		ValidArgsFunction: completePluginNames,
		RunE: pluginRunE(func(cmd *cobra.Command, args []string) error {
			if jsonOutput {
				return runInfoJSON(cmd, args[0])
			}
			return runInfo(cmd, args[0])
		}),
	}
	cmd.Flags().BoolVar(&jsonOutput, jsonFlag, false, jsonFlagUsage)
	return cmd
}

// runInfo reports on one installed plugin.
//
// A directory that exists but cannot be loaded is *reported*, not turned into
// an error: refusing to say anything about a broken plugin is how a broken plugin's
// silence reached the one command a user runs to break it. Only a plugin that
// is not installed at all is an error, because that is a different fact.
func runInfo(cmd *cobra.Command, name string) error {
	if _, err := pluginpkg.ChildDir(config.PluginDir(), name); err != nil {
		return err
	}
	located, err := pluginpkg.LocateIn(config.PluginDir(), name)
	dir := located.Dir
	if errors.Is(err, pluginpkg.ErrNotInstalled) || dir == "" {
		return fmt.Errorf("plugin %q is not installed: %w (%w)", name, err, os.ErrNotExist)
	}

	w := cmd.OutOrStdout()

	p, discoverErr := pluginpkg.DiscoverOne(dir)
	if discoverErr == nil {
		c := loadCatalog()
		c.warnBeforeUpgrade(cmd.ErrOrStderr(), c.currentRepo(p.Manifest.Source))
		status, detail := pluginpkg.ResolveStatus(cmd.Root(), p)
		printInfoFields(w, p.Manifest, dir, status, singleLine(detail))
		printField(w, "Warning", c.reservedWarning(name, p.Manifest))
		printField(w, "Described", describedLine(p.Manifest))
		printField(w, "Note", workspaceOnlyNote(name))
		printField(w, "Note", c.unofferedNote(pluginRow{name: p.Manifest.Name, manifest: p.Manifest}))
		return nil
	}

	// The manifest may still be readable even though the plugin cannot load —
	// a name that disagrees with its directory, or a command that is not
	// there. Report everything that could be read, with a truthful status.
	if m, parseErr := pluginpkg.ParseManifest(filepath.Join(dir, pluginpkg.ManifestFileName)); parseErr == nil {
		printInfoFields(w, m, dir, pluginpkg.StatusInvalid, singleLine(discoverErr.Error()))
		return nil
	}

	printUnreadablePlugin(w, name, dir, discoverErr)
	return nil
}

// printUnreadablePlugin reports a directory whose manifest cannot be parsed at
// all, which leaves the directory name and the reason as the only known facts.
func printUnreadablePlugin(w io.Writer, name, dir string, reason error) {
	printField(w, "Name", name)
	printField(w, "Status", string(pluginpkg.StatusInvalid))
	printField(w, "Problem", singleLine(reason.Error()))
	printField(w, "Installed at", dir)
}

func printInfoFields(w io.Writer, m *pluginpkg.PluginManifest, dir string, status pluginpkg.Status, problem string) {
	printField(w, "Name", m.Name)
	printField(w, "Version", m.Version)
	printField(w, "Description", m.ShortDescription)
	printField(w, "Status", string(status))
	printField(w, "Problem", problem)
	printField(w, "Author", m.Author)
	printField(w, "Homepage", m.Homepage)
	printField(w, "Installed at", dir)
	printField(w, "Executable", m.Command)
	if m.Parent != "" {
		printField(w, "Parent", m.Parent)
		printField(w, "Usage", fmt.Sprintf("gol %s %s", m.Parent, m.Name))
	}
	if m.GolemMajor > 0 {
		printField(w, "Golem Major", strconv.Itoa(m.GolemMajor))
	}
	if m.GolemVersion != "" {
		printField(w, "Golem Version", cleanLine(m.GolemVersion))
	}
	printField(w, "Source", formatSource(m.Source))
	printAssetFields(w, m.Source)
	printField(w, "Platforms", formatPlatforms(m.Platforms))
	if len(m.Examples) > 0 {
		_, _ = fmt.Fprintf(w, "%-18s\n", "Examples:")
		for _, ex := range m.Examples {
			_, _ = fmt.Fprintf(w, "  %s\n", cleanText(ex))
		}
	}
}

// printField prints one field. A value is often a manifest's, so it is
// cleaned.
func printField(w io.Writer, label, value string) {
	if value == "" {
		return
	}
	_, _ = fmt.Fprintf(w, "%-18s %s\n", label+":", cleanText(value))
}

func formatSource(s *pluginpkg.SourceInfo) string {
	if s == nil {
		return ""
	}

	parts := []string{s.Type}
	if s.URL != "" {
		parts = append(parts, s.URL)
	}
	if s.Ref != "" {
		parts = append(parts, "@"+s.Ref)
	}
	return strings.Join(parts, " ")
}

// printAssetFields shows the release asset a plugin was installed from, the
// SHA-256 of the bytes that were installed, and the release tag and platform
// they were installed for, which is what `plugin update` checks a re-resolved
// asset against.
func printAssetFields(w io.Writer, s *pluginpkg.SourceInfo) {
	if s == nil {
		return
	}
	printField(w, "Asset", s.AssetURL)
	if s.SHA256 != "" {
		printField(w, "Asset SHA-256", "sha256:"+s.SHA256)
	}
	tag, platform, recorded := s.AssetRelease()
	if tag == "" {
		return
	}
	release := tag + " for " + platform
	if !recorded {
		release += " (inferred from the asset URL; recorded on the next update)"
	}
	printField(w, "Asset release", release)
}

func formatPlatforms(platforms []pluginpkg.Platform) string {
	if len(platforms) == 0 {
		return ""
	}

	entries := make([]string, 0, len(platforms))
	for _, p := range platforms {
		entries = append(entries, p.OS+"/"+p.Arch)
	}
	return strings.Join(entries, ", ")
}
