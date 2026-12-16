package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"
)

// Report type constants.
const (
	ReportTypeBug      = "bug"
	ReportTypeFeature  = "feature"
	ReportTypeQuestion = "question"
)

// ReportInput holds all data collected by the interactive bug report form.
type ReportInput struct {
	ReportType  string
	Title       string
	Description string
}

// huhFormInput overrides the input source for huh forms. Nil = real terminal.
var huhFormInput io.Reader

// runForm configures and runs a huh form, applying test overrides when set.
func runForm(form *huh.Form) error {
	if huhFormInput != nil {
		form = form.WithAccessible(true).WithInput(huhFormInput)
	}
	return form.Run()
}

// bugReportTheme returns a Tokyo Night themed huh.Styles.
func bugReportTheme(isDark bool) *huh.Styles {
	t := huh.ThemeCharm(isDark)

	// Tokyo Night palette
	primaryBlue := lipgloss.Color("#7aa2f7")
	green := lipgloss.Color("#9ece6a")
	purple := lipgloss.Color("#bb9af7")
	bg := lipgloss.Color("#1a1b26")

	t.Focused.Title = t.Focused.Title.Foreground(primaryBlue).Bold(true)
	t.Focused.SelectedOption = t.Focused.SelectedOption.Foreground(green)
	t.Focused.SelectSelector = t.Focused.SelectSelector.Foreground(purple)
	t.Focused.FocusedButton = t.Focused.FocusedButton.Background(primaryBlue).Foreground(bg)

	return t
}

// RunInteractiveForm runs three sequential huh forms to collect a report.
// It returns the collected input, whether the user confirmed submission, and any error.
func RunInteractiveForm(diag Diagnostics, repo string) (*ReportInput, bool, error) {
	input := &ReportInput{}

	if err := askReportType(input); err != nil {
		return nil, false, err
	}

	_, _ = fmt.Fprintf(os.Stderr, "%s", bannerForType(input.ReportType))

	if err := askTitleAndDescription(input); err != nil {
		return nil, false, err
	}

	confirmed, err := askConfirmation(diag, input, repo)
	if err != nil {
		return nil, false, err
	}
	if !confirmed {
		return nil, false, nil
	}

	return input, true, nil
}

// askReportType presents a select form for choosing the report type.
func askReportType(input *ReportInput) error {
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewSelect[string]().
				Title("What would you like to report?").
				Options(
					huh.NewOption("Bug", ReportTypeBug),
					huh.NewOption("Feature Request", ReportTypeFeature),
					huh.NewOption("Question", ReportTypeQuestion),
				).
				Value(&input.ReportType),
		),
	).WithTheme(huh.ThemeFunc(bugReportTheme))

	return runForm(form)
}

// askTitleAndDescription presents inputs for the report title and description.
func askTitleAndDescription(input *ReportInput) error {
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewInput().
				Title("Title").
				Placeholder("Brief summary of the issue").
				Value(&input.Title).
				Validate(func(s string) error {
					trimmed := strings.TrimSpace(s)
					if trimmed == "" {
						return fmt.Errorf("title must not be blank")
					}
					if len(trimmed) < 10 {
						return fmt.Errorf("title must be at least 10 characters")
					}
					return nil
				}),
			huh.NewText().
				Title("Description").
				Placeholder("Describe the issue in detail...").
				CharLimit(5000).
				Value(&input.Description),
		),
	).WithTheme(huh.ThemeFunc(bugReportTheme))

	return runForm(form)
}

// askConfirmation shows a review panel and asks the user to confirm submission.
func askConfirmation(diag Diagnostics, input *ReportInput, repo string) (bool, error) {
	_, _ = fmt.Fprintf(os.Stderr, "%s\n", RenderDiagnosticsPanel(diag))
	_, _ = fmt.Fprintf(os.Stderr, "%s\n", RenderIssuePreview(input.ReportType, input.Title, input.Description, repo))

	var confirmed bool
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewConfirm().
				Title("Submit this report?").
				Value(&confirmed),
		),
	).WithTheme(huh.ThemeFunc(bugReportTheme))

	if err := runForm(form); err != nil {
		return false, err
	}

	return confirmed, nil
}

// askProceedAnyway prompts the user to proceed despite a potential duplicate.
func askProceedAnyway() (bool, error) {
	var proceed bool
	form := huh.NewForm(
		huh.NewGroup(
			huh.NewConfirm().
				Title("File anyway?").
				Value(&proceed),
		),
	).WithTheme(huh.ThemeFunc(bugReportTheme))

	if err := runForm(form); err != nil {
		return false, err
	}

	return proceed, nil
}
