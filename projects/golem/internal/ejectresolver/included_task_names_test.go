package ejectresolver

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

// IncludedTaskNames is the sole run-time evidence for unit-level ownership:
// internal/generators resolves "is this task ejected?" by asking whether
// the name appears in this set. Its contract is parity with go-task — a name in
// the set must be the name a real `task <name>` invocation would run. Any place
// this walk disagrees with go-task silently un-owns an ejected task, which lets
// the taskfile generator re-seed it into the root and re-opens the
// root/sibling collision.
//
// These tests pin that parity at the two points where the walk interprets the
// `includes:` schema: the flatten flag and the taskfile/dir selector.

// writeTaskfile writes content to dir/name, creating parent directories.
func writeTaskfile(t *testing.T, dir, name, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", name, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// siblingWithBuildAPI is the managed override shape `gol eject task` writes.
const siblingWithBuildAPI = "version: \"3\"\ntasks:\n  build-api:\n    cmds:\n      - echo ejected\n"

// rootIncludingSibling renders a root taskfile whose single include carries the
// given flatten literal verbatim, so the YAML scalar reaches the parser unaltered.
func rootIncludingSibling(flattenLiteral string) string {
	return "version: \"3\"\n" +
		"includes:\n" +
		"  golem-tasks:\n" +
		"    taskfile: golem-tasks.yaml\n" +
		"    flatten: " + flattenLiteral + "\n" +
		"tasks:\n" +
		"  lint:\n" +
		"    cmds:\n" +
		"      - echo lint\n"
}

// TestIncludedTaskNames_FlattenFollowsYAMLBoolSemantics pins parity with
// go-task's flatten decoding. go-task declares `Flatten bool` and decodes the
// include node with the standard yaml v3 decoder
// (go-task/task:taskfile/ast/include.go), and yaml v3 resolves every one of
// "true", "True" and "TRUE" to boolean true. The include walk must therefore
// treat all three as flatten, and all of "false", "False", "FALSE" as not.
//
// The "yes"/"on" cases are not padding: yaml v3 applies YAML 1.1 boolean
// compatibility when decoding into a *typed bool* (decode.go, reflect.Bool),
// which is precisely what go-task's `Flatten bool` field is. So `flatten: yes`
// really does flatten in a live `task` run even though the node resolves as a
// !!str. They are listed here because they are exactly the cases a
// hand-maintained list of literals would miss.
//
// A capitalised literal that golem reads as *not* flattened namespaces the
// ejected task to "golem-tasks:build-api", so the bare "build-api" the user
// actually runs is absent from the ownership set.
func TestIncludedTaskNames_FlattenFollowsYAMLBoolSemantics(t *testing.T) {
	tests := []struct {
		name           string
		flattenLiteral string
		wantFlattened  bool
	}{
		{name: "lowercase true flattens", flattenLiteral: "true", wantFlattened: true},
		{name: "title-case True flattens", flattenLiteral: "True", wantFlattened: true},
		{name: "upper-case TRUE flattens", flattenLiteral: "TRUE", wantFlattened: true},
		{name: "lowercase false namespaces", flattenLiteral: "false", wantFlattened: false},
		{name: "title-case False namespaces", flattenLiteral: "False", wantFlattened: false},
		{name: "upper-case FALSE namespaces", flattenLiteral: "FALSE", wantFlattened: false},
		{name: "yaml 1.1 yes flattens", flattenLiteral: "yes", wantFlattened: true},
		{name: "yaml 1.1 YES flattens", flattenLiteral: "YES", wantFlattened: true},
		{name: "yaml 1.1 on flattens", flattenLiteral: "on", wantFlattened: true},
		{name: "yaml 1.1 no namespaces", flattenLiteral: "no", wantFlattened: false},
		{name: "yaml 1.1 off namespaces", flattenLiteral: "off", wantFlattened: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTaskfile(t, dir, "taskfile.yml", rootIncludingSibling(tt.flattenLiteral))
			writeTaskfile(t, dir, "golem-tasks.yaml", siblingWithBuildAPI)

			got := IncludedTaskNames(dir)

			wantName, otherName := "build-api", "golem-tasks:build-api"
			if !tt.wantFlattened {
				wantName, otherName = otherName, wantName
			}
			if !got[wantName] {
				t.Errorf("IncludedTaskNames() missing %q for `flatten: %s`; got %v",
					wantName, tt.flattenLiteral, got)
			}
			if got[otherName] {
				t.Errorf("IncludedTaskNames() unexpectedly contains %q for `flatten: %s`; got %v",
					otherName, tt.flattenLiteral, got)
			}
		})
	}
}

// TestIncludedTaskNames_QuotedFlattenIsNotABool guards the inverse of the
// capitalisation bug. `flatten: "true"` is a *string* to yaml v3, so go-task
// fails to decode the include rather than flattening it. The walk must not
// treat a quoted scalar as a boolean; failing closed to the namespaced form is
// the safe reading, because it never claims a bare name go-task would not run.
func TestIncludedTaskNames_QuotedFlattenIsNotABool(t *testing.T) {
	dir := t.TempDir()
	writeTaskfile(t, dir, "taskfile.yml", rootIncludingSibling(`"true"`))
	writeTaskfile(t, dir, "golem-tasks.yaml", siblingWithBuildAPI)

	got := IncludedTaskNames(dir)

	if got["build-api"] {
		t.Errorf(`IncludedTaskNames() claimed bare "build-api" for a quoted `+
			`flatten: "true", which go-task rejects as a non-bool; got %v`, got)
	}
}

// TestIncludedTaskNames_DirOnlyInclude pins the taskfile/dir selector. go-task
// accepts an include that specifies `dir:` without `taskfile:` — it errors only
// when *both* are empty (taskfile/ast/include.go) — and resolves the taskfile
// from within that directory. An include the walk skips contributes nothing to
// the ownership set, so every task it defines reads as un-owned.
func TestIncludedTaskNames_DirOnlyInclude(t *testing.T) {
	tests := []struct {
		name     string
		include  string
		wantName string
	}{
		{
			name:     "dir-only include is namespaced",
			include:  "  sub:\n    dir: ./sub\n",
			wantName: "sub:build-api",
		},
		{
			name:     "dir-only include with flatten contributes bare names",
			include:  "  sub:\n    dir: ./sub\n    flatten: true\n",
			wantName: "build-api",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTaskfile(t, dir, "taskfile.yml", "version: \"3\"\nincludes:\n"+tt.include+"tasks: {}\n")
			writeTaskfile(t, dir, "sub/taskfile.yml", siblingWithBuildAPI)

			got := IncludedTaskNames(dir)

			if !got[tt.wantName] {
				t.Errorf("IncludedTaskNames() missing %q from a dir-only include; got %v", tt.wantName, got)
			}
		})
	}
}

// TestDecodeFlatten_FailsClosedOnNonBool pins decodeFlatten's fail-closed
// contract directly, rather than only through IncludedTaskNames.
//
// The contract its godoc promises is that a node which is not a bool leaves
// flatten at its zero value. That rests on yaml's decoder not writing to the
// destination before it reports a type error; if it ever did assign first, the
// function would return true for a node go-task rejects, the walk would claim a
// bare name no real `task` run resolves, and the collision would be back. Assert it
// instead of assuming it — this is the kind of invariant a refactor of the
// error handling breaks silently.
func TestDecodeFlatten_FailsClosedOnNonBool(t *testing.T) {
	tests := []struct {
		name    string
		yamlSrc string
		want    bool
	}{
		{name: "bare true", yamlSrc: "v: true", want: true},
		{name: "capitalised True", yamlSrc: "v: True", want: true},
		{name: "yaml 1.1 yes", yamlSrc: "v: yes", want: true},
		{name: "bare false", yamlSrc: "v: false", want: false},
		{name: "quoted true is a string", yamlSrc: `v: "true"`, want: false},
		{name: "integer 1 is not a bool", yamlSrc: "v: 1", want: false},
		{name: "arbitrary string", yamlSrc: "v: garbage", want: false},
		{name: "sequence node", yamlSrc: "v: [a, b]", want: false},
		{name: "mapping node", yamlSrc: "v: {a: b}", want: false},
		{name: "null node", yamlSrc: "v: null", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			node := scalarNodeFor(t, tt.yamlSrc)
			if got := decodeFlatten(node); got != tt.want {
				t.Errorf("decodeFlatten(%s) = %v, want %v", tt.yamlSrc, got, tt.want)
			}
		})
	}
}

// TestDecodeFlatten_NilNode covers the absent-key path: an include with no
// `flatten:` key at all must namespace, which is go-task's default.
func TestDecodeFlatten_NilNode(t *testing.T) {
	if decodeFlatten(nil) {
		t.Error("decodeFlatten(nil) = true, want false: a missing flatten key must not flatten")
	}
}

// scalarNodeFor parses a one-key YAML document and returns the value node for
// key "v", so a test can hand decodeFlatten the same node shape the include
// walk would.
func scalarNodeFor(t *testing.T, src string) *yaml.Node {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		t.Fatalf("unmarshal %q: %v", src, err)
	}
	if len(doc.Content) == 0 {
		t.Fatalf("unmarshal %q produced an empty document", src)
	}
	node := mappingValue(doc.Content[0], "v")
	if node == nil {
		t.Fatalf("no value node for key \"v\" in %q", src)
	}
	return node
}
