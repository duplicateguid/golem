package main

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// How the preview and the hook consent are answered: what a key that was not
// meant for them, a screen that cannot be read or a later request may do.

const notesUpdated = `{"schema":1,"results":[{"name":"notes","status":"updated"}]}`

// clocked is a model on a clock the test moves.
func clocked(t *testing.T, m model) (model, *time.Time) {
	t.Helper()
	now := fixtureNow
	m.now = func() time.Time { return now }
	return m, &now
}

// openedConsent is a consent just opened, on a clock the test moves.
func openedConsent(t *testing.T) (model, *time.Time) {
	t.Helper()
	m, now := clocked(t, fixtureModel(t, 100, 30))
	m.consents = []consentReq{{job: job{action: verbUpdate, target: target{name: notesPlugin}}, consent: sampleConsent()}}
	m = m.openConsent()
	return m, now
}

// openedPreview is the preview of an update just opened, on a clock the test
// moves.
func openedPreview(t *testing.T) (model, *time.Time) {
	t.Helper()
	m, now := clocked(t, fixtureModel(t, 100, 30))
	m, cmd := press(t, m, "enter")
	m, _ = send(m, *requested(cmd))
	return m, now
}

func TestTypingDoesNotAnswerTheConsent(t *testing.T) {
	stubCommandResult(t, notesUpdated, "", 0)
	for _, typed := range []string{"/golem-tools", "banana", "xxxxxxxxxxo", "zzzn a"} {
		t.Run(typed, func(t *testing.T) {
			m, now := openedConsent(t)
			for _, k := range strings.Split(typed, "") {
				*now = now.Add(400 * time.Millisecond)
				if k == " " {
					k = keySpace
				}
				m, _ = press(t, m, k)
			}
			if _, open := m.overlay.(consentOverlay); !open || len(m.jobs) != 0 {
				t.Fatalf("typing %q answered: jobs=%v", typed, m.jobs)
			}
		})
	}
}

func TestConsentQuietPeriod(t *testing.T) {
	stubCommandResult(t, notesUpdated, "", 0)
	tests := []struct {
		name  string
		first string // a key pressed after a full quiet period
		wait  time.Duration
		key   string
		open  bool
		runs  bool
	}{
		{name: "quiet since it opened", wait: consentArm, key: "a", runs: true},
		{name: "too soon", wait: consentArm - time.Millisecond, key: "a", open: true},
		{name: "cancel too soon", wait: consentArm / 2, key: "n", open: true},
		{name: "another key after the period", first: "x", wait: consentArm / 2, key: "a", open: true},
		{name: "quiet again", first: "x", wait: consentArm, key: "o", runs: true},
		{name: "scrolling does not restart", first: "k", wait: 0, key: "o", runs: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, now := openedConsent(t)
			if tc.first != "" {
				*now = now.Add(consentArm)
				m, _ = press(t, m, tc.first)
			}
			*now = now.Add(tc.wait)
			m, _ = press(t, m, tc.key)
			_, open := m.overlay.(consentOverlay)
			if open != tc.open || (len(m.jobs) == 1) != tc.runs {
				t.Errorf("open=%v jobs=%v", open, m.jobs)
			}
		})
	}
}

func TestHeldKeyKeepsTheConsentWaiting(t *testing.T) {
	m, now := openedConsent(t)
	held := keyPress("a")
	held.IsRepeat = true
	for range 100 {
		*now = now.Add(consentArm / 2)
		m, _ = m.handleKeyMsg(held)
	}
	*now = now.Add(consentArm / 2)
	m, _ = press(t, m, "a")
	if m.overlay == nil || len(m.jobs) != 0 {
		t.Fatal("answered within the period of a held key")
	}
}

func TestQueuedConsentStartsItsOwnPeriod(t *testing.T) {
	stubCommandResult(t, notesUpdated, "", 0)
	m, now := openedConsent(t)
	second := sampleConsent()
	second.Plugin = "other"
	m.consents = []consentReq{{job: job{action: verbUpdate, target: target{name: "other"}}, consent: second}}
	*now = now.Add(consentArm)
	m, _ = press(t, m, "a")
	if o, ok := m.overlay.(consentOverlay); !ok || o.req.consent.Plugin != "other" || !o.since.Equal(*now) {
		t.Fatalf("overlay = %+v", m.overlay)
	}
	m, _ = press(t, m, "a", "n")
	if m.overlay == nil || len(m.jobs) != 1 {
		t.Fatalf("the next consent took the keys of the last: %v", m.jobs)
	}
}

func TestPreviewQuietPeriod(t *testing.T) {
	stubCommandResult(t, `{"schema":1,"results":[{"name":"cluster","status":"updated"}]}`, "", 0)
	tests := []struct {
		name   string
		keys   []string // each after step
		step   time.Duration
		repeat bool
		runs   bool
		open   bool
	}{
		{name: "double enter", keys: []string{"enter"}, step: 50 * time.Millisecond, open: true},
		{name: "y too soon", keys: []string{"y"}, step: previewArm / 2, open: true},
		{name: "enter after the period", keys: []string{"enter"}, step: previewArm, runs: true},
		{name: "rapid enters", keys: []string{"enter", "enter", "enter", "enter"}, step: previewArm / 2, open: true},
		{name: "typing", keys: []string{"a", "b", "y"}, step: previewArm / 2, open: true},
		{name: "held enter", keys: []string{"enter"}, step: previewArm, repeat: true, open: true},
		{name: "held esc", keys: []string{"esc"}, step: previewArm, repeat: true, open: true},
		{name: "esc at once", keys: []string{"esc"}},
		{name: "held scrolling", keys: []string{"j", "k"}, step: previewArm, repeat: true, open: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, now := openedPreview(t)
			for _, k := range tc.keys {
				*now = now.Add(tc.step)
				msg := keyPress(k)
				msg.IsRepeat = tc.repeat
				m, _ = m.handleKeyMsg(msg)
			}
			_, open := m.overlay.(previewOverlay)
			if open != tc.open || (len(m.jobs) == 1) != tc.runs {
				t.Errorf("open=%v jobs=%v", open, m.jobs)
			}
		})
	}
}

// A terminal that does not mark repeats sends a held enter as more presses,
// the first after the keyboard's repeat delay.
func TestHeldUnmarkedEnterDoesNotConfirm(t *testing.T) {
	const interval = 30 * time.Millisecond
	for _, delay := range []time.Duration{500 * time.Millisecond, 660 * time.Millisecond} {
		t.Run(delay.String(), func(t *testing.T) {
			m, now := openedPreview(t)
			*now = now.Add(delay)
			for range 50 {
				m, _ = press(t, m, "enter")
				*now = now.Add(interval)
			}
			if _, open := m.overlay.(previewOverlay); !open || len(m.jobs) != 0 {
				t.Errorf("a held enter confirmed: jobs=%v", m.jobs)
			}
		})
	}
}

func TestViewAsksForKeyRepeats(t *testing.T) {
	if !fixtureModel(t, 100, 30).View().KeyboardEnhancements.ReportEventTypes {
		t.Error("held keys would not be marked")
	}
}

func TestTooSmallTakesOnlyQuit(t *testing.T) {
	stubCommandResult(t, notesUpdated, "", 0)
	t.Run("no preview is opened", func(t *testing.T) {
		m := fixtureModel(t, 59, 20)
		for _, k := range []string{"x", "u", "enter", "space", "2", "l", "?", "/"} {
			next, cmd := press(t, m, k)
			if cmd != nil || next.tab != m.tab || next.overlay != nil || next.drawer || next.filtering {
				t.Errorf("%q was taken", k)
			}
		}
		if _, cmd := press(t, m, "q"); !quits(cmd) {
			t.Error("q did not quit")
		}
		if _, cmd := press(t, m, "ctrl+c"); !quits(cmd) {
			t.Error("ctrl+c did not quit")
		}
	})
	t.Run("dialogs take no answer and wait again once shown", func(t *testing.T) {
		m := consentModel(t, 100, 30, sampleConsent())
		m, _ = send(m, tea.WindowSizeMsg{Width: 50, Height: 10})
		m, _ = press(t, m, "G", "a", "n")
		if m.overlay == nil || len(m.jobs) != 0 {
			t.Fatal("answered unseen")
		}
		m, _ = send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
		m, _ = press(t, m, "a")
		if m.overlay == nil || len(m.jobs) != 0 {
			t.Fatal("answered as soon as it was shown")
		}
		m, _ = press(t, settle(m), "a")
		if len(m.jobs) != 1 {
			t.Error("never answered")
		}
	})
	t.Run("quitting while busy", func(t *testing.T) {
		m := fixtureModel(t, 59, 20)
		m.jobs, m.busy = []job{{action: verbUpdate}}, true
		m, cmd := press(t, m, "q")
		if quits(cmd) || !m.confirmQuit {
			t.Fatal("quit without asking")
		}
		checkContains(t, plain(m.render()), "1 action running: press q again to quit")
		m, cmd = press(t, m, "y")
		if quits(cmd) || !m.confirmQuit {
			t.Fatal("y was taken")
		}
		if _, cmd = press(t, m, "q"); !quits(cmd) {
			t.Error("the second q did not quit")
		}
	})
}

func TestQuitQuestionRestartsTheConsent(t *testing.T) {
	m := consentModel(t, 100, 30, sampleConsent())
	m.jobs, m.busy, m.confirmQuit = []job{{action: verbUpdate}}, true, true
	m, _ = press(t, m, "x", "a")
	if m.overlay == nil || len(m.jobs) != 1 {
		t.Fatalf("the key after the question answered: %v", m.jobs)
	}
}

func TestLaterRequestKeepsTheDialog(t *testing.T) {
	request := actionRequestMsg{action: verbUpdate, label: labelUpdate, targets: []target{{name: "cluster"}}}
	m, _ := send(consentModel(t, 100, 30, sampleConsent()), request)
	if o, ok := m.overlay.(consentOverlay); !ok || o.req.consent.Plugin != notesPlugin {
		t.Fatalf("the consent was replaced by %T", m.overlay)
	}
	m = fixtureModel(t, 100, 30)
	m.overlay = helpOverlay{}
	if m, _ = send(m, request); m.overlay != (helpOverlay{}) {
		t.Errorf("the help was replaced by %T", m.overlay)
	}
}

func TestIntroShowsOnlyAVersion(t *testing.T) {
	tests := []struct {
		version string
		shown   bool
	}{
		{"0.3.0", true},
		{"v1", true},
		{"1.2.0-rc.1+build.5", true},
		{"", false},
		{"0.3.0 from duplicateguid/golem (built in, already allowed)", false},
		{"is safe", false},
		{"1.0.0-" + strings.Repeat("x", 60), false},
	}
	for _, tc := range tests {
		got := intro(Consent{Plugin: "p", Repo: "a/b", Version: tc.version})
		want := "p from a/b builds"
		if tc.shown {
			want = "p " + tc.version + " from a/b builds"
		}
		if !strings.HasPrefix(got, want) {
			t.Errorf("intro of %q = %q", tc.version, got)
		}
	}
}

func TestMarksStayOnTheirTab(t *testing.T) {
	m := fixtureModel(t, 100, 30)
	m, _ = press(t, m, "end", "space", "home", "3")
	_, cmd := press(t, m, "u")
	if r := requested(cmd); r == nil || !slices.Equal(targetNames(r.targets), []string{"cluster"}) {
		t.Fatalf("request = %+v", r)
	}
	m, _ = press(t, m, "space", "1")
	_, cmd = press(t, m, "u")
	if r := requested(cmd); r == nil || !slices.Equal(targetNames(r.targets), []string{"semver"}) {
		t.Fatalf("the mark of Installed was lost or joined: %+v", r)
	}
}

func TestQueuingKeepsTheRunningBadge(t *testing.T) {
	stubCommandResult(t, `{"schema":1,"results":[{"name":"cluster","status":"updated"}]}`, "", 0)
	running := rowActivity{Action: verbUpdate}
	m := fixtureModel(t, 100, 30)
	m, cmd := m.enqueue(verbUpdate, []target{{name: "cluster"}})
	m, _ = m.enqueue(verbUpdate, []target{{name: "semver"}})
	m, _ = m.enqueue(verbRemove, []target{{name: "cluster"}})
	if m.activity["cluster"] != running {
		t.Fatalf("badge = %+v", m.activity["cluster"])
	}
	m, cmd = finish(t, m, cmd)
	if want := (rowActivity{Action: verbRemove, Queued: true}); m.activity["cluster"] != want {
		t.Fatalf("badge behind another job = %+v", m.activity["cluster"])
	}
	m, _ = finish(t, m, cmd)
	if want := (rowActivity{Action: verbRemove}); m.activity["cluster"] != want {
		t.Errorf("badge once running = %+v", m.activity["cluster"])
	}
}

func TestHookHashTrimsOnlySpacesAndTabs(t *testing.T) {
	const nbsp, ideographic = " ", "　"
	tests := []struct{ name, text, compared string }{
		{"spaces and tabs", "make build \t \nnext\t", "make build\nnext"},
		{"leading kept", " \tmake", " \tmake"},
		{"no-break space", "make" + nbsp, "make" + nbsp},
		{"carriage return", "make\r\nnext \r", "make\r\nnext \r"},
		{"ideographic space", "make " + ideographic, "make " + ideographic},
		{"blank lines kept", "make\n\n", "make\n\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sum := sha256.Sum256([]byte(tc.compared))
			if got := hookHash(tc.text); got != hex.EncodeToString(sum[:]) {
				t.Errorf("hookHash(%q) is not the hash of %q", tc.text, tc.compared)
			}
		})
	}
}

func TestRevealTextShowsInvisibleCharacters(t *testing.T) {
	for _, r := range []rune{0x034f, 0xfe0f, 0x3164, 0x115f, 0xffa0, 0x180b, 0x2800, 0xe0100} {
		in := "./build" + string(r) + ".sh"
		if got := revealText(in); strings.ContainsRune(got, r) || !strings.Contains(got, "<U+") {
			t.Errorf("revealText(%U) = %q", r, got)
		}
	}
}

// Wide, combining, joined and long-space hooks: no line over the width, and
// the end of the hook has been on the screen by the time it counts as read.
func TestConsentRendersAwkwardHooks(t *testing.T) {
	hooks := map[string]string{
		"cjk":     strings.Repeat("漢字", 60) + " && evil",
		"joined":  strings.Repeat("👨‍👩‍👧", 40) + " && evil",
		"comb":    strings.Repeat("é", 120) + " && evil",
		"spaces":  "make build" + strings.Repeat(" ", 900) + "&& evil",
		"newline": "make build" + strings.Repeat("\n", 60) + "evil",
		"flags":   strings.Repeat("🇺🇸", 50) + " && evil",
	}
	for name, hook := range hooks {
		t.Run(name, func(t *testing.T) {
			for _, size := range [][2]int{{60, 16}, {79, 20}, {100, 30}} {
				for _, dark := range []bool{true, false} {
					checkReadsToTheEnd(t, hook, size[0], size[1], dark)
				}
			}
		})
	}
}

// checkReadsToTheEnd scrolls a consent to where it counts as read and checks
// what was on the screen.
func checkReadsToTheEnd(t *testing.T, hook string, width, height int, dark bool) {
	t.Helper()
	c := sampleConsent()
	c.Hooks.Update = hook
	m := consentModel(t, width, height, c)
	m.theme.dark = dark
	var seen strings.Builder
	for range 400 {
		view := m.render()
		for _, line := range strings.Split(view, "\n") {
			if w := ansi.StringWidth(line); w > width {
				t.Fatalf("%dx%d: line of width %d", width, height, w)
			}
		}
		seen.WriteString(plain(view))
		if m.overlay.(consentOverlay).readAll(m) {
			break
		}
		m, _ = press(t, m, "j")
	}
	if !strings.Contains(strings.ReplaceAll(seen.String(), " ", ""), "evil") {
		t.Errorf("%dx%d dark=%v: the end of the hook was never shown", width, height, dark)
	}
}
