package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
	"github.com/spf13/cobra"
)

// completionResolverFn returns completion candidates for a given completion type.
// Set via SetCompletionResolver before calling Register/DiscoverAndRegister.
var completionResolverFn func(completionType string) []string

// SetCompletionResolver registers a function that provides shell completion
// candidates for plugin subcommands based on their CompletionType field.
// Call this before DiscoverAndRegister so subcommands get proper completions.
func SetCompletionResolver(fn func(completionType string) []string) {
	completionResolverFn = fn
}

// ExecutionEnv holds golem runtime context to pass to plugins as environment variables.
type ExecutionEnv struct {
	GolemVersion  string
	ConfigDir     string
	ActiveCluster string
	Verbose       bool
}

// DiscoveredPlugin represents a validated plugin ready for execution.
type DiscoveredPlugin struct {
	Manifest   *PluginManifest
	Dir        string // absolute path to plugin directory
	BinaryPath string // resolved absolute path to executable
	// Unmigrated says why the plugin is still read from the flat directory,
	// "" for one in the store.
	Unmigrated string
	// LockFile is the workspace lock that chose this copy, "" for none.
	LockFile string
	// LockErr is why the locked version cannot run, nil when it can; the
	// manifest is then the active version's, for help only (§8.5).
	LockErr error
	// NotInstalled marks the stand-in of a plugin the workspace lock names and
	// the store does not hold: it has no directory and no binary, and running
	// it fails with LockErr, which says to run `gol plugin sync` (§8.9).
	NotInstalled bool
}

// Discover scans pluginDir for valid plugin subdirectories and returns them sorted by name.
// If pluginDir is empty or doesn't exist, it returns nil, nil.
//
// Directories that fail to load are dropped. Callers that must account for
// every directory — anything that reports to a user what is installed — want
// [DiscoverAll] instead, so a plugin cannot disappear without a diagnostic.
func Discover(pluginDir string) ([]*DiscoveredPlugin, error) {
	plugins, _, err := DiscoverAll(pluginDir)
	return plugins, err
}

// DiscoverAll scans pluginDir exactly as [Discover] does and additionally
// returns the directories that failed, each with the reason it failed, so a
// caller can account for every entry on disk.
//
// pluginDir is the flat plugin directory; what is installed is read from its
// store (§7), which a flat directory is first migrated into. A legacy plugin
// the migration could not take in is reported as unloadable, from where it
// still is.
func DiscoverAll(pluginDir string) ([]*DiscoveredPlugin, []UnloadablePlugin, error) {
	if pluginDir == "" {
		return nil, nil, nil
	}
	s, st, err := readStore(pluginDir)
	if err != nil {
		return nil, nil, fmt.Errorf("reading plugin directory: %w", err)
	}

	var plugins []*DiscoveredPlugin
	var unloadable []UnloadablePlugin
	for _, name := range st.Names() {
		p := st.Plugins[name]
		dir := s.VersionDir(name, p.Active)
		found, discoverErr := discoverVersion(dir, name, p, p.Active)
		if discoverErr != nil {
			log.Debug("skipping plugin directory", "dir", name, "reason", discoverErr)
			unloadable = append(unloadable, newUnloadable(name, dir, discoverErr))
			continue
		}
		plugins = append(plugins, found)
	}
	unloadable = append(unloadable, unmigrated(st)...)
	if s.NeedsMigration(pluginDir) {
		found, broken := discoverLegacy(s, pluginDir, st)
		plugins, unloadable = append(plugins, found...), append(unloadable, broken...)
	}

	sort.Slice(plugins, func(i, j int) bool {
		return plugins[i].Manifest.Name < plugins[j].Manifest.Name
	})
	sort.Slice(unloadable, func(i, j int) bool {
		return unloadable[i].Dir < unloadable[j].Dir
	})

	return plugins, unloadable, nil
}

// discoverLegacy loads, read-only, the plugins an unfinished migration has
// left in the flat directory.
func discoverLegacy(s *store.Store, pluginDir string, st *store.State) ([]*DiscoveredPlugin, []UnloadablePlugin) {
	var plugins []*DiscoveredPlugin
	var unloadable []UnloadablePlugin
	pending := attemptOf(s)
	for _, c := range legacyCopies(pluginDir, st) {
		p, err := discoverDir(c.dir, c.name, nil, "")
		if err != nil {
			unloadable = append(unloadable, newUnloadable(c.name, c.dir, err))
			continue
		}
		p.Unmigrated = pending.reasonFor(c.name)
		plugins = append(plugins, p)
	}
	return plugins, unloadable
}

// newUnloadable records a directory that could not be loaded, resolving its
// path so a caller can point the user at the file that needs fixing.
func newUnloadable(name, dir string, reason error) UnloadablePlugin {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	return UnloadablePlugin{Dir: name, Path: abs, Reason: reason}
}

// DiscoverOne validates a single plugin directory and returns a
// DiscoveredPlugin. It is the single-directory entry point behind
// [DiscoverAll], so `plugin info <name>` explains a directory in exactly the
// words `plugin list` used to flag it.
//
// A version directory of the store is loaded with what the state records of
// it, and must hold the plugin its parent directory names; any other
// directory must hold the plugin it is named after.
func DiscoverOne(dir string) (*DiscoveredPlugin, error) {
	if name, version, p, ok := storeRecord(dir); ok {
		return discoverVersion(dir, name, p, version)
	}
	return discoverDir(dir, filepath.Base(dir), nil, "")
}

// discoverVersion loads version of plugin p, named name, from dir.
func discoverVersion(dir, name string, p *store.Plugin, version string) (*DiscoveredPlugin, error) {
	if dir == "" {
		return nil, fmt.Errorf("manifest not found: %w", os.ErrNotExist)
	}
	return discoverDir(dir, name, p, version)
}

// unmigrated are the legacy plugins the migration left where they were.
func unmigrated(st *store.State) []UnloadablePlugin {
	if st.MigratedFrom == nil {
		return nil
	}
	var out []UnloadablePlugin
	for name, reason := range st.MigratedFrom.Failed {
		if st.Plugin(name) != nil {
			continue
		}
		out = append(out, newUnloadable(name, filepath.Join(st.MigratedFrom.Dir, name), errors.New(reason)))
	}
	return out
}

// discoverDir loads the plugin in dir, which must be named name. A non-nil p
// is its state, applied to the manifest.
func discoverDir(dir, name string, p *store.Plugin, version string) (*DiscoveredPlugin, error) {
	manifestPath := filepath.Join(dir, ManifestFileName)
	if _, err := os.Stat(manifestPath); err != nil {
		return nil, fmt.Errorf("manifest not found: %w", err)
	}

	manifest, err := parseManifestFile(manifestPath)
	if err != nil {
		hint := ""
		if p == nil { // a legacy directory, which the migration reads
			hint = repairHint(manifestPath)
		}
		return nil, invalidManifest(err, hint)
	}
	if p != nil {
		applyState(manifest, p, version)
	}

	if manifest.Name != name {
		return nil, fmt.Errorf("manifest name %q does not match directory name %q", manifest.Name, name)
	}

	binaryPath, err := manifest.ResolveCommand(dir)
	if err != nil {
		return nil, fmt.Errorf("resolving command: %w", err)
	}

	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolving absolute path: %w", err)
	}

	return &DiscoveredPlugin{
		Manifest:   manifest,
		Dir:        absDir,
		BinaryPath: binaryPath,
	}, nil
}

// commandIndex memoizes the direct-children lookups that Register performs.
//
// Both registrationTarget and hasConflict previously linear-scanned
// cobra.Command.Commands() for every plugin, making registration O(P×C) in the
// number of plugins and root commands — and Commands() re-sorts the child
// slice on each call. The index builds each parent's name→command map once and
// is updated in place as plugins are added, so lookups are O(1) and the
// sort happens at most once per parent.
type commandIndex struct {
	children map[*cobra.Command]map[string]*cobra.Command
}

func newCommandIndex() *commandIndex {
	return &commandIndex{children: make(map[*cobra.Command]map[string]*cobra.Command)}
}

// childrenOf returns the cached name→command map for parent's direct children,
// building it on first use.
func (ix *commandIndex) childrenOf(parent *cobra.Command) map[string]*cobra.Command {
	if m, ok := ix.children[parent]; ok {
		return m
	}
	cmds := parent.Commands()
	m := make(map[string]*cobra.Command, len(cmds))
	for _, cmd := range cmds {
		m[cmd.Name()] = cmd
	}
	ix.children[parent] = m
	return m
}

// find returns the direct child of parent named name, or nil.
func (ix *commandIndex) find(parent *cobra.Command, name string) *cobra.Command {
	return ix.childrenOf(parent)[name]
}

// hasConflict reports whether parent already has a direct child named name.
func (ix *commandIndex) hasConflict(parent *cobra.Command, name string) bool {
	return ix.find(parent, name) != nil
}

// add attaches cmd to parent, keeping the index consistent so that a plugin
// registered earlier in the run is still seen as a conflict by a later one.
func (ix *commandIndex) add(parent, cmd *cobra.Command) {
	children := ix.childrenOf(parent)
	parent.AddCommand(cmd)
	children[cmd.Name()] = cmd
}

// Register adds cobra commands for each discovered plugin to the root command
// (or to a named parent command when the manifest specifies one).
// Plugins whose names conflict with existing commands or that are disabled are skipped.
//
// The grounds for refusing registration are [RegistrationProblem], which is
// also what `plugin list` and `plugin info` report, so what a user is told and
// what actually happens cannot disagree.
func Register(root *cobra.Command, plugins []*DiscoveredPlugin, envFn func() ExecutionEnv) {
	index := newCommandIndex()

	for _, p := range plugins {
		if !p.Manifest.IsEnabled() {
			log.Debug("skipping disabled plugin", "plugin", p.Manifest.Name)
			continue
		}

		target, err := index.registrationTarget(root, p.Manifest)
		if err != nil {
			log.Warn("skipping plugin", "plugin", p.Manifest.Name, "reason", err)
			continue
		}

		if conflict := index.conflictAt(target, p.Manifest.Name); conflict != nil {
			log.Warn("skipping plugin", "plugin", p.Manifest.Name, "reason", conflict)
			continue
		}
		if index.hasConflict(target, p.Manifest.Name) {
			log.Debug("skipping already registered plugin", "plugin", p.Manifest.Name)
			continue
		}

		index.add(target, buildPluginCommand(p, envFn))
	}
}

// buildPluginCommand creates a cobra.Command that delegates execution to a plugin binary.
func buildPluginCommand(p *DiscoveredPlugin, envFn func() ExecutionEnv) *cobra.Command {
	desc := p.Manifest.LongDescription
	if desc == "" {
		desc = p.Manifest.ShortDescription
	}
	long := fmt.Sprintf("Version: %s", p.Manifest.Version)
	if desc != "" {
		long = fmt.Sprintf("%s\n\nVersion: %s", desc, p.Manifest.Version)
	}
	if p.Manifest.Author != "" {
		long += fmt.Sprintf("\nAuthor:  %s", p.Manifest.Author)
	}
	long += "\n\nThis command is provided by a golem plugin."

	cmd := &cobra.Command{
		Use:           p.Manifest.Name,
		Short:         fmt.Sprintf("[plugin] %s", p.Manifest.ShortDescription),
		Long:          long,
		Version:       p.Manifest.Version,
		Example:       buildExampleBlock(p.Manifest.Examples),
		SilenceUsage:  true,
		SilenceErrors: true,
		Annotations:   map[string]string{"type": "plugin"},
	}

	if len(p.Manifest.Subcommands) > 0 {
		addPluginSubcommands(cmd, p, envFn)
	} else {
		// No subcommands declared — pass all args through untouched.
		cmd.DisableFlagParsing = true
		cmd.RunE = func(_ *cobra.Command, args []string) error {
			return Execute(p, args, envFn())
		}
	}

	return cmd
}

// buildExampleBlock joins examples into a single string for cobra's Example field.
func buildExampleBlock(examples []string) string {
	if len(examples) == 0 {
		return ""
	}
	var b strings.Builder
	for i, ex := range examples {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("  ")
		b.WriteString(ex)
	}
	return b.String()
}

// addPluginSubcommands registers each declared subcommand as a real Cobra
// child command so that shell completion works natively. If a default
// subcommand is specified, the parent command runs it when invoked with
// no arguments.
func addPluginSubcommands(parent *cobra.Command, p *DiscoveredPlugin, envFn func() ExecutionEnv) {
	for _, sub := range p.Manifest.Subcommands {
		child := buildSubcommand(sub, p, envFn)
		parent.AddCommand(child)
	}

	def := p.Manifest.DefaultSubcommand()
	if def == nil {
		// Without an action of its own the parent is not runnable, and Cobra
		// prints help and exits 0 for a mistyped subcommand.
		parent.Args = cobra.ArbitraryArgs
		parent.RunE = cmdutil.GroupCommandRunE
		return
	}

	// Flag parsing stays disabled so that flags still reach the default
	// subcommand — that passthrough is what `default: true` promises, and
	// withdrawing it would trade a dispatch bug for a broken invocation.
	// The cost is that Cobra no longer intercepts --help and no longer
	// rejects a stray positional on this command, so dispatchDefault has to
	// do both itself.
	defaultName := def.Name
	parent.DisableFlagParsing = true
	parent.RunE = func(cmd *cobra.Command, args []string) error {
		return dispatchDefault(cmd, p, defaultName, args, envFn)
	}
}

// dispatchDefault decides what `gol <plugin> <args...>` does for a plugin
// that declares a default subcommand.
//
// Cobra routes to a registered child only on an exact name match and otherwise
// falls back to this command, so a leading positional arriving here is by
// construction a name no subcommand has. Prepending it to the default
// subcommand — which is what this once did — ran a *different action*
// than the user asked for and reported success, so `gol sideeffect staus`
// executed `apply`. It is rejected instead, the way every core command rejects
// an unknown subcommand.
func dispatchDefault(
	cmd *cobra.Command,
	p *DiscoveredPlugin,
	defaultName string,
	args []string,
	envFn func() ExecutionEnv,
) error {
	if hasHelpFlag(args) {
		return cmd.Help()
	}
	if name, ok := unknownSubcommandName(args); ok {
		return unknownSubcommandError(cmd, name)
	}
	return Execute(p, append([]string{defaultName}, args...), envFn())
}

// unknownSubcommandName reports the leading positional argument, if there is
// one. A leading flag is not a subcommand name and is passed through to the
// default subcommand untouched.
func unknownSubcommandName(args []string) (string, bool) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "", false
	}
	return args[0], true
}

// unknownSubcommandError renders the same message Cobra produces for an
// unknown subcommand on a core command, including "Did you mean this?"
// suggestions, so a plugin's dispatch failure is indistinguishable from the
// rest of the CLI's. It delegates to cmdutil so the core group commands
// and this plugin dispatch path share one message and never
// drift into two patterns for the same failure.
func unknownSubcommandError(cmd *cobra.Command, name string) error {
	return cmdutil.UnknownSubcommandError(cmd, name)
}

// hasHelpFlag reports whether args request help.
//
// Plugin commands run with DisableFlagParsing, so Cobra never sees --help and
// never intercepts it; without this check the flag is forwarded to the plugin
// and the plugin *runs*. For a plugin whose default subcommand deploys or
// prunes, that made `--help` perform the mutation. Help is expected to
// be side-effect-free everywhere.
//
// Scanning stops at `--`, so `gol <plugin> -- --help` still passes the flag
// through to the plugin as a literal argument. Only the exact spellings
// `--help` and `-h` are recognised; a plugin that defines its own `-h` for
// something else is not accommodated, because a help flag that sometimes
// executes is the defect being fixed.
func hasHelpFlag(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if arg == "--help" || arg == "-h" {
			return true
		}
	}
	return false
}

// buildSubcommand creates a single Cobra child command for a plugin subcommand.
func buildSubcommand(sub Subcommand, p *DiscoveredPlugin, envFn func() ExecutionEnv) *cobra.Command {
	subName := sub.Name
	cmd := &cobra.Command{
		Use:   subName,
		Short: sub.Description,
		// The manifest declares a plugin's subcommands but has no flag
		// schema of any kind, so the host cannot know which flags a plugin
		// accepts and cannot validate them. Flag parsing is therefore
		// delegated to the plugin — see the plugin authoring
		// docs, which state the obligation this places on plugin authors.
		DisableFlagParsing: true,
		SilenceUsage:       true,
		SilenceErrors:      true,
		Annotations:        map[string]string{"type": "plugin"},
		RunE: func(cmd *cobra.Command, args []string) error {
			// Delegating flags does not extend to --help: a leaf runs the
			// same way its parent does, and `gol validate repo-health
			// yaml --help` ran the check before this guard.
			if hasHelpFlag(args) {
				return cmd.Help()
			}
			return Execute(p, append([]string{subName}, args...), envFn())
		},
	}

	if sub.CompletionType != "" && completionResolverFn != nil {
		ct := sub.CompletionType
		cmd.ValidArgsFunction = func(_ *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
			return completionResolverFn(ct), cobra.ShellCompDirectiveNoFileComp
		}
	}

	return cmd
}

// DiscoverAndRegister is a convenience function that discovers plugins and registers
// them as subcommands. It logs errors at debug level and never returns an error,
// because plugin issues should not crash golem.
func DiscoverAndRegister(root *cobra.Command, pluginDir string, envFn func() ExecutionEnv) {
	plugins, err := DiscoverCommands(pluginDir)
	if err != nil {
		log.Debug("plugin discovery failed", "error", err)
		return
	}

	Register(root, plugins, envFn)
	log.Debug("plugins registered", "count", len(plugins))
}
