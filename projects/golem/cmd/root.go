package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/fang"
	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/duplicateguid/golem/projects/golem/internal/passthrough"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/sudoutil"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/updater"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// verbose enables detailed log output when true
var verbose bool

// prereleaseName forces a prerelease version with the given identifier (e.g. "alpha", "pr42").
// Acts as a fallback when version.yaml has no "name" field.
var prereleaseName string

// configDirFlag holds the --config value. It exists so the flag is documented
// in help output and accepted by Cobra; the value is applied earlier, straight
// from os.Args, because config initialization precedes flag parsing.
var configDirFlag string

// Package-level function variables for testability.
var (
	checkAndUpdateFn = updater.CheckAndUpdate
	osExecutableFn   = os.Executable
	reexecFn         = updater.Reexec
	osExitFn         = os.Exit
)

// rootCmd represents the base command when called without any subcommands
var rootCmd = &cobra.Command{
	Use:   "gol",
	Short: "A hermetic, container-based build orchestrator.",
	Long: `Golem is a CLI tool that provides a standardized, container-based framework for building and testing software.

It provides a standardized, container-based framework for building and testing software.

Configuration directory:
  --config <dir> overrides GOLEM_CONFIG_DIR.
  Without either override, Linux uses $XDG_CONFIG_HOME/golem (when absolute),
  otherwise ~/.config/golem. Other platforms use ~/.golem.
  The selected directory holds config.yaml, cluster data and plugins.`,
}

// Execute adds all child commands to the root command and sets flags appropriately.
// This is called by main.main(). It only needs to happen once to the rootCmd.
func Execute() {
	// Initialize config and discover plugins before Cobra parses
	// commands, so plugin subcommands are available. Because this runs
	// before flag parsing, --config has to be read straight from os.Args.
	// Likewise for --verbose: InitConfig logs which config directory it chose,
	// which is worthless if the level is only raised in the persistent pre-run
	// afterwards. PersistentPreRun still sets it, idempotently.
	if verboseInArgs(os.Args[1:]) {
		verbose = true
		log.SetLevel(log.DebugLevel)
	}
	if dir := configDirFromArgs(os.Args[1:]); dir != "" {
		config.SetConfigDir(dir)
	}
	// A config file that exists but cannot be read is fatal here, before any
	// command runs. Continuing would mean running against an empty in-memory
	// config, which is both wrong (every setting in the file is ignored) and,
	// absent the guard in InitConfig, destructive.
	if err := config.InitConfig(); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "gol: %v\n", err)
		_, _ = fmt.Fprintln(os.Stderr, "gol: refusing to continue — the file has not been modified. Fix it, or move it aside to start from defaults.")
		osExitFn(1)
		return
	}
	cmdlog.Version = Version
	registerPlugins()
	useHistory(os.Args[1:])

	err := fang.Execute(
		context.Background(),
		rootCmd,
		fang.WithVersion(Version),
		fang.WithCommit(buildCommit()),
		fang.WithErrorHandler(renderError),
	)
	if err != nil {
		osExitFn(pluginAwareExitCode(err))
	}
}

// pluginAwareExitCode returns the status golem should exit with for err.
//
// A plugin that exits non-zero is reported by [pluginpkg.PluginExitError],
// which carries the plugin's own code — and that code used to be captured and
// then discarded, because every failure exited 1. So a plugin could
// distinguish "your repo has problems" from "you typed the command wrong" and
// golem would flatten both back to 1 on the way out, which is what the
// taskfile-backed plugins' exit-code contract exists to prevent.
//
// A `gol plugin …` command that must exit with another code than 1 says so
// with [cmdutil.ExitError].
//
// A signalled process reports -1, and 0 would claim success, so anything not
// positive becomes the generic failure code.
func pluginAwareExitCode(err error) int {
	var exitErr *cmdutil.ExitError
	if errors.As(err, &exitErr) && exitErr.Code > 0 {
		return exitErr.Code
	}
	var pluginErr *pluginpkg.PluginExitError
	if errors.As(err, &pluginErr) && pluginErr.ExitCode > 0 {
		return pluginErr.ExitCode
	}
	return 1
}

// registerPlugins discovers installed plugins and registers them as
// subcommands of rootCmd. This runs before Cobra parses the command
// tree so that plugin commands are available for routing.
func registerPlugins() {
	envFn := func() pluginpkg.ExecutionEnv {
		return pluginpkg.ExecutionEnv{
			GolemVersion:  Version,
			ConfigDir:     config.ConfigDir(),
			ActiveCluster: config.ActiveCluster(),
			Verbose:       verbose,
		}
	}

	pluginpkg.SetCompletionResolver(func(ct string) []string {
		switch ct {
		case "clusters":
			return config.ClusterNames()
		default:
			return nil
		}
	})

	// Registration runs before the flags are parsed, and a dry run must not
	// migrate the plugin store.
	pluginpkg.SetReadOnly(dryRunInArgs(os.Args[1:]))
	pluginpkg.DiscoverAndRegister(rootCmd, config.PluginDir(), envFn)
}

// dryRunInArgs reports whether args ask for a dry run.
func dryRunInArgs(args []string) bool {
	for _, f := range scanFlags(args) {
		if f.name == ejectcli.FlagDryRun {
			return boolFlagValue(f.value, f.hasValue)
		}
	}
	return false
}

// configDirFromArgs extracts the value of the --config flag directly from the
// raw arguments. InitConfig has to run before Cobra parses flags (plugin
// subcommands must already be registered by then), so the flag cannot be read
// from Cobra at that point. A repeated flag keeps the last value, matching how
// pflag parses it.
func configDirFromArgs(args []string) string {
	dir := ""
	for _, f := range scanFlags(args) {
		if f.name == "config" && f.hasValue {
			dir = strings.TrimSpace(f.value)
		}
	}
	return dir
}

// verboseInArgs reports whether --verbose (or -v, including inside a shorthand
// cluster such as -yv) was requested. An explicit value is honoured — -v=false
// is a request not to be verbose — and the last occurrence wins, as in pflag.
func verboseInArgs(args []string) bool {
	verbose := false
	for _, f := range scanFlags(args) {
		if f.name == "verbose" {
			verbose = boolFlagValue(f.value, f.hasValue)
		}
	}
	return verbose
}

// flagOccurrence is one flag found in the raw arguments, named as pflag would
// name it: the canonical long name, whatever shorthand or form was written.
type flagOccurrence struct {
	name     string
	value    string
	hasValue bool
}

// scanFlags walks the raw arguments the way pflag will, before Cobra has had a
// chance to. Everything that has to be known before configuration is loaded —
// the config directory and the verbosity — is read from its result, so the two
// cannot disagree about which tokens are flags, which are values and where
// scanning stops.
//
// Scanning stops at "--" and at any command that parses its own arguments,
// which is how a plugin's flags stay the plugin's: plugin commands are not
// registered yet and pass their arguments through verbatim, so
// `gol <plugin> --config plugin.yaml` must not be read as Golem's --config.
// Until a command is named, tokens are resolved against the root persistent
// flags; afterwards against that command's own set, because whether a flag
// consumes the next token depends on which flag it is.
func scanFlags(args []string) []flagOccurrence {
	args = stripCompletionRequest(args)

	var found []flagOccurrence
	flags := rootCmd.PersistentFlags()
	commandResolved := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return found
		}

		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			token, wantsNext := scanFlagToken(flags, arg)
			// The flag takes the next token as its value, so that token is not
			// a command — otherwise `gol --prerelease-name alpha --config
			// /tmp/cfg version` would mistake "alpha" for a plugin and stop
			// before reaching --config.
			if wantsNext && i+1 < len(args) {
				i++
				last := &token[len(token)-1]
				last.value, last.hasValue = args[i], true
			}
			found = append(found, token...)
			continue
		}

		if commandResolved {
			continue
		}
		commandResolved = true
		cmd := commandParsingFlags(args[i:])
		if cmd == nil {
			return found
		}
		flags = parsedFlagSet(cmd)
	}
	return found
}

// stripCompletionRequest drops Cobra's completion token so the command line it
// carries is scanned instead. Cobra installs its hidden completion commands
// only once execution starts, which is after this pre-scan, so `golem
// __complete config edit --config /tmp/cfg` would otherwise be read as an
// unregistered plugin invocation: the scan would stop at the first token and
// completions would be computed against the default config directory rather
// than the one the user typed.
func stripCompletionRequest(args []string) []string {
	if len(args) == 0 {
		return args
	}
	switch args[0] {
	case cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
		return args[1:]
	default:
		return args
	}
}

// scanFlagToken splits one flag token — a long flag or a shorthand cluster —
// into the flags it names, and reports whether the last of them still needs the
// following argument as its value.
func scanFlagToken(flags *pflag.FlagSet, arg string) ([]flagOccurrence, bool) {
	if name, isLong := strings.CutPrefix(arg, "--"); isLong {
		f := scanLongFlag(flags, name)
		return []flagOccurrence{f}, !f.hasValue && flagTakesValue(flags, f.name)
	}
	return scanShorthandCluster(flags, strings.TrimPrefix(arg, "-"))
}

// scanLongFlag splits a "--name" or "--name=value" token.
func scanLongFlag(flags *pflag.FlagSet, token string) flagOccurrence {
	name, value, hasValue := strings.Cut(token, "=")
	if f := flags.Lookup(name); f != nil {
		name = f.Name
	}
	return flagOccurrence{name: name, value: value, hasValue: hasValue}
}

// scanShorthandCluster walks a shorthand token such as "v", "yv", "v=false" or
// "ndev", returning every flag it names and whether the last of them still
// needs the following argument as its value.
//
// The cluster has to be walked rather than searched, because a shorthand that
// takes a value swallows the remainder of the token: the "v" in `-ndev` is part
// of the value "dev" and says nothing about verbosity.
func scanShorthandCluster(flags *pflag.FlagSet, cluster string) ([]flagOccurrence, bool) {
	found := make([]flagOccurrence, 0, len(cluster))
	for i := 0; i < len(cluster); i++ {
		letter := cluster[i : i+1]
		rest := cluster[i+1:]

		name := letter
		f := flags.ShorthandLookup(letter)
		if f != nil {
			name = f.Name
		}

		// A flag that takes a value ends the cluster, taking the rest of the
		// token as its value — or the next argument when nothing is left.
		if f != nil && f.NoOptDefVal == "" {
			value := strings.TrimPrefix(rest, "=")
			found = append(found, flagOccurrence{name: name, value: value, hasValue: rest != ""})
			return found, rest == ""
		}

		// Boolean, or unknown — pflag rejects an unknown shorthand later, but
		// treating it as boolean here keeps a following -v in the same cluster
		// visible. Either way an "=value" binds to this position and ends the
		// cluster.
		if value, hasValue := strings.CutPrefix(rest, "="); hasValue {
			found = append(found, flagOccurrence{name: name, value: value, hasValue: true})
			return found, false
		}
		found = append(found, flagOccurrence{name: name})
	}
	return found, false
}

// flagTakesValue reports whether the named flag consumes the following
// argument. It mirrors pflag's own rule: a flag with no NoOptDefVal takes a
// value, a boolean carries its own default and takes none. An unknown flag is
// assumed not to, since pflag will reject it regardless.
func flagTakesValue(flags *pflag.FlagSet, name string) bool {
	f := flags.Lookup(name)
	return f != nil && f.NoOptDefVal == ""
}

// commandParsingFlags returns the built-in command args names, or nil when
// Cobra will not parse that command's flags. An unregistered name resolves
// back to the root command, which is how a plugin invocation is recognised
// before plugin discovery has run; built-ins that set DisableFlagParsing own
// their arguments just as plugins do.
func commandParsingFlags(args []string) *cobra.Command {
	cmd, _, err := rootCmd.Find(args)
	if err != nil || cmd == nil || cmd == rootCmd || cmd.DisableFlagParsing {
		return nil
	}
	return cmd
}

// parsedFlagSet returns the flag set Cobra will parse cmd's arguments against.
// InheritedFlags is what merges the parents' persistent flags into Flags();
// Cobra only does that itself once it reaches the parse it has not run yet.
func parsedFlagSet(cmd *cobra.Command) *pflag.FlagSet {
	_ = cmd.InheritedFlags()
	return cmd.Flags()
}

// boolFlagValue interprets the value half of a "--flag=value" token the way
// pflag does. A token carrying no value sets the flag.
func boolFlagValue(value string, hasValue bool) bool {
	if !hasValue {
		return true
	}
	parsed, err := strconv.ParseBool(value)
	return err == nil && parsed
}

type noSudoFlagValue struct{}

func (v *noSudoFlagValue) Set(value string) error {
	disabled, err := strconv.ParseBool(value)
	if err != nil {
		return err
	}
	// Recorded as an invocation override so a config-directory switch mid-run
	// cannot discard it; a plain viper.Set would be.
	config.SetInvocationOverride("use-sudo", !disabled)
	return nil
}

func (v *noSudoFlagValue) String() string { return "false" }

func (v *noSudoFlagValue) Type() string { return "bool" }

func init() {
	// Here you will define your flags and configuration settings.
	// Cobra supports persistent flags, which, if defined here,
	// will be global for your application.

	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "Enable verbose output: prints exact shell commands with args, streams full command logs, and adds debug flags to tools (e.g. --progress=plain for docker, --debug for helm)")
	rootCmd.PersistentFlags().StringVar(&configDirFlag, "config", "", "Path to the golem config directory (overrides "+config.EnvConfigDir+" and the platform default)")
	rootCmd.PersistentFlags().StringVar(&prereleaseName, "prerelease-name", "", "Force prerelease with the given identifier (e.g. alpha, pr42). Takes precedence over version.yaml \"name\" field.")
	rootCmd.PersistentFlags().Var(&noSudoFlagValue{}, "no-sudo", "Do not invoke sudo; run privileged commands directly and manage permissions yourself")
	// pflag decides whether a flag may be written without a value SOLELY by
	// NoOptDefVal, which Var() never sets — BoolVar sets it internally, which is
	// why the neighbouring bool flags work. Without this line `--no-sudo`
	// consumes the following token as its value and fails to parse it as a bool,
	// so every documented form of the flag is rejected.
	rootCmd.PersistentFlags().Lookup("no-sudo").NoOptDefVal = "true"
	rootCmd.PersistentFlags().BoolVar(&failOnDrift, "fail-on-drift", false, "Fail (non-zero exit) when golem-managed files have drifted, instead of only nagging locally / warning in CI. Run `gol update workspace` to reconcile.")
	preflight.AddSkipFlag(rootCmd.PersistentFlags())

	// Run every ancestor's PersistentPreRun hook, not just the closest one, so
	// the root command's central preflight (below) runs for commands that define
	// their own PersistentPreRun(E) — build, deploy, publish, test, eject,
	// generate — instead of being shadowed by them.
	//
	// The global-flag binding below rests on this too: without it cobra runs
	// only the FIRST hook found walking leaf→root, so a command with its own
	// hook would suppress this one entirely and passthrough commands would
	// silently stop honouring --skip-preflight.
	cobra.EnableTraverseRunHooks = true

	// The root pre-run is the single, central place the preflight is wired in.
	// Order matters: auto-update owns the Golem binary and runs first (a newer
	// binary re-execs and then runs its own preflight naturally), then the
	// preflight checks tools and plugins. A preflight hard gate (a missing or
	// out-of-range required tool in CI) returns an error
	// that aborts the command with a non-zero exit.
	rootCmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		// Commands that forward their command line verbatim set
		// DisableFlagParsing, which also stops cobra binding Golem's own global
		// flags. Cobra compensates by handing this hook the RAW args in that case
		// (command.go: argWoFlags = a when DisableFlagParsing), so binding them
		// here — before runPreflight below reads them — is what lets
		// --skip-preflight and --fail-on-drift work on a passthrough at all.
		// Doing it centrally means a passthrough command added
		// later cannot forget to opt in.
		if err := passthrough.Bind(cmd, args); err != nil {
			return err
		}
		// Cobra answers --help before this hook, except on a passthrough,
		// which it cannot parse. Help must not update or write anything
		// there either.
		if cmd.DisableFlagParsing && passthrough.WantsHelp(args) {
			return nil
		}
		taskrunner.SetVerbose(verbose)
		if verbose {
			log.SetLevel(log.DebugLevel)
		}
		// Before anything below can escalate. The auto-updater's system
		// install goes through sudoutil, which prompts on a TTY, so a command
		// asked not to prompt would otherwise still block here.
		sudoutil.SetNeverPrompt(nonInteractiveRequested(cmd))
		logVersionBanner(cmd)
		runAutoUpdate(cmd)
		// After the update, so a layout only a newer gol reads is judged by it.
		if err := applyLayout(cmd); err != nil {
			return err
		}
		return runPreflight(cmd)
	}
}

// nonInteractiveRequested reports whether the command being run was asked not
// to prompt. It reads the resolved command's own flags rather than a root
// flag, because --non-interactive belongs to the individual commands that
// support it; Cobra has already parsed them by the time PersistentPreRun runs.
func nonInteractiveRequested(cmd *cobra.Command) bool {
	return boolFlagSet(cmd, "non-interactive")
}

// Verbose returns true when the --verbose flag is set.
func Verbose() bool {
	return verbose
}

// skipUpdateCommands lists command names that should NOT trigger an
// auto-update check. Read-only commands (see [isReadOnly]) do not either: a
// check records its time in config.yaml and may replace the binary.
var skipUpdateCommands = map[string]bool{
	pathVersion:    true,
	pathHelp:       true,
	pathCompletion: true,
	"update":       true,
	"config":       true,
	"plugin":       true,
	"detect":       true,
}

// runAutoUpdate checks for a newer CLI release and, if one was downloaded,
// re-execs the current process with the updated binary. Errors are printed
// to stderr but never block command execution.
func runAutoUpdate(cmd *cobra.Command) {
	if skipUpdateCommands[cmd.Name()] || isUpdateSubcommand(cmd) || isReadOnly(cmd) {
		return
	}

	tag, err := checkAndUpdateFn(Version)
	if err == updater.ErrUpdateApplied {
		printReleaseNotes(tag)
		exe, exeErr := osExecutableFn()
		if exeErr != nil {
			_, _ = fmt.Fprintf(os.Stderr, "could not determine executable path for re-exec: %v\n", exeErr)
			return
		}
		// This replaces the process on Unix; on Windows it spawns a child
		// and exits with its exit code.
		if reErr := reexecFn(exe); reErr != nil {
			_, _ = fmt.Fprintf(os.Stderr, "could not re-exec after update: %v\n", reErr)
		}
	} else if err != nil {
		log.Debug("auto-update check returned error", "err", err)
	}
}
