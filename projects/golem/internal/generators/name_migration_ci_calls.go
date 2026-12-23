// Package generators — name_migration_ci_calls.go converts the jobs that call an
// old shared workflow (name_migration_ci.go).
package generators

import (
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// ciCall is one job calling an old shared workflow.
type ciCall struct {
	name string
	job  yamlEntry
	kind string
	ref  *yaml.Node
	with yamlEntry
	// additions are the inputs to add, as "key: value" lines.
	additions []string
}

// noWorkflowFmt is the reason for a call Golem has no workflow for.
const noWorkflowFmt = "job %s: no Golem workflow replaces %s"

// moveCall converts job when it calls a workflow of an old shared repository.
func (m *ciMover) moveCall(job yamlEntry) {
	ref := entryOf(job.value, usesKey).value
	if ref == nil || !oldSharedRe.MatchString(ref.Value) {
		return
	}
	match := oldWorkflowRefRe.FindStringSubmatch(ref.Value)
	if match == nil {
		m.blockf(noWorkflowFmt, job.key.Value, ref.Value)
		return
	}
	kind, version := match[1], match[2]
	target, known := reusableTargets[kind]
	switch {
	case !known:
		m.blockf(noWorkflowFmt, job.key.Value, ref.Value)
		return
	case !isBlockMapping(job.value):
		m.blockf("job %s: it is not a block mapping golem can edit", job.key.Value)
		return
	case m.sharesYAML(job.value):
		m.blockf(sharedYAMLFmt, job.key.Value)
		return
	case !strings.Contains(m.file.body(ref.Line-1), ref.Value):
		m.blockf("job %s: its `%s:` is not written on one line; move it by hand to %s",
			job.key.Value, usesKey, reusableWorkflowRef(kind))
		return
	case !floatingRefRe.MatchString(version):
		m.blockf("job %s: %s is pinned; move it by hand to %s", job.key.Value, ref.Value, reusableWorkflowRef(kind))
		return
	}
	call := &ciCall{
		name: job.key.Value, job: job, kind: kind, ref: ref,
		with: entryOf(job.value, withKey),
	}
	m.checkSecrets(call, target)
	m.grantPermissions(call, target)
	m.moveInputs(call, target)
	m.file.replaceIn(ref.Line-1, ref.Value, reusableWorkflowRef(kind))
	m.thinCall = m.thinCall || kind == ciKind
}

// sharedYAMLFmt is the reason for a job holding a YAML anchor or alias.
const sharedYAMLFmt = "job %s: uses a YAML anchor or alias; move by hand"

// sharesYAML reports whether job, or the permissions it inherits, is tied to
// another part of the file by a YAML anchor or alias: an edit would change what
// shares it, or cannot be made.
func (m *ciMover) sharesYAML(job *yaml.Node) bool {
	if hasAnchorOrAlias(job) {
		return true
	}
	if entryOf(job, permissionsKey).value != nil {
		return false
	}
	inherited := entryOf(m.workflow, permissionsKey).value
	return inherited != nil && inherited.Kind == yaml.AliasNode
}

// hasAnchorOrAlias reports whether node is or holds a YAML anchor or alias.
func hasAnchorOrAlias(node *yaml.Node) bool {
	return node != nil && (node.Kind == yaml.AliasNode || node.Anchor != "" ||
		slices.ContainsFunc(node.Content, hasAnchorOrAlias))
}

// passToken is the line that passes the golem token under a job's `secrets:`.
const passToken = golemTokenSecret + ": ${{ secrets." + golemTokenSecret + " }}"

// checkSecrets refuses a secret the called workflow does not declare, narrows
// `secrets: inherit` to what it does declare, and notes a call that passes none
// to one that may need the golem token.
func (m *ciMover) checkSecrets(call *ciCall, target reusableTarget) {
	secrets := entryOf(call.job.value, secretsKey)
	if secrets.value == nil {
		if target.token {
			m.missing = append(m.missing, "`"+passToken+"` under `"+secretsKey+":`")
		}
		return
	}
	if secrets.value.Value == inheritSecrets {
		m.narrowSecrets(secrets, target)
		return
	}
	for _, secret := range entriesOf(secrets.value) {
		if !target.token || secret.key.Value != golemTokenSecret {
			m.blockf("job %s: passes secret %s, which %s-%s.yaml does not declare",
				call.name, secret.key.Value, productName, call.kind)
		}
	}
}

// inheritSecrets is the value of `secrets:` that passes every secret of the
// repository.
const inheritSecrets = "inherit"

// narrowSecrets replaces `secrets: inherit` with the golem token, or drops it
// for a workflow that declares no secret. One not written plainly on one line
// stays: it still works.
func (m *ciMover) narrowSecrets(secrets yamlEntry, target reusableTarget) {
	at := secrets.key.Line - 1
	if secrets.value.Line != secrets.key.Line || secrets.value.Style != 0 {
		return
	}
	if !target.token {
		m.file.removeCode(at, at+1)
		return
	}
	m.file.replaceIn(at, " "+inheritSecrets, "")
	m.file.insert(at+1, indentTo(secrets.key)+"  "+passToken)
}

// levelRank orders the permission levels.
func levelRank(level string) int {
	switch level {
	case writeLevel:
		return 2
	case readLevel:
		return 1
	default:
		return 0
	}
}

// grantPermissions makes the job grant what the called workflow needs. Only the
// packages scope is added: anything else the job withholds is for the user to
// grant.
func (m *ciMover) grantPermissions(call *ciCall, target reusableTarget) {
	if len(target.permissions) == 0 {
		return
	}
	own := entryOf(call.job.value, permissionsKey)
	granted := own.value
	if granted == nil {
		granted = entryOf(m.workflow, permissionsKey).value
	}
	if granted != nil && granted.Value == "write-all" {
		return
	}
	for _, grant := range target.permissions {
		have := entryOf(granted, grant.scope)
		if have.value != nil && levelRank(have.value.Value) >= levelRank(grant.level) {
			continue
		}
		if grant.scope != packagesScope || !isBlockMapping(own.value) {
			m.blockf("job %s: grant `%s: %s` in its permissions, which %s-%s.yaml needs",
				call.name, grant.scope, grant.level, productName, call.kind)
			continue
		}
		m.addPermission(own.value, have, grant)
	}
}

// addPermission writes grant into the permissions mapping: over the lower level
// have holds, or after the contents scope.
func (m *ciMover) addPermission(permissions *yaml.Node, have yamlEntry, grant scopeGrant) {
	if have.value != nil {
		m.file.replaceIn(have.value.Line-1, have.value.Value, grant.level)
		return
	}
	entries := entriesOf(permissions)
	after := entries[len(entries)-1].key
	if contents := entryOf(permissions, contentsScope); contents.key != nil {
		after = contents.key
	}
	m.file.insert(after.Line, indentTo(after)+grant.scope+": "+grant.level)
}

// isBlockMapping reports whether node is a mapping written one key per line,
// which lines can be added to.
func isBlockMapping(node *yaml.Node) bool {
	return node != nil && node.Kind == yaml.MappingNode && node.Style&yaml.FlowStyle == 0 && len(node.Content) > 0
}

// indentTo returns the indentation that puts a line at the column of node.
func indentTo(node *yaml.Node) string {
	return strings.Repeat(" ", node.Column-1)
}

// moveInputs converts the inputs the job passes, refuses those the called
// workflow does not declare and adds those the new contract requires.
func (m *ciMover) moveInputs(call *ciCall, target reusableTarget) {
	if call.with.value != nil && !isBlockMapping(call.with.value) {
		m.blockf("job %s: `with:` is not a block mapping golem can edit", call.name)
		return
	}
	var registries []yamlEntry
	for _, input := range entriesOf(call.with.value) {
		switch name := input.key.Value; {
		case name == runnerImageInput:
			m.moveRunnerTag(call, target, input)
		case name == prereleaseRegistryInput || name == releaseRegistryInput:
			registries = append(registries, input)
		case !slices.Contains(target.inputs, name):
			m.blockf("job %s: passes input %s, which %s-%s.yaml does not declare",
				call.name, name, productName, call.kind)
		}
	}
	if call.kind == buildDockerKind && entryOf(call.with.value, publishInput).key == nil {
		call.additions = append(call.additions, publishInput+": true")
	}
	if len(registries) > 0 {
		m.moveRegistries(call, registries)
	}
	m.addInputs(call)
}

// runnerImageInput is the input the thin ci.yaml passed the runner tag in.
const runnerImageInput = "runner-image-tag"

// runnerImageCommentStart and runnerImageCommentEnd delimit the comment the
// thin ci.yaml was generated with above runnerImageInput.
const (
	runnerImageCommentStart = "# The runner image tag is the version contract"
	runnerImageCommentEnd   = "version-matched."
)

// moveRunnerTag turns the runner image tag input into golem-version.
func (m *ciMover) moveRunnerTag(call *ciCall, target reusableTarget, input yamlEntry) {
	line, ok := golemReleaseLine(input.value.Value)
	switch {
	case !slices.Contains(target.inputs, golemVersionInput) || input.value.Line != input.key.Line:
		m.blockf("job %s: %s cannot be turned into %s", call.name, runnerImageInput, golemVersionInput)
	case !ok:
		m.blockf("job %s: %s %s is not a golem release line; set %s by hand",
			call.name, runnerImageInput, input.value.Value, golemVersionInput)
	case entryOf(call.with.value, golemVersionInput).key != nil:
		m.blockf("job %s: passes both %s and %s; remove one", call.name, runnerImageInput, golemVersionInput)
	default:
		at := input.key.Line - 1
		m.file.replaceIn(at, runnerImageInput, golemVersionInput)
		if line != input.value.Value {
			m.file.replaceIn(at, input.value.Value, line)
		}
		m.replaceRunnerComment(at)
	}
}

// replaceRunnerComment swaps the generated comment above line at for the one
// golem writes. A comment the user changed stays.
func (m *ciMover) replaceRunnerComment(at int) {
	start := at
	for start > 0 && strings.HasPrefix(strings.TrimSpace(m.file.body(start-1)), "#") {
		start--
	}
	if start == at || !strings.HasPrefix(strings.TrimSpace(m.file.body(start)), runnerImageCommentStart) ||
		!strings.HasSuffix(strings.TrimSpace(m.file.body(at-1)), runnerImageCommentEnd) {
		return
	}
	indent := m.file.indent(start)
	m.file.remove(start, at)
	for _, comment := range m.versionComment {
		m.file.insert(start, indent+comment)
	}
}

// moveRegistries turns the registry inputs of build-docker into image-registry,
// which chooses between them by what set_version outputs.
func (m *ciMover) moveRegistries(call *ciCall, inputs []yamlEntry) {
	registries := make(map[string]string, len(inputs))
	for _, input := range inputs {
		registry, ok := ghcrRegistry(input.value.Value, m.owner)
		if !ok || input.value.Line != input.key.Line {
			m.blockf("job %s: %s %s is not a ghcr.io path of this owner, the only registries %s publishes to",
				call.name, input.key.Value, strconv.Quote(input.value.Value), productName)
			return
		}
		registries[input.key.Value] = registry
		m.file.remove(input.key.Line-1, input.key.Line)
	}
	if call.kind != buildDockerKind || !m.hasVersionOutput ||
		entryOf(call.with.value, imageRegistryInput).key != nil || !m.needSetVersion(call) {
		m.blockf("job %s: set %s by hand instead of the registry inputs", call.name, imageRegistryInput)
		return
	}
	m.versionDependents = append(m.versionDependents, call.name)
	call.additions = append(call.additions, imageRegistryInput+": "+
		imageRegistryExpr(registries[prereleaseRegistryInput], registries[releaseRegistryInput]))
}

// setVersionJob is the job the generated CI reads the version kind from.
const setVersionJob = "set_version"

// needSetVersion makes the job depend on set_version. It reports false when the
// job's needs cannot be edited.
func (m *ciMover) needSetVersion(call *ciCall) bool {
	needs := entryOf(call.job.value, needsKey)
	switch {
	case needs.value == nil:
		return false
	case needs.value.Kind == yaml.ScalarNode && needs.value.Value == setVersionJob:
		return true
	case needs.value.Kind == yaml.ScalarNode && needs.value.Style != 0:
		// Wrapping a quoted or block scalar would make one string of the list.
		return false
	case needs.value.Kind == yaml.ScalarNode:
		m.file.replaceIn(needs.value.Line-1, needs.value.Value, "["+setVersionJob+", "+needs.value.Value+"]")
		return true
	case slices.ContainsFunc(needs.value.Content, func(n *yaml.Node) bool { return n.Value == setVersionJob }):
		return true
	case needs.value.Style&yaml.FlowStyle != 0:
		m.file.replaceIn(needs.value.Line-1, "[", "["+setVersionJob+", ")
		return true
	default:
		first := needs.value.Content[0].Line - 1
		m.file.insert(first, m.file.indent(first)+"- "+setVersionJob)
		return true
	}
}

// addInputs writes the added inputs into the `with:` block, creating one at the
// end of the job when there is none.
func (m *ciMover) addInputs(call *ciCall) {
	if len(call.additions) == 0 {
		return
	}
	var at int
	var indent string
	if call.with.key != nil {
		first := entriesOf(call.with.value)[0].key
		at, indent = m.file.blockEnd(call.with.key.Line-1, call.with.key.Column-1), indentTo(first)
	} else {
		first := entriesOf(call.job.value)[0].key
		at = m.file.blockEnd(call.job.key.Line-1, call.job.key.Column-1)
		m.file.insert(at, indentTo(first)+withKey+":")
		indent = indentTo(first) + "  "
	}
	for _, addition := range call.additions {
		m.file.insert(at, indent+addition)
	}
}
