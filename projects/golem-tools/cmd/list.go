package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/status"
	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

// snapshot is everything the read-only commands show.
type snapshot struct {
	manifest manifest.Manifest
	core     *status.CoreReport
	coreErr  error
	statuses []status.ToolStatus
}

// takeSnapshot reads the manifest and core's report. Only a broken manifest is
// fatal: without core's report every tool is still listed, with core's columns
// unknown.
func (a *app) takeSnapshot(ctx context.Context) (snapshot, error) {
	m, err := manifest.Load()
	if err != nil {
		return snapshot{}, err
	}
	s := snapshot{manifest: m}
	report, err := status.LoadCoreReport(ctx, a.run, status.GolemBinary(a.env))
	if err != nil {
		s.coreErr = err
	} else {
		s.core = &report
	}
	s.statuses = status.Collect(m, s.core, a.env)
	return s, nil
}

func newListCmd(a *app) *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:   "list",
		Short: "List every tool with its installed and target version, and status",
		Long: `List every tool in the toolchain manifest.

INSTALLED and STATUS come from golem core
(` + "`gol preflight --json`" + `), which probes the copy that wins PATH;
TARGET is the version this plugin installs ("-" for docker, which is only
checked). --json prints a stable document
(schemaVersion 1).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.takeSnapshot(cmd.Context())
			if err != nil {
				return err
			}
			if asJSON {
				return writeListJSON(a.stdout, s)
			}
			a.writeListText(s)
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "Print a stable JSON document (schemaVersion 1)")
	return c
}

// runListHint is bare `gol tools` without a terminal: the list, then how to
// install. It never prompts and always exits 0 once the list is printed.
func (a *app) runListHint(ctx context.Context) error {
	s, err := a.takeSnapshot(ctx)
	if err != nil {
		return err
	}
	a.writeListText(s)
	a.println(a.stdout, "")
	a.println(a.stdout, "Install with: gol tools install   (or name tools: gol tools install mintaka gh)")
	a.println(a.stdout, "Run `gol tools` in a terminal for the interactive wizard.")
	return nil
}

func (a *app) writeListText(s snapshot) {
	st := a.styles()
	tw := tabwriter.NewWriter(a.stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "TOOL\tINSTALLED\tTARGET\tSTATUS")
	for _, t := range s.statuses {
		installed := t.Installed()
		if installed == "" {
			installed = "-"
		}
		target := t.Target
		if target == "" {
			target = "-"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", t.Package.Binary, installed, target, t.Label())
	}
	_ = tw.Flush()
	if s.coreErr != nil {
		a.println(a.stderr, st.Warn("note: core's tool report is unavailable, so required tools show no verdict: "+s.coreErr.Error()))
	}
}

// listSchemaVersion versions the `list --json` document. Fields may be added
// without a bump; renaming, removing or retyping one bumps it.
const listSchemaVersion = 1

type listDoc struct {
	SchemaVersion int        `json:"schemaVersion"`
	PluginVersion string     `json:"pluginVersion"`
	Core          listCore   `json:"core"`
	Tools         []listTool `json:"tools"`
}

type listCore struct {
	Available  bool   `json:"available"`
	CLIVersion string `json:"cliVersion"`
	Error      string `json:"error"`
}

type listTool struct {
	Binary  string `json:"binary"`
	Package string `json:"package"`
	// Tier is "required" for a tool core's preflight checks, else "optional".
	Tier         string `json:"tier"`
	Target       string `json:"target"`
	Installed    string `json:"installed"`
	Path         string `json:"path"`
	Range        string `json:"range"`
	Verdict      string `json:"verdict"`
	Status       string `json:"status"`
	Private      bool   `json:"private"`
	Gated        bool   `json:"gated"`
	Installable  bool   `json:"installable"`
	NeedsInstall bool   `json:"needsInstall"`
}

func newListDoc(s snapshot) listDoc {
	doc := listDoc{
		SchemaVersion: listSchemaVersion,
		PluginVersion: pluginVersion,
		Tools:         make([]listTool, 0, len(s.statuses)),
	}
	if s.core != nil {
		doc.Core = listCore{Available: true, CLIVersion: s.core.CLIVersion}
	} else if s.coreErr != nil {
		doc.Core.Error = s.coreErr.Error()
	}
	for _, t := range s.statuses {
		doc.Tools = append(doc.Tools, listTool{
			Binary:       t.Package.Binary,
			Package:      t.Package.Name,
			Tier:         t.Package.Tier.String(),
			Target:       t.Target,
			Installed:    t.Installed(),
			Path:         t.Path,
			Range:        t.Range,
			Verdict:      t.Verdict.String(),
			Status:       t.Label(),
			Private:      t.Package.Private(),
			Gated:        t.Package.Gated(),
			Installable:  t.Package.Installable,
			NeedsInstall: t.NeedsInstall(),
		})
	}
	return doc
}

func writeListJSON(w io.Writer, s snapshot) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(newListDoc(s)); err != nil {
		return fmt.Errorf("write list JSON: %w", err)
	}
	return nil
}
