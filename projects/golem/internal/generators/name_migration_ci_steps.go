// Package generators — name_migration_ci_steps.go converts the steps that use an
// old shared action (name_migration_ci.go): the generated set_version job, and
// the steps that install the tool.
package generators

import (
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// moveSteps converts the steps of job that use an action of an old shared
// repository.
func (m *ciMover) moveSteps(job yamlEntry) {
	steps := entryOf(job.value, stepsKey).value
	if steps == nil {
		return
	}
	var old []*yaml.Node
	versionStep := false
	for _, step := range steps.Content {
		ref := scalarOf(step, usesKey)
		if !oldSharedRe.MatchString(ref) {
			continue
		}
		match := oldActionRefRe.FindStringSubmatch(ref)
		versionStep = versionStep || (match != nil && match[1] != "")
		old = append(old, step)
	}
	if len(old) == 0 {
		return
	}
	if hasAnchorOrAlias(job.value) {
		m.blockf(sharedYAMLFmt, job.key.Value)
		return
	}
	if versionStep {
		m.moveVersionJob(job, steps.Content)
		return
	}
	for _, step := range old {
		m.moveSetupStep(job.key.Value, step)
	}
}

// The keys of the generated set_version job and of its steps.
var (
	versionJobKeys    = []string{nameKey, runsOnInput, containerKey, stepsKey}
	checkoutStepKeys  = []string{nameKey, usesKey, withKey}
	safeDirStepKeys   = []string{nameKey, "shell", runKey}
	versionStepKeys   = []string{nameKey, idKey, usesKey}
	checkoutInputKeys = []string{"fetch-depth"}
)

const (
	nameKey  = "name"
	idKey    = "id"
	runKey   = "run"
	imageKey = "image"

	checkoutActionPrefix = "actions/checkout@"
	// safeDirectoryRun is the step the generated set_version needed inside its
	// container.
	safeDirectoryRun = `git config --global --add safe.directory "$GITHUB_WORKSPACE"`
	// versionInput is the input an install step names the release in, and the
	// id of the version step.
	versionInput  = "version"
	versionStepID = versionInput
)

// onlyKeys reports whether node is a mapping with no key outside allowed.
func onlyKeys(node *yaml.Node, allowed []string) bool {
	return node != nil && node.Kind == yaml.MappingNode &&
		!slices.ContainsFunc(entriesOf(node), func(e yamlEntry) bool { return !slices.Contains(allowed, e.key.Value) })
}

// isRunnerContainer reports whether container names the runner image and
// nothing else.
func isRunnerContainer(container *yaml.Node) bool {
	if container == nil {
		return false
	}
	image := container.Value
	if container.Kind == yaml.MappingNode {
		if !onlyKeys(container, []string{imageKey}) {
			return false
		}
		image = scalarOf(container, imageKey)
	}
	return oldRunnerImageRe.MatchString(image)
}

// isCheckoutStep reports whether step is the generated checkout.
func isCheckoutStep(step *yaml.Node) bool {
	with := entryOf(step, withKey).value
	return onlyKeys(step, checkoutStepKeys) && strings.HasPrefix(scalarOf(step, usesKey), checkoutActionPrefix) &&
		(with == nil || onlyKeys(with, checkoutInputKeys))
}

// isSafeDirStep reports whether step is the generated safe-directory step.
func isSafeDirStep(step *yaml.Node) bool {
	return onlyKeys(step, safeDirStepKeys) && scalarOf(step, runKey) == safeDirectoryRun
}

// isGeneratedVersionJob reports whether job and its steps are the set_version
// job as generated: checkout, maybe the safe-directory step, and the version
// action.
func isGeneratedVersionJob(job *yaml.Node, steps []*yaml.Node) bool {
	if !onlyKeys(job, versionJobKeys) || !isRunnerContainer(entryOf(job, containerKey).value) {
		return false
	}
	if len(steps) != 2 && (len(steps) != 3 || !isSafeDirStep(steps[1])) {
		return false
	}
	version := steps[len(steps)-1]
	id := scalarOf(version, idKey)
	match := oldActionRefRe.FindStringSubmatch(scalarOf(version, usesKey))
	return isBlockMapping(job) && isBlockMapping(version) &&
		isCheckoutStep(steps[0]) && onlyKeys(version, versionStepKeys) &&
		(id == "" || id == versionStepID) && match != nil && match[1] != "" && floatingRefRe.MatchString(match[2])
}

// setupGolemStep is the step that installs gol before the version action, as
// the ejected CI has it.
func setupGolemStep() []string {
	return []string{
		"- name: Set up Golem",
		"  " + usesKey + ": " + compositeActionRef(setupAction),
		"  " + withKey + ":",
		"    " + versionInput + ": " + GolemVersionLine,
		"    " + githubTokenInput + ": ${{ secrets." + golemTokenSecret + " || github.token }}",
		"",
	}
}

// versionOutputs is the block set_version outputs the version kind with.
func versionOutputs(indent string) []string {
	return []string{
		indent + outputsKey + ":",
		indent + "  is_release: ${{ steps." + versionStepID + ".outputs.is_release }}",
	}
}

// moveVersionJob replaces the runner container of the generated set_version job
// with the setup-golem step and the golem-version action.
func (m *ciMover) moveVersionJob(job yamlEntry, steps []*yaml.Node) {
	if !isGeneratedVersionJob(job.value, steps) {
		m.blockf("job %s: it is not as generated (changed, or pinned); replace its container and version "+
			"action with %s and %s by hand", job.key.Value, compositeActionRef(setupAction), compositeActionRef(versionAction))
		return
	}
	version := steps[len(steps)-1]
	first := version.Line - 1
	container := entryOf(job.value, containerKey).key
	start := container.Line - 1
	m.file.removeCode(start, m.file.blockEnd(start, container.Column-1))
	m.file.insert(start, versionOutputs(indentTo(container))...)
	indent := m.file.indent(first)
	at := first
	if len(steps) == 3 {
		at = steps[1].Line - 1
		m.file.removeCode(at, m.stepEnd(at))
	}
	for _, line := range setupGolemStep() {
		if line != "" {
			line = indent + line
		}
		m.file.insert(at, line)
	}
	m.addStepID(version)
	uses := entryOf(version, usesKey).value
	m.file.replaceIn(uses.Line-1, uses.Value, compositeActionRef(versionAction))
	m.hasVersionOutput = m.hasVersionOutput || job.key.Value == setVersionJob
}

// stepEnd returns the index after the step starting at line start and the blank
// lines below it. Comments after its last key are not part of it, nor is
// anything that follows them.
func (m *ciMover) stepEnd(start int) int {
	end := m.file.blockEnd(start, len(m.file.indent(start)))
	for end > start+1 && m.isBlankOrComment(end-1) {
		end--
	}
	for end < len(m.file.lines) && strings.TrimSpace(m.file.body(end)) == "" {
		end++
	}
	return end
}

// isBlankOrComment reports whether line i holds no YAML.
func (m *ciMover) isBlankOrComment(i int) bool {
	line := strings.TrimSpace(m.file.body(i))
	return line == "" || strings.HasPrefix(line, "#")
}

// addStepID gives the version step the id the outputs name.
func (m *ciMover) addStepID(step *yaml.Node) {
	if scalarOf(step, idKey) != "" {
		return
	}
	uses := entryOf(step, usesKey).key
	at := uses.Line - 1
	if uses.Line == step.Line {
		at = uses.Line
	}
	m.file.insert(at, indentTo(uses)+idKey+": "+versionStepID)
}

// setupInputs are the inputs of an old install action that setup-golem also
// takes.
var setupInputs = []string{githubTokenInput, versionInput}

// moveSetupStep points a step that installs the tool at setup-golem.
func (m *ciMover) moveSetupStep(job string, step *yaml.Node) {
	uses := entryOf(step, usesKey).value
	match := oldActionRefRe.FindStringSubmatch(uses.Value)
	if match == nil || !floatingRefRe.MatchString(match[2]) {
		m.blockf("job %s: no Golem action replaces %s", job, uses.Value)
		return
	}
	for _, input := range entriesOf(entryOf(step, withKey).value) {
		m.moveSetupInput(job, input)
	}
	m.file.replaceIn(uses.Line-1, uses.Value, compositeActionRef(setupAction))
}

// moveSetupInput converts one input of an install step.
func (m *ciMover) moveSetupInput(job string, input yamlEntry) {
	name := input.key.Value
	if !slices.Contains(setupInputs, name) {
		m.blockf("job %s: passes input %s, which %s does not declare", job, name, setupAction)
		return
	}
	if name != versionInput {
		return
	}
	version, ok := golemReleaseLine(input.value.Value)
	if !ok {
		m.blockf("job %s: version %s is not a golem release", job, input.value.Value)
		return
	}
	if version != input.value.Value {
		m.file.replaceIn(input.value.Line-1, input.value.Value, version)
	}
}
