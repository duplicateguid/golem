package harness

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// ToolchainManifestRelPath is the toolchain manifest's path relative to the
// repository root. Core no longer embeds it: the `tools` plugin and the
// golem-runner image consume it, and guard tests read it from disk.
const ToolchainManifestRelPath = "projects/golem-tools/manifest/aqua.yaml"

// ManifestPackage is one `packages:` entry of the toolchain manifest.
type ManifestPackage struct {
	// Name is the aqua package name without its version, e.g. "helm/helm".
	Name string
	// Version is the pinned version as written, e.g. "v3.16.3" or "jq-1.7.1";
	// "" for an unversioned stub.
	Version string
	// Registry is the registry the package resolves through; "" means aqua's
	// standard registry.
	Registry string
	// Tags are the package's aqua tags: its tier, operations and markers.
	Tags []string
}

// HasTag reports whether the package carries tag.
func (p ManifestPackage) HasTag(tag string) bool {
	return slices.Contains(p.Tags, tag)
}

// ToolchainManifestPath returns the absolute path of the toolchain manifest, or
// fails the test when the repository root cannot be found.
func ToolchainManifestPath(tb testing.TB) string {
	tb.Helper()
	return filepath.Join(RepoRoot(tb), filepath.FromSlash(ToolchainManifestRelPath))
}

// ToolchainManifestPackages parses the toolchain manifest's packages, or fails
// the test.
func ToolchainManifestPackages(tb testing.TB) []ManifestPackage {
	tb.Helper()

	path := ToolchainManifestPath(tb)
	data, err := os.ReadFile(path) //nolint:gosec // path derived from the repo root
	if err != nil {
		tb.Fatalf("reading the toolchain manifest: %v", err)
	}
	pkgs, err := ParseToolchainManifest(data)
	if err != nil {
		tb.Fatalf("%s: %v", ToolchainManifestRelPath, err)
	}
	return pkgs
}

// ToolchainManifestPin returns the version the toolchain manifest pins for the
// aqua package name, e.g. "v3.16.3" for "helm/helm", or fails the test. The pin
// is READ, never restated: a second copy of a pin inside a test is the drift the
// test exists to catch, relocated.
func ToolchainManifestPin(tb testing.TB, name string) string {
	tb.Helper()

	pkg, ok := FindToolchainManifestPackage(ToolchainManifestPackages(tb), name)
	if !ok || pkg.Version == "" {
		tb.Fatalf("no pinned %s package in %s", name, ToolchainManifestRelPath)
	}
	return pkg.Version
}

// FindToolchainManifestPackage returns the package named name (without version).
func FindToolchainManifestPackage(pkgs []ManifestPackage, name string) (ManifestPackage, bool) {
	for _, p := range pkgs {
		if p.Name == name {
			return p, true
		}
	}
	return ManifestPackage{}, false
}

// errToolchainManifestEmpty reports a manifest that declares nothing, which a guard
// would otherwise accept vacuously.
var errToolchainManifestEmpty = errors.New("the toolchain manifest declares no packages")

// ParseToolchainManifest parses an aqua.yaml into its packages. It fails on
// malformed YAML, an empty package list, or an entry with no name, so a guard
// can never pass by reading nothing.
func ParseToolchainManifest(data []byte) ([]ManifestPackage, error) {
	var doc struct {
		Packages []struct {
			Name     string   `yaml:"name"`
			Registry string   `yaml:"registry"`
			Tags     []string `yaml:"tags"`
		} `yaml:"packages"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parsing the toolchain manifest: %w", err)
	}
	if len(doc.Packages) == 0 {
		return nil, errToolchainManifestEmpty
	}
	pkgs := make([]ManifestPackage, 0, len(doc.Packages))
	for i, raw := range doc.Packages {
		name, version, _ := strings.Cut(strings.TrimSpace(raw.Name), "@")
		if name == "" {
			return nil, fmt.Errorf("package #%d has no name", i+1)
		}
		pkgs = append(pkgs, ManifestPackage{Name: name, Version: version, Registry: raw.Registry, Tags: raw.Tags})
	}
	return pkgs, nil
}
