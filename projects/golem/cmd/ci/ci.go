// Package ci implements the `gol ci` command group: lightweight helpers
// consumed by generated and reusable CI workflows. Its `detect` subcommand
// prints a machine-readable repo-shape summary that the golem-ci reusable
// workflow consumes verbatim, so its output is treated as a stable CI API surface.
package ci

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/generators"
	"github.com/spf13/cobra"
)

// Package-level seams for testability: unit tests swap these so they exercise
// the command rendering without a real repository on disk.
var (
	getwdFn       = os.Getwd
	detectShapeFn = generators.DetectRepoShape
)

// NewCICmd creates the `ci` parent command with its subcommands registered.
func NewCICmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ci",
		Short: "CI helpers consumed by generated and meta workflows",
		Long: `CI helper commands consumed by generated and meta CI workflows.

These commands expose repository facts in machine-readable form so external
workflows can plan jobs without re-implementing Golem' detection logic.`,
		// ci only namespaces subcommands (detect, ...) and has no action of its
		// own. Without a RunE, a stray positional makes Cobra print help and
		// exit 0 — reporting success for a typo. GroupCommandRunE keeps
		// bare `gol ci` printing help while rejecting an unknown subcommand.
		Args: cobra.ArbitraryArgs,
		RunE: cmdutil.GroupCommandRunE,
	}
	cmd.AddCommand(newDetectCmd())
	return cmd
}

// newDetectCmd creates the `ci detect` subcommand.
func newDetectCmd() *cobra.Command {
	var githubOutput bool
	cmd := &cobra.Command{
		Use:   "detect",
		Short: "Print the machine-readable repo shape",
		Long: `Print the machine-readable shape of the current repository.

By default a single JSON object is written to stdout, e.g.:

  {"has-projects":true,"has-containers":false,"has-charts":true,` +
			`"docker-needs-projects":false,"prerelease-registry":"","release-registry":"",` +
			`"helm-charts-dir":"helm-charts"}

With --github-output the same fields are written as deterministic key=value
lines suitable for appending to $GITHUB_OUTPUT. Booleans render as true/false
in both modes and the registry fields are empty when the default registry is
used. The key names and ordering are a stable CI API surface.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root, err := getwdFn()
			if err != nil {
				return fmt.Errorf("failed to get working directory: %w", err)
			}
			shape := detectShapeFn(root)
			return writeShape(cmd.OutOrStdout(), shape, githubOutput)
		},
	}
	cmd.Flags().BoolVar(&githubOutput, "github-output", false,
		"Emit deterministic key=value lines suitable for appending to $GITHUB_OUTPUT instead of JSON")
	return cmd
}

// shapeField is a single ordered key/value entry of a rendered RepoShape.
type shapeField struct {
	key   string
	value string
}

// shapeFields returns the RepoShape's fields in a deterministic order shared by
// every output mode. This is the single source of truth for key names and
// ordering, keeping the JSON and --github-output forms in lockstep.
func shapeFields(s generators.RepoShape) []shapeField {
	return []shapeField{
		{"has-projects", strconv.FormatBool(s.HasProjects)},
		{"has-containers", strconv.FormatBool(s.HasContainers)},
		{"has-charts", strconv.FormatBool(s.HasCharts)},
		{"docker-needs-projects", strconv.FormatBool(s.DockerNeedsProjects)},
		{"prerelease-registry", s.PrereleaseRegistry},
		{"release-registry", s.ReleaseRegistry},
		{"helm-charts-dir", s.HelmChartsDir},
	}
}

// writeShape renders the shape to w in the requested form.
func writeShape(w io.Writer, shape generators.RepoShape, githubOutput bool) error {
	if githubOutput {
		return writeGithubOutput(w, shape)
	}
	return writeJSON(w, shape)
}

// writeJSON writes the shape as a single-line JSON object. The RepoShape struct
// tags define the kebab-case keys and json.Marshal preserves field order.
func writeJSON(w io.Writer, shape generators.RepoShape) error {
	data, err := json.Marshal(shape)
	if err != nil {
		return fmt.Errorf("marshaling repo shape: %w", err)
	}
	if _, err := fmt.Fprintln(w, string(data)); err != nil {
		return fmt.Errorf("writing repo shape: %w", err)
	}
	return nil
}

// writeGithubOutput writes the shape as deterministic key=value lines.
func writeGithubOutput(w io.Writer, shape generators.RepoShape) error {
	for _, f := range shapeFields(shape) {
		if _, err := fmt.Fprintf(w, "%s=%s\n", f.key, f.value); err != nil {
			return fmt.Errorf("writing repo shape: %w", err)
		}
	}
	return nil
}
