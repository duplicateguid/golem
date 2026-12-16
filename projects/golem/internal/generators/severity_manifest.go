package generators

import (
	"bytes"
	// embed is imported for its side effect only: it enables the //go:embed
	// directive on embeddedSeverityManifest, which compiles
	// severity_manifest.yaml into the binary.
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// This file defines the embedded severity manifest: the typed classification
// foundation for F5's apply/preview split. It answers a single question for the
// update engine — when a golem-managed section (or generated-file kind) has
// drifted from the current template, is that change MANDATORY or SUGGESTED?
//
//   - SeverityMandatory changes are applied silently and verbatim by
//     `gol update`. The user is not prompted.
//   - SeveritySuggested changes are offered in the accept/decline diff TUI by
//     `gol update`. The user reviews each one.
//
// The classification data lives in severity_manifest.yaml, embedded into the
// binary with go:embed. Consumers load the embedded manifest via
// DefaultSeverityManifest and resolve a severity with Manifest.Classify (keyed
// by managed-section Name, see section_markers.go) or Manifest.ClassifyKind
// (keyed by RenderedFile.Kind, see render_plan.go).
//
// This is the stable contract handed to the apply and rendering layers; changing the meaning of
// SeverityMandatory / SeveritySuggested, the default policy, or the Classify
// signatures is a breaking change to both.

// severityManifestSchema is the only manifest schema version this build
// understands. LoadSeverityManifest rejects any other value with a clear error
// so a forward-incompatible manifest fails loudly rather than silently.
const severityManifestSchema = 1

// Severity classifies how the F5 update engine applies a drifting managed
// change. It is a typed enum; every switch over a Severity MUST be exhaustive
// (handle both constants plus a default).
type Severity int

const (
	// SeverityMandatory marks a change that `gol update` applies silently
	// and verbatim, without prompting the user. Reserve it for changes
	// that are unsafe to skip: security fixes, deprecated action/image bumps,
	// runner-image fixes, and secret-name migrations.
	SeverityMandatory Severity = iota
	// SeveritySuggested marks a change that `gol update` offers in the
	// accept/decline diff TUI; the user chooses whether to adopt it.
	// Use it for performance improvements, new compliance steps, and best
	// practices. It is also the default policy for unclassified drift (see
	// Manifest.DefaultSeverity).
	SeveritySuggested
)

// String returns the lowercase manifest token for the severity ("mandatory" or
// "suggested"), matching the values accepted by ParseSeverity. Unknown values
// render as "unknown".
func (s Severity) String() string {
	switch s {
	case SeverityMandatory:
		return "mandatory"
	case SeveritySuggested:
		return "suggested"
	default:
		return "unknown"
	}
}

// ParseSeverity maps a manifest token ("mandatory" or "suggested",
// case-insensitive) to its Severity. Any other value yields an error and
// SeveritySuggested (the safe fallback that never applies silently).
func ParseSeverity(s string) (Severity, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "mandatory":
		return SeverityMandatory, nil
	case "suggested":
		return SeveritySuggested, nil
	default:
		return SeveritySuggested, fmt.Errorf("invalid severity %q (want \"mandatory\" or \"suggested\")", s)
	}
}

// Change is one classified template change. It applies to every managed section
// named in Sections and every RenderedFile kind named in Kinds, for any file
// stamped at a version older than Since.
type Change struct {
	// ID is a unique, stable identifier for the change (e.g. "pin-checkout-sha").
	ID string
	// Severity is how the update engine applies the change.
	Severity Severity
	// Since is the golem release the change first shipped in, in
	// major.minor.patch form (e.g. "5.1.0"). An empty or unparseable Since is
	// treated as "always applicable".
	Since string
	// Reason is a human-readable justification surfaced to users and reviewers.
	Reason string
	// Sections lists the managed-section Names (from the `golem:generated`
	// begin marker) the change affects.
	Sections []string
	// Kinds lists the RenderedFile Kind values (see render_plan.go) the change
	// affects.
	Kinds []string
}

// Manifest is the loaded, validated severity manifest: the in-memory form of
// severity_manifest.yaml. It is safe for concurrent reads.
type Manifest struct {
	// Schema is the manifest schema version (always severityManifestSchema for
	// a successfully loaded manifest).
	Schema int
	// DefaultSeverity is the policy applied to a drifting section/kind that has
	// no matching Change. It is authored in the manifest (default_severity) and
	// is SeveritySuggested by default, so unclassified drift is surfaced for
	// review rather than silently overwritten.
	DefaultSeverity Severity
	// Changes are the classified changes, in authored order.
	Changes []Change
}

// Classify resolves the Severity for a managed section named section that has
// drifted, given the version fromVersion stamped in the on-disk file's begin
// marker. Resolution rules:
//
//   - Only changes whose Since is newer than fromVersion are considered (a file
//     already at or past a change's Since has nothing pending for it). An empty
//     or unparseable fromVersion is treated conservatively as "everything is
//     pending".
//   - If any pending change for the section is SeverityMandatory, the result is
//     SeverityMandatory (mandatory wins, so apply forces the update).
//   - Otherwise, if any pending change is SeveritySuggested, the result is
//     SeveritySuggested.
//   - If no pending change targets the section, the result is DefaultSeverity.
func (m *Manifest) Classify(section, fromVersion string) Severity {
	return m.resolve(fromVersion, func(c Change) bool {
		return slices.Contains(c.Sections, section)
	})
}

// ClassifyKind resolves the Severity for a RenderedFile whose Kind is kind and
// whose on-disk file is stamped at fromVersion. It follows the same rules as
// Classify but matches changes by Kind rather than section Name.
func (m *Manifest) ClassifyKind(kind, fromVersion string) Severity {
	return m.resolve(fromVersion, func(c Change) bool {
		return slices.Contains(c.Kinds, kind)
	})
}

// resolve applies the shared classification rules over the changes selected by
// matches, gated by fromVersion. Mandatory wins; a suggested-only match yields
// suggested; no match yields DefaultSeverity.
func (m *Manifest) resolve(fromVersion string, matches func(Change) bool) Severity {
	matched := false
	for _, c := range m.Changes {
		if !matches(c) || !changeApplies(c.Since, fromVersion) {
			continue
		}
		if c.Severity == SeverityMandatory {
			return SeverityMandatory
		}
		matched = true
	}
	if matched {
		return SeveritySuggested
	}
	return m.DefaultSeverity
}

// changeApplies reports whether a change released in version since is still
// pending for a file stamped at fromVersion, i.e. since is strictly newer than
// fromVersion. Unparseable versions are treated conservatively as applicable.
func changeApplies(since, fromVersion string) bool {
	s, okS := parseSemver(since)
	f, okF := parseSemver(fromVersion)
	if !okS || !okF {
		return true
	}
	return compareSemver(s, f) > 0
}

// semver is a parsed major.minor.patch version, ignoring any pre-release or
// build metadata.
type semver struct {
	major, minor, patch int
}

// parseSemver parses a major.minor.patch string, tolerating a leading "v" and
// any "-"/"+"/space-delimited suffix. It reports false when the core version is
// not three non-negative integers.
func parseSemver(v string) (semver, bool) {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+ "); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	patch, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || major < 0 || minor < 0 || patch < 0 {
		return semver{}, false
	}
	return semver{major: major, minor: minor, patch: patch}, true
}

// compareSemver returns a negative, zero, or positive value when a is
// respectively older than, equal to, or newer than b.
func compareSemver(a, b semver) int {
	if a.major != b.major {
		return a.major - b.major
	}
	if a.minor != b.minor {
		return a.minor - b.minor
	}
	return a.patch - b.patch
}

//go:embed severity_manifest.yaml
var embeddedSeverityManifest []byte

var (
	defaultManifestOnce sync.Once
	defaultManifest     *Manifest
	defaultManifestErr  error
)

// DefaultSeverityManifest returns the manifest embedded in the binary
// (severity_manifest.yaml), parsed once and cached. It is the entry point for
// callers get the authoritative classification without touching the
// filesystem. The error is non-nil only if the embedded manifest is malformed,
// which is a build-time authoring bug.
func DefaultSeverityManifest() (*Manifest, error) {
	defaultManifestOnce.Do(func() {
		defaultManifest, defaultManifestErr = LoadSeverityManifest(embeddedSeverityManifest)
	})
	return defaultManifest, defaultManifestErr
}

// LoadSeverityManifest parses and validates a severity manifest from YAML. It
// tolerates any well-formed manifest and returns a clear, wrapped error for a
// malformed one: invalid YAML, an unknown field, an unsupported schema, an
// invalid severity token, a duplicate change id, or a change that targets
// neither a section nor a kind.
func LoadSeverityManifest(data []byte) (*Manifest, error) {
	var raw rawManifest
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("severity manifest: parse: %w", err)
	}
	return raw.build()
}

// rawManifest mirrors the on-disk YAML shape; severity tokens are decoded as
// strings and validated in build.
type rawManifest struct {
	Schema          int         `yaml:"schema"`
	DefaultSeverity string      `yaml:"default_severity"`
	Changes         []rawChange `yaml:"changes"`
}

// rawChange mirrors one on-disk change entry.
type rawChange struct {
	ID       string   `yaml:"id"`
	Severity string   `yaml:"severity"`
	Since    string   `yaml:"since"`
	Reason   string   `yaml:"reason"`
	Sections []string `yaml:"sections"`
	Kinds    []string `yaml:"kinds"`
}

// build validates the raw manifest and converts it into a typed Manifest.
func (r rawManifest) build() (*Manifest, error) {
	if r.Schema != severityManifestSchema {
		return nil, fmt.Errorf("severity manifest: unsupported schema %d (want %d)", r.Schema, severityManifestSchema)
	}
	def, err := ParseSeverity(r.DefaultSeverity)
	if err != nil {
		return nil, fmt.Errorf("severity manifest: default_severity: %w", err)
	}
	changes := make([]Change, 0, len(r.Changes))
	seen := make(map[string]bool, len(r.Changes))
	for _, rc := range r.Changes {
		c, err := rc.build(seen)
		if err != nil {
			return nil, err
		}
		changes = append(changes, c)
	}
	return &Manifest{Schema: r.Schema, DefaultSeverity: def, Changes: changes}, nil
}

// build validates a single raw change (recording its id in seen) and converts
// it into a typed Change.
func (rc rawChange) build(seen map[string]bool) (Change, error) {
	if strings.TrimSpace(rc.ID) == "" {
		return Change{}, errors.New("severity manifest: change with empty id")
	}
	if seen[rc.ID] {
		return Change{}, fmt.Errorf("severity manifest: duplicate change id %q", rc.ID)
	}
	seen[rc.ID] = true
	sev, err := ParseSeverity(rc.Severity)
	if err != nil {
		return Change{}, fmt.Errorf("severity manifest: change %q: %w", rc.ID, err)
	}
	if len(rc.Sections) == 0 && len(rc.Kinds) == 0 {
		return Change{}, fmt.Errorf("severity manifest: change %q: must target at least one section or kind", rc.ID)
	}
	return Change{
		ID:       rc.ID,
		Severity: sev,
		Since:    rc.Since,
		Reason:   rc.Reason,
		Sections: rc.Sections,
		Kinds:    rc.Kinds,
	}, nil
}
