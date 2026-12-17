package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// The Repos tab's actions: add, remove, refresh and hook consent. They go
// through the same queue as the plugin actions, but gol answers each with a
// document of its own.

const (
	verbRepoAdd     = "repo-add"
	verbRepoRemove  = "repo-remove"
	verbRepoHooks   = "repo-hooks"
	verbRepoRefresh = "refresh"

	cmdRepo     = "repo"
	cmdAdd      = "add"
	cmdRemove   = "remove"
	cmdHooks    = "hooks"
	cmdRefresh  = "refresh"
	flagIfStale = "--if-stale"

	hooksAsk     = "ask"
	hooksAllow   = "allow"
	hooksDeny    = "deny"
	hooksTrusted = "trusted"

	refreshOK      = "ok"
	refreshSkipped = "skipped"

	keyRefresh  = "R"
	labelAdd    = "add repo"
	labelRemove = "remove repo"
	labelHook   = "hook consent"

	labelRefresh      = "refresh"
	labelRefreshRepos = "refresh repos"

	textAddPrompt = "add owner/name:"
	textAddKeys   = "enter add · esc cancel"

	textUntrusted   = "A repo you add is not trusted: its plugins run with your permissions. Add only repos you trust."
	textStayPlugins = "Plugins installed from it stay installed and keep updating from it."
	textInstalled   = "Installed from it: %s"
	textCovers      = "Covers: %s"
	textCoversNone  = "Covers no plugin yet: each hook is asked about the first time."
	textFirstRun    = "A hook of a covered plugin runs the first time without asking; a change to it is asked about."
	textDenyHooks   = "Every hook of this repo is refused."
	textForgetHooks = "The stored answer is forgotten: the next hook is asked about."
	textAlsoCovers  = "%s allow also covers %s, not listed when you confirmed; h changes it"
)

// RefreshRow is one repo of `gol plugin repo refresh --json`.
type RefreshRow struct {
	Repo    string `json:"repo"`
	Status  string `json:"status"`
	Plugins int    `json:"plugins"`
	Error   string `json:"error"`
}

// ManagerIndex is how the fetch of the plugin manager's index went.
type ManagerIndex struct {
	Status string `json:"status"`
	Error  string `json:"error"`
}

// RepoDoc is the document of `gol plugin repo add|remove|refresh|hooks`, as
// far as the screen reads it. The "repo" key, an object for add and a string
// for hooks, is read into Added for add only.
type RepoDoc struct {
	Schema          int          `json:"schema"`
	AlreadyPresent  bool         `json:"alreadyPresent"`
	InstalledFromIt []string     `json:"installedFromIt"`
	Hooks           string       `json:"hooks"`
	CoveredPlugins  []string     `json:"coveredPlugins"`
	Results         []RefreshRow `json:"results"`
	ManagerIndex    ManagerIndex `json:"managerIndex"`
	Added           Repo         `json:"-"`
	Error           *DocError    `json:"error"`
}

func repoAction(action string) bool {
	switch action {
	case verbRepoAdd, verbRepoRemove, verbRepoHooks, verbRepoRefresh:
		return true
	}
	return false
}

// validRepo holds for owner/name that gol can be handed.
func validRepo(repo string) bool {
	if !repoPattern.MatchString(repo) {
		return false
	}
	owner, name, _ := strings.Cut(repo, "/")
	return !dotsOnly(owner) && !dotsOnly(name)
}

func dotsOnly(s string) bool { return strings.Trim(s, ".") == "" }

// buildRepoArgs are the arguments, without --json, of a repo action. The repo
// and the decision follow "--", so neither is read as a flag.
func buildRepoArgs(action string, t target) ([]string, error) {
	args := []string{cmdPlugin, cmdRepo}
	if action == verbRepoRefresh {
		args = append(args, cmdRefresh)
		if t.ifStale {
			args = append(args, flagIfStale)
		}
		if t.name == "" {
			return args, nil
		}
	}
	if !validRepo(t.name) {
		return nil, errBadRepo
	}
	switch action {
	case verbRepoAdd:
		args = append(args, cmdAdd)
	case verbRepoRemove:
		args = append(args, cmdRemove)
	case verbRepoHooks:
		if !slices.Contains([]string{hooksAsk, hooksAllow, hooksDeny}, t.to) {
			return nil, errUnknownVerb
		}
		return buildHooksArgs(append(args, cmdHooks), t)
	}
	return append(args, argsEnd, t.name), nil
}

// buildHooksArgs ends the arguments of a consent change. An allow names each
// plugin the preview showed as covered, so that gol covers exactly those (spec
// §5.9 ruling 3a); each name is joined to its flag and checked first.
func buildHooksArgs(args []string, t target) ([]string, error) {
	if t.to == hooksAllow {
		for _, name := range t.covered {
			if !namePattern.MatchString(name) {
				return nil, errBadName
			}
			args = append(args, flagPlugin+"="+name)
		}
	}
	return append(args, argsEnd, t.name, t.to), nil
}

// coverable are the names of a repo that an allow can cover: a plugin with any
// other name cannot be installed.
func coverable(names []string) []string {
	var kept []string
	for _, name := range names {
		if namePattern.MatchString(name) {
			kept = append(kept, name)
		}
	}
	return kept
}

// decodeRepoDoc reads and cleans the document of a repo action.
func decodeRepoDoc(action string, out []byte) (RepoDoc, error) {
	var doc RepoDoc
	if err := decode(out, "repo result", &doc); err != nil {
		return doc, err
	}
	if action != verbRepoAdd {
		return doc, nil
	}
	var added struct {
		Repo Repo `json:"repo"`
	}
	err := decode(out, "repo result", &added)
	doc.Added = added.Repo
	return doc, err
}

// Keys

// removableRepo is a repo the user added.
func removableRepo(r Repo) bool { return r.Removable && !r.Builtin }

func hooksSettable(r Repo) bool { return !r.Builtin && r.Hooks != hooksTrusted }

// nextHooks is the answer `h` moves to: ask, allow, deny and round again.
func nextHooks(current string) string {
	switch current {
	case hooksAsk:
		return hooksAllow
	case hooksAllow:
		return hooksDeny
	default:
		return hooksAsk
	}
}

// selectedRepo applies to the selected repo when ok holds for it.
func selectedRepo(ok func(Repo) bool, as func([]PluginItem, Repo) target) func([]PluginItem, []row) []target {
	return func(items []PluginItem, rows []row) []target {
		for _, r := range rows {
			if r.source != nil && ok(*r.source) {
				return []target{as(items, *r.source)}
			}
		}
		return nil
	}
}

func addTarget([]PluginItem, []row) []target { return []target{{}} }

// refreshTargets is the selected repo, or every repo when none is selected.
func refreshTargets(_ []PluginItem, rows []row) []target {
	for _, r := range rows {
		if r.source != nil {
			return []target{{name: r.source.Repo}}
		}
	}
	return []target{{}}
}

func removeRepoTarget(items []PluginItem, r Repo) target {
	t := target{name: r.Repo}
	var from []string
	for _, p := range items {
		if p.Installed && strings.EqualFold(p.Repo, r.Repo) {
			from = append(from, p.Name)
		}
	}
	if len(from) > 0 {
		t.notes = append(t.notes, fmt.Sprintf(textInstalled, oneLine(strings.Join(from, ", "))))
	}
	t.notes = append(t.notes, textStayPlugins)
	return t
}

// hooksTarget is the change `h` asks for. An allow says which plugins it
// covers and what trusting the repo means before it runs.
func hooksTarget(_ []PluginItem, r Repo) target {
	t := target{name: r.Repo, from: r.Hooks, to: nextHooks(r.Hooks)}
	switch t.to {
	case hooksAllow:
		covers := textCoversNone
		t.covered = coverable(r.Plugins)
		if len(t.covered) > 0 {
			covers = fmt.Sprintf(textCovers, strings.Join(t.covered, ", "))
		}
		t.notes = []string{covers, textFirstRun}
		t.warning = fmt.Sprintf(textTrustsRepo, r.Repo)
	case hooksDeny:
		t.notes = []string{textDenyHooks}
	default:
		t.notes = []string{textForgetHooks}
	}
	return t
}

// Adding a repo

// addInput is the inline input of `a`.
type addInput struct{ text, err string }

func (m model) handleAddKey(msg tea.KeyPressMsg) (model, tea.Cmd) {
	in := *m.adding
	switch msg.String() {
	case keyEsc:
		m.adding = nil
		return m, nil
	case keyEnter:
		return m.submitAdd()
	case "backspace":
		if r := []rune(in.text); len(r) > 0 {
			in.text = string(r[:len(r)-1])
		}
		in.err = ""
	case "ctrl+u":
		in = addInput{}
	default:
		return m.typeAdd(msg.Text), nil
	}
	m.adding = &in
	return m, nil
}

// typeAdd appends typed or pasted text to the input.
func (m model) typeAdd(text string) model {
	if m.adding == nil || text == "" {
		return m
	}
	m.adding = &addInput{text: m.adding.text + oneLine(text)}
	return m
}

// submitAdd opens the preview of adding what was typed, or says why not. The
// preview waits for its own quiet period, so a held enter does not confirm it.
func (m model) submitAdd() (model, tea.Cmd) {
	repo := strings.TrimSpace(m.adding.text)
	if !validRepo(repo) {
		m.adding = &addInput{text: m.adding.text, err: errBadRepo.Error()}
		return m, nil
	}
	m.adding = nil
	m.overlay = previewOverlay{action: verbRepoAdd, label: labelAdd, since: m.now(),
		targets: []target{{name: repo, notes: []string{textUntrusted}}}}
	return m, nil
}

// addLines is the input as the top of the list shows it, keeping the end of
// what was typed in view.
func (m model) addLines(inner int) []string {
	t := m.theme
	typed := m.adding.text + "_"
	if r := []rune(typed); len(r) > inner-borderCells {
		typed = string(r[len(r)-max(1, inner-borderCells):])
	}
	lines := []string{" " + t.fg(Brand).Bold(true).Render(textAddPrompt), " " + t.fg(Text).Render(typed)}
	if m.adding.err != "" {
		lines = append(lines, padded(wrapWords(t, Danger, m.adding.err, inner-borderCells))...)
	}
	return append(lines, padded(wrapWords(t, Muted, textAddKeys, inner-borderCells))...)
}

// Refresh

// refresh queues a refresh unless the same one is running or queued. It needs
// no preview: it changes only the cache.
func (m model) refresh(t target) (model, tea.Cmd) {
	args, err := buildRepoArgs(verbRepoRefresh, t)
	if err != nil {
		m.status = statusLine{fmt.Sprintf(textRefusedArg, verbRepoRefresh, t.name, err), Danger}
		return m, nil
	}
	for _, j := range m.jobs {
		if slices.Equal(j.args, args) {
			return m, nil
		}
	}
	m.jobs = append(m.jobs, job{action: verbRepoRefresh, target: t, args: args})
	m.markQueued(t.name, verbRepoRefresh)
	return m.startNext()
}

// refreshing holds while a refresh runs.
func (m model) refreshing() bool {
	return m.busy && len(m.jobs) > 0 && m.jobs[0].action == verbRepoRefresh
}

// autoRefresh refreshes once, when the screen first finds the cache stale.
func (m model) autoRefresh(doc RepoListDoc) (model, tea.Cmd) {
	if m.autoChecked {
		return m, nil
	}
	m.autoChecked = true
	stale := slices.ContainsFunc(doc.Repos, func(r Repo) bool { return r.Cache.Stale || r.Cache.Status == cacheNone })
	if !stale {
		return m, nil
	}
	return m.refresh(target{ifStale: true})
}

// repoActivity is what is being done to a repo's row: its own action, or a
// refresh of every repo.
func (m model) repoActivity(repo string) rowActivity {
	if a, ok := m.activity[repo]; ok {
		return a
	}
	return m.activity[""]
}

// Results

// repoVerbs are the repo actions as a sentence says them.
var repoVerbs = map[string]string{
	verbRepoAdd: labelAdd, verbRepoRemove: labelRemove, verbRepoHooks: "set hooks of", verbRepoRefresh: labelRefresh,
}

// repoOutcome says how a repo action went.
func repoOutcome(g glyphs, msg actionDoneMsg) (lines []statusLine, failed bool) {
	switch msg.job.action {
	case verbRepoRefresh:
		if len(msg.repo.Results) > 0 {
			return refreshLines(g, msg.repo)
		}
	case verbRepoAdd:
		if msg.repo.Added.Repo != "" {
			return addedLines(g, msg)
		}
	}
	if msg.err != nil {
		name := msg.job.target.name
		if name == "" {
			name = "every repo"
		}
		return []statusLine{failureLine(g, repoVerbs[msg.job.action], name, errMessage(msg.err))}, true
	}
	return successLines(g, msg), false
}

func successLines(g glyphs, msg actionDoneMsg) []statusLine {
	name, doc := msg.job.target.name, msg.repo
	switch msg.job.action {
	case verbRepoRemove:
		text := g.check + " Removed " + name
		if len(doc.InstalledFromIt) > 0 {
			text += "; still installed from it: " + oneLine(strings.Join(doc.InstalledFromIt, ", "))
		}
		return []statusLine{{text, Success}}
	case verbRepoHooks:
		return hooksLines(g, msg.job.target, doc)
	default:
		return []statusLine{{g.check + " " + capitalize(repoVerbs[msg.job.action]) + " " + name + " done", Success}}
	}
}

// hooksLines says what was stored. An allow that showed no plugin names none,
// and gol then records what the repo offers when the command runs, so a name
// the preview did not list is warned about.
func hooksLines(g glyphs, t target, doc RepoDoc) []statusLine {
	text := g.check + " Hooks of " + t.name + ": " + oneLine(doc.Hooks)
	if doc.Hooks != hooksAllow {
		return []statusLine{{text, Success}}
	}
	covers := textCoversNone
	if len(doc.CoveredPlugins) > 0 {
		covers = fmt.Sprintf(textCovers, oneLine(strings.Join(doc.CoveredPlugins, ", ")))
	}
	lines := []statusLine{{text + ". " + covers, Success}}
	var unseen []string
	for _, name := range doc.CoveredPlugins {
		if !slices.Contains(t.covered, name) {
			unseen = append(unseen, name)
		}
	}
	if len(unseen) > 0 {
		warning := fmt.Sprintf(textAlsoCovers, g.warn, oneLine(strings.Join(unseen, ", ")))
		// The warning is the line the status shows.
		lines = append(lines, statusLine{warning, Warning})
	}
	return lines
}

func addedLines(g glyphs, msg actionDoneMsg) ([]statusLine, bool) {
	repo := oneLine(msg.repo.Added.Repo)
	if msg.err != nil {
		text := fmt.Sprintf("%s Added %s, but: %s%s", g.warn, repo, errMessage(msg.err), textDetails)
		return []statusLine{{text, Warning}}, false
	}
	if msg.repo.AlreadyPresent {
		return []statusLine{{g.check + " " + repo + " is already in the plugin index", Success}}, false
	}
	text := g.check + " Added " + repo
	if len(msg.repo.Added.Plugins) > 0 {
		text += "; it offers: " + oneLine(strings.Join(msg.repo.Added.Plugins, ", "))
	}
	return []statusLine{{text, Success}}, false
}

// refreshLines is a line per repo that was tried, then the count.
func refreshLines(g glyphs, doc RepoDoc) (lines []statusLine, failed bool) {
	done := 0
	for _, r := range doc.Results {
		switch r.Status {
		case refreshSkipped:
		case refreshOK:
			done++
			lines = append(lines, statusLine{fmt.Sprintf("%s %s: %s", g.check, oneLine(r.Repo),
				plural(r.Plugins, "plugin")), Success})
		default:
			failed = true
			lines = append(lines, failureLine(g, labelRefresh, oneLine(r.Repo), oneLine(r.Error)))
		}
	}
	if doc.ManagerIndex.Status == cacheError {
		lines = append(lines, statusLine{g.warn + " plugin manager index: " + oneLine(doc.ManagerIndex.Error), Warning})
	}
	if !failed {
		summary := g.check + " Repo data is up to date"
		if done > 0 {
			summary = g.check + " Refreshed " + plural(done, "repo")
		}
		lines = append(lines, statusLine{summary, Success})
	}
	return lines, failed
}
