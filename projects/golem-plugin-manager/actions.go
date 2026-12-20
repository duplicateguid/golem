package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Actions run one gol at a time, in the order they were confirmed. Each
// finished action is written to the log, says how it went in the status line
// and, once the queue is empty, the local state is read again.

const (
	resultConsent = "consent-required"
	resultFailed  = "failed"
	resultRefused = "refused"
	resultSkipped = "skipped"

	textDetails    = " · l for details"
	textNoConsent  = "gol asked for consent but sent no hook to show"
	textQuitPrompt = "%s: quit anyway? y/N"
	textQuitAgain  = "%s: press q again to quit"
	textRefusedArg = "%s %s was not run: %v"
)

// job is one gol invocation on one target. consent is set on the rerun that
// answers a consent.
type job struct {
	action  string
	target  target
	args    []string
	consent *Consent
}

// actionDoneMsg is a finished job and what gol said.
type actionDoneMsg struct {
	job    job
	doc    ActionDoc
	repo   RepoDoc // set for a repo action instead of doc
	stderr string
	err    error
}

// consentReq is a hook waiting for the user's answer, and the job that met it.
type consentReq struct {
	job     job
	consent Consent
}

// logEntry is one finished job in the log drawer.
type logEntry struct {
	command string
	stderr  []string
	results []statusLine
}

// coreVerb is the gol verb the screen's action runs.
func coreVerb(action string) string {
	if action == verbReinstall {
		return verbInstall
	}
	return action
}

// enqueue turns confirmed targets into jobs and starts the first. A target
// whose arguments are refused is reported and not run.
func (m model) enqueue(action string, targets []target) (model, tea.Cmd) {
	for _, t := range targets {
		args, err := buildActionArgs(action, t)
		if err != nil {
			m.status = statusLine{fmt.Sprintf(textRefusedArg, action, t.name, err), Danger}
			continue
		}
		m.jobs = append(m.jobs, job{action: action, target: t, args: args})
		m.markQueued(t.name, action)
	}
	m.marked = map[markRef]bool{}
	return m.startNext()
}

// markQueued gives a row the badge of a queued action, unless an action is
// running on it, whose badge stays.
func (m model) markQueued(name, action string) {
	if m.busy && len(m.jobs) > 0 && m.jobs[0].target.name == name {
		return
	}
	m.activity[name] = rowActivity{Action: action, Queued: true}
}

// startNext runs the first job of the queue unless one is running.
func (m model) startNext() (model, tea.Cmd) {
	if m.busy || len(m.jobs) == 0 {
		return m, nil
	}
	m.busy = true
	j := m.jobs[0]
	m.activity[j.target.name] = rowActivity{Action: j.action}
	cmds := []tea.Cmd{runJob(j, m.proc)}
	if !m.ticking {
		m.ticking = true
		cmds = append(cmds, tick())
	}
	return m, tea.Batch(cmds...)
}

func runJob(j job, p *process) tea.Cmd {
	return func() tea.Msg {
		if repoAction(j.action) {
			return runRepoJob(j, p)
		}
		doc, stderr, err := runAction(j.args, p)
		return actionDoneMsg{job: j, doc: doc, stderr: stderr, err: err}
	}
}

func runRepoJob(j job, p *process) actionDoneMsg {
	out, stderr, runErr := runGol(j.args, p)
	doc, err := decodeRepoDoc(j.action, out)
	if runErr != nil {
		err = runErr
	}
	return actionDoneMsg{job: j, repo: doc, stderr: stderr, err: err}
}

// handleActionDone records a finished job and moves the queue on.
func (m model) handleActionDone(msg actionDoneMsg) (model, tea.Cmd) {
	m.busy = false
	if len(m.jobs) > 0 {
		m.jobs = m.jobs[1:]
	}
	delete(m.activity, msg.job.target.name)
	results, failed, consents := outcomeOf(m.theme.glyphs(), msg)
	// A refresh of every repo has no row of its own to mark.
	if failed && msg.job.target.name != "" {
		m.activity[msg.job.target.name] = rowActivity{Failed: true}
	}
	for _, j := range m.jobs {
		if j.target.name == msg.job.target.name {
			m.markQueued(j.target.name, j.action)
			break
		}
	}
	for _, c := range consents {
		m.consents = append(m.consents, consentReq{job: msg.job, consent: c})
	}
	// The refresh the screen starts by itself speaks up only when it fails.
	quiet := msg.job.target.ifStale && !failed
	if !quiet {
		m.status = headline(results)
	}
	m.logs = append(m.logs, logEntry{
		command: textGol + strings.Join(withJSON(msg.job.args), " "),
		stderr:  splitLog(msg.stderr),
		results: results,
	})
	m.logScroll = 0
	if !m.drawer && !quiet {
		m.unseen++
	}
	if len(m.jobs) > 0 {
		return m.startNext()
	}
	return m.reloadData()
}

// headline is the result worth the status line: the first failure, else the
// first warning after a success, else the last result.
func headline(results []statusLine) statusLine {
	for _, role := range []Role{Danger, Warning} {
		for _, r := range results {
			if r.role == role {
				return r
			}
		}
	}
	if len(results) == 0 {
		return statusLine{}
	}
	return results[len(results)-1]
}

// splitLog is stderr as lines, without the empty ones at either end.
func splitLog(stderr string) []string {
	stderr = strings.Trim(stderr, "\n")
	if strings.TrimSpace(stderr) == "" {
		return nil
	}
	return strings.Split(stderr, "\n")
}

// outcomeOf says how a job went: one line per result, whether it failed, and
// the consents it asks for.
func outcomeOf(g glyphs, msg actionDoneMsg) (lines []statusLine, failed bool, consents []Consent) {
	action, name := msg.job.action, msg.job.target.name
	if repoAction(action) {
		lines, failed = repoOutcome(g, msg)
		return lines, failed, nil
	}
	for _, r := range msg.doc.Results {
		line, bad := resultLine(g, action, r)
		lines = append(lines, line)
		failed = failed || bad
		if r.Status == resultConsent && r.Consent != nil {
			consents = append(consents, *r.Consent)
		}
	}
	if len(msg.doc.Results) > 0 {
		return lines, failed, consents
	}
	if msg.err != nil {
		return []statusLine{failureLine(g, action, name, errMessage(msg.err))}, true, nil
	}
	return []statusLine{{fmt.Sprintf("%s %s %s done", g.check, capitalize(action), name), Success}}, false, nil
}

// resultLine is one result as the status line says it, and whether it failed.
func resultLine(g glyphs, action string, r ActionResult) (statusLine, bool) {
	switch r.Status {
	case resultConsent:
		if r.Consent == nil {
			return failureLine(g, action, r.Name, textNoConsent), true
		}
		return statusLine{fmt.Sprintf("%s %s %s needs consent to run its hooks", g.warn, r.Name, r.To), Warning}, false
	case resultFailed, resultRefused:
		return failureLine(g, action, r.Name, errorText(r.Error, r.Message)), true
	case resultSkipped:
		return statusLine{fmt.Sprintf("%s Skipped %s: %s", g.warn, r.Name, errorText(r.Error, r.Message)), Warning}, false
	default:
		return statusLine{g.check + " " + doneText(g, r), Success}, false
	}
}

func failureLine(g glyphs, action, name, message string) statusLine {
	return statusLine{fmt.Sprintf("%s %s %s failed: %s%s", g.broken, action, name, message, textDetails), Danger}
}

// doneText says what a result did: its status, which may be one this build
// does not know, its name and its versions.
func doneText(g glyphs, r ActionResult) string {
	text := capitalize(strings.ReplaceAll(r.Status, "-", " ")) + " " + r.Name
	switch {
	case r.From != "" && r.To != "" && r.From != r.To:
		return text + " " + r.From + " " + g.arrow + " " + r.To
	case r.To != "":
		return text + " " + r.To
	default:
		return text
	}
}

// codeText explains the error codes of the core. One not listed is shown as
// its text.
var codeText = map[string]string{
	"ambiguous-plugin":       "more than one repo offers this name; install it from the Available tab",
	"unknown-plugin":         "no repo offers this name; refresh the repos and try again",
	"required-plugin":        "a required plugin cannot be disabled or removed",
	"hooks-denied":           "hooks from this repo are denied (gol plugin repo hooks <repo> allow)",
	"hooks-changed-declined": "the changed hook was not allowed",
	"consent-required":       "its hooks need consent",
	"confirmation-required":  "gol wanted a confirmation",
	"not-installed":          "the plugin is not installed",
	"asset-changed":          "the release asset changed since it was installed",
	"checksum-mismatch":      "the download does not match its checksum",
	"download-failed":        "the download failed",
	"incompatible-platform":  "there is no build for this platform",
	"no-asset":               "the release has no asset for this platform",
	"no-previous-version":    "there is no previous version to go back to",
	"invalid-name":           "not a valid plugin name",
	"name-mismatch":          "the new release names another plugin",
	"lock-stale":             "the workspace lock is older than its declaration",
	"lock-missing-version":   "a locked version is not installed",
	"lock-unresolvable":      "no release of a locked plugin can be installed",
	"not-declared":           "the workspace does not declare this plugin",
	"repo-mismatch":          "the plugin is installed from another repo than the lock's",
	"not-prebuilt":           "a locked plugin must be a prebuilt release",
	"no-workspace":           "there is no workspace here",
	"builtin-repo":           "the repo is built in",
	"invalid-repo":           "not a repo of the form owner/name",
	"unknown-repo":           "not a repo you added",
	"refresh-failed":         "a repo could not be refreshed",
	"internal":               "gol failed unexpectedly",
}

// errorText is a result's error as one line: its message (or the result's),
// else the explanation of its code, else the code itself, with the code.
func errorText(e *DocError, message string) string {
	if e == nil {
		return oneLine(message)
	}
	text := oneLine(e.Message)
	if text == "" || text == unicodeGlyphs.ellipsis {
		text = oneLine(message)
	}
	if text == "" {
		text = codeText[e.Code]
	}
	switch {
	case text == "":
		return oneLine(e.Code)
	case e.Code == "" || strings.Contains(text, e.Code):
		return text
	default:
		return text + " (" + oneLine(e.Code) + ")"
	}
}

// errMessage is a failed command without a document, as one line.
func errMessage(err error) string {
	var failure *CoreError
	if !errors.As(err, &failure) {
		return oneLine(err.Error())
	}
	if failure.Message != "" {
		return errorText(&DocError{Code: failure.Code, Message: failure.Message}, "")
	}
	lines := splitLog(failure.Stderr)
	if len(lines) == 0 {
		return fmt.Sprintf("exit %d", failure.ExitCode)
	}
	return oneLine(lines[len(lines)-1])
}

// Quitting

// running counts the jobs started and queued.
func (m model) running() (started, queued int) {
	if len(m.jobs) == 0 {
		return 0, 0
	}
	if m.busy {
		return 1, len(m.jobs) - 1
	}
	return 0, len(m.jobs)
}

// quit leaves at once when no change is running or queued, and otherwise asks
// first. A refresh changes only the cache, so it is interrupted unasked.
func (m model) quit() (model, tea.Cmd) {
	changing := slices.ContainsFunc(m.jobs, func(j job) bool { return j.action != verbRepoRefresh })
	if changing && !m.confirmQuit {
		m.confirmQuit = true
		return m, nil
	}
	m.proc.interrupt()
	return m, tea.Quit
}

// handleQuitKey answers the quit question: y (or ctrl+c again) quits, any
// other key keeps the screen.
func (m model) handleQuitKey(key string) (model, tea.Cmd) {
	if key == "y" || key == keyCtrlC {
		return m.quit()
	}
	m.confirmQuit = false
	// The key went to the question, not to a dialog opened behind it.
	return m.restartQuiet(), nil
}

// quitPrompt is the quit question.
func (m model) quitPrompt() string {
	return fmt.Sprintf(textQuitPrompt, m.busySummary())
}

// busySummary says how many actions are running and queued.
func (m model) busySummary() string {
	started, queued := m.running()
	var parts []string
	if started > 0 {
		parts = append(parts, plural(started, "action")+" running")
	}
	if queued > 0 {
		parts = append(parts, fmt.Sprintf("%d queued", queued))
	}
	return strings.Join(parts, ", ")
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
