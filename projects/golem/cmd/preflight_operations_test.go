package cmd

import (
	"errors"
	"io"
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
			// Every build resolves its artifact version via mintaka
			// (Deps.ResolveVersion), hence OpVersion.
			name: "build subtree inherits the parent mapping",
			path: "build go",
			want: []toolreq.Operation{toolreq.OpBuild, toolreq.OpVersion},
		},
		{
			name: "child entry refines the parent",
			path: "build sbom",
			want: []toolreq.Operation{toolreq.OpSBOM, toolreq.OpVersion},
		},
		{
			name: "chart build needs nothing beyond the build toolchain",
			path: "build charts",
			want: []toolreq.Operation{toolreq.OpBuild, toolreq.OpVersion},
		},
		{
			name: "repo-version only needs mintaka",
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
		name        string
		path        string
		wantTool    bool
		wantMintaka bool
	}{
		{
			// The CI blocker in its corrected form: building still needs
			// mintaka (it resolves the artifact version) but must NOT demand
			// syft or grype — see the toolreq scoping tests for the tool-level
			// assertion.
			name: "build needs task and mintaka",
			path: "build go", wantTool: true, wantMintaka: true,
		},
		{
			// repo-version delegates to mintaka.
			name: "repo-version needs mintaka",
			path: "repo-version", wantTool: true, wantMintaka: true,
		},
		{
			name: "metadata-only command demands no toolchain at all",
			path: "config remote add",
		},
		{
			name: "deploy needs task and mintaka",
			path: "deploy chart", wantTool: true, wantMintaka: true,
		},
		{
			name: "deploy profiles list demands no toolchain",
			path: "deploy profiles list",
		},
		{
			name: "unmapped command still gets the whole tier",
			path: "init", wantTool: true, wantMintaka: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubPreflightSeams(t)
			var ranTool, ranMintaka bool
			var gotOps []toolreq.Operation
			swapFunc(t, &toolCheckFn, func(_ bool, ops []toolreq.Operation, _ io.Writer) error {
				ranTool = true
				gotOps = ops
				return nil
			})
			swapFunc(t, &mintakaSkewFn, func(bool, io.Writer) error { ranMintaka = true; return nil })
			swapFunc(t, &pluginCheckFn, func(bool, string, int, io.Writer) error { return nil })

			if err := composedPreflightCheck(cmdAtPath(tt.path))(); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if ranTool != tt.wantTool || ranMintaka != tt.wantMintaka {
				t.Errorf("for %q: tool=%v mintaka=%v, want tool=%v mintaka=%v",
					tt.path, ranTool, ranMintaka, tt.wantTool, tt.wantMintaka)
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
	swapFunc(t, &pluginCheckFn, func(bool, string, int, io.Writer) error { ranPlugin = true; return nil })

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
			wantTools:   []string{"task", "mintaka"},
			absentTools: []string{"syft", "grype"},
		},
		{
			name:        "repo-version",
			path:        "repo-version",
			wantTools:   []string{"mintaka"},
			absentTools: []string{"task", "syft", "grype"},
		},
		{
			name:        "cluster needs nothing",
			path:        "cluster add",
			absentTools: []string{"task", "syft", "grype", "mintaka"},
		},
		{
			name:        "config needs nothing",
			path:        "config",
			absentTools: []string{"task", "syft", "grype", "mintaka"},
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
	// An empty scope means "no tools", which toolreq.Requires reads as every
	// requirement; the composed check skips the toolchain entirely then.
	got := len(ops) > 0 && toolreq.Requires(ops, binary)
	if got != want {
		t.Errorf("tool %q required = %v, want %v (operations %v)", binary, got, want, ops)
	}
}

// TestScopedToolChecks_RequiresBinaryGatesMintaka pins that the mintaka check
// consults requiresBinaryFn — the operation-scoped requirement table — rather
// than running unconditionally. The table is faked so the check is in or
// out of scope independently of the real one.
func TestScopedToolChecks_RequiresBinaryGatesMintaka(t *testing.T) {
	tests := []struct {
		name        string
		required    map[string]bool
		wantMintaka bool
	}{
		{name: "required", required: map[string]bool{"mintaka": true}, wantMintaka: true},
		{name: "not required", required: map[string]bool{"task": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			swapFunc(t, &requiresBinaryFn, func(_ []toolreq.Operation, bin string) bool { return tt.required[bin] })
			swapFunc(t, &toolCheckFn, rangeCmdNoopToolCheck)
			ranMintaka := false
			swapFunc(t, &mintakaSkewFn, func(bool, io.Writer) error { ranMintaka = true; return nil })

			if err := scopedToolChecks(false, []toolreq.Operation{toolreq.OpBuild}); err != nil {
				t.Fatalf("scopedToolChecks = %v, want nil", err)
			}
			if ranMintaka != tt.wantMintaka {
				t.Errorf("ran mintaka=%t, want %t", ranMintaka, tt.wantMintaka)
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
	swapFunc(t, &mintakaSkewFn, func(bool, io.Writer) error { ran = append(ran, "mintaka"); return nil })
	for _, ops := range [][]toolreq.Operation{nil, {}} {
		if err := scopedToolChecks(true, ops); err != nil {
			t.Errorf("scopedToolChecks(%v) = %v, want nil", ops, err)
		}
	}
	if len(ran) != 0 {
		t.Errorf("checks %v ran for a command that declares no operations", ran)
	}
}

// TestRunWhenRequired runs the check only for an in-scope binary and returns
// its outcome unchanged.
func TestRunWhenRequired(t *testing.T) {
	sentinel := errors.New("check failed")
	tests := []struct {
		name     string
		ops      []toolreq.Operation
		binary   string
		checkErr error
		wantRan  bool
		wantErr  error
	}{
		{name: "in scope passes", ops: []toolreq.Operation{toolreq.OpBuild}, binary: "task", wantRan: true},
		{name: "in scope failure is returned", ops: []toolreq.Operation{toolreq.OpBuild}, binary: "task",
			checkErr: sentinel, wantRan: true, wantErr: sentinel},
		{name: "out of scope is skipped", ops: []toolreq.Operation{toolreq.OpVersion}, binary: "task",
			checkErr: sentinel},
		{name: "mintaka in scope for version", ops: []toolreq.Operation{toolreq.OpVersion}, binary: "mintaka",
			wantRan: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ran := false
			err := runWhenRequired(tt.ops, tt.binary, func() error { ran = true; return tt.checkErr })
			if ran != tt.wantRan {
				t.Errorf("check ran = %t, want %t", ran, tt.wantRan)
			}
			if !errors.Is(err, tt.wantErr) || (tt.wantErr == nil && err != nil) {
				t.Errorf("runWhenRequired = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
