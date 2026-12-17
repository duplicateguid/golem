package main

import (
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

const (
	docList   = "list --json"
	docSearch = "search --json"
	docRepos  = "repo list --json"
)

// fakeGol answers the read commands with docs, by the words after "plugin",
// and records what was run. A command without a document fails.
func fakeGol(t *testing.T, docs map[string]string) *[]string {
	t.Helper()
	old := commandFn
	t.Cleanup(func() { commandFn = old })
	ran := &[]string{}
	commandFn = func(args ...string) *exec.Cmd {
		command := strings.Join(args[1:], " ")
		*ran = append(*ran, command)
		doc, ok := docs[command]
		if !ok {
			return exec.Command("sh", "-c", "echo 'boom' >&2; exit 1")
		}
		return exec.Command("sh", "-c", "printf '%s' "+shellQuote(doc))
	}
	return ran
}

// invoke runs the plugin manager on a host that is no terminal.
func invoke(args ...string) (code int, out, errOut string) {
	var stdout, stderr strings.Builder
	code = run(args, host{
		out: &stdout, errOut: &stderr,
		lookup: func(string) (string, bool) { return "", false },
		screen: func() error { return errors.New("the screen was opened") },
	})
	return code, stdout.String(), stderr.String()
}

// sampleDocs are the documents behind the sample of spec §11.8.
func sampleDocs() map[string]string {
	return map[string]string{
		docList: `[
{"name":"tools","version":"0.3.0","enabled":true,"repo":"duplicateguid/golem","health":"ok"},
{"name":"cluster","version":"1.2.0","enabled":true,"repo":"duplicateguid/golem","health":"ok",
 "updateAvailable":true,"available":{"version":"1.3.0"}},
{"name":"notes","version":"0.2.0","enabled":true,"status":"invalid","repo":"acme/golem-extras",
 "health":"broken","healthDetail":"invalid manifest: missing command"},
{"name":"report","version":"1.0.0","enabled":false,"repo":"duplicateguid/golem","health":"ok"},
{"name":"semver","version":"1.0.3","enabled":true,"repo":"duplicateguid/golem-plugins","required":true,
 "health":"ok"}]`,
		docSearch: `{"schema":1,"cache":{"oldestFetchedAt":"2026-12-15T08:00:00Z"},"results":[
{"name":"cluster","repo":"duplicateguid/golem","installed":true,"platformSupported":true},
{"name":"lint","repo":"acme/golem-extras","latestVersion":"0.4.0","platformSupported":true},
{"name":"elsewhere","repo":"acme/golem-extras","latestVersion":"0.1.0"}]}`,
		docRepos: `{"schema":1,"repos":[
{"repo":"duplicateguid/golem","layer":"seed","track":"core","hooks":"trusted",
 "cache":{"status":"ok","fetchedAt":"2026-12-17T09:12:44Z"}},
{"repo":"duplicateguid/golem-plugins","layer":"seed","track":"own","hooks":"trusted",
 "cache":{"status":"error","fetchedAt":"2026-12-15T08:00:00Z","stale":true,"error":"HTTP 403"}},
{"repo":"acme/golem-extras","layer":"user","track":"own","hooks":"ask",
 "cache":{"status":"ok","fetchedAt":"2026-12-17T09:20:03Z"}}]}`,
	}
}

const (
	sampleInstalled = `INSTALLED (5)
NAME     VERSION  STATUS    UPDATE  REPO                         NOTE
cluster  1.2.0    enabled   1.3.0   duplicateguid/golem
notes    0.2.0    broken    -       acme/golem-extras            invalid manifest: missing command
report   1.0.0    disabled  -       duplicateguid/golem
semver   1.0.3    enabled   -       duplicateguid/golem-plugins  required
tools    0.3.0    enabled   -       duplicateguid/golem
`
	sampleUpdates = `UPDATES (1)
NAME     FROM   TO     REPO
cluster  1.2.0  1.3.0  duplicateguid/golem
`
	sampleAvailable = `AVAILABLE (1)
NAME  VERSION  REPO               DESCRIPTION
lint  0.4.0    acme/golem-extras
`
	sampleRepos = `REPOS (3)
REPO                         LAYER  TRACK  HOOKS    REFRESHED
duplicateguid/golem          seed   core   trusted  2026-12-17 09:12
duplicateguid/golem-plugins  seed   own    trusted  2026-12-15 08:00 (failed: HTTP 403)
acme/golem-extras            user   own    ask      2026-12-17 09:20
`
)

func TestPlainOutput(t *testing.T) {
	all := []string{docList, docSearch, docRepos}
	tests := []struct {
		name string
		args []string
		want string
		ran  []string
	}{
		{name: "every section", want: strings.Join(
			[]string{sampleInstalled, sampleUpdates, sampleAvailable, sampleRepos}, "\n"), ran: all},
		{name: "plain flag", args: []string{flagPlain}, want: strings.Join(
			[]string{sampleInstalled, sampleUpdates, sampleAvailable, sampleRepos}, "\n"), ran: all},
		{name: "installed", args: []string{flagTab, "installed"}, want: sampleInstalled, ran: []string{docList}},
		{name: "updates", args: []string{flagTab + "=updates"}, want: sampleUpdates, ran: []string{docList}},
		{name: "available", args: []string{flagPlain, flagTab, "available"}, want: sampleAvailable,
			ran: []string{docSearch}},
		{name: "repos, after golem's own flags", args: []string{"--verbose", flagTab, "repos"}, want: sampleRepos,
			ran: []string{docRepos}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ran := fakeGol(t, sampleDocs())
			code, out, errOut := invoke(tc.args...)
			if code != exitOK || errOut != "" {
				t.Errorf("code %d, stderr %q", code, errOut)
			}
			if out != tc.want {
				t.Errorf("output:\n%s\nwant:\n%s", out, tc.want)
			}
			// Only the read commands run, each once: nothing is changed or
			// fetched.
			if !slices.Equal(*ran, tc.ran) {
				t.Errorf("ran %q, want %q", *ran, tc.ran)
			}
		})
	}
}

func TestPlainEmptySections(t *testing.T) {
	const noRepos = `{"schema":1,"repos":[]}`
	tests := []struct {
		name, tab, command, doc, want string
	}{
		{"installed", "installed", docList, `[]`, "INSTALLED (0)\n" + textPlainEmpty + "\n"},
		{"updates", "updates", docList, `[]`, "UPDATES (0)\n" + textPlainUpDate + "\n"},
		{"no repo data", "available", docSearch, `{"schema":1}`, "AVAILABLE (0)\n" + textPlainNoData + "\n"},
		{"all installed", "available", docSearch,
			`{"schema":1,"cache":{"oldestFetchedAt":"2026-12-15T08:00:00Z"}}`,
			"AVAILABLE (0)\n" + textPlainAll + "\n"},
		{"repos", "repos", docRepos, noRepos, "REPOS (0)\n" + textPlainNoRepo + "\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fakeGol(t, map[string]string{tc.command: tc.doc})
			if code, out, _ := invoke(flagTab, tc.tab); code != exitOK || out != tc.want {
				t.Errorf("code %d, output %q, want %q", code, out, tc.want)
			}
		})
	}
}

// Only a failed list of the installed plugins fails the command; the other
// sections are still printed.
func TestPlainFailures(t *testing.T) {
	tests := []struct {
		name    string
		missing string
		code    int
		unknown []string
	}{
		{"list", docList, exitFailed, []string{"INSTALLED (unknown)", "UPDATES (unknown)"}},
		{"search", docSearch, exitOK, []string{"AVAILABLE (unknown)"}},
		{"repos", docRepos, exitOK, []string{"REPOS (unknown)"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			docs := sampleDocs()
			delete(docs, tc.missing)
			ran := fakeGol(t, docs)
			code, out, errOut := invoke()
			if code != tc.code {
				t.Errorf("code = %d, want %d", code, tc.code)
			}
			checkContains(t, out, tc.unknown...)
			if strings.Count(out, textUnreadable) != len(tc.unknown) || strings.Count(errOut, "boom") != 1 {
				t.Errorf("output:\n%s\nstderr:\n%s", out, errOut)
			}
			if len(*ran) != 3 {
				t.Errorf("ran %q", *ran)
			}
		})
	}
}

// Remote text reaches neither the terminal nor the table's shape.
func TestPlainSanitisesRemoteText(t *testing.T) {
	// JSON escapes, spelled so that no control or reordering character is in
	// this file.
	const (
		u       = "\\" + "u"
		hostile = "a" + u + "001b[31mb" + u + "001b]0;t" + u + "0007" + u + "000d" + u + "000a" +
			u + "0009" + u + "009b" + u + "202ec"
	)
	fakeGol(t, map[string]string{
		docList: `[{"name":"` + hostile + `","version":"` + hostile + `","repo":"` + hostile +
			`","healthDetail":"` + hostile + `","updateAvailable":true,"available":{"version":"` + hostile + `"}}]`,
		docSearch: `{"results":[{"name":"` + hostile + `","repo":"` + hostile + `","latestVersion":"` + hostile +
			`","shortDescription":"` + hostile + `","platformSupported":true}]}`,
		docRepos: `{"repos":[{"repo":"` + hostile + `","layer":"` + hostile + `","track":"` + hostile +
			`","hooks":"` + hostile + `","cache":{"status":"error","error":"` + hostile + `"}}]}`,
	})
	code, out, _ := invoke()
	if code != exitOK {
		t.Errorf("code = %d", code)
	}
	for _, r := range out {
		if r != '\n' && (r < ' ' || r >= 0x7f) {
			t.Fatalf("%U in %q", r, out)
		}
	}
	// Four headings, four header rows, four rows and three blank lines.
	if got := strings.Count(out, "\n"); got != 15 {
		t.Errorf("%d lines:\n%s", got, out)
	}
}

func TestPlainErrorsAreCleaned(t *testing.T) {
	stubStreams(t, "", "bad\x1b[31m\nthing", 1)
	old := commandFn
	t.Cleanup(func() { commandFn = old })
	commandFn = func(...string) *exec.Cmd { return execCommandFn() }
	_, _, errOut := invoke(flagTab, "installed")
	if strings.ContainsRune(errOut, '\x1b') || strings.Count(errOut, "\n") != 1 {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestStatusWord(t *testing.T) {
	healthy := PluginItem{Installed: true, Enabled: true, Facts: Facts{Required: true}, UpdateAvailable: true}
	tests := []struct {
		name string
		edit func(*PluginItem)
		want string
	}{
		{"enabled, whatever its own columns say", func(*PluginItem) {}, wordEnabled},
		{"missing", func(p *PluginItem) { p.Installed = false }, badgeMissing},
		{"broken", func(p *PluginItem) { p.Status = statusInvalid }, badgeBroken},
		{"incompatible", func(p *PluginItem) { p.Health = healthIncompatible }, badgeIncompatible},
		{"inert", func(p *PluginItem) { p.Health = healthInert }, badgeInert},
		{"not synced", func(p *PluginItem) { p.Lock.Status = lockMismatch }, badgeNotSynced},
		{"disabled", func(p *PluginItem) { p.Enabled = false }, badgeDisabled},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := healthy
			tc.edit(&p)
			if got := statusWord(p); got != tc.want {
				t.Errorf("statusWord = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNoteCell(t *testing.T) {
	tests := []struct {
		name  string
		facts Facts
		want  string
	}{
		{"nothing", Facts{}, ""},
		{"problem", Facts{Problem: "no manifest"}, "no manifest"},
		{"required and unwell", Facts{Required: true, HealthDetail: "inert", Problem: "p"}, "required; inert"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := noteCell(PluginItem{Facts: tc.facts}); got != tc.want {
				t.Errorf("noteCell = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRefreshedCell(t *testing.T) {
	const at, shown = "2026-12-17T10:12:44+01:00", "2026-12-17 09:12"
	tests := []struct {
		name  string
		cache RepoCache
		want  string
	}{
		{"fresh, in UTC", RepoCache{FetchedAt: at}, shown},
		{"stale", RepoCache{FetchedAt: at, Stale: true}, shown + " (stale)"},
		{"never fetched", RepoCache{Status: cacheNone, Stale: true}, cellNever},
		{"never, and failing", RepoCache{Status: cacheError, Error: "no gh"}, "never (failed: no gh)"},
		{"failed without a reason", RepoCache{Status: cacheError, FetchedAt: at}, shown + " (failed)"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := refreshedCell(tc.cache); got != tc.want {
				t.Errorf("refreshedCell = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAvailableVersionCell(t *testing.T) {
	table := availableTable(SearchDoc{Results: []SearchResult{
		{Name: "a", Builtin: true, PlatformSupported: true},
		{Name: "b", PlatformSupported: true},
	}}, nil)
	if table.rows[0][1] != cellBuiltIn || table.rows[1][1] != cellEmpty {
		t.Errorf("rows = %v", table.rows)
	}
}

func TestWhenPlainIsWanted(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		term     string
		terminal bool
		plain    bool
	}{
		{name: "a terminal", terminal: true, term: "xterm-256color"},
		{name: "golem's own flags", args: []string{"--verbose", "--config", "/x"}, terminal: true},
		{name: "a pipe", term: "xterm", plain: true},
		{name: "a dumb terminal", terminal: true, term: "dumb", plain: true},
		{name: "--plain", args: []string{flagPlain}, terminal: true, plain: true},
		{name: "--tab", args: []string{flagTab, "repos"}, terminal: true, plain: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fakeGol(t, sampleDocs())
			opened := false
			var out strings.Builder
			code := run(tc.args, host{
				out: &out, errOut: io.Discard, terminal: tc.terminal,
				lookup: func(string) (string, bool) { return tc.term, true },
				screen: func() error { opened = true; return nil },
			})
			if code != exitOK || opened == tc.plain || (out.Len() > 0) != tc.plain {
				t.Errorf("code %d, screen opened %v, output %q", code, opened, out.String())
			}
		})
	}
}

func TestRunWithoutSections(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		code   int
		out    string
		errOut string
	}{
		{name: "help", args: []string{"--help"}, out: textUsage},
		{name: "short help", args: []string{"-h"}, out: textUsage},
		{name: "unknown tab", args: []string{flagTab, "nope"}, code: exitFailed, errOut: errBadTab.Error()},
		{name: "no tab", args: []string{flagTab}, code: exitFailed, errOut: errBadTab.Error()},
		{name: "empty tab", args: []string{flagTab + "="}, code: exitFailed, errOut: errBadTab.Error()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ran := fakeGol(t, nil)
			code, out, errOut := invoke(tc.args...)
			if code != tc.code || out != tc.out || !strings.Contains(errOut, tc.errOut) || len(*ran) != 0 {
				t.Errorf("code %d, out %q, stderr %q, ran %q", code, out, errOut, *ran)
			}
		})
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("closed") }

func TestPlainWriteFailure(t *testing.T) {
	fakeGol(t, sampleDocs())
	if code := printPlain(brokenWriter{}, io.Discard, []tabID{tabInstalled}); code != exitFailed {
		t.Errorf("code = %d", code)
	}
}

func TestScreenFailureExits(t *testing.T) {
	var errOut strings.Builder
	code := run(nil, host{
		out: io.Discard, errOut: &errOut, terminal: true,
		lookup: func(string) (string, bool) { return "", false },
		screen: func() error { return errors.New("no screen") },
	})
	if code != exitFailed || errOut.String() != "Error: no screen\n" {
		t.Errorf("code %d, stderr %q", code, errOut.String())
	}
}

func TestRunScreenQuits(t *testing.T) {
	fakeGol(t, sampleDocs())
	err := runScreen(tea.WithInput(strings.NewReader("q")), tea.WithOutput(io.Discard),
		tea.WithWindowSize(100, 30))
	if err != nil {
		t.Errorf("err = %v", err)
	}
}
