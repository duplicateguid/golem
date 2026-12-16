package chartprofile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testCluster = "dev"
	testProfile = "qa-example-1"
	testChart   = "pki-stack-config"
)

// writeOverride creates chart-overrides/<cluster>/<profile>/<chart>-overrides.yaml
// under root with the given content, creating parent directories as needed.
func writeOverride(t *testing.T, root, cluster, profile, chart, content string) string {
	t.Helper()
	dir := filepath.Join(root, RootDir, cluster, profile)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	path := filepath.Join(dir, FileName(chart))
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// wantFile is the expected shape of one resolved file.
type wantFile struct {
	layer   Layer
	profile string
	path    string
}

func TestResolve(t *testing.T) {
	defaultPath := slashPath(RootDir, testCluster, DefaultProfile, FileName(testChart))
	profilePath := slashPath(RootDir, testCluster, testProfile, FileName(testChart))

	tests := []struct {
		name string
		// seed creates the override tree under root.
		seed    func(t *testing.T, root string)
		cluster string
		profile string
		chart   string
		want    []wantFile
	}{
		{
			name: "both layers present resolve default first then profile",
			seed: func(t *testing.T, root string) {
				writeOverride(t, root, testCluster, DefaultProfile, testChart, "a: 1\n")
				writeOverride(t, root, testCluster, testProfile, testChart, "a: 2\n")
			},
			cluster: testCluster,
			profile: testProfile,
			want: []wantFile{
				{layer: LayerDefault, profile: DefaultProfile, path: defaultPath},
				{layer: LayerProfile, profile: testProfile, path: profilePath},
			},
		},
		{
			name: "default only",
			seed: func(t *testing.T, root string) {
				writeOverride(t, root, testCluster, DefaultProfile, testChart, "a: 1\n")
			},
			cluster: testCluster,
			profile: testProfile,
			want:    []wantFile{{layer: LayerDefault, profile: DefaultProfile, path: defaultPath}},
		},
		{
			name: "profile only",
			seed: func(t *testing.T, root string) {
				writeOverride(t, root, testCluster, testProfile, testChart, "a: 2\n")
			},
			cluster: testCluster,
			profile: testProfile,
			want:    []wantFile{{layer: LayerProfile, profile: testProfile, path: profilePath}},
		},
		{
			name: "neither layer present resolves to empty",
			seed: func(t *testing.T, root string) {
				writeOverride(t, root, testCluster, DefaultProfile, "other-chart", "a: 1\n")
			},
			cluster: testCluster,
			profile: testProfile,
			want:    nil,
		},
		{
			name:    "unknown cluster resolves to empty",
			seed:    func(t *testing.T, root string) { writeOverride(t, root, "hub", DefaultProfile, testChart, "a: 1\n") },
			cluster: "no-such-cluster",
			profile: testProfile,
			want:    nil,
		},
		{
			name: "profile default is idempotent and yields the default layer only",
			seed: func(t *testing.T, root string) {
				writeOverride(t, root, testCluster, DefaultProfile, testChart, "a: 1\n")
				writeOverride(t, root, testCluster, testProfile, testChart, "a: 2\n")
			},
			cluster: testCluster,
			profile: DefaultProfile,
			want:    []wantFile{{layer: LayerDefault, profile: DefaultProfile, path: defaultPath}},
		},
		{
			name: "empty profile yields the default layer only",
			seed: func(t *testing.T, root string) {
				writeOverride(t, root, testCluster, DefaultProfile, testChart, "a: 1\n")
				writeOverride(t, root, testCluster, testProfile, testChart, "a: 2\n")
			},
			cluster: testCluster,
			profile: "",
			want:    []wantFile{{layer: LayerDefault, profile: DefaultProfile, path: defaultPath}},
		},
		{
			name: "profile file for a different chart is not picked up",
			seed: func(t *testing.T, root string) {
				writeOverride(t, root, testCluster, DefaultProfile, testChart, "a: 1\n")
				writeOverride(t, root, testCluster, testProfile, "pki-stak-config", "a: 2\n")
			},
			cluster: testCluster,
			profile: testProfile,
			want:    []wantFile{{layer: LayerDefault, profile: DefaultProfile, path: defaultPath}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			tt.seed(t, root)

			chart := tt.chart
			if chart == "" {
				chart = testChart
			}

			got, err := Resolve(root, tt.cluster, tt.profile, chart)
			if err != nil {
				t.Fatalf("Resolve() error = %v, want nil", err)
			}
			assertFiles(t, got, tt.want)
		})
	}
}

// assertFiles compares resolved files against the expected sequence, order
// included: the order is the contract, since it is what Helm applies.
func assertFiles(t *testing.T, got []File, want []wantFile) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("Resolve() returned %d files, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i].Layer != want[i].layer {
			t.Errorf("file %d layer = %v, want %v", i, got[i].Layer, want[i].layer)
		}
		if got[i].Profile != want[i].profile {
			t.Errorf("file %d profile = %q, want %q", i, got[i].Profile, want[i].profile)
		}
		if got[i].Path != want[i].path {
			t.Errorf("file %d path = %q, want %q", i, got[i].Path, want[i].path)
		}
	}
}

func TestResolve_InvalidNames(t *testing.T) {
	tests := []struct {
		name    string
		cluster string
		profile string
		chart   string
		wantSub string
	}{
		{name: "empty cluster", cluster: "", profile: testProfile, chart: testChart, wantSub: "cluster name must not be empty"},
		{name: "empty chart", cluster: testCluster, profile: testProfile, chart: "", wantSub: "chart name must not be empty"},
		{name: "cluster with slash", cluster: "a/b", profile: testProfile, chart: testChart, wantSub: `invalid cluster name "a/b"`},
		{name: "profile traversal", cluster: testCluster, profile: "..", chart: testChart, wantSub: `invalid profile name ".."`},
		{name: "profile with slash", cluster: testCluster, profile: "../etc", chart: testChart, wantSub: `invalid profile name "../etc"`},
		{name: "profile with backslash", cluster: testCluster, profile: `a\b`, chart: testChart, wantSub: `invalid profile name`},
		{name: "chart dot", cluster: testCluster, profile: testProfile, chart: ".", wantSub: `invalid chart name "."`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Resolve(t.TempDir(), tt.cluster, tt.profile, tt.chart)
			if err == nil {
				t.Fatalf("Resolve() error = nil, want error containing %q (got %+v)", tt.wantSub, got)
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("Resolve() error = %q, want it to contain %q", err.Error(), tt.wantSub)
			}
		})
	}
}

// TestResolve_FilesystemFaults covers the two ways a tree can be broken rather
// than merely empty. Both must be hard errors naming the path: silently
// resolving to "no overrides" is the silent-green failure this feature exists to
// prevent.
//
// The faults are induced structurally (a regular file where a directory is
// expected, and a directory where the override file is expected) because CI runs
// as uid 0, where chmod cannot produce a permission error.
func TestResolve_FilesystemFaults(t *testing.T) {
	tests := []struct {
		name    string
		seed    func(t *testing.T, root string)
		wantSub string
	}{
		{
			name: "cluster path is a regular file",
			seed: func(t *testing.T, root string) {
				if err := os.MkdirAll(filepath.Join(root, RootDir), 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
				if err := os.WriteFile(filepath.Join(root, RootDir, testCluster), []byte("not a dir"), 0o600); err != nil {
					t.Fatalf("write: %v", err)
				}
			},
			wantSub: "resolving override file chart-overrides/dev/default/" + FileName(testChart),
		},
		{
			name: "override path is a directory",
			seed: func(t *testing.T, root string) {
				dir := filepath.Join(root, RootDir, testCluster, DefaultProfile, FileName(testChart))
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("mkdir: %v", err)
				}
			},
			wantSub: "is not a regular file",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			tt.seed(t, root)

			got, err := Resolve(root, testCluster, testProfile, testChart)
			if err == nil {
				t.Fatalf("Resolve() error = nil, want error containing %q (got %+v)", tt.wantSub, got)
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("Resolve() error = %q, want it to contain %q", err.Error(), tt.wantSub)
			}
		})
	}
}

func TestDirAndFileName(t *testing.T) {
	tests := []struct {
		name     string
		got      string
		want     string
		wantDesc string
	}{
		{name: "Dir default", got: Dir("dev", DefaultProfile), want: "chart-overrides/dev/default"},
		{name: "Dir profile", got: Dir("dev", testProfile), want: "chart-overrides/dev/qa-example-1"},
		{name: "FileName", got: FileName(testChart), want: "pki-stack-config-overrides.yaml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}

func TestLayerString(t *testing.T) {
	tests := []struct {
		name  string
		layer Layer
		want  string
	}{
		{name: "default", layer: LayerDefault, want: "default"},
		{name: "profile", layer: LayerProfile, want: "profile"},
		{name: "out of range", layer: Layer(42), want: "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.layer.String(); got != tt.want {
				t.Errorf("Layer(%d).String() = %q, want %q", tt.layer, got, tt.want)
			}
		})
	}
}

// TestResolve_DoesNotWrite asserts the resolver is read-only: resolving against
// a tree must leave that tree byte-identical, including for the paths it looked
// for and did not find.
func TestResolve_DoesNotWrite(t *testing.T) {
	root := t.TempDir()
	writeOverride(t, root, testCluster, DefaultProfile, testChart, "a: 1\n")

	before := snapshotTree(t, root)
	if _, err := Resolve(root, testCluster, testProfile, testChart); err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if after := snapshotTree(t, root); after != before {
		t.Errorf("Resolve() modified the tree:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}
