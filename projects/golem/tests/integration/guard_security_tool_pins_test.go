//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

// Golem pins its security tooling in TWO places that had no structural
// connection to each other:
//
//   - projects/golem-tools/manifest/aqua.yaml — the toolchain manifest,
//     required tier, which decides what the `tools` plugin installs for a
//     DEVELOPER and what the CI runner image bakes. (It was embedded in the CLI
//     once; core now only declares a supported range.)
//   - .github/workflows/*.y{a,}ml — the `syft-version:` input to the anchore
//     installer action, which decides what CI actually executes when it
//     produces the published SBOM.
//
// They diverged by 28 minor versions and nothing noticed, because each side is
// individually well-formed: the workflow reads as pinned, the manifest reads as
// pinned, and the two numbers are never compared. The published SBOM was
// therefore produced by a syft that the shipped binary does not pin, and the
// local scan was produced by a grype whose vulnerability database feed had been
// end-of-lifed — which fails green, not red.
//
// This file is that missing connection. Both sides are PARSED FROM SOURCE; no
// version literal appears anywhere in it. A test that compared "1.46.0" against
// "1.46.0" from two constants in this file would restate the pins rather than
// check them, and would keep passing through exactly the drift it claims to
// detect.
//
// Asserted failing before the fix, on the unmodified tree at d95ec8f8: the
// manifest pinned anchore/syft@v1.18.1 while all four workflows installed and
// asserted 1.46.0. TestWorkflowSyftPinsMatchTheManifest reported four
// mismatched pin sites, TestWorkflowsDoNotRestateSecurityToolVersions reported
// four workflows asserting against a hardcoded copy of the number, and
// TestLocallyCalledWorkflowsAssertTheResolvedBinary reported two workflows that
// could read the manifest and did not.

// securityToolAssertion is the guard script that compares a resolved binary
// against its manifest pin. Named once, here, and consumed both by the tests
// that run it and by the tests that require the workflows to call it, so a
// rename cannot leave the workflows pointing at a script that no longer exists.
const securityToolAssertion = "assert-security-tool-versions.sh"

// manifestRelPath is the manifest's location relative to the repository root.
// The guard script must read this same file; the test asserts it does.
const manifestRelPath = harness.ToolchainManifestRelPath

// syftPinDeclaration matches the two shapes a workflow may use to write the
// syft pin down: the `syft-version:` input handed to the anchore installer
// action, and a `SYFT_VERSION` env var read by a workflow's own check. Both
// must be literals, so the installer input cannot be fed from that env var
// through `${{ env.SYFT_VERSION }}`.
//
// A value of the form ${{ ... }} is an indirection, not a pin, and
// syftInstallSites fails on every one. Resolving one correctly would mean
// modelling GitHub's workflow/job/step env scoping and every expression source
// (inputs, vars, env); an indirection the guard merely skipped, or resolved
// against a same-named literal in another scope, would be a pin it never
// compares with the manifest. Every pin must therefore be written literally.
var syftPinDeclaration = regexp.MustCompile(`(?m)^\s*(?:syft-version|SYFT_VERSION):\s*(\S+)`)

// restatedExpectation matches an assertion comparing against a hardcoded
// version rather than against a declared pin: `expected="1.46.0"`.
var restatedExpectation = regexp.MustCompile(`expected="[0-9]`)

// localWorkflowCall matches a workflow invoked from within this repository,
// whose checkout is therefore this repository.
var localWorkflowCall = regexp.MustCompile(`(?m)^\s*uses:\s*\./\.github/workflows/(\S+)`)

// manifestPin returns the version the toolchain manifest pins for an aqua
// package name such as "anchore/syft", e.g. "v1.46.0".
//
// The pin is READ, never restated. This mirrors helmPinFromManifest in
// docsagreement/helm_pin_docs_test.go for the same reason: a second copy of a pin inside the
// test is the drift the test exists to catch, relocated.
func manifestPin(t *testing.T, pkgName string) string {
	t.Helper()
	return harness.ToolchainManifestPin(t, pkgName)
}

// workflowFiles returns every workflow file at the repository root.
func workflowFiles(t *testing.T) []string {
	t.Helper()

	dir := filepath.Join(repoRootForGuards(t), ".github", "workflows")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("cannot read %s: %v", dir, err)
	}

	var paths []string
	for _, entry := range entries {
		if entry.IsDir() || !isYAML(entry.Name()) {
			continue
		}
		paths = append(paths, filepath.Join(dir, entry.Name()))
	}
	if len(paths) == 0 {
		t.Fatalf("no workflow files found in %s; the search is wrong, not the workflows", dir)
	}
	return paths
}

// readFile reads a file the tests located under the repository root.
func readFile(t *testing.T, path string) string {
	t.Helper()

	raw, err := os.ReadFile(path) //nolint:gosec // path derived from the repo root
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return string(raw)
}

// syftInstallSite is one workflow location that writes a pinned syft version.
type syftInstallSite struct {
	workflow string
	version  string
	body     string
}

// syftInstallSites finds every workflow that pins a syft version, together with
// the version it names.
func syftInstallSites(t *testing.T) []syftInstallSite {
	t.Helper()

	var sites []syftInstallSite
	for _, path := range workflowFiles(t) {
		body := readFile(t, path)
		fileSites, indirections := syftPinsIn(filepath.Base(path), body)
		requireLiteralSyftPins(t, filepath.Base(path), indirections)
		sites = append(sites, fileSites...)
	}

	if len(sites) == 0 {
		t.Fatal("no workflow pins a syft version. Either the SBOM steps stopped " +
			"pinning the syft binary — which is the old version-skew defect returning — or this " +
			"search no longer matches how they pin it. Fix whichever it is; do not " +
			"delete this assertion.")
	}
	return sites
}

// syftPinsIn splits one workflow's syft pin declarations into literal pins and
// the full lines of the ${{ ... }} indirections it refuses to read as a version.
func syftPinsIn(workflow, body string) ([]syftInstallSite, []string) {
	var sites []syftInstallSite
	var indirections []string
	for _, loc := range syftPinDeclaration.FindAllStringSubmatchIndex(body, -1) {
		version := body[loc[2]:loc[3]]
		if strings.HasPrefix(version, "${{") {
			line, _, _ := strings.Cut(body[loc[2]:], "\n")
			indirections = append(indirections, line)
			continue
		}
		sites = append(sites, syftInstallSite{workflow: workflow, version: version, body: body})
	}
	return sites, indirections
}

// requireLiteralSyftPins fails on any ${{ ... }} syft pin: the guard cannot
// resolve one, so it would never be compared with the manifest.
func requireLiteralSyftPins(t *testing.T, workflow string, indirections []string) {
	t.Helper()
	if len(indirections) > 0 {
		t.Fatalf("%s sets the syft version through %q, which this guard cannot resolve to "+
			"a pin, so it would never be compared with the manifest. Replace that value "+
			"with the literal version (for example vX.Y.Z).",
			workflow, indirections[0])
	}
}

// TestSyftPinsInRefusesEveryIndirection pins which syft pin shapes the guard
// reads as versions and which it must refuse.
func TestSyftPinsInRefusesEveryIndirection(t *testing.T) {
	cases := []struct {
		name             string
		body             string
		wantVersions     []string
		wantIndirections int
	}{
		{"literal input", "        with:\n          syft-version: v1.46.0\n", []string{"v1.46.0"}, 0},
		{"literal env declaration", "env:\n  SYFT_VERSION: v1.46.0\n", []string{"v1.46.0"}, 0},
		{"env indirection beside a literal declaration",
			"env:\n  SYFT_VERSION: v1.46.0\n        with:\n          syft-version: ${{ env.SYFT_VERSION }}\n",
			[]string{"v1.46.0"}, 1},
		{"input indirection", "        with:\n          syft-version: ${{ inputs.syft }}\n", nil, 1},
		{"input named like the env var", "        with:\n          syft-version: ${{ inputs.env.SYFT_VERSION }}\n", nil, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sites, indirections := syftPinsIn("w.yml", tc.body)
			var versions []string
			for _, s := range sites {
				versions = append(versions, s.version)
			}
			if strings.Join(versions, ",") != strings.Join(tc.wantVersions, ",") {
				t.Fatalf("versions = %v, want %v", versions, tc.wantVersions)
			}
			if len(indirections) != tc.wantIndirections {
				t.Fatalf("indirections = %q, want %d", indirections, tc.wantIndirections)
			}
		})
	}
}

// TestWorkflowSyftPinsMatchTheManifest is the recurrence guard for syft/grype drift.
//
// It fails when the syft version CI downloads is not the syft version the
// toolchain manifest pins. That divergence is invisible from either side alone:
// CI asserts the binary it installed is the binary it asked for, and the
// manifest is internally consistent, so only a comparison ACROSS the two files
// can see it.
//
// The failure mode it protects against is a one-sided edit — bumping the
// workflow because a CVE scan demanded a newer syft, or bumping the manifest
// because Renovate opened a PR, without the other. Both are routine, and both
// leave a green build.
func TestWorkflowSyftPinsMatchTheManifest(t *testing.T) {
	pinned := manifestPin(t, "anchore/syft")

	for _, site := range syftInstallSites(t) {
		t.Run(site.workflow+"/"+site.version, func(t *testing.T) {
			if site.version != pinned {
				t.Fatalf("%s installs syft %s, but the toolchain manifest pins %s.\n"+
					"CI would publish an SBOM produced by a syft the shipped binary does not "+
					"pin, while a developer running `gol build sbom` locally gets the other "+
					"one — different catalogers, so a different package set, from the same "+
					"tree. Move BOTH: %s and %s. Note that syft and grype are coupled (grype "+
					"consumes syft's SBOM and embeds a specific syft), so a syft bump requires "+
					"the matching grype bump in the same change.",
					site.workflow, site.version, pinned, manifestRelPath, site.workflow)
			}
		})
	}
}

// TestWorkflowsDoNotRestateSecurityToolVersions fails when a workflow asserts
// against a hardcoded version instead of against a declared pin.
//
// All four workflows used to open-code `expected="1.46.0"` in their own verify
// step. That is a check comparing a pin with a copy of itself: it can catch
// PATH shadowing, which is what it was written for, but it is structurally
// incapable of catching a manifest that disagrees — and the manifest disagreed
// the entire time the check existed. Eight literals, four of them asserting the
// other four, none of them compared with the one file that decides what the
// shipped binary uses.
func TestWorkflowsDoNotRestateSecurityToolVersions(t *testing.T) {
	for _, path := range workflowFiles(t) {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			if restatedExpectation.MatchString(stripHashComments(readFile(t, path))) {
				t.Fatalf("%s asserts a security tool version against a hardcoded literal.\n"+
					"Compare against the declared pin instead — %s for workflows that check "+
					"out this repository, or the workflow's own SYFT_VERSION for those that "+
					"check out the caller's. A literal here only ever confirms that CI agrees "+
					"with itself.", name, securityToolAssertion)
			}
		})
	}
}

// localWorkflowNames returns the workflows invoked from within this repository,
// via `uses: ./.github/workflows/...`. Their checkout is this repository, so
// repository-relative paths — including the guard script — resolve.
//
// The distinction is derived rather than listed, because it is load-bearing and
// easy to get wrong: golem-build-docker.yaml and golem-build-projects.yaml
// are called by FIVE OTHER REPOSITORIES, so their `actions/checkout` fetches the
// caller's tree. Referencing .github/scripts from those would resolve against a
// repository that has never heard of golem's manifest.
func localWorkflowNames(t *testing.T) map[string]bool {
	t.Helper()

	names := map[string]bool{}
	for _, path := range workflowFiles(t) {
		for _, m := range localWorkflowCall.FindAllStringSubmatch(readFile(t, path), -1) {
			names[m[1]] = true
		}
	}
	return names
}

// TestLocallyCalledWorkflowsAssertTheResolvedBinary requires that a workflow
// running in THIS repository's checkout verifies syft against the manifest,
// through the shared script.
//
// Pinning the installer is not the same claim as running the pinned binary.
// syft and grype are invoked by bare name (internal/builder/sbom.go,
// internal/validate/security.go), so which binary runs is decided by PATH
// ordering against the aqua-managed copies baked into the runner image. In CI
// the pinned copy wins only because the installer prepends its directory —
// true today, asserted nowhere, and silent when it stops being true.
//
// Where the manifest is on disk, the expectation must come FROM the manifest.
// Anywhere else, the pin is unavoidably a literal, and
// TestWorkflowSyftPinsMatchTheManifest is what keeps that literal honest.
func TestLocallyCalledWorkflowsAssertTheResolvedBinary(t *testing.T) {
	local := localWorkflowNames(t)

	checked := 0
	for _, site := range syftInstallSites(t) {
		if !local[site.workflow] {
			continue
		}
		checked++
		t.Run(site.workflow, func(t *testing.T) {
			if !strings.Contains(site.body, securityToolAssertion) {
				t.Fatalf("%s runs in this repository's checkout and installs a pinned syft, "+
					"but never calls %s.\nThe manifest is on disk here, so the expected "+
					"version must be read from it rather than restated. Installing a pinned "+
					"binary and executing it are different claims: syft is invoked by bare "+
					"name, so PATH ordering against the runner image's aqua-managed copy "+
					"decides which one actually runs.",
					site.workflow, securityToolAssertion)
			}
		})
	}

	if checked == 0 {
		t.Fatalf("no locally-called workflow installs syft, so this guard asserted "+
			"nothing. Either the SBOM steps moved, or the `uses: ./.github/workflows/` "+
			"search that identifies a local checkout no longer matches. Found local "+
			"workflows: %v", local)
	}
}

// TestSecurityToolCouplingIsAssertedNotAssumed covers grype, whose situation is
// deliberately different from syft's — and saying so explicitly is the point of
// this test.
//
// # THE ASYMMETRY, STATED RATHER THAN LEFT IMPLICIT
//
// syft has a CI-side number to converge with: four workflows install a pinned
// syft, so TestWorkflowSyftPinsMatchTheManifest can diff two files and be done.
// grype has none. Golem's own CI never installs or runs grype — it arrives
// preinstalled in the golem-base image, unpinned in this repository. So there
// is no second grype number here to compare the manifest against, and a guard
// that quietly checked only syft would be complete about its subject and silent
// about its complement. That shape — a control that is thorough exactly where it
// is easy and absent exactly where it matters — is the defect class this whole
// effort exists to remove, so it is not one to reproduce in the fix.
//
// # WHAT IS ACTUALLY CHECKED, AND WHERE
//
// The grype pin is anchored by COUPLING instead of by a CI number. grype links a
// specific syft release and reports it as `Syft Version:`, so "is this grype the
// partner of the pinned syft?" is a real, falsifiable question — but only a
// running grype can answer it. That check therefore lives in
// assert-security-tool-versions.sh and fires wherever a grype exists: a
// developer's machine, the runner image, any job that installs one.
//
// This test asserts the parts that CAN be established offline, from files:
// that both pins exist, that the manifest tells the next editor they move
// together, and that the script still implements the coupling comparison. It
// cannot assert the coupling itself without executing grype, and it does not
// pretend otherwise.
//
// # THE RESIDUAL GAP, RECORDED ON PURPOSE
//
// Because golem CI has no grype, the runtime half does not currently run in
// golem CI. That gap is grype's absence from golem CI, not a weakness in this
// check, and it is tracked separately. It is written down here so that whoever
// adds grype to a golem workflow knows to pass `--tool grype` and close it,
// rather than discovering the silence years later the way the last drift was discovered.
func TestSecurityToolCouplingIsAssertedNotAssumed(t *testing.T) {
	manifestBody := readFile(t, filepath.Join(repoRootForGuards(t), manifestRelPath))
	scriptBody := readFile(t, guardScript(t, securityToolAssertion))

	tests := []struct {
		name string
		// check reports the failure message, or "" when the property holds.
		check func() string
	}{
		{
			name: "both anchore tools are pinned",
			check: func() string {
				for _, pkg := range []string{"anchore/syft", "anchore/grype"} {
					// manifestPin fails the test if the pin is absent.
					if manifestPin(t, pkg) == "" {
						return pkg + " has an empty pin"
					}
				}
				return ""
			},
		},
		{
			name: "the manifest records that the pair moves together",
			check: func() string {
				if strings.Contains(manifestBody, "Syft Version:") {
					return ""
				}
				return "the manifest does not explain that the syft and grype pins are coupled. " +
					"The next person to bump one of them will have no reason to touch the other, " +
					"which is how they came to be 28 minor versions apart"
			},
		},
		{
			name: "the script still compares grype's embedded syft",
			check: func() string {
				// harness.ContainsWholeToken, not strings.Contains: renaming
				// assert_coupling to assert_coupling_REMOVED leaves the
				// substring intact, and a plain Contains reports the check as
				// present while it is unreachable. That mutation was run, and
				// it PASSED under strings.Contains — the same collision
				// docsagreement/helm_pin_docs_test.go documents, found again here by trying
				// it rather than by trusting the first version.
				if harness.ContainsWholeToken(scriptBody, "embedded_syft_version") &&
					harness.ContainsWholeToken(scriptBody, "assert_coupling") {
					return ""
				}
				return "the coupling comparison has been removed from or renamed in " +
					securityToolAssertion + ". It is the only check that can tell a matched " +
					"syft/grype pair from a mismatched one, because a mismatched pair does not " +
					"error — it resolves fewer packages and reports fewer vulnerabilities"
			},
		},
		{
			name: "grype is a supported tool of the assertion",
			check: func() string {
				if strings.Contains(scriptBody, "syft | grype") {
					return ""
				}
				return securityToolAssertion + " no longer accepts --tool grype, so the grype " +
					"pin has nothing enforcing it anywhere"
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if msg := tc.check(); msg != "" {
				t.Fatal(msg)
			}
		})
	}
}

// TestSecurityToolAssertionDerivesPinsFromTheManifest guards the guard.
//
// The script's entire value is that it holds ONE representation of the pin. A
// hardcoded version inside it would make it a more elaborate copy of the
// literals it replaced — passing, self-consistent, and blind in the one
// direction that matters.
func TestSecurityToolAssertionDerivesPinsFromTheManifest(t *testing.T) {
	body := readFile(t, guardScript(t, securityToolAssertion))

	// A bare or v-prefixed X.Y.Z anywhere in the script body. Version-like
	// strings in prose (dates, "28 minor versions") do not match this shape.
	literal := regexp.MustCompile(`\bv?[0-9]+\.[0-9]+\.[0-9]+\b`)

	tests := []struct {
		name string
		// check reports the failure message, or "" when the property holds.
		check func() string
	}{
		{
			name: "reads the manifest",
			check: func() string {
				if strings.Contains(body, manifestRelPath) {
					return ""
				}
				return "the script never names " + manifestRelPath +
					", so it cannot be deriving the pin from the manifest"
			},
		},
		{
			name: "states no version literal",
			check: func() string {
				found := literal.FindAllString(stripHashComments(body), -1)
				if len(found) == 0 {
					return ""
				}
				return "the script contains version literal(s) " + strings.Join(found, ", ") +
					". A second copy of a pin is the defect, not the fix: it agrees with the " +
					"manifest only until someone edits one of them"
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if msg := tc.check(); msg != "" {
				t.Fatal(msg)
			}
		})
	}
}

// stripHashComments removes whole-line `#` comments, which shell and YAML share.
//
// Both callers need it for the same reason: these files EXPLAIN the defect they
// guard against, and the explanation necessarily quotes the literals that caused
// it. Matching prose would make a file fail for describing the bug — and the
// obvious way out of that, deleting the explanation, is the wrong direction.
func stripHashComments(body string) string {
	var kept []string
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// fakeToolVersionOutput reproduces what the real binaries print, because the
// script parses that output and the two formats differ.
//
//	syft version   ->  "Application: syft" / "Version:       1.46.0"
//	grype version  ->  the same, plus "Syft Version:  v1.46.0" — the syft grype
//	                   embeds, which is what makes the two pins coupled rather
//	                   than merely related.
func fakeTool(t *testing.T, dir, name, version, embeddedSyft string) {
	t.Helper()

	body := "#!/usr/bin/env bash\n" +
		"echo \"Application:   " + name + "\"\n" +
		"echo \"Version:       " + version + "\"\n"
	if embeddedSyft != "" {
		body += "echo \"Syft Version:  " + embeddedSyft + "\"\n"
	}

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil { //nolint:gosec // test fixture in t.TempDir
		t.Fatalf("writing fake %s: %v", name, err)
	}
}

// writeManifest writes a minimal aqua manifest pinning the given versions, so
// the script's behaviour can be exercised against pins that do not exist in the
// repository.
func writeManifest(t *testing.T, dir, syftPin, grypePin string) string {
	t.Helper()

	path := filepath.Join(dir, "aqua.yaml")
	body := "packages:\n" +
		"  - name: anchore/syft@" + syftPin + "\n" +
		"    tags:\n      - required\n      - sbom\n" +
		"  - name: anchore/grype@" + grypePin + "\n" +
		"    tags:\n      - required\n      - scan\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("writing manifest fixture: %v", err)
	}
	return path
}

// TestAssertSecurityToolVersions exercises the script itself.
//
// The tests above assert the script is WIRED IN; this one asserts it WORKS.
// Both are needed: A version check once shipped that was correct and reachable
// nowhere it mattered, so "the mechanism exists" and "the mechanism fires" are
// separate claims and are asserted separately.
//
// Every case runs against fake binaries in a t.TempDir PATH — no real syft or
// grype is executed, and nothing is written outside the temp dir, so this
// behaves identically on a read-only CI mount.
func TestAssertSecurityToolVersions(t *testing.T) {
	script := guardScript(t, securityToolAssertion)

	const (
		syftPin  = "v9.9.9"
		grypePin = "v8.8.8"
	)

	tests := []struct {
		name string
		// tool is the argument passed to the script.
		tool string
		// installed is the version the fake binary reports; empty means the
		// binary is absent from PATH entirely.
		installed string
		// embeddedSyft is the syft version a fake grype reports embedding.
		embeddedSyft string
		wantFailure  bool
		wantOutput   string
	}{
		{
			name:        "syft matches the pin",
			tool:        "syft",
			installed:   "9.9.9",
			wantFailure: false,
			wantOutput:  "syft 9.9.9",
		},
		{
			name:        "syft resolves to a different version",
			tool:        "syft",
			installed:   "1.18.1",
			wantFailure: true,
			wantOutput:  "expected syft 9.9.9",
		},
		{
			name:        "syft is absent",
			tool:        "syft",
			installed:   "",
			wantFailure: true,
			wantOutput:  "not on PATH",
		},
		{
			name:         "grype matches the pin and the coupled syft",
			tool:         "grype",
			installed:    "8.8.8",
			embeddedSyft: syftPin,
			wantFailure:  false,
			wantOutput:   "grype 8.8.8",
		},
		{
			name:         "grype resolves to a different version",
			tool:         "grype",
			installed:    "0.87.0",
			embeddedSyft: syftPin,
			wantFailure:  true,
			wantOutput:   "expected grype 8.8.8",
		},
		{
			// The coupling failure at issue: grype consumes syft's SBOM,
			// so a grype built against a different syft reads the SBOM through
			// an older model. It does not error — it quietly resolves fewer
			// packages, which is why this must be asserted rather than assumed.
			name:         "grype embeds a syft other than the pinned one",
			tool:         "grype",
			installed:    "8.8.8",
			embeddedSyft: "v1.19.0",
			wantFailure:  true,
			wantOutput:   "coupled",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			binDir := t.TempDir()
			manifest := writeManifest(t, t.TempDir(), syftPin, grypePin)

			if tc.installed != "" {
				fakeTool(t, binDir, tc.tool, tc.installed, tc.embeddedSyft)
			}

			out, failed := runGuardWithPath(t, binDir, script,
				"--manifest", manifest, "--tool", tc.tool)

			if failed != tc.wantFailure {
				t.Fatalf("failure = %v, want %v\n%s", failed, tc.wantFailure, out)
			}
			if !strings.Contains(out, tc.wantOutput) {
				t.Fatalf("output does not contain %q\n%s", tc.wantOutput, out)
			}
		})
	}
}

// runGuardWithPath runs a guard script with PATH restricted to binDir plus a
// toolbox holding only the utilities the script itself needs, so the fake
// binaries are the only syft and grype it can possibly resolve.
func runGuardWithPath(t *testing.T, binDir, script string, args ...string) (string, bool) {
	t.Helper()

	cmd := exec.Command("bash", append([]string{script}, args...)...)
	cmd.Env = append(os.Environ(), "PATH="+binDir+":"+toolboxDir(t))
	out, err := cmd.CombinedOutput()
	return string(out), err != nil
}

// scriptUtilities are the external commands that must be reachable through
// PATH: those the guard script invokes, plus bash, which `/usr/bin/env bash`
// in the fake binaries' shebang resolves through PATH like anything else.
// Everything else the script needs is a bash builtin.
var scriptUtilities = []string{"bash", "sed", "awk", "head", "cat"}

// toolboxDir builds a directory of symlinks to exactly the utilities the script
// needs, and returns it for use as the whole of PATH beyond the fake bin dir.
//
// Naming the system directories instead — /usr/local/bin:/usr/bin:/bin — is not
// good enough, and this test proved it: the workstation it was first run on
// carries a root-owned /usr/local/bin/syft 1.42.1 and grype 0.109.0, a THIRD
// version set outside both aqua and the manifest. The "tool is absent" case
// resolved that real binary and failed for the wrong reason.
//
// That accident is the defect in miniature. Both tools are invoked by bare
// name, so a stray copy earlier in PATH answers for the pinned one silently —
// here it made a test lie, and in a build it would make an SBOM lie. The
// harness has to be hermetic for the same reason the script has to report the
// resolved path.
func toolboxDir(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	for _, name := range scriptUtilities {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatalf("cannot locate %q, which the guard script needs: %v", name, err)
		}
		if err := os.Symlink(path, filepath.Join(dir, name)); err != nil {
			t.Fatalf("linking %q into the toolbox: %v", name, err)
		}
	}
	return dir
}
