package chartprofile

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The tests below are the ground truth for Merge: they run the real helm binary
// over the same ordered `-f` sequence Resolve produces and require Merge to
// agree with it. Merge exists only so `--plan` can show what Helm will do, so an
// unverified merge would be worse than none at all — it would display values a
// deploy does not actually use.
//
// # Where this tier runs, and why the guard is not simply deleted
//
// helm is absent from the hardened container the unit suite runs in, so these
// tests skipped everywhere by default — including CI. A skip is reported as a
// non-failure, so a green build asserted merge semantics it had never executed,
// and the documentation in cli-reference/deploy.md rested on a tripwire that was
// not armed.
//
// Deleting the guard would fix the wrong problem: contributors without helm
// would start failing, which is breakage, not verification. The defect was that
// the skip was *invisible*, so the fix makes the skip impossible in the
// environments that are supposed to verify, and leaves it available everywhere
// else:
//
//   - unset: helm present runs the tier, helm absent skips it. Contributors are
//     unaffected, and the version actually used is logged rather than assumed.
//   - "1": helm MUST be present. Absence fails instead of skipping.
//   - "pinned": helm must additionally report the version aqua.yaml pins, so a
//     pass is a statement about the helm that ships rather than about whichever
//     helm happened to be on PATH. The manifest is read from the file named by
//     toolchainManifestEnv.
//
// `task helm-equivalence` supplies helm to the container and sets "1"; CI
// sets "pinned". See taskfile.yml.
const requireHelmEnv = "GOLEM_REQUIRE_HELM_EQUIVALENCE"

// helmEquivalenceTask is the command a developer runs to execute this tier
// after seeing the skip. It is a const so the name appears ONCE: the skip
// message previously said `task test:helm-equivalence`, a namespace this repo
// does not have, so following the instruction produced
// `Task "test:helm-equivalence" does not exist`. An escape hatch that names a
// non-existent target strands the developer more thoroughly than a bare skip,
// because it reads as verified. Pinned by TestSkipMessageNamesARealTask.
const helmEquivalenceTask = "task helm-equivalence"

// requireHelmPinned is the requireHelmEnv value that additionally demands the
// helm on PATH be the one aqua.yaml pins.
const requireHelmPinned = "pinned"

// toolchainManifestEnv names the toolchain manifest
// (projects/golem-tools/manifest/aqua.yaml) for the "pinned" requirement.
// Core no longer embeds that manifest, and this suite runs in a
// container where only projects/golem is mounted, so the manifest cannot be
// found relative to the package: run-helm-equivalence.sh mounts it read-only and
// passes its in-container path here.
const toolchainManifestEnv = "GOLEM_TOOLCHAIN_MANIFEST"

// helmManifestPackage is the aqua package whose pin the "pinned" requirement
// enforces.
const helmManifestPackage = "helm/helm"

// pinnedHelmVersion reports the helm version aqua.yaml pins, read from the
// manifest named by toolchainManifestEnv rather than restated here. Restating it
// would create the second representation this test exists to prevent: the pin
// could then move while the test kept verifying the old version and still
// passed.
func pinnedHelmVersion(t *testing.T) string {
	t.Helper()

	path := os.Getenv(toolchainManifestEnv)
	if path == "" {
		t.Fatalf("%s=%q needs the toolchain manifest to read the helm pin from, but %s is unset.\n"+
			"Set it to projects/golem-tools/manifest/aqua.yaml (run-helm-equivalence.sh mounts it "+
			"into the container and sets it).", requireHelmEnv, requireHelmPinned, toolchainManifestEnv)
	}
	data, err := os.ReadFile(path) //nolint:gosec // test-controlled path
	if err != nil {
		t.Fatalf("%s=%q: reading the toolchain manifest %s=%s: %v",
			requireHelmEnv, requireHelmPinned, toolchainManifestEnv, path, err)
	}
	version, err := helmPinFromManifest(data)
	if err != nil {
		t.Fatalf("toolchain manifest %s=%s: %v; if helm is no longer a managed tool, %s=%q is obsolete",
			toolchainManifestEnv, path, err, requireHelmEnv, requireHelmPinned)
	}
	return version
}

// errNoHelmPin reports a manifest that declares no helm/helm package.
var errNoHelmPin = errors.New("no " + helmManifestPackage + " package in the toolchain manifest")

// helmPinFromManifest returns the version an aqua.yaml pins for helm/helm,
// e.g. "v3.16.3".
func helmPinFromManifest(data []byte) (string, error) {
	var manifest struct {
		Packages []struct {
			Name string `yaml:"name"`
		} `yaml:"packages"`
	}
	if err := yaml.Unmarshal(data, &manifest); err != nil {
		return "", fmt.Errorf("parsing the toolchain manifest: %w", err)
	}
	for _, pkg := range manifest.Packages {
		name, version, found := strings.Cut(pkg.Name, "@")
		if found && name == helmManifestPackage && version != "" {
			return version, nil
		}
	}
	return "", errNoHelmPin
}

// TestHelmPinFromManifest pins the parse the "pinned" requirement depends on:
// a manifest without a helm pin must be an error, never an empty pin that a
// helm reporting "" could match.
func TestHelmPinFromManifest(t *testing.T) {
	cases := []struct {
		name     string
		manifest string
		want     string
		wantErr  bool
	}{
		{"pinned", "packages:\n  - name: go-task/task@v3.40.0\n  - name: helm/helm@v3.16.3\n", "v3.16.3", false},
		{"no helm", "packages:\n  - name: go-task/task@v3.40.0\n", "", true},
		{"unversioned helm", "packages:\n  - name: helm/helm\n", "", true},
		{"lookalike name", "packages:\n  - name: helm/helm-docs@v1.0.0\n", "", true},
		{"not yaml", "packages: [\n", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := helmPinFromManifest([]byte(tc.manifest))
			if (err != nil) != tc.wantErr {
				t.Fatalf("helmPinFromManifest() error = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Fatalf("helmPinFromManifest() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestPinnedHelmVersionReadsTheNamedManifest pins the wiring: the pin comes
// from the file toolchainManifestEnv names.
func TestPinnedHelmVersionReadsTheNamedManifest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "aqua.yaml")
	if err := os.WriteFile(path, []byte("packages:\n  - name: helm/helm@v9.8.7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(toolchainManifestEnv, path)
	if got := pinnedHelmVersion(t); got != "v9.8.7" {
		t.Fatalf("pinnedHelmVersion() = %q, want %q", got, "v9.8.7")
	}
}

// helmVersion reports the short version string of the given helm binary, e.g.
// "v3.16.3". helm appends build metadata ("+gcfd0749") which is not part of the
// pinned identifier, so it is trimmed.
func helmVersion(t *testing.T, bin string) string {
	t.Helper()

	out, err := exec.Command(bin, "version", "--short").CombinedOutput() //nolint:gosec // test-controlled
	if err != nil {
		t.Fatalf("helm version failed: %v\n%s", err, out)
	}
	version, _, _ := strings.Cut(strings.TrimSpace(string(out)), "+")
	return version
}

// helmBin returns the path to a real helm binary, skipping or failing per
// requireHelmEnv, and records the version the equivalence claim is being made
// against so a passing run names its own scope.
func helmBin(t *testing.T) string {
	t.Helper()

	requirement := os.Getenv(requireHelmEnv)
	bin, err := exec.LookPath("helm")
	if err != nil {
		if requirement != "" {
			t.Fatalf("%s=%q requires a real helm on PATH, but none was found: %v\n"+
				"This tier is the only executable check of Helm's merge semantics; "+
				"skipping it here would make a green run mean less than it appears to.",
				requireHelmEnv, requirement, err)
		}
		t.Skip("helm not on PATH; skipping merged-values equivalence check " +
			"(run `" + helmEquivalenceTask + "` to execute this tier)")
	}

	version := helmVersion(t, bin)
	t.Logf("verifying merge equivalence against helm %s (%s)", version, bin)

	if requirement == requireHelmPinned {
		if pinned := pinnedHelmVersion(t); version != pinned {
			t.Fatalf("%s=%q requires the pinned helm %s, but PATH provides %s.\n"+
				"Verifying against an unpinned helm would make the equivalence claim "+
				"true for a version nobody ships.",
				requireHelmEnv, requirement, pinned, version)
		}
	}
	return bin
}

// probeChartTemplate dumps the fully merged values Helm computed, so
// `helm template` can be used as a values oracle.
const probeChartTemplate = "{{ toYaml .Values }}\n"

const probeChartYAML = "apiVersion: v2\nname: probe\nversion: 0.1.0\n"

// writeProbeChart materialises a minimal chart whose only template dumps
// .Values, and returns its directory. chartValues seeds the chart's own
// values.yaml, which is what Helm coalesces the `-f` result against.
func writeProbeChart(t *testing.T, chartValues string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "probe")
	if err := os.MkdirAll(filepath.Join(dir, "templates"), 0o755); err != nil {
		t.Fatalf("mkdir probe chart: %v", err)
	}
	files := map[string]string{
		"Chart.yaml":          probeChartYAML,
		"values.yaml":         chartValues,
		"templates/dump.yaml": probeChartTemplate,
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	return dir
}

// helmMergedValues runs `helm template` over the probe chart with the given
// ordered value files and parses the values it computed.
func helmMergedValues(t *testing.T, repoRoot, chartValues string, files []File) map[string]any {
	t.Helper()

	args := []string{"template", "probe", writeProbeChart(t, chartValues), "--show-only", "templates/dump.yaml"}
	for _, f := range files {
		args = append(args, "-f", filepath.Join(repoRoot, filepath.FromSlash(f.Path)))
	}

	cmd := exec.Command(helmBin(t), args...) //nolint:gosec // test-controlled arguments
	helmHome := t.TempDir()
	cmd.Env = append(os.Environ(),
		"HELM_CACHE_HOME="+helmHome,
		"HELM_CONFIG_HOME="+helmHome,
		"HELM_DATA_HOME="+helmHome,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helm template failed: %v\n%s", err, out)
	}

	var values map[string]any
	if err := yaml.Unmarshal([]byte(stripManifestHeader(string(out))), &values); err != nil {
		t.Fatalf("parsing helm output: %v\n%s", err, out)
	}
	if values == nil {
		values = map[string]any{}
	}
	return values
}

// stripManifestHeader removes the document separator and `# Source:` comment
// helm prefixes to each rendered manifest, leaving the dumped values.
func stripManifestHeader(out string) string {
	var kept []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "---") || strings.HasPrefix(line, "# Source:") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// TestMerge_MatchesHelmTemplate compares Merge against helm's own computation
// for the same ordered `-f` sequence, over a chart with no values of its own so
// the comparison isolates the `-f` layering.
func TestMerge_MatchesHelmTemplate(t *testing.T) {
	tests := []struct {
		name   string
		layers []mergeFixture
	}{
		{
			name: "scalar override",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "pkiMode: adcs\nreplicas: 3\n"},
				{profile: testProfile, content: "pkiMode: selfsigned\n"},
			},
		},
		{
			name: "nested deep merge",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "adcsIssuer:\n  url: https://ca\n  template: WebServer\n  tls:\n    verify: true\n"},
				{profile: testProfile, content: "adcsIssuer:\n  template: Custom\n  tls:\n    verify: false\n"},
			},
		},
		{
			name: "list replacement",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "hosts:\n  - a\n  - b\n  - c\n"},
				{profile: testProfile, content: "hosts:\n  - z\n"},
			},
		},
		{
			name: "map replaces scalar and scalar replaces map",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "a: plain\nb:\n  kind: Issuer\n"},
				{profile: testProfile, content: "a:\n  kind: ClusterIssuer\nb: plain\n"},
			},
		},
		{
			name: "mixed types survive the round trip",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "count: 3\nratio: 0.5\nenabled: true\nname: pki\n"},
				{profile: testProfile, content: "count: 7\nenabled: false\n"},
			},
		},
		{
			name: "default layer only",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "pkiMode: adcs\n"},
			},
		},
		{
			name: "profile layer only",
			layers: []mergeFixture{
				{profile: testProfile, content: "pkiMode: selfsigned\n"},
			},
		},
		{
			name: "explicit null survives the -f merge",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "pkiMode: adcs\nadcsIssuer:\n  url: https://ca\n"},
				{profile: testProfile, content: "pkiMode: selfsigned\nadcsIssuer: null\n"},
			},
		},
		{
			name: "null inside a nested map",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "adcsIssuer:\n  url: https://ca\n  template: WebServer\n"},
				{profile: testProfile, content: "adcsIssuer:\n  template: null\n"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			helmBin(t) // skip early when helm is unavailable

			root, files := seedLayers(t, tt.layers)
			merged, err := Merge(root, files)
			if err != nil {
				t.Fatalf("Merge() error = %v", err)
			}

			want := helmMergedValues(t, root, "", files)
			if !reflect.DeepEqual(normalise(t, merged), want) {
				t.Errorf("Merge() disagrees with helm template\n golem: %#v\n   helm: %#v", merged, want)
			}
		})
	}
}

// TestMerge_NullDeletesAChartDefault pins the semantics `--plan` has to make
// visible: a `key: null` in a later `-f` file deletes the key from the chart's
// own defaults. Merge keeps the null — that is exactly what Helm receives, and
// rendering it is the only way a reviewer can see the deletion — while helm's
// coalesced `.Values` shows the key gone.
//
// This is the `selfsigned` failure mode in miniature: without the null, the
// stale block survives, the deploy succeeds, and PKI is misconfigured.
func TestMerge_NullDeletesAChartDefault(t *testing.T) {
	helmBin(t)

	const chartValues = "pkiMode: adcs\nadcsIssuer:\n  url: chart-default\n"

	tests := []struct {
		name        string
		profileYAML string
		wantDeleted bool
	}{
		{
			name:        "null deletes the chart default",
			profileYAML: "pkiMode: selfsigned\nadcsIssuer: null\n",
			wantDeleted: true,
		},
		{
			name:        "omitting the key leaves the chart default in place",
			profileYAML: "pkiMode: selfsigned\n",
			wantDeleted: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, files := seedLayers(t, []mergeFixture{
				{profile: DefaultProfile, content: "pkiMode: adcs\n"},
				{profile: testProfile, content: tt.profileYAML},
			})

			merged, err := Merge(root, files)
			if err != nil {
				t.Fatalf("Merge() error = %v", err)
			}
			assertNullIntent(t, merged, tt.wantDeleted)

			fromHelm := helmMergedValues(t, root, chartValues, files)
			_, stillThere := fromHelm["adcsIssuer"]
			if stillThere == tt.wantDeleted {
				t.Errorf("helm .Values adcsIssuer present = %v, want %v (values: %#v)",
					stillThere, !tt.wantDeleted, fromHelm)
			}
			if fromHelm["pkiMode"] != "selfsigned" {
				t.Errorf("helm pkiMode = %v, want \"selfsigned\"", fromHelm["pkiMode"])
			}
		})
	}
}

// assertNullIntent checks that Merge represents a deletion as an explicit null
// and a non-deletion as an absent key, since that distinction is what `--plan`
// renders.
func assertNullIntent(t *testing.T, merged map[string]any, wantDeleted bool) {
	t.Helper()
	value, present := merged["adcsIssuer"]
	if !wantDeleted {
		if present {
			t.Errorf("Merge() adcsIssuer = %v, want the key to be absent", value)
		}
		return
	}
	if !present {
		t.Fatal("Merge() dropped the null key; --plan must show the deletion")
	}
	if value != nil {
		t.Errorf("Merge() adcsIssuer = %v, want nil", value)
	}
}

// normalise round-trips values through YAML so numeric and string types match
// what parsing helm's output produces, isolating the comparison to values
// rather than to Go's representation of them.
func normalise(t *testing.T, values map[string]any) map[string]any {
	t.Helper()
	data, err := yaml.Marshal(values)
	if err != nil {
		t.Fatalf("normalise marshal: %v", err)
	}
	var out map[string]any
	if err := yaml.Unmarshal(data, &out); err != nil {
		t.Fatalf("normalise unmarshal: %v", err)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out
}
