package generators

import (
	"strings"
	"testing"
)

// TestMergeAddsMissingRootVarsToExistingTaskfile is the regression for a root
// var the template declares that an existing taskfile lacks. The merge added it
// to the document but reported the file unchanged unless a task was added too,
// so NAMESPACE_ARG never reached a taskfile an earlier release wrote,
// not even under --force-managed-sections, and drift never reported it.
func TestMergeAddsMissingRootVarsToExistingTaskfile(t *testing.T) {
	const (
		namespaceVar = "  NAMESPACE_ARG: '{{.NAMESPACE_ARG | default \"\"}}'\n"
		verboseVar   = "  VERBOSE_ARG: '{{.VERBOSE_ARG | default \"\"}}'\n"
	)
	tests := []struct {
		name string
		// missing is the var line removed from a fresh taskfile; empty removes
		// nothing.
		missing string
	}{
		{name: "complete file is unchanged"},
		{name: "missing chart var is added", missing: namespaceVar},
		{name: "missing standard var is added", missing: verboseVar},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root, ctx := generatedWorkspace(t)
			g := NewTaskfileGenerator(ctx)
			g.detectAndCacheExternalSources()
			fresh := readRepoFile(t, root, taskfileFile)
			src := fresh
			if tc.missing != "" {
				src = strings.Replace(fresh, tc.missing, "", 1)
				if src == fresh {
					t.Fatalf("a fresh taskfile does not declare %q", tc.missing)
				}
			}

			content, added, changed, err := g.renderTaskfileFromSource(nil, []byte(src), true)
			if err != nil {
				t.Fatalf("renderTaskfileFromSource: %v", err)
			}
			if len(added) != 0 {
				t.Fatalf("added tasks %v; the case must add vars only", added)
			}
			if wantChanged := tc.missing != ""; changed != wantChanged {
				t.Fatalf("changed = %v, want %v", changed, wantChanged)
			}
			if tc.missing == "" && string(content) != src {
				t.Fatalf("an unchanged file was rewritten:\n%s", content)
			}
			if !strings.Contains(string(content), tc.missing) {
				t.Fatalf("the merge result does not declare %q:\n%s", tc.missing, content)
			}
		})
	}
}
