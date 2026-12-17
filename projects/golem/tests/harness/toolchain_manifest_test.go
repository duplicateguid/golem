package harness

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseToolchainManifest(t *testing.T) {
	cases := []struct {
		name     string
		manifest string
		want     []ManifestPackage
		wantErr  bool
	}{
		{
			name: "versioned, registry and tags",
			manifest: "packages:\n" +
				"  - name: helm/helm@v3.16.3\n    tags: [required, charts]\n" +
				"  - name: privtool@v1.2.0\n    registry: golem\n    tags: [required, version, private]\n",
			want: []ManifestPackage{
				{Name: "helm/helm", Version: "v3.16.3", Tags: []string{"required", "charts"}},
				{Name: "privtool", Version: "v1.2.0", Registry: "golem", Tags: []string{"required", "version", "private"}},
			},
		},
		{
			name:     "unversioned stub",
			manifest: "packages:\n  - name: idp\n    registry: golem\n",
			want:     []ManifestPackage{{Name: "idp", Registry: "golem"}},
		},
		{name: "no packages", manifest: "registries: []\n", wantErr: true},
		{name: "nameless package", manifest: "packages:\n  - tags: [required]\n", wantErr: true},
		{name: "version without name", manifest: "packages:\n  - name: \"@v1.0.0\"\n", wantErr: true},
		{name: "not yaml", manifest: "packages: [\n", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseToolchainManifest([]byte(tc.manifest))
			if (err != nil) != tc.wantErr {
				t.Fatalf("ParseToolchainManifest() error = %v, wantErr %v", err, tc.wantErr)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseToolchainManifest() = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestFindToolchainManifestPackageAndHasTag(t *testing.T) {
	pkgs := []ManifestPackage{
		{Name: "helm/helm", Version: "v3.16.3", Tags: []string{"required", "charts"}},
		{Name: "helm/helm-docs", Version: "v1.0.0"},
	}
	cases := []struct {
		name    string
		lookup  string
		wantOK  bool
		wantVer string
	}{
		{name: "exact name", lookup: "helm/helm", wantOK: true, wantVer: "v3.16.3"},
		{name: "lookalike is distinct", lookup: "helm/helm-docs", wantOK: true, wantVer: "v1.0.0"},
		{name: "prefix is not a match", lookup: "helm", wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := FindToolchainManifestPackage(pkgs, tc.lookup)
			if ok != tc.wantOK || got.Version != tc.wantVer {
				t.Fatalf("FindToolchainManifestPackage(%q) = %+v, %t; want version %q, %t", tc.lookup, got, ok, tc.wantVer, tc.wantOK)
			}
		})
	}

	if !pkgs[0].HasTag("charts") || pkgs[0].HasTag("chart") || pkgs[1].HasTag("required") {
		t.Fatalf("HasTag disagrees with Tags: %+v", pkgs)
	}
}

// TestToolchainManifestReadsTheRepoFile runs the tb-based helpers against a
// repository root laid out in a temp dir, through EnvRepoRoot.
func TestToolchainManifestReadsTheRepoFile(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".github", "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(root, filepath.FromSlash(ToolchainManifestRelPath))
	if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte("packages:\n  - name: helm/helm@v9.8.7\n    tags: [required]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvRepoRoot, root)

	if got := ToolchainManifestPath(t); got != manifest {
		t.Fatalf("ToolchainManifestPath() = %q, want %q", got, manifest)
	}
	if got := len(ToolchainManifestPackages(t)); got != 1 {
		t.Fatalf("ToolchainManifestPackages() returned %d packages, want 1", got)
	}
	if got := ToolchainManifestPin(t, "helm/helm"); got != "v9.8.7" {
		t.Fatalf("ToolchainManifestPin(helm/helm) = %q, want %q", got, "v9.8.7")
	}
}
