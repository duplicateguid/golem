// Package generators — name_rewrite.go decides which files the name migration
// (name_migration.go) owns and rewrites their lines. Every pattern is built from
// PreviousName, and a line is rewritten only where the tool itself wrote the
// string: a marker or label, a reference the current generator emits into that
// file, a line matching one the tool generates, or a line inside a managed
// section. Everything else is left as it is and reported (name_leftovers.go).
package generators

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
)

const (
	// productName is the name the rewritten files carry in prose and in
	// contract strings.
	productName = "golem"
	// commandName is the binary the rewritten commands run.
	commandName = "gol"
	// preReleaseStamp is older than every release, so a migrated body that was
	// never edited is upgraded by the first `update workspace` that renders it
	// differently. A stamp left at the previous tool's version would read as
	// written by a newer CLI, and the section would never be upgraded again.
	preReleaseStamp = "0.0.0"
	// docsSecretsLine is the line orion-workflows v2 and later require on the
	// docs workflow call.
	docsSecretsLine = "    secrets: inherit\n"
	// thinWithBlock starts the inputs block the oldest thin CI renders lacked.
	thinWithBlock = "    with:\n"
	// runnerImageInput is the input the thin ci.yaml passes the runner tag in.
	runnerImageInput = "runner-image-tag"
	// DocsWorkflowPath is the repo-relative path of the golem-generated GitHub
	// Pages workflow.
	DocsWorkflowPath = ".github/workflows/" + docsWorkflowFile

	chartOverridesDir  = "chart-overrides/"
	previousCIWorkflow = PreviousName + "-ci.yaml@"

	// The references golem workflows carry, up to the previous name.
	workflowRefPath = "orion-workflows/.github/workflows/"
	actionRefPath   = "orion-actions/actions/"
	runnerRefPrefix = "ghcr.io/duplicateguid/"

	// The keys emittedRefs names the references by; a workflow's key is its
	// file name without the product prefix.
	ciRefKey      = "ci"
	docsRefKey    = "docs"
	versionRefKey = "version"
	runnerRefKey  = "runner"
)

// overrideSuffixes end the names of the override taskfiles eject manages; each
// follows the product name.
var overrideSuffixes = []string{
	"-tasks.yaml", "-build-tasks.yaml", "-validate-tasks.yaml",
	"-deploy-tasks.yaml", "-publish-tasks.yaml",
}

// ejectedRefKeys are the references `gol eject ci` writes.
var ejectedRefKeys = []string{
	versionRefKey, runnerRefKey,
	"build-projects", "build-docker", "build-helm", "publish-helm", "publish-release",
}

// commandWords are the words that can follow the binary name in a command.
const commandWords = "build|ci|cluster|completion|config|deploy|eject|generate|help|plugin|preflight|publish|" +
	"release|repo-health|repo-version|report|setup-dev|test|tools|update|update-branches|validate|version"

// commandTail matches the previous binary's arguments as far as the end of the
// command word, so `test-suite` is not read as `test`.
const commandTail = `([ \t]+(?:` + commandWords + `)(?:$|[^\w-]))`

var (
	// previousMarkerLineRe matches a section or keep marker line, in any
	// comment style.
	previousMarkerLineRe = regexp.MustCompile(
		`(?m)^([ \t]*(?:#|\{\{/\*|<!--)[ \t]*)` + PreviousName + `:(generated-end|generated|keep)\b`)

	// previousSectionBeginRe matches a begin marker line; group 1 is the
	// section name.
	previousSectionBeginRe = regexp.MustCompile(
		`(?m)^[ \t]*(?:#|\{\{/\*|<!--)[ \t]*` + PreviousName + `:generated[ \t]+(\S+)`)

	// previousWorkflowNameRe matches the name line of a generated CI workflow.
	previousWorkflowNameRe = regexp.MustCompile(`(?m)^(name:[ \t]*ci \()` + PreviousName + `\)`)

	previousOverrideRefRe = regexp.MustCompile(`\b` + PreviousName + `(?:-build|-validate|-deploy|-publish)?-tasks\.yaml\b`)

	// runnerImageTagRe matches the runner image input of the thin ci.yaml;
	// group 2 is the tag.
	runnerImageTagRe = regexp.MustCompile(`(` + runnerImageInput + `:[ \t]*["']?)([^\s"'#]+)`)

	floatingRunnerTagRe = regexp.MustCompile(`^\d+-latest$`)

	// secretsInheritRe matches the line passing the caller's secrets on.
	secretsInheritRe = regexp.MustCompile(`(?m)^[ \t]*secrets:[ \t]*inherit\b`)

	previousLabelRe = regexp.MustCompile(`\b` + PreviousName + `\.(depends-on|required-secrets)\b`)

	// previousGeneratedCommentRe matches the comments the tool wrote into the
	// taskfile and sonar properties it generated, with or without markers.
	previousGeneratedCommentRe = regexp.MustCompile(`(?m)^[ \t]*# (?:(?:Required|ADDED|Managed|Generated) by ` +
		PreviousName + `\b|TODO\(` + PreviousName + `\)|─── ` + previousTitleName + ` (?:Generate|Init) Merge)`)

	// previousLabelCommentRe matches the comment above the image labels the tool
	// manages in a Dockerfile.
	previousLabelCommentRe = regexp.MustCompile(`static metadata managed by ` + PreviousName + `\b`)

	// previousSeedCommentRe matches the comment the tool seeded into per-cluster
	// chart override files.
	previousSeedCommentRe = regexp.MustCompile("(?m)^# Applied automatically by `" + PreviousName + " deploy chart`")

	// previousCommandRe matches the previous binary run anywhere in a line. It
	// rewrites lines known to be generated, and finds what is left to report.
	previousCommandRe = regexp.MustCompile("(^|[\\s\"'`([;&|=])" + PreviousName + commandTail)

	// previousSectionCommandRe matches the previous binary only where a shell
	// would run it, so a name passed as an argument is left alone.
	previousSectionCommandRe = regexp.MustCompile(
		`(^[ \t]*(?:#[ \t]*)?(?:-[ \t]+)?(?:(?:cmd|sh|run):[ \t]+|cmds:[ \t]*\[[ \t]*)?["']?` +
			`|(?:&&|\|\||;|\||\$\()[ \t]*|` + "`" + `)` + PreviousName + commandTail)
)

// nameRule replaces every match of pattern with replacement.
type nameRule struct {
	pattern     *regexp.Regexp
	replacement string
}

// newNameRule compiles one rewrite rule.
func newNameRule(pattern, replacement string) nameRule {
	return nameRule{pattern: regexp.MustCompile(pattern), replacement: replacement}
}

// applyNameRules applies the rules to line in order.
func applyNameRules(line string, rules []nameRule) string {
	for _, rule := range rules {
		line = rule.pattern.ReplaceAllString(line, rule.replacement)
	}
	return line
}

var (
	// structuralRules rewrite the contract strings any owned file may carry.
	structuralRules = []nameRule{
		{previousMarkerLineRe, "${1}" + productName + ":${2}"},
		{previousWorkflowNameRe, "${1}" + productName + ")"},
	}

	// proseRules rewrite the tool's own wording, on generated lines and inside
	// managed sections only.
	proseRules = []nameRule{
		newNameRule(`\b`+PreviousName+`:(generated-end|generated|keep)\b`, productName+":${1}"),
		newNameRule(`(Required by |ADDED by |Managed by |managed by |Generated by |Ejected from |TODO\()`+
			PreviousName+`(?: init)?\b`, "${1}"+productName),
		newNameRule(`\b`+PreviousName+`(?: init)? will not\b`, productName+" will not"),
		newNameRule(`─── `+previousTitleName+` (?:Generate|Init) Merge`, mergeSummaryPrefix),
		newNameRule(previousTitleName+` adds `, "Golem adds "),
	}

	// generatedRules rewrite a line known to be generated, sectionRules any
	// other line of a managed section.
	generatedRules = append([]nameRule{{previousCommandRe, "${1}" + commandName + "${2}"}}, proseRules...)
	sectionRules   = append([]nameRule{{previousSectionCommandRe, "${1}" + commandName + "${2}"}}, proseRules...)
)

// taskArgs matches the template variables the generated commands pass on.
const taskArgs = `(?:[ \t]+\{\{[^{}]*\}\})*`

// generatedLineRe matches a whole line the previous tool generated. Each
// alternative is one line a generator writes; anything added to such a line
// makes it the user's.
var generatedLineRe = regexp.MustCompile(`^[ \t]*(?:` + strings.Join([]string{
	`# Required by ` + PreviousName + `(?: for (?:versioning|chart deployment \(drop-in CLI args\)|` +
		`build control \(drop-in CLI args?[^)]*\)))?\.`,
	`# ADDED by ` + PreviousName + `(?: init)? — review and customize as needed`,
	`# Managed by ` + PreviousName + ` — (?:safe to customize if needed\.|builds with ` +
		"`" + PreviousName + " build [a-z]+`" + `\. Customize if needed\.)`,
	`# TODO\(` + PreviousName + `\): (?:Replace the echo commands below with your actual build steps\.|` +
		`Update the copy commands below to match your actual build output paths\.)`,
	`#   ` + PreviousName + ` build (?:go|python|pnpm) [\w.-]+` + taskArgs,
	`# When invoked with a positional project name \(e\.g\. "` + PreviousName +
		` build go [\w.-]+"\), the coverage path prefix`,
	`# Review tasks marked with TODO\(` + PreviousName + `\) comments below\.`,
	`# ─── ` + previousTitleName + ` (?:Generate|Init) Merge[ ─]*`,
	`# Ejected from ` + PreviousName + ` — you own this task\. Re-seed the default with ` +
		"`" + PreviousName + ` eject task [\w.-]+ --force` + "`" + `\.`,
	`# Generated by ` + PreviousName + `\.`,
	`# ` + previousTitleName + ` adds any missing managed keys on re-run but never overwrites edits you make\.`,
	`# OCI image labels — static metadata managed by ` + PreviousName + `\.`,
	"# Applied automatically by `" + PreviousName + " deploy chart`" + ` when targeting the [\w.-]+ cluster\.`,
	`# ` + PreviousName + `:keep(?: ci-schema=\d+)?(?: ci-ejected)? — (?:` + PreviousName +
		` will not overwrite this file|you own this file; ` + PreviousName + ` will not overwrite or migrate it)`,
	`sh: ` + PreviousName + ` repo-version`,
	`- (?:cmd: )?` + PreviousName + ` (?:validate (?:charts|security)|build(?: (?:sbom --repo|` +
		`charts --skip-validation|images|(?:go|python|pnpm|dotnet|java) [\w.-]+))?|` +
		`deploy (?:images|chart(?: [\w.-]+)?)|publish images|test chart [\w.-]+)` + taskArgs,
	`- cmd: 'echo "No projects detected — nothing to build\. Run ` + PreviousName +
		` generate to configure projects\."'`,
}, "|") + `)[ \t]*$`)

// previousRef is one kind of reference to the previous tool's CI artifacts.
type previousRef struct {
	// pattern matches the reference; group 1 is its emittedRefs key and group
	// 2 the version it is pinned to.
	pattern *regexp.Regexp
	// floating matches the versions that follow releases. A commit, digest,
	// full version or branch does not.
	floating *regexp.Regexp
	// series is the floating version the current reference carries.
	series  string
	current func(key string) string
}

// follows reports whether a reference pinned to version may be moved to the
// current one: only from the current series, because an older one may call for
// inputs the file does not pass. anyFloating also moves an older series, for a
// file the migration upgrades as a whole.
func (p previousRef) follows(version string, anyFloating bool) bool {
	if anyFloating {
		return p.floating.MatchString(version)
	}
	return version == p.series
}

const floatingRef = `^(?:v?\d+|\d+-latest)$`

var previousRefs = []previousRef{
	{
		pattern: regexp.MustCompile(regexp.QuoteMeta(workflowRefPath) + PreviousName +
			`-([a-z-]+)\.yaml@([^\s"']*)`),
		floating: regexp.MustCompile(floatingRef),
		series:   ReusableWorkflowsVersion,
		current: func(key string) string {
			return workflowRefPath + productName + "-" + key + ".yaml@" + ReusableWorkflowsVersion
		},
	},
	{
		pattern: regexp.MustCompile(regexp.QuoteMeta(actionRefPath) + PreviousName +
			`-(` + versionRefKey + `)@([^\s"']*)`),
		floating: regexp.MustCompile(floatingRef),
		series:   ReusableActionsVersion,
		current: func(key string) string {
			return actionRefPath + productName + "-" + key + "@" + ReusableActionsVersion
		},
	},
	{
		pattern: regexp.MustCompile(regexp.QuoteMeta(runnerRefPrefix) + PreviousName + "/" + PreviousName +
			`-(` + runnerRefKey + `)([^\s"']*)`),
		floating: regexp.MustCompile(`^:\d+-latest$`),
		series:   ":" + previousRunnerImageTag,
		current: func(string) string {
			return builder.ImageRegistryPrefix + runnerImageName + ":" + ThinCIRunnerImageTag
		},
	},
}

// refScope says which references of one file may be moved.
type refScope struct {
	// emitted names the references the generator writes into the file.
	emitted []string
	// anyFloating also moves references of an older release series.
	anyFloating bool
}

// emittedRefs names the references the current generator writes into the file
// at rel. A reference anywhere else was written by the user.
func emittedRefs(rel, content string, anyFloating bool) []string {
	switch {
	case rel == DocsWorkflowPath:
		return []string{docsRefKey}
	case isEjectedUnderPreviousName(rel, content):
		return ejectedRefKeys
	case rel == CIWorkflowPath && !pinsRunnerImage(content, anyFloating):
		return []string{ciRefKey}
	default:
		return nil
	}
}

// isEjectedUnderPreviousName reports whether the file at rel is CI the tool
// ejected: a marked workflow carrying the ejected token or, as releases before
// the token wrote it, the generated name without the thin call.
func isEjectedUnderPreviousName(rel, content string) bool {
	if !strings.HasPrefix(rel, workflowsDir) || !hasMarkerOf(PreviousName, rel, []byte(content)) {
		return false
	}
	marked := previousMarkerLineRe.ReplaceAllString(content, "${1}"+productName+":${2}")
	return IsEjectedCIWorkflow([]byte(marked)) ||
		(previousWorkflowNameRe.MatchString(content) && !strings.Contains(content, previousCIWorkflow))
}

// pinsRunnerImage reports whether the thin ci.yaml passes any runner image tag
// that may not be moved: neither the previous tool's current series nor the
// current tag. The new workflows have no image of that version, so the workflow
// reference must stay with it.
func pinsRunnerImage(content string, anyFloating bool) bool {
	return slices.ContainsFunc(runnerImageTagRe.FindAllStringSubmatch(content, -1), func(tag []string) bool {
		if anyFloating {
			return !floatingRunnerTagRe.MatchString(tag[2])
		}
		return tag[2] != previousRunnerImageTag && tag[2] != ThinCIRunnerImageTag
	})
}

// holds reports whether line carries a reference that must stay as it is: one
// that may not be moved, or one the generator does not write into this file.
func (s refScope) holds(line string) bool {
	for _, ref := range previousRefs {
		for _, m := range ref.pattern.FindAllStringSubmatch(line, -1) {
			if !slices.Contains(s.emitted, m[1]) || !ref.follows(m[2], s.anyFloating) {
				return true
			}
		}
	}
	return false
}

// rewriteLine applies what may be rewritten on any line of an owned file.
func rewriteLine(line string, dockerfile bool, scope refScope) string {
	if scope.holds(line) {
		return line
	}
	generated := generatedLineRe.MatchString(line)
	line = applyNameRules(line, structuralRules)
	if dockerfile {
		line = previousLabelRe.ReplaceAllString(line, productName+".${1}")
	}
	for _, ref := range previousRefs {
		line = ref.pattern.ReplaceAllStringFunc(line, func(match string) string {
			return ref.current(ref.pattern.FindStringSubmatch(match)[1])
		})
	}
	if generated {
		line = applyNameRules(line, generatedRules)
	}
	return line
}

// rewriteSectionLine applies what may also be rewritten inside a managed
// section.
func rewriteSectionLine(line string) string {
	return applyNameRules(line, sectionRules)
}

// mapLines applies f to every line of content, without its line ending.
func mapLines(content string, f func(string) string) string {
	lines := splitKeepNewlines(content)
	for i, line := range lines {
		body := strings.TrimRight(line, "\r\n")
		lines[i] = f(body) + line[len(body):]
	}
	return strings.Join(lines, "")
}

// hasMarkerOf reports whether content carries a section marker of the named
// tool in its file type's comment style, or a keep marker where HasKeepMarker
// looks for one.
func hasMarkerOf(tool, rel string, content []byte) bool {
	begin := MarkerStyleForFilename(rel).delims().open + tool + ":generated"
	keep := "# " + tool + ":keep"
	for i, line := range splitKeepNewlines(string(content)) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, begin) || (i < keepMarkerScanLines && strings.HasPrefix(line, keep)) {
			return true
		}
	}
	return false
}

// generatedUnderPreviousName reports whether the file at rel carries evidence
// that the tool generated or marked it under its previous name.
func generatedUnderPreviousName(rel string, content []byte) bool {
	return hasMarkerOf(PreviousName, rel, content) ||
		isOverrideOf(PreviousName, rel) ||
		hasPreviousTaskfileTrace(rel, content) ||
		(rel == sonarPropertiesFile && previousGeneratedCommentRe.Match(content)) ||
		(isDockerfileName(filepath.Base(rel)) &&
			(previousLabelRe.Match(content) || previousLabelCommentRe.Match(content))) ||
		(strings.HasPrefix(rel, chartOverridesDir) && previousSeedCommentRe.Match(content))
}

// isOverrideOf reports whether rel is an override taskfile eject manages under
// the named tool.
func isOverrideOf(tool, rel string) bool {
	suffix, ok := strings.CutPrefix(rel, tool)
	return ok && slices.Contains(overrideSuffixes, suffix)
}

// isRootTaskfile reports whether rel is a root taskfile.
func isRootTaskfile(rel string) bool {
	return strings.EqualFold(rel, taskfileFile) || strings.EqualFold(rel, "taskfile.yaml")
}

// hasPreviousTaskfileTrace reports whether rel is a root taskfile that carries
// the tool's generated comments or includes one of its override taskfiles.
func hasPreviousTaskfileTrace(rel string, content []byte) bool {
	return isRootTaskfile(rel) &&
		(previousGeneratedCommentRe.Match(content) || previousOverrideRefRe.Match(content))
}

// rewrite returns content, the file at rel that the tool owns, as golem writes
// it. References of an older release series are moved only when that turns the
// file into the current workflow render.
func (r *nameRewriter) rewrite(rel, content string) string {
	if current := r.currentRender(rel); current != "" {
		upgraded := r.completeOldRender(rel, content, r.rewriteOwned(rel, content, true))
		if withLineEnding(upgraded, lineEndingLF) == current {
			return upgraded
		}
	}
	return r.rewriteOwned(rel, content, false)
}

// rewriteOwned applies the line and section rewrites to an owned file.
func (r *nameRewriter) rewriteOwned(rel, content string, anyFloating bool) string {
	dockerfile := isDockerfileName(filepath.Base(rel))
	scope := refScope{emitted: emittedRefs(rel, content, anyFloating), anyFloating: anyFloating}
	updated := mapLines(content, func(line string) string { return rewriteLine(line, dockerfile, scope) })
	updated = r.rewriteIncludes(rel, updated)
	updated = followRunnerImageTag(content, updated)
	return r.rewriteSections(rel, updated, previousSections(rel, content))
}

// currentRender returns the current workflow golem writes at rel, for the two
// whose old renders the migration upgrades; empty for every other file.
func (r *nameRewriter) currentRender(rel string) string {
	switch rel {
	case CIWorkflowPath:
		return r.thin
	case DocsWorkflowPath:
		return r.docs
	default:
		return ""
	}
}

// followRunnerImageTag moves the runner image tag with the thin CI workflow
// reference, when the migration moved that from before to updated.
func followRunnerImageTag(before, updated string) string {
	if !strings.Contains(before, previousCIWorkflow) || strings.Contains(updated, previousCIWorkflow) {
		return updated
	}
	return runnerImageTagRe.ReplaceAllString(updated, "${1}"+ThinCIRunnerImageTag)
}

// sectionState is what the migration knows of one managed section of a file,
// by its position in the document.
type sectionState struct {
	// previous is whether the section is marked under the previous name.
	previous bool
	// unedited is whether its stamp shows that the body is still exactly what
	// the tool wrote.
	unedited bool
}

// previousSections describes every managed section of content in document
// order, so that two sections of the same name are each migrated in place.
func previousSections(rel, content string) []sectionState {
	lines := splitKeepNewlines(content)
	marked := previousMarkerLineRe.ReplaceAllString(content, "${1}"+productName+":${2}")
	doc := ParseSectionDocument(marked, MarkerStyleForFilename(rel))
	var states []sectionState
	line := 0
	for _, seg := range doc.segments {
		if seg.section == nil {
			line += strings.Count(seg.raw, "\n")
			continue
		}
		states = append(states, sectionState{
			previous: line < len(lines) && previousSectionBeginRe.MatchString(lines[line]),
			unedited: seg.section.section.Unedited(),
		})
		line += strings.Count(seg.section.beginRaw+seg.section.section.Content+seg.section.endRaw, "\n")
	}
	return states
}

// rewriteSections rewrites the sections of content that states marks as under
// the previous name, each by its position. Each takes the running major
// version, and one that was unedited a hash of its rewritten body, so the
// rewrite is not mistaken for a user edit. An edited section keeps its hash and
// stays edited. Both lose the previous tool's version from their stamp, which
// would otherwise order the section as written by a newer CLI. A section
// already under the current name is not touched. When
// the sections no longer line up with states, no body is touched.
func (r *nameRewriter) rewriteSections(rel, content string, states []sectionState) string {
	doc := ParseSectionDocument(content, MarkerStyleForFilename(rel))
	segments := doc.sectionSegments()
	if len(segments) != len(states) {
		return content
	}
	for i, seg := range segments {
		if !states[i].previous {
			continue
		}
		s := seg.section
		s.Content = mapLines(s.Content, rewriteSectionLine)
		s.Hash = migratedStamp(s, states[i].unedited)
		s.Version = r.major
		doc.restamp(seg, s)
	}
	return doc.Render()
}

// migratedStamp returns the stamp of s, whose body the migration has just
// rewritten: of the new body when it was unedited, else the stamp it had with
// the previous tool's version replaced. An unstamped section stays unstamped.
func migratedStamp(s ManagedSection, unedited bool) string {
	switch {
	case unedited:
		return contentStamp(s.Content, preReleaseStamp)
	case s.Hash == "":
		return ""
	default:
		return stampHash(s.Hash) + stampVersionSep + preReleaseStamp
	}
}

// completeOldRender returns the current workflow when updated, rewritten from
// before, is exactly an old render that lacks a block the current one requires:
// the thin ci.yaml without its runner image input, or documentation.yaml without
// `secrets: inherit`. An edited file is returned as it is. rel is one of those
// two.
func (r *nameRewriter) completeOldRender(rel, before, updated string) string {
	current := r.currentRender(rel)
	old := strings.Replace(current, docsSecretsLine, "", 1)
	if rel == CIWorkflowPath {
		old, _, _ = strings.Cut(current, thinWithBlock)
	}
	if withLineEnding(updated, lineEndingLF) != old {
		return updated
	}
	return withLineEnding(current, dominantLineEnding([]byte(before)))
}

// missingInputs names what the workflow at rel lacks for the reusable workflow
// the migration has just moved it to, from before to after.
func missingInputs(rel, before, after string) []string {
	var called string
	switch rel {
	case CIWorkflowPath:
		called = previousCIWorkflow
	case DocsWorkflowPath:
		called = PreviousName + "-" + docsRefKey + ".yaml@"
	default:
		return nil
	}
	if !strings.Contains(before, called) || strings.Contains(after, called) {
		return nil
	}
	var missing []string
	if !secretsInheritRe.MatchString(after) {
		missing = append(missing, strings.TrimSpace(docsSecretsLine))
	}
	if rel == CIWorkflowPath && !runnerImageTagRe.MatchString(after) {
		missing = append(missing, runnerImageInput)
	}
	return missing
}
