package plugin

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestIndexedRegistrationPreservesLifecycleStatus(t *testing.T) {
	for _, tc := range []struct {
		name       string
		parent     string
		parentKind string
		wantError  string
	}{
		{name: "root"},
		{name: "built-in parent", parent: "validate"},
		{name: "plugin parent", parent: "validate", parentKind: "plugin", wantError: "itself a plugin"},
		{name: "missing parent", parent: "missing", wantError: "does not exist"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := &cobra.Command{Use: "gol"}
			parent := &cobra.Command{Use: "validate"}
			if tc.parentKind != "" {
				parent.Annotations = map[string]string{"type": tc.parentKind}
			}
			root.AddCommand(parent)
			manifest := &PluginManifest{Name: "probe", Parent: tc.parent}
			plugin := &DiscoveredPlugin{Manifest: manifest, Dir: t.TempDir()}
			beforeStatus, beforeReason := ResolveStatus(root, plugin)
			Register(root, []*DiscoveredPlugin{plugin, plugin}, func() ExecutionEnv { return ExecutionEnv{} })
			Register(root, []*DiscoveredPlugin{plugin}, func() ExecutionEnv { return ExecutionEnv{} })
			afterStatus, afterReason := ResolveStatus(root, plugin)
			if afterStatus != beforeStatus || afterReason != beforeReason {
				t.Fatalf("status changed after registration: (%s, %q) -> (%s, %q)",
					beforeStatus, beforeReason, afterStatus, afterReason)
			}
			if tc.wantError != "" {
				if afterStatus != StatusInert || !strings.Contains(afterReason, tc.wantError) {
					t.Fatalf("status = (%s, %q), want inert with %q", afterStatus, afterReason, tc.wantError)
				}
				return
			}
			if afterStatus != StatusEnabled {
				t.Fatalf("status = %s, want enabled", afterStatus)
			}
			target := root
			if tc.parent != "" {
				target = parent
			}
			count := 0
			for _, command := range target.Commands() {
				if command.Name() == manifest.Name {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("registered %d commands, want one after duplicate and repeated registration", count)
			}
		})
	}
}
