//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

// Core no longer embeds the toolchain manifest. It declares, per tool,
// the MINIMUM version it supports (internal/preflight/toolreq; there is no
// upper bound), while the exact pins golem-runner bakes and CI installs live
// in toolchain/aqua.yaml.
// Nothing compiles the two together, so this guard is the connection: every
// required-tier (`required`-tagged) pin must be at or above core's minimum, the
// required binary set must be identical to core's, and each tool must be
// required for the same operations in both. A pin below core's minimum
// would otherwise ship an image whose own preflight fails, and a tool added to
// one side only would be required but never checked, or checked but never
// required. `optional` packages are not core's concern, so they must not claim
// one of its operations.

// toolchainManifestCoreFile names core's requirement table in failure messages.
const toolchainManifestCoreFile = "projects/golem/internal/preflight/toolreq/toolreq.go"

// toolchainManifestRequiredTag is the manifest's required-tier tag (renamed
// from `mandatory` by the tools plugin).
const toolchainManifestRequiredTag = "required"

// toolchainManifestOptionalTag is the tier of the tools core does not check.
const toolchainManifestOptionalTag = "optional"

// toolchainManifestPrivateTag marks a package that needs a token to install.
const toolchainManifestPrivateTag = "private"

// toolchainManifestMarkerTags are tags that are neither a tier nor an operation.
var toolchainManifestMarkerTags = []string{toolchainManifestRequiredTag, toolchainManifestOptionalTag, toolchainManifestPrivateTag}

// toolchainManifestBinaryOverrides maps the aqua packages whose binary is not
// the last segment of the package name.
var toolchainManifestBinaryOverrides = map[string]string{
	"docker/cli": "docker",
	"cli/cli":    "gh",
}

// toolchainManifestBinary returns the binary an aqua package installs.
func toolchainManifestBinary(pkgName string) string {
	if bin, ok := toolchainManifestBinaryOverrides[pkgName]; ok {
		return bin
	}
	return path.Base(pkgName)
}

// toolchainManifestRequired indexes the required-tier packages by binary, and
// reports any binary that two required packages install.
func toolchainManifestRequired(pkgs []harness.ManifestPackage) (map[string]harness.ManifestPackage, []string) {
	required := map[string]harness.ManifestPackage{}
	var findings []string
	for _, pkg := range pkgs {
		if !pkg.HasTag(toolchainManifestRequiredTag) {
			continue
		}
		bin := toolchainManifestBinary(pkg.Name)
		if prev, dup := required[bin]; dup {
			findings = append(findings, fmt.Sprintf("%s: both %s and %s install %q in the required tier",
				harness.ToolchainManifestRelPath, prev.Name, pkg.Name, bin))
			continue
		}
		required[bin] = pkg
	}
	return required, findings
}

// toolchainManifestSetFindings reports binaries that only one side requires.
func toolchainManifestSetFindings(required map[string]harness.ManifestPackage, reqs []toolreq.Requirement) []string {
	core := map[string]bool{}
	var findings []string
	for _, r := range reqs {
		core[r.Binary] = true
		if _, ok := required[r.Binary]; !ok {
			findings = append(findings, fmt.Sprintf("%s requires %s (%s), but %s has no %q-tagged package installing it: "+
				"the runner image would not bake a tool core checks for",
				toolchainManifestCoreFile, r.Binary, r.Range(), harness.ToolchainManifestRelPath, toolchainManifestRequiredTag))
		}
	}
	for bin, pkg := range required {
		if !core[bin] {
			findings = append(findings, fmt.Sprintf("%s tags %s (binary %q) %q, but %s declares no requirement for it: "+
				"a required tool core never checks — add it to toolreq or remove it from the manifest",
				harness.ToolchainManifestRelPath, pkg.Name, bin, toolchainManifestRequiredTag, toolchainManifestCoreFile))
		}
	}
	sort.Strings(findings)
	return findings
}

// toolchainManifestPinFinding reports a pin below the requirement's minimum, or
// "" when it is at or above it.
func toolchainManifestPinFinding(r toolreq.Requirement, pkg harness.ManifestPackage) string {
	ok, err := r.Satisfies(pkg.Version)
	switch {
	case err != nil:
		return fmt.Sprintf("%s pins %s@%s, which is not a version core can compare against %s's %s: %v",
			harness.ToolchainManifestRelPath, pkg.Name, pkg.Version, toolchainManifestCoreFile, r.Range(), err)
	case !ok:
		return fmt.Sprintf("%s pins %s@%s, below the minimum %s declares for %s (%s): "+
			"an image baked from this pin would fail its own preflight. Raise the pin to the minimum or above, "+
			"or lower the minimum in the same change",
			harness.ToolchainManifestRelPath, pkg.Name, pkg.Version, toolchainManifestCoreFile, r.Binary, r.Range())
	default:
		return ""
	}
}

// toolchainManifestOperationTags returns a package's operation tags, sorted:
// every tag that is not a tier or marker.
func toolchainManifestOperationTags(pkg harness.ManifestPackage) []string {
	var ops []string
	for _, tag := range pkg.Tags {
		if !slices.Contains(toolchainManifestMarkerTags, tag) {
			ops = append(ops, tag)
		}
	}
	sort.Strings(ops)
	return ops
}

// toolchainManifestOpsFinding reports a package whose operation tags differ
// from the requirement's operations, or "" when they agree.
func toolchainManifestOpsFinding(r toolreq.Requirement, pkg harness.ManifestPackage) string {
	want := make([]string, 0, len(r.Operations))
	for _, op := range r.Operations {
		want = append(want, op.String())
	}
	sort.Strings(want)
	got := toolchainManifestOperationTags(pkg)
	if slices.Equal(got, want) {
		return ""
	}
	return fmt.Sprintf("%s tags %s with operations %v, but %s requires %s for %v: "+
		"the two must scope the tool to the same commands",
		harness.ToolchainManifestRelPath, pkg.Name, got, toolchainManifestCoreFile, r.Binary, want)
}

// toolchainManifestOptionalFindings reports optional packages scoped to one of
// core's operations. A tag that names none (helm's `charts` selector) is fine.
func toolchainManifestOptionalFindings(pkgs []harness.ManifestPackage) []string {
	var findings []string
	for _, pkg := range pkgs {
		if !pkg.HasTag(toolchainManifestOptionalTag) {
			continue
		}
		for _, op := range toolreq.AllOperations() {
			if pkg.HasTag(op.String()) {
				findings = append(findings, fmt.Sprintf("%s tags %s both %q and %q, but %s checks no optional tool for any operation",
					harness.ToolchainManifestRelPath, pkg.Name, toolchainManifestOptionalTag, op, toolchainManifestCoreFile))
			}
		}
	}
	return findings
}

// toolchainManifestTierFindings reports packages that do not carry exactly one
// tier tag, or that need a token: the runner image bakes without one.
func toolchainManifestTierFindings(pkgs []harness.ManifestPackage) []string {
	tiers := []string{toolchainManifestRequiredTag, toolchainManifestOptionalTag}
	var findings []string
	for _, pkg := range pkgs {
		count := 0
		for _, tag := range pkg.Tags {
			if slices.Contains(tiers, tag) {
				count++
			}
		}
		if count != 1 {
			findings = append(findings, fmt.Sprintf("%s: %s has %d tier tags, want exactly one of %v",
				harness.ToolchainManifestRelPath, pkg.Name, count, tiers))
		}
		if pkg.HasTag(toolchainManifestPrivateTag) {
			findings = append(findings, fmt.Sprintf("%s tags %s %q, but the runner image bakes without a token",
				harness.ToolchainManifestRelPath, pkg.Name, toolchainManifestPrivateTag))
		}
	}
	return findings
}

func TestToolchainManifestTierFindings(t *testing.T) {
	cases := []struct {
		name string
		tags []string
		want []string
	}{
		{name: "one tier and an operation", tags: []string{toolchainManifestRequiredTag, "build"}},
		{name: "no tier", tags: []string{"build"}, want: []string{"has 0 tier tags"}},
		{name: "both tiers", tags: []string{toolchainManifestRequiredTag, toolchainManifestOptionalTag},
			want: []string{"has 2 tier tags"}},
		{name: "needs a token", tags: []string{toolchainManifestOptionalTag, toolchainManifestPrivateTag},
			want: []string{"bakes without a token"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pkgs := []harness.ManifestPackage{{Name: "helm/helm", Tags: tc.tags}}
			requireToolchainManifestFindings(t, toolchainManifestTierFindings(pkgs), tc.want)
		})
	}
}

// toolchainManifestRangeFindings is every disagreement between the manifest and
// core's requirement table, sorted.
func toolchainManifestRangeFindings(pkgs []harness.ManifestPackage, reqs []toolreq.Requirement) []string {
	required, findings := toolchainManifestRequired(pkgs)
	findings = append(findings, toolchainManifestSetFindings(required, reqs)...)
	findings = append(findings, toolchainManifestOptionalFindings(pkgs)...)
	for _, r := range reqs {
		pkg, ok := required[r.Binary]
		if !ok {
			continue
		}
		for _, f := range []string{toolchainManifestPinFinding(r, pkg), toolchainManifestOpsFinding(r, pkg)} {
			if f != "" {
				findings = append(findings, f)
			}
		}
	}
	sort.Strings(findings)
	return findings
}

// TestToolchainManifestAgreesWithCoreRanges is the guard itself, one subtest
// per aspect so a failure names what disagrees.
func TestToolchainManifestAgreesWithCoreRanges(t *testing.T) {
	reqs := toolreq.All()
	if len(reqs) == 0 {
		t.Fatalf("%s declares no requirements; the guard would pass vacuously", toolchainManifestCoreFile)
	}
	pkgs := harness.ToolchainManifestPackages(t)
	required, dups := toolchainManifestRequired(pkgs)
	for _, f := range slices.Concat(dups, toolchainManifestOptionalFindings(pkgs), toolchainManifestTierFindings(pkgs)) {
		t.Error(f)
	}

	t.Run("binary sets", func(t *testing.T) {
		for _, f := range toolchainManifestSetFindings(required, reqs) {
			t.Error(f)
		}
	})
	for _, r := range reqs {
		t.Run(r.Binary, func(t *testing.T) {
			pkg, ok := required[r.Binary]
			if !ok {
				return // reported by the binary-sets subtest
			}
			t.Logf("%s@%s, core minimum %s", pkg.Name, pkg.Version, r.Range())
			if f := toolchainManifestPinFinding(r, pkg); f != "" {
				t.Error(f)
			}
			if f := toolchainManifestOpsFinding(r, pkg); f != "" {
				t.Error(f)
			}
		})
	}
}

// TestToolchainManifestRangeFindings proves the comparison can fail: a guard
// that reports nothing on the real files proves nothing unless it reports the
// disagreements it exists for.
func TestToolchainManifestRangeFindings(t *testing.T) {
	reqs := []toolreq.Requirement{
		{Binary: "helm", Operations: []toolreq.Operation{toolreq.OpScan, toolreq.OpDeploy}, Min: "3.16.3"},
		{Binary: "gh", Operations: []toolreq.Operation{toolreq.OpPublish}, Min: "2.66.0"},
		{Binary: "jq", Operations: []toolreq.Operation{toolreq.OpBuild}, Min: "1.7.1"},
		{Binary: "privtool", Operations: []toolreq.Operation{toolreq.OpVersion}, Min: "1.2.0"},
	}
	const agree = "packages:\n" +
		"  - name: helm/helm@v3.16.3\n    tags: [required, scan, deploy]\n" +
		"  - name: cli/cli@v2.66.0\n    tags: [required, publish]\n" +
		"  - name: jqlang/jq@jq-1.7.1\n    tags: [required, build]\n" +
		"  - name: privtool@v1.2.0\n    registry: golem\n    tags: [required, version, private]\n" +
		"  - name: sigstore/cosign@v2.4.1\n    tags: [optional]\n"

	cases := []struct {
		name string
		old  string
		new  string
		// want are substrings the findings must contain, all of them; none
		// means the manifest must produce no finding.
		want []string
	}{
		{name: "agreeing manifest"},
		{name: "in-range newer pin", old: "helm/helm@v3.16.3", new: "helm/helm@v3.17.0"},
		{name: "a newer major pin is fine: there is no upper bound", old: "helm/helm@v3.16.3", new: "helm/helm@v5.0.0"},
		{name: "a far newer pin is fine", old: "cli/cli@v2.66.0", new: "cli/cli@v3.0.0"},
		{name: "pin below the minimum", old: "helm/helm@v3.16.3", new: "helm/helm@v3.16.2",
			want: []string{"helm/helm@v3.16.2", ">=3.16.3", "below the minimum", harness.ToolchainManifestRelPath, toolchainManifestCoreFile}},
		{name: "a pre-release of the minimum is below it", old: "cli/cli@v2.66.0", new: "cli/cli@v2.66.0-rc1",
			want: []string{"cli/cli@v2.66.0-rc1", ">=2.66.0", "below the minimum"}},
		{name: "unparseable pin", old: "jqlang/jq@jq-1.7.1", new: "jqlang/jq@latest",
			want: []string{"jqlang/jq@latest", "not a version"}},
		{name: "required tool missing from the manifest", old: "    tags: [required, publish]", new: "    tags: [optional]",
			want: []string{"requires gh", "no \"required\"-tagged package"}},
		{name: "required tool core does not know", old: "    tags: [optional]\n", new: "    tags: [required, build]\n",
			want: []string{"sigstore/cosign", "declares no requirement"}},
		{name: "operations disagree", old: "[required, scan, deploy]", new: "[required, scan]",
			want: []string{"helm/helm with operations [scan]", "[deploy scan]"}},
		{name: "optional package scoped to a core operation", old: "    tags: [optional]\n", new: "    tags: [optional, deploy]\n",
			want: []string{"sigstore/cosign", `"optional" and "deploy"`}},
		{name: "optional package with a selector tag", old: "    tags: [optional]\n", new: "    tags: [optional, charts]\n"},
		{name: "two packages install one binary",
			old: "  - name: sigstore/cosign@v2.4.1\n    tags: [optional]\n", new: "  - name: other/helm@v3.16.3\n    tags: [required, scan, deploy]\n",
			want: []string{"both helm/helm and other/helm install \"helm\""}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manifest := agree
			if tc.old != "" {
				if !strings.Contains(manifest, tc.old) {
					t.Fatalf("fixture does not contain %q", tc.old)
				}
				manifest = strings.Replace(manifest, tc.old, tc.new, 1)
			}
			pkgs, err := harness.ParseToolchainManifest([]byte(manifest))
			if err != nil {
				t.Fatal(err)
			}
			findings := toolchainManifestRangeFindings(pkgs, reqs)
			requireToolchainManifestFindings(t, findings, tc.want)
		})
	}
}

// requireToolchainManifestFindings fails unless findings is empty when want is,
// and otherwise contains every substring of want.
func requireToolchainManifestFindings(t *testing.T, findings, want []string) {
	t.Helper()
	joined := strings.Join(findings, "\n")
	if len(want) == 0 {
		if len(findings) != 0 {
			t.Fatalf("want no findings, got:\n%s", joined)
		}
		return
	}
	if len(findings) == 0 {
		t.Fatalf("want findings containing %q, got none", want)
	}
	for _, w := range want {
		if !strings.Contains(joined, w) {
			t.Errorf("findings do not contain %q:\n%s", w, joined)
		}
	}
}

// provisionHelmScript installs helm on a runner that does not bake the
// manifest, selecting it by the tag in its TOOL_TAG variable.
const provisionHelmScript = ".github/scripts/provision-helm.sh"

var provisionHelmTagPattern = regexp.MustCompile(`(?m)^TOOL_TAG="([^"]+)"$`)

// Core no longer has an operation that pins helm's selector tag in place, so
// this does: the tag the script installs by must select helm and nothing else.
func TestToolchainManifestSelectsHelmForProvisioning(t *testing.T) {
	script, err := os.ReadFile(filepath.Join(repoRootForGuards(t), provisionHelmScript))
	if err != nil {
		t.Fatal(err)
	}
	match := provisionHelmTagPattern.FindSubmatch(script)
	if match == nil {
		t.Fatalf("%s declares no TOOL_TAG", provisionHelmScript)
	}
	var selected []string
	for _, pkg := range harness.ToolchainManifestPackages(t) {
		if pkg.HasTag(string(match[1])) {
			selected = append(selected, pkg.Name)
		}
	}
	if !slices.Equal(selected, []string{"helm/helm"}) {
		t.Errorf("tag %q in %s selects %v, want only helm/helm", match[1], provisionHelmScript, selected)
	}
}

func TestToolchainManifestBinary(t *testing.T) {
	cases := []struct{ pkg, want string }{
		{"docker/cli", "docker"},
		{"cli/cli", "gh"},
		{"go-task/task", "task"},
		{"kubernetes/kubernetes/kubectl", "kubectl"},
		{"kubernetes/kubectl", "kubectl"},
		{"hauler-dev/hauler", "hauler"},
		{"privtool", "privtool"},
	}
	for _, tc := range cases {
		t.Run(tc.pkg, func(t *testing.T) {
			if got := toolchainManifestBinary(tc.pkg); got != tc.want {
				t.Fatalf("toolchainManifestBinary(%q) = %q, want %q", tc.pkg, got, tc.want)
			}
		})
	}
}
