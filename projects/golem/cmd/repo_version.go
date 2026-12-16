// Package cmd — repo_version.go wires the `gol repo-version` command, a thin
// delegator to the external `mintaka repo-version` binary. Golem no
// longer computes repository versions in-core; this command exists purely as a
// convenience so `gol repo-version` keeps working while the logic lives in
// mintaka. Every argument and flag is forwarded verbatim, stderr is streamed
// live and mintaka's exit code is propagated. A non-zero exit is followed by
// one stderr line naming mintaka as its source, because mintaka's error box is
// otherwise indistinguishable from Golem's own.
//
// The passthrough is transparent with ONE deliberate exception: when `--json` is
// requested, stdout is a machine-read contract, so it is buffered and validated
// against the same rules Golem applies when it consumes that payload in-process
// (mintaka.ValidateRepoVersionJSON) before any of it is emitted. A payload Golem
// would refuse to consume is not handed to anyone else either.
//
// The `--json` decision is made on the vector that actually reaches mintaka —
// after passthrough.Forward has removed Golem's own global flags —
// not on the raw args. Whether stdout is a contract depends on what mintaka is
// asked for, so the two must be read from the same list. `--help` is handled
// before either, because it is answered by Golem and mintaka jointly and never
// produces a payload.
//
// That narrowing is intentional and was chosen over documenting a per-consumer
// `jq -e` guard. A guard at the producer fixes every consumer at once,
// including the generated and out-of-repo ones that cannot be enumerated by
// grepping this repository. The failure it prevents is not hypothetical:
// Golem's own drift-check narration once leaked onto this stdout (see
// internal/generators/render_plan.go), and because `jq -r` in a command
// substitution prints nothing and cannot fail the step, the corruption was not
// noticed until a release was cut with an empty tag several jobs later.
//
// Consumers that call `mintaka repo-version` directly — including the `SEMVER`
// variable Golem generates into every project taskfile — bypass this command
// and are therefore NOT covered by it.
package cmd

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/mintaka"
	"github.com/duplicateguid/golem/projects/golem/internal/passthrough"
	"github.com/spf13/cobra"
)

// repoVersionForwardFn forwards `repo-version` args to the pinned mintaka binary,
// streaming the given IO and returning mintaka's exit code. It is a package
// variable so tests can stub the subprocess without a real mintaka on PATH.
var repoVersionForwardFn = func(args []string, s mintaka.Streams) (int, error) {
	return mintaka.NewClient().ForwardRepoVersion(args, s)
}

// repoVersionTool names the wrapped command in help and failure attribution.
const repoVersionTool = "mintaka repo-version"

// repoVersionExitFn aborts the process with mintaka's exit code so the
// passthrough propagates a non-zero status verbatim (fang would otherwise map
// every command error to exit 1). Overridable in tests.
var repoVersionExitFn = os.Exit

// repoVersionCmd delegates to `mintaka repo-version`. Flag parsing is disabled so
// that flags such as --json / --prerelease-name / --tag reach mintaka unchanged
// instead of being swallowed or rejected by cobra; run
// `gol repo-version --help` to see mintaka's own flags.
var repoVersionCmd = &cobra.Command{
	Use:   "repo-version [mintaka-args...]",
	Short: "Compute the repository version by forwarding to `mintaka repo-version`",
	Long: `Compute the repository semantic version from version.yaml.

Golem does not compute versions in-core: this is a thin convenience delegator
that forwards every argument and flag verbatim to the external
` + "`mintaka repo-version`" + ` binary, streams its stderr and propagates
its exit code. When mintaka fails, a final stderr line says so, because its
error output looks exactly like Golem's own.

With ` + "`--json`" + `, stdout is a machine-read contract, so it is validated
before it is emitted: a payload that is not well-formed JSON, or that is missing
version_tag, base_version or is_release, fails here rather than several CI jobs
later. Any other invocation is a byte-for-byte passthrough.

The platform convention is an 8-character commit hash suffix for prereleases.
Repository versions are controlled by mintaka, not normalized here: pinned
mintaka v1.2.0 still uses Git's variable-length abbreviation, which
does not guarantee that width.

Because flags are passed straight through, run ` + "`gol repo-version --help`" + `
to see mintaka's own flags (for example --json, --prerelease-name, --tag).

If mintaka is not installed, run ` + "`gol preflight`" + ` to provision it.`,
	DisableFlagParsing: true,
	SilenceUsage:       true,
	RunE: func(cmd *cobra.Command, args []string) error {
		if passthrough.WantsHelp(args) {
			return showRepoVersionHelp(cmd)
		}
		// Golem's own global flags are stripped here, so what remains is
		// exactly what mintaka receives. The --json decision is made on THAT
		// vector rather than on the raw args: whether stdout is a machine-read
		// contract depends on what mintaka is actually asked for.
		fwd := passthrough.Forward(cmd, args)
		if !wantsJSONPayload(fwd) {
			return forwardRepoVersion(cmd, fwd, cmd.OutOrStdout())
		}
		return forwardValidatedJSON(cmd, fwd)
	},
}

// showRepoVersionHelp renders golem's own help for `repo-version` and then
// mintaka's below it. Forwarding `--help` blindly showed only mintaka's, whose
// USAGE line names `mintaka` rather than the command the user typed and which
// left this command's own Long description unreachable by any invocation.
// mintaka's exit code is ignored: this is the help path, and it must
// work with mintaka absent.
func showRepoVersionHelp(cmd *cobra.Command) error {
	return passthrough.ShowHelp(cmd, repoVersionTool, func() error {
		_, err := repoVersionForwardFn([]string{"--help"}, mintaka.Streams{
			Stdin:  cmd.InOrStdin(),
			Stdout: cmd.OutOrStdout(),
			Stderr: cmd.ErrOrStderr(),
		})
		return err
	})
}

// forwardRepoVersion delegates to mintaka with stdout wired to out, and
// propagates mintaka's exit code.
func forwardRepoVersion(cmd *cobra.Command, args []string, out io.Writer) error {
	code, err := repoVersionForwardFn(args, mintaka.Streams{
		Stdin:  cmd.InOrStdin(),
		Stdout: out,
		Stderr: cmd.ErrOrStderr(),
	})
	if err != nil {
		return err
	}
	if code != 0 {
		passthrough.AttributeFailure(cmd.ErrOrStderr(), repoVersionTool, code)
		repoVersionExitFn(code)
	}
	return nil
}

// forwardValidatedJSON buffers mintaka's stdout, checks it against the contract
// Golem itself consumes, and only then emits it.
//
// Buffering is what makes the guard mean anything: a payload streamed straight
// through has already reached the consumer by the time it could be judged, so
// validating afterwards would report a problem that had already propagated.
// The payload is a single small object, so nothing is lost by holding it.
//
// A non-zero exit is NOT re-judged. mintaka's own diagnosis and status are the
// answer in that case, and overwriting them with "malformed payload" would
// replace a specific cause with a vaguer symptom.
func forwardValidatedJSON(cmd *cobra.Command, args []string) error {
	var buf bytes.Buffer
	code, err := repoVersionForwardFn(args, mintaka.Streams{
		Stdin:  cmd.InOrStdin(),
		Stdout: &buf,
		Stderr: cmd.ErrOrStderr(),
	})
	if err != nil {
		return err
	}

	if code != 0 {
		_, _ = cmd.OutOrStdout().Write(buf.Bytes())
		passthrough.AttributeFailure(cmd.ErrOrStderr(), repoVersionTool, code)
		repoVersionExitFn(code)
		return nil
	}

	if verr := mintaka.ValidateRepoVersionJSON(buf.Bytes()); verr != nil {
		// Echo the raw stdout to stderr. Without it the operator is told the
		// payload was unusable but not what arrived, and the usual causes —
		// narration leaking onto stdout, a proxy returning HTML — are only
		// diagnosable from the bytes themselves. stderr, not stdout, so the
		// bad payload still never reaches a consumer.
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(),
			"--- raw mintaka stdout ---\n%s\n--- end raw stdout ---\n", buf.String())
		return fmt.Errorf("mintaka repo-version --json did not emit a usable version payload: %w", verr)
	}

	_, _ = cmd.OutOrStdout().Write(buf.Bytes())
	return nil
}

// jsonFlag is mintaka's machine-readable output flag. Golem disables cobra
// flag parsing for this command, so the argument vector is inspected directly.
const jsonFlag = "--json"

// wantsJSONPayload reports whether args request the machine-readable payload.
//
// Only --json makes stdout a contract; every other invocation stays an
// unexamined passthrough. The value form (--json=false) is honoured so that
// disabling the flag does not put the command into validating mode, and a bare
// value that happens to read "json" (e.g. --prerelease-name json) must not
// match, which is why this compares whole arguments rather than searching.
func wantsJSONPayload(args []string) bool {
	for _, a := range args {
		if a == jsonFlag {
			return true
		}
		if v, ok := strings.CutPrefix(a, jsonFlag+"="); ok {
			return v != "false" && v != "0"
		}
	}
	return false
}

func init() {
	rootCmd.AddCommand(repoVersionCmd)
}
