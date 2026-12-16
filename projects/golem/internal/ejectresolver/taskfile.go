package ejectresolver

import (
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// taskfileCandidates are the filenames go-task recognises for the root taskfile,
// in preference order.
var taskfileCandidates = []string{"taskfile.yml", "Taskfile.yml", "taskfile.yaml", "Taskfile.yaml"}

// defaultExists is the production [TaskExists]. It reports whether taskName is
// defined for the repo at dir by reading the root taskfile and every file in its
// `includes:` map, mirroring go-task's flatten behaviour without shelling out to
// `task`. Parsing the same files go-task would merge keeps resolution hermetic,
// deterministic and dependency-free — it works inside the sandboxed, task-less
// test container — while honouring the identical root+includes view a real run
// sees. It fails closed: an unreadable or absent taskfile yields "not defined",
// which the resolver reads as "run the built-in default".
func defaultExists(dir, taskName string) bool {
	return len(collectTaskSources(dir)[taskName]) > 0
}

// defaultSources is the production [TaskSources]. It returns the repo-relative
// files that define taskName for the repo at dir. The walk is the one
// [defaultExists] uses, so the two always agree.
func defaultSources(dir, taskName string) []string {
	return collectTaskSources(dir)[taskName]
}

// collectTaskSources maps every task name go-task resolves for the repo at dir
// to the repo-relative files that define it. That is the root taskfile's own
// tasks plus those pulled in by its direct includes, each namespaced exactly as
// go-task would (un-prefixed under flatten: true, "<key>:" otherwise). The root
// taskfile is listed first, then includes in declaration order. A name with more
// than one source is a root-vs-include collision, which go-task itself rejects.
func collectTaskSources(dir string) map[string][]string {
	sources := make(map[string][]string)
	rootPath := rootTaskfilePath(dir)
	root, ok := parseTaskfileMapping(rootPath)
	if !ok {
		return sources
	}
	addTaskSources(sources, root, "", repoRelative(dir, rootPath))
	forEachInclude(dir, root, func(prefix, file string, included *yaml.Node) {
		addTaskSources(sources, included, prefix, repoRelative(dir, file))
	})
	return sources
}

// repoRelative renders path relative to dir with forward slashes, for display.
// A path that cannot be made relative is returned as-is.
func repoRelative(dir, path string) string {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

// IncludedTaskNames returns the set of task names the repo at dir resolves
// through its root taskfile's `includes:` — that is, tasks defined by an
// included sibling taskfile rather than by the root itself. Names are
// namespaced exactly as go-task resolves them (bare under `flatten: true`,
// "<key>:" otherwise), so a name in the returned set is the name a `task <name>`
// invocation would run from the sibling.
//
// It is the run-time evidence that a task is owned elsewhere: `gol eject
// task` moves a task into the managed sibling and wires it back with a flatten
// include, so the include graph — not a hand-maintained registry — is what makes
// that ownership discoverable. The generators' ownership model consumes it to
// resolve unit-level ownership. Like defaultExists it fails closed: an
// unreadable or absent taskfile yields an empty set.
func IncludedTaskNames(dir string) map[string]bool {
	names := make(map[string]bool)
	root, ok := parseTaskfileMapping(rootTaskfilePath(dir))
	if !ok {
		return names
	}
	forEachInclude(dir, root, func(prefix, _ string, included *yaml.Node) {
		addTaskNames(names, included, prefix)
	})
	return names
}

// rootTaskfilePath returns the path to the existing root taskfile in dir, or the
// default "taskfile.yml" path when none exists yet.
func rootTaskfilePath(dir string) string {
	for _, name := range taskfileCandidates {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return filepath.Join(dir, "taskfile.yml")
}

// parseTaskfileMapping reads and parses the taskfile at path, returning its root
// mapping node. A missing or malformed file yields ok=false (best-effort).
func parseTaskfileMapping(path string) (*yaml.Node, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil {
		return nil, false
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, false
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, false
	}
	return root, true
}

// mappingValue returns the value node for key in a mapping node, or nil.
func mappingValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// addTaskNames adds every key of the mapping's `tasks:` block to names, applying
// prefix (a "<namespace>:" for a non-flattened include, empty otherwise).
func addTaskNames(names map[string]bool, root *yaml.Node, prefix string) {
	tasks := mappingValue(root, "tasks")
	if tasks == nil || tasks.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(tasks.Content); i += 2 {
		names[prefix+tasks.Content[i].Value] = true
	}
}

// addTaskSources records file as a source of every key of the mapping's
// `tasks:` block, applying prefix exactly as addTaskNames does.
func addTaskSources(sources map[string][]string, root *yaml.Node, prefix, file string) {
	names := make(map[string]bool)
	addTaskNames(names, root, prefix)
	for name := range names {
		sources[name] = append(sources[name], file)
	}
}

// forEachInclude parses the root's `includes:` map and invokes fn for each
// successfully-read included taskfile, with the namespace prefix go-task would
// apply (empty when flatten: true) and the resolved path of the included file. Only direct includes are followed, matching
// how eject materializes a single flattened managed sibling.
func forEachInclude(dir string, root *yaml.Node, fn func(prefix, file string, included *yaml.Node)) {
	includes := mappingValue(root, "includes")
	if includes == nil || includes.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(includes.Content); i += 2 {
		key := includes.Content[i].Value
		path, flatten := includeSpec(includes.Content[i+1])
		if path == "" {
			continue
		}
		file := resolveIncludePath(dir, path)
		included, ok := parseTaskfileMapping(file)
		if !ok {
			continue
		}
		prefix := key + ":"
		if flatten {
			prefix = ""
		}
		fn(prefix, file, included)
	}
}

// includeSpec extracts the taskfile path and flatten flag from an `includes`
// entry, which is either a scalar path or a mapping with taskfile:/dir:/flatten:
// keys.
//
// go-task accepts `taskfile:` or `dir:` (it rejects an entry only when both are
// empty), resolving the taskfile from within `dir:` when no explicit file is
// given, so both must be honoured here or the include contributes nothing to the
// ownership set. `taskfile:` wins when both are present: it names the file, while
// `dir:` only sets the working directory for the tasks inside it.
func includeSpec(v *yaml.Node) (path string, flatten bool) {
	switch v.Kind {
	case yaml.ScalarNode:
		return v.Value, false
	case yaml.MappingNode:
		if tf := mappingValue(v, "taskfile"); tf != nil {
			path = tf.Value
		}
		if path == "" {
			if d := mappingValue(v, "dir"); d != nil {
				path = d.Value
			}
		}
		return path, decodeFlatten(mappingValue(v, "flatten"))
	default:
		return "", false
	}
}

// decodeFlatten reads an include's `flatten` flag by handing the node to the
// yaml decoder exactly as go-task does, rather than comparing the raw scalar
// text. go-task declares `Flatten bool` and decodes the include node with the
// standard decoder (go-task/task:taskfile/ast/include.go), so the set of
// literals that mean "true" is whatever yaml decides for a typed bool, not a
// list this package maintains.
//
// That set is wider than it looks. Beyond "true"/"True"/"TRUE", yaml applies
// YAML 1.1 boolean compatibility when — and only when — decoding into a typed
// bool, so "yes", "on" and "y" (in each capitalisation) are true as well. Any
// literal golem reads as *not* flattened is namespaced to
// "golem-tasks:build-api", leaving the bare "build-api" the user actually
// runs absent from the ownership set. Deferring to the decoder keeps the two
// in step across every spelling; enumerating them here would drift.
//
// Quoting does not opt out: yaml matches the YAML 1.1 set against the
// resolved string, so a quoted 'yes' is true as well. A quoted "true", though,
// is a !!str outside that set, and go-task rejects it outright.
//
// It fails closed: a node that is not a bool at all (that quoted "true", an
// integer, an arbitrary word) leaves flatten at its zero value, so the walk
// never claims a bare name a real `task` run would not resolve.
//
// Parity source. Golem does not import go-task, so nothing links this
// function to upstream at compile time. The contract is asserted against:
//   - go-task/task:taskfile/ast/include.go, which declares `Flatten bool`;
//   - gopkg.in/yaml.v3 v3.0.1 (projects/golem/go.mod), whose typed-bool
//     decode path supplies the YAML 1.1 literals;
//   - go-task v3.40.0, the minimum go-task core supports (toolreq's task
//     requirement, internal/preflight/toolreq); the toolchain manifest's
//     go-task/task pin (projects/golem-tools/manifest/aqua.yaml) is guarded to
//     lie in that range.
//
// TestDecodeFlatten_GoTaskParity is the tripwire. It runs the `task` binary
// against every literal in flattenLiteralCases and checks that go-task and this
// function agree. Any go-task bump must pass it
// (GOLEM_REQUIRE_TASK_PARITY=1, with the new pin on PATH or in
// GOLEM_TASK_BIN) before it lands. TestDecodeFlatten_PinnedLiteralSet checks
// the same table without go-task, so a yaml.v3 bump is caught everywhere.
func decodeFlatten(n *yaml.Node) bool {
	if n == nil {
		return false
	}
	var flatten bool
	if n.Decode(&flatten) != nil {
		return false
	}
	return flatten
}

// resolveIncludePath resolves an include path (a file or a directory holding a
// taskfile) to a concrete taskfile path relative to dir.
func resolveIncludePath(dir, incPath string) string {
	full := incPath
	if !filepath.IsAbs(full) {
		full = filepath.Join(dir, incPath)
	}
	if info, err := os.Stat(full); err == nil && info.IsDir() {
		for _, name := range taskfileCandidates {
			p := filepath.Join(full, name)
			if _, e := os.Stat(p); e == nil {
				return p
			}
		}
	}
	return full
}
