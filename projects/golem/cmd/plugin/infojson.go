package plugin

import (
	"errors"
	"os"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/spf13/cobra"
)

// `plugin info --json` (plugin spec §4.8): the installed plugin's `list` entry
// and its details, or what the cache knows of a plugin that is not installed.

type hooksDoc struct {
	Install string `json:"install"`
	Update  string `json:"update"`
}

type commandDoc struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Default     bool      `json:"default"`
	Flags       []flagDoc `json:"flags"` // empty unless the plugin described itself
	// Commands are a described command's own, absent for the manifest's.
	Commands []commandDoc `json:"commands,omitempty"`
}

type flagDoc struct {
	Name        string `json:"name"`
	Shorthand   string `json:"shorthand,omitempty"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Default     string `json:"default"`
}

type versionSourceDoc struct {
	Type       string `json:"type"`
	Repo       string `json:"repo"`
	ReleaseTag string `json:"releaseTag"`
	Platform   string `json:"platform"`
	AssetName  string `json:"assetName"`
	AssetURL   string `json:"assetUrl"`
	SHA256     string `json:"sha256"`
}

type versionDoc struct {
	Version     string           `json:"version"`
	Active      bool             `json:"active"`
	Previous    bool             `json:"previous"`
	Verified    bool             `json:"verified"`
	InstalledAt string           `json:"installedAt"`
	Source      versionSourceDoc `json:"source"`
	LockedBy    []string         `json:"lockedBy"`
}

// installedDetail is the list entry of an installed plugin and the rest.
type installedDetail struct {
	pluginEntry
	Author          string       `json:"author"`
	Homepage        string       `json:"homepage"`
	LongDescription string       `json:"longDescription"`
	Examples        []string     `json:"examples"`
	Platforms       []string     `json:"platforms"`
	Hooks           hooksDoc     `json:"hooks"`
	HooksSkipped    bool         `json:"hooksSkipped"`
	HookConsent     string       `json:"hookConsent"`
	Commands        []commandDoc `json:"commands"`
	Versions        []versionDoc `json:"versions"`
}

// availableDetail is what is known of a plugin that is not installed.
type availableDetail struct {
	Name             string           `json:"name"`
	ShortDescription string           `json:"shortDescription"`
	Repo             string           `json:"repo"`
	Builtin          bool             `json:"builtin"`
	Required         bool             `json:"required"`
	RequiredBy       string           `json:"requiredBy"`
	RequiredRange    string           `json:"requiredRange"`
	Described        bool             `json:"described"`
	Available        *availableDoc    `json:"available"`
	Compatibility    compatibilityDoc `json:"compatibility"`
	Platforms        []string         `json:"platforms"`
	HookConsent      string           `json:"hookConsent"`
}

type infoDoc struct {
	Schema    int  `json:"schema"`
	Installed bool `json:"installed"`
	Plugin    any  `json:"plugin"`
}

func runInfoJSON(cmd *cobra.Command, name string) error {
	w := cmd.OutOrStdout()
	c := loadCatalog()
	located, err := pluginpkg.LocateIn(config.PluginDir(), name)
	if errors.Is(err, pluginpkg.ErrNotInstalled) {
		detail, err := c.availableDetail(name)
		if err != nil {
			return fail(w, true, err)
		}
		c.warnBeforeUpgrade(cmd.ErrOrStderr(), detail.Repo)
		return writeJSON(w, infoDoc{Schema: jsonSchema, Plugin: detail})
	}
	if err != nil && !errors.Is(err, pluginpkg.ErrUnloadable) {
		return fail(w, true, err)
	}
	detail := c.installedDetail(cmd.Root(), name, located.Dir)
	c.warnBeforeUpgrade(cmd.ErrOrStderr(), detail.Repo)
	return writeJSON(w, infoDoc{Schema: jsonSchema, Installed: true, Plugin: detail})
}

// installedDetail describes the plugin in dir, which may not load.
func (c catalog) installedDetail(root *cobra.Command, name, dir string) installedDetail {
	var row pluginRow
	var m *pluginpkg.PluginManifest
	var described *pluginpkg.DescribeDoc
	p, err := pluginpkg.DiscoverOne(dir)
	if err == nil {
		m, described = p.Manifest, p.Described
		row = buildPluginRows(root, []*pluginpkg.DiscoveredPlugin{p}, nil)[0]
	} else {
		row = buildPluginRows(root, nil, []pluginpkg.UnloadablePlugin{{Dir: name, Path: dir, Reason: err}})[0]
	}
	row.facts = c.facts(row)
	detail := installedDetail{
		pluginEntry: row.toEntry(), Examples: []string{}, Platforms: []string{},
		HookConsent: c.consent(row.facts.Repo), Commands: []commandDoc{}, Versions: []versionDoc{},
	}
	if m != nil {
		detail.addManifest(m, dir, row.facts.Repo)
	}
	if described != nil {
		// The plugin's own description wins over its manifest (§4.8).
		detail.Commands = describedCommandDocs(described.Commands)
	}
	return detail
}

// describedCommandDocs are the documents of commands a plugin described.
func describedCommandDocs(cmds []pluginpkg.DescribedCommand) []commandDoc {
	out := make([]commandDoc, 0, len(cmds))
	for _, c := range cmds {
		d := commandDoc{Name: cleanLine(c.Name), Description: cleanLine(c.Description), Default: c.Default, Flags: []flagDoc{}}
		for _, f := range c.Flags {
			d.Flags = append(d.Flags, flagDoc{
				Name: cleanLine(f.Name), Shorthand: cleanLine(f.Shorthand), Type: cleanLine(f.Type),
				Description: cleanLine(f.Description), Default: cleanLine(f.Default),
			})
		}
		if len(c.Commands) > 0 {
			d.Commands = describedCommandDocs(c.Commands)
		}
		out = append(out, d)
	}
	return out
}

// addManifest fills in what only a loadable plugin's manifest says.
func (d *installedDetail) addManifest(m *pluginpkg.PluginManifest, dir, repo string) {
	d.Author, d.Homepage = cleanLine(m.Author), cleanLine(m.Homepage)
	d.LongDescription = cleanText(m.LongDescription)
	for _, ex := range m.Examples {
		d.Examples = append(d.Examples, cleanText(ex))
	}
	for _, p := range m.Platforms {
		d.Platforms = append(d.Platforms, cleanLine(p.OS+"/"+p.Arch))
	}
	if m.Hooks != nil {
		d.Hooks = hooksDoc{Install: cleanText(m.Hooks.Install), Update: cleanText(m.Hooks.Update)}
	}
	d.HooksSkipped = m.Prebuilt
	for _, s := range m.Subcommands {
		d.Commands = append(d.Commands, commandDoc{
			Name: cleanLine(s.Name), Description: cleanLine(s.Description), Default: s.Default, Flags: []flagDoc{},
		})
	}
	d.Versions = storedVersions(m.Name, repo)
	if len(d.Versions) == 0 {
		// A plugin outside the store has one version, the one in dir.
		d.Versions = []versionDoc{{
			Version: cleanLine(m.Version), Active: true, Verified: true, InstalledAt: modTime(dir),
			Source: versionSource(m.Source, repo), LockedBy: []string{},
		}}
	}
}

// storedVersions are the versions of name in the plugin store (§7.3).
func storedVersions(name, repo string) []versionDoc {
	versions, _ := pluginpkg.InstalledVersions(config.PluginDir(), name)
	out := make([]versionDoc, 0, len(versions))
	for _, v := range versions {
		out = append(out, versionDoc{
			Version: cleanLine(v.Version), Active: v.Active, Previous: v.Previous, Verified: v.Verified,
			InstalledAt: cleanLine(v.InstalledAt), Source: versionSource(v.Source, repo),
			LockedBy: cleanLines(pluginpkg.LockedBy(config.PluginDir(), name, v.Version)),
		})
	}
	return out
}

func versionSource(s *pluginpkg.SourceInfo, repo string) versionSourceDoc {
	doc := versionSourceDoc{Type: sourceLocal, Repo: repo}
	if s == nil {
		return doc
	}
	if s.Type != "" {
		doc.Type = cleanLine(s.Type)
	}
	tag, platform, _ := s.AssetRelease()
	doc.ReleaseTag, doc.Platform = cleanLine(tag), cleanLine(platform)
	doc.AssetName, doc.AssetURL = cleanLine(s.AssetName), cleanLine(s.AssetURL)
	doc.SHA256 = cleanLine(s.SHA256)
	return doc
}

// modTime is when the plugin directory was put in place, "" when unreadable.
func modTime(dir string) string {
	info, err := os.Stat(dir)
	if err != nil {
		return ""
	}
	return info.ModTime().UTC().Format(time.RFC3339)
}

// availableDetail describes a plugin that is indexed and not installed. A
// name no repo offers, or that is ambiguous, is an error.
func (c catalog) availableDetail(name string) (availableDetail, error) {
	entry, err := c.ix.Resolve(name, index.ResolveOpts{Offers: c.cache.Offers})
	if err != nil {
		return availableDetail{}, err
	}
	row := c.searchRow(name, entry)
	detail := availableDetail{
		Name: row.Name, ShortDescription: row.ShortDescription, Repo: entry.Repo, Builtin: entry.Trusted,
		Described: row.Described, Platforms: row.Platforms, HookConsent: c.consent(entry.Repo),
		Compatibility: compatibilityDoc{
			Status: compatUnknown, GolemVersion: row.GolemVersion, Running: index.CLIVersion,
		},
	}
	if req, ok := pluginpkg.FindRequirement(name); ok && req.Mandatory {
		detail.Required, detail.RequiredBy, detail.RequiredRange = true, req.Purpose, req.Range
	}
	if cr, ok := c.cache.Repo(entry.Repo); ok && row.ReleaseTag != "" {
		detail.Available = &availableDoc{
			Version: row.LatestVersion, ReleaseTag: row.ReleaseTag,
			FetchedAt: cr.FetchedAt, Stale: cr.Stale(nowFn()),
		}
	}
	return detail, nil
}
