package toolreq

import (
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/mintaka"
)

func TestToolreqNormalize(t *testing.T) {
	tests := []struct{ in, want string }{
		{"v1.2.3", "1.2.3"},
		{"jq-1.7.1", "1.7.1"},
		{" 3.16.3+g3ad2f4a ", "3.16.3"},
		{"1.2.3-rc1", "1.2.3-rc1"},
		{"", ""},
	}
	for _, tc := range tests {
		if got := Normalize(tc.in); got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestToolreqCompare(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.2.3", "1.2.3", 0},
		{"v1.2.3", "1.2.3", 0},
		{"1.7", "1.7.0", 0},
		{"1.2.3+build", "1.2.3", 0},
		{"1.2.3", "1.2.4", -1},
		{"1.10.0", "1.9.0", 1},
		{"2.0.0", "1.99.99", 1},
		{"1.2.3-rc1", "1.2.3", -1},
		{"1.2.3", "1.2.3-rc1", 1},
		{"1.2.3-alpha", "1.2.3-beta", -1},
		{"1.2.3-1", "1.2.3-alpha", -1},
		{"1.2.3-alpha", "1.2.3-1", 1},
		{"1.2.3-2", "1.2.3-10", -1},
		{"1.2.3-alpha", "1.2.3-alpha.1", -1},
		{"1.2.3-alpha.1", "1.2.3-alpha", 1},
		{"1.2.3-alpha.1", "1.2.3-alpha.1", 0},
		{"0.0.0", "0.0.1", -1},
		{"1.2.3-0", "1.2.3-1", -1},
		{"1.2.3-x-y", "1.2.3-x", 1},
	}
	for _, tc := range tests {
		got, err := Compare(tc.a, tc.b)
		if err != nil {
			t.Fatalf("Compare(%q, %q): %v", tc.a, tc.b, err)
		}
		if got != tc.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestToolreqCompareRejectsNonVersions(t *testing.T) {
	for _, bad := range []string{
		"", "1", "1.2.3.4", "1.x.3", "1.2.3-", "garbage",
		"01.2.3", "1.02.3", "1.2.03", "1.2.3-alpha..1", "1.2.3-01", "1.2.3-al_pha", "1.2.3-.", "-1.2.3x",
	} {
		if _, err := Compare(bad, "1.0.0"); err == nil {
			t.Errorf("Compare(%q, 1.0.0) accepted a non-version", bad)
		}
		if _, err := Compare("1.0.0", bad); err == nil {
			t.Errorf("Compare(1.0.0, %q) accepted a non-version", bad)
		}
	}
}

func TestToolreqRangeAndSatisfies(t *testing.T) {
	mintakaReq := Requirement{Binary: "mintaka", Min: "1.2.0"}
	grypeReq := Requirement{Binary: "grype", Min: "0.115.0"}

	if got, want := mintakaReq.Range(), ">=1.2.0"; got != want {
		t.Errorf("mintaka Range() = %q, want %q", got, want)
	}
	if got, want := grypeReq.Range(), ">=0.115.0"; got != want {
		t.Errorf("grype Range() = %q, want %q", got, want)
	}

	tests := []struct {
		name  string
		req   Requirement
		found string
		want  bool
	}{
		{"at min", mintakaReq, "1.2.0", true},
		{"v-prefixed", mintakaReq, "v1.2.1", true},
		{"next major is not flagged", mintakaReq, "2.0.0", true},
		{"far future major is not flagged", mintakaReq, "99.1.0", true},
		{"below min", mintakaReq, "1.1.6", false},
		{"pre-release of min is below it", mintakaReq, "1.2.0-rc1", false},
		{"pre-release of a later major is above min", mintakaReq, "2.0.0-rc1", true},
		{"pre-release inside the range is in", mintakaReq, "1.5.0-rc1", true},
		{"0.x minor bump", grypeReq, "0.116.0", true},
		{"0.x reaching 1.0 is not flagged", grypeReq, "1.0.0", true},
		{"0.x below min", grypeReq, "0.87.0", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.req.Satisfies(tc.found)
			if err != nil {
				t.Fatalf("Satisfies(%q): %v", tc.found, err)
			}
			if got != tc.want {
				t.Errorf("Satisfies(%q) = %v, want %v", tc.found, got, tc.want)
			}
		})
	}
	if _, err := mintakaReq.Satisfies("nonsense"); err == nil {
		t.Error("Satisfies accepted a non-version")
	}
	if _, err := (Requirement{Min: "bad"}).Satisfies("1.0.0"); err == nil {
		t.Error("Satisfies accepted a requirement with an unparseable Min")
	}
}

// TestToolreqTableIsWellFormed guards every row: a known binary, an operation,
// a parseable minimum, a repo, a tag format, and a download template
// that renders on every platform the CLI may run on.
func TestToolreqTableIsWellFormed(t *testing.T) {
	platforms := []Platform{
		{OS: "linux", Arch: "amd64"}, {OS: "linux", Arch: "arm64"},
		{OS: "darwin", Arch: "amd64"}, {OS: "darwin", Arch: "arm64"},
	}
	seen := map[string]bool{}
	for _, r := range All() {
		t.Run(r.Binary, func(t *testing.T) {
			if seen[r.Binary] {
				t.Fatalf("duplicate binary %q", r.Binary)
			}
			seen[r.Binary] = true
			if len(r.Operations) == 0 {
				t.Error("no operations: the tool would never be checked")
			}
			if _, err := Compare(r.Min, "0.0.0"); err != nil {
				t.Errorf("minimum %q is unparseable: %v", r.Min, err)
			}
			if r.Range() != ">="+r.Min {
				t.Errorf("Range() = %q, want a bare minimum", r.Range())
			}
			if !strings.Contains(r.Repo, "/") || !strings.Contains(r.TagFormat, "%s") {
				t.Errorf("repo %q / tag format %q malformed", r.Repo, r.TagFormat)
			}
			if !strings.HasSuffix(r.AssetPattern, ".tar.gz") {
				t.Errorf("asset %q is not a tarball, which the manual hint says to extract", r.AssetPattern)
			}
			for _, p := range platforms {
				if cmd := ManualCommand(r, p); strings.HasPrefix(cmd, "download ") {
					t.Errorf("%s/%s: template did not render: %s", p.OS, p.Arch, cmd)
				}
			}
		})
	}
}

// TestToolreqRequiredSet pins the binary set core checks up front: only the
// tools core cannot work without.
func TestToolreqRequiredSet(t *testing.T) {
	want := []string{"task", "syft", "grype", "mintaka"}
	all := All()
	if len(all) != len(want) {
		t.Fatalf("got %d requirements, want %d", len(all), len(want))
	}
	for i, r := range all {
		if r.Binary != want[i] {
			t.Errorf("row %d = %q, want %q", i, r.Binary, want[i])
		}
	}
}

// TestMintakaRequirementMatchesCompatibleMajor keeps mintaka's minimum on the
// major internal/mintaka's repo-version JSON contract is built against. The
// range itself has no upper bound, so MintakaSkewCheck is what rejects a major
// the CLI cannot parse.
func TestMintakaRequirementMatchesCompatibleMajor(t *testing.T) {
	r, ok := Lookup("mintaka")
	if !ok {
		t.Fatal("mintaka is not a requirement")
	}
	minV, err := parseVersion(r.Min)
	if err != nil {
		t.Fatalf("mintaka Min %q: %v", r.Min, err)
	}
	if minV.core[0] != mintaka.CompatibleMajor {
		t.Errorf("mintaka Min major = %d, want CompatibleMajor %d", minV.core[0], mintaka.CompatibleMajor)
	}
	if !r.Private {
		t.Error("mintaka must be marked private: its repository needs a token to download")
	}
}

func TestToolreqScoping(t *testing.T) {
	if got := len(For(nil)); got != len(All()) {
		t.Errorf("For(nil) = %d requirements, want all %d", got, len(All()))
	}
	sbom := For([]Operation{OpSBOM})
	if len(sbom) != 1 || sbom[0].Binary != "syft" {
		t.Errorf("For(sbom) = %+v, want only syft", sbom)
	}
	tests := []struct {
		ops    []Operation
		binary string
		want   bool
	}{
		{[]Operation{OpVersion}, "mintaka", true},
		{[]Operation{OpVersion}, "task", false},
		{[]Operation{OpBuild}, "task", true},
		{nil, "grype", true},
		{[]Operation{OpBuild}, "nonexistent", false},
	}
	for _, tc := range tests {
		if got := Requires(tc.ops, tc.binary); got != tc.want {
			t.Errorf("Requires(%v, %q) = %v, want %v", tc.ops, tc.binary, got, tc.want)
		}
	}
	if _, ok := Lookup("nonexistent"); ok {
		t.Error("Lookup found a nonexistent binary")
	}
}

func TestToolreqOperationStrings(t *testing.T) {
	seen := map[string]bool{}
	for _, op := range AllOperations() {
		s := op.String()
		if strings.HasPrefix(s, "Operation(") || seen[s] {
			t.Errorf("operation %d has bad or duplicate spelling %q", int(op), s)
		}
		seen[s] = true
	}
	if got := Operation(99).String(); got != "Operation(99)" {
		t.Errorf("unknown operation String() = %q", got)
	}
}

func TestToolreqHint(t *testing.T) {
	mintakaReq, _ := Lookup("mintaka")
	syftReq, _ := Lookup("syft")
	linux := Platform{OS: "linux", Arch: "amd64"}
	mac := Platform{OS: "darwin", Arch: "arm64"}

	tests := []struct {
		name string
		reqs []Requirement
		opts HintOptions
		want string
	}{
		{name: "none", want: ""},
		{
			name: "linux offers the plugin first",
			reqs: []Requirement{mintakaReq},
			opts: HintOptions{Platform: linux},
			want: "→ gol plugin install tools && gol tools install mintaka\n" +
				"  or download manually: gh release download v1.2.0 --repo duplicateguid/mintaka --pattern 'mintaka_1.2.0_linux_amd64.tar.gz' (then extract `mintaka` onto your PATH)",
		},
		{
			name: "other platforms get only the manual download",
			reqs: []Requirement{mintakaReq, syftReq},
			opts: HintOptions{Platform: mac},
			want: "→ download manually: gh release download v1.2.0 --repo duplicateguid/mintaka --pattern 'mintaka_1.2.0_darwin_arm64.tar.gz' (then extract `mintaka` onto your PATH)\n" +
				"  or download manually: gh release download v1.46.0 --repo anchore/syft --pattern 'syft_1.46.0_darwin_arm64.tar.gz' (then extract `syft` onto your PATH)",
		},
		{
			name: "CI adds the image guidance",
			reqs: []Requirement{syftReq},
			opts: HintOptions{Platform: linux, CI: true},
			want: "→ gol plugin install tools && gol tools install syft\n" +
				"  or download manually: gh release download v1.46.0 --repo anchore/syft --pattern 'syft_1.46.0_linux_amd64.tar.gz' (then extract `syft` onto your PATH)\n" +
				"  → " + CIImageHint,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Hint(tc.reqs, tc.opts); got != tc.want {
				t.Errorf("Hint() =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func TestToolreqPluginInstallCommand(t *testing.T) {
	tests := []struct {
		name string
		bins []string
		want string
	}{
		{name: "one bin", bins: []string{"mintaka"}, want: "gol plugin install tools && gol tools install mintaka"},
		{name: "several bins", bins: []string{"syft", "grype"}, want: "gol plugin install tools && gol tools install syft grype"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := PluginInstallCommand(tc.bins); got != tc.want {
				t.Errorf("PluginInstallCommand(%v) = %q, want %q", tc.bins, got, tc.want)
			}
		})
	}
}

func TestToolreqManualCommandShapes(t *testing.T) {
	linux := Platform{OS: "linux", Arch: "amd64"}
	mac := Platform{OS: "darwin", Arch: "arm64"}
	tests := []struct {
		binary string
		p      Platform
		want   string
	}{
		{"task", linux, "gh release download v3.40.0 --repo go-task/task --pattern 'task_linux_amd64.tar.gz'"},
		{"grype", mac, "gh release download v0.115.0 --repo anchore/grype --pattern 'grype_0.115.0_darwin_arm64.tar.gz'"},
	}
	for _, tc := range tests {
		r, ok := Lookup(tc.binary)
		if !ok {
			t.Fatalf("no requirement for %s", tc.binary)
		}
		if got := ManualCommand(r, tc.p); got != tc.want {
			t.Errorf("ManualCommand(%s, %v) = %q, want %q", tc.binary, tc.p, got, tc.want)
		}
	}
}

func TestToolreqManualCommandFallsBackOnBadTemplate(t *testing.T) {
	tests := []Requirement{
		{Binary: "x", Min: "1.0.0", Repo: "o/x", TagFormat: tagV, AssetPattern: "{{.Nope}}"},
		{Binary: "x", Min: "1.0.0", Repo: "o/x", TagFormat: tagV, AssetPattern: "{{"},
	}
	for _, r := range tests {
		got := ManualCommand(r, Platform{OS: "linux", Arch: "amd64"})
		if want := "download x from https://github.com/o/x/releases/tag/v1.0.0"; got != want {
			t.Errorf("ManualCommand fallback = %q, want %q", got, want)
		}
	}
}

func TestToolreqDigestIsStable(t *testing.T) {
	a, b := Digest(), Digest()
	if a != b || !strings.HasPrefix(a, "sha256:") {
		t.Errorf("Digest() unstable or malformed: %q vs %q", a, b)
	}
}

func TestToolreqPluginAvailability(t *testing.T) {
	if !PluginAvailable(Platform{OS: "linux", Arch: "amd64"}) {
		t.Error("linux/amd64 must offer the plugin")
	}
	if PluginAvailable(Platform{OS: "darwin", Arch: "arm64"}) {
		t.Error("darwin/arm64 has no published plugin")
	}
	if CurrentPlatform().OS == "" {
		t.Error("CurrentPlatform() has no OS")
	}
}

// TestToolreqDigestTracksMin pins that the digest still tracks Min and
// operations, so a changed minimum re-keys the preflight success stamp.
func TestToolreqDigestTracksMin(t *testing.T) {
	before := Digest()
	orig := requirements[0].Min
	requirements[0].Min = "9.9.9"
	t.Cleanup(func() { requirements[0].Min = orig })
	if Digest() == before {
		t.Error("Digest() did not change when a minimum changed")
	}
}
