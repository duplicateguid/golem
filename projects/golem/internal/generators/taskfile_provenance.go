package generators

import (
	"gopkg.in/yaml.v3"
)

// stampEveryBody returns the stamper for a render from the skeleton, where every
// managed body is the template's: each is stamped as written by cliVersion.
func stampEveryBody(cliVersion string) sectionStamper {
	return func(_, body string) string {
		return contentStamp(body, cliVersion)
	}
}

// provenanceStamper returns the stamper for a merge into an existing taskfile.
// A content hash certifies "golem wrote exactly this body", so a hash
// is only ever CREATED for a body golem is known to have generated:
//
//   - byte-identical to the current template: stamped as written by cliVersion,
//     unless its stamp on disk already certifies it, so the version recorded is
//     the one that first wrote the body and an upgrade adds no churn.
//
// Every other body carries over the stamp its begin marker already has on disk,
// verbatim, or none.
//
// Carrying a hash over is safe whether or not it still matches: a matching one
// is still true, and a stale one keeps recording that the body was edited.
// Re-hashing an edited body instead would launder the edit into something
// golem claims to have written, and the next template change would overwrite
// it.
func provenanceStamper(known map[string]string, src []byte, cliVersion string) sectionStamper {
	onDisk := beginMarkerHashes(src, MarkerStyleHash)
	return func(name, body string) string {
		stamp := onDisk[name]
		if isTemplateBody(known, name, body) && stampHash(stamp) != ContentHash(body) {
			return contentStamp(body, cliVersion)
		}
		return stamp
	}
}

// isTemplateBody reports whether body is the template body of task name in
// known.
func isTemplateBody(known map[string]string, name, body string) bool {
	ref, ok := known[name]
	return ok && sameBody(body, ref)
}

// beginMarkerHashes returns the content hash stamped in every `golem:generated`
// begin marker line of content, keyed by section name, whether or not the line
// pairs with an end marker. The first stamp for a name wins, matching
// coalesceSections; a marker without a hash contributes nothing.
func beginMarkerHashes(content []byte, style MarkerStyle) map[string]string {
	hashes := make(map[string]string)
	for _, line := range splitKeepNewlines(string(content)) {
		m := parseMarkerLine(line, style.delims())
		if _, seen := hashes[m.name]; m.isBegin && m.hash != "" && !seen {
			hashes[m.name] = m.hash
		}
	}
	return hashes
}

// claimedTaskSet narrows managed — every golem task name present in an EXISTING
// taskfile — to the tasks golem actually owns there, which are the only ones
// wrapped in golem:generated markers.
//
// A task is claimed when this merge added it, when the file carries any marker
// line naming it, or when its body is byte-identical to the current template.
// Any marker line suffices, not only a well-formed pair: a task whose end marker
// was lost is still one golem claimed, and must be re-wrapped and reported
// rather than quietly handed to the user. Anything
// else is a task the user defined or customised without markers — typically one
// seeded by a pre-marker golem and edited since, which the pre-marker merge
// never touched again. Wrapping it would assert ownership of content golem did
// not write, and every later update would then try to "repair" the user's
// definition back toward the template: appending template lines into their YAML
// (duplicated cmds, restored deps) or reporting it as edited inside markers the
// user never saw. Leaving it unwrapped keeps the pre-marker contract intact.
//
// body is the document the markers will be inserted into; src is the file as
// read, which still carries any markers; known holds the template body of each
// managed task.
func (g *TaskfileGenerator) claimedTaskSet(known map[string]string, src, body []byte, managed map[string]bool, added []string) map[string]bool {
	claimed := make(map[string]bool, len(managed))
	for _, name := range added {
		if managed[name] {
			claimed[name] = true
		}
	}
	for name := range markerNames(src, MarkerStyleHash) {
		if managed[name] {
			claimed[name] = true
		}
	}
	unclaimed := make(map[string]bool, len(managed))
	for name := range managed {
		if !claimed[name] {
			unclaimed[name] = true
		}
	}
	if len(unclaimed) == 0 {
		return claimed
	}
	for name, current := range taskBodies(body, unclaimed, markerVersion(g.ctx)) {
		if isTemplateBody(known, name, current) {
			claimed[name] = true
		}
	}
	return claimed
}

// markerNames returns the section name of every `golem:generated` begin or end
// marker line in content, whether or not the lines pair up into a section.
func markerNames(content []byte, style MarkerStyle) map[string]bool {
	names := make(map[string]bool)
	for _, line := range splitKeepNewlines(string(content)) {
		isBegin, isEnd, name, _ := classifyLine(line, style.delims())
		if isBegin || isEnd {
			names[name] = true
		}
	}
	return names
}

// pristineTaskBodies returns the template body of every managed task, keyed by
// task name, rendered from the skeleton and never from the file on disk.
func (g *TaskfileGenerator) pristineTaskBodies(owned map[string]bool) (map[string]string, error) {
	content, _, _, err := g.renderTaskfileFromSource(owned, taskfileSkeleton(), false)
	if err != nil {
		return nil, err
	}
	return sectionContentByName(ParseManagedSections(string(content), MarkerStyleHash)), nil
}

// taskBodies returns the body of each named task in the marker-free document
// body, keyed by task name. version only has to make the transient markers
// parseable; it never reaches disk.
func taskBodies(body []byte, names map[string]bool, version string) map[string]string {
	wrapped := wrapTaskfileSections(body, names, version, nil)
	return sectionContentByName(ParseManagedSections(string(wrapped), MarkerStyleHash))
}

// sameBody reports whether two task bodies are identical once line endings are
// normalised, so a CRLF checkout of a pristine task is still recognised as one.
func sameBody(a, b string) bool {
	return withLineEnding(a, lineEndingLF) == withLineEnding(b, lineEndingLF)
}

// managedTaskSet returns the set of task names this generation wraps in
// golem:generated markers: golem's required tasks that are actually present in
// the merged tasks mapping. It is the stable per-section ownership set (fixed
// task names — build-projects, build-<project>, stage-artifacts[-<container>],
// install-charts, test-charts, clean-project[s], default) that eject, drift and
// severity key off. A user-authored task that is not one of golem's required
// tasks is never wrapped, so it is never claimed as a managed section.
func (g *TaskfileGenerator) managedTaskSet(tasksNode *yaml.Node) map[string]bool {
	required := g.requiredTaskNames()
	present := collectMappingKeys(tasksNode)
	managed := make(map[string]bool)
	for name := range present {
		if required[name] {
			managed[name] = true
		}
	}
	return managed
}

// requiredTaskNames returns the set of task names golem manages for this
// repository, derived from requiredTasks.
func (g *TaskfileGenerator) requiredTaskNames() map[string]bool {
	names := make(map[string]bool)
	for _, rt := range g.requiredTasks() {
		names[rt.name] = true
	}
	return names
}
