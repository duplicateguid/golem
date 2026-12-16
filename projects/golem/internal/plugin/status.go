package plugin

import (
	"fmt"

	"github.com/spf13/cobra"
)

// UnloadablePlugin describes a directory under the plugin dir that looks like a
// plugin but could not be loaded. [Discover] drops these silently; [DiscoverAll]
// returns them so a caller such as `gol plugin list` can account for every
// directory rather than quietly presenting a shorter list than the disk holds.
type UnloadablePlugin struct {
	// Dir is the directory name under the plugin dir, which is also the name
	// the user typed to install it and will type to ask about it. It is
	// deliberately not the manifest's name: a manifest whose name disagrees
	// with its directory is itself one of the reasons a plugin lands here.
	Dir string
	// Path is the absolute path to the directory.
	Path string
	// Reason is why the directory could not be loaded. It is the diagnostic a
	// caller must surface: reporting a count without a reason replaces silence
	// with a different silence.
	Reason error
}

// Status is what a plugin will actually do, as opposed to what its manifest
// says about itself. The distinction is the point of the type: a manifest's
// `enabled` key is a statement of intent, and "this plugin is active" is a
// separate fact that also depends on the manifest parsing, the command
// resolving, and the name being free at its registration target.
type Status string

const (
	// StatusEnabled means the plugin loaded and will register.
	StatusEnabled Status = "enabled"
	// StatusDisabled means the plugin loaded but its manifest opts out.
	StatusDisabled Status = "disabled"
	// StatusInvalid means the directory could not be loaded at all.
	StatusInvalid Status = "invalid"
	// StatusInert means the plugin loaded and is enabled, yet can never be
	// registered — its name is already taken at its target, or its declared
	// parent does not exist or is itself a plugin.
	StatusInert Status = "inert"
)

// ResolveStatus reports the effective status of an already-discovered plugin
// together with an explanation when that status is not a plain enabled.
//
// A disabled plugin is reported as disabled even when its name would also
// collide: the opt-out is the fact the user acted on, and re-enabling it would
// not make the plugin work either.
func ResolveStatus(root *cobra.Command, p *DiscoveredPlugin) (Status, string) {
	if !p.Manifest.IsEnabled() {
		return StatusDisabled, ""
	}
	if problem := RegistrationProblem(root, p.Manifest); problem != nil {
		return StatusInert, problem.Error()
	}
	return StatusEnabled, ""
}

// RegistrationProblem reports why m cannot be registered under root, or nil
// when it can. [Register] refuses registration on exactly these grounds, so the
// refusal and the report a user is shown derive from one fact rather than two
// that can drift apart. Register additionally avoids inserting an already
// registered plugin command twice.
//
// The check is idempotent across the plugin's own registration: a command
// contributed by a plugin does not count as a conflict, so asking before
// [Register] runs and asking afterwards give the same answer. That is safe
// because plugin names are unique per plugin directory — a manifest whose name
// disagrees with its directory never loads — so a plugin-annotated command
// bearing this name can only be this plugin's own.
func RegistrationProblem(root *cobra.Command, m *PluginManifest) error {
	index := newCommandIndex()
	target, err := index.registrationTarget(root, m)
	if err != nil {
		return err
	}
	return index.conflictAt(target, m.Name)
}

// registrationTarget resolves the command a plugin registers under, or explains
// why there is none.
func (ix *commandIndex) registrationTarget(root *cobra.Command, m *PluginManifest) (*cobra.Command, error) {
	if m.Parent == "" {
		return root, nil
	}

	parent := ix.find(root, m.Parent)
	if parent == nil {
		return nil, fmt.Errorf("declared parent command %q does not exist", m.Parent)
	}
	if isPluginCommand(parent) {
		return nil, fmt.Errorf("declared parent command %q is itself a plugin", m.Parent)
	}
	return parent, nil
}

// conflictAt reports the command already occupying name under target, ignoring
// one contributed by a plugin. See [RegistrationProblem] for why.
func (ix *commandIndex) conflictAt(target *cobra.Command, name string) error {
	existing := ix.find(target, name)
	if existing == nil || isPluginCommand(existing) {
		return nil
	}
	if target.Parent() == nil {
		return fmt.Errorf("name %q is already taken by a built-in command", name)
	}
	return fmt.Errorf("name %q is already taken by the built-in %q command", name, target.Name()+" "+name)
}

// isPluginCommand reports whether cmd was contributed by a plugin.
func isPluginCommand(cmd *cobra.Command) bool {
	return cmd.Annotations != nil && cmd.Annotations["type"] == "plugin"
}
