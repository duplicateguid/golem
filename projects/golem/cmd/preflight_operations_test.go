package cmd

import (
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
	"github.com/spf13/cobra"
)

// cmdAtPath builds a cobra tree rooted at "gol" and returns the leaf command
// reached by path (space-separated, e.g. "build go"), so tests exercise the same
// parent chain the real CLI presents to the preflight.
func cmdAtPath(path string) *cobra.Command {
	cur := &cobra.Command{Use: "gol"}
	for _, segment := range strings.Fields(path) {
		child := &cobra.Command{Use: segment}
		cur.AddCommand(child)
		cur = child
	}
	return cur
}

func TestCommandPath(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "top level", path: "build", want: "build"},
		{name: "nested", path: "build go", want: "build go"},
		{name: "deeply nested", path: "update workspace", want: "update workspace"},
		{name: "root only", path: "", want: "gol"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := commandPath(cmdAtPath(tt.path)); got != tt.want {
				t.Errorf("commandPath(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

// A detached command (no parent) must resolve to its own name, because the
// preflight tests — and any caller constructing a bare command — rely on it.
func TestCommandPath_DetachedCommand(t *testing.T) {
	if got := commandPath(&cobra.Command{Use: "version"}); got != "version" {
		t.Errorf("commandPath(detached) = %q, want %q", got, "version")
	}
}

func TestOperationsForCommand(t *testing.T) {
	tests := []struct {
		name string
		path string
		want []toolreq.Operation
	}{
		{
			// Every build resolves its artifact version via the semver plugin
			// (Deps.ResolveVersion), hence OpVersion.
			name: "build subtree inherits the parent mapping",
			path: "build go",
			want: []toolreq.Operation{toolreq.OpBuild, toolreq.OpVersion},
		},
		{
			name: "tests resolve no version",
			path: "test chart",
			want: []toolreq.Operation{toolreq.OpTest},
		},
		{
			name: "child entry refines the parent",
			path: "build sbom",
			want: []toolreq.Operation{toolreq.OpSBOM, toolreq.OpVersion},
		},
		{
			name: "merging plugin descriptors needs no tool",
			path: "build plugin-descriptor",
			want: []toolreq.Operation{},
		},
		{
			name: "chart build needs nothing beyond the build toolchain",
			path: "build charts",
			want: []toolreq.Operation{toolreq.OpBuild, toolreq.OpVersion},
		},
		{
			name: "repo-version only versions",
			path: "repo-version",
			want: []toolreq.Operation{toolreq.OpVersion},
		},
		{
			name: "metadata-only commands declare no operations",
			path: "config remote add",
			want: []toolreq.Operation{},
		},
		{
			name: "deploy subtree inherits the parent mapping",
			path: "deploy chart",
			want: []toolreq.Operation{toolreq.OpDeploy, toolreq.OpVersion},
		},
		{
			name: "listing deploy profiles only reads the override tree",
			path: "deploy profiles list",
			want: []toolreq.Operation{},
		},
		{
			name: "cluster subtree needs no required tool",
			path: "cluster switch",
			want: []toolreq.Operation{},
		},
		{
			name: "installing the required tools demands none of them",
			path: "tools install",
			want: []toolreq.Operation{},
		},
		{
			name: "the stats plugin only reads what was saved",
			path: "stats show",
			want: []toolreq.Operation{},
		},
		{
			name: "unmapped command falls back to the whole tier",
			path: "something-new",
			want: toolreq.AllOperations(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := operationsForCommand(cmdAtPath(tt.path))
			if !sameOperations(got, tt.want) {
				t.Errorf("operationsForCommand(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

// The leaf-name collision the path keying exists to prevent: `build charts` and
// `deploy charts` share a leaf name but must resolve different operations.
func TestOperationsForCommand_SameLeafNameDifferentPaths(t *testing.T) {
	build := operationsForCommand(cmdAtPath("build charts"))
	deploy := operationsForCommand(cmdAtPath("deploy charts"))
	if sameOperations(build, deploy) {
		t.Fatalf("build charts and deploy charts must not resolve the same operations, both = %v", build)
	}
}

func sameOperations(got, want []toolreq.Operation) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// The composed preflight must run a tool-specific check only when that tool is
// in the running command's operation scope, and must skip the toolchain
// entirely for a command that declares no operations.
func TestComposedPreflightCheck_ScopesToolSpecificChecks(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		wantTool   bool
		wantSemver bool
	}{
		{
			// The CI blocker in its corrected form: building still needs the
			// semver plugin (it resolves the artifact version) but must NOT
			// demand syft or grype — see the toolreq scoping tests for the
			// tool-level assertion.
			name: "build needs task and the semver plugin",
			path: "build go", wantTool: true, wantSemver: true,
		},
		{
			name: "repo-version needs the semver plugin",
			path: "repo-version", wantTool: true, wantSemver: true,
		},
		{
			name: "metadata-only command demands no toolchain at all",
			path: "config remote add",
		},
		{
			name: "deploy needs task and the semver plugin",
			path: "deploy chart", wantTool: true, wantSemver: true,
		},
		{
			name: "deploy profiles list demands no toolchain",
			path: "deploy profiles list",
		},
		{
			name: "tools install demands no toolchain",
			path: "tools install",
		},
		{
			name: "unmapped command still gets the whole tier",
			path: "init", wantTool: true, wantSemver: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubPreflightSeams(t)
			var ranTool, ranSemver bool
			var gotOps []toolreq.Operation
			swapFunc(t, &toolCheckFn, func(_ bool, ops []toolreq.Operation, _ io.Writer) error {
				ranTool = true
				gotOps = ops
				return nil
			})
			swapFunc(t, &semverCheckFn, func(bool, bool, string, io.Writer) error { ranSemver = true; return nil })
			swapFunc(t, &pluginCheckFn, func(bool, string, string, io.Writer) error { return nil })

			if err := composedPreflightCheck(cmdAtPath(tt.path))(); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if ranTool != tt.wantTool || ranSemver != tt.wantSemver {
				t.Errorf("for %q: tool=%v semver=%v, want tool=%v semver=%v",
					tt.path, ranTool, ranSemver, tt.wantTool, tt.wantSemver)
			}
			// The tool check must be scoped to exactly what the command does.
			if wantOps := operationsForCommand(cmdAtPath(tt.path)); ranTool && !sameOperations(gotOps, wantOps) {
				t.Errorf("tool check scoped to %v, want %v", gotOps, wantOps)
			}
		})
	}
}

// The plugin check is not toolchain work, so it must still run for a command
// that declares no operations.
func TestComposedPreflightCheck_PluginCheckRunsWithoutOperations(t *testing.T) {
	stubPreflightSeams(t)
	ranPlugin := false
	swapFunc(t, &pluginCheckFn, func(bool, string, string, io.Writer) error { ranPlugin = true; return nil })

	if err := composedPreflightCheck(cmdAtPath("config"))(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ranPlugin {
		t.Error("plugin check must still run for a command that needs no tools")
	}
}

// The end-to-end assertion for the CI unblock: resolving a command all the
// way to the tools it demands. `build_golem` runs `repo-version` then
// `build go` on a runner without the scanning tools; both must be satisfiable.
func TestOperationsForCommand_ResolvesToTheExpectedTools(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		wantTools   []string
		absentTools []string
	}{
		{
			name:        "build go",
			path:        "build go",
			wantTools:   []string{"task"},
			absentTools: []string{"syft", "grype"},
		},
		{
			name:        "repo-version needs only the semver plugin",
			path:        "repo-version",
			absentTools: []string{"task", "syft", "grype"},
		},
		{
			name:        "cluster needs nothing",
			path:        "cluster add",
			absentTools: []string{"task", "syft", "grype"},
		},
		{
			name:        "config needs nothing",
			path:        "config",
			absentTools: []string{"task", "syft", "grype"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ops := operationsForCommand(cmdAtPath(tt.path))
			for _, want := range tt.wantTools {
				assertToolRequired(t, ops, want, true)
			}
			for _, notWant := range tt.absentTools {
				assertToolRequired(t, ops, notWant, false)
			}
		})
	}
}

func assertToolRequired(t *testing.T, ops []toolreq.Operation, binary string, want bool) {
	t.Helper()
	// An empty scope means "no tools", which toolreq.For reads as every
	// requirement; the composed check skips the toolchain entirely then.
	got := len(ops) > 0 && slices.ContainsFunc(toolreq.For(ops), func(r toolreq.Requirement) bool {
		return r.Binary == binary
	})
	if got != want {
		t.Errorf("tool %q required = %v, want %v (operations %v)", binary, got, want, ops)
	}
}

// TestScopedToolChecks_SemverRunsOnlyForVersioning pins that the semver check
// runs only when versioning is in the command's scope, and that it is told
// whether the command was mapped (the plugin is then required).
func TestScopedToolChecks_SemverRunsOnlyForVersioning(t *testing.T) {
	tests := []struct {
		name         string
		ops          []toolreq.Operation
		mapped       bool
		wantRan      bool
		wantRequired bool
	}{
		{name: "mapped versioning requires the plugin", ops: []toolreq.Operation{toolreq.OpVersion},
			mapped: true, wantRan: true, wantRequired: true},
		{name: "unmapped command only warns", ops: toolreq.AllOperations(), wantRan: true},
		{name: "no versioning, no check", ops: []toolreq.Operation{toolreq.OpBuild}, mapped: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			swapFunc(t, &toolCheckFn, rangeCmdNoopToolCheck)
			ran, required := false, false
			swapFunc(t, &semverCheckFn, func(_, req bool, _ string, _ io.Writer) error {
				ran, required = true, req
				return nil
			})

			if err := scopedToolChecks(false, tt.mapped, tt.ops); err != nil {
				t.Fatalf("scopedToolChecks = %v, want nil", err)
			}
			if ran != tt.wantRan || required != tt.wantRequired {
				t.Errorf("ran=%t required=%t, want %t/%t", ran, required, tt.wantRan, tt.wantRequired)
			}
		})
	}
}

// TestScopedToolChecks_EmptyOperationsChecksNothing pins that a command
// declaring no operations demands no tools at all — not every tool, which is
// what an empty scope means to toolreq.For.
func TestScopedToolChecks_EmptyOperationsChecksNothing(t *testing.T) {
	var ran []string
	swapFunc(t, &toolCheckFn, func(bool, []toolreq.Operation, io.Writer) error { ran = append(ran, "tool"); return nil })
	swapFunc(t, &semverCheckFn, func(bool, bool, string, io.Writer) error { ran = append(ran, "semver"); return nil })
	for _, ops := range [][]toolreq.Operation{nil, {}} {
		if err := scopedToolChecks(true, true, ops); err != nil {
			t.Errorf("scopedToolChecks(%v) = %v, want nil", ops, err)
		}
	}
	if len(ran) != 0 {
		t.Errorf("checks %v ran for a command that declares no operations", ran)
	}
}
