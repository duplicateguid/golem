package main

import (
	"fmt"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	flag "github.com/spf13/pflag"
)

var (
	flagTitle           string
	flagBody            string
	flagType            string
	flagRepo            string
	flagDryRun          bool
	flagDiagnosticsOnly bool
	flagNoDedupe        bool
)

func init() {
	flag.StringVar(&flagTitle, "title", "", "Issue title (enables non-interactive mode)")
	flag.StringVar(&flagBody, "body", "", "Issue description")
	flag.StringVar(&flagType, "type", ReportTypeBug, "Report type: bug, feature, question")
	flag.StringVar(&flagRepo, "repo", DefaultRepo, "Target GitHub repository")
	flag.BoolVar(&flagDryRun, "dry-run", false, "Preview issue without filing")
	flag.BoolVar(&flagDiagnosticsOnly, "diagnostics-only", false, "Print diagnostics and exit")
	flag.BoolVar(&flagNoDedupe, "no-dedupe", false, "Skip duplicate issue check")
}

func main() {
	if code, ok := describeMain(os.Args[1:], manifestYAML, versionYAML, os.Stdout, os.Stderr); ok {
		os.Exit(code)
	}
	flag.Parse()

	if err := run(); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	diag := CollectDiagnostics()

	if flagDiagnosticsOnly {
		return runDiagnosticsOnly(diag)
	}

	if flagTitle != "" {
		if err := validateReportType(flagType); err != nil {
			return err
		}
		if err := validateTitle(flagTitle); err != nil {
			return err
		}
		return runNonInteractive(diag)
	}

	return runInteractive(diag)
}

// validateReportType checks that the given report type is one of the allowed values.
func validateReportType(t string) error {
	switch t {
	case ReportTypeBug, ReportTypeFeature, ReportTypeQuestion:
		return nil
	default:
		return fmt.Errorf("invalid --type %q: must be one of: bug, feature, question", t)
	}
}

// validateTitle checks that the title is non-empty and meets minimum length after trimming.
func validateTitle(title string) error {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return fmt.Errorf("--title must not be blank")
	}
	if len(trimmed) < 10 {
		return fmt.Errorf("--title must be at least 10 characters (got %d)", len(trimmed))
	}
	return nil
}

// runDiagnosticsOnly prints collected diagnostics and exits.
func runDiagnosticsOnly(diag Diagnostics) error {
	j, err := DiagnosticsJSON(diag)
	if err != nil {
		return fmt.Errorf("marshaling diagnostics: %w", err)
	}
	fmt.Println(j)
	return nil
}

// runNonInteractive files a report using command-line flags.
func runNonInteractive(diag Diagnostics) error {
	title := BuildIssueTitle(flagType, flagTitle)
	body := BuildIssueBody(flagBody, diag)
	labels := IssueLabels(flagType)

	if flagDryRun {
		return printDryRun(title, body, labels)
	}

	return fileWithDedupe(flagRepo, title, body, labels, false)
}

// bannerForType returns a styled banner string for the given report type.
func bannerForType(reportType string) string {
	var emoji, label string
	switch reportType {
	case ReportTypeFeature:
		emoji = "✨"
		label = "Feature Request"
	case ReportTypeQuestion:
		emoji = "❓"
		label = "Question"
	default:
		emoji = "🐛"
		label = "Bug Report"
	}
	text := lipgloss.NewStyle().
		Bold(true).
		Foreground(lipgloss.Color("#bb9af7")).
		Render(fmt.Sprintf("%s %s", emoji, label))
	return fmt.Sprintf("\n  %s\n", text)
}

// runInteractiveFormFn wraps RunInteractiveForm for testability.
var runInteractiveFormFn = RunInteractiveForm

// runInteractive runs the full huh-based TUI flow.
func runInteractive(diag Diagnostics) error {
	input, confirmed, err := runInteractiveFormFn(diag, flagRepo)
	if err != nil {
		return fmt.Errorf("form error: %w", err)
	}
	if !confirmed {
		_, _ = fmt.Fprintf(os.Stderr, "Cancelled.\n")
		return nil
	}

	title := BuildIssueTitle(input.ReportType, input.Title)
	body := BuildIssueBody(input.Description, diag)
	labels := IssueLabels(input.ReportType)

	return fileWithDedupe(flagRepo, title, body, labels, true)
}

// printDryRun renders the issue preview without filing.
func printDryRun(title, body string, labels []string) error {
	_, _ = fmt.Fprintf(os.Stderr, "--- DRY RUN (issue will NOT be filed) ---\n\n")
	_, _ = fmt.Fprintf(os.Stderr, "Title:  %s\n", title)
	_, _ = fmt.Fprintf(os.Stderr, "Labels: %v\n", labels)
	_, _ = fmt.Fprintf(os.Stderr, "Repo:   %s\n\n", flagRepo)
	fmt.Println(body)
	return nil
}

// fileWithDedupe checks for duplicate issues, then files a new one.
// When interactive is true and a duplicate is found, the user is prompted to proceed.
func fileWithDedupe(repo, title, body string, labels []string, interactive bool) error {
	if flagNoDedupe {
		return fileIssueAndPrint(repo, title, body, labels)
	}

	_, _ = fmt.Fprintf(os.Stderr, "Checking for duplicates...\n")

	exists, url, err := CheckDuplicate(repo, title)
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Warning: duplicate check failed: %v\n", err)
	}
	if exists {
		_, _ = fmt.Fprintf(os.Stderr, "⚠ A similar issue already exists: %s\n", url)

		if interactive {
			proceed, promptErr := askProceedAnyway()
			if promptErr != nil {
				return fmt.Errorf("prompt error: %w", promptErr)
			}
			if !proceed {
				_, _ = fmt.Fprintf(os.Stderr, "Cancelled.\n")
				return nil
			}
		} else {
			_, _ = fmt.Fprintf(os.Stderr, "Use --no-dedupe to file anyway.\n")
			return nil
		}
	}

	return fileIssueAndPrint(repo, title, body, labels)
}

// fileIssueAndPrint files the issue and prints the result URL.
func fileIssueAndPrint(repo, title, body string, labels []string) error {
	_, _ = fmt.Fprintf(os.Stderr, "Filing issue...\n")

	issueURL, err := FileIssue(repo, title, body, labels)
	if err != nil {
		return fmt.Errorf("filing issue: %w", err)
	}

	success := lipgloss.NewStyle().
		Foreground(lipgloss.Color("#9ece6a")).
		Render(fmt.Sprintf("✓ Issue created: %s", issueURL))
	_, _ = fmt.Fprintf(os.Stderr, "%s\n", success)
	return nil
}
