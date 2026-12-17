package manifest

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/semver"
)

func TestLoadEmbeddedManifest(t *testing.T) {
	m, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !strings.HasPrefix(m.AquaVersion, "v") {
		t.Errorf("AquaVersion = %q, want a vX.Y.Z pin", m.AquaVersion)
	}
	tierBinaries := func(tier Tier) []string {
		var out []string
		for _, p := range m.InTier(tier) {
			out = append(out, p.Binary)
			if p.Gated() {
				t.Errorf("%s package %s has no version", tier, p.Name)
			}
		}
		slices.Sort(out)
		return out
	}
	required := []string{"grype", "syft", "task"}
	if got := tierBinaries(TierRequired); !slices.Equal(got, required) {
		t.Errorf("required binaries = %v, want %v (core's toolreq set; the range guard enforces the same)", got, required)
	}
	optional := []string{"docker", "gh", "hauler", "helm", "jq", "kubectl", "yq"}
	if got := tierBinaries(TierOptional); !slices.Equal(got, optional) {
		t.Errorf("optional binaries = %v, want %v", got, optional)
	}
	var installable []string
	for _, p := range m.Installable() {
		installable = append(installable, p.Binary)
	}
	slices.Sort(installable)
	wantInstallable := slices.DeleteFunc(slices.Sorted(slices.Values(slices.Concat(required, optional))),
		func(b string) bool { return b == "docker" })
	if !slices.Equal(installable, wantInstallable) {
		t.Errorf("installable binaries = %v, want %v (docker is check-only)", installable, wantInstallable)
	}
	for _, removed := range []string{"uv", "pnpm", "oras", "cosign", "idp"} {
		if _, ok := m.Lookup(removed); ok {
			t.Errorf("%s was dropped from the toolset but is still in the manifest", removed)
		}
	}
	docker, _ := m.Lookup("docker")
	if docker.Installable {
		t.Error("docker must not be installable")
	}
	// The runner image bakes without a token, so nothing may need one.
	for _, p := range m.Packages {
		if p.Private() {
			t.Errorf("%s carries the private marker", p.Name)
		}
	}
}

type manifestParseCase struct {
	name    string
	yaml    string
	version string
	wantErr string
	check   func(t *testing.T, m Manifest)
}

func TestParse(t *testing.T) {
	cases := []manifestParseCase{
		{
			name:    "tiers, binaries and versions",
			version: "v2.60.1\n",
			yaml: "registries:\n  - type: standard\n    ref: v4.320.0\npackages:\n" +
				"  - name: cli/cli@v2.65.0\n    tags: [required, publish]\n" +
				"  - name: docker/cli@v27.4.1\n    tags: [required]\n" +
				"  - name: jqlang/jq@jq-1.7.1\n    tags: [optional]\n" +
				"  - name: stub\n    registry: golem\n    tags: [required]\n",
			check: func(t *testing.T, m Manifest) {
				if m.AquaVersion != "v2.60.1" {
					t.Errorf("AquaVersion = %q", m.AquaVersion)
				}
				got := map[string]string{}
				for _, p := range m.Packages {
					got[p.Binary] = p.Tier.String() + "@" + p.Version
				}
				want := map[string]string{"gh": "required@v2.65.0", "docker": "required@v27.4.1", "jq": "optional@jq-1.7.1",
					"stub": "required@"}
				for k, v := range want {
					if got[k] != v {
						t.Errorf("%s = %q, want %q", k, got[k], v)
					}
				}
				installable := map[string]bool{}
				for _, p := range m.Packages {
					installable[p.Binary] = p.Installable
				}
				if !installable["gh"] || !installable["jq"] || installable["docker"] || installable["stub"] {
					t.Errorf("installable = %v, want docker (external) and stub (gated) excluded", installable)
				}
				if len(m.Registries) != 1 || m.Registries[0]["ref"] != "v4.320.0" {
					t.Errorf("registries = %v", m.Registries)
				}
			},
		},
		{name: "no tier", version: "v1.0.0", yaml: "packages:\n  - name: a/b@v1.0.0\n    tags: [build]\n", wantErr: "exactly one tier"},
		{name: "removed recommended tier", version: "v1.0.0", yaml: "packages:\n  - name: a/b@v1.0.0\n    tags: [recommended]\n", wantErr: "exactly one tier"},
		{name: "required and optional", version: "v1.0.0", yaml: "packages:\n  - name: a/b@v1.0.0\n    tags: [required, optional]\n", wantErr: "has 2"},
		{name: "two tiers", version: "v1.0.0", yaml: "packages:\n  - name: a/b@v1.0.0\n    tags: [required, required]\n", wantErr: "has 2"},
		{name: "old mandatory tag", version: "v1.0.0", yaml: "packages:\n  - name: a/b@v1.0.0\n    tags: [mandatory]\n", wantErr: "exactly one tier"},
		{name: "duplicate binary", version: "v1.0.0", yaml: "packages:\n  - name: a/helm@v1.0.0\n    tags: [required]\n  - name: b/helm@v1.0.0\n    tags: [required]\n", wantErr: "both install \"helm\""},
		{name: "nameless", version: "v1.0.0", yaml: "packages:\n  - tags: [required]\n", wantErr: "no name"},
		{name: "empty aqua version", version: " \n", yaml: "packages: []\n", wantErr: "aqua-version.txt is empty"},
		{name: "bad yaml", version: "v1.0.0", yaml: "packages: [", wantErr: "parse aqua.yaml"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runManifestParseCase(t, tc) })
	}
}

func runManifestParseCase(t *testing.T, tc manifestParseCase) {
	t.Helper()
	m, err := Parse([]byte(tc.yaml), tc.version)
	if tc.wantErr != "" {
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
		}
		return
	}
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tc.check(t, m)
}

func TestTierString(t *testing.T) {
	for _, tier := range Tiers {
		got, ok := ParseTier(tier.String())
		if !ok || got != tier {
			t.Errorf("ParseTier(%q) = %v, %v", tier.String(), got, ok)
		}
	}
	for _, tag := range []string{"mandatory", "recommended"} {
		if _, ok := ParseTier(tag); ok {
			t.Errorf("tag %q must not parse as a tier", tag)
		}
	}
	if got := Tier(9).String(); got != "tier(9)" {
		t.Errorf("Tier(9).String() = %q", got)
	}
}

func TestPackageRefAndLookup(t *testing.T) {
	m, err := Parse([]byte("packages:\n  - name: cli/cli@v2.65.0\n    tags: [required]\n  - name: stub\n    tags: [required]\n"), "v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		lookup  string
		wantRef string
		wantOK  bool
	}{
		{"gh", "cli/cli@v2.65.0", true},
		{"cli/cli", "cli/cli@v2.65.0", true},
		{"stub", "stub", true},
		{"nope", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.lookup, func(t *testing.T) {
			p, ok := m.Lookup(tc.lookup)
			if ok != tc.wantOK || (ok && p.Ref() != tc.wantRef) {
				t.Fatalf("Lookup(%q) = %q, %v; want %q, %v", tc.lookup, p.Ref(), ok, tc.wantRef, tc.wantOK)
			}
		})
	}
}

func TestCheckOnly(t *testing.T) {
	m, err := Parse([]byte("packages:\n  - name: docker/cli@v27.5.1\n    tags: [required]\n  - name: cli/cli@v2.65.0\n    tags: [required]\n  - name: stub\n    tags: [required]\n"), "v1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{"docker": true, "docker/cli": true, "gh": false, "stub": false, "nope": false} {
		if got := m.CheckOnly(name); got != want {
			t.Errorf("CheckOnly(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestFilesMatchEmbedded(t *testing.T) {
	files := Files()
	for name, want := range map[string][]byte{AquaFile: aquaYAML, RegistryFile: registryYAML, PolicyFile: policyYAML} {
		if !bytes.Equal(files[name], want) {
			t.Errorf("Files()[%s] differs from the embedded file", name)
		}
	}
	files[AquaFile][0] = 'X'
	if aquaYAML[0] == 'X' {
		t.Error("Files must return copies, not the embedded slices")
	}
}

// TestAquaPinMeetsTheMinimum guards the aqua the plugin bootstraps against the
// floor it demands of a user's existing aqua: bootstrapping an aqua the plugin
// would then reject as too old must never ship.
func TestAquaPinMeetsTheMinimum(t *testing.T) {
	m, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !strings.HasPrefix(m.AquaMinVersion, "v") {
		t.Fatalf("AquaMinVersion = %q, want a vX.Y.Z floor", m.AquaMinVersion)
	}
	cmp, err := semver.Compare(m.AquaVersion, m.AquaMinVersion)
	if err != nil {
		t.Fatalf("compare %s with %s: %v", m.AquaVersion, m.AquaMinVersion, err)
	}
	if cmp < 0 {
		t.Errorf("aqua-version.txt %s is below aqua-min-version.txt %s", m.AquaVersion, m.AquaMinVersion)
	}
}

func TestStandardRef(t *testing.T) {
	cases := []struct {
		name, yaml, want string
	}{
		{name: "standard", yaml: "registries:\n  - type: standard\n    ref: v4.1.0\npackages: []\n", want: "v4.1.0"},
		{name: "named fork is not standard", yaml: "registries:\n  - type: standard\n    name: fork\n    ref: v1.0.0\npackages: []\n", want: ""},
		{name: "none", yaml: "packages: []\n", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, err := Parse([]byte(tc.yaml), "v2.60.1")
			if err != nil {
				t.Fatal(err)
			}
			if got := m.StandardRef(); got != tc.want {
				t.Errorf("StandardRef = %q, want %q", got, tc.want)
			}
		})
	}
	if m, err := Load(); err != nil || m.StandardRef() == "" {
		t.Errorf("the embedded manifest must pin a standard registry ref (err %v)", err)
	}
}
