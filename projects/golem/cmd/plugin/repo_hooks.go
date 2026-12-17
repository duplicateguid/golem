package plugin

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/spf13/cobra"
)

// `gol plugin repo hooks` (plugin spec §4.5) stores the answer about a
// repo's hooks that install and update would otherwise ask for (§5).

// hookDecisions are the answers the command takes.
var hookDecisions = []string{pluginpkg.HooksAllow, pluginpkg.HooksDeny, pluginpkg.HooksAsk}

// errBuiltInHooks refuses a decision about a built-in repo, whose hooks run.
var errBuiltInHooks = errors.New("is built in; its hooks always run")

type repoHooksDoc struct {
	Schema int    `json:"schema"`
	Repo   string `json:"repo"`
	Hooks  string `json:"hooks"`
	// CoveredPlugins is set by allow: the plugins whose first hook run is
	// not asked about.
	CoveredPlugins *[]string `json:"coveredPlugins,omitempty"`
	Error          *errorDoc `json:"error,omitempty"`
}

func newRepoHooksCmd() *cobra.Command {
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "hooks <owner/name> allow|deny|ask",
		Short: "Allow, deny or ask about the hooks of a repo's plugins",
		Long: "Set whether the install and update hooks of plugins from a repo that is not built in\n" +
			"may run: shell commands from the plugin, run with your permissions.\n\n" +
			"  allow  run them. For the plugins the repo offers now, a hook seen for the first time\n" +
			"         runs and its text is kept; a later change to it, or a hook of a plugin the\n" +
			"         repo offers later, is asked about. This trusts the repo's code, not only the\n" +
			"         hook commands.\n" +
			"  deny   refuse every hook of the repo.\n" +
			"  ask    forget the answer, so the next hook is asked about.\n\n" +
			"Hooks of built-in repos always run, and their answer cannot be set.",
		Args: cobra.MatchAll(cobra.ExactArgs(2), func(_ *cobra.Command, args []string) error {
			if !slices.Contains(hookDecisions, args[1]) {
				return fmt.Errorf("%q is not allow, deny or ask", args[1])
			}
			return nil
		}),
		ValidArgsFunction: completeRepoHooks,
		RunE: pluginRunE(func(cmd *cobra.Command, args []string) error {
			return runRepoHooks(cmd, args[0], args[1], jsonOutput)
		}),
	}
	cmd.Flags().BoolVar(&jsonOutput, jsonFlag, false, jsonFlagUsage)
	return cmd
}

func runRepoHooks(cmd *cobra.Command, repo, decision string, jsonOutput bool) error {
	w := cmd.OutOrStdout()
	doc := repoHooksDoc{Schema: jsonSchema, Repo: repo, Hooks: decision}
	err := setRepoHooks(cmd, &doc)
	switch {
	case err != nil && jsonOutput:
		doc.Error = newErrorDoc(err)
		return emit(w, doc, err)
	case err != nil:
		return err
	case jsonOutput:
		return writeJSON(w, doc)
	}
	_, _ = fmt.Fprintf(w, "✓ Hooks of %s: %s\n", doc.Repo, doc.Hooks)
	printCovered(w, doc.CoveredPlugins)
	return nil
}

// printCovered says what an allow covers; nil for any other answer.
func printCovered(w io.Writer, covered *[]string) {
	switch {
	case covered == nil:
	case len(*covered) == 0:
		_, _ = fmt.Fprintln(w, "Covers no plugin yet: each hook is asked about the first time.")
	default:
		_, _ = fmt.Fprintf(w, "Covers: %s\n", cleanLine(strings.Join(*covered, ", ")))
	}
}

// offeredNow are the plugins repo offers, fetched afresh: none when that
// fails, so that an allow never covers more than was seen.
func offeredNow(cmd *cobra.Command, c catalog, repo string) []string {
	for _, r := range refreshFn(commandContext(cmd), c.ix, c.cache, []string{repo}, false) {
		if r.Err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: could not refresh %s: %s\n",
				repo, index.CleanLine(r.Err.Error()))
			return []string{}
		}
	}
	names, _ := c.cache.Offers(repo)
	return append([]string{}, names...)
}

// setRepoHooks stores the decision of doc, under the name the index knows the
// repo by.
func setRepoHooks(cmd *cobra.Command, doc *repoHooksDoc) error {
	if err := index.ValidateRepoName(doc.Repo); err != nil {
		return withCode(codeInvalidRepo, err)
	}
	c := loadCatalog()
	current, _ := c.ix.CurrentRepo(doc.Repo)
	if e, ok := c.ix.Repo(current); ok {
		doc.Repo = e.Repo
	}
	if c.builtin(doc.Repo) {
		return withCode(codeBuiltinRepo, fmt.Errorf("%s %w", doc.Repo, errBuiltInHooks))
	}
	if doc.Hooks != pluginpkg.HooksAllow {
		return pluginpkg.SetRepoHooks(doc.Repo, doc.Hooks)
	}
	covered := offeredNow(cmd, c, doc.Repo)
	doc.CoveredPlugins = &covered
	return pluginpkg.SetRepoHooks(doc.Repo, doc.Hooks, covered...)
}

// completeRepoHooks completes the repos that are not built in, then the
// decisions.
func completeRepoHooks(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	if len(args) == 1 {
		return hookDecisions, cobra.ShellCompDirectiveNoFileComp
	}
	if len(args) > 1 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return completeAddedRepos(cmd, args, toComplete)
}
