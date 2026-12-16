package remote

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestRunHelmRepoRemove_FailureIsNonFatal asserts that a failing
// `helm repo remove` does not fail the command.
//
// The remote has already been deleted from config.yaml by the time the helm
// client is touched, so returning an error here would report failure for an
// operation that actually succeeded, and would invite the user to retry a
// removal that can no longer work. The failure must instead be surfaced as a
// note on stderr while the command still succeeds.
func TestRunHelmRepoRemove_FailureIsNonFatal(t *testing.T) {
	tests := []struct {
		name       string
		helmOutput string
		helmFails  bool
		wantNote   bool
	}{
		{
			name:      "helm succeeds, no note",
			helmFails: false,
			wantNote:  false,
		},
		{
			name:       "helm fails, note on stderr but command succeeds",
			helmOutput: "Error: no repo named \"gone\" found",
			helmFails:  true,
			wantNote:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotArgs []string
			t.Cleanup(stubGuard(&execCommandFn, func(name string, args ...string) *exec.Cmd {
				gotArgs = append([]string{name}, args...)
				if tt.helmFails {
					// `false` exits non-zero; echo the message on the way out.
					return exec.Command("sh", "-c", "echo '"+tt.helmOutput+"'; exit 1")
				}
				return exec.Command("true")
			}))
			t.Cleanup(stubGuard(&removeHelmRemoteFn, func(string) error { return nil }))

			stdout, stderr, err := execCmd(t, "remove", "helm", "my-repo")
			if err != nil {
				t.Fatalf("helm client failure must not fail the command, got %v", err)
			}
			if !strings.Contains(stdout, "removed") {
				t.Errorf("expected the removal to be reported as successful, stdout: %q", stdout)
			}

			gotNote := strings.Contains(stderr, "helm repo remove failed")
			if gotNote != tt.wantNote {
				t.Errorf("note on stderr = %v, want %v (stderr: %q)", gotNote, tt.wantNote, stderr)
			}
			if tt.wantNote && !strings.Contains(stderr, tt.helmOutput) {
				t.Errorf("the note should carry helm's own output, stderr: %q", stderr)
			}

			want := []string{"helm", "repo", "remove", "my-repo"}
			if strings.Join(gotArgs, " ") != strings.Join(want, " ") {
				t.Errorf("helm argv = %v, want %v", gotArgs, want)
			}
		})
	}
}

// TestRemoveRemote_ConfigFailureIsFatal is the counterpart: a failure to
// remove the remote from config.yaml *is* fatal, and the helm client must not
// be touched afterwards.
func TestRemoveRemote_ConfigFailureIsFatal(t *testing.T) {
	helmCalled := false
	t.Cleanup(stubGuard(&execCommandFn, func(name string, args ...string) *exec.Cmd {
		helmCalled = true
		return exec.Command("true")
	}))
	t.Cleanup(stubGuard(&removeHelmRemoteFn, func(string) error {
		return fmt.Errorf("remote %q not found", "missing-repo")
	}))

	_, _, err := execCmd(t, "remove", "helm", "missing-repo")
	if err == nil {
		t.Fatal("expected a config removal failure to be reported")
	}
	if helmCalled {
		t.Error("the helm client must not be touched when the config removal failed")
	}
}

// TestCompleteRemoteArgs drives the shell-completion function wired into the
// show and remove commands.
func TestCompleteRemoteArgs(t *testing.T) {
	t.Cleanup(stubGuard(&helmRemoteNamesFn, func() []string { return []string{"charts-a", "charts-b"} }))
	t.Cleanup(stubGuard(&dockerRemoteNamesFn, func() []string { return []string{"registry-a"} }))

	tests := []struct {
		name string
		args []string
		want []string
	}{
		{name: "no args completes the type", args: nil, want: []string{"helm", "docker"}},
		{name: "helm completes helm names", args: []string{"helm"}, want: []string{"charts-a", "charts-b"}},
		{name: "docker completes docker names", args: []string{"docker"}, want: []string{"registry-a"}},
		{name: "unknown type completes nothing", args: []string{"bogus"}, want: nil},
		{name: "both args given completes nothing", args: []string{"helm", "charts-a"}, want: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, directive := completeRemoteArgs(tt.args)
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("completeRemoteArgs(%v) = %v, want %v", tt.args, got, tt.want)
			}
			if directive != cobra.ShellCompDirectiveNoFileComp {
				t.Errorf("completion must never fall back to file completion, got %v", directive)
			}
		})
	}
}

// TestRemoteCmds_ValidArgsFunctionWired asserts the show and remove commands
// actually expose the completion function, not merely that the function
// exists.
func TestRemoteCmds_ValidArgsFunctionWired(t *testing.T) {
	t.Cleanup(stubGuard(&helmRemoteNamesFn, func() []string { return []string{"charts-a"} }))
	t.Cleanup(stubGuard(&dockerRemoteNamesFn, func() []string { return nil }))

	for _, name := range []string{"show", "remove"} {
		t.Run(name, func(t *testing.T) {
			sub := findSubcommand(t, name)
			if sub.ValidArgsFunction == nil {
				t.Fatalf("%s has no ValidArgsFunction", name)
			}

			got, directive := sub.ValidArgsFunction(sub, []string{"helm"}, "")
			if strings.Join(got, ",") != "charts-a" {
				t.Errorf("%s completion = %v, want [charts-a]", name, got)
			}
			if directive != cobra.ShellCompDirectiveNoFileComp {
				t.Errorf("%s directive = %v", name, directive)
			}
		})
	}
}

// findSubcommand returns the named direct subcommand of the remote command.
func findSubcommand(t *testing.T, name string) *cobra.Command {
	t.Helper()
	for _, c := range NewRemoteCmd().Commands() {
		if c.Name() == name {
			return c
		}
	}
	t.Fatalf("subcommand %q not found", name)
	return nil
}
