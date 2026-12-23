package chartprofile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testCharts is the closed chart set the guard validates against: the same set
// a deploy would install, sorted as the errors render it.
var testCharts = []string{"pki-stack-config", "other-chart"}

// knownChartsLine is the enumeration appended to every unresolvable-file error.
const knownChartsLine = "\n  known charts: other-chart, pki-stack-config"

// seedTree materialises a repo-relative tree beneath root. A key ending in "/"
// creates an empty directory; every other key creates a file holding content,
// creating parent directories as needed.
func seedTree(t *testing.T, root string, entries map[string]string) {
	t.Helper()
	for rel, content := range entries {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if strings.HasSuffix(rel, "/") {
			mkdirAllOrFail(t, path)
			continue
		}
		mkdirAllOrFail(t, filepath.Dir(path))
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
}

// mkdirAllOrFail creates dir and every missing parent, failing the test rather
// than returning an error, so seeding never reports a fault as a test outcome.
func mkdirAllOrFail(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
}

// TestResolve_SilentlySkipsAMistypedOverrideFile is the defect this guard
// exists to close, demonstrated end to end on the resolver alone.
//
// A single transposed character in an override file name makes that file
// resolve to no chart. The resolver is right to say nothing — it answers one
// (cluster, profile, chart) question at a time and the answer really is "no
// override file for this chart". The damage is that nothing else looks: the
// profile still applies to every other chart, so the deploy succeeds with the
// mistyped chart on its own values, exits 0, and the typo sits in a file name
// nobody re-reads.
//
// The first two assertions pin that behaviour as it exists today — they pass
// before and after this change, because Resolve is deliberately unchanged. The
// last one is the change: the same tree must be a hard error naming the file.
func TestResolve_SilentlySkipsAMistypedOverrideFile(t *testing.T) {
	root := t.TempDir()
	seedTree(t, root, map[string]string{
		// One transposed character: pki-stak-config, not pki-stack-config.
		"chart-overrides/dev/qa-example-1/pki-stak-config-overrides.yaml": "pkiMode: selfsigned\n",
		"chart-overrides/dev/qa-example-1/other-chart-overrides.yaml":     "replicas: 9\n",
	})

	// The mistyped chart resolves to nothing at all, with no error: a deploy
	// proceeds with the chart's own values.
	got, err := Resolve(root, testCluster, testProfile, testChart)
	if err != nil {
		t.Fatalf("Resolve(%q) error = %v, want nil", testChart, err)
	}
	if len(got) != 0 {
		t.Fatalf("Resolve(%q) = %+v, want no files: the silent skip this test documents is gone", testChart, got)
	}

	// Meanwhile the profile still applies to every other chart, which is what
	// makes the resulting deploy look correct.
	got, err = Resolve(root, testCluster, testProfile, "other-chart")
	if err != nil {
		t.Fatalf(`Resolve("other-chart") error = %v, want nil`, err)
	}
	if len(got) != 1 {
		t.Fatalf(`Resolve("other-chart") = %+v, want exactly one file`, got)
	}

	// The guard is what turns that silent skip into a hard failure.
	err = Validate(root, testCluster, testProfile, testCharts)
	if err == nil {
		t.Fatal("Validate() error = nil: the partial miss is still silent")
	}
	want := `override file "chart-overrides/dev/qa-example-1/pki-stak-config-overrides.yaml" ` +
		`does not match any known chart (did you mean "pki-stack-config"?)` + knownChartsLine
	if err.Error() != want {
		t.Errorf("Validate() error =\n%s\nwant:\n%s", err.Error(), want)
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name string
		// tree is seeded beneath the repo root before validating.
		tree    map[string]string
		cluster string
		profile string
		charts  []string
		// wantErr is the complete expected error message; empty means the tree
		// must validate cleanly.
		wantErr string
	}{
		{
			name: "E1 unknown profile names both identifiers and enumerates what exists",
			tree: map[string]string{
				"chart-overrides/dev/default/pki-stack-config-overrides.yaml":    "a: 1\n",
				"chart-overrides/dev/weekly/pki-stack-config-overrides.yaml":     "a: 2\n",
				"chart-overrides/dev/selfsigned/pki-stack-config-overrides.yaml": "a: 3\n",
			},
			cluster: testCluster,
			profile: "qa-exmaple-1",
			charts:  testCharts,
			wantErr: `profile "qa-exmaple-1" not found for cluster "dev"` +
				"\n  expected: chart-overrides/dev/qa-exmaple-1/" +
				"\n  available: default, selfsigned, weekly",
		},
		{
			name: "E1 enumeration lists default first, then the rest sorted",
			tree: map[string]string{
				"chart-overrides/dev/weekly/pki-stack-config-overrides.yaml":             "a: 1\n",
				"chart-overrides/dev/adcs/pki-stack-config-overrides.yaml":               "a: 2\n",
				"chart-overrides/dev/default/pki-stack-config-overrides.yaml":            "a: 3\n",
				"chart-overrides/dev/adcs-no-disruptive/pki-stack-config-overrides.yaml": "a: 4\n",
			},
			cluster: testCluster,
			profile: "nope",
			charts:  testCharts,
			wantErr: `profile "nope" not found for cluster "dev"` +
				"\n  expected: chart-overrides/dev/nope/" +
				"\n  available: default, adcs, adcs-no-disruptive, weekly",
		},
		{
			name:    "E1 cluster with no profile tree at all still says what is missing",
			tree:    map[string]string{"chart-overrides/hub/default/pki-stack-config-overrides.yaml": "a: 1\n"},
			cluster: testCluster,
			profile: testProfile,
			charts:  testCharts,
			wantErr: `profile "qa-example-1" not found for cluster "dev"` +
				"\n  expected: chart-overrides/dev/qa-example-1/" +
				"\n  available: none — chart-overrides/dev/ has no profile directories",
		},
		{
			name:    "E2 a profile directory with no override files errors",
			tree:    map[string]string{"chart-overrides/dev/qa-example-1/": ""},
			cluster: testCluster,
			profile: testProfile,
			charts:  testCharts,
			wantErr: `profile "qa-example-1" for cluster "dev" contains no override file for any known chart` +
				"\n  directory: chart-overrides/dev/qa-example-1/" +
				"\n  expected at least one <chart>-overrides.yaml" + knownChartsLine,
		},
		{
			name:    "E2 applies to default when it is the profile that was named",
			tree:    map[string]string{"chart-overrides/dev/default/": ""},
			cluster: testCluster,
			profile: DefaultProfile,
			charts:  testCharts,
			wantErr: `profile "default" for cluster "dev" contains no override file for any known chart` +
				"\n  directory: chart-overrides/dev/default/" +
				"\n  expected at least one <chart>-overrides.yaml" + knownChartsLine,
		},
		{
			name: "E3 one good file and one typo'd file is a hard error naming the file",
			tree: map[string]string{
				"chart-overrides/dev/qa-example-1/other-chart-overrides.yaml":     "a: 1\n",
				"chart-overrides/dev/qa-example-1/pki-stak-config-overrides.yaml": "a: 2\n",
			},
			cluster: testCluster,
			profile: testProfile,
			charts:  testCharts,
			wantErr: `override file "chart-overrides/dev/qa-example-1/pki-stak-config-overrides.yaml" ` +
				`does not match any known chart (did you mean "pki-stack-config"?)` + knownChartsLine,
		},
		{
			name: "E3 applies to the default directory too, with no profile named",
			tree: map[string]string{
				"chart-overrides/dev/default/pki-stack-config-overrides.yaml": "a: 1\n",
				"chart-overrides/dev/default/othr-chart-overrides.yaml":       "a: 2\n",
			},
			cluster: testCluster,
			profile: "",
			charts:  testCharts,
			wantErr: `override file "chart-overrides/dev/default/othr-chart-overrides.yaml" ` +
				`does not match any known chart (did you mean "other-chart"?)` + knownChartsLine,
		},
		{
			name: "E3 the default layer is checked before the named profile",
			tree: map[string]string{
				"chart-overrides/dev/default/stray.yaml":                           "a: 1\n",
				"chart-overrides/dev/qa-example-1/pki-stack-config-overrides.yaml": "a: 2\n",
			},
			cluster: testCluster,
			profile: testProfile,
			charts:  testCharts,
			wantErr: `override file "chart-overrides/dev/default/stray.yaml" does not match any known chart` +
				knownChartsLine,
		},
		{
			name: "E3 reports the first offender in directory order, deterministically",
			tree: map[string]string{
				"chart-overrides/dev/qa-example-1/aaa-stray.yaml":                  "a: 1\n",
				"chart-overrides/dev/qa-example-1/zzz-stray.yaml":                  "a: 2\n",
				"chart-overrides/dev/qa-example-1/pki-stack-config-overrides.yaml": "a: 3\n",
			},
			cluster: testCluster,
			profile: testProfile,
			charts:  testCharts,
			wantErr: `override file "chart-overrides/dev/qa-example-1/aaa-stray.yaml" does not match any known chart` +
				knownChartsLine,
		},
		{
			name: "E3 a file with no plausible chart offers no suggestion",
			tree: map[string]string{
				"chart-overrides/dev/qa-example-1/README.md":                       "notes\n",
				"chart-overrides/dev/qa-example-1/pki-stack-config-overrides.yaml": "a: 1\n",
			},
			cluster: testCluster,
			profile: testProfile,
			charts:  testCharts,
			wantErr: `override file "chart-overrides/dev/qa-example-1/README.md" does not match any known chart` +
				knownChartsLine,
		},
		{
			name: "E3 a subdirectory inside a profile directory is an offender too",
			tree: map[string]string{
				"chart-overrides/dev/qa-example-1/nested/":                         "",
				"chart-overrides/dev/qa-example-1/pki-stack-config-overrides.yaml": "a: 1\n",
			},
			cluster: testCluster,
			profile: testProfile,
			charts:  testCharts,
			wantErr: `override file "chart-overrides/dev/qa-example-1/nested" does not match any known chart` +
				knownChartsLine,
		},
		{
			name: "an entry named for a known chart that is not a regular file errors",
			tree: map[string]string{
				"chart-overrides/dev/qa-example-1/pki-stack-config-overrides.yaml/": "",
			},
			cluster: testCluster,
			profile: testProfile,
			charts:  testCharts,
			wantErr: "override file chart-overrides/dev/qa-example-1/pki-stack-config-overrides.yaml " +
				"is not a regular file",
		},
		{
			name:    "with no known charts every override file is unresolvable",
			tree:    map[string]string{"chart-overrides/dev/default/pki-stack-config-overrides.yaml": "a: 1\n"},
			cluster: testCluster,
			profile: "",
			charts:  nil,
			wantErr: `override file "chart-overrides/dev/default/pki-stack-config-overrides.yaml" ` +
				"does not match any known chart\n  known charts: none",
		},
		{
			name: "a fully populated tree validates",
			tree: map[string]string{
				"chart-overrides/dev/default/pki-stack-config-overrides.yaml":      "a: 1\n",
				"chart-overrides/dev/default/other-chart-overrides.yaml":           "a: 2\n",
				"chart-overrides/dev/qa-example-1/pki-stack-config-overrides.yaml": "a: 3\n",
			},
			cluster: testCluster,
			profile: testProfile,
			charts:  testCharts,
		},
		{
			name:    "a profile covering only some charts validates",
			tree:    map[string]string{"chart-overrides/dev/qa-example-1/other-chart-overrides.yaml": "a: 1\n"},
			cluster: testCluster,
			profile: testProfile,
			charts:  testCharts,
		},
		{
			name:    "the default layer alone validates when no profile is named",
			tree:    map[string]string{"chart-overrides/dev/default/pki-stack-config-overrides.yaml": "a: 1\n"},
			cluster: testCluster,
			profile: "",
			charts:  testCharts,
		},
		{
			name:    "no override tree at all validates when no profile is named",
			tree:    map[string]string{"helm-charts/pki-stack-config/": ""},
			cluster: testCluster,
			profile: "",
			charts:  testCharts,
		},
		{
			name:    "an empty default directory is legal when no profile is named",
			tree:    map[string]string{"chart-overrides/dev/default/": ""},
			cluster: testCluster,
			profile: "",
			charts:  testCharts,
		},
		{
			name:    "profile default validates against a populated default layer",
			tree:    map[string]string{"chart-overrides/dev/default/pki-stack-config-overrides.yaml": "a: 1\n"},
			cluster: testCluster,
			profile: DefaultProfile,
			charts:  testCharts,
		},
		{
			name:    "an empty cluster name is rejected before any directory is read",
			cluster: "",
			profile: testProfile,
			charts:  testCharts,
			wantErr: "cluster name must not be empty",
		},
		{
			name:    "a traversing profile name is rejected before any directory is read",
			cluster: testCluster,
			profile: "../etc",
			charts:  testCharts,
			wantErr: `invalid profile name "../etc": must be a single path segment`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			seedTree(t, root, tt.tree)

			err := Validate(root, tt.cluster, tt.profile, tt.charts)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate() error = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate() error = nil, want:\n%s", tt.wantErr)
			}
			if err.Error() != tt.wantErr {
				t.Errorf("Validate() error =\n%s\nwant:\n%s", err.Error(), tt.wantErr)
			}
		})
	}
}

// TestValidate_ReadFailureIsAnError covers a profile tree that cannot be read at
// all. The fault is induced structurally — a regular file where the cluster
// directory belongs, which makes reading below it fail with ENOTDIR — because CI
// runs as uid 0, where chmod cannot produce a permission error.
func TestValidate_ReadFailureIsAnError(t *testing.T) {
	root := t.TempDir()
	seedTree(t, root, map[string]string{"chart-overrides/dev": "not a directory\n"})

	err := Validate(root, testCluster, testProfile, testCharts)
	if err == nil {
		t.Fatal("Validate() error = nil, want a read failure naming the directory")
	}
	if !strings.Contains(err.Error(), "chart-overrides/dev/default") {
		t.Errorf("Validate() error = %q, want it to name chart-overrides/dev/default", err.Error())
	}
}

// TestValidate_DoesNotWrite asserts the guard is read-only: validating a tree
// must leave every path, mode and byte of that tree unchanged, including for the
// directories it listed and the ones it looked for and did not find.
func TestValidate_DoesNotWrite(t *testing.T) {
	root := t.TempDir()
	seedTree(t, root, map[string]string{
		"chart-overrides/dev/default/pki-stack-config-overrides.yaml": "a: 1\n",
		"chart-overrides/dev/qa-example-1/other-chart-overrides.yaml": "a: 2\n",
	})

	before := snapshotTree(t, root)
	if err := Validate(root, testCluster, testProfile, testCharts); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if after := snapshotTree(t, root); after != before {
		t.Errorf("Validate() modified the tree:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestAvailableProfiles(t *testing.T) {
	tests := []struct {
		name    string
		tree    map[string]string
		cluster string
		want    []string
	}{
		{
			name:    "no cluster directory yields nothing",
			tree:    map[string]string{"chart-overrides/hub/default/": ""},
			cluster: testCluster,
			want:    nil,
		},
		{
			name: "default is hoisted first and the rest are sorted",
			tree: map[string]string{
				"chart-overrides/dev/weekly/":     "",
				"chart-overrides/dev/adcs/":       "",
				"chart-overrides/dev/default/":    "",
				"chart-overrides/dev/selfsigned/": "",
			},
			cluster: testCluster,
			want:    []string{"default", "adcs", "selfsigned", "weekly"},
		},
		{
			name: "a cluster without a default layer lists only what exists",
			tree: map[string]string{
				"chart-overrides/dev/weekly/": "",
				"chart-overrides/dev/adcs/":   "",
			},
			cluster: testCluster,
			want:    []string{"adcs", "weekly"},
		},
		{
			name:    "files beside the profile directories are not profiles",
			tree:    map[string]string{"chart-overrides/dev/README.md": "notes\n", "chart-overrides/dev/adcs/": ""},
			cluster: testCluster,
			want:    []string{"adcs"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			seedTree(t, root, tt.tree)

			got, err := AvailableProfiles(root, tt.cluster)
			if err != nil {
				t.Fatalf("AvailableProfiles() error = %v, want nil", err)
			}
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("AvailableProfiles() = %v, want %v", got, tt.want)
			}
		})
	}
}
