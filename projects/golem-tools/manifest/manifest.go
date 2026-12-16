// Package manifest embeds the Golem toolchain manifest (aqua.yaml,
// registry.yaml, aqua-policy.yaml and aqua-version.txt in this directory) and
// parses it into the packages the `tools` plugin installs from.
//
// The data files are shared with the golem-runner image and CI scripts; see
// README.md. This package lives beside them because go:embed cannot reach a
// parent directory.
package manifest

import (
	_ "embed" // enables the go:embed directives below
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// File names of the embedded data. aqua.yaml and aqua-policy.yaml name the
// registry by a path relative to themselves, so consumers that install them
// (the runner image, CI) keep all three in one directory.
const (
	AquaFile     = "aqua.yaml"
	RegistryFile = "registry.yaml"
	PolicyFile   = "aqua-policy.yaml"
)

//go:embed aqua.yaml
var aquaYAML []byte

//go:embed registry.yaml
var registryYAML []byte

//go:embed aqua-policy.yaml
var policyYAML []byte

//go:embed aqua-version.txt
var aquaVersionTxt string

// aquaMinVersionTxt is the oldest aqua the plugin accepts on a user's machine.
//
// v2.47.0 is the first aqua that can install every package this manifest pins
// from its standard registry ref, and nothing it needs is newer:
//
//   - `cosign.bundle` checksum verification (aquaproj/aqua#3711, v2.47.0) is used
//     by the anchore/syft and mikefarah/yq entries of the pinned standard
//     registry; an older aqua ignores the field and cannot verify them.
//   - `github_artifact_attestations.signer_workflow` (aquaproj/aqua#3593,
//     v2.45.0; aqua-registry v4.340.1 and v4.343.0 "require aqua v2.45.0 or
//     later") is used by the cli/cli and jqlang/jq entries.
//   - Standard registry v4 requires aqua >= v2.4.2 (aqua-registry v4.0.0).
//   - Policy-as-Code with AQUA_POLICY_CONFIG and local registries in a policy
//     (v1.24.0, deny-by-default since v2.0.0), `aqua -c <file> install` and
//     local registries are all older.
//
// The settings file (~/.config/aquaproj-aqua/config.yaml, v2.64.0) and
// `aqua install <names>` (v2.64.0) are deliberately not relied on. A standard
// registry ref bump can start using a newer registry feature: re-check this
// floor against the aqua-registry release notes when bumping the ref.
// manifest_test.go guards aqua-version.txt >= this floor.
//
//go:embed aqua-min-version.txt
var aquaMinVersionTxt string

// Tier is the tier tag a package carries: whether core's preflight checks the
// tool.
type Tier int

// The tiers.
const (
	// TierRequired is every tool core's preflight checks.
	TierRequired Tier = iota
	// TierOptional is every tool the plugin installs that core does not check:
	// core reports it missing only when a command runs it.
	TierOptional
)

// Tiers lists every tier.
var Tiers = []Tier{TierRequired, TierOptional}

// String returns the tier's tag.
func (t Tier) String() string {
	switch t {
	case TierRequired:
		return "required"
	case TierOptional:
		return "optional"
	default:
		return fmt.Sprintf("tier(%d)", int(t))
	}
}

// ParseTier maps a tag onto a tier.
func ParseTier(tag string) (Tier, bool) {
	for _, t := range Tiers {
		if t.String() == tag {
			return t, true
		}
	}
	return 0, false
}

// PrivateTag marks a package whose download needs a GitHub token.
const PrivateTag = "private"

// externalPackages are the manifest packages the plugin only checks and never
// installs. docker stays in aqua.yaml because the runner image bakes the CLI and
// `gol tools` reports on it, but golem never installs it: a
// static CLI beside a system Docker daemon or Desktop is wrong in principle.
var externalPackages = map[string]bool{
	"docker/cli": true,
}

// MintakaRepo is the GitHub repository ("owner/name") mintaka is released
// from. registry.yaml is consumed as a plain file by the runner image and CI, so
// it spells the repository out; manifest_test.go keeps it equal to this.
const MintakaRepo = "duplicateguid/mintaka"

// ExternalInstallHint is what to tell a user whose check-only tool (docker) is
// missing or too old: golem never installs it.
const ExternalInstallHint = "install Docker Engine or Docker Desktop: https://docs.docker.com/engine/install/"

// CheckOnly reports whether name (a binary or package name) is a manifest
// package the plugin only checks.
func (m Manifest) CheckOnly(name string) bool {
	p, ok := m.Lookup(name)
	return ok && !p.Gated() && !p.Installable
}

// binaryOverrides maps the aqua packages whose primary command is not the last
// segment of the package name. It mirrors core's range guard
// (tests/integration/guard_toolchain_manifest_ranges_test.go).
var binaryOverrides = map[string]string{
	"docker/cli": "docker",
	"cli/cli":    "gh",
}

// Package is one manifest entry.
type Package struct {
	// Name is the aqua package name without the version, e.g. "cli/cli".
	Name string
	// Version is the pin as written, e.g. "v2.65.0" or "jq-1.7.1"; "" for a
	// gated stub.
	Version string
	// Registry is the aqua registry name; "" means the standard registry.
	Registry string
	// Tier is the package's tier tag.
	Tier Tier
	// Installable is false for a package the plugin only checks (docker).
	Installable bool
	// Tags are all of the package's tags, tier included.
	Tags []string
	// Binary is the package's primary command, e.g. "gh".
	Binary string
}

// Gated reports whether the package is a stub with no pinned version.
func (p Package) Gated() bool { return p.Version == "" }

// Private reports whether installing the package needs a GitHub token.
func (p Package) Private() bool { return slices.Contains(p.Tags, PrivateTag) }

// Ref is the aqua package reference, "name@version", or the bare name of a
// gated stub.
func (p Package) Ref() string {
	if p.Gated() {
		return p.Name
	}
	return p.Name + "@" + p.Version
}

// Manifest is the parsed toolchain manifest.
type Manifest struct {
	// Packages are in file order.
	Packages []Package
	// Registries are the aqua.yaml registries, kept verbatim.
	Registries []map[string]any
	// AquaVersion is the aqua release that installs the manifest, "vX.Y.Z".
	AquaVersion string
	// AquaMinVersion is the oldest aqua accepted on a user's machine,
	// "vX.Y.Z"; an older one must be updated with `aqua update-aqua`.
	AquaMinVersion string
}

// Load parses the embedded manifest.
func Load() (Manifest, error) {
	m, err := Parse(aquaYAML, aquaVersionTxt)
	if err != nil {
		return Manifest{}, err
	}
	m.AquaMinVersion = strings.TrimSpace(aquaMinVersionTxt)
	if m.AquaMinVersion == "" {
		return Manifest{}, errors.New("aqua-min-version.txt is empty")
	}
	return m, nil
}

// StandardRef is the ref of the manifest's standard registry, "" when it
// declares none.
func (m Manifest) StandardRef() string {
	for _, r := range m.Registries {
		if r["type"] == "standard" && r["name"] == nil {
			if ref, ok := r["ref"].(string); ok {
				return ref
			}
		}
	}
	return ""
}

// Files returns the embedded config files keyed by file name. The plugin
// writes the registry beside the user's aqua global config.
func Files() map[string][]byte {
	return map[string][]byte{
		AquaFile:     slices.Clone(aquaYAML),
		RegistryFile: slices.Clone(registryYAML),
		PolicyFile:   slices.Clone(policyYAML),
	}
}

type rawManifest struct {
	Registries []map[string]any `yaml:"registries"`
	Packages   []rawPackage     `yaml:"packages"`
}

type rawPackage struct {
	Name     string   `yaml:"name"`
	Registry string   `yaml:"registry"`
	Tags     []string `yaml:"tags"`
}

// Parse parses an aqua.yaml and the aqua-version.txt content. Every package
// must carry exactly one tier tag, and two packages may not share a binary.
func Parse(aqua []byte, aquaVersion string) (Manifest, error) {
	var raw rawManifest
	if err := yaml.Unmarshal(aqua, &raw); err != nil {
		return Manifest{}, fmt.Errorf("parse %s: %w", AquaFile, err)
	}
	m := Manifest{Registries: raw.Registries, AquaVersion: strings.TrimSpace(aquaVersion)}
	if m.AquaVersion == "" {
		return Manifest{}, errors.New("aqua-version.txt is empty")
	}
	seen := map[string]string{}
	for _, rp := range raw.Packages {
		p, err := parsePackage(rp)
		if err != nil {
			return Manifest{}, err
		}
		if prev, dup := seen[p.Binary]; dup {
			return Manifest{}, fmt.Errorf("%s: %s and %s both install %q", AquaFile, prev, p.Name, p.Binary)
		}
		seen[p.Binary] = p.Name
		m.Packages = append(m.Packages, p)
	}
	return m, nil
}

func parsePackage(rp rawPackage) (Package, error) {
	if strings.TrimSpace(rp.Name) == "" {
		return Package{}, fmt.Errorf("%s: a package has no name", AquaFile)
	}
	name, version, _ := strings.Cut(rp.Name, "@")
	tier, err := packageTier(name, rp.Tags)
	if err != nil {
		return Package{}, err
	}
	return Package{
		Name:        name,
		Version:     version,
		Registry:    rp.Registry,
		Tier:        tier,
		Installable: version != "" && !externalPackages[name],
		Tags:        slices.Clone(rp.Tags),
		Binary:      binaryOf(name),
	}, nil
}

func packageTier(name string, tags []string) (Tier, error) {
	var tiers []Tier
	for _, tag := range tags {
		if t, ok := ParseTier(tag); ok {
			tiers = append(tiers, t)
		}
	}
	if len(tiers) != 1 {
		return 0, fmt.Errorf("%s: package %s must carry exactly one tier tag (required or optional), has %d",
			AquaFile, name, len(tiers))
	}
	return tiers[0], nil
}

func binaryOf(name string) string {
	if bin, ok := binaryOverrides[name]; ok {
		return bin
	}
	return path.Base(name)
}

// Lookup finds a package by binary ("gh") or package name ("cli/cli").
func (m Manifest) Lookup(name string) (Package, bool) {
	for _, p := range m.Packages {
		if p.Binary == name || p.Name == name {
			return p, true
		}
	}
	return Package{}, false
}

// InTier returns the packages of tier t, in file order.
func (m Manifest) InTier(t Tier) []Package {
	var out []Package
	for _, p := range m.Packages {
		if p.Tier == t {
			out = append(out, p)
		}
	}
	return out
}

// Installable returns the packages the plugin installs, in file order.
func (m Manifest) Installable() []Package {
	var out []Package
	for _, p := range m.Packages {
		if p.Installable {
			out = append(out, p)
		}
	}
	return out
}
