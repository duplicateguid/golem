// Package generators — name_migration_ci.go moves a workflow the tool generated
// from the old shared repositories to Golem's reusable workflows. It edits only
// the lines the move needs, so triggers, inputs and everything else the user
// changed stay. A workflow is moved as a whole or not at all: when any call in
// it cannot be converted, none of it is, and each reason is listed.
package generators

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// NameMigrationUnmoved is what the migration leaves to the user in the CI of
// one workflow.
type NameMigrationUnmoved struct {
	// Path is the repo-relative path of the workflow.
	Path string
	// Moved is whether the workflow was moved, the reasons being what to check.
	Moved bool
	// Reasons say what to change by hand.
	Reasons []string
}

const (
	unmovedHeaderFmt = "⚠  %s: still calls the old shared repositories, so none of its CI was moved:\n"
	checkHeaderFmt   = "⚠  %s: moved to the Golem reusable workflows, but check by hand:\n"
	unmovedReasonFmt = "  • %s\n"
)

const (
	wouldStayHeaderFmt  = "⚠  %s: still calls the old shared repositories, so none of its CI would be moved:\n"
	wouldCheckHeaderFmt = "⚠  %s: would be moved to the Golem reusable workflows; check by hand:\n"
)

// unmovedHeader picks the header of workflow; in a report-only run nothing has
// been written.
func unmovedHeader(workflow NameMigrationUnmoved, reportOnly bool) string {
	switch {
	case workflow.Moved && reportOnly:
		return wouldCheckHeaderFmt
	case workflow.Moved:
		return checkHeaderFmt
	case reportOnly:
		return wouldStayHeaderFmt
	default:
		return unmovedHeaderFmt
	}
}

// warnUnmovedCI writes to w what the migration leaves to the user.
func warnUnmovedCI(w io.Writer, workflows []NameMigrationUnmoved, reportOnly bool) {
	if w == nil {
		return
	}
	for _, workflow := range workflows {
		_, _ = fmt.Fprintf(w, unmovedHeader(workflow, reportOnly), workflow.Path)
		for _, reason := range workflow.Reasons {
			_, _ = fmt.Fprintf(w, unmovedReasonFmt, reason)
		}
	}
}

// ciMove is the outcome of moving one workflow.
type ciMove struct {
	// content is the workflow, unchanged when it could not be moved.
	content string
	// missing names what the moved workflow lacks.
	missing []string
	// unmoved is what is left to the user, nil when nothing is.
	unmoved *NameMigrationUnmoved
}

// ciMover holds the state of moving one workflow.
type ciMover struct {
	file *lineFile
	// workflow is the top-level mapping of the file.
	workflow *yaml.Node
	// owner is the repository owner images may be published under.
	owner string
	// versionComment is the comment golem writes above golem-version.
	versionComment []string
	// hasVersionOutput is whether set_version gets the is_release output.
	hasVersionOutput bool
	// thinCall is whether a call of the CI meta-workflow was moved.
	thinCall bool
	// masterIsDefault is whether origin names master as the default branch.
	masterIsDefault bool
	// versionDependents are the jobs that were made to need set_version.
	versionDependents []string
	blockers          []string
	notes             []string
	missing           []string
}

// blockf records why the workflow cannot be moved.
func (m *ciMover) blockf(format string, args ...any) {
	m.blockers = append(m.blockers, fmt.Sprintf(format, args...))
}

// moveCI moves content, the tool-generated workflow at rel, to Golem's reusable
// workflows.
func (r *nameRewriter) moveCI(rel, content string) ciMove {
	if !hasOldSharedCall(content) {
		return ciMove{content: followRunnerImage(content)}
	}
	m, err := r.newCIMover(content)
	if err != nil {
		return blockedMove(rel, content, []string{"it cannot be read as a workflow: " + err.Error()})
	}
	m.moveJobs()
	moved := followRunnerImage(m.render())
	if len(m.blockers) == 0 {
		m.checkMoved(moved)
	}
	if len(m.blockers) > 0 {
		return blockedMove(rel, content, m.blockers)
	}
	if rel == CIWorkflowPath && m.thinCall {
		moved = r.completeThin(moved)
	}
	move := ciMove{content: moved, missing: uniqueStrings(m.missing)}
	if len(m.notes) > 0 {
		move.unmoved = &NameMigrationUnmoved{Path: rel, Moved: true, Reasons: m.notes}
	}
	return move
}

// movedWorkflow is what checkMoved reads back from an edited workflow.
type movedWorkflow struct {
	Jobs map[string]struct {
		Uses  string `yaml:"uses"`
		Needs any    `yaml:"needs"`
		Steps []struct {
			Uses string `yaml:"uses"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// usesOldShared reports whether a job or a step still calls an old shared
// repository, however the reference is written.
func (w movedWorkflow) usesOldShared() bool {
	for _, job := range w.Jobs {
		refs := []string{job.Uses}
		for _, step := range job.Steps {
			refs = append(refs, step.Uses)
		}
		if slices.ContainsFunc(refs, oldSharedRe.MatchString) {
			return true
		}
	}
	return false
}

// hasOldSharedCall reports whether content calls an old shared repository, on
// the `uses:` line or in any other way YAML writes the value.
func hasOldSharedCall(content string) bool {
	var doc movedWorkflow
	// A field of another shape leaves the rest of the workflow read.
	_ = yaml.Unmarshal([]byte(content), &doc)
	return callsOldShared(content) || doc.usesOldShared()
}

// needsSetVersion reports whether needs names set_version.
func needsSetVersion(needs any) bool {
	if list, ok := needs.([]any); ok {
		return slices.Contains(list, any(setVersionJob))
	}
	return needs == setVersionJob
}

// checkMoved refuses an edited workflow that no longer parses, still calls an
// old shared repository or lost a dependency it was given: a line edit cannot
// express every way of writing YAML.
func (m *ciMover) checkMoved(moved string) {
	var doc movedWorkflow
	invalid := yaml.Unmarshal([]byte(moved), &doc) != nil
	switch {
	case callsOldShared(moved) || doc.usesOldShared():
		m.blockf("a `uses:` of an old shared repository is not written in a form golem can edit")
	case invalid:
		m.blockf("it is not written in a form golem can edit: the moved file would not be valid YAML")
	default:
		m.checkDependents(doc)
	}
}

// checkDependents refuses a job that does not need set_version after the edit.
func (m *ciMover) checkDependents(doc movedWorkflow) {
	for _, name := range m.versionDependents {
		if !needsSetVersion(doc.Jobs[name].Needs) {
			m.blockf("job %s: add %s to its `needs:` by hand", name, setVersionJob)
		}
	}
}

// blockedMove leaves content as it is and says why.
func blockedMove(rel, content string, reasons []string) ciMove {
	return ciMove{content: content, unmoved: &NameMigrationUnmoved{Path: rel, Reasons: reasons}}
}

// uniqueStrings returns values in order without repeats.
func uniqueStrings(values []string) []string {
	var unique []string
	for _, v := range values {
		if !slices.Contains(unique, v) {
			unique = append(unique, v)
		}
	}
	return unique
}

// newCIMover parses content for moving.
func (r *nameRewriter) newCIMover(content string) (*ciMover, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, err
	}
	return &ciMover{
		file:           newLineFile(content),
		workflow:       cmp.Or(firstNode(&doc), &yaml.Node{}),
		owner:          ownerFromRemote(originRemoteURLFn(r.root)),
		versionComment: versionComment(r.thin),
		masterIsDefault: detectDefaultBranch(r.root) ==
			defaultBranch{name: legacyDefaultBranch},
	}, nil
}

// firstNode returns the content of a document node, or nil when it has none.
func firstNode(doc *yaml.Node) *yaml.Node {
	if len(doc.Content) == 0 {
		return nil
	}
	return doc.Content[0]
}

// yamlEntry is one key of a mapping node with its value.
type yamlEntry struct{ key, value *yaml.Node }

// entriesOf lists the entries of a mapping node.
func entriesOf(node *yaml.Node) []yamlEntry {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	entries := make([]yamlEntry, 0, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		entries = append(entries, yamlEntry{node.Content[i], node.Content[i+1]})
	}
	return entries
}

// entryOf returns the entry under key in a mapping node, its nodes nil when
// there is none.
func entryOf(node *yaml.Node, key string) yamlEntry {
	for _, entry := range entriesOf(node) {
		if entry.key.Value == key {
			return entry
		}
	}
	return yamlEntry{}
}

// scalarOf returns the scalar under key in a mapping node, or "".
func scalarOf(node *yaml.Node, key string) string {
	if value := entryOf(node, key).value; value != nil && value.Kind == yaml.ScalarNode {
		return value.Value
	}
	return ""
}

const (
	jobsKey        = "jobs"
	usesKey        = "uses"
	withKey        = "with"
	stepsKey       = "steps"
	needsKey       = "needs"
	secretsKey     = "secrets"
	permissionsKey = "permissions"
	containerKey   = "container"
	outputsKey     = "outputs"
)

// moveJobs moves every job of the workflow and the lines that go with them. The
// jobs that run steps come first, as the calls depend on what set_version
// outputs.
func (m *ciMover) moveJobs() {
	jobs := entriesOf(entryOf(m.workflow, jobsKey).value)
	for _, job := range jobs {
		m.moveSteps(job)
	}
	for _, job := range jobs {
		m.moveCall(job)
	}
	m.moveBranchGates()
	if m.thinCall {
		m.stampSchema()
	}
}

// render returns the edited workflow.
func (m *ciMover) render() string {
	return m.file.render()
}

const (
	// masterRefTest compares the ref with the branch the old CI assumed was the
	// default one.
	masterRefTest = "github.ref == 'refs/heads/master'"
	// defaultRefTest compares it with the repository's default branch.
	defaultRefTest = "github.ref == format('refs/heads/{0}', github.event.repository.default_branch)"
	masterRef      = "refs/heads/master"
	pushTest       = " && github.event_name == 'push'"
)

// generatedGates are the `if:` lines the old CI was generated with.
var generatedGates = []string{
	"if: " + masterRefTest + pushTest,
	"if: (" + masterRefTest + " || github.ref == 'refs/heads/develop')" + pushTest,
}

// gateNoteFmt notes a generated publish gate the move leaves testing master.
const gateNoteFmt = "job %s: its publish gate still tests %s, which origin/HEAD does not name as the " +
	"default branch; if another branch should publish, update it by hand: %s"

// moveBranchGates makes the generated publish gates test the default branch when
// that is master, so the same branch keeps publishing; otherwise it notes each.
// It also notes the other conditions that test master.
func (m *ciMover) moveBranchGates() {
	for i := range m.file.lines {
		line := strings.TrimSpace(m.file.body(i))
		switch {
		case slices.Contains(generatedGates, line):
			m.moveGate(i, line)
		case strings.HasPrefix(line, "if:") && strings.Contains(line, masterRef):
			m.notes = append(m.notes, "a condition still tests "+masterRef+": "+line)
		}
	}
}

// moveGate moves the generated publish gate at line i, or notes it.
func (m *ciMover) moveGate(i int, line string) {
	if m.masterIsDefault {
		m.file.replaceIn(i, masterRefTest, defaultRefTest)
		return
	}
	m.notes = append(m.notes, fmt.Sprintf(gateNoteFmt, m.jobAt(i), masterRef, line))
}

// jobAt returns the name of the job holding line i.
func (m *ciMover) jobAt(i int) string {
	name := ""
	for _, job := range entriesOf(entryOf(m.workflow, jobsKey).value) {
		if job.key.Line-1 <= i {
			name = job.key.Value
		}
	}
	return name
}

// stampSchema moves the stamp of the first thin ci.yaml to that of the thin
// file that calls golem-ci.yaml. The move keeps the triggers, so a paths filter
// is still there and the file is not yet current (see ci_triggers.go).
func (m *ciMover) stampSchema() {
	restampCI(m.file, CISchemaThinRunnerImage, CISchemaThinPathsIgnore)
}

// restampCI replaces a `ci-schema` stamp of from in the keep marker with to.
func restampCI(f *lineFile, from, to int) {
	for i := 0; i < keepMarkerScanLines && i < len(f.lines); i++ {
		if schema, ok := ParseCISchema(f.body(i)); ok && schema == from {
			f.replaceIn(i, ciSchemaStamp(from), ciSchemaStamp(to))
		}
	}
}

// thinWithBlock starts the inputs block the oldest thin CI renders lacked, and
// thinJobsKey the part of a thin workflow below its triggers.
const (
	thinWithBlock = "    with:\n"
	thinJobsKey   = "\n" + jobsKey + ":\n"
)

// completeThin adds the inputs block of the current thin workflow to moved when
// its jobs are exactly the current ones without that block, which the oldest
// renders did not have; else it returns moved. Only the jobs are compared, so
// the triggers the file has stay as they are.
func (r *nameRewriter) completeThin(moved string) string {
	head, inputs, found := strings.Cut(r.thin, thinWithBlock)
	_, want, _ := strings.Cut(head, thinJobsKey)
	_, got, _ := strings.Cut(withLineEnding(moved, lineEndingLF), thinJobsKey)
	if !found || got != want {
		return moved
	}
	return moved + withLineEnding(thinWithBlock+inputs, dominantLineEnding([]byte(moved)))
}

// versionComment returns the comment lines above golem-version in thin, without
// their indentation.
func versionComment(thin string) []string {
	return commentAbove(thin, golemVersionInput+":")
}

// commentAbove returns the comment lines above the first line of content that
// starts with key, without their indentation.
func commentAbove(content, key string) []string {
	var comment []string
	for _, line := range strings.Split(content, lineEndingLF) {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, key):
			return comment
		case strings.HasPrefix(trimmed, "#"):
			comment = append(comment, trimmed)
		default:
			comment = nil
		}
	}
	return nil
}

// followRunnerImage moves the runner image references of the previous tool's
// current series to the golem runner.
func followRunnerImage(content string) string {
	return mapLines(content, func(line string) string {
		return previousRunnerRefRe.ReplaceAllString(line, golemRunnerRef+"${1}")
	})
}
