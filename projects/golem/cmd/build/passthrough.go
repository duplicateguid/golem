package build

import (
	"fmt"

	"github.com/spf13/cobra"
)

// flagEnv is the repeatable flag name used by build verbs to forward
// arbitrary environment variables into the build container.
const flagEnv = "env"

// envFlagUsage is the shared usage string for the --env flag registered by
// every "gol build <lang>" verb. It deliberately does not name --local:
// only the go and pnpm verbs have a local path, so mentioning it here would
// be misleading in java/dotnet/python help output. Each verb's long
// description covers its own container/local specifics.
const envFlagUsage = "Extra environment variable KEY=VALUE applied to the build environment (repeatable)"

// maxPositionalArgs returns a cobra.PositionalArgs validator that allows at
// most n positional arguments BEFORE a "--" separator. Unlike
// cobra.MaximumNArgs, it does not count arguments after "--": those are
// pass-through arguments forwarded verbatim to the build container (or the
// local toolchain command) and are validated by the callee, not by us.
func maxPositionalArgs(n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		positional, _ := splitDashArgs(cmd, args)
		if len(positional) > n {
			return fmt.Errorf("%s accepts at most %d positional arg(s) before \"--\", received %d", cmd.CommandPath(), n, len(positional))
		}
		return nil
	}
}

// splitDashArgs splits args into the positional arguments preceding a "--"
// separator and the pass-through arguments following it. cmd.ArgsLenAtDash
// reports the number of args before the dash, or -1 if no dash was present.
// When "--" is present with nothing after it, passthrough is nil (not a
// one-element slice containing an empty string).
func splitDashArgs(cmd *cobra.Command, args []string) (positional []string, passthrough []string) {
	dashAt := cmd.ArgsLenAtDash()
	if dashAt < 0 {
		return args, nil
	}
	positional = args[:dashAt]
	if dashAt < len(args) {
		passthrough = args[dashAt:]
	}
	return positional, passthrough
}

// addPassthroughFlags registers the repeatable --env flag on cmd, storing
// values in env. StringArrayVar is used (not StringSliceVar) so that values
// containing commas (e.g. "GOFLAGS=-mod=mod,-x") are preserved intact rather
// than being split.
func addPassthroughFlags(cmd *cobra.Command, env *[]string) {
	cmd.Flags().StringArrayVar(env, flagEnv, nil, envFlagUsage)
}
