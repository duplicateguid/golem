package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/spf13/cobra"
)

// Hook consent through the commands (plugin spec §4.5, §5).

const (
	hookedPlugin = "hooked"
	hookMarker   = "hook-ran"
	extrasURL    = "https://github.com/" + extrasRepo + ".git"
	flagJSON     = "--json"
)

// gitIn runs git in dir with an identity of its own and no user config.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// hookedManifestText is a manifest with an update and an install hook that
// leave a marker in the plugin directory.
func hookedManifestText(version, extra string) string {
	return manifestText(hookedPlugin, version, "hooks:\n  install: touch "+hookMarker+
		"\n  update: touch "+hookMarker+"\n"+extra)
}

// commitPlugin writes the plugin at version into dir and commits it.
func commitPlugin(t *testing.T, dir, version, extra string) {
	t.Helper()
	writePlugin(t, dir, hookedManifestText(version, extra))
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", version)
}

// gitInstalledPlugin installs, as a git clone, a plugin of extrasRepo whose
// next commit is version 0.3.0. The clone's origin names extrasRepo, which
// its git config serves from a local repo. The consent key is the URL git
// fetches from (`git remote get-url`), which that redirect would make the
// local repo, so a git on PATH stands in for a GitHub remote there.
func gitInstalledPlugin(t *testing.T) string {
	t.Helper()
	fakeOriginURL(t, extrasURL)
	origin := filepath.Join(t.TempDir(), "origin")
	gitIn(t, filepath.Dir(origin), "init", "-q", origin)
	source := "source:\n  type: git\n  url: " + extrasURL + "\n"
	commitPlugin(t, origin, "0.2.0", source)
	dest := filepath.Join(config.PluginDir(), hookedPlugin)
	gitIn(t, filepath.Dir(origin), "clone", "-q", origin, dest)
	gitIn(t, dest, "config", "remote.origin.url", extrasURL)
	gitIn(t, dest, "config", "url."+origin+".insteadOf", extrasURL)
	commitPlugin(t, origin, "0.3.0", source)
	// The clone is a legacy install; the store copy it migrates to is the one
	// that is used.
	return installedDirOf(config.PluginDir(), hookedPlugin)
}

// fakeOriginURL puts first on PATH a git that answers `remote get-url origin`
// with url and runs the real git for everything else.
func fakeOriginURL(t *testing.T, url string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skipf("git not found: %v", err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \" $* \" in *\" remote get-url origin \"*) echo '" + url + "'; exit 0;; esac\n" +
		"exec '" + real + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// monorepo is a repo holding the plugin under projects/, for --from-source.
func monorepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "mono")
	gitIn(t, filepath.Dir(repo), "init", "-q", repo)
	commitPlugin(t, filepath.Join(repo, "projects", "golem-"+hookedPlugin), "1.0.0", "")
	return "file://" + repo
}

func installedVersionOf(t *testing.T, name string) string {
	t.Helper()
	m, err := pluginpkg.ParseManifest(filepath.Join(installedDirOf(config.PluginDir(), name), "plugin.yaml"))
	if err != nil {
		t.Fatalf("reading %s: %v", name, err)
	}
	return m.Version
}

func markerExists(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, hookMarker))
	return err == nil
}

func TestUpdate_ConsentRequired(t *testing.T) {
	e := newTestEnv(t)
	e.addRepos(t, extrasRepo)
	dir := gitInstalledPlugin(t)

	stdout, _, err := runPlugin(t, "", "update", hookedPlugin, flagJSON)
	if code := exitCodeOf(err); code != cmdutil.ExitConsentRequired {
		t.Fatalf("exit %d (%v), want %d", code, err, cmdutil.ExitConsentRequired)
	}
	doc := decode[actionDoc](t, stdout)
	r := doc.Results[0]
	if r.Status != resultConsentRequired || r.To != "0.3.0" || r.Consent == nil || doc.Error == nil ||
		doc.Error.Code != pluginpkg.CodeConsentRequired {
		t.Fatalf("result = %+v, error %+v", r, doc.Error)
	}
	c := r.Consent
	want := []string{"plugin", "update", hookedPlugin, "--allow-hook-sha256",
		pluginpkg.HookSHA256("touch " + hookMarker), "--remember", flagJSON}
	// The hook would run in a staging directory beside the versions, which
	// becomes the directory of the new version once the update succeeds.
	newDir := filepath.Join(filepath.Dir(dir), "0.3.0")
	inStaging := filepath.Dir(c.WorkingDir) == filepath.Dir(dir) &&
		strings.HasPrefix(filepath.Base(c.WorkingDir), ".staging-")
	if c.Repo != extrasRepo || c.Reason != pluginpkg.ReasonRepoNotAllowed || !inStaging ||
		c.Hooks.Update != "touch "+hookMarker || !slices.Equal(c.Retry, want) {
		t.Errorf("consent = %+v", c)
	}
	// Nothing changed: the clone is back at the commit it was at, and the
	// hook did not run.
	if v := installedVersionOf(t, hookedPlugin); v != "0.2.0" || markerExists(dir) {
		t.Errorf("installed %s, hook ran %v; want 0.2.0 untouched", v, markerExists(dir))
	}
	// The staging directory named in the refusal is removed again.
	if _, err := os.Stat(c.WorkingDir); !os.IsNotExist(err) {
		t.Errorf("the staging directory %s outlives the refusal (stat err %v)", c.WorkingDir, err)
	}

	// The retry the screen would run allows, runs and remembers the hook.
	if _, _, err := runPlugin(t, "", c.Retry[1:]...); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if v := installedVersionOf(t, hookedPlugin); v != "0.3.0" || !markerExists(newDir) {
		t.Errorf("after the retry: installed %s, hook ran %v", v, markerExists(newDir))
	}
	if got := pluginpkg.RepoHooks(extrasRepo); got != pluginpkg.HooksAllow {
		t.Errorf("stored %q, want allow", got)
	}
	stdout, _, err = runPlugin(t, "", "repo", "list", flagJSON)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout, `"hooks": "allow"`)
}

func TestUpdate_ConsentRequiredWithoutJSON(t *testing.T) {
	newTestEnv(t)
	gitInstalledPlugin(t)
	_, _, err := runPlugin(t, "", "update", hookedPlugin)
	if code := exitCodeOf(err); code != cmdutil.ExitConsentRequired {
		t.Fatalf("exit %d (%v), want %d", code, err, cmdutil.ExitConsentRequired)
	}
	assertContains(t, err.Error(), "--allow-hooks", "gol plugin repo hooks "+extrasRepo+" allow")
}

func TestInstall_ConsentFromSource(t *testing.T) {
	newTestEnv(t)
	repo := monorepo(t)

	stdout, _, err := runPlugin(t, "", "install", hookedPlugin, "--from-source", repo, flagJSON)
	if code := exitCodeOf(err); code != cmdutil.ExitConsentRequired {
		t.Fatalf("exit %d (%v), want %d", code, err, cmdutil.ExitConsentRequired)
	}
	doc := decode[actionDoc](t, stdout)
	c := doc.Results[0].Consent
	want := []string{"plugin", "install", hookedPlugin, "--from-source=" + repo, "--allow-hook-sha256",
		pluginpkg.HookSHA256("touch " + hookMarker), "--remember", flagJSON}
	if c == nil || c.Repo != repo || doc.Results[0].Repo != repo || !slices.Equal(c.Retry, want) {
		t.Fatalf("result = %+v", doc.Results[0])
	}
	if dir := installedDirOf(config.PluginDir(), hookedPlugin); dir != "" {
		t.Fatalf("the plugin was installed at %s", dir)
	}
	// A refused install leaves nothing, not even an empty directory.
	if _, err := os.Stat(filepath.Join(pluginpkg.StoreDirFor(config.PluginDir()), hookedPlugin)); !os.IsNotExist(err) {
		t.Fatalf("the refused install left a directory in the store (stat err %v)", err)
	}
	if _, err := os.Stat(c.WorkingDir); !os.IsNotExist(err) {
		t.Fatalf("the staging directory %s outlives the refusal (stat err %v)", c.WorkingDir, err)
	}

	// --allow-hooks alone runs the hook and stores nothing.
	if _, _, err := runPlugin(t, "", "install", hookedPlugin, "--from-source", repo, "--allow-hooks"); err != nil {
		t.Fatalf("install --allow-hooks: %v", err)
	}
	dest := installedDirOf(config.PluginDir(), hookedPlugin)
	if !markerExists(dest) || pluginpkg.RepoHooks(repo) != "" {
		t.Errorf("hook ran %v, stored %q", markerExists(dest), pluginpkg.RepoHooks(repo))
	}
}

// A terminal is asked; "y" stores the answer, which the next install uses.
func TestInstall_Prompt(t *testing.T) {
	newTestEnv(t)
	repo := monorepo(t)
	orig := isTerminalFn
	isTerminalFn = func(any) bool { return true }
	t.Cleanup(func() { isTerminalFn = orig })

	_, stderr, err := runPlugin(t, "y\n", "install", hookedPlugin, "--from-source", repo)
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	assertContains(t, stderr, "will run this hook on your machine", "install: touch "+hookMarker,
		"is not a built-in repo. Allow its hooks? [y]es always / [o]nce / [N]o")
	if got := pluginpkg.RepoHooks(repo); got != pluginpkg.HooksAllow {
		t.Errorf("stored %q, want allow", got)
	}
	// The same hook is not asked about again.
	_, stderr, err = runPlugin(t, "", "install", hookedPlugin, "--from-source", repo, "--force")
	if err != nil || strings.Contains(stderr, "Allow") {
		t.Errorf("second install: %v\n%s", err, stderr)
	}
}

// --json never prompts, even on a terminal.
func TestInstall_JSONNeverPrompts(t *testing.T) {
	newTestEnv(t)
	repo := monorepo(t)
	orig := isTerminalFn
	isTerminalFn = func(any) bool { return true }
	t.Cleanup(func() { isTerminalFn = orig })
	_, stderr, err := runPlugin(t, "y\n", "install", hookedPlugin, "--from-source", repo, flagJSON)
	if exitCodeOf(err) != cmdutil.ExitConsentRequired || strings.Contains(stderr, "Allow") {
		t.Errorf("exit %d, stderr %s", exitCodeOf(err), stderr)
	}
}

// A stored deny refuses with exit 1, and names the command that allows.
func TestInstall_Denied(t *testing.T) {
	newTestEnv(t)
	repo := monorepo(t)
	if err := pluginpkg.SetRepoHooks(repo, pluginpkg.HooksDeny); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runPlugin(t, "", "install", hookedPlugin, "--from-source", repo, "--allow-hooks", flagJSON)
	if exitCodeOf(err) != cmdutil.ExitFailure {
		t.Fatalf("exit %d (%v), want 1", exitCodeOf(err), err)
	}
	doc := decode[actionDoc](t, stdout)
	if doc.Error == nil || doc.Error.Code != pluginpkg.CodeHooksDenied || doc.Results[0].Consent != nil {
		t.Errorf("doc = %+v", doc)
	}
}

func TestHookFlags_RememberNeedsAllow(t *testing.T) {
	newTestEnv(t)
	for _, args := range [][]string{
		{"install", hookedPlugin, "--remember"},
		{"update", hookedPlugin, "--remember", flagJSON},
	} {
		stdout, _, err := runPlugin(t, "", args...)
		if err == nil || !strings.Contains(err.Error(), "--remember requires --allow-hooks") {
			t.Errorf("%v: %v", args, err)
		}
		if slices.Contains(args, flagJSON) {
			assertContains(t, stdout, `"error"`)
		}
	}
}

func TestHookFlags_SHA(t *testing.T) {
	digest := pluginpkg.HookSHA256("make")
	tests := []struct {
		name    string
		flags   hookFlags
		wantErr error
	}{
		{name: "one and remember", flags: hookFlags{only: []string{digest}, remember: true}},
		{name: "several", flags: hookFlags{only: []string{digest, strings.ToUpper(digest)}}},
		{name: "too short", flags: hookFlags{only: []string{"abc123"}}, wantErr: errBadHookSHA},
		{name: "not hex", flags: hookFlags{only: []string{digest, "x" + digest[1:]}}, wantErr: errBadHookSHA},
		{name: "empty", flags: hookFlags{only: []string{""}}, wantErr: errBadHookSHA},
		{name: "remember alone", flags: hookFlags{remember: true}, wantErr: errRememberAlone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := tt.flags.policy(&cobra.Command{}, true)
			if !errors.Is(err, tt.wantErr) || err == nil && !slices.Equal(p.Only, tt.flags.only) {
				t.Errorf("policy = %+v, %v; want error %v", p, err, tt.wantErr)
			}
		})
	}
}

// The retry of a pending consent runs the hook that was shown, and only that.
func TestUpdate_RetryRunsOnlyTheShownHook(t *testing.T) {
	for _, changed := range []bool{false, true} {
		e := newTestEnv(t)
		e.addRepos(t, extrasRepo)
		gitInstalledPlugin(t)
		stdout, _, _ := runPlugin(t, "", "update", hookedPlugin, flagJSON)
		retry := decode[actionDoc](t, stdout).Results[0].Consent.Retry
		if changed {
			// Stand in for a hook that differs from the one shown.
			retry[slices.Index(retry, "--allow-hook-sha256")+1] = pluginpkg.HookSHA256("touch other")
		}
		_, _, err := runPlugin(t, "", retry[1:]...)
		// The hook runs in the new version, which then becomes the active one.
		dir := installedDirOf(config.PluginDir(), hookedPlugin)
		if (err != nil) != changed || markerExists(dir) == changed {
			t.Errorf("changed=%v: err %v, hook ran %v", changed, err, markerExists(dir))
		}
	}
}

func TestCleanText_ShowsHiddenRunes(t *testing.T) {
	// A right-to-left override and a zero-width space.
	got := cleanText("a" + string(rune(0x202e)) + "b" + string(rune(0x200b)) + "\x1b\n")
	if want := "a<U+202E>b<U+200B>\n"; got != want {
		t.Errorf("cleanText = %q, want %q", got, want)
	}
}

func TestIsTerminal(t *testing.T) {
	if isTerminalFn(strings.NewReader("")) {
		t.Error("a reader is a terminal")
	}
	f, err := os.CreateTemp(t.TempDir(), "f")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if isTerminalFn(f) {
		t.Error("a file is a terminal")
	}
}

func TestPromptOn(t *testing.T) {
	tests := []struct {
		stdin, want string
		wantErr     bool
	}{
		{stdin: "o\nrest", want: "o\n"},
		{stdin: "y", want: "y"},
		{stdin: "", wantErr: true},
	}
	for _, tt := range tests {
		cmd := &cobra.Command{}
		var errOut bytes.Buffer
		cmd.SetIn(strings.NewReader(tt.stdin))
		cmd.SetErr(&errOut)
		got, err := promptOn(cmd)("question? ")
		if got != tt.want || (err != nil) != tt.wantErr || errOut.String() != "question? " {
			t.Errorf("stdin %q: %q, %v; prompt %q", tt.stdin, got, err, errOut.String())
		}
	}
}

func TestRetryArgs(t *testing.T) {
	cmd := &cobra.Command{Use: "install"}
	var force, jsonOut, allow bool
	var branch string
	cmd.Flags().BoolVar(&force, "force", false, "")
	cmd.Flags().BoolVar(&jsonOut, jsonFlag, false, "")
	cmd.Flags().BoolVar(&allow, flagAllowHooks, false, "")
	cmd.Flags().StringVar(&branch, "branch", "", "")
	if err := cmd.ParseFlags([]string{"--force", "--branch", "dev", "--json", "--allow-hooks", "--force=false"}); err != nil {
		t.Fatal(err)
	}
	got := retryArgs(cmd, []string{hookedPlugin}, "abc")
	want := []string{"plugin", "install", hookedPlugin, "--branch=dev", "--force=false",
		"--allow-hook-sha256", "abc", "--remember", flagJSON}
	if !slices.Equal(got, want) {
		t.Errorf("retryArgs = %v, want %v", got, want)
	}
}

func TestRepoHooks(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantExit int
		wantCode string
		wantOut  string
		stored   string
		refresh  []index.RefreshResult
	}{
		{name: "allow", args: []string{extrasRepo, pluginpkg.HooksAllow, flagJSON},
			wantOut: `{"schema":1,"repo":"acme/golem-extras","hooks":"allow","coveredPlugins":["notes"]}`,
			stored:  pluginpkg.HooksAllow},
		{name: "allow says what it covers", args: []string{extrasRepo, pluginpkg.HooksAllow},
			wantOut: "Covers: notes", stored: pluginpkg.HooksAllow},
		{name: "allow, refresh failed", args: []string{extrasRepo, pluginpkg.HooksAllow, flagJSON},
			refresh: []index.RefreshResult{{Repo: extrasRepo, Err: errors.New("offline")}},
			wantOut: `"coveredPlugins": []`, stored: pluginpkg.HooksAllow},
		{name: "allow, refresh failed, without json", args: []string{extrasRepo, pluginpkg.HooksAllow},
			refresh: []index.RefreshResult{{Repo: extrasRepo, Err: errors.New("offline")}},
			wantOut: "Covers no plugin yet", stored: pluginpkg.HooksAllow},
		{name: "deny, other casing", args: []string{"ACME/golem-extras", pluginpkg.HooksDeny, flagJSON},
			wantOut: `"repo": "acme/golem-extras"`, stored: pluginpkg.HooksDeny},
		{name: "ask", args: []string{extrasRepo, pluginpkg.HooksAsk}, wantOut: "✓ Hooks of acme/golem-extras: ask"},
		{name: "not in the index", args: []string{"someone/else", pluginpkg.HooksAllow},
			wantOut: "✓ Hooks of someone/else: allow", stored: pluginpkg.HooksAllow},
		{name: "built in", args: []string{coreRepo, pluginpkg.HooksAllow, flagJSON}, wantExit: cmdutil.ExitFailure,
			wantCode: codeBuiltinRepo},
		{name: "built in, without json", args: []string{coreRepo, pluginpkg.HooksDeny}, wantExit: cmdutil.ExitFailure},
		{name: "invalid repo", args: []string{"not a repo", pluginpkg.HooksAllow, flagJSON},
			wantExit: cmdutil.ExitFailure, wantCode: codeInvalidRepo},
		{name: "invalid decision", args: []string{extrasRepo, "sometimes"}, wantExit: cmdutil.ExitFailure},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.addRepos(t, extrasRepo)
			e.cache(t, cached(extrasRepo, "", offering("notes")))
			stubRefresh(t, tt.refresh...)
			stdout, _, err := runPlugin(t, "", append([]string{"repo", "hooks"}, tt.args...)...)
			if code := exitCodeOf(err); code != tt.wantExit {
				t.Fatalf("exit %d (%v), want %d", code, err, tt.wantExit)
			}
			if tt.wantCode != "" {
				if doc := decode[repoHooksDoc](t, stdout); doc.Error == nil || doc.Error.Code != tt.wantCode {
					t.Errorf("doc = %s", stdout)
				}
			}
			if tt.wantOut != "" {
				assertContains(t, compactIfJSON(t, stdout, tt.wantOut), tt.wantOut)
			}
			if tt.wantExit == 0 && pluginpkg.RepoHooks(tt.args[0]) != tt.stored {
				t.Errorf("stored %q, want %q", pluginpkg.RepoHooks(tt.args[0]), tt.stored)
			}
		})
	}
}

// compactIfJSON compacts stdout when want is compact JSON.
func compactIfJSON(t *testing.T, stdout, want string) string {
	t.Helper()
	if !strings.HasPrefix(want, "{") {
		return stdout
	}
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(stdout)); err != nil {
		t.Fatalf("stdout is not JSON: %v", err)
	}
	return b.String()
}

func TestRepoHooks_Contract(t *testing.T) {
	e := newTestEnv(t)
	e.addRepos(t, extrasRepo)
	e.cache(t, cached(extrasRepo, "", offering("notes")))
	calls := stubRefresh(t)
	defer func() {
		if len(*calls) != 1 || !slices.Equal((*calls)[0], []string{extrasRepo}) {
			t.Errorf("refresh calls = %v", *calls)
		}
	}()
	stdout, _, err := runPlugin(t, "", "repo", "hooks", extrasRepo, pluginpkg.HooksAllow, flagJSON)
	if err != nil {
		t.Fatalf("repo hooks --json: %v", err)
	}
	checkSchemaFirst(t, stdout)
	matchContract(t, "repo-hooks.json", []byte(stdout), nil)
}

func TestRepoRemove_ForgetsConsent(t *testing.T) {
	e := newTestEnv(t)
	e.addRepos(t, extrasRepo)
	if err := pluginpkg.SetRepoHooks(extrasRepo, pluginpkg.HooksDeny); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runPlugin(t, "", "repo", "list", flagJSON)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, stdout, `"hooks": "deny"`)
	if _, _, err := runPlugin(t, "", "repo", "remove", extrasRepo); err != nil {
		t.Fatalf("repo remove: %v", err)
	}
	if got := pluginpkg.RepoHooks(extrasRepo); got != "" {
		t.Errorf("stored %q after the repo was removed", got)
	}
}

func TestCompleteRepoHooks(t *testing.T) {
	e := newTestEnv(t)
	e.addRepos(t, extrasRepo)
	repos, _ := completeRepoHooks(nil, nil, "")
	decisions, _ := completeRepoHooks(nil, []string{extrasRepo}, "")
	none, _ := completeRepoHooks(nil, []string{extrasRepo, pluginpkg.HooksAllow}, "")
	if !slices.Contains(repos, extrasRepo) || slices.Contains(repos, coreRepo) ||
		!slices.Equal(decisions, hookDecisions) || none != nil {
		t.Errorf("completions: %v, %v, %v", repos, decisions, none)
	}
}
