package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/spf13/cobra"
)

// The --json contracts and error codes of the plugin commands (plugin spec
// §0.3, §4). A key is never removed or retyped within one schema number.

const (
	jsonSchema    = 1
	jsonFlag      = "json"
	jsonFlagUsage = "Output in JSON format"

	codeBuiltinRepo          = "builtin-repo"
	codeInvalidRepo          = "invalid-repo"
	codeUnknownRepo          = "unknown-repo"
	codeRefreshFailed        = "refresh-failed"
	codeConfirmationRequired = "confirmation-required"
	codeNotInstalled         = "not-installed"
	codeAssetChanged         = "asset-changed"
	codeChecksumMismatch     = "checksum-mismatch"
	codeDownloadFailed       = "download-failed"
	codeIncompatiblePlatform = "incompatible-platform"
	codeInternal             = "internal"
	codeInvalidName          = "invalid-name"
	codeNoAsset              = "no-asset"
	codeInvalidVersion       = "invalid-version"
	codeStoreUnavailable     = "store-unavailable"

	errFmtCreateConfigDir = "create config directory: %w"
	errFmtDiscovering     = "discovering plugins: %w"
)

// errorDoc is the error of a --json document.
type errorDoc struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// failureDoc is the document of a command that failed before it had anything
// else to report.
type failureDoc struct {
	Schema int       `json:"schema"`
	Error  *errorDoc `json:"error"`
}

func newErrorDoc(err error) *errorDoc {
	return &errorDoc{Code: errorCode(err), Message: cleanLine(err.Error())}
}

// codedError carries the error code of a failure the command itself found.
type codedError struct {
	code string
	err  error
}

func (e *codedError) Error() string { return e.err.Error() }
func (e *codedError) Unwrap() error { return e.err }

// Code is the error code a --json error reports.
func (e *codedError) Code() string { return e.code }

func withCode(code string, err error) error { return &codedError{code: code, err: err} }

// errorKinds maps the failures internal/plugin names to their codes.
var errorKinds = []struct {
	kind error
	code string
}{
	{pluginpkg.ErrAssetChanged, codeAssetChanged},
	{pluginpkg.ErrChecksumMismatch, codeChecksumMismatch},
	{pluginpkg.ErrDownloadFailed, codeDownloadFailed},
	{pluginpkg.ErrIncompatiblePlatform, codeIncompatiblePlatform},
	{pluginpkg.ErrNotInstalled, codeNotInstalled},
	{pluginpkg.ErrNotOffered, codeNoAsset},
	{pluginpkg.ErrInvalidName, codeInvalidName},
	{pluginpkg.ErrInvalidVersion, codeInvalidVersion},
	{pluginpkg.ErrStoreUnavailable, codeStoreUnavailable},
	{index.ErrUnknownPlugin, index.CodeUnknownPlugin},
	{index.ErrAmbiguousPlugin, index.CodeAmbiguousPlugin},
	{index.ErrReservedName, index.CodeReservedName},
}

func errorCode(err error) string {
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	for _, k := range errorKinds {
		if errors.Is(err, k.kind) {
			return k.code
		}
	}
	return codeInternal
}

// missingPluginError marks err with the not-installed code when the reason
// name could not be acted on is that the plugin store does not hold it.
func missingPluginError(name string, err error) error {
	if err == nil {
		return nil
	}
	if _, dirErr := pluginpkg.ChildDir(config.PluginDir(), name); dirErr != nil {
		return err
	}
	if _, locErr := pluginpkg.LocateIn(config.PluginDir(), name); errors.Is(locErr, pluginpkg.ErrNotInstalled) {
		return withCode(codeNotInstalled, err)
	}
	return err
}

// refuseName reports a command's refusal of the plugin name it was given,
// before anything is read or written. action is "" for a command whose
// document is not an action result.
func refuseName(cmd *cobra.Command, jsonOutput bool, action, name string, err error) error {
	switch {
	case jsonOutput && action != "":
		return emitAction(cmd, action, actionResult{Name: cleanLine(name)}, err)
	default:
		return fail(cmd.OutOrStdout(), jsonOutput, exitAs(exitCodeFor(err), err))
	}
}

// installedName checks a name for a command that only reads, disables or
// removes the plugin.
func installedName(name string) error {
	return pluginpkg.ValidateInstalledName(config.PluginDir(), name)
}

// runnableName checks a name for a command that runs or replaces the plugin.
func runnableName(name string) error {
	return pluginpkg.ValidateRunnableName(config.PluginDir(), name)
}

// nameArgs is the Args check of a command that takes a plugin name: the count,
// then the name. Cobra runs it before the root pre-run, so a refused name
// updates and checks nothing.
func nameArgs(count cobra.PositionalArgs, action string, jsonOutput *bool,
	check func(string) error) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := count(cmd, args); err != nil || len(args) == 0 {
			return err
		}
		err := check(args[0])
		if err == nil {
			return nil
		}
		return pluginRunE(func(cmd *cobra.Command, args []string) error {
			return refuseName(cmd, *jsonOutput, action, args[0], err)
		})(cmd, args)
	}
}

// exitCodeFor is the §0.2 exit code of a failure.
func exitCodeFor(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, pluginpkg.ErrInvalidName), errors.Is(err, pluginpkg.ErrInvalidVersion):
		return cmdutil.ExitInvalidName
	case errors.Is(err, pluginpkg.ErrAssetChanged), errors.Is(err, pluginpkg.ErrChecksumMismatch):
		return cmdutil.ExitIntegrity
	case errors.Is(err, pluginpkg.ErrConsentRequired):
		return cmdutil.ExitConsentRequired
	default:
		return cmdutil.ExitFailure
	}
}

// exitAs makes err exit with code. The generic failure needs no wrapping.
func exitAs(code int, err error) error {
	if err == nil || code == cmdutil.ExitFailure {
		return err
	}
	return &cmdutil.ExitError{Code: code, Err: err}
}

// writeJSON writes doc as the one document of a --json command.
func writeJSON(w io.Writer, doc any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false) // version ranges stay readable
	if err := enc.Encode(doc); err != nil {
		return fmt.Errorf("marshaling JSON: %w", err)
	}
	return nil
}

// emit writes doc and returns err, so that a failed command still writes its
// document.
func emit(w io.Writer, doc any, err error) error {
	if werr := writeJSON(w, doc); werr != nil {
		return errors.Join(err, werr)
	}
	return err
}

// fail reports a failure that left nothing else to say.
func fail(w io.Writer, jsonOutput bool, err error) error {
	if !jsonOutput || err == nil {
		return err
	}
	return emit(w, failureDoc{Schema: jsonSchema, Error: newErrorDoc(err)}, err)
}

// cleanText makes remote text safe to show (see [pluginpkg.Printable]).
func cleanText(s string) string { return pluginpkg.Printable(s) }

// cleanLine is cleanText on one line.
func cleanLine(s string) string { return singleLine(cleanText(s)) }

// printableError is an error whose text had control characters.
type printableError struct{ err error }

func (e printableError) Error() string { return cleanText(e.err.Error()) }
func (e printableError) Unwrap() error { return e.err }

func printable(err error) error {
	if err == nil || cleanText(err.Error()) == err.Error() {
		return err
	}
	return printableError{err}
}

// pluginRunE logs a plugin command's run and keeps its error text printable.
func pluginRunE(run func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	logged := cmdlog.WrapRunE("plugin", nil, run)
	return func(cmd *cobra.Command, args []string) error {
		return printable(logged(cmd, args))
	}
}
