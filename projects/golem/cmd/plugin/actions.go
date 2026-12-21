package plugin

import (
	"cmp"
	"errors"
	"io"
	"slices"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// The result document every mutating command writes with --json (plugin spec
// §4.9).

const (
	actionInstall = "install"
	actionUpdate  = "update"
	actionRemove  = "remove"
	actionEnable  = "enable"
	actionDisable = "disable"

	resultInstalled        = "installed"
	resultAlreadyInstalled = "already-installed"
	resultUpdated          = "updated"
	resultUpToDate         = "up-to-date"
	resultSkipped          = "skipped"
	resultRemoved          = "removed"
	resultEnabled          = "enabled"
	resultDisabled         = "disabled"
	resultRefused          = "refused"
	resultFailed           = "failed"
	resultConsentRequired  = pluginpkg.CodeConsentRequired
)

var (
	errUpdatesFailed = errors.New("one or more plugins failed to update")
	errNeedsYes      = errors.New("remove --json cannot ask for confirmation: pass --yes")
)

type actionResult struct {
	Name    string      `json:"name"`
	Status  string      `json:"status"`
	From    string      `json:"from"`
	To      string      `json:"to"`
	Repo    string      `json:"repo"`
	Message string      `json:"message"`
	Consent *consentDoc `json:"consent,omitempty"`
	Error   *errorDoc   `json:"error,omitempty"`
}

// consentDoc is a hook waiting for consent (§4.9, §5.5).
type consentDoc struct {
	Repo       string            `json:"repo"`
	Plugin     string            `json:"plugin"`
	Version    string            `json:"version"`
	Reason     string            `json:"reason"`
	Hooks      hooksDoc          `json:"hooks"`
	Approved   map[string]string `json:"approved"`
	WorkingDir string            `json:"workingDir"`
	Retry      []string          `json:"retry"`
	// digest is the SHA-256 of the hook waiting to run, which Retry carries.
	digest string
}

func newConsentDoc(c *pluginpkg.HookConsent) *consentDoc {
	approved := make(map[string]string, len(c.Approved))
	for kind, text := range c.Approved {
		approved[kind] = cleanText(text)
	}
	return &consentDoc{
		Repo: cleanLine(c.Repo), Plugin: cleanLine(c.Plugin), Version: cleanLine(c.Version), Reason: c.Reason,
		Hooks:    hooksDoc{Install: cleanText(c.Hooks.Install), Update: cleanText(c.Hooks.Update)},
		Approved: approved, WorkingDir: c.WorkingDir, Retry: []string{}, digest: c.SHA256(),
	}
}

// retryArgs is the argument vector after `gol` that runs cmd again on args
// with the hook whose SHA-256 is digest, and no other, allowed and remembered:
// what the screen runs once the user has confirmed the hook in its preview.
func retryArgs(cmd *cobra.Command, args []string, digest string) []string {
	out := append([]string{"plugin", cmd.Name()}, args...)
	cmd.Flags().Visit(func(f *pflag.Flag) {
		switch {
		case slices.Contains([]string{jsonFlag, flagAllowHooks, flagAllowHookSHA, flagRemember}, f.Name):
		case f.Value.Type() == "bool" && f.Value.String() == "true":
			out = append(out, "--"+f.Name)
		default:
			out = append(out, "--"+f.Name+"="+f.Value.String())
		}
	})
	return append(out, "--"+flagAllowHookSHA, digest, "--"+flagRemember, "--"+jsonFlag)
}

type actionDoc struct {
	Schema  int            `json:"schema"`
	Action  string         `json:"action"`
	Results []actionResult `json:"results"`
	Error   *errorDoc      `json:"error,omitempty"`
}

func newActionDoc(action string, results ...actionResult) actionDoc {
	if results == nil {
		results = []actionResult{}
	}
	return actionDoc{Schema: jsonSchema, Action: action, Results: results}
}

// failed marks r as the result of err.
func (r actionResult) failed(err error) actionResult {
	r.Error = newErrorDoc(err)
	r.Status, r.Message, r.To = resultFailed, r.Error.Message, ""
	var consent *pluginpkg.ConsentError
	if errors.As(err, &consent) && consent.Consent != nil {
		// The package names the plugin and its repo, which an install from
		// "org/repo" did not know.
		r.Consent = newConsentDoc(consent.Consent)
		r.Status, r.Name, r.To = resultConsentRequired, r.Consent.Plugin, r.Consent.Version
		r.Repo = cmp.Or(r.Repo, r.Consent.Repo)
		return r
	}
	if r.Error.Code == pluginpkg.RequiredPluginCode || r.Error.Code == codeConfirmationRequired {
		r.Status = resultRefused
	}
	return r
}

// emitAction writes the document of an action on one plugin.
func emitAction(cmd *cobra.Command, action string, r actionResult, err error) error {
	doc := newActionDoc(action, r)
	if err != nil {
		doc.Results[0] = r.failed(err)
		doc.Error = doc.Results[0].Error
		if c := doc.Results[0].Consent; c != nil {
			c.Retry = retryArgs(cmd, cmd.Flags().Args(), c.digest)
		}
	}
	return emit(cmd.OutOrStdout(), doc, exitAs(exitCodeFor(err), err))
}

// installedVersion is the version of name that runs here, "" when none does.
func installedVersion(name string) string {
	located, err := pluginpkg.LocateIn(config.PluginDir(), name)
	if err != nil {
		return ""
	}
	return located.Version
}

// repoOf is today's name of the repo name is installed from, "" for none.
func repoOf(name string) string {
	return loadCatalog().currentRepo(installedSource(name))
}

func installJSON(cmd *cobra.Command, source string, opts pluginpkg.InstallOpts) error {
	defer pluginpkg.SendHookOutput(cmd.ErrOrStderr())()
	name := pluginpkg.SourceName(source)
	r := actionResult{Name: cleanLine(name), From: installedVersion(name)}
	res, err := install(source, opts)
	if err != nil {
		return emitAction(cmd, actionInstall, r, err)
	}
	m := res.Manifest
	r.Name, r.To, r.Status = m.Name, cleanLine(m.Version), resultInstalled
	r.Message = "installed v" + r.To
	if res.AlreadyInstalled {
		r.From, r.Status = r.To, resultAlreadyInstalled
		r.Message = "v" + r.To + " already installed"
	}
	r.Repo = repoOf(m.Name)
	printInstallResult(io.Discard, cmd.ErrOrStderr(), res) // the release note
	return emitAction(cmd, actionInstall, r, nil)
}

// updateOne updates name and reports what happened.
func updateOne(stderr io.Writer, name string, opts pluginpkg.UpdateOpts) (actionResult, error) {
	r := actionResult{Name: name, From: installedVersion(name)}
	if err := refuseWorkspaceOnly(name); err != nil {
		return r, err
	}
	res, err := pluginpkg.UpdateWithOpts(name, config.PluginDir(), opts)
	r.Repo = repoOf(name)
	if err != nil {
		return r, missingPluginError(name, err)
	}
	r.From, r.Status, r.Message = cleanLine(res.OldVersion), resultUpdated, cleanLine(updateMessage(res))
	r.To = cleanLine(res.NewVersion)
	switch {
	case res.Skipped:
		r.Status, r.To = resultSkipped, ""
		// The message of an unoffered skip already holds the whole reason.
		if res.Error != nil && !errors.Is(res.Error, pluginpkg.ErrNotOffered) {
			r.Message += ": " + cleanLine(res.Error.Error())
		}
		if noAsset(res) {
			// The reason code of a skip, which is not a failure.
			r.Error = &errorDoc{Code: codeNoAsset, Message: cleanLine(res.Error.Error())}
			warnNoAsset(stderr, res)
		}
	case res.AssetChanged:
	case res.UpToDate:
		r.Status = resultUpToDate
	}
	return r, nil
}

func updateSingleJSON(cmd *cobra.Command, name string, opts pluginpkg.UpdateOpts) error {
	defer pluginpkg.SendHookOutput(cmd.ErrOrStderr())()
	r, err := updateOne(cmd.ErrOrStderr(), name, opts)
	return emitAction(cmd, actionUpdate, r, err)
}

// failures collects the failed updates of one run. The one whose exit code
// ranks first (§0.2) decides the command's.
type failures struct {
	exit int
	err  error
}

func (f *failures) add(err error) {
	code := exitCodeFor(err)
	if worst := cmdutil.WorstExit(f.exit, code); worst != f.exit {
		f.exit, f.err = worst, err
	}
}

// result is the aggregate error, nil when nothing failed.
func (f *failures) result() error {
	if f.err == nil {
		return nil
	}
	return exitAs(f.exit, errUpdatesFailed)
}

func updateAllJSON(cmd *cobra.Command, opts pluginpkg.UpdateOpts) error {
	defer pluginpkg.SendHookOutput(cmd.ErrOrStderr())()
	plugins, err := pluginpkg.Discover(config.PluginDir())
	if err != nil {
		return fail(cmd.OutOrStdout(), true, err)
	}
	doc := newActionDoc(actionUpdate)
	var failed failures
	for _, p := range plugins {
		if pluginpkg.WorkspaceOnly(config.PluginDir(), p.Manifest.Name) {
			doc.Results = append(doc.Results, skipWorkspaceOnly(p.Manifest.Name))
			continue
		}
		r, err := updateOne(cmd.ErrOrStderr(), p.Manifest.Name, opts)
		if err != nil {
			failed.add(err)
			r = r.failed(err)
			if r.Consent != nil {
				r.Consent.Retry = retryArgs(cmd, []string{r.Name}, r.Consent.digest)
			}
		}
		doc.Results = append(doc.Results, r)
	}
	if failed.err != nil {
		doc.Error = &errorDoc{Code: errorCode(failed.err), Message: errUpdatesFailed.Error()}
	}
	return emit(cmd.OutOrStdout(), doc, failed.result())
}

func removeJSON(cmd *cobra.Command, name string, yes bool) error {
	r := actionResult{Name: name, From: installedVersion(name), Repo: repoOf(name)}
	err := pluginpkg.RefuseRequired(name, resultRemoved)
	if err == nil && !yes {
		err = withCode(codeConfirmationRequired, errNeedsYes)
	}
	if err == nil {
		err = missingPluginError(name, pluginpkg.Remove(name, config.PluginDir()))
	}
	if err == nil {
		r.Status, r.Message = resultRemoved, resultRemoved
	}
	return emitAction(cmd, actionRemove, r, err)
}

// setEnabledJSON enables or disables name.
func setEnabledJSON(cmd *cobra.Command, name string, enabled bool) error {
	action, status := actionEnable, resultEnabled
	if !enabled {
		action, status = actionDisable, resultDisabled
	}
	version := installedVersion(name)
	r := actionResult{Name: name, From: version, Repo: repoOf(name)}
	var err error
	if !enabled {
		err = pluginpkg.RefuseRequired(name, resultDisabled)
	}
	if err == nil {
		err = missingPluginError(name, pluginpkg.SetEnabled(config.PluginDir(), name, enabled))
	}
	if err == nil {
		r.To, r.Status, r.Message = version, status, status
	}
	return emitAction(cmd, action, r, err)
}
