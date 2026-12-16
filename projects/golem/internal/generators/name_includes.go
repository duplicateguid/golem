// Package generators — name_includes.go renames the override taskfiles for the
// name migration (name_migration.go) and the include references that follow
// them.
package generators

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	// previousIncludeKeyNameRe matches the include key of an override taskfile
	// under the previous name.
	previousIncludeKeyNameRe = regexp.MustCompile(`^` + PreviousName + includeKeySuffixes + `$`)

	// overridePathRe matches a path, as written, that ends in the name of an
	// override taskfile.
	overridePathRe = regexp.MustCompile(`[^\s"',\[\]]*` + previousOverrideRefRe.String())
)

// includeKeySuffixes end the include keys of the override taskfiles, after the
// product name.
const includeKeySuffixes = `(?:-tasks|-build|-validate|-deploy|-publish)`

// includesKey starts the block of a taskfile that includes others.
const includesKey = "includes:"

// overridePlan is what the migration does with the override taskfiles.
type overridePlan struct {
	// renames maps each override taskfile to rename to its new name.
	renames map[string]string
	// moved holds the previous names that are found under their new name once
	// the migration has run, so references to them may follow.
	moved map[string]bool
	// kept lists the override taskfiles that stay under their previous name.
	kept []NameMigrationKept
}

// keeps reports whether the override taskfile named previous stays.
func (p overridePlan) keeps(previous string) bool {
	return slices.ContainsFunc(p.kept, func(k NameMigrationKept) bool { return k.Path == previous })
}

// planOverrides decides what happens to each override taskfile under root.
func planOverrides(root string) (overridePlan, error) {
	plan := overridePlan{renames: make(map[string]string), moved: make(map[string]bool)}
	for _, suffix := range overrideSuffixes {
		if err := plan.add(root, PreviousName+suffix, productName+suffix); err != nil {
			return overridePlan{}, err
		}
	}
	if len(plan.renames) == 0 {
		return plan, nil
	}
	if err := plan.holdReferenced(root); err != nil {
		return overridePlan{}, err
	}
	return plan, nil
}

// referenceScanSkippedDirs are not searched for includes of an override
// taskfile: version control and installed dependencies.
var referenceScanSkippedDirs = []string{".git", ".pnpm-store", ".venv", "node_modules"}

// holdReferenced keeps under its previous name every override taskfile that a
// taskfile under root includes where the migration cannot rewrite the include,
// so the include still names a file once the migration has run.
func (p *overridePlan) holdReferenced(root string) error {
	return filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return skipUnreadable(d, err)
		}
		if d.IsDir() {
			if file != root && slices.Contains(referenceScanSkippedDirs, d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !isYAMLFile(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		p.holdIncludedBy(root, filepath.ToSlash(rel), d)
		return nil
	})
}

// holdIncludedBy keeps the override taskfiles the file at rel includes where
// the migration will not rewrite the include. A file it cannot read holds none.
func (p *overridePlan) holdIncludedBy(root, rel string, d fs.DirEntry) {
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return
	}
	why := unrewritableReason(root, rel, d)
	inIncludes := false
	for _, line := range splitKeepNewlines(string(content)) {
		inIncludes = inIncludesBlock(line, inIncludes)
		if !inIncludes {
			continue
		}
		for _, ref := range overridePathRe.FindAllString(line, -1) {
			p.holdRef(rel, ref, why)
		}
	}
}

// holdRef keeps the override taskfile ref names, written in the file at rel,
// when the include cannot follow a rename: why says the file cannot be
// rewritten, or the path is one only Task can resolve.
func (p *overridePlan) holdRef(rel, ref, why string) {
	target, ok := resolveOverridePath(rel, ref)
	if !ok {
		target, why = path.Base(ref), "its include path is templated"
	}
	if _, renamed := p.renames[target]; !renamed || why == "" {
		return
	}
	delete(p.renames, target)
	p.moved[target] = false
	p.kept = append(p.kept, NameMigrationKept{
		Path:   target,
		Reason: fmt.Sprintf("%s includes it and cannot be rewritten (%s); rename it and its include by hand", rel, why),
	})
}

// unrewritableReason says why the migration will not rewrite the file at rel,
// which d describes; empty when it will.
func unrewritableReason(root, rel string, d fs.DirEntry) string {
	if !d.Type().IsRegular() {
		return "it is a link or not a regular file"
	}
	if inSkippedDir(root, rel) {
		return "it is in a directory the migration skips"
	}
	info, err := d.Info()
	if err != nil {
		return "it cannot be read"
	}
	if info.Size() > migrationMaxFileSize {
		return "it is too large to migrate"
	}
	return ""
}

// inSkippedDir reports whether the file at rel lies in a directory the
// migration leaves out.
func inSkippedDir(root, rel string) bool {
	for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
		if skipMigrationDir(filepath.Join(root, filepath.FromSlash(dir)), path.Base(dir)) {
			return true
		}
	}
	return false
}

// add decides what happens to the override taskfile named old, whose new name
// is renamed.
func (p *overridePlan) add(root, old, renamed string) error {
	info, err := lstatIfPresent(filepath.Join(root, old))
	if err != nil {
		return err
	}
	target, err := lstatIfPresent(filepath.Join(root, renamed))
	if err != nil {
		return err
	}
	switch reason := keepReason(info, target, renamed); {
	case info == nil:
		p.moved[old] = target != nil
	case reason != "":
		p.kept = append(p.kept, NameMigrationKept{Path: old, Reason: reason})
	default:
		p.renames[old] = renamed
		p.moved[old] = true
	}
	return nil
}

// keepReason says why the override taskfile info describes is not renamed to
// renamed, which target describes; empty when it is.
func keepReason(info, target fs.FileInfo, renamed string) string {
	switch {
	case info == nil:
		return ""
	case !info.Mode().IsRegular():
		return "it is a link or not a regular file; rename it and its include by hand"
	case info.Size() > migrationMaxFileSize:
		return "it is too large to migrate; rename it and its include by hand"
	case target != nil:
		return fmt.Sprintf("%s already exists; merge the two by hand", renamed)
	default:
		return ""
	}
}

// lstatIfPresent describes the file at name, or returns nil when there is none.
func lstatIfPresent(name string) (fs.FileInfo, error) {
	info, err := os.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return info, err
}

// resolveOverridePath returns the repo-relative file that ref, written in the
// file at rel, names. It reports false for a path only Task can resolve.
func resolveOverridePath(rel, ref string) (string, bool) {
	if strings.ContainsAny(ref, "{}$~") || path.IsAbs(ref) {
		return "", false
	}
	return path.Join(path.Dir(rel), ref), true
}

// isYAMLFile reports whether rel names a YAML file.
func isYAMLFile(rel string) bool {
	ext := strings.ToLower(path.Ext(rel))
	return ext == ".yaml" || ext == ".yml"
}

// rewriteIncludes renames, in the taskfile at rel, the references that resolve
// to a renamed override taskfile and, in the root taskfile, their include keys.
func (r *nameRewriter) rewriteIncludes(rel, content string) string {
	if !isYAMLFile(rel) {
		return content
	}
	if isRootTaskfile(rel) {
		content = r.rewriteIncludeKeys(rel, content)
	}
	inIncludes := false
	return mapLines(content, func(line string) string {
		inIncludes = inIncludesBlock(line, inIncludes)
		if !inIncludes {
			return line
		}
		return overridePathRe.ReplaceAllStringFunc(line, func(ref string) string {
			return r.renamedRef(rel, ref)
		})
	})
}

// inIncludesBlock reports whether line belongs to the includes block, given
// whether the line before it did.
func inIncludesBlock(line string, before bool) bool {
	if strings.HasPrefix(line, includesKey) {
		return true
	}
	trimmed := strings.TrimSpace(line)
	nested := trimmed == "" || strings.HasPrefix(trimmed, "#") ||
		strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
	return before && nested
}

// renamedRef returns ref, written in the file at rel, under the new name when it
// resolves to an override taskfile that has moved.
func (r *nameRewriter) renamedRef(rel, ref string) string {
	target, ok := resolveOverridePath(rel, ref)
	if !ok || !r.overrides.moved[target] {
		return ref
	}
	dir, name := path.Split(ref)
	return dir + productName + strings.TrimPrefix(name, PreviousName)
}

// rewriteIncludeKeys renames the include keys, in the taskfile at rel, of the
// flattened override taskfiles that have moved. Without `flatten: true` the key
// is the namespace of the included tasks, which calls elsewhere may use, so it
// is left and reported, as is a key it cannot place exactly or whose new name is
// taken.
func (r *nameRewriter) rewriteIncludeKeys(rel, content string) string {
	keys := r.movedIncludeKeys(rel, content)
	if len(keys) == 0 {
		return content
	}
	lines := splitKeepNewlines(content)
	for _, key := range keys {
		renameKeyAt(lines, key)
	}
	return strings.Join(lines, "")
}

// movedIncludeKeys returns the keys of the includes mapping of content that
// flatten an override taskfile under the previous name which has moved.
func (r *nameRewriter) movedIncludeKeys(rel, content string) []*yaml.Node {
	includes := includesMapping(content)
	if includes == nil {
		return nil
	}
	var keys []*yaml.Node
	for i := 0; i+1 < len(includes.Content); i += 2 {
		key, value := includes.Content[i], includes.Content[i+1]
		if !previousIncludeKeyNameRe.MatchString(key.Value) || !isFlattened(value) || hasKey(includes, renamedKey(key.Value)) {
			continue
		}
		target, ok := resolveOverridePath(rel, includedTaskfile(value))
		if ok && r.overrides.moved[target] {
			keys = append(keys, key)
		}
	}
	return keys
}

// isFlattened reports whether an include value sets `flatten: true`.
func isFlattened(value *yaml.Node) bool {
	node := mappingValue(value, "flatten")
	var flatten bool
	return node != nil && node.Decode(&flatten) == nil && flatten
}

// includesMapping returns the includes mapping of the taskfile content, or nil
// when it has none or does not parse.
func includesMapping(content string) *yaml.Node {
	var doc yaml.Node
	if yaml.Unmarshal([]byte(content), &doc) != nil || len(doc.Content) == 0 {
		return nil
	}
	includes := mappingValue(doc.Content[0], strings.TrimSuffix(includesKey, ":"))
	if includes == nil || includes.Kind != yaml.MappingNode {
		return nil
	}
	return includes
}

// mappingValue returns the value under key in the mapping node, or nil.
func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

// hasKey reports whether the mapping node has key.
func hasKey(node *yaml.Node, key string) bool {
	return mappingValue(node, key) != nil
}

// includedTaskfile returns the taskfile an include value names, in its short or
// its long form; empty when it names none.
func includedTaskfile(value *yaml.Node) string {
	if value.Kind == yaml.ScalarNode {
		return value.Value
	}
	if taskfile := mappingValue(value, "taskfile"); taskfile != nil && taskfile.Kind == yaml.ScalarNode {
		return taskfile.Value
	}
	return ""
}

// renamedKey returns the include key old under the current name.
func renamedKey(old string) string {
	return productName + strings.TrimPrefix(old, PreviousName)
}

// renameKeyAt renames key where the parser found it in lines, when the text
// there is exactly the key, bare or quoted.
func renameKeyAt(lines []string, key *yaml.Node) {
	row, col := key.Line-1, key.Column-1
	if row < 0 || row >= len(lines) || col < 0 || col > len(lines[row]) {
		return
	}
	line := lines[row]
	start := col
	if strings.HasPrefix(line[col:], `"`) || strings.HasPrefix(line[col:], "'") {
		start++
	}
	if !strings.HasPrefix(line[start:], key.Value) {
		return
	}
	lines[row] = line[:start] + renamedKey(key.Value) + line[start+len(key.Value):]
}
