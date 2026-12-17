// Package passthrough supports the Golem commands that set cobra's
// DisableFlagParsing: those that forward their whole command line verbatim to an
// plugin subcommand (`repo-version` of the semver plugin), and plugin commands,
// whose flags the plugin parses.
//
// Those commands disable cobra's parser so the wrapped tool's or plugin's native
// flag set survives untouched. That switch is all-or-nothing: it also stops
// cobra binding Golem's OWN global flags, so `--verbose`, `--no-sudo`,
// `--fail-on-drift`, `--prerelease-name` and `--skip-preflight` were neither
// applied by Golem nor recognised by the wrapped tool — they were forwarded
// into it and rejected.
//
// [Bind] applies Golem's global flags for every such command, plugin commands
// included, which keep their arguments. For an external CLI, [Split] also
// restores the boundary the disabled parser used to draw: tokens naming a flag
// on Golem's global set belong to Golem, everything else is forwarded
// verbatim. A bare `--` ends the scan, so a wrapped tool that genuinely defines
// its own `--verbose` remains addressable.
package passthrough

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// doubleDash ends Golem's claim on the command line: every token after it is
// forwarded verbatim, so a wrapped tool's identically-named flag stays
// reachable.
const doubleDash = "--"

// sharedWithWrappedTools names the global flags Golem must NOT claim, because
// the wrapped tool defines a flag of the same name and the same meaning, and
// forwarding it is documented behaviour.
//
// `--prerelease-name` is the only one. `gol repo-version --help` advertises
// it as one of the semver plugin's own flags, and versions are not computed
// in-core, so the plugin is its sole consumer on a passthrough command. Claiming
// it would strip it before the plugin saw it and silently compute a version
// without the prerelease identifier — a silent wrong answer, which is strictly
// worse than the loud rejection this package exists to fix.
//
// Everything else on the global set is consumed by Golem before the wrapped
// tool is spawned and is meaningless to it, so claiming those is safe. Where a
// wrapped tool coincidentally defines a same-named flag it does not share the
// meaning of, `--` addresses it explicitly.
var sharedWithWrappedTools = map[string]bool{
	"prerelease-name": true,
}

// Split partitions args into the tokens that name a flag in global and the
// tokens to forward verbatim to the wrapped tool.
//
// A token is Golem's only when global actually defines it, so an unknown flag
// is forwarded rather than swallowed. That direction is deliberate: pflag's
// FParseErrWhitelist would instead DROP unknown flags, turning a wrapped tool's
// unrecognised flag into a silent no-op.
//
// The first bare `--` terminates the scan and is itself dropped, matching the
// convention every wrapped CLI already understands.
func Split(global *pflag.FlagSet, args []string) (own, forward []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == doubleDash {
			return own, append(forward, args[i+1:]...)
		}
		flag := lookup(global, arg)
		if flag == nil {
			forward = append(forward, arg)
			continue
		}
		own = append(own, arg)
		if needsSeparateValue(flag, arg) && i+1 < len(args) {
			own = append(own, args[i+1])
			i++
		}
	}
	return own, forward
}

// lookup resolves the flag a token names on global, or nil when the token is
// not a flag global defines. It understands `--name`, `--name=value` and the
// single-character shorthand `-n`; a shorthand cluster such as `-abc` is not
// Golem's to claim and is forwarded.
func lookup(global *pflag.FlagSet, arg string) *pflag.Flag {
	if global == nil {
		return nil
	}
	if name, ok := strings.CutPrefix(arg, doubleDash); ok {
		name, _, _ = strings.Cut(name, "=")
		if sharedWithWrappedTools[name] {
			return nil
		}
		return global.Lookup(name)
	}
	short, ok := strings.CutPrefix(arg, "-")
	if !ok || len(short) != 1 {
		return nil
	}
	flag := global.ShorthandLookup(short)
	if flag != nil && sharedWithWrappedTools[flag.Name] {
		return nil
	}
	return flag
}

// needsSeparateValue reports whether the flag consumes the following token.
// It mirrors pflag's own rule — a flag may be given without a value exactly
// when NoOptDefVal is set — rather than inferring it from Type(), which is what
// made `--no-sudo` swallow the next argument.
func needsSeparateValue(flag *pflag.Flag, arg string) bool {
	if strings.Contains(arg, "=") {
		return false
	}
	return flag.NoOptDefVal == ""
}

// Apply binds own onto global. It is called from the root command's
// PersistentPreRunE, which cobra runs BEFORE the wrapped command's RunE, so
// flags that gate the preflight — `--skip-preflight` above all — take effect
// while there is still a decision left to influence.
func Apply(global *pflag.FlagSet, own []string) error {
	if global == nil || len(own) == 0 {
		return nil
	}
	if err := global.Parse(own); err != nil {
		return fmt.Errorf("parsing golem flags: %w", err)
	}
	return nil
}

// Forward returns just the tokens to hand to the wrapped tool.
func Forward(cmd *cobra.Command, args []string) []string {
	_, forward := Split(globalFlags(cmd), args)
	return forward
}

// Bind extracts Golem's global flags from a passthrough command line and
// applies them. It is a no-op for commands that parse their flags normally.
func Bind(cmd *cobra.Command, args []string) error {
	if cmd == nil || !cmd.DisableFlagParsing {
		return nil
	}
	global := globalFlags(cmd)
	own, _ := Split(global, args)
	return Apply(global, own)
}

// globalFlags returns the persistent flag set of the root command — the flags
// that every command's --help advertises under FLAGS.
func globalFlags(cmd *cobra.Command) *pflag.FlagSet {
	if cmd == nil {
		return nil
	}
	return cmd.Root().PersistentFlags()
}

// WantsHelp reports whether args ask for this command's help. Tokens after a
// bare `--` belong to the wrapped tool, so `-- --help` asks the wrapped tool
// for ITS help and is not intercepted.
func WantsHelp(args []string) bool {
	for _, arg := range args {
		if arg == doubleDash {
			return false
		}
		if arg == "-h" || arg == "--help" {
			return true
		}
	}
	return false
}

// ShowHelp renders cmd's own Golem help, then appends the wrapped tool's help
// under a heading that names it.
//
// Before this, `--help` on a forwarding command reached only the wrapped
// binary, so the USAGE line named the wrong program and the Golem command's
// own Long description was unreachable by any invocation.
//
// forwardHelp is best-effort: Golem's help must render with the wrapped binary
// absent, so its failure is reported inline rather than returned.
func ShowHelp(cmd *cobra.Command, tool string, forwardHelp func() error) error {
	if err := cmd.Help(); err != nil {
		return fmt.Errorf("rendering help for %s: %w", cmd.CommandPath(), err)
	}
	out := cmd.OutOrStdout()
	_, _ = fmt.Fprintf(out, "\nFlags of the wrapped %s binary, forwarded verbatim:\n\n", tool)
	if forwardHelp == nil {
		return nil
	}
	if err := forwardHelp(); err != nil {
		_, _ = fmt.Fprintf(out, "  (%s is unavailable: %v)\n", tool, err)
	}
	return nil
}

// AttributeFailure tells the user that a non-zero exit came from the wrapped
// tool rather than from Golem, by writing one line to w (Golem's stderr).
//
// The wrapped tools render their errors with the same fang error box Golem
// uses, and the exit status is propagated verbatim, so without this line a
// wrapped tool's failure is byte-identical in shape to a Golem one. The only
// distinguishing signal was an exit code Golem never produces, which users
// do not inspect — so they debugged Golem's source for the wrapped tool's errors.
// tool is the command line as the user would recognise it, e.g.
// "golem-semver repo-version"; its first word names the program to blame.
//
// It is written to stderr only and after the wrapped tool has finished, so a
// machine-read stdout stays byte-for-byte the tool's own.
func AttributeFailure(w io.Writer, tool string, code int) {
	binary := tool
	if fields := strings.Fields(tool); len(fields) > 0 {
		binary = fields[0]
	}
	_, _ = fmt.Fprintf(w, "gol: %s exited with status %d. Any error above was reported by %s, not by golem.\n",
		tool, code, binary)
}
