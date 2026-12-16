package globalcfg

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/semver"
	"gopkg.in/yaml.v3"
)

// Tool is one manifest package the merge may add to the global config.
type Tool struct {
	// Name is the aqua package name without a version, e.g. "cli/cli".
	Name string
	// Version is the manifest pin, e.g. "v2.65.0" or "jq-1.7.1".
	Version string
	// Registry is the aqua registry name; "" means the standard registry.
	Registry string
	// Min is the minimum acceptable version; "" accepts any version.
	Min string
	// Installable is false for check-only tools (docker), which are never
	// added or bumped.
	Installable bool
}

// Probe is what was found on PATH for one tool.
type Probe struct {
	// Versions are the versions of every copy found on PATH; empty means the
	// tool is missing.
	Versions []string
}

// ConfigResult is the outcome of [MergeConfig].
type ConfigResult struct {
	// Packages holds one change per tool, in input order.
	Packages []Change
	// Registries holds the standard and Golem registry changes.
	Registries []Change
}

// Changed reports whether the merge edited the document.
func (r ConfigResult) Changed() bool { return anyMutation(r.Packages, r.Registries) }

const (
	reasonCheckOnly = "not installable (check-only)"
	reasonAtMin     = "config entry already at or above minimum"
	versionSep      = "@"
)

// MergeConfig merges the manifest tools into an aqua global config document in
// place. probes is keyed by [Tool.Name]. It validates everything before the
// first edit, so on error (including a [*RegistryConflictError]) the document
// is unchanged. The Golem registry path is written relative to the config's
// directory (paths.GlobalConfig). Packages not in tools are never touched.
func MergeConfig(doc *Document, tools []Tool, probes map[string]Probe, std StandardRegistry, paths Paths) (ConfigResult, error) {
	if err := validateInputs(tools, std); err != nil {
		return ConfigResult{}, err
	}
	top := doc.top()
	cfgDir := filepath.Dir(paths.GlobalConfig)
	regs, err := lookupSeq(top, keyRegistries)
	if err != nil {
		return ConfigResult{}, err
	}
	if _, err := lookupSeq(top, keyPackages); err != nil {
		return ConfigResult{}, err
	}
	localPresent, err := hasLocal(regs, cfgDir, paths.Registry)
	if err != nil {
		return ConfigResult{}, err
	}
	regs = ensureSeq(top, keyRegistries)
	standard := mergeStandardRef(regs, std)
	pkgs := ensureSeq(top, keyPackages)
	local := addLocal(regs, localPresent, cfgDir, paths.Registry)
	res := ConfigResult{Registries: []Change{standard, local}}
	for _, t := range tools {
		res.Packages = append(res.Packages, mergeTool(pkgs, t, probes[t.Name]))
	}
	return res, nil
}

func validateInputs(tools []Tool, std StandardRegistry) error {
	if _, err := semver.Compare(std.Ref, std.Ref); err != nil {
		return fmt.Errorf("standard registry ref: %w", err)
	}
	var errs []error
	for _, t := range tools {
		errs = append(errs, validateTool(t))
	}
	return errors.Join(errs...)
}

func validateTool(t Tool) error {
	if strings.TrimSpace(t.Name) == "" || strings.Contains(t.Name, versionSep) {
		return fmt.Errorf("tool name %q: want a package name without a version", t.Name)
	}
	if err := validVersion(t.Min); err != nil {
		return fmt.Errorf("tool %s minimum: %w", t.Name, err)
	}
	if !t.Installable {
		return nil
	}
	if err := validVersion(t.Version); err != nil {
		return fmt.Errorf("tool %s version: %w", t.Name, err)
	}
	return nil
}

func validVersion(v string) error {
	if v == "" {
		return nil
	}
	_, err := semver.Compare(v, v)
	return err
}

// mergeTool decides one tool. A config entry pinned below the minimum is
// bumped to the manifest pin even when a copy at or above the minimum is on
// PATH: rule 4's "never add when PATH satisfies the minimum" guards adding a
// new entry, whereas a too-old pin in the user's own config is explicitly to be
// raised (aqua's shim would otherwise shadow the good PATH copy).
func mergeTool(pkgs *yaml.Node, t Tool, p Probe) Change {
	if !t.Installable {
		return Change{Name: t.Name, Action: Skipped, Reason: reasonCheckOnly}
	}
	if t.Version == "" {
		return Change{Name: t.Name, Action: Skipped, Reason: "no pinned version (gated)"}
	}
	if entries := findPackages(pkgs, t.Name); len(entries) > 0 {
		return reconcileEntries(entries, t)
	}
	return decideAdd(pkgs, t, p)
}

// packageEntry is a config package entry with its version located.
type packageEntry struct {
	node *yaml.Node
	// versionNode holds the version: the name scalar for name@version, the
	// version scalar for the separate field form, or nil.
	versionNode *yaml.Node
	version     string
}

// set rewrites the version in whichever form the entry uses.
func (e packageEntry) set(name, version string) {
	if e.versionNode == mapValue(e.node, keyName) {
		e.versionNode.Value = name + versionSep + version
		e.versionNode.Tag = tagStr
		return
	}
	e.versionNode.Value = version
	e.versionNode.Tag = tagStr
}

// findPackages returns every config entry naming the package, whatever form
// carries its version.
func findPackages(pkgs *yaml.Node, name string) []packageEntry {
	var out []packageEntry
	for _, n := range mappings(pkgs) {
		nameNode := mapValue(n, keyName)
		if nameNode == nil || nameNode.Kind != yaml.ScalarNode {
			continue
		}
		base, ver, hasVer := strings.Cut(nameNode.Value, versionSep)
		if base != name {
			continue
		}
		e := packageEntry{node: n, versionNode: nameNode, version: ver}
		if !hasVer {
			e.versionNode, e.version = mapValue(n, keyVersion), mapString(n, keyVersion)
		}
		out = append(out, e)
	}
	return out
}

// reconcileEntries bumps every entry below the minimum and reports the first
// bump, or the first entry's verdict when nothing was bumped.
func reconcileEntries(entries []packageEntry, t Tool) Change {
	var result Change
	for i, e := range entries {
		c := reconcileEntry(e, t)
		if i == 0 || (c.Action == Bumped && result.Action != Bumped) {
			result = c
		}
	}
	return result
}

func reconcileEntry(e packageEntry, t Tool) Change {
	if e.version == "" || e.versionNode == nil {
		return Change{Name: t.Name, Action: Skipped, Reason: "config entry has no version; left untouched"}
	}
	below, err := belowMin(e.version, t.Min)
	if err != nil {
		return Change{Name: t.Name, Action: Skipped, From: e.version,
			Reason: fmt.Sprintf("cannot compare config version %q; left untouched", e.version)}
	}
	if !below {
		return Change{Name: t.Name, Action: Untouched, From: e.version, Reason: reasonAtMin}
	}
	if cmp, _ := semver.Compare(t.Version, e.version); cmp <= 0 {
		return Change{Name: t.Name, Action: Untouched, From: e.version,
			Reason: fmt.Sprintf("config pin %s below minimum %s but manifest pin %s is not newer", e.version, t.Min, t.Version)}
	}
	e.set(t.Name, t.Version)
	return Change{Name: t.Name, Action: Bumped, From: e.version, To: t.Version,
		Reason: fmt.Sprintf("pinned %s below minimum %s -> bumped to %s", e.version, t.Min, t.Version)}
}

// belowMin reports whether v is below min; an empty min accepts everything.
func belowMin(v, minimum string) (bool, error) {
	if minimum == "" {
		return false, nil
	}
	cmp, err := semver.Compare(v, minimum)
	return cmp < 0, err
}

// decideAdd appends the tool unless some copy on PATH satisfies the minimum.
func decideAdd(pkgs *yaml.Node, t Tool, p Probe) Change {
	for _, v := range p.Versions {
		if below, err := belowMin(v, t.Min); err == nil && !below {
			return Change{Name: t.Name, Action: Untouched, Reason: foundReason(v, t.Min)}
		}
	}
	entry := newMapping(keyName, t.Name+versionSep+t.Version)
	if t.Registry != "" && t.Registry != RegistryStandard {
		appendPair(entry, keyRegistry, newScalar(t.Registry))
	}
	appendItem(pkgs, entry)
	return Change{Name: t.Name, Action: Added, To: t.Version, Reason: addReason(p, t.Min)}
}

func foundReason(v, minimum string) string {
	if minimum == "" {
		return fmt.Sprintf("found %s on PATH", v)
	}
	return fmt.Sprintf("found %s on PATH >= %s", v, minimum)
}

func addReason(p Probe, minimum string) string {
	if len(p.Versions) == 0 {
		return "not found on PATH"
	}
	return fmt.Sprintf("every copy on PATH (%s) is below minimum %s", strings.Join(p.Versions, ", "), minimum)
}
