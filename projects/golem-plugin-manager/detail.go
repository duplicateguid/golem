package main

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

const (
	labelWidth = 10
	hashShown  = 4
	hashWide   = 12

	labelRepo      = "Repo"
	labelInstalled = "Installed"
	labelAsset     = "Asset"
	labelHash      = "SHA-256"
	labelCommands  = "Commands"
	labelGolem     = "Golem"
	labelVersions  = "Versions"
	labelLock      = "Lock"
	labelRequired  = "Required"
	labelProblem   = "Problem"
	labelWarning   = "Warning"
	labelExamples  = "Examples"
	labelStatus    = "Status"
	labelRelease   = "Release"
	labelPlatforms = "Platforms"
	labelShadowed  = "Note"
	labelLayer     = "Layer"
	labelTrack     = "Track"
	labelHooks     = "Hooks"
	labelPlugins   = "Plugins"
	labelRefreshed = "Refreshed"
	labelError     = "Error"

	textUnknown   = "unknown"
	textNoLock    = "not in a locked workspace"
	textProtected = "cannot be disabled or removed"
	textGol       = "gol "
)

// infoState is what `plugin info` said of a plugin, once it has said it.
type infoState struct {
	doc *InfoDoc
	err string
}

// detail builds the lines of the detail pane.
type detail struct {
	t      theme
	g      glyphs
	width  int // of the text
	screen int // of the whole frame, which decides how much is said
	lines  []string
}

func newDetail(t theme, width, screen int) *detail {
	return &detail{t: t, g: t.glyphs(), width: max(1, width), screen: screen}
}

func (d *detail) add(line string) { d.lines = append(d.lines, line) }

// text adds wrapped text in a role.
func (d *detail) text(role Role, s string) {
	if s == "" {
		return
	}
	for _, line := range strings.Split(ansi.Wrap(s, d.width, " "), "\n") {
		d.add(d.t.fg(role).Render(line))
	}
}

// field adds a labelled value, wrapped under itself. extra, already styled,
// follows the value.
func (d *detail) field(label string, role Role, value, extra string) {
	if value == "" {
		return
	}
	wrapped := strings.Split(ansi.Wrap(value, max(1, d.width-labelWidth), " "), "\n")
	for i, line := range wrapped {
		if i > 0 {
			label = ""
		}
		d.add(d.t.fg(Muted).Render(fit(label, labelWidth, "")) + d.t.fg(role).Render(line))
	}
	d.follow(extra)
}

// follow puts extra after the last line, or under it when it does not fit.
func (d *detail) follow(extra string) {
	const gap = "  "
	if extra == "" {
		return
	}
	last := len(d.lines) - 1
	if ansi.StringWidth(d.lines[last])+len(gap)+ansi.StringWidth(extra) <= d.width {
		d.lines[last] += gap + extra
		return
	}
	d.add(strings.Repeat(" ", labelWidth) + extra)
}

// head is the name, its version and where an update would take it.
func (d *detail) head(name, version, newer string) {
	line := d.t.fg(Text).Bold(true).Render(name)
	if version != "" {
		line += " " + d.t.fg(Text).Render(version)
	}
	if newer != "" {
		line += " " + d.t.fg(Update).Render(d.g.arrow+" "+newer)
	}
	d.add(line)
}

func (d *detail) builtinPill(builtin bool) string {
	if !builtin {
		return ""
	}
	return d.t.pill(Info, badgeBuiltIn)
}

// pluginDetail describes an installed plugin, or a required one that is
// missing. info is nil until `plugin info` has answered.
func (d *detail) pluginDetail(p PluginItem, info *infoState, a rowActivity) {
	version, newer := headVersions(p)
	d.head(p.Name, version, newer)
	d.text(SubText, p.Desc)
	if a.Action != "" {
		d.text(Brand, gerund(a.Action)+" "+p.Name+d.g.ellipsis+" (l for log)")
	}
	d.add("")
	if !p.Installed {
		d.field(labelStatus, Danger, "not installed", "")
		d.required(p)
		d.field(labelProblem, Danger, p.HealthDetail, "")
		return
	}
	if !p.Enabled {
		d.field(labelStatus, Warning, badgeDisabled, "")
	}
	d.field(labelRepo, Info, p.Repo, d.builtinPill(p.Builtin))
	d.installedFrom(p, activeVersion(info))
	d.commands(p, info)
	d.compatibility(p.Compatibility)
	d.versions(p, activeVersion(info))
	d.lock(p.Lock)
	d.required(p)
	d.problem(p)
	d.examples(info)
}

// headVersions is the version to name and the one an update would bring. An
// update changes the active version, which in a locked workspace is not the
// one the row runs, so it is the one to show beside the newer.
func headVersions(p PluginItem) (version, newer string) {
	if !p.Installed {
		return "", ""
	}
	if !p.UpdateAvailable {
		return p.InstalledVersion, ""
	}
	if p.ActiveVersion != "" {
		return p.ActiveVersion, p.AvailableVersion
	}
	return p.InstalledVersion, p.AvailableVersion
}

// activeVersion is the version document of the version in use, nil when info
// does not say.
func activeVersion(info *infoState) *Version {
	if info == nil || info.doc == nil {
		return nil
	}
	for i, v := range info.doc.Plugin.Versions {
		if v.Active {
			return &info.doc.Plugin.Versions[i]
		}
	}
	return nil
}

func (d *detail) installedFrom(p PluginItem, v *Version) {
	source := VersionSource{Type: p.SourceType}
	if v != nil {
		source = v.Source
	}
	switch source.Type {
	case sourceRelease:
		d.release(source)
	case sourceLocal, "":
		d.field(labelInstalled, SubText, "local path "+p.Source, "")
	default:
		d.field(labelInstalled, SubText, source.Type+" "+p.Source, "")
	}
}

// release says which release a plugin came from, and as much of the asset as
// the width allows.
func (d *detail) release(s VersionSource) {
	parts := []string{strings.TrimSpace(sourceRelease + " " + s.ReleaseTag)}
	if d.screen < repoColumn {
		if s.SHA256 != "" {
			parts[0] += ", sha256 verified"
		}
		d.field(labelInstalled, SubText, parts[0], "")
		return
	}
	if s.Platform != "" {
		parts = append(parts, s.Platform)
	}
	if d.screen < descColumn && s.SHA256 != "" {
		parts = append(parts, "sha256 "+shortHash(s.SHA256, hashShown, d.g.ellipsis))
	}
	d.field(labelInstalled, SubText, strings.Join(parts, " "+d.g.sep+" "), "")
	if d.screen >= descColumn {
		d.field(labelAsset, Info, s.AssetURL, "")
		d.field(labelHash, SubText, shortHash(s.SHA256, hashWide, d.g.ellipsis), "")
	}
}

func shortHash(hash string, keep int, tail string) string {
	if len(hash) <= keep {
		return hash
	}
	return hash[:keep] + tail
}

func (d *detail) commands(p PluginItem, info *infoState) {
	switch {
	case info == nil:
		d.field(labelCommands, Muted, d.g.ellipsis, "")
	case info.doc == nil:
		d.field(labelCommands, Warning, "unavailable: "+info.err, "")
	default:
		d.field(labelCommands, SubText, d.commandList(p, info.doc.Plugin.Commands), "")
	}
}

func (d *detail) commandList(p PluginItem, commands []Command) string {
	names := make([]string, 0, len(commands))
	for _, c := range commands {
		names = append(names, c.Name)
	}
	root := textGol + p.commandWords()
	switch {
	case len(names) == 0:
		return root
	case d.screen < repoColumn:
		return strings.Join(names, " "+d.g.sep+" ")
	default:
		return root + " " + strings.Join(names, " | ")
	}
}

// compatibility shows the golem range and whether the running gol is in it.
func (d *detail) compatibility(c Compatibility) {
	role, verdict := Muted, "compatibility "+textUnknown
	with := ""
	if d.screen >= repoColumn && c.Running != "" {
		with = " with " + c.Running
	}
	switch c.Status {
	case compatCompatible:
		role, verdict = Success, d.g.check+" compatible"+with
	case compatNot:
		role, verdict = Danger, d.g.broken+" incompatible"+with
	}
	d.field(labelGolem, role, strings.TrimSpace(c.GolemVersion+"  "+verdict), "")
}

// orderedVersions is the active version, the previous one and then the others,
// newest first.
func orderedVersions(p PluginItem) []string {
	active := p.ActiveVersion
	if active == "" {
		active = p.InstalledVersion
	}
	var others []string
	for _, v := range p.InstalledVersions {
		if v != active && v != p.PreviousVersion {
			others = append(others, v)
		}
	}
	slices.SortFunc(others, func(a, b string) int {
		if compareSemver(a, b) {
			return -1
		}
		return 1
	})
	out := []string{active}
	if p.PreviousVersion != "" {
		out = append(out, p.PreviousVersion)
	}
	return append(out, others...)
}

func (d *detail) versions(p PluginItem, active *Version) {
	all := orderedVersions(p)
	if all[0] == "" {
		return
	}
	all[0] += " active"
	if p.PreviousVersion != "" {
		all[1] += " previous"
		if active != nil && !active.Verified {
			all[1] += " (kept until " + active.Version + " has run once)"
		}
	}
	d.field(labelVersions, SubText, strings.Join(all, " "+d.g.sep+" "), "")
}

func (d *detail) lock(l Lock) {
	where := ""
	if l.Workspace != "" {
		where = " " + d.g.sep + " " + l.Workspace
	}
	switch l.Status {
	case lockUnlocked, "":
		d.field(labelLock, Muted, textNoLock, "")
	case lockSatisfied:
		d.field(labelLock, Success, d.g.check+" locked "+l.Version+where, "")
	case lockMissing:
		d.field(labelLock, Warning, "locked "+l.Version+" is not installed"+where, "")
	case lockMismatch:
		d.field(labelLock, Warning, "installed bytes differ from the lock"+where, "")
	default:
		d.field(labelLock, Warning, l.Status+where, "")
	}
}

func (d *detail) required(p PluginItem) {
	if !p.Required {
		return
	}
	text := textProtected
	if p.RequiredBy != "" {
		text = p.RequiredBy + "; " + textProtected
	}
	d.field(labelRequired, Required, text, "")
}

func (d *detail) problem(p PluginItem) {
	text := p.HealthDetail
	if text == "" {
		text = p.Problem
	}
	if p.Health == healthReserved || p.Health == healthUnoffered {
		d.field(labelWarning, Warning, text, "")
		return
	}
	d.field(labelProblem, Danger, text, "")
}

func (d *detail) examples(info *infoState) {
	if d.screen < descColumn || info == nil || info.doc == nil {
		return
	}
	d.field(labelExamples, SubText, strings.Join(info.doc.Plugin.Examples, " "+d.g.sep+" "), "")
}

// availableDetail describes a plugin a repo offers and that is not installed.
func (d *detail) availableDetail(s SearchResult, a rowActivity) {
	d.head(s.Name, s.LatestVersion, "")
	d.text(SubText, s.ShortDescription)
	if a.Action != "" {
		d.text(Brand, gerund(a.Action)+" "+s.Name+d.g.ellipsis+" (l for log)")
	}
	d.add("")
	d.field(labelRelease, SubText, s.ReleaseTag, "")
	d.field(labelRepo, Info, s.Repo+" ("+s.Layer+" layer)", d.builtinPill(s.Builtin))
	d.field(labelPlatforms, SubText, strings.Join(s.Platforms, " "+d.g.sep+" "), "")
	d.compatibility(Compatibility{Status: s.Compatibility, GolemVersion: s.GolemVersion})
	if s.ShadowedBy != "" {
		d.field(labelShadowed, Warning, "not installable by name: "+s.ShadowedBy+" offers "+s.Name+
			"; install with --repo", "")
	}
}

// repoDetail describes a repo of the index.
func (d *detail) repoDetail(r Repo) {
	d.head(r.Repo, "", "")
	d.add("")
	d.field(labelLayer, SubText, r.Layer, d.builtinPill(r.Builtin))
	d.field(labelTrack, SubText, r.Track, "")
	d.field(labelHooks, SubText, r.Hooks, "")
	d.field(labelPlugins, SubText, strings.Join(r.Plugins, ", "), "")
	refreshed := r.Cache.FetchedAt
	if refreshed == "" {
		refreshed = "never"
	}
	d.field(labelRefreshed, SubText, refreshed, "")
	d.field(labelError, Danger, r.Cache.Error, "")
}

// layerDetail says what is wrong with the index, under whichever repo is
// selected: a layer's warning may be about entries that make no repo.
func (d *detail) layerDetail(layers []Layer) {
	notices := layerNotices(layers)
	if len(notices) == 0 {
		return
	}
	d.add("")
	for _, n := range notices {
		d.text(n.role, n.text)
	}
}
