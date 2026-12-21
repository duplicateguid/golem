package plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

// Hook consent (plugin spec §5, B5 and B10). A lifecycle hook is shell from
// the plugin's package, run with the user's permissions. Hooks of plugins from
// a built-in repo, and from a local path, run as they always did; a hook from
// any other repo runs only once the user has allowed it.

// Stored decisions for a repo's hooks, and what `gol plugin repo hooks` takes.
const (
	HooksAllow = "allow"
	HooksDeny  = "deny"
	HooksAsk   = "ask"
)

// The hook kinds of a manifest.
const (
	HookInstall = "install"
	HookUpdate  = "update"
)

// Why consent is needed (§5.6).
const (
	ReasonRepoNotAllowed = "repo-not-allowed"
	ReasonHookChanged    = "hook-changed"
	ReasonHookNew        = "hook-new"
)

// The error codes of a hook that did not run (§4.9).
const (
	CodeConsentRequired      = "consent-required"
	CodeHooksDenied          = "hooks-denied"
	CodeHooksChangedDeclined = "hooks-changed-declined"
)

// How a stored decision was made.
const (
	howPrompt  = "prompt"
	howFlag    = "flag"
	howCommand = "command"
)

// ConsentFileName is where the decisions are kept until the state file of
// the versioned store takes them over (§5.3).
const ConsentFileName = "plugin-consent.json"

const (
	answerYes      = "y"
	answerYesLong  = "yes"
	answerOnce     = "o"
	answerOnceLong = "once"

	promptChoices   = "[y]es always / [o]nce / [N]o"
	allowCommandFmt = "`gol plugin repo hooks %s allow`"

	// trustLineFmt states what an allowance trusts (§5.9): the approved text
	// is the command only, not what it runs.
	trustLineFmt = "This runs code from %s on your machine. " +
		"Allowing it trusts that repo's code, not only this command."
	unknownRepo = "an unknown repo"
	// localKeyPrefix keeps the key of a source that is not on github.com from
	// ever reading as an "owner/name", which a built-in repo could match.
	localKeyPrefix = "./"
)

// gitSchemes are the URL schemes git fetches from github.com with.
var gitSchemes = []string{"https", "http", "ssh", "git", "git+ssh", "ssh+git"}

// errRepoURL: a github.com URL that does not name exactly one repo.
var errRepoURL = errors.New("unsupported GitHub URL")

// Kinds of hook refusal, for errors.Is.
var (
	// ErrConsentRequired: a hook needs consent that could not be asked for.
	ErrConsentRequired = errors.New("hook consent required")
	// ErrHooksDenied: the user denied the repo's hooks.
	ErrHooksDenied = errors.New("hooks denied")
	// ErrHooksChangedDeclined: the user declined a hook that changed since
	// they allowed the repo.
	ErrHooksChangedDeclined = errors.New("changed hook declined")
)

var (
	// repoTrustedFn reports whether repo is built in. A seam for tests.
	repoTrustedFn = repoTrusted
	// consentNow is the clock decisions are stamped with.
	consentNow = time.Now
)

// HookPolicy is what an install or update may do about a hook that needs
// consent.
type HookPolicy struct {
	// Allow runs hooks from any repo not denied, for this run (--allow-hooks).
	Allow bool
	// Remember stores the allowance and the hook texts (--remember).
	Remember bool
	// Ask shows prompt and returns the answer typed. Nil when no one can be
	// asked: no terminal, or --json.
	Ask func(prompt string) (string, error)
	// Only, when not empty, holds the [HookSHA256] of the hooks that may run
	// (--allow-hook-sha256): any other hook needing consent is refused, and
	// nothing is asked.
	Only []string
}

// HookSHA256 is the digest of a hook's text as it is compared with an
// approved one (§5.6).
func HookSHA256(text string) string {
	sum := sha256.Sum256([]byte(normalizeHook(text)))
	return hex.EncodeToString(sum[:])
}

// HookTexts are the hook commands of a manifest.
type HookTexts struct {
	Install string
	Update  string
}

// HookConsent describes a hook that is waiting for consent (§4.9).
type HookConsent struct {
	Repo, Plugin, Version string
	// Kind is the hook about to run, HookInstall or HookUpdate.
	Kind   string
	Reason string
	Hooks  HookTexts
	// Approved maps a hook kind to the text allowed earlier.
	Approved   map[string]string
	WorkingDir string
}

// SHA256 is the [HookSHA256] of the hook that is waiting to run.
func (c *HookConsent) SHA256() string {
	if c.Kind == HookInstall {
		return HookSHA256(c.Hooks.Install)
	}
	return HookSHA256(c.Hooks.Update)
}

// ConsentError is a hook that did not run because consent was refused or
// could not be asked for. Nothing was changed for the plugin.
type ConsentError struct {
	// Consent is set when consent is pending (ErrConsentRequired).
	Consent *HookConsent
	code    string
	kind    error
	msg     string
}

func (e *ConsentError) Error() string { return e.msg }
func (e *ConsentError) Unwrap() error { return e.kind }

// Code is the error code a --json result reports.
func (e *ConsentError) Code() string { return e.code }

// approvedHook is the text of a hook that was allowed, and when.
type approvedHook struct {
	Text string `json:"text"`
	At   string `json:"at"`
}

// consentRecord is the stored decision about one repo's hooks.
type consentRecord struct {
	Hooks     string                             `json:"hooks"`
	DecidedAt string                             `json:"decidedAt,omitempty"`
	How       string                             `json:"how,omitempty"`
	Approved  map[string]map[string]approvedHook `json:"approved,omitempty"`
	// CoveredPlugins are the plugins the repo offered when `repo hooks
	// allow` was given: the ones whose first hook run needs no question.
	CoveredPlugins []string `json:"coveredPlugins,omitempty"`
}

// consentFile is every stored decision, by repo.
type consentFile map[string]*consentRecord

// consentPath is the file decisions were kept in before the store's state
// file took them over (§5.3). A decision still in it is read, under any in
// the state, and moved into the state at the next change.
func consentPath() string { return filepath.Join(config.ConfigDir(), ConsentFileName) }

// consentStore is the store whose state holds the decisions.
func consentStore() (*store.Store, error) {
	return store.Open(config.PluginStoreDir())
}

// errFmtReadConsent reads a consent source for an error message.
const errFmtReadConsent = "reading hook consent %s: %w"

// loadConsent reads every stored decision, lock-free.
func loadConsent() (consentFile, error) {
	s, err := consentStore()
	if err != nil {
		return nil, err
	}
	st, err := s.State()
	if err != nil {
		return nil, fmt.Errorf("reading hook consent: %w", err)
	}
	return consentOf(st)
}

// consentOf is the decisions of st, over those of a consent file not yet
// moved into it.
func consentOf(st *store.State) (consentFile, error) {
	raw := st.Consent
	legacy, err := os.ReadFile(consentPath())
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, fmt.Errorf("reading hook consent: %w", err)
	default:
		if raw, err = store.MergeConsent(legacy, st.Consent); err != nil {
			return nil, fmt.Errorf(errFmtReadConsent, consentPath(), err)
		}
	}
	f := consentFile{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &f); err != nil {
			return nil, fmt.Errorf(errFmtReadConsent, "in the plugin state", err)
		}
	}
	for repo, rec := range f {
		if rec == nil {
			delete(f, repo)
		}
	}
	return f, nil
}

// updateConsent applies fn to the stored decisions and saves them in the
// state, under the store's lock. The consent file, now merged into the state,
// is deleted.
func updateConsent(fn func(consentFile)) error {
	if err := refuseUnfinished(config.PluginDir()); err != nil {
		return fmt.Errorf("saving hook consent: %w", err)
	}
	s, err := consentStore()
	if err != nil {
		return err
	}
	err = s.Update(func(st *store.State) error {
		f, err := consentOf(st)
		if err != nil {
			return err
		}
		fn(f)
		data, err := json.Marshal(f)
		if err != nil {
			return fmt.Errorf("encoding hook consent: %w", err)
		}
		st.Consent = data
		return nil
	})
	if err != nil {
		return fmt.Errorf("saving hook consent: %w", err)
	}
	if err := os.Remove(consentPath()); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing %s, now in the plugin state: %w", consentPath(), err)
	}
	return nil
}

// find returns the key and record of repo, in any casing.
func (f consentFile) find(repo string) (string, *consentRecord) {
	for key, rec := range f {
		if strings.EqualFold(key, repo) {
			return key, rec
		}
	}
	return repo, nil
}

// RepoHooks is the stored decision about repo's hooks: HooksAllow, HooksDeny,
// or "" when there is none (or it cannot be read).
func RepoHooks(repo string) string {
	f, err := loadConsent()
	if err != nil {
		return ""
	}
	if _, rec := f.find(repo); rec != nil {
		return rec.Hooks
	}
	return ""
}

// SetRepoHooks stores decision (HooksAllow or HooksDeny) for repo, as `gol
// plugin repo hooks` does; HooksAsk forgets the decision, with the texts
// allowed earlier, which every other decision keeps. After an allow, the
// first run of each hook of the covered plugins, those the repo offers now, is
// allowed and recorded (§5.6, §5.9).
func SetRepoHooks(repo, decision string, covered ...string) error {
	switch decision {
	case HooksAsk:
		return ForgetRepoHooks(repo)
	case HooksAllow, HooksDeny:
	default:
		return fmt.Errorf("unknown hook decision %q: want %s, %s or %s", decision, HooksAllow, HooksDeny, HooksAsk)
	}
	return updateConsent(func(f consentFile) {
		key, was := f.find(repo)
		rec := &consentRecord{Hooks: decision, DecidedAt: stamp(), How: howCommand}
		if was != nil {
			rec.Approved = was.Approved
		}
		if decision == HooksAllow {
			rec.CoveredPlugins = covered
		}
		delete(f, key)
		f[repo] = rec
	})
}

// ForgetRepoHooks deletes the stored decision about repo, if there is one.
func ForgetRepoHooks(repo string) error {
	f, err := loadConsent()
	if err != nil {
		return err
	}
	if _, rec := f.find(repo); rec == nil {
		return nil
	}
	return updateConsent(func(f consentFile) {
		key, _ := f.find(repo)
		delete(f, key)
	})
}

func stamp() string { return consentNow().UTC().Format(time.RFC3339) }

// repoTrusted reports whether repo, or the repo it was renamed to, is built in.
func repoTrusted(repo string) bool {
	ix, _ := LoadIndex()
	current, _ := ix.CurrentRepo(repo)
	return ix.Trusted(current)
}

// ConsentRepo is the key a source's hook decisions are stored under: the
// "owner/name" of a GitHub repo, else the URL itself. "" for no URL.
func ConsentRepo(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	if repo, err := githubSource(rawURL); err == nil && repo != "" {
		return repo
	}
	key := strings.TrimSuffix(rawURL, gitSuffix)
	if isRepoName(key) {
		return localKeyPrefix + key
	}
	return key
}

// isRepoName reports whether key is an "owner/name", which `gol plugin repo
// hooks` takes.
func isRepoName(key string) bool { return index.ValidateRepoName(key) == nil }

// githubSource is the one reading of a git URL both the fetch and hook consent
// go by: the "owner/name" it names on github.com, "" for a URL of anywhere
// else. A github.com URL that could be read as more than one repo (a query,
// fragment, escape, user, port or further path segment) is refused.
func githubSource(raw string) (string, error) {
	path, onGitHub, plain := githubPath(raw)
	if !onGitHub {
		return "", nil
	}
	repo := strings.TrimSuffix(strings.TrimSuffix(path, "/"), gitSuffix)
	if !plain || !isRepoName(repo) {
		return "", fmt.Errorf("%w %q: give it as https://%s/owner/name", errRepoURL, raw, githubHost)
	}
	return repo, nil
}

// githubPath is the path of a URL whose host is github.com itself. plain is
// false when the URL carries more than a scheme, that host and a path.
func githubPath(raw string) (path string, onGitHub, plain bool) {
	if rest, ok := strings.CutPrefix(raw, "git@"); ok && !strings.Contains(raw, "://") {
		host, path, _ := strings.Cut(rest, ":")
		return path, strings.EqualFold(host, githubHost), !strings.ContainsAny(path, "?#%")
	}
	u, err := url.Parse(raw)
	if err != nil || !slices.Contains(gitSchemes, u.Scheme) || !strings.EqualFold(u.Hostname(), githubHost) {
		return "", false, false
	}
	plain = !strings.ContainsAny(raw, "?#%") && strings.EqualFold(u.Host, githubHost) && plainUser(u)
	return strings.TrimPrefix(u.Path, "/"), true, plain
}

// plainUser reports whether u names no user, or only the "git" user every ssh
// URL of github.com has.
func plainUser(u *url.URL) bool {
	if u.User == nil {
		return true
	}
	_, hasPassword := u.User.Password()
	return u.Scheme == "ssh" && u.User.Username() == "git" && !hasPassword
}

// normalizeHook trims the trailing spaces and tabs of every line, for
// comparing a hook with its approved text. Nothing else is whitespace to sh.
func normalizeHook(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t")
	}
	return strings.Join(lines, "\n")
}

// hookRun is a hook about to run from a package that is not yet in place.
type hookRun struct {
	manifest *PluginManifest
	kind     string
	repo     string // the repo the package came from, "" when unknown
	local    bool   // installed from a local path, whose hooks run unasked
	dir      string // where the hook will run: the staging directory (placement.hookDir)
	policy   HookPolicy
}

// from names the repo of h in a message.
func (h hookRun) from() string {
	if h.repo == "" {
		return unknownRepo
	}
	return Printable(h.repo)
}

func (h hookRun) trustLine() string { return fmt.Sprintf(trustLineFmt, h.from()) }

// exempt reports whether h needs no consent at all.
func (h hookRun) exempt() bool {
	return h.text() == "" || h.manifest.Prebuilt || h.local || (h.repo != "" && repoTrustedFn(h.repo))
}

func (h hookRun) text() string {
	if h.manifest.Hooks == nil {
		return ""
	}
	if h.kind == HookInstall {
		return h.manifest.Hooks.Install
	}
	return h.manifest.Hooks.Update
}

// checkHookConsent decides whether the hook of h may run (§5.2). It is called
// before the package replaces anything, so a refusal changes nothing.
func checkHookConsent(h hookRun) error {
	if h.exempt() {
		return nil
	}
	f, err := loadConsent()
	if err != nil {
		return err
	}
	text := h.text()
	_, rec := f.find(h.repo)
	if rec != nil && rec.Hooks == HooksDeny {
		return h.denied()
	}
	reason, approved := h.judge(rec, text)
	switch {
	case len(h.policy.Only) > 0:
		return h.pinned(text, approved)
	case reason == "":
		return h.record(howCommand, text, approved)
	case h.policy.Allow && h.policy.Remember:
		return h.record(howFlag, text, nil)
	case h.policy.Allow:
		return nil
	case h.policy.Ask == nil:
		return h.required(reason, approved)
	default:
		return h.ask(reason, text, approved)
	}
}

// pinned runs the hook only when its digest is one the run was given (§5.9):
// a retry is bound to the text that was shown.
func (h hookRun) pinned(text string, approved map[string]string) error {
	digest := HookSHA256(text)
	matches := func(s string) bool { return strings.EqualFold(strings.TrimSpace(s), digest) }
	if !slices.ContainsFunc(h.policy.Only, matches) {
		reason := ReasonHookNew
		if _, ok := approved[h.kind]; ok {
			reason = ReasonHookChanged
		}
		return h.required(reason, approved)
	}
	if h.policy.Remember {
		return h.record(howFlag, text, approved)
	}
	return nil
}

// judge returns why the stored record does not cover text, "" when it does,
// and the texts approved for the plugin so far.
func (h hookRun) judge(rec *consentRecord, text string) (string, map[string]string) {
	approved := map[string]string{}
	if rec == nil || rec.Hooks != HooksAllow {
		return ReasonRepoNotAllowed, approved
	}
	for kind, a := range rec.Approved[h.manifest.Name] {
		approved[kind] = a.Text
	}
	was, ok := approved[h.kind]
	switch {
	case !ok && rec.How == howCommand && slices.Contains(rec.CoveredPlugins, h.manifest.Name):
		return "", approved
	case !ok:
		return ReasonHookNew, approved
	case normalizeHook(was) == normalizeHook(text):
		return "", approved
	default:
		return ReasonHookChanged, approved
	}
}

// record stores an allowance of the repo, made the way how says unless it was
// already allowed, and the text of the hook about to run unless approved
// already holds it.
func (h hookRun) record(how, text string, approved map[string]string) error {
	was, ok := approved[h.kind]
	// An unknown repo has no key an allowance could be kept under.
	if h.repo == "" || (ok && normalizeHook(was) == normalizeHook(text)) {
		return nil
	}
	return updateConsent(func(f consentFile) {
		key, rec := f.find(h.repo)
		if rec == nil || rec.Hooks != HooksAllow {
			rec = &consentRecord{Hooks: HooksAllow, DecidedAt: stamp(), How: how}
			f[key] = rec
		}
		if rec.Approved == nil {
			rec.Approved = map[string]map[string]approvedHook{}
		}
		if rec.Approved[h.manifest.Name] == nil {
			rec.Approved[h.manifest.Name] = map[string]approvedHook{}
		}
		rec.Approved[h.manifest.Name][h.kind] = approvedHook{Text: text, At: stamp()}
	})
}

// ask prompts for the hook and acts on the answer (§5.3, §5.6).
func (h hookRun) ask(reason, text string, approved map[string]string) error {
	answer, err := h.policy.Ask(h.prompt(reason, text, approved))
	if err != nil {
		return h.required(reason, approved)
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case answerYes, answerYesLong:
		return h.record(howPrompt, text, approved)
	case answerOnce, answerOnceLong:
		return nil
	}
	if reason != ReasonRepoNotAllowed {
		// Earlier hooks were fine: the repo stays allowed.
		return &ConsentError{code: CodeHooksChangedDeclined, kind: ErrHooksChangedDeclined,
			msg: fmt.Sprintf("%s %s from %s: the %s hook was not allowed; nothing was changed",
				h.manifest.Name, h.manifest.Version, h.from(), h.kind)}
	}
	// A deny is stored only where `repo hooks` can take it back.
	if !isRepoName(h.repo) {
		return h.denied()
	}
	err = updateConsent(func(f consentFile) {
		key, _ := f.find(h.repo)
		f[key] = &consentRecord{Hooks: HooksDeny, DecidedAt: stamp(), How: howPrompt}
	})
	return errors.Join(h.denied(), err)
}

func (h hookRun) denied() error {
	way := "run again with --allow-hooks to allow them"
	if isRepoName(h.repo) {
		way = fmt.Sprintf("allow them with "+allowCommandFmt, h.repo)
	}
	return &ConsentError{code: CodeHooksDenied, kind: ErrHooksDenied,
		msg: fmt.Sprintf("the hooks of %s are denied, so %s %s was not changed; %s",
			h.from(), h.manifest.Name, h.manifest.Version, way)}
}

func (h hookRun) required(reason string, approved map[string]string) error {
	m := h.manifest
	consent := &HookConsent{
		Repo: h.repo, Plugin: m.Name, Version: m.Version, Kind: h.kind, Reason: reason,
		Hooks: HookTexts{Install: m.Hooks.Install, Update: m.Hooks.Update}, Approved: approved,
		WorkingDir: h.dir,
	}
	way := "run again with --allow-hooks"
	if isRepoName(h.repo) {
		way += fmt.Sprintf(", or allow the repo with "+allowCommandFmt, h.repo)
	}
	return &ConsentError{Consent: consent, code: CodeConsentRequired, kind: ErrConsentRequired,
		msg: fmt.Sprintf("%s %s from %s runs a hook; consent is needed: %s. %s",
			m.Name, m.Version, h.from(), way, h.trustLine())}
}

// prompt is the question for the hook (§5.3, §5.6). Every text in it comes
// from the package, so it is made printable first.
func (h hookRun) prompt(reason, text string, approved map[string]string) string {
	head := fmt.Sprintf("%s %s from %s", Printable(h.manifest.Name), Printable(h.manifest.Version), h.from())
	allowNew := h.trustLine() + "\nAllow the new hook? " + promptChoices + " "
	switch reason {
	case ReasonHookChanged:
		return fmt.Sprintf("%s changed its %s hook since you allowed it:\n\n  was:  %s\n  now:  %s\n\n%s",
			head, h.kind, indentHook(approved[h.kind]), indentHook(text), allowNew)
	case ReasonHookNew:
		return fmt.Sprintf("%s will run a hook you have not allowed yet:\n\n%s%s", head, h.hookLines(text), allowNew)
	default:
		return fmt.Sprintf("%s will run this hook on your machine:\n\n%s%s\n%s is not a built-in repo. Allow its hooks? %s ",
			head, h.hookLines(text), h.trustLine(), h.from(), promptChoices)
	}
}

// hookLines shows the hook and where it runs.
func (h hookRun) hookLines(text string) string {
	return fmt.Sprintf("  %s: %s\n  in:     %s\n\n", h.kind, indentHook(text), Printable(h.dir))
}

// Printable makes text from a package or a remote safe to show: control
// characters but newline and tab are dropped, so that it cannot drive the
// terminal, and characters that are not seen or that reorder what is (format,
// bidi and zero-width characters, line separators) are spelled out.
func Printable(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case unicode.IsControl(r):
		case unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Bidi_Control,
			unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector):
			_, _ = fmt.Fprintf(&b, "<U+%04X>", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// indentHook lines a multi-line hook up under its first line.
func indentHook(text string) string {
	return strings.ReplaceAll(strings.TrimRight(Printable(text), "\n"), "\n", "\n          ")
}
