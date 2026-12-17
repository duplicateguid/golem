package plugin

import (
	"fmt"
	"slices"
	"strings"

	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/spf13/cobra"
)

// corePluginsMarker stands in a command's long help for the names of the
// plugins that follow the gol release.
const corePluginsMarker = "{{core-plugins}}"

// nameCorePlugins names the core-track plugins where cmd's long help has
// [corePluginsMarker]: the seed's while the command is built, and those of the
// installed plugin manager's index too once the help is shown, so that no file
// is read while gol starts.
func nameCorePlugins(cmd *cobra.Command) {
	template := cmd.Long
	fill := func(names []string) string {
		return strings.Replace(template, corePluginsMarker, strings.Join(names, ", "), 1)
	}
	cmd.Long = fill(seedPlugins(index.TrackCore))
	cmd.SetHelpFunc(func(c *cobra.Command, args []string) {
		c.Long = fill(pluginpkg.BuiltInPlugins(index.TrackCore))
		above := c.Parent()
		if above == nil {
			above = &cobra.Command{}
		}
		above.HelpFunc()(c, args)
	})
}

// seedPlugins returns the names the seed lists for repos of track.
func seedPlugins(track index.Track) []string {
	var names []string
	for _, e := range index.Seed() {
		if e.Track == track {
			names = append(names, e.Provides...)
		}
	}
	slices.Sort(names)
	return names
}

// seedEntry returns the seed entry for repo.
func seedEntry(repo string) (index.RepoEntry, bool) {
	for _, e := range index.Seed() {
		if strings.EqualFold(e.Repo, repo) {
			return e, true
		}
	}
	return index.RepoEntry{}, false
}

// requiredPluginsHelp describes, from the requirements and the seed, where
// each plugin gol requires is installed from (§1.7: generated, not named in
// code).
func requiredPluginsHelp() string {
	var b strings.Builder
	for _, req := range pluginpkg.MandatoryPlugins() {
		e, ok := seedEntry(req.Repo)
		if !ok {
			continue
		}
		_, short, _ := strings.Cut(e.Repo, "/")
		tag := strings.NewReplacer("{name}", req.Name, "{version}", "<version>").Replace(e.TagPattern)
		_, _ = fmt.Fprintf(&b, `  %s, required for %s,
  is released from %s (track %s, tags %s):
  a bare %q installs the newest release in range %s, whatever this golem's
  version is. Drafts and prereleases are passed over.
  While that repository has no such release, install it from a checkout or
  with --from-source:
  gol plugin install <%s checkout>/projects/golem-%s
  gol plugin install %s --from-source %s
`, req.Name, req.Purpose, e.Repo, e.Track, tag, req.Name, req.Range, short, req.Name, req.Name, e.Repo)
	}
	return b.String()
}

// requiredUpdateHelp is update's counterpart of requiredPluginsHelp.
func requiredUpdateHelp() string {
	var b strings.Builder
	for _, req := range pluginpkg.MandatoryPlugins() {
		_, _ = fmt.Fprintf(&b, "\n\nA release install of %s follows the newest stable %s release in range %s.",
			req.Name, req.Repo, req.Range)
	}
	return b.String()
}
