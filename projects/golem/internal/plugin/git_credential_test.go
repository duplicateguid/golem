//go:build !windows

package plugin

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestRunGit_AuthenticatesGitHubThroughGh pins how git reaches a private
// GitHub repository: through gh's credential helper, scoped to
// https://github.com, after a reset of the configured helpers, passed per
// invocation, and never as a token.
func TestRunGit_AuthenticatesGitHubThroughGh(t *testing.T) {
	tests := []struct {
		name     string
		loggedIn bool
		wantArgv string
	}{
		{name: "gh logged in", loggedIn: true,
			wantArgv: "-c credential.https://github.com.helper= " +
				"-c credential.https://github.com.helper=!gh auth git-credential " +
				"clone https://github.com/o/r.git dest"},
		{name: "gh not logged in", wantArgv: "clone https://github.com/o/r.git dest"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			script := "#!/bin/sh\nprintf '%s' \"$*\"\n"
			if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir)
			stubGhLoggedIn(t, tt.loggedIn)

			out, err := runGit("clone", "https://github.com/o/r.git", "dest")
			if err != nil {
				t.Fatalf("runGit: %v", err)
			}
			if out != tt.wantArgv {
				t.Errorf("git argv = %q, want %q", out, tt.wantArgv)
			}
			if strings.Contains(out, "token") || strings.Contains(out, "@github.com") {
				t.Errorf("credentials leaked into argv: %q", out)
			}
		})
	}
}

func stubGhLoggedIn(t *testing.T, loggedIn bool) {
	t.Helper()
	orig := ghLoggedInFn
	ghLoggedInFn = func() bool { return loggedIn }
	t.Cleanup(func() { ghLoggedInFn = orig })
}

// fakeGh puts a gh on PATH that holds a github.com token when loggedIn is true.
func fakeGh(t *testing.T, loggedIn bool) {
	t.Helper()
	exit := "1"
	if loggedIn {
		exit = "0"
	}
	script := `#!/bin/sh
case "$*" in
"auth token --hostname github.com") exit ` + exit + ` ;;
"auth git-credential get") printf 'username=x-access-token\npassword=fake-gh-token\n' ;;
"auth git-credential "*) ;;
*) exit 96 ;;
esac
`
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestGhLoggedIn(t *testing.T) {
	for _, loggedIn := range []bool{true, false} {
		fakeGh(t, loggedIn)
		if got := ghHoldsToken(); got != loggedIn {
			t.Errorf("ghHoldsToken() = %v, want %v", got, loggedIn)
		}
	}
	t.Setenv("PATH", t.TempDir())
	if ghHoldsToken() {
		t.Error("ghLoggedInFn() = true without gh on PATH")
	}
}

// TestSetGHLoggedInForTests: the seam replaces the check and puts it back, and
// the package's tests start with the check stubbed to "not logged in".
func TestSetGHLoggedInForTests(t *testing.T) {
	if ghLoggedInFn() {
		t.Fatal("the test binary starts with a real gh check")
	}
	restore := SetGHLoggedInForTests(func() bool { return true })
	if !ghLoggedInFn() {
		t.Error("the stub was not installed")
	}
	restore()
	if ghLoggedInFn() {
		t.Error("restore did not put the check back")
	}
}

// storedCredentials makes real git get a github.com credential and then
// approve it, as it does after a successful fetch, with a `store` helper in the
// user's global config. It returns what the helper wrote.
func storedCredentials(t *testing.T, credentialArgs []string) string {
	t.Helper()
	home := t.TempDir()
	globalConfig := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(globalConfig, []byte("[credential]\n\thelper = store\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("GIT_CONFIG_GLOBAL", globalConfig)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")

	credential := func(action, input string) string {
		cmd := exec.Command("git", append(append([]string{}, credentialArgs...), "credential", action)...)
		cmd.Dir = home
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git credential %s: %v", action, err)
		}
		return string(out)
	}
	filled := credential("fill", "protocol=https\nhost=github.com\n\n")
	if !strings.Contains(filled, "password=fake-gh-token") {
		t.Fatalf("gh did not supply the credential: %q", filled)
	}
	credential("approve", filled)

	stored, err := os.ReadFile(filepath.Join(home, ".git-credentials"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(stored)
}

// TestGitCredentialArgs_UserHelpersNeverGetTheGhToken runs real git: without
// the reset, the user's helper is told to store the token gh supplied.
func TestGitCredentialArgs_UserHelpersNeverGetTheGhToken(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("git not available: %v", err)
	}
	// The fake gh on PATH is what the real check runs, never the owner's gh.
	fakeGh(t, true)
	orig := ghLoggedInFn
	ghLoggedInFn = ghHoldsToken
	t.Cleanup(func() { ghLoggedInFn = orig })
	args := gitCredentialArgs()

	if got := storedCredentials(t, args); got != "" {
		t.Errorf("the user's credential helper stored %q", got)
	}
	// The control: the same run without the reset does leak, so the check
	// above can fail.
	if got := storedCredentials(t, args[2:]); !strings.Contains(got, "fake-gh-token") {
		t.Errorf("without the reset the store helper wrote %q; the test proves nothing", got)
	}
}
