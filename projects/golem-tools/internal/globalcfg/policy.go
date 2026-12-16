package globalcfg

import (
	"fmt"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// policyStandardRef allows every standard registry ref aqua v2 supports.
const policyStandardRef = `semver(">= 3.0.0")`

// policyHeader heads a policy file created by [MergePolicy].
const policyHeader = "yaml-language-server: $schema=https://raw.githubusercontent.com/aquaproj/aqua/main/json-schema/policy.json\n" +
	"\n" +
	"Created by `gol tools` so aqua accepts the Golem local registry (golem).\n" +
	"It also allows every registry your aqua global config already uses."

// policyRegistryKeys are the registry fields a policy entry may carry, in the
// order they are copied from the global config. The ref is left out on
// purpose: aqua reads a policy ref as an expression, so a bare tag would not
// parse, and omitting it allows any ref.
var policyRegistryKeys = []string{keyName, keyType, keyRepoOwner, keyRepoName, keyPath}

const allowPrefix = "allow "

// MergePolicy merges the standard and Golem registries, and allow entries for
// them, into an existing policy document in place. When policy is nil it
// creates a policy that allows every package of the standard and Golem
// registries and additionally every registry config declares, so introducing a
// policy never blocks the user's existing packages. Local registry paths in a
// policy resolve against the policy file's directory
// (filepath.Dir(paths.Policy)), which may differ from the config's. It returns
// the (possibly new) document; on error nothing is changed.
//
// An existing policy is never widened beyond what Golem installs: the Golem
// registry (Golem-owned) is allowed whole, but when the policy does not
// already allow every standard registry package, only standardPkgs (the
// Golem tools from the standard registry) are allowed, by name.
func MergePolicy(policy, config *Document, paths Paths, standardPkgs []string) (*Document, []Change, error) {
	if policy == nil {
		doc, changes := createPolicy(config, paths)
		return doc, changes, nil
	}
	changes, err := mergeExistingPolicy(policy, paths, standardPkgs)
	if err != nil {
		return nil, nil, err
	}
	return policy, changes, nil
}

func mergeExistingPolicy(policy *Document, paths Paths, standardPkgs []string) ([]Change, error) {
	top := policy.top()
	polDir := filepath.Dir(paths.Policy)
	regs, err := lookupSeq(top, keyRegistries)
	if err != nil {
		return nil, err
	}
	if _, err := lookupSeq(top, keyPackages); err != nil {
		return nil, err
	}
	localPresent, err := hasLocal(regs, polDir, paths.Registry)
	if err != nil {
		return nil, err
	}
	regs = ensureSeq(top, keyRegistries)
	standard := addPolicyStandard(regs)
	pkgs := ensureSeq(top, keyPackages)
	changes := []Change{standard, addLocal(regs, localPresent, polDir, paths.Registry)}
	changes = append(changes, allowStandard(pkgs, standardPkgs)...)
	return append(changes, addAllow(pkgs, RegistryLocal)), nil
}

// allowStandard leaves a policy that allows every standard package alone and
// otherwise allows each named package, any version, on its own.
func allowStandard(pkgs *yaml.Node, names []string) []Change {
	if hasAllow(pkgs, RegistryStandard) {
		return []Change{{Name: allowPrefix + RegistryStandard, Action: Untouched, Reason: reasonPresent}}
	}
	changes := make([]Change, 0, len(names))
	for _, name := range names {
		changes = append(changes, allowPackage(pkgs, name))
	}
	return changes
}

// allowPackage adds an allow entry for one standard registry package unless an
// entry already allows every version of it.
func allowPackage(pkgs *yaml.Node, name string) Change {
	label := allowPrefix + RegistryStandard + " " + name
	for _, e := range mappings(pkgs) {
		reg := mapString(e, keyRegistry)
		if (reg == "" || reg == RegistryStandard) && mapString(e, keyName) == name && mapString(e, keyVersion) == "" {
			return Change{Name: label, Action: Untouched, Reason: reasonPresent}
		}
	}
	appendItem(pkgs, newMapping(keyName, name, keyRegistry, RegistryStandard))
	return Change{Name: label, Action: Added,
		Reason: "the policy restricts the standard registry, so only this Golem tool is allowed"}
}

func addPolicyStandard(regs *yaml.Node) Change {
	if findStandard(regs) != nil {
		return Change{Name: RegistryStandard, Action: Untouched, Reason: reasonPresent}
	}
	appendItem(regs, newMapping(keyType, typeStandard, keyRef, policyStandardRef))
	return Change{Name: RegistryStandard, Action: Added, To: policyStandardRef, Reason: "standard registry allowed"}
}

// hasAllow reports whether an unrestricted allow entry exists for registry.
// A policy package without `registry` belongs to the standard registry.
func hasAllow(pkgs *yaml.Node, registry string) bool {
	for _, e := range mappings(pkgs) {
		reg := mapString(e, keyRegistry)
		if reg == "" {
			reg = RegistryStandard
		}
		if reg == registry && mapString(e, keyName) == "" && mapString(e, keyVersion) == "" {
			return true
		}
	}
	return false
}

func addAllow(pkgs *yaml.Node, registry string) Change {
	name := allowPrefix + registry
	if hasAllow(pkgs, registry) {
		return Change{Name: name, Action: Untouched, Reason: reasonPresent}
	}
	appendItem(pkgs, newMapping(keyRegistry, registry))
	return Change{Name: name, Action: Added, Reason: fmt.Sprintf("every package of registry %s allowed", registry)}
}

// createPolicy builds a new policy allowing standard, Golem and every other
// registry config declares. Relative local registry paths are rebased from the
// config's directory to the policy's, as each resolves against its own file.
func createPolicy(config *Document, paths Paths) (*Document, []Change) {
	doc := newDocument(policyHeader)
	polDir, cfgDir := filepath.Dir(paths.Policy), filepath.Dir(paths.GlobalConfig)
	regs := ensureSeq(doc.top(), keyRegistries)
	pkgs := ensureSeq(doc.top(), keyPackages)
	changes := []Change{addPolicyStandard(regs), addLocal(regs, false, polDir, paths.Registry)}
	allowed := []string{RegistryStandard, RegistryLocal}
	for _, e := range userRegistries(config, cfgDir, polDir) {
		appendItem(regs, e)
		name := mapString(e, keyName)
		changes = append(changes, Change{Name: name, Action: Added, Reason: "registry from the global config allowed"})
		allowed = append(allowed, name)
	}
	for _, name := range allowed {
		changes = append(changes, addAllow(pkgs, name))
	}
	return doc, changes
}

// userRegistries copies the global config's named registries other than the
// standard and Golem ones as policy entries.
func userRegistries(config *Document, cfgDir, polDir string) []*yaml.Node {
	if config == nil {
		return nil
	}
	regs, err := lookupSeq(config.top(), keyRegistries)
	if err != nil {
		return nil
	}
	var out []*yaml.Node
	seen := map[string]bool{RegistryLocal: true, RegistryStandard: true}
	for _, e := range mappings(regs) {
		name := mapString(e, keyName)
		if name == "" || seen[name] || isStandardEntry(e) {
			continue
		}
		seen[name] = true
		out = append(out, copyRegistry(e, cfgDir, polDir))
	}
	return out
}

func copyRegistry(e *yaml.Node, cfgDir, polDir string) *yaml.Node {
	m := newMappingNode()
	local := mapString(e, keyType) == typeLocal
	for _, key := range policyRegistryKeys {
		if v := mapString(e, key); v != "" {
			if local && key == keyPath {
				v = rebasePath(v, cfgDir, polDir)
			}
			appendPair(m, key, newScalar(v))
		}
	}
	return m
}

// rebasePath re-expresses a local registry path declared beside fromDir so it
// resolves to the same file from toDir. Absolute paths stay as they are.
func rebasePath(p, fromDir, toDir string) string {
	if filepath.IsAbs(filepath.FromSlash(p)) {
		return p
	}
	target := resolveIn(fromDir, p)
	rel, err := filepath.Rel(absPath(toDir), target)
	if err != nil {
		return filepath.ToSlash(target)
	}
	return filepath.ToSlash(rel)
}
