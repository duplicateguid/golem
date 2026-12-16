// Package toolreq is core's table of the external tools Golem requires, each
// with the MINIMUM version this CLI supports. There is no upper
// bound: a newer tool is never flagged.
//
// Only the tools core itself cannot work without are listed. Tools that some
// commands need (docker, helm, kubectl, gh, hauler) are not checked up front:
// the failing call reports them (internal/toolexec).
//
// Core does not install tools and does not pin them. The exact pins live in the
// toolchain manifest that the `tools` plugin and the golem-runner image
// consume (projects/golem-tools/manifest/aqua.yaml); a repo-level guard
// (tests/integration/guard_toolchain_manifest_ranges_test.go) keeps every
// required-tier pin at or above the minimum declared here and keeps the two
// binary sets identical.
//
// The table is data, not YAML: it is what this build's probes and hints are
// written against, so it is compiled in with them.
package toolreq

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// Requirement is one required tool and the minimum version this CLI supports.
type Requirement struct {
	// Binary is the executable looked up on PATH, e.g. "syft".
	Binary string
	// Operations are the units of Golem work the tool is needed for.
	// Every requirement declares at least one.
	Operations []Operation
	// Min is the lowest supported version, inclusive, without a leading "v",
	// e.g. "3.40.0". It is also the version the manual install hint downloads,
	// so the hint is deterministic and always supported. It is the only bound:
	// every newer version is supported.
	Min string
	// Repo is the upstream GitHub repository, "owner/name".
	Repo string
	// TagFormat renders a version into the upstream release tag, e.g. "v%s".
	TagFormat string
	// AssetPattern is a text/template for the release archive to download with
	// `gh release download`. See [assetData] for the fields it can use.
	AssetPattern string
	// Private reports whether the upstream repository is private, so a manual
	// download needs a GitHub token with access to it.
	Private bool
}

// requirements is the authoritative table. syft and grype
// stay coupled through their Mins.
var requirements = []Requirement{
	{
		Binary: "task", Operations: []Operation{OpBuild, OpTest, OpDeploy, OpPublish},
		Min: "3.40.0", Repo: "go-task/task", TagFormat: tagV,
		AssetPattern: "task_{{.OS}}_{{.Arch}}.tar.gz",
	},
	{
		Binary: "syft", Operations: []Operation{OpSBOM},
		Min: "1.46.0", Repo: "anchore/syft", TagFormat: tagV,
		AssetPattern: "syft_{{.Version}}_{{.OS}}_{{.Arch}}.tar.gz",
	},
	{
		Binary: "grype", Operations: []Operation{OpScan},
		Min: "0.115.0", Repo: "anchore/grype", TagFormat: tagV,
		AssetPattern: "grype_{{.Version}}_{{.OS}}_{{.Arch}}.tar.gz",
	},
	{
		// Min is 1.2.0, the first release without background auto-update,
		// which silently replaced aqua's pinned copy in 1.1.x. The
		// repo-version JSON contract's major is checked separately, by
		// MintakaSkewCheck.
		Binary: "mintaka", Operations: []Operation{OpVersion},
		Min: "1.2.0", Repo: "duplicateguid/mintaka", TagFormat: tagV,
		AssetPattern: "mintaka_{{.Version}}_{{.OS}}_{{.Arch}}.tar.gz",
		Private:      true,
	},
}

// tagV is the TagFormat of every tool tagged "v<version>".
const tagV = "v%s"

// All returns every requirement in table order. The result is a fresh slice
// the caller may modify.
func All() []Requirement {
	return append([]Requirement(nil), requirements...)
}

// Lookup returns the requirement for binary.
func Lookup(binary string) (Requirement, bool) {
	for _, r := range requirements {
		if r.Binary == binary {
			return r, true
		}
	}
	return Requirement{}, false
}

// For returns the requirements needed by at least one of ops, in table order.
// An empty ops returns every requirement: a caller that declares no operation
// scope is checked against everything, so the fallback can only over-check.
func For(ops []Operation) []Requirement {
	all := All()
	if len(ops) == 0 {
		return all
	}
	out := make([]Requirement, 0, len(all))
	for _, r := range all {
		if r.RequiredBy(ops) {
			out = append(out, r)
		}
	}
	return out
}

// Requires reports whether any requirement for binary is needed by ops, with
// the same empty-means-everything rule as [For]. It lets a caller gate a
// tool-specific check (mintaka skew) on the same scoping.
func Requires(ops []Operation, binary string) bool {
	for _, r := range For(ops) {
		if r.Binary == binary {
			return true
		}
	}
	return false
}

// RequiredBy reports whether the requirement is needed for any of ops.
func (r Requirement) RequiredBy(ops []Operation) bool {
	for _, want := range ops {
		for _, have := range r.Operations {
			if have == want {
				return true
			}
		}
	}
	return false
}

// Range renders the supported range, ">=<Min>". There is no upper bound.
func (r Requirement) Range() string {
	return ">=" + r.Min
}

// Satisfies reports whether found (any form [Normalize] accepts) is at or
// above Min. It errors when found is not a version, so an unparseable
// observation is never mistaken for a supported one.
//
// A pre-release of Min (1.2.0-rc1 against ">=1.2.0") is BELOW Min, as strict
// SemVer orders it.
func (r Requirement) Satisfies(found string) (bool, error) {
	lo, err := Compare(found, r.Min)
	if err != nil {
		return false, err
	}
	return lo >= 0, nil
}

// Tag renders version into the upstream release tag.
func (r Requirement) Tag(version string) string {
	return fmt.Sprintf(r.TagFormat, version)
}

// Digest identifies the table this build checks against. The preflight
// success stamp records it, so a stamp earned against one set of minimums never
// satisfies a build with another. The digest no longer carries an upper bound,
// so every stamp written when ranges were capped is re-keyed and re-earned.
func Digest() string {
	h := sha256.New()
	for _, r := range All() {
		ops := make([]string, 0, len(r.Operations))
		for _, op := range r.Operations {
			ops = append(ops, op.String())
		}
		_, _ = fmt.Fprintf(h, "%s|%s|%s\n", r.Binary, strings.Join(ops, ","), r.Min)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}
