package plugin

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/workspace"
)

// `gol plugin sync [--update [name...]] [--dir <path>] [--json]` (§4.11,
// §8.4).

const (
	actionSync   = "sync"
	resultSynced = "synced"

	codeNoWorkspace        = "no-workspace"
	codeLockStale          = "lock-stale"
	codeInvalidLock        = "invalid-lock"
	codeInvalidDeclaration = "invalid-declaration"
	codeLockUnresolvable   = "lock-unresolvable"
	codeNotPrebuilt        = "not-prebuilt"
	codeNotDeclared        = "not-declared"
	codeRepoMismatch       = "repo-mismatch"
	codeReservedName       = index.CodeReservedName

	flagUpdate = "update"
	flagDir    = "dir"
)

// errNamesNeedUpdate is plugin names given without --update.
var errNamesNeedUpdate = errors.New("plugin names are taken only with --update")

// syncFn is the sync the command runs; a seam for tests.
var syncFn = pluginpkg.Sync

// syncResultDoc is one plugin of the sync document.
type syncResultDoc struct {
	Name    string    `json:"name"`
	Status  string    `json:"status"`
	To      string    `json:"to"`
	Repo    string    `json:"repo"`
	Message string    `json:"message"`
	Error   *errorDoc `json:"error,omitempty"`
}

// syncDoc is the document of `plugin sync --json`.
type syncDoc struct {
	Schema      int             `json:"schema"`
	Action      string          `json:"action"`
	Workspace   string          `json:"workspace"`
	LockFile    string          `json:"lockFile"`
	LockUpdated bool            `json:"lockUpdated"`
	Results     []syncResultDoc `json:"results"`
	Error       *errorDoc       `json:"error,omitempty"`
}

// syncKinds are the codes and exit codes of sync's failures, in the order
// they are matched.
var syncKinds = []struct {
	kind error
	code string
	exit int
}{
	{store.ErrInvalidName, codeInvalidName, cmdutil.ExitInvalidName},
	{pluginpkg.ErrInvalidName, codeInvalidName, cmdutil.ExitInvalidName},
	{pluginpkg.ErrNoWorkspace, codeNoWorkspace, cmdutil.ExitFailure},
	{pluginpkg.ErrLockStale, codeLockStale, cmdutil.ExitIntegrity},
	{pluginpkg.ErrChecksumMismatch, codeChecksumMismatch, cmdutil.ExitIntegrity},
	{pluginpkg.ErrInvalidLock, codeInvalidLock, cmdutil.ExitIntegrity},
	{pluginpkg.ErrLockUnresolvable, codeLockUnresolvable, cmdutil.ExitFailure},
	{pluginpkg.ErrNotDeclared, codeNotDeclared, cmdutil.ExitFailure},
	{pluginpkg.ErrRepoMismatch, codeRepoMismatch, cmdutil.ExitFailure},
	{pluginpkg.ErrInvalidDeclaration, codeInvalidDeclaration, cmdutil.ExitFailure},
	{pluginpkg.ErrNotPrebuilt, codeNotPrebuilt, cmdutil.ExitFailure},
	{index.ErrReservedName, codeReservedName, cmdutil.ExitFailure},
}

// syncError gives err the exit code and the code of its kind.
func syncError(err error) (int, error) {
	for _, k := range syncKinds {
		if errors.Is(err, k.kind) {
			return k.exit, withCode(k.code, err)
		}
	}
	return exitCodeFor(err), err
}

func newSyncCmd(cliVersion func() string) *cobra.Command {
	var jsonOutput, update bool
	var dir string
	cmd := &cobra.Command{
		Use:   "sync [--update [name...]]",
		Short: "Install the plugin versions a workspace's lock file pins",
		Long: "Install exactly the plugin versions locked by .golem/plugins.lock of the workspace " +
			"holding the current directory (or --dir), and pin them to it: inside the workspace gol " +
			"runs the locked versions. Each package is checked against the lock's sha256 before it is " +
			"unpacked; only prebuilt packages are installed and no hook runs. Which version is active " +
			"elsewhere does not change, unless the plugin was not installed at all.\n\n" +
			"With --update, the plugins declared in .golem/plugins.yaml (or only those named) are " +
			"resolved again and the lock is rewritten first.",
		Args:              cobra.ArbitraryArgs,
		ValidArgsFunction: cobra.NoFileCompletions,
		RunE: pluginRunE(func(cmd *cobra.Command, args []string) error {
			opts := pluginpkg.SyncOpts{Dir: dir, Update: update, Names: args, CLIVersion: cliVersion()}
			if err := syncArgs(update, args); err != nil {
				code, coded := syncError(err)
				return fail(cmd.OutOrStdout(), jsonOutput, exitAs(code, coded))
			}
			return runSync(cmd, opts, jsonOutput)
		}),
	}
	cmd.Flags().BoolVar(&update, flagUpdate, false, "Resolve the declared plugins again and rewrite the lock first")
	cmd.Flags().StringVar(&dir, flagDir, "", "Directory to find the workspace from (default: the current directory)")
	cmd.Flags().BoolVar(&jsonOutput, jsonFlag, false, jsonFlagUsage)
	return cmd
}

// syncArgs checks the plugin names: only --update takes them, and each must
// be a name before anything is read.
func syncArgs(update bool, names []string) error {
	if len(names) > 0 && !update {
		return errNamesNeedUpdate
	}
	for _, name := range names {
		if err := workspace.ValidateName(name); err != nil {
			return err
		}
	}
	return nil
}

func runSync(cmd *cobra.Command, opts pluginpkg.SyncOpts, jsonOutput bool) error {
	res, err := syncFn(config.PluginDir(), opts)
	doc := newSyncDoc(res)
	exit := 0
	if err != nil {
		code, coded := syncError(err)
		err, exit = coded, code
		doc.Error = newErrorDoc(coded)
	}
	for _, p := range res.Plugins {
		if p.Err != nil {
			code, _ := syncError(p.Err)
			exit = cmdutil.WorstExit(exit, code)
		}
	}
	if err == nil && exit != 0 {
		err = errSyncFailed
	}
	if jsonOutput {
		printSyncNotes(cmd.ErrOrStderr(), res)
		return emit(cmd.OutOrStdout(), doc, exitAs(exit, err))
	}
	printSync(cmd.OutOrStdout(), cmd.ErrOrStderr(), res)
	return exitAs(exit, err)
}

// errSyncFailed is a sync in which some plugin failed.
var errSyncFailed = errors.New("one or more locked plugins failed to sync")

func newSyncDoc(res pluginpkg.SyncResult) syncDoc {
	doc := syncDoc{
		Schema: jsonSchema, Action: actionSync, Workspace: cleanLine(res.Workspace),
		LockFile: cleanLine(res.LockFile), LockUpdated: res.LockUpdated, Results: []syncResultDoc{},
	}
	for _, p := range res.Plugins {
		doc.Results = append(doc.Results, newSyncResultDoc(p))
	}
	return doc
}

func newSyncResultDoc(p pluginpkg.SyncPluginResult) syncResultDoc {
	r := syncResultDoc{
		Name: cleanLine(p.Name), Status: resultSynced, To: cleanLine(p.Version), Repo: cleanLine(p.Repo),
		Message: cleanLine(strings.Join(append([]string{p.Message}, p.Notes...), "; ")),
	}
	if p.Err != nil {
		_, coded := syncError(p.Err)
		r.Status, r.Error = resultFailed, newErrorDoc(coded)
		r.Message = r.Error.Message
	}
	return r
}

// printSyncNotes says on stderr what the user should know of each plugin.
func printSyncNotes(stderr io.Writer, res pluginpkg.SyncResult) {
	for _, p := range res.Plugins {
		for _, n := range p.Notes {
			_, _ = fmt.Fprintf(stderr, "note: %s\n", cleanLine(n))
		}
	}
}

func printSync(stdout, stderr io.Writer, res pluginpkg.SyncResult) {
	printSyncNotes(stderr, res)
	if res.LockUpdated {
		_, _ = fmt.Fprintf(stdout, "✓ wrote %s\n", cleanLine(res.LockFile))
	}
	for _, p := range res.Plugins {
		if p.Err != nil {
			_, _ = fmt.Fprintf(stdout, "✗ %s %s: %s\n", cleanLine(p.Name), cleanLine(p.Version), cleanLine(p.Err.Error()))
			continue
		}
		_, _ = fmt.Fprintf(stdout, "✓ %s %s: %s\n", cleanLine(p.Name), cleanLine(p.Version), cleanLine(p.Message))
	}
}

// printLockOff says on w that GOLEM_PLUGIN_LOCK=off turns workspace locks
// off (§8.5).
func printLockOff(w io.Writer) {
	if pluginpkg.LockDisabled() {
		_, _ = fmt.Fprintf(w, "note: %s=%s: workspace locks are ignored and every plugin runs its active version\n",
			workspace.EnvLock, workspace.LockOff)
	}
}

// lockDocOf is the lock entry of a `plugin list` row (§4.7).
func lockDocOf(name string) lockDoc {
	s := pluginpkg.LockStateOf(config.PluginDir(), name)
	return lockDoc{Status: s.Status, Workspace: cleanLine(s.Workspace), Version: cleanLine(s.Version)}
}

// cleanLines is cleanLine of each of ss.
func cleanLines(ss []string) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = cleanLine(s)
	}
	return out
}
