package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"charm.land/huh/v2"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/config"
	"github.com/duplicateguid/golem/projects/golem-cluster/internal/validate"
)

// addOptions is what `add` needs to know, from flags or from the wizard.
type addOptions struct {
	name           string
	kubeContext    string
	registries     []string
	setActive      bool
	setActiveSet   bool
	nonInteractive bool
}

// normalizeOptions trims the flag values and rejects malformed ones before
// anything is prompted for or written.
func normalizeOptions(o addOptions) (addOptions, error) {
	o.name = config.CanonicalName(strings.TrimSpace(o.name))
	o.kubeContext = strings.TrimSpace(o.kubeContext)
	if o.name != "" {
		if err := validate.ClusterName(o.name); err != nil {
			return o, err
		}
	}
	regs, err := validate.Registries(o.registries)
	o.registries = regs
	return o, err
}

// collect completes the options, prompting when a terminal allows it.
func (a *app) collect(ctx context.Context, opts addOptions) (addOptions, error) {
	o, err := normalizeOptions(opts)
	if err != nil {
		return o, err
	}
	if o.nonInteractive || !a.interactive() {
		return o, missingValues(o)
	}
	if err := a.promptMissing(ctx, &o); err != nil {
		return o, err
	}
	if !o.setActiveSet {
		err = a.askSetActive(ctx, &o)
	}
	return o, err
}

// missingValues names exactly the required values that are still unset.
func missingValues(o addOptions) error {
	var whats, flags []string
	if o.name == "" {
		whats, flags = append(whats, "cluster name"), append(flags, "--"+flagName)
	}
	if o.kubeContext == "" {
		whats, flags = append(whats, "kube context"), append(flags, "--"+flagKubeContext)
	}
	if len(whats) == 0 {
		return nil
	}
	verb := "is"
	if len(whats) > 1 {
		verb = "are"
	}
	return fmt.Errorf("%s %s required in non-interactive mode: pass %s",
		strings.Join(whats, " and "), verb, strings.Join(flags, " and "))
}

// promptMissing asks for every value not supplied by a flag.
func (a *app) promptMissing(ctx context.Context, o *addOptions) error {
	if o.name == "" {
		if err := a.askName(ctx, o); err != nil {
			return err
		}
	}
	if o.kubeContext == "" {
		if err := a.askKubeContext(ctx, o); err != nil {
			return err
		}
	}
	if len(o.registries) > 0 {
		return nil
	}
	return a.askRegistries(ctx, o)
}

func (a *app) ask(ctx context.Context, field huh.Field) error {
	return a.runForm(ctx, huh.NewForm(huh.NewGroup(field)).WithTheme(a.styles().FormTheme()))
}

func validateNameInput(s string) error { return validate.ClusterName(strings.TrimSpace(s)) }

func validateKubeContextInput(s string) error {
	if strings.TrimSpace(s) == "" {
		return errors.New("kube context cannot be empty")
	}
	return nil
}

// validateRegistryInput accepts what --registries accepts, or nothing.
func validateRegistryInput(s string) error {
	_, err := validate.Registries(strings.Split(s, ","))
	return err
}

func (a *app) askName(ctx context.Context, o *addOptions) error {
	err := a.ask(ctx, huh.NewInput().
		Title("Enter a name for the cluster").
		Description("This will be the key in config.yaml (e.g., staging, production).").
		Placeholder("my-cluster").
		Value(&o.name).
		Validate(validateNameInput))
	o.name = config.CanonicalName(strings.TrimSpace(o.name))
	return err
}

func (a *app) askKubeContext(ctx context.Context, o *addOptions) error {
	err := a.ask(ctx, huh.NewInput().
		Title("Enter the kubectl context for the cluster").
		Description("The context name as listed by 'kubectl config get-contexts'.").
		Placeholder(o.name).
		Value(&o.kubeContext).
		Validate(validateKubeContextInput))
	o.kubeContext = strings.TrimSpace(o.kubeContext)
	return err
}

func (a *app) askRegistries(ctx context.Context, o *addOptions) error {
	var input string
	err := a.ask(ctx, huh.NewInput().
		Title("Enter container registry URLs (optional)").
		Description("Comma-separated list of registries images are pushed to. Leave empty for none.").
		Placeholder("registry.example.com, registry2.example.com:5000").
		Value(&input).
		Validate(validateRegistryInput))
	if err != nil {
		return err
	}
	o.registries, err = validate.Registries(strings.Split(input, ","))
	return err
}

func (a *app) askSetActive(ctx context.Context, o *addOptions) error {
	return a.ask(ctx, huh.NewConfirm().
		Title("Set as active cluster?").
		Description(fmt.Sprintf("Set %q as the active cluster after adding it?", o.name)).
		Affirmative("Yes").
		Negative("No").
		Value(&o.setActive))
}

func (a *app) printSummary(w io.Writer, o addOptions) {
	registries := "(none)"
	if len(o.registries) > 0 {
		registries = strings.Join(o.registries, ", ")
	}
	say(w, "%s", a.styles().Title("Cluster summary"))
	say(w, "  Cluster Name:  %s", o.name)
	say(w, "  Kube Context:  %s", o.kubeContext)
	say(w, "  Registries:    %s", registries)
}
