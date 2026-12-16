// Package wizard is `gol tools` on a terminal: a huh form with one
// multi-select of the installable tools and a confirm step, then an install with a bubbletea
// progress view. The decisions live in pure functions ([BuildChoices],
// [SelectionToPlan]) and models driven by messages, so tests need no TTY.
package wizard

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"charm.land/huh/v2"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/install"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/status"
	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

// Choice is one selectable tool.
type Choice struct {
	// Key is the binary, the value the form returns.
	Key string
	// Label is "name  installed → target  status".
	Label string
	// Preselected marks a tool that is missing or too old.
	Preselected bool
}

// Choices is the wizard's tool list.
type Choices struct {
	Tools []Choice
	// CheckOnly names the tools golem never installs (docker): shown, never
	// selectable.
	CheckOnly []string
}

// noVersion stands in for an unknown installed version.
const noVersion = "—"

// BuildChoices lists the manifest's installable packages in manifest order,
// labelled from their statuses, and names the check-only ones. A package
// without a status is skipped.
func BuildChoices(statuses []status.ToolStatus, m manifest.Manifest) Choices {
	byBinary := make(map[string]status.ToolStatus, len(statuses))
	width := 0
	for _, s := range statuses {
		byBinary[s.Package.Binary] = s
		width = max(width, utf8.RuneCountInString(s.Package.Binary))
	}
	var out Choices
	for _, p := range m.Packages {
		s, ok := byBinary[p.Binary]
		switch {
		case !ok:
			continue
		case !p.Installable:
			out.CheckOnly = append(out.CheckOnly, p.Binary)
		default:
			out.Tools = append(out.Tools, Choice{Key: p.Binary, Label: label(s, width), Preselected: s.NeedsInstall()})
		}
	}
	return out
}

func label(s status.ToolStatus, width int) string {
	installed := s.Installed()
	if installed == "" {
		installed = noVersion
	}
	name := s.Package.Binary + strings.Repeat(" ", width-utf8.RuneCountInString(s.Package.Binary))
	return fmt.Sprintf("%s  %s → %s  %s", name, installed, s.Target, s.Label())
}

// Answers is what the form collects.
type Answers struct {
	// Selected holds the chosen binaries.
	Selected []string
	// Confirmed is the confirm step's answer.
	Confirmed bool
}

// NewAnswers returns answers preloaded with the preselected choices; the
// confirm step defaults to Install.
func NewAnswers(c Choices) *Answers {
	a := &Answers{Confirmed: true}
	for _, t := range c.Tools {
		if t.Preselected {
			a.Selected = append(a.Selected, t.Key)
		}
	}
	return a
}

// All returns every selected binary.
func (a *Answers) All() []string { return a.Selected }

// SelectionToPlan turns the chosen binaries into an install plan. Selecting
// nothing is an empty plan, not an error: the user may only have looked.
func SelectionToPlan(m manifest.Manifest, selected []string) (install.Plan, error) {
	if len(selected) == 0 {
		return install.Plan{}, nil
	}
	return install.ResolvePlan(m, install.Selection{Names: selected})
}

const toolsTitle = "Tools"

func toolsDescription(c Choices) string {
	parts := []string{"Missing or too-old tools are preselected.", "space toggles, enter continues."}
	if len(c.CheckOnly) > 0 {
		parts = append(parts, "Check-only, install them yourself: "+strings.Join(c.CheckOnly, ", ")+".")
	}
	return strings.Join(parts, " ")
}

// NewForm builds the form: one multi-select of the installable tools (a note
// when there are none), then the confirm step. Values are bound to a.
func NewForm(c Choices, a *Answers) *huh.Form {
	var hgroups []*huh.Group
	if len(c.Tools) == 0 {
		hgroups = append(hgroups, huh.NewGroup(huh.NewNote().Title(toolsTitle).Description(toolsDescription(c))))
	} else {
		opts := make([]huh.Option[string], 0, len(c.Tools))
		for _, t := range c.Tools {
			opts = append(opts, huh.NewOption(t.Label, t.Key))
		}
		ms := huh.NewMultiSelect[string]().
			Title(toolsTitle).
			Description(toolsDescription(c)).
			// Value before Options, so the cursor starts on the first
			// preselected tool.
			Value(&a.Selected).
			Options(opts...).
			Filterable(false)
		hgroups = append(hgroups, huh.NewGroup(ms))
	}
	confirm := huh.NewConfirm().
		TitleFunc(func() string { return confirmTitle(a.All()) }, &a.Selected).
		Affirmative("Install").
		Negative("Cancel").
		Value(&a.Confirmed)
	hgroups = append(hgroups, huh.NewGroup(confirm))
	return huh.NewForm(hgroups...)
}

func confirmTitle(selected []string) string {
	if len(selected) == 0 {
		return "Nothing selected: nothing will be installed."
	}
	return fmt.Sprintf("Install %d tool(s): %s?", len(selected), strings.Join(selected, ", "))
}
