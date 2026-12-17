package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// The keys that change something. One table drives both what a key does and
// which hints show, so a hint never offers what the key would not do.

const (
	labelUpdate    = "update"
	labelUpdateAll = "update all"
	labelInstall   = "install"
	labelQuit      = "quit"

	textKeepsLocked  = "This workspace keeps running its locked version %s."
	textIncompatible = "%s is not compatible with the running gol: it needs %s."
)

// binding is one key of one tab. targets names what the action would apply
// to, given the rows it is asked on (the marked rows, or the selected one);
// none means the key does not apply and its hint is hidden.
type binding struct {
	tab                tabID
	key, action, label string
	targets            func(items []PluginItem, rows []row) []target
}

var bindings = []binding{
	{tabInstalled, "i", verbInstall, labelInstall, missingRequired},
	{tabInstalled, "u", verbUpdate, labelUpdate, selectedIf(updatable)},
	{tabInstalled, "U", verbUpdate, labelUpdateAll, everyUpdatable},
	{tabInstalled, "e", verbDisable, verbDisable, unchanged(selectedIf(func(p PluginItem) bool {
		return p.Installed && p.Enabled && !p.Required && !p.broken()
	}))},
	{tabInstalled, "e", verbEnable, verbEnable, unchanged(selectedIf(func(p PluginItem) bool {
		return p.Installed && !p.Enabled && !p.broken()
	}))},
	{tabInstalled, "x", verbRemove, verbRemove, unchanged(selectedIf(func(p PluginItem) bool {
		return p.Installed && !p.Required
	}))},
	{tabInstalled, "b", verbRollback, "roll back", rollbacks},
	{tabInstalled, "f", verbReinstall, verbReinstall, unchanged(selectedIf(func(p PluginItem) bool {
		return p.Installed
	}))},
	{tabInstalled, "s", verbSync, "sync workspace", lockedWorkspace},
	{tabAvailable, "i", verbInstall, labelInstall, selectedAvailable},
	{tabUpdates, "u", verbUpdate, labelUpdate, selectedIf(updatable)},
	{tabUpdates, "U", verbUpdate, labelUpdateAll, everyUpdatable},
	{tabRepos, "a", verbRepoAdd, labelAdd, addTarget},
	{tabRepos, "x", verbRepoRemove, labelRemove, selectedRepo(removableRepo, removeRepoTarget)},
	{tabRepos, keyRefresh, verbRepoRefresh, labelRefresh, refreshTargets},
	{tabRepos, "h", verbRepoHooks, labelHook, selectedRepo(hooksSettable, hooksTarget)},
}

// unchanged drops the version an update would bring from targets of actions
// that change no version.
func unchanged(targets func([]PluginItem, []row) []target) func([]PluginItem, []row) []target {
	return func(items []PluginItem, rows []row) []target {
		out := targets(items, rows)
		for i := range out {
			out[i].to = ""
		}
		return out
	}
}

// rollbacks go from the active version to the previous one.
func rollbacks(_ []PluginItem, rows []row) []target {
	var targets []target
	for _, r := range rows {
		p := r.plugin
		if p == nil || !p.Installed || p.PreviousVersion == "" {
			continue
		}
		t := pluginTarget(*p)
		if p.ActiveVersion != "" {
			t.from = p.ActiveVersion
		}
		t.to = p.PreviousVersion
		if locked(p.Lock) {
			t.notes = []string{fmt.Sprintf(textKeepsLocked, p.Lock.Version)}
		}
		targets = append(targets, t)
	}
	return targets
}

func locked(l Lock) bool { return l.Status != "" && l.Status != lockUnlocked }

func updatable(p PluginItem) bool { return p.Installed && p.UpdateAvailable }

// missingRequired installs the required plugins that are missing by name,
// through the index, which knows their built-in repo.
func missingRequired(items []PluginItem, rows []row) []target {
	targets := selectedIf(func(p PluginItem) bool { return !p.Installed })(items, rows)
	for i := range targets {
		targets[i].repo, targets[i].from = "", ""
	}
	return targets
}

// selectedIf applies to each of the rows' plugins that ok holds for.
func selectedIf(ok func(PluginItem) bool) func([]PluginItem, []row) []target {
	return func(_ []PluginItem, rows []row) []target {
		var targets []target
		for _, r := range rows {
			if r.plugin != nil && ok(*r.plugin) {
				targets = append(targets, pluginTarget(*r.plugin))
			}
		}
		return targets
	}
}

// pluginTarget is an installed plugin as an action's target.
func pluginTarget(p PluginItem) target {
	t := target{name: p.Name, repo: p.Repo, from: p.InstalledVersion, how: howPlugin(p)}
	if p.UpdateAvailable {
		t.to = p.AvailableVersion
	}
	return t
}

// howPlugin says how a plugin's next install or update will be done, as far
// as the screen knows: the core asks before any hook runs.
func howPlugin(p PluginItem) string {
	switch {
	case p.Prebuilt:
		return howPrebuilt
	case p.SourceType == sourceRelease || p.SourceType == "":
		return howRelease
	default:
		return howSource
	}
}

const (
	howPrebuilt = "prebuilt release"
	howRelease  = "release; if it builds from source its hooks are asked for first"
	howSource   = "builds from source: runs hooks"
)

func everyUpdatable(items []PluginItem, _ []row) []target {
	var targets []target
	for _, p := range items {
		if updatable(p) {
			targets = append(targets, pluginTarget(p))
		}
	}
	return targets
}

func selectedAvailable(_ []PluginItem, rows []row) []target {
	var targets []target
	for _, r := range rows {
		if s := r.found; s != nil {
			t := target{name: s.Name, repo: s.Repo, to: s.LatestVersion, how: howRelease}
			if s.Compatibility == compatNot {
				t.warning = fmt.Sprintf(textIncompatible, s.Name, s.GolemVersion)
			}
			targets = append(targets, t)
		}
	}
	return targets
}

// lockedWorkspace names the workspace when some plugin is locked in it.
func lockedWorkspace(items []PluginItem, _ []row) []target {
	for _, p := range items {
		if p.Lock.Workspace != "" && p.Lock.Status != lockUnlocked {
			return []target{{name: p.Lock.Workspace, notes: lockedNotes(items, p.Lock.Workspace)}}
		}
	}
	return nil
}

// lockedNotes lists what the workspace locks, as a sync will leave it.
func lockedNotes(items []PluginItem, workspace string) []string {
	var notes []string
	for _, p := range items {
		if p.Lock.Workspace == workspace && locked(p.Lock) {
			notes = append(notes, oneLine(p.Name+" locked "+p.Lock.Version+" ("+p.Lock.Status+")"))
		}
	}
	return notes
}

// hint is one key and what it does.
type hint struct{ key, label string }

var (
	hintFilter = hint{"/", "filter"}
	hintHelp   = hint{"?", "help"}
	hintBack   = hint{"esc", "back"}
	hintMark   = hint{"space", "mark"}
	hintLog    = hint{"l", "log"}
)

// secondary keys give way to the filter hint when the bar is narrow.
var secondary = map[string]bool{"f": true, "s": true}

// hintsFor lists the hints that apply now, most wanted first; help is not
// among them, as it always shows.
func hintsFor(tab tabID, items []PluginItem, rows []row) []hint {
	var first, last []hint
	for _, b := range bindings {
		if b.tab != tab || len(b.targets(items, rows)) == 0 {
			continue
		}
		if secondary[b.key] {
			last = append(last, hint{b.key, b.label})
			continue
		}
		first = append(first, hint{b.key, b.label})
	}
	if markable(tab) {
		first = append(first, hintMark)
		last = append(last, hint{keyRefresh, labelRefreshRepos})
	}
	return append(append(first, hintFilter), append(last, hintLog)...)
}

// markable is a tab whose rows can be marked.
func markable(tab tabID) bool { return tab != tabRepos }

func renderHint(t theme, h hint) string {
	return t.fg(Brand).Bold(true).Render(h.key) + " " + t.fg(Muted).Render(h.label)
}

// hintBar draws the hints that fit in width, ending with help.
func hintBar(t theme, hints []hint, width int) string {
	const gap = "  "
	help := renderHint(t, hintHelp)
	room := width - 1 - ansi.StringWidth(help)
	var kept []string
	for _, h := range hints {
		drawn := renderHint(t, h)
		if need := ansi.StringWidth(drawn) + len(gap); need <= room {
			kept = append(kept, drawn)
			room -= need
		}
	}
	return " " + strings.Join(append(kept, help), gap)
}
