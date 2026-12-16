// Package generators — name_leftovers.go finds what the name migration
// (name_migration.go) left under the previous name and the user has to change:
// pinned references, commands and references written by hand, and lines it does
// not recognise.
package generators

import (
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	// previousTaskCallRe matches a call of a task through the namespace of an
	// include under the previous name.
	previousTaskCallRe = regexp.MustCompile(`\btask:?[ \t]+["']?` + PreviousName +
		`(?:-tasks|-build|-validate|-deploy|-publish):`)

	// taskfileNameRe matches the names Task files conventionally take.
	taskfileNameRe = regexp.MustCompile(`(?i)^(?:taskfile(?:\.[\w-]+)*|[\w-]+\.taskfile)\.ya?ml$`)

	// previousEnvRe matches an environment variable of the previous tool.
	previousEnvRe = regexp.MustCompile(`\b` + strings.ToUpper(PreviousName) + `_[A-Z0-9_]+`)

	// nameLineRe matches a line naming a workflow, job or step.
	nameLineRe = regexp.MustCompile(`^[ \t]*(?:-[ \t]+)?name:[ \t]`)

	includesBlockRe = regexp.MustCompile(`(?m)^` + includesKey)

	// previousIncludeKeyLineRe matches an include key of an override taskfile
	// under the previous name, in block or flow style.
	previousIncludeKeyLineRe = regexp.MustCompile(`(?:^[ \t]+|[{,][ \t]*)["']?` + PreviousName +
		`(` + includeKeySuffixes + `)["']?[ \t]*:`)
)

// workflowsDir holds the GitHub workflows of a repository.
const workflowsDir = ".github/workflows/"

// mayRunTheTool reports whether the file at rel is one that runs the tool or
// that the tool owns, and so is worth reporting leftovers from.
func mayRunTheTool(rel string, content []byte) bool {
	return strings.HasPrefix(rel, workflowsDir) ||
		taskfileNameRe.MatchString(path.Base(rel)) ||
		(isYAMLFile(rel) && includesBlockRe.Match(content)) ||
		isDockerfileName(filepath.Base(rel)) ||
		isOverrideOf(productName, rel) ||
		hasMarkerOf(productName, rel, content)
}

// leftovers lists the lines of content, the file at rel as migrated, that still
// run or reference the previous tool. reportAs is the path they are found at.
func (r *nameRewriter) leftovers(rel, reportAs, content string) []NameMigrationManual {
	var found []NameMigrationManual
	dockerfile := isDockerfileName(filepath.Base(rel))
	inIncludes := false
	for _, line := range splitKeepNewlines(content) {
		inIncludes = inIncludesBlock(line, inIncludes)
		if r.isLeftover(rel, line, dockerfile) || (inIncludes && r.isLeftoverIncludeKey(rel, line)) {
			found = append(found, NameMigrationManual{Path: reportAs, Text: strings.TrimSpace(line)})
		}
	}
	return found
}

// isLeftover reports whether line, in the file at rel, still needs the previous
// tool.
func (r *nameRewriter) isLeftover(rel, line string, dockerfile bool) bool {
	line = strings.TrimRight(line, "\r\n")
	return runsPreviousTool(line) ||
		previousEnvRe.MatchString(line) ||
		previousTaskCallRe.MatchString(line) ||
		(dockerfile && previousLabelRe.MatchString(line)) ||
		slices.ContainsFunc(previousRefs, func(ref previousRef) bool { return ref.pattern.MatchString(line) }) ||
		slices.ContainsFunc(overridePathRe.FindAllString(line, -1), func(ref string) bool {
			return r.isBrokenRef(rel, ref)
		})
}

// runsPreviousTool reports whether line runs the previous binary. A name is
// prose, so there only a command where a shell would run it counts.
func runsPreviousTool(line string) bool {
	if nameLineRe.MatchString(line) {
		return previousSectionCommandRe.MatchString(line)
	}
	return previousCommandRe.MatchString(line)
}

// isLeftoverIncludeKey reports whether line, in the includes block of the file
// at rel, is an include key of the root taskfile still under the previous name.
// A later eject would add the key under the current name beside it. The key of
// an override taskfile that stays is reported with that file.
func (r *nameRewriter) isLeftoverIncludeKey(rel, line string) bool {
	m := previousIncludeKeyLineRe.FindStringSubmatch(line)
	if m == nil || !isRootTaskfile(rel) {
		return false
	}
	return !r.overrides.keeps(overrideOfKey(m[1]))
}

// overrideOfKey returns the override taskfile the include key named by suffix
// conventionally includes.
func overrideOfKey(suffix string) string {
	if suffix == "-tasks" {
		return PreviousName + suffix + ".yaml"
	}
	return PreviousName + suffix + "-tasks.yaml"
}

// isBrokenRef reports whether ref, written in the file at rel, may name no file
// once the migration has run. A reference to an override taskfile that stays is
// reported with that file.
func (r *nameRewriter) isBrokenRef(rel, ref string) bool {
	target, ok := resolveOverridePath(rel, ref)
	if !ok {
		return true
	}
	if r.overrides.keeps(target) {
		return false
	}
	return r.overrides.moved[target] || !FileExists(filepath.Join(r.root, filepath.FromSlash(target)))
}
