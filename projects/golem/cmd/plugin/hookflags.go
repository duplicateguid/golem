package plugin

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
)

// The hook consent flags of install and update (plugin spec §5.4).

const (
	flagAllowHooks   = "allow-hooks"
	flagAllowHookSHA = "allow-hook-sha256"
	flagRemember     = "remember"
)

var (
	errRememberAlone = errors.New("--" + flagRemember + " requires --" + flagAllowHooks +
		" or --" + flagAllowHookSHA)
	errBadHookSHA = errors.New("--" + flagAllowHookSHA + " takes a SHA-256 in hex")
)

// isTerminalFn reports whether a command's stdin or stderr is a terminal. A
// seam for tests.
var isTerminalFn = func(stream any) bool {
	f, ok := stream.(interface{ Fd() uintptr })
	return ok && (isatty.IsTerminal(f.Fd()) || isatty.IsCygwinTerminal(f.Fd()))
}

// hookFlags are --allow-hooks, --allow-hook-sha256 and --remember.
type hookFlags struct {
	allow, remember bool
	only            []string
}

func (f *hookFlags) register(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&f.allow, flagAllowHooks, false,
		"Run the hooks of plugins from repos that are not built in, for this run, without asking, "+
			"whatever is downloaded")
	cmd.Flags().StringArrayVar(&f.only, flagAllowHookSHA, nil,
		"Run, without asking, only a hook whose text has this SHA-256 (repeatable); refuse any other")
	cmd.Flags().BoolVar(&f.remember, flagRemember, false,
		"With --"+flagAllowHooks+" or --"+flagAllowHookSHA+
			": also allow those repos' hooks from now on, as they are now")
}

// policy is what the command may do about a hook that needs consent. It asks
// only when stdin and stderr are terminals and no document is being written.
func (f hookFlags) policy(cmd *cobra.Command, jsonOutput bool) (pluginpkg.HookPolicy, error) {
	if f.remember && !f.allow && len(f.only) == 0 {
		return pluginpkg.HookPolicy{}, errRememberAlone
	}
	for _, digest := range f.only {
		if raw, err := hex.DecodeString(strings.TrimSpace(digest)); err != nil || len(raw) != sha256.Size {
			return pluginpkg.HookPolicy{}, fmt.Errorf("%w: %q", errBadHookSHA, digest)
		}
	}
	p := pluginpkg.HookPolicy{Allow: f.allow, Remember: f.remember, Only: f.only}
	if !jsonOutput && isTerminalFn(cmd.InOrStdin()) && isTerminalFn(cmd.ErrOrStderr()) {
		p.Ask = promptOn(cmd)
	}
	return p, nil
}

// promptOn asks on cmd's stderr and reads one line of its stdin.
func promptOn(cmd *cobra.Command) func(string) (string, error) {
	in := bufio.NewReader(cmd.InOrStdin())
	return func(prompt string) (string, error) {
		_, _ = fmt.Fprint(cmd.ErrOrStderr(), prompt)
		line, err := in.ReadString('\n')
		if err != nil && line == "" {
			return "", err
		}
		return line, nil
	}
}

// hookHelp is the part of install's and update's help about hooks.
const hookHelp = `
Hooks:
  A plugin built from source (--from-source, a git clone, a local path, or a
  release package that is not prebuilt) may run an install or update hook: a
  shell command from the plugin, run with your permissions. Hooks of plugins
  from built-in repos and from local paths run as before. A hook from any other
  repo runs only with consent: gol shows it and asks once per repo, and asks
  again when a hook changes. Allowing a hook trusts the repo's code, not only
  the command. Without a terminal, or with --json, the command exits 3 instead.
  --allow-hooks allows whatever is downloaded, for one run;
  --allow-hook-sha256 allows only hooks with the given text. With --remember
  either also stores the allowance.
  ` + "`gol plugin repo hooks <repo> allow|deny|ask`" + ` sets the answer for a repo.
`
