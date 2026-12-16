package remote

import (
	"fmt"
	"io"
	"strings"

	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	iconfig "github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
	"github.com/spf13/cobra"
)

// huhFormInput overrides the input source for huh forms. Nil = real terminal.
var huhFormInput io.Reader

// runForm configures and runs a huh form, applying test overrides when set.
func runForm(form *huh.Form) error {
	if huhFormInput != nil {
		form = form.WithAccessible(true).WithInput(huhFormInput)
	}
	return form.Run()
}

// Colors used in add output.
var (
	colorSuccess = lipgloss.Color("#9ece6a")
	colorMuted   = lipgloss.Color("#565f89")
)

// Styles used in add output.
var (
	styleSuccess = lipgloss.NewStyle().Foreground(colorSuccess)
	styleMuted   = lipgloss.NewStyle().Foreground(colorMuted)
)

// addResult holds all the data collected by the add wizard.
type addResult struct {
	remoteType string // "helm" or "docker"
	name       string
	url        string
	overwrite  bool
}

// Step functions as package-level vars for testability.
var (
	askRemoteTypeFn       = askRemoteType
	askRemoteNameFn       = askRemoteName
	askRemoteURLFn        = askRemoteURL
	askOverwriteConfirmFn = askOverwriteConfirm
)

func askRemoteType(r *addResult) error {
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[string]().
				Title("What type of remote are you adding?").
				Options(
					huh.NewOption("Helm chart repository", "helm"),
					huh.NewOption("Docker container registry", "docker"),
				).
				Value(&r.remoteType),
		),
	).WithTheme(huh.ThemeFunc(huh.ThemeDracula))
	return runForm(form)
}

func askRemoteName(r *addResult) error {
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title("Remote name").
				Value(&r.name).
				Validate(func(s string) error {
					if s == "" {
						return fmt.Errorf("name cannot be empty")
					}
					return nil
				}),
		),
	).WithTheme(huh.ThemeFunc(huh.ThemeDracula))
	return runForm(form)
}

// validateRemoteURL checks that the URL is non-empty and, for docker remotes,
// does not include an http/https scheme prefix.
func validateRemoteURL(remoteType, url string) error {
	if url == "" {
		return fmt.Errorf("URL cannot be empty")
	}
	if remoteType == "docker" && (strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://")) {
		return fmt.Errorf("docker registry host should not include a scheme (e.g. use registry.example.com, not https://registry.example.com)")
	}
	return nil
}

func askRemoteURL(r *addResult) error {
	title := "Remote URL"
	placeholder := ""
	if r.remoteType == "docker" {
		title = "Registry host"
		placeholder = "e.g. registry.example.com"
	}

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title(title).
				Placeholder(placeholder).
				Value(&r.url).
				Validate(func(s string) error {
					return validateRemoteURL(r.remoteType, s)
				}),
		),
	).WithTheme(huh.ThemeFunc(huh.ThemeDracula))
	return runForm(form)
}

func askOverwriteConfirm(r *addResult) error {
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewConfirm().
				Title(fmt.Sprintf("Remote %q already exists. Overwrite?", r.name)).
				Value(&r.overwrite),
		),
	).WithTheme(huh.ThemeFunc(huh.ThemeDracula))
	return runForm(form)
}

// remoteExists checks whether a remote with the given name and type already exists.
func remoteExists(remoteType, name string) bool {
	switch remoteType {
	case "helm":
		for _, n := range helmRemoteNamesFn() {
			if n == name {
				return true
			}
		}
	case "docker":
		for _, n := range dockerRemoteNamesFn() {
			if n == name {
				return true
			}
		}
	}
	return false
}

func newAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add",
		Short: "Add a remote Helm repository or Docker registry",
		Long: `Add a new remote Helm chart repository or Docker container registry using
an interactive wizard. If the remote name already exists, you will be
prompted to confirm overwriting.
For Helm remotes, the command also runs 'helm repo add' to register the
repository with the local Helm client.

Example:
  gol config remote add`,
		Args: cobra.NoArgs,
		RunE: cmdlog.WrapRunE("config", nil, runAddWizard),
	}
}

func runAddWizard(cmd *cobra.Command, _ []string) error {
	r := &addResult{}

	if err := askRemoteTypeFn(r); err != nil {
		return err
	}
	if err := askRemoteNameFn(r); err != nil {
		return err
	}
	if err := askRemoteURLFn(r); err != nil {
		return err
	}

	if remoteExists(r.remoteType, r.name) {
		if err := askOverwriteConfirmFn(r); err != nil {
			return err
		}
		if !r.overwrite {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s\n", styleMuted.Render("Aborted."))
			return nil
		}
	}

	if err := persistRemote(r); err != nil {
		return err
	}

	if r.remoteType == "helm" {
		runHelmRepoAdd(cmd, r.name, r.url)
	}

	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%s %s remote %q added (%s)\n",
		styleSuccess.Render("✓"), r.remoteType, r.name, r.url)
	return nil
}

func persistRemote(r *addResult) error {
	switch r.remoteType {
	case "helm":
		return addHelmRemoteFn(r.name, iconfig.HelmRemoteConfig{URL: r.url})
	case "docker":
		return addDockerRemoteFn(r.name, iconfig.DockerRemoteConfig{URL: r.url})
	default:
		return fmt.Errorf("unknown remote type %q", r.remoteType)
	}
}

// helmFailure is why a best-effort helm command failed: what helm printed, or,
// when helm never ran, the diagnosis of that.
func helmFailure(out []byte, err error) string {
	if diagnosis := toolexec.Explain(toolexec.Helm, err); toolexec.Diagnosed(diagnosis) {
		return diagnosis.Error()
	}
	return string(out)
}

func runHelmRepoAdd(cmd *cobra.Command, name, url string) {
	helmCmd := execCommandFn("helm", "repo", "add", "--force-update", name, url)
	if out, err := helmCmd.CombinedOutput(); err != nil {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "%s helm repo add failed: %s\n",
			styleMuted.Render("note:"), helmFailure(out, err))
	}
}
