// Package cmd — errrender.go owns how a command failure is finally shown to the
// user.
//
// Golem writes two-part error messages: a diagnosis line, a blank line, then an
// actionable remediation line naming the command that fixes it (see
// internal/taskrunner/preflight.go). fang's DefaultErrorHandler destroyed the
// second part. Its ErrorText style installs `titleFirstWord` as a lipgloss
// Transform, and that function is `strings.Fields` followed by
// `strings.Join(words, " ")` — a whitespace normaliser. Every newline, blank
// line and indent in the message collapsed into single spaces, so the
// remediation was jammed onto the end of the diagnosis at exactly the moment the
// user needed to read it. The same handler also appended a full stop, producing
// a doubled one on messages that already ended in a period.
//
// [renderError] replaces it, keeping fang's visual shell — the ERROR header, the
// margin, the usage hint — while leaving the message's own line structure and
// wording intact.
package cmd

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/fang"

	"github.com/duplicateguid/golem/projects/golem/internal/live"
)

// usageErrorPrefixes are the cobra/pflag parse failures that warrant the
// "Try --help for usage." hint. fang keeps the same list unexported, so it is
// restated here rather than reached for.
var usageErrorPrefixes = []string{
	"flag needs an argument:",
	"unknown flag:",
	"unknown shorthand flag:",
	"unknown command",
	"invalid argument",
}

// renderError is Golem's fang.ErrorHandler. It is the single place a command
// error reaches the terminal: the duplicate prints that previously accompanied
// it — one in cmdlog.WrapRunE, one more on the build path — have been removed,
// so an error is rendered exactly once. An error the live tree already explained
// is not rendered again.
func renderError(w io.Writer, styles fang.Styles, err error) {
	var reported *live.ReportedError
	if errors.As(err, &reported) {
		return
	}
	err = withPluginHint(err)
	_, _ = fmt.Fprintln(w, styles.ErrorHeader.String())
	_, _ = fmt.Fprintln(w, errorBody(styles).Render(err.Error()))
	_, _ = fmt.Fprintln(w)
	if !isUsageError(err) {
		return
	}
	_, _ = fmt.Fprintln(w, lipgloss.JoinHorizontal(
		lipgloss.Left,
		styles.ErrorText.UnsetWidth().UnsetTransform().Render("Try"),
		styles.Program.Flag.Render(" --help "),
		styles.ErrorText.UnsetWidth().UnsetMargins().UnsetTransform().Render("for usage."),
	))
	_, _ = fmt.Fprintln(w)
}

// errorBody is fang's ErrorText style with the Transform removed. Dropping it is
// the whole fix: the Transform is what flattened multi-line messages and
// title-cased the first word, rewriting `cluster "x" is not defined` into
// `Cluster "x" is not defined`. The margin and width survive, so wrapping and
// indentation still match the rest of fang's output.
func errorBody(styles fang.Styles) lipgloss.Style {
	return styles.ErrorText.UnsetTransform()
}

// isUsageError reports whether err is a command-line parse failure rather than a
// command failure, and so whether pointing the user at --help would help.
func isUsageError(err error) bool {
	msg := err.Error()
	for _, prefix := range usageErrorPrefixes {
		if strings.HasPrefix(msg, prefix) {
			return true
		}
	}
	return false
}
