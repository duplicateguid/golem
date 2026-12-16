package globalcfg

import (
	"fmt"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/semver"
	"gopkg.in/yaml.v3"
)

// Registry names and types the merge manages.
const (
	// RegistryStandard is the name of aqua's public standard registry.
	RegistryStandard = "standard"
	// RegistryLocal is the name of the Golem local registry.
	RegistryLocal = "golem"

	typeStandard = RegistryStandard
	typeLocal    = "local"

	reasonPresent = "already present"
)

// StandardRegistry is the manifest's standard registry pin.
type StandardRegistry struct {
	// Ref is the manifest's registry ref, e.g. "v4.583.0".
	Ref string
}

// RegistryConflictError reports a registry named golem that is not the Golem
// local registry. The merge makes no changes when it returns this error.
type RegistryConflictError struct {
	// Name is the conflicting registry's name.
	Name string
	// Type and Path are what the existing entry declares.
	Type, Path string
	// Want is the path Golem would write for the registry in that file.
	Want string
}

// Error implements error.
func (e *RegistryConflictError) Error() string {
	return fmt.Sprintf("registry %q already exists as type %q path %q; Golem needs type %q path %q — rename or remove it",
		e.Name, e.Type, e.Path, typeLocal, e.Want)
}

// absPath returns p as an absolute, cleaned path; an unresolvable p is only cleaned.
func absPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return filepath.Clean(p)
}

// resolveIn resolves a registry path declared in a file living in dir.
func resolveIn(dir, p string) string {
	p = filepath.FromSlash(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return absPath(p)
}

// localPathFor is the path to write for the Golem registry in a file in dir:
// relative to dir with forward slashes, or absolute when that is impossible.
func localPathFor(dir, registry string) string {
	absReg := absPath(registry)
	rel, err := filepath.Rel(absPath(dir), absReg)
	if err != nil {
		return filepath.ToSlash(absReg)
	}
	return filepath.ToSlash(rel)
}

func isStandardEntry(e *yaml.Node) bool {
	name := mapString(e, keyName)
	return name == RegistryStandard || (name == "" && mapString(e, keyType) == typeStandard)
}

// findStandard returns the first entry that is the standard registry, or nil:
// type standard without a custom name, or any entry named standard (a fork).
func findStandard(regs *yaml.Node) *yaml.Node {
	for _, e := range mappings(regs) {
		if isStandardEntry(e) {
			return e
		}
	}
	return nil
}

// declaresFile reports whether entry e, in a file in dir, is a local registry
// reading the file registry.
func declaresFile(e *yaml.Node, dir, registry string) bool {
	p := mapString(e, keyPath)
	return mapString(e, keyType) == typeLocal && p != "" && resolveIn(dir, p) == absPath(registry)
}

// hasLocal reports whether the Golem local registry is declared, and fails with
// a [*RegistryConflictError] when a registry named golem points elsewhere.
// Local paths resolve against dir, the directory of the file holding regs.
func hasLocal(regs *yaml.Node, dir, registry string) (bool, error) {
	found := false
	for _, e := range mappings(regs) {
		if mapString(e, keyName) != RegistryLocal {
			continue
		}
		if !declaresFile(e, dir, registry) {
			return false, &RegistryConflictError{Name: RegistryLocal, Type: mapString(e, keyType),
				Path: mapString(e, keyPath), Want: localPathFor(dir, registry)}
		}
		found = true
	}
	return found, nil
}

// addLocal appends the Golem registry unless present.
func addLocal(regs *yaml.Node, present bool, dir, registry string) Change {
	if present {
		return Change{Name: RegistryLocal, Action: Untouched, Reason: reasonPresent}
	}
	p := localPathFor(dir, registry)
	appendItem(regs, newMapping(keyName, RegistryLocal, keyType, typeLocal, keyPath, p))
	return Change{Name: RegistryLocal, Action: Added, To: p, Reason: "local registry added for Golem-internal packages"}
}

// mergeStandardRef adds the standard registry or raises its ref to std.Ref;
// it never lowers a ref and leaves an unparseable one alone.
func mergeStandardRef(regs *yaml.Node, std StandardRegistry) Change {
	e := findStandard(regs)
	if e == nil {
		appendItem(regs, newMapping(keyType, typeStandard, keyRef, std.Ref))
		return Change{Name: RegistryStandard, Action: Added, To: std.Ref, Reason: "standard registry added"}
	}
	if typ := mapString(e, keyType); typ != typeStandard {
		return Change{Name: RegistryStandard, Action: Skipped,
			Reason: fmt.Sprintf("registry named %q has type %q; left untouched", RegistryStandard, typ)}
	}
	ref := mapString(e, keyRef)
	cmp, err := semver.Compare(ref, std.Ref)
	if err != nil {
		return Change{Name: RegistryStandard, Action: Skipped, From: ref,
			Reason: fmt.Sprintf("cannot compare ref %q with %s; left untouched", ref, std.Ref)}
	}
	if cmp >= 0 {
		return Change{Name: RegistryStandard, Action: Untouched, From: ref,
			Reason: fmt.Sprintf("ref %s already at or above %s", ref, std.Ref)}
	}
	refNode := mapValue(e, keyRef)
	refNode.Value, refNode.Tag = std.Ref, tagStr
	return Change{Name: RegistryStandard, Action: Bumped, From: ref, To: std.Ref,
		Reason: fmt.Sprintf("ref %s older than %s -> bumped", ref, std.Ref)}
}
