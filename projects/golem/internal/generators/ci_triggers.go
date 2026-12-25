// Package generators — ci_triggers.go moves an existing CI entry workflow off
// the paths filter golem used to generate. A run the filter skips never reports
// the "ci / CI result" check, so a ruleset that requires it blocks a
// documentation-only pull request.
//
// The triggers are the repository's. A thin ci.yaml is offered a suggested
// change only when its triggers are exactly those golem wrote and it has no job
// beside the call of golem-ci.yaml; any other filter, and anything in an ejected
// workflow, is listed for the user to edit.
package generators

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// ciTriggerReason is shown with the suggested change that drops the filter.
const ciTriggerReason = `drop the paths filter, so "ci / CI result" reports on every pull request`

const (
	thinByHandFmt = "⚠  %s: not changed: golem only drops the paths filter it generated, from a " +
		"file whose only job calls %s. A run the filter skips never reports \"ci / CI result\".%s " +
		"Before you require that check, delete by hand: %s\n"
	// otherJobsNote warns about a file with more jobs than the golem-ci.yaml
	// call: only that workflow skips its build for a docs-only change.
	otherJobsNote          = " Without the filter, your other jobs also run on docs-only changes."
	ejectedByHandHeaderFmt = "⚠  %s: golem leaves the triggers and jobs of an ejected workflow to you. " +
		"To require one check for it, edit by hand:\n"
	ejectedFilterFmt = "delete %s: a run a filter skips reports no check"
	ejectedGateStep  = "add the docs-only gate and the `CI result` job: `gol eject ci` writes the current " +
		"ones but replaces the whole file, so commit first and copy your changes back"
)

const (
	onKey = "on"
	// ciResultJob is the job of an ejected ci.yaml that reports the one check.
	ciResultJob = "ci_result"
	// anyBranchLine stands in oldThinTriggers for the line naming the branch,
	// which differs between repositories.
	anyBranchLine = "      - <branch>"
	// branchLineAt is the index of that line in oldThinTriggers.
	branchLineAt = 3
)

var (
	pathTriggers   = []string{"push", "pull_request"}
	pathFilterKeys = []string{"paths", "paths-ignore"}
)

// oldPathsFilter is the paths filter golem generated under each trigger of the
// thin ci.yaml.
var oldPathsFilter = []string{"    paths-ignore:", "      - 'docs/**'", "      - '*.md'"}

// oldThinTriggers are the triggers golem generated with that filter.
var oldThinTriggers = slices.Concat(
	[]string{onKey + ":", "  push:", "    branches:", anyBranchLine}, oldPathsFilter,
	[]string{"  pull_request:"}, oldPathsFilter,
)

// branchLineRe matches one branch of the push trigger.
var branchLineRe = regexp.MustCompile(`^      - [^\s#]\S*$`)

// ciTriggerPlan is what update workspace does about the paths filter of ci.yaml.
type ciTriggerPlan struct {
	// updated is ci.yaml without the filter, "" when golem makes no change.
	updated string
	// byHand is what the user is told to edit, "" when there is nothing.
	byHand string
}

// planCITriggers decides what to do about the paths filter of content, a ci.yaml
// that golem marked. comment is written above the triggers it rewrites.
func planCITriggers(content []byte, comment []string) ciTriggerPlan {
	workflow := workflowMapping(content)
	if IsEjectedCIWorkflow(content) {
		return ciTriggerPlan{byHand: ejectedByHand(workflow)}
	}
	schema, _ := ParseCISchema(ciKeepLine(content))
	filters := pathFilters(workflow)
	// A file that still calls the old shared repositories is not moved yet, and
	// the name migration says so.
	if !isFilterableSchema(schema) || len(filters) == 0 || hasOldSharedCall(string(content)) {
		return ciTriggerPlan{}
	}
	jobs := entriesOf(entryOf(workflow, jobsKey).value)
	if onlyCallsCurrentCI(jobs) {
		if updated, ok := rewriteThinTriggers(string(content), schema, comment); ok {
			return ciTriggerPlan{updated: updated}
		}
	}
	note := ""
	if len(jobs) > 1 {
		note = otherJobsNote
	}
	return ciTriggerPlan{byHand: fmt.Sprintf(thinByHandFmt,
		CIWorkflowPath, reusableWorkflowRef(ciKind), note, strings.Join(filters, ", "))}
}

// isFilterableSchema reports whether schema is that of a thin ci.yaml golem
// generated with the paths filter.
func isFilterableSchema(schema int) bool {
	return schema == CISchemaThinRunnerImage || schema == CISchemaThinPathsIgnore
}

// workflowMapping returns the top-level mapping of content, or nil when it
// cannot be read as YAML.
func workflowMapping(content []byte) *yaml.Node {
	var doc yaml.Node
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return nil
	}
	return firstNode(&doc)
}

// pathFilters names the paths filters of the push and pull_request triggers.
func pathFilters(workflow *yaml.Node) []string {
	on := entryOf(workflow, onKey).value
	var filters []string
	for _, trigger := range pathTriggers {
		for _, key := range pathFilterKeys {
			if entryOf(entryOf(on, trigger).value, key).key != nil {
				filters = append(filters, "`"+onKey+"."+trigger+"."+key+"`")
			}
		}
	}
	return filters
}

// onlyCallsCurrentCI reports whether the only job calls golem-ci.yaml as
// generated, which skips the build for a documentation-only change. Any other
// job would start to run for such a change once the filter is gone.
func onlyCallsCurrentCI(jobs []yamlEntry) bool {
	return len(jobs) == 1 && scalarOf(jobs[0].value, usesKey) == reusableWorkflowRef(ciKind)
}

// rewriteThinTriggers drops the paths filter from content, a file of schema,
// when its triggers are exactly those golem generated.
func rewriteThinTriggers(content string, schema int, comment []string) (string, bool) {
	f := newLineFile(content)
	on, ok := oldThinTriggersAt(f)
	if !ok {
		return "", false
	}
	f.insert(on, comment...)
	// The filters follow the branch line and the pull_request line.
	push := on + branchLineAt + 1
	pull := push + len(oldPathsFilter) + 1
	f.remove(push, push+len(oldPathsFilter))
	f.remove(pull, pull+len(oldPathsFilter))
	restampCI(f, schema, CISchemaThin)
	return f.render(), true
}

// oldThinTriggersAt returns the line of `on:` when the whole block under it is
// the triggers golem generated with the paths filter.
func oldThinTriggersAt(f *lineFile) (int, bool) {
	for on := range f.lines {
		if f.body(on) != oldThinTriggers[0] {
			continue
		}
		end := on + len(oldThinTriggers)
		if f.blockEnd(on, 0) != end {
			return 0, false
		}
		got := make([]string, 0, len(oldThinTriggers))
		for i := on; i < end; i++ {
			got = append(got, f.body(i))
		}
		if branchLineRe.MatchString(got[branchLineAt]) {
			got[branchLineAt] = anyBranchLine
		}
		return on, slices.Equal(got, oldThinTriggers)
	}
	return 0, false
}

// ejectedByHand says what an ejected ci.yaml needs before one check can be
// required of it, or "" when it needs nothing or cannot be read.
func ejectedByHand(workflow *yaml.Node) string {
	if workflow == nil {
		return ""
	}
	var steps []string
	if filters := pathFilters(workflow); len(filters) > 0 {
		steps = append(steps, fmt.Sprintf(ejectedFilterFmt, strings.Join(filters, ", ")))
	}
	if entryOf(entryOf(workflow, jobsKey).value, ciResultJob).key == nil {
		steps = append(steps, ejectedGateStep)
	}
	if len(steps) == 0 {
		return ""
	}
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, ejectedByHandHeaderFmt, CIWorkflowPath)
	for _, step := range steps {
		_, _ = fmt.Fprintf(&b, unmovedReasonFmt, step)
	}
	return b.String()
}

// appendCITriggerChange appends to changes the suggested change that drops the
// paths filter golem generated from ci.yaml. What it leaves to the user is
// written to out, and byHand reports that something was.
func appendCITriggerChange(
	root string, changes []SuggestedChange, out io.Writer,
) (appended []SuggestedChange, byHand bool, err error) {
	if containsChangePath(changes, CIWorkflowPath) {
		return changes, false, nil
	}
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(CIWorkflowPath)))
	if errors.Is(err, fs.ErrNotExist) {
		return changes, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	thin, err := RenderThinCIWorkflow()
	if err != nil {
		return nil, false, err
	}
	plan := planCITriggers(content, commentAbove(thin, onKey+":"))
	if plan.byHand != "" {
		_, _ = fmt.Fprint(resolveOut(out), plan.byHand)
	}
	if plan.updated != "" {
		changes = append(changes, SuggestedChange{
			Path:     CIWorkflowPath,
			State:    DriftModified,
			Expected: []byte(plan.updated),
			Actual:   content,
			Reason:   ciTriggerReason,
		})
	}
	return changes, plan.byHand != "", nil
}
