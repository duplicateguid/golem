package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// The preview opens before every change, over the detail pane, and the hook
// consent replaces it when gol asks for one. Both scroll; their keys stay on
// the last line.

const (
	keyYes    = "y"
	keyNo     = "n"
	keyAlways = "a"
	keyOnce   = "o"

	// consentArm and previewArm are how long no key must have arrived, since
	// the dialog opened or since the last key it did not act on, before a key
	// answers it: a key meant for what was there before, or one of a burst of
	// typing, does not. previewArm is longer than the usual wait before a held
	// key starts repeating (500 to 660 ms), as a terminal may not mark the
	// repeats of enter.
	consentArm = time.Second
	previewArm = 700 * time.Millisecond

	textConfirm      = "enter confirm   esc cancel"
	textConsentKeys  = "a allow always   o allow once   n cancel"
	textReadFirst    = "scroll down to read the whole hook · n cancel"
	textCannotAllow  = "n cancel · cannot allow: "
	textNoHookShown  = "gol named no hook text to show"
	textNoDeps       = "Nothing else needs it: plugins do not declare dependencies."
	textRemoveFiles  = "Its files are deleted."
	textNotBuiltin   = "%s is not a built-in repo."
	textTrustsRepo   = "This runs code from %s on your machine. Allowing it trusts that repo's code, not only this command."
	textHookIn       = "in:"
	textHookWas      = "was:"
	textCancelled    = "Cancelled: the hook of %s was not run"
	textPreviewTitle = "%s %s?"
	textReadAll      = "scroll down to read it all · esc cancel"
	textSyncTitle    = "Sync this workspace?"
)

// detailOverlay is an overlay drawn over the detail pane, with its own
// border colour. Where one pane shows, it takes the whole width.
type detailOverlay interface {
	overlay
	border() Role
}

// overlayWidth is the width of the text inside a detail overlay.
func (m model) overlayWidth() int {
	l := m.layout()
	if l.single {
		return l.width - borderCells*2
	}
	return l.detailW - borderCells*2
}

// overlayHeight is how many lines a detail overlay shows.
func (m model) overlayHeight() int { return max(1, m.layout().paneH-borderCells) }

// scrolled shows body from scroll with footer pinned below, in height lines.
func scrolled(body, footer []string, height, scroll int) []string {
	room := max(1, height-len(footer))
	start := min(scroll, max(0, len(body)-room))
	end := min(len(body), start+room)
	lines := append([]string{}, body[start:end]...)
	for len(lines) < room {
		lines = append(lines, "")
	}
	return padded(append(lines, footer...))
}

// scrollLimit is the furthest body scrolls with footer lines below it.
func scrollLimit(body, footer []string, height int) int {
	return max(0, len(body)-max(1, height-len(footer)))
}

// wrapHard breaks s at width without dropping a character, keeping its
// lines, and styles each line.
func wrapHard(t theme, role Role, s string, width, indent int) []string {
	pad := strings.Repeat(" ", indent)
	var out []string
	for _, line := range strings.Split(s, "\n") {
		for _, part := range strings.Split(ansi.Hardwrap(line, max(1, width-indent), true), "\n") {
			out = append(out, pad+t.fg(role).Render(part))
		}
	}
	return out
}

// wrapWords wraps prose at spaces, breaking only a word longer than width.
func wrapWords(t theme, role Role, s string, width int) []string {
	var out []string
	for _, part := range strings.Split(ansi.Wrap(s, max(1, width), " "), "\n") {
		out = append(out, t.fg(role).Render(part))
	}
	return out
}

// Quiet period

// quietFor holds when msg may answer a dialog that has had no other key since
// the time given. A key the terminal reports as repeated never does.
func quietFor(since, now time.Time, msg tea.KeyPressMsg, period time.Duration) bool {
	return !msg.IsRepeat && now.Sub(since) >= period
}

// quietOverlay is an overlay whose answers wait for a quiet period.
type quietOverlay interface {
	restarted(now time.Time) overlay
}

// restartQuiet starts the quiet period of the open dialog again, for when
// keys went elsewhere or the dialog was not on screen.
func (m model) restartQuiet() model {
	if o, ok := m.overlay.(quietOverlay); ok {
		m.overlay = o.restarted(m.now())
	}
	return m
}

// Preview

type previewOverlay struct {
	action, label string
	targets       []target
	since         time.Time // the start of the quiet period
	scroll        int
}

func (p previewOverlay) border() Role { return Accent }

func (p previewOverlay) restarted(now time.Time) overlay {
	p.since = now
	return p
}

func (p previewOverlay) handleKey(m model, msg tea.KeyPressMsg) (model, tea.Cmd) {
	switch msg.String() {
	case keyEnter, keyYes:
		if quietFor(p.since, m.now(), msg, p.arm()) && p.read(m) {
			m.overlay = nil
			return m.enqueue(p.action, p.targets)
		}
		p.since = m.now()
	case keyEsc, keyNo:
		if !msg.IsRepeat {
			m.overlay = nil
			return m, nil
		}
	case keyUp, "k":
		p.scroll = max(0, p.scroll-1)
	case keyDown, "j":
		p.scroll = min(p.scroll+1, p.limit(m))
	case "pgdown", "end", "G":
		p.scroll = p.limit(m)
	default:
		p.since = m.now()
	}
	m.overlay = p
	return m, nil
}

// trusts holds for a preview that gives a repo's code leave to run: it is
// protected like the hook consent.
func (p previewOverlay) trusts() bool {
	return p.action == verbRepoHooks && len(p.targets) == 1 && p.targets[0].to == hooksAllow
}

// arm is the quiet period before the preview can be confirmed.
func (p previewOverlay) arm() time.Duration {
	if p.trusts() {
		return consentArm
	}
	return previewArm
}

// read holds unless the preview must be read to the end and has not been.
func (p previewOverlay) read(m model) bool { return !p.trusts() || p.scroll >= p.limit(m) }

// limit is the furthest the preview scrolls.
func (p previewOverlay) limit(m model) int {
	width := m.overlayWidth()
	return scrollLimit(p.body(m, width), p.footer(m, width, true), m.overlayHeight())
}

// footer is the keys, as tall whether or not the preview has been read.
func (p previewOverlay) footer(m model, width int, read bool) []string {
	keys := func(text string) []string { return wrapWords(m.theme, Muted, text, width) }
	lines := keys(textConfirm)
	if !read {
		lines = keys(textReadAll)
	}
	height := len(keys(textConfirm))
	if p.trusts() {
		height = max(height, len(keys(textReadAll)))
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	return lines
}

func (p previewOverlay) lines(m model, width int) []string {
	footer := p.footer(m, width-borderCells, p.read(m))
	return scrolled(p.body(m, width-borderCells), footer, m.overlayHeight(), p.scroll)
}

// title is "Update cluster?" or "Update 3 plugins?".
func (p previewOverlay) title() string {
	what := plural(len(p.targets), "plugin")
	if len(p.targets) == 1 {
		what = p.targets[0].name
	}
	switch p.action {
	case verbSync:
		return textSyncTitle
	case verbRepoHooks:
		return fmt.Sprintf(textPreviewTitle, capitalize(p.targets[0].to)+" the hooks of", what)
	}
	return fmt.Sprintf(textPreviewTitle, capitalize(p.label), what)
}

func (p previewOverlay) body(m model, width int) []string {
	t, g := m.theme, m.theme.glyphs()
	lines := wrapWords(t, Text, p.title(), width)
	for _, tg := range p.targets {
		lines = append(lines, "")
		head := tg.name
		if p.action == verbRepoHooks {
			head += "  " + labelHooks + ": " + tg.from + " " + g.arrow + " " + tg.to
		} else if tg.from != "" && tg.to != "" {
			head += "  " + tg.from + " " + g.arrow + " " + tg.to
		} else if v := tg.from + tg.to; v != "" {
			head += "  " + v
		}
		lines = append(lines, wrapHard(t, Brand, head, width, 0)...)
		lines = append(lines, previewField(t, labelRepo, tg.repo, width)...)
		if p.action == verbInstall || p.action == verbUpdate || p.action == verbReinstall {
			lines = append(lines, previewField(t, "How", tg.how, width)...)
		}
		if args, err := buildActionArgs(p.action, tg); err == nil {
			lines = append(lines, wrapHard(t, Muted, "$ "+textGol+strings.Join(withJSON(args), " "), width, 2)...)
		} else {
			lines = append(lines, wrapHard(t, Danger, err.Error(), width, 2)...)
		}
		for _, note := range tg.notes {
			lines = append(lines, wrapWords(t, SubText, oneLine(note), width)...)
		}
		if tg.warning != "" {
			lines = append(lines, wrapWords(t, Warning, oneLine(tg.warning), width)...)
		}
	}
	lines = append(lines, "")
	switch p.action {
	case verbRemove:
		lines = append(lines, wrapWords(t, Warning, textRemoveFiles+" "+textNoDeps, width)...)
	case verbDisable:
		lines = append(lines, wrapWords(t, SubText, textNoDeps, width)...)
	}
	return lines
}

func previewField(t theme, label, value string, width int) []string {
	if value == "" {
		return nil
	}
	return wrapHard(t, SubText, label+": "+value, width, 2)
}

// Hook consent

type consentOverlay struct {
	req    consentReq
	since  time.Time // the start of the quiet period
	scroll int
}

func (c consentOverlay) border() Role { return Warning }

func (c consentOverlay) restarted(now time.Time) overlay {
	c.since = now
	return c
}

// openConsent shows the first hook waiting for an answer.
func (m model) openConsent() model {
	if m.overlay != nil || len(m.consents) == 0 {
		return m
	}
	m.overlay = consentOverlay{req: m.consents[0], since: m.now()}
	m.consents = m.consents[1:]
	return m
}

// retry is the command an answer runs, or why there is none.
func (c consentOverlay) retry(always bool) ([]string, error) {
	cs := c.req.consent
	if cs.Hooks.Install == "" && cs.Hooks.Update == "" {
		return nil, fmt.Errorf("%s", textNoHookShown)
	}
	if cs.Plugin != c.req.job.target.name {
		return nil, errBadRetry
	}
	return retryArgs(cs, c.req.job, always)
}

// readAll holds once the last line of the hook has been on the screen.
func (c consentOverlay) readAll(m model) bool {
	return c.scroll >= c.limit(m)
}

// handleKey scrolls, or answers once the keys have been quiet. Every other
// key, and an answer that is not taken, starts the quiet period again.
func (c consentOverlay) handleKey(m model, msg tea.KeyPressMsg) (model, tea.Cmd) {
	switch msg.String() {
	case keyUp, "k":
		c.scroll = max(0, c.scroll-1)
	case keyDown, "j":
		c.scroll = min(c.scroll+1, c.limit(m))
	case "pgdown", "end", "G":
		c.scroll = c.limit(m)
	case keyEsc, keyNo, keyAlways, keyOnce:
		if quietFor(c.since, m.now(), msg, consentArm) {
			return c.answer(m, msg.String())
		}
		c.since = m.now()
	default:
		c.since = m.now()
	}
	m.overlay = c
	return m, nil
}

// answer cancels, or reruns the job with the hook allowed once it has been
// read and there is a retry for it.
func (c consentOverlay) answer(m model, key string) (model, tea.Cmd) {
	if key == keyEsc || key == keyNo {
		m.overlay = nil
		m.status = statusLine{fmt.Sprintf(textCancelled, c.req.consent.Plugin), Muted}
		return m.openConsent(), nil
	}
	args, err := c.retry(key == keyAlways)
	if err != nil || !c.readAll(m) {
		c.since = m.now()
		m.overlay = c
		return m, nil
	}
	m.overlay = nil
	cs, name := c.req.consent, c.req.job.target.name
	m.jobs = append(m.jobs, job{action: c.req.job.action, target: c.req.job.target, args: args, consent: &cs})
	m.markQueued(name, c.req.job.action)
	next, cmd := m.startNext()
	return next.openConsent(), cmd
}

// limit is the furthest the consent scrolls.
func (c consentOverlay) limit(m model) int {
	width := m.overlayWidth()
	return scrollLimit(c.body(m, width), c.footer(m, true, width), m.overlayHeight())
}

// footer is the keys, wrapped to width and as tall whether or not the hook
// has been read, so that reading it does not move the end.
func (c consentOverlay) footer(m model, read bool, width int) []string {
	keys := func(read bool) []string {
		text, role := textConsentKeys, Warning
		switch _, err := c.retry(false); {
		case err != nil:
			text, role = textCannotAllow+err.Error(), Danger
		case !read:
			text, role = textReadFirst, Muted
		}
		return wrapWords(m.theme, role, text, width)
	}
	lines := append([]string{""}, keys(read)...)
	for len(lines) < 1+max(len(keys(true)), len(keys(false))) {
		lines = append(lines, "")
	}
	return lines
}

func (c consentOverlay) lines(m model, width int) []string {
	body := c.body(m, width-borderCells)
	height := m.overlayHeight()
	read := c.scroll >= scrollLimit(body, c.footer(m, true, width-borderCells), height)
	return scrolled(body, c.footer(m, read, width-borderCells), height, c.scroll)
}

// versionPattern is what a plugin version looks like. The version of a
// consent is the package's own word, so anything else is left out of the
// sentence that says what will run.
var versionPattern = regexp.MustCompile(`^v?[0-9]{1,9}(\.[0-9]{1,9}){0,3}([-+][0-9A-Za-z.+-]{1,40})?$`)

// intro says why the hook is asked about.
func intro(cs Consent) string {
	who := cs.Plugin
	if versionPattern.MatchString(cs.Version) {
		who += " " + cs.Version
	}
	who += " from " + cs.Repo
	switch cs.Reason {
	case "hook-changed":
		return who + " changed its hook since you allowed it:"
	case "hook-new":
		return who + " has a hook you have not allowed yet:"
	default:
		return who + " builds from source and will run on your machine:"
	}
}

// body is everything the user decides on, nothing cut: the hooks in full,
// each beside the text that was approved before, where it ran and who it
// trusts.
func (c consentOverlay) body(m model, width int) []string {
	t, cs := m.theme, c.req.consent
	lines := wrapWords(t, Warning, "Allow hooks from "+cs.Repo+"?", width)
	lines = append(lines, "")
	lines = append(lines, wrapWords(t, Text, intro(cs), width)...)
	for _, kind := range []struct{ name, text string }{
		{verbInstall, cs.Hooks.Install}, {verbUpdate, cs.Hooks.Update},
	} {
		if kind.text == "" {
			continue
		}
		lines = append(lines, "", "  "+t.fg(Warning).Bold(true).Render(kind.name+":"))
		lines = append(lines, wrapHard(t, Text, kind.text, width, 4)...)
		if was := cs.Approved[kind.name]; was != "" && was != kind.text {
			lines = append(lines, "  "+t.fg(Muted).Render(textHookWas))
			lines = append(lines, wrapHard(t, Muted, was, width, 4)...)
		}
	}
	if cs.WorkingDir != "" {
		lines = append(lines, "", "  "+t.fg(Muted).Render(textHookIn))
		lines = append(lines, wrapHard(t, SubText, cs.WorkingDir, width, 4)...)
	}
	lines = append(lines, "")
	lines = append(lines, wrapWords(t, SubText, fmt.Sprintf(textNotBuiltin, cs.Repo), width)...)
	return append(lines, wrapWords(t, Warning, fmt.Sprintf(textTrustsRepo, cs.Repo), width)...)
}
