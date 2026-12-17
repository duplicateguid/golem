package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

// allowHooks is --allow-hooks, for tests whose subject is not consent.
var allowHooks = HookPolicy{Allow: true}

const (
	testRepo     = "acme/golem-extras"
	testPlugin   = "notes"
	testHook     = "make build && ./bin/notes migrate"
	changedHook  = "make build && ./bin/notes migrate --all"
	hookDir      = "/plugins/notes"
	answerNo     = "n"
	builtinRepo  = "duplicateguid/golem"
	errFmtWantIs = "error = %v, want %v"
)

// consentEnv gives the test a config directory of its own and a fixed clock.
func consentEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(config.OverrideConfigDir(dir))
	orig := consentNow
	consentNow = func() time.Time { return time.Date(2026, 12, 17, 9, 40, 0, 0, time.UTC) }
	t.Cleanup(func() { consentNow = orig })
	return dir
}

func hookManifest(install, update string) *PluginManifest {
	return &PluginManifest{Name: testPlugin, Version: "0.3.0", Hooks: &Hooks{Install: install, Update: update}}
}

func updateRun(update string, policy HookPolicy) hookRun {
	return hookRun{manifest: hookManifest("", update), kind: HookUpdate, repo: testRepo, dir: hookDir, policy: policy}
}

// answering is an Ask that answers with answer and records the prompt.
func answering(answer string, prompt *string) func(string) (string, error) {
	return func(p string) (string, error) {
		if prompt != nil {
			*prompt = p
		}
		return answer, nil
	}
}

func storedRecord(t *testing.T) *consentRecord {
	t.Helper()
	f, err := loadConsent()
	if err != nil {
		t.Fatalf("loading consent: %v", err)
	}
	_, rec := f.find(testRepo)
	return rec
}

func approvedText(rec *consentRecord, kind string) (string, bool) {
	if rec == nil {
		return "", false
	}
	a, ok := rec.Approved[testPlugin][kind]
	return a.Text, ok
}

func seedRecord(t *testing.T, rec *consentRecord) {
	t.Helper()
	if err := updateConsent(func(f consentFile) { f[testRepo] = rec }); err != nil {
		t.Fatalf("seeding consent: %v", err)
	}
}

func approvedRecord(how, text string) *consentRecord {
	rec := &consentRecord{Hooks: HooksAllow, How: how}
	if text != "" {
		rec.Approved = map[string]map[string]approvedHook{testPlugin: {HookUpdate: {Text: text}}}
	}
	return rec
}

func TestConsentRepo(t *testing.T) {
	tests := []struct{ url, want string }{
		{"", ""},
		{"https://github.com/acme/golem-extras.git", testRepo},
		{"https://github.com/acme/golem-extras", testRepo},
		{"ssh://git@github.com/acme/golem-extras.git", testRepo},
		{"git@github.com:acme/golem-extras.git", testRepo},
		{"https://GitHub.com/acme/golem-extras.git", testRepo},
		// Another host never maps onto a GitHub repo, whatever its path says.
		{"https://evil.example/github.com/duplicateguid/golem.git", "https://evil.example/github.com/duplicateguid/golem"},
		{"https://evil.example/duplicateguid/golem.git", "https://evil.example/duplicateguid/golem"},
		{"https://github.com/acme/golem-extras/extra.git", "https://github.com/acme/golem-extras/extra"},
		{"git@gitlab.com:acme/x.git", "git@gitlab.com:acme/x"},
		{"file:///tmp/origin", "file:///tmp/origin"},
		{"https://github.com/%zz", "https://github.com/%zz"},
	}
	for _, tt := range tests {
		if got := ConsentRepo(tt.url); got != tt.want {
			t.Errorf("ConsentRepo(%q) = %q, want %q", tt.url, got, tt.want)
		}
	}
}

func TestNormalizeHook(t *testing.T) {
	if normalizeHook("a  \nb\t\n") != normalizeHook("a\nb\n") {
		t.Error("trailing spaces and tabs change the comparison")
	}
	// Anything else a shell treats as part of a word is a change.
	// The last two are a no-break space and an em space.
	for _, other := range []string{" a", "a\r", "a\v", "a\f", "a" + string(rune(0xa0)), "a" + string(rune(0x2003))} {
		if normalizeHook(other) == normalizeHook("a") {
			t.Errorf("%q compares equal to %q", other, "a")
		}
	}
}

// covering is rec with the test plugin among those a repo hooks allow covers.
func covering(rec *consentRecord) *consentRecord {
	rec.CoveredPlugins = []string{testPlugin}
	return rec
}

// Hooks that run as before, without looking at or writing any consent.
func TestCheckHookConsent_RunsAsBefore(t *testing.T) {
	tests := []struct {
		name string
		run  hookRun
	}{
		{"no hook of this kind", hookRun{manifest: hookManifest(testHook, ""), kind: HookUpdate, repo: testRepo}},
		{"no hooks at all", hookRun{manifest: &PluginManifest{Name: testPlugin}, kind: HookInstall, repo: testRepo}},
		{"prebuilt", hookRun{manifest: &PluginManifest{Name: testPlugin, Prebuilt: true,
			Hooks: &Hooks{Install: testHook}}, kind: HookInstall, repo: testRepo}},
		{"local path", hookRun{manifest: hookManifest(testHook, ""), kind: HookInstall, local: true}},
		{"built-in repo", hookRun{manifest: hookManifest(testHook, ""), kind: HookInstall, repo: builtinRepo}},
		{"built-in repo, other casing", hookRun{manifest: hookManifest(testHook, ""), kind: HookInstall,
			repo: "DuplicateGuid/Golem"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := consentEnv(t)
			if err := checkHookConsent(tt.run); err != nil {
				t.Fatalf("checkHookConsent: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, ConsentFileName)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("consent was written: %v", err)
			}
		})
	}
}

func TestCheckHookConsent_NoStoredAnswer(t *testing.T) {
	tests := []struct {
		name     string
		policy   HookPolicy
		wantErr  error
		wantHook string // the stored decision afterwards, "" for none
		wantHow  string
		recorded bool
	}{
		{name: "nobody to ask", wantErr: ErrConsentRequired},
		{name: "allow-hooks", policy: allowHooks},
		{name: "allow-hooks --remember", policy: HookPolicy{Allow: true, Remember: true},
			wantHook: HooksAllow, wantHow: howFlag, recorded: true},
		{name: "remember alone asks", policy: HookPolicy{Remember: true}, wantErr: ErrConsentRequired},
		{name: "yes", policy: HookPolicy{Ask: answering("Y", nil)}, wantHook: HooksAllow, wantHow: howPrompt, recorded: true},
		{name: "yes, long", policy: HookPolicy{Ask: answering(" yes\n", nil)}, wantHook: HooksAllow, wantHow: howPrompt,
			recorded: true},
		{name: "once", policy: HookPolicy{Ask: answering("o", nil)}},
		{name: "once, long", policy: HookPolicy{Ask: answering("once", nil)}},
		{name: "no", policy: HookPolicy{Ask: answering(answerNo, nil)}, wantErr: ErrHooksDenied, wantHook: HooksDeny,
			wantHow: howPrompt},
		{name: "empty answer is no", policy: HookPolicy{Ask: answering("", nil)}, wantErr: ErrHooksDenied,
			wantHook: HooksDeny, wantHow: howPrompt},
		{name: "unreadable answer", policy: HookPolicy{Ask: func(string) (string, error) {
			return "", errors.New("EOF")
		}}, wantErr: ErrConsentRequired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			consentEnv(t)
			err := checkHookConsent(updateRun(testHook, tt.policy))
			if !errors.Is(err, tt.wantErr) || (err == nil) != (tt.wantErr == nil) {
				t.Fatalf(errFmtWantIs, err, tt.wantErr)
			}
			rec := storedRecord(t)
			if tt.wantHook == "" {
				if rec != nil {
					t.Fatalf("stored %+v, want nothing", rec)
				}
				return
			}
			if rec == nil || rec.Hooks != tt.wantHook || rec.How != tt.wantHow || rec.DecidedAt != "2026-12-17T09:40:00Z" {
				t.Fatalf("stored %+v, want %s by %s", rec, tt.wantHook, tt.wantHow)
			}
			if text, ok := approvedText(rec, HookUpdate); ok != tt.recorded || ok && text != testHook {
				t.Errorf("approved = %q, %v; want recorded %v", text, ok, tt.recorded)
			}
		})
	}
}

func TestCheckHookConsent_PendingConsent(t *testing.T) {
	consentEnv(t)
	seedRecord(t, approvedRecord(howPrompt, testHook))
	run := updateRun(changedHook, HookPolicy{})
	run.manifest.Hooks.Install = "task build"
	err := checkHookConsent(run)
	var ce *ConsentError
	if !errors.As(err, &ce) || ce.Consent == nil || ce.Code() != CodeConsentRequired {
		t.Fatalf("error = %v, want a pending consent", err)
	}
	c := ce.Consent
	if c.Repo != testRepo || c.Plugin != testPlugin || c.Version != "0.3.0" || c.Kind != HookUpdate ||
		c.Reason != ReasonHookChanged || c.WorkingDir != hookDir || c.Hooks.Update != changedHook ||
		c.Hooks.Install != "task build" || c.Approved[HookUpdate] != testHook {
		t.Errorf("consent = %+v", c)
	}
	for _, want := range []string{"--allow-hooks", "gol plugin repo hooks " + testRepo + " allow"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message %q does not name %s", err, want)
		}
	}
}

func TestCheckHookConsent_StoredAllow(t *testing.T) {
	tests := []struct {
		name       string
		stored     *consentRecord
		hook       string
		policy     HookPolicy
		wantErr    error
		wantReason string // of the pending consent
		wantText   string // approved afterwards, "" for none
	}{
		{name: "same text", stored: approvedRecord(howPrompt, testHook), hook: testHook + "  ", wantText: testHook},
		{name: "changed text", stored: approvedRecord(howPrompt, testHook), hook: changedHook,
			wantErr: ErrConsentRequired, wantReason: ReasonHookChanged, wantText: testHook},
		{name: "new hook", stored: approvedRecord(howPrompt, ""), hook: testHook,
			wantErr: ErrConsentRequired, wantReason: ReasonHookNew},
		{name: "first run after repo hooks allow", stored: covering(approvedRecord(howCommand, "")), hook: testHook,
			wantText: testHook},
		{name: "a plugin repo hooks allow did not cover", stored: approvedRecord(howCommand, ""), hook: testHook,
			wantErr: ErrConsentRequired, wantReason: ReasonHookNew},
		{name: "changed after repo hooks allow", stored: approvedRecord(howCommand, testHook), hook: changedHook,
			wantErr: ErrConsentRequired, wantReason: ReasonHookChanged, wantText: testHook},
		{name: "changed, declined", stored: approvedRecord(howPrompt, testHook), hook: changedHook,
			policy: HookPolicy{Ask: answering(answerNo, nil)}, wantErr: ErrHooksChangedDeclined, wantText: testHook},
		{name: "changed, once", stored: approvedRecord(howPrompt, testHook), hook: changedHook,
			policy: HookPolicy{Ask: answering(answerOnce, nil)}, wantText: testHook},
		{name: "changed, yes", stored: approvedRecord(howPrompt, testHook), hook: changedHook,
			policy: HookPolicy{Ask: answering(answerYes, nil)}, wantText: changedHook},
		{name: "changed, allow-hooks", stored: approvedRecord(howPrompt, testHook), hook: changedHook,
			policy: allowHooks, wantText: testHook},
		{name: "changed, allow-hooks --remember", stored: approvedRecord(howPrompt, testHook), hook: changedHook,
			policy: HookPolicy{Allow: true, Remember: true}, wantText: changedHook},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			consentEnv(t)
			seedRecord(t, tt.stored)
			how := tt.stored.How
			err := checkHookConsent(updateRun(tt.hook, tt.policy))
			if !errors.Is(err, tt.wantErr) || (err == nil) != (tt.wantErr == nil) {
				t.Fatalf(errFmtWantIs, err, tt.wantErr)
			}
			var ce *ConsentError
			if tt.wantReason != "" && (!errors.As(err, &ce) || ce.Consent.Reason != tt.wantReason) {
				t.Errorf("reason of %v, want %s", err, tt.wantReason)
			}
			rec := storedRecord(t)
			// A stored allow is never turned into a deny, nor its origin changed.
			if rec == nil || rec.Hooks != HooksAllow || rec.How != how {
				t.Fatalf("stored %+v, want allow by %s", rec, how)
			}
			if text, _ := approvedText(rec, HookUpdate); text != tt.wantText {
				t.Errorf("approved %q, want %q", text, tt.wantText)
			}
		})
	}
}

// A stored deny refuses, whatever the flags or the hook.
func TestCheckHookConsent_StoredDeny(t *testing.T) {
	for _, policy := range []HookPolicy{{}, allowHooks, {Allow: true, Remember: true}, {Ask: answering(answerYes, nil)}} {
		consentEnv(t)
		seedRecord(t, &consentRecord{Hooks: HooksDeny, How: howCommand})
		err := checkHookConsent(updateRun(testHook, policy))
		var ce *ConsentError
		if !errors.Is(err, ErrHooksDenied) || !errors.As(err, &ce) || ce.Code() != CodeHooksDenied {
			t.Fatalf(errFmtWantIs, err, ErrHooksDenied)
		}
		if !strings.Contains(err.Error(), "gol plugin repo hooks "+testRepo+" allow") {
			t.Errorf("message %q does not say how to allow", err)
		}
		if rec := storedRecord(t); rec.Hooks != HooksDeny {
			t.Errorf("stored %+v", rec)
		}
	}
}

func TestCheckHookConsent_DeclinedCodes(t *testing.T) {
	consentEnv(t)
	seedRecord(t, approvedRecord(howPrompt, testHook))
	err := checkHookConsent(updateRun(changedHook, HookPolicy{Ask: answering(answerNo, nil)}))
	var ce *ConsentError
	if !errors.As(err, &ce) || ce.Code() != CodeHooksChangedDeclined || ce.Consent != nil {
		t.Fatalf("error = %v", err)
	}
}

func TestCheckHookConsent_UnreadableStore(t *testing.T) {
	dir := consentEnv(t)
	if err := os.WriteFile(filepath.Join(dir, ConsentFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkHookConsent(updateRun(testHook, allowHooks)); err == nil {
		t.Fatal("an unreadable consent file let the hook run")
	}
	if RepoHooks(testRepo) != "" {
		t.Error("an unreadable consent file reports a decision")
	}
	if err := ForgetRepoHooks(testRepo); err == nil {
		t.Error("forgetting in an unreadable file succeeded")
	}
}

func TestConsentPrompts(t *testing.T) {
	tests := []struct {
		name   string
		stored *consentRecord
		hook   string
		wants  []string
	}{
		{name: "repo not allowed", hook: testHook, wants: []string{
			"notes 0.3.0 from acme/golem-extras will run this hook on your machine:\n\n",
			"  update: " + testHook + "\n  in:     " + hookDir + "\n\n",
			"acme/golem-extras is not a built-in repo. Allow its hooks? [y]es always / [o]nce / [N]o ",
		}},
		{name: "changed", stored: approvedRecord(howPrompt, testHook), hook: changedHook, wants: []string{
			"notes 0.3.0 from acme/golem-extras changed its update hook since you allowed it:\n\n",
			"  was:  " + testHook + "\n  now:  " + changedHook + "\n\n",
			"Allow the new hook? [y]es always / [o]nce / [N]o ",
		}},
		{name: "new", stored: approvedRecord(howPrompt, ""), hook: "a\x1b[2J\nb\n", wants: []string{
			"will run a hook you have not allowed yet:\n\n",
			"  update: a[2J\n          b\n  in:",
			"Allow the new hook?",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			consentEnv(t)
			if tt.stored != nil {
				seedRecord(t, tt.stored)
			}
			var prompt string
			if err := checkHookConsent(updateRun(tt.hook, HookPolicy{Ask: answering(answerOnce, &prompt)})); err != nil {
				t.Fatalf("checkHookConsent: %v", err)
			}
			for _, want := range tt.wants {
				if !strings.Contains(prompt, want) {
					t.Errorf("prompt lacks %q:\n%s", want, prompt)
				}
			}
			if strings.Contains(prompt, "\x1b") {
				t.Error("the prompt carries a control character")
			}
		})
	}
}

func TestRepoHooksCommand(t *testing.T) {
	dir := consentEnv(t)
	if RepoHooks(testRepo) != "" {
		t.Fatal("a decision before any was stored")
	}
	seedRecord(t, approvedRecord(howPrompt, testHook))
	if err := SetRepoHooks("ACME/golem-extras", HooksAllow, testPlugin); err != nil {
		t.Fatalf("SetRepoHooks: %v", err)
	}
	f, err := loadConsent()
	if err != nil || len(f) != 1 {
		t.Fatalf("stored %v, %v; want one entry", f, err)
	}
	// The texts already approved stay: only ask and repo remove drop them.
	rec := f["ACME/golem-extras"]
	if text, ok := approvedText(rec, HookUpdate); !ok || text != testHook || rec.How != howCommand ||
		!slices.Equal(rec.CoveredPlugins, []string{testPlugin}) {
		t.Errorf("after allow: %+v", rec)
	}
	err = checkHookConsent(updateRun(changedHook, HookPolicy{}))
	if !errors.Is(err, ErrConsentRequired) {
		t.Errorf("a changed hook after a second allow: %v", err)
	}
	if RepoHooks(testRepo) != HooksAllow {
		t.Errorf("RepoHooks = %q", RepoHooks(testRepo))
	}
	if err := SetRepoHooks(testRepo, HooksDeny); err != nil || RepoHooks(testRepo) != HooksDeny {
		t.Errorf("deny: %v, %q", err, RepoHooks(testRepo))
	}
	if err := SetRepoHooks(testRepo, HooksAsk); err != nil || RepoHooks(testRepo) != "" {
		t.Errorf("ask: %v, %q", err, RepoHooks(testRepo))
	}
	if err := ForgetRepoHooks(testRepo); err != nil {
		t.Errorf("forgetting nothing: %v", err)
	}
	if err := SetRepoHooks(testRepo, "sometimes"); err == nil {
		t.Error("an unknown decision was stored")
	}
	// The decisions are kept in the store's state, as private as the consent
	// file they replace.
	info, err := os.Stat(filepath.Join(dir, "plugin-store", store.StateFileName))
	if err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Errorf("state file: %v, %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ConsentFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("consent file was written: %v", err)
	}
}

func TestLoadConsent_DropsNullEntries(t *testing.T) {
	dir := consentEnv(t)
	if err := os.WriteFile(filepath.Join(dir, ConsentFileName), []byte(`{"a/b": null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := loadConsent()
	if err != nil || len(f) != 0 {
		t.Errorf("loadConsent = %v, %v", f, err)
	}
}

func TestSaveConsent_Unwritable(t *testing.T) {
	dir := consentEnv(t)
	blocker := filepath.Join(dir, "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(config.OverrideConfigDir(filepath.Join(blocker, "config")))
	if err := SetRepoHooks(testRepo, HooksAllow); err == nil {
		t.Error("saving under a file succeeded")
	}
}
