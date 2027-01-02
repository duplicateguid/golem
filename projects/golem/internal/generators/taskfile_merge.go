package generators

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// addedTaskComment is the head comment golem attaches to every task it adds to
// a user's taskfile. It names no subcommand deliberately: the comment persists
// in a file golem merges into rather than rewrites, so it outlives the release
// that wrote it. Tests derive from this const rather than restating it.
const addedTaskComment = "ADDED by golem — review and customize as needed"

// addMissingTasks appends any required tasks not already present in the tasks
// mapping. A task the user owns — an ejected task now living in a wired-in
// managed sibling, per the shared ownership model — is never re-added, so eject
// survives generate and update; owned is the set produced by OwnedUnits.
// Returns the names of added and skipped tasks.
func (g *TaskfileGenerator) addMissingTasks(tasksNode *yaml.Node, owned map[string]bool) (added, skipped []string) {
	existing := collectMappingKeys(tasksNode)
	for _, rt := range g.requiredTasks() {
		if _, ok := existing[rt.name]; ok {
			PrintSkip(fmt.Sprintf("Task '%s' already exists, skipping", rt.name))
			skipped = append(skipped, rt.name)
			continue
		}
		if owned[rt.name] {
			PrintSkip(fmt.Sprintf("Task '%s' is ejected (owned by an included taskfile), skipping", rt.name))
			skipped = append(skipped, rt.name)
			continue
		}
		taskNode, err := buildTaskNode(rt.yaml)
		if err != nil {
			PrintWarn(fmt.Sprintf("Failed to build node for task '%s': %v", rt.name, err))
			continue
		}

		keyNode := &yaml.Node{Kind: yaml.ScalarNode, Value: rt.name}
		comment := ""
		if rt.section != "" && !sectionAlreadyPresent(tasksNode, rt.section) {
			comment = rt.section
		}
		comment = appendComment(comment, addedTaskComment)
		keyNode.HeadComment = comment

		tasksNode.Content = append(tasksNode.Content, keyNode, taskNode)
		added = append(added, rt.name)
	}
	return added, skipped
}

// injectMergeSummary adds a summary comment on the first newly-added key node
// so users can see at a glance what changed. Skipped when a summary already
// exists (idempotency on repeated runs).
func injectMergeSummary(tasksNode *yaml.Node, added, skipped []string) {
	if hasMergeSummary(tasksNode) {
		return
	}
	first := findFirstAddedKeyNode(tasksNode, added)
	if first == nil {
		return
	}
	summary := buildMergeSummary(added, skipped)
	first.HeadComment = summary + "\n" + first.HeadComment
}

// ---------- vars merging ----------

// standardVarsYAML is the set of variables every taskfile should declare.
const standardVarsYAML = `
# Required by golem for versioning.
SEMVER:
  sh: gol repo-version

# Required by golem for build control (drop-in CLI args).
SKIP_VALIDATION_ARG: '{{.SKIP_VALIDATION_ARG | default ""}}'
VERBOSE_ARG: '{{.VERBOSE_ARG | default ""}}'
`

// chartVarsYAML declares top-level variables needed by chart install/test
// tasks. Values follow the drop-in pattern: each variable holds a
// fully-formed CLI flag string (e.g. "--cluster dev") or an empty string.
const chartVarsYAML = `
# Required by golem for chart deployment (drop-in CLI args).
CLUSTER_ARG: '{{.CLUSTER_ARG | default ""}}'
KUBE_CONTEXT_ARG: '{{.KUBE_CONTEXT_ARG | default ""}}'
HELM_TIMEOUT_ARG: '{{.HELM_TIMEOUT_ARG | default "--timeout 5m"}}'
PROFILE_ARG: '{{.PROFILE_ARG | default ""}}'
NAMESPACE_ARG: '{{.NAMESPACE_ARG | default ""}}'
`

// mergeVars ensures the root mapping has a "vars:" key and that all
// standard variables are present. Missing vars are appended. It returns how
// many it added.
func (g *TaskfileGenerator) mergeVars(root *yaml.Node) int {
	varsNode := findMappingValue(root, "vars")
	if varsNode == nil {
		// Create vars mapping and insert right after version (index 0-1)
		varsKeyNode := &yaml.Node{Kind: yaml.ScalarNode, Value: "vars"}
		varsValNode := &yaml.Node{Kind: yaml.MappingNode, Tag: yamlMapTag}

		// Insert after the second element (version value) if possible
		if len(root.Content) >= 2 {
			newContent := make([]*yaml.Node, 0, len(root.Content)+2)
			newContent = append(newContent, root.Content[0], root.Content[1])
			newContent = append(newContent, varsKeyNode, varsValNode)
			newContent = append(newContent, root.Content[2:]...)
			root.Content = newContent
		} else {
			root.Content = append(root.Content, varsKeyNode, varsValNode)
		}
		varsNode = varsValNode
	}
	return appendMissingVars(varsNode, standardVarsYAML, "standard")
}

// mergeChartVars adds chart-deployment variables to the top-level vars
// mapping when the repo has deployable charts. Uses the same idempotent merge logic
// as mergeVars, and likewise returns how many it added.
func (g *TaskfileGenerator) mergeChartVars(root *yaml.Node) int {
	if len(g.ctx.deployableCharts()) == 0 {
		return 0
	}

	varsNode := findMappingValue(root, "vars")
	if varsNode == nil {
		return 0 // mergeVars should have created it already
	}
	return appendMissingVars(varsNode, chartVarsYAML, "chart")
}

// appendMissingVars appends to varsNode every variable declared in varsYAML
// that it does not already define, and returns how many it appended. label
// names the set in the warning printed if varsYAML cannot be parsed.
func appendMissingVars(varsNode *yaml.Node, varsYAML, label string) int {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(varsYAML), &doc); err != nil {
		PrintWarn(fmt.Sprintf("Failed to parse %s vars: %v", label, err))
		return 0
	}
	mapping := doc.Content[0]

	existing := collectMappingKeys(varsNode)
	added := 0
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		keyNode := mapping.Content[i]
		if existing[keyNode.Value] {
			continue
		}
		if keyNode.HeadComment == "" {
			keyNode.HeadComment = "Required by golem."
		}
		varsNode.Content = append(varsNode.Content, keyNode, mapping.Content[i+1])
		added++
	}
	return added
}

// ---------- merge-comment helpers ----------

// mergeSummaryPrefix is the sentinel that identifies an existing merge-summary
// comment block so we can detect (and skip) it on repeated runs.
//
// This constant has TWO jobs: it is the text emitted into taskfile.yml, and it
// is the anchor that finds the block again on a re-merge. Changing the emitted
// text without also recognising the old one would leave existing taskfiles with
// an anchor golem no longer knows, and the next `gol generate` would append a
// second summary block above the first.
const mergeSummaryPrefix = "─── Golem Generate Merge"

// mergeSummaryRule is the horizontal rule that pads the banner out to a fixed
// width in the emitted comment block.
const mergeSummaryRule = " ─────────────────────────────────"

// buildMergeSummary constructs a multi-line comment block summarising what
// the merge added and what it left untouched.
func buildMergeSummary(added, skipped []string) string {
	lines := []string{
		mergeSummaryPrefix + mergeSummaryRule,
		fmt.Sprintf("Added tasks:   %s", strings.Join(added, ", ")),
	}
	if len(skipped) > 0 {
		lines = append(lines, fmt.Sprintf("Kept as-is:    %s", strings.Join(skipped, ", ")))
	}
	lines = append(lines, "Review tasks marked with TODO(golem) comments below.")
	return strings.Join(lines, "\n")
}

// sectionAlreadyPresent returns true if any key node in the mapping already
// has a HeadComment that contains the given section text. This prevents
// duplicate section dividers on repeated merges.
func sectionAlreadyPresent(mapping *yaml.Node, section string) bool {
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		if strings.Contains(mapping.Content[i].HeadComment, section) {
			return true
		}
	}
	return false
}

// appendComment appends line to an existing comment string, joining with
// a newline when both are non-empty.
func appendComment(existing, line string) string {
	if existing == "" {
		return line
	}
	return existing + "\n" + line
}

// findFirstAddedKeyNode locates the first key node in a mapping whose
// Value is in the added set.
func findFirstAddedKeyNode(mapping *yaml.Node, added []string) *yaml.Node {
	set := make(map[string]bool, len(added))
	for _, name := range added {
		set[name] = true
	}
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		if set[mapping.Content[i].Value] {
			return mapping.Content[i]
		}
	}
	return nil
}

// hasMergeSummary returns true if any key node in the mapping already has
// the merge-summary comment block (to avoid duplication on re-runs).
//
// Both the current and the legacy prefix count. A taskfile generated before the
// rename carries the legacy spelling and can never be rewritten to the new
// one — the summary is a user-visible comment golem does not own — so reading
// only the current prefix would treat every pre-rename repository as having no
// summary and append a second one on the next generate.
func hasMergeSummary(mapping *yaml.Node) bool {
	for i := 0; i < len(mapping.Content)-1; i += 2 {
		comment := mapping.Content[i].HeadComment
		if strings.Contains(comment, mergeSummaryPrefix) {
			return true
		}
	}
	return false
}
