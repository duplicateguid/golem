package cmd

import (
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
	"github.com/spf13/cobra"
)

// preflight_operations.go maps a command to the units of work it performs, so
// the required-tool preflight checks the tools that command actually needs
// instead of the whole required set.
//
// Why this exists rather than another skip-list entry: [skipPreflightCommands]
// answers "is this command exempt?", a binary question that has now been
// extended twice for the same underlying reason — `preflight` itself, and
// `ci detect`, a pure-metadata command that runs in CI before any
// toolchain exists. Every future CI-invoked metadata command would need its own
// entry, and each entry disables the gate wholesale rather than asking for the
// right tools. The question that actually matters is "which tools does THIS
// operation need?", which is what this file answers.

// commandOperations maps a command PATH to the operations that command
// performs. Keys are the command path with the root command's name stripped and
// segments joined by a single space, e.g. "build go" or "publish images".
//
// Paths, not leaf names: [skipPreflightCommands] is keyed on cmd.Name(), so its
// "detect" entry exempts any command named `detect` anywhere in the tree, now or
// in future. Operation scoping must not inherit that collision — `build charts`
// and `deploy charts` are different commands.
//
// Resolution walks from the leaf towards the root and takes the first match, so
// a parent entry covers its whole subtree and a child entry refines it. A
// command matching nothing falls back to [toolreq.AllOperations].
var commandOperations = map[string][]toolreq.Operation{
	// Building compiles sources and produces images with task. It also resolves
	// the artifact version, which the semver plugin computes (cmd/version_resolve.go
	// is injected as Deps.ResolveVersion), so OpVersion rides along on every
	// command wired with it.
	"build": {toolreq.OpBuild, toolreq.OpVersion},
	// `build sbom` shells out to syft; it compiles nothing.
	"build sbom": {toolreq.OpSBOM, toolreq.OpVersion},
	// `build plugin-descriptor` only merges YAML files: it compiles nothing and
	// resolves no version, so the release job needs no toolchain to run it.
	"build plugin-descriptor": {},

	// Tests exercise deployed charts through task; `gol test` resolves no
	// version of its own.
	"test": {toolreq.OpTest},

	// Deploying applies workloads to a cluster. The kubectl and helm it runs are
	// not preflight tools: the failing call reports them.
	"deploy": {toolreq.OpDeploy, toolreq.OpVersion},
	// `deploy profiles` only reads the chart-overrides tree on disk: no
	// version resolution.
	"deploy profiles": {},
	// The cluster commands need no required tool. `cluster status` reports a
	// missing kubectl as the `unknown` state, with --json still emitted.
	"cluster": {},

	// Publishing pushes artifacts to their registries.
	"publish": {toolreq.OpPublish, toolreq.OpVersion},

	// `validate` scans SBOMs and the filesystem with grype, and resolves a
	// version for the artifacts it validates.
	"validate": {toolreq.OpScan, toolreq.OpVersion},

	// `repo-version` is a transparent delegator to the semver plugin — it needs
	// that plugin and nothing else. It is the command CI invokes first, and the
	// one a flat mandatory tier wedged behind tools it never runs.
	"repo-version": {toolreq.OpVersion},

	// Metadata- and config-only commands perform no toolchain work. They are
	// still gated (drift, plugins) — they simply demand no tools.
	"ci":       {},
	"config":   {},
	"eject":    {},
	"explain":  {},
	"generate": {},
	"plugin":   {},
	"update":   {},

	// `tools` is the tools plugin, which installs and reports on the required
	// tools: demanding them first would leave CI no way to install them.
	"tools": {},
	// `stats` is the stats plugin, which only reads what `gol` saved.
	"stats": {},
}

// operationsForCommand resolves the operations cmd performs by walking the
// cobra parent chain from the leaf towards the root and taking the first
// [commandOperations] match, so a parent entry covers its subtree while a child
// entry refines it.
//
// An unmapped command yields [toolreq.AllOperations] — every required tool,
// exactly as before scoping — so forgetting to map a new command can only
// over-gate, never silently skip enforcement.
func operationsForCommand(cmd *cobra.Command) []toolreq.Operation {
	ops, _ := mappedOperations(cmd)
	return ops
}

// mappedOperations is [operationsForCommand] plus whether a
// [commandOperations] entry matched.
func mappedOperations(cmd *cobra.Command) ([]toolreq.Operation, bool) {
	for c := cmd; c != nil; c = c.Parent() {
		if ops, ok := commandOperations[commandPath(c)]; ok {
			return ops, true
		}
		if !c.HasParent() {
			break
		}
	}
	return toolreq.AllOperations(), false
}

// commandPath returns cmd's full path with the root command's name stripped and
// the remaining segments joined by a single space, e.g. "build go". A command
// with no parent is its own path ("version"), so a detached command still
// resolves the same way as one mounted under the root.
func commandPath(cmd *cobra.Command) string {
	if cmd == nil {
		return ""
	}
	segments := make([]string, 0, 4)
	for c := cmd; c != nil; c = c.Parent() {
		segments = append(segments, c.Name())
		// Stop before the root's own name ("gol"), which is not part of any
		// key — unless cmd IS that parentless command, whose name is the path.
		if !c.HasParent() || !c.Parent().HasParent() {
			break
		}
	}
	for i, j := 0, len(segments)-1; i < j; i, j = i+1, j-1 {
		segments[i], segments[j] = segments[j], segments[i]
	}
	return strings.Join(segments, " ")
}
