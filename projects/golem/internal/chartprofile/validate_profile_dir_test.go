package chartprofile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestValidateProfileDirIsIndependentOfTheChartSet pins the property that is
// the entire reason ValidateProfileDir exists alongside Validate.
//
// Validate rejects an override file that resolves to no chart under helm-charts/.
// The --repo deploy path cannot ask that question: `deploy chart --repo <r>
// --version <v>` installs a chart fetched from a Helm repository, which is not
// in helm-charts/ at all, so its override file legitimately belongs to no known
// chart. Collapsing the two functions would turn a working repo-based install
// into a hard error, so this test fails if anyone ever does.
func TestValidateProfileDirIsIndependentOfTheChartSet(t *testing.T) {
	root := t.TempDir()
	writeLayerFile(t, root, "dev", "qa", "collab-api")

	// The chart set deliberately does not contain collab-api: it is a repo
	// chart, present in the override tree but absent from helm-charts/.
	known := []string{"my-chart", "second-chart"}

	if err := ValidateProfileDir(root, "dev", "qa", known); err != nil {
		t.Fatalf("ValidateProfileDir must not judge files against the chart set, got: %v", err)
	}

	// Validate, for contrast, is right to reject it — the plan walks the tree.
	// Asserting both directions is what makes the asymmetry deliberate rather
	// than accidental.
	err := Validate(root, "dev", "qa", known)
	if err == nil {
		t.Fatal("Validate is expected to reject an override file belonging to no known chart")
	}
	if !strings.Contains(err.Error(), "does not match any known chart") {
		t.Fatalf("Validate error = %q, want the orphan-file complaint", err.Error())
	}
}

// TestValidateProfileDirFaults covers the two faults it does enforce, and the
// states that are not faults.
func TestValidateProfileDirFaults(t *testing.T) {
	tests := []struct {
		name string
		// profileName is the --profile value under test.
		profileName string
		// existingProfiles are profile directories created with one override
		// file each.
		existingProfiles []string
		// emptyProfiles are profile directories created with no entries.
		emptyProfiles []string
		wantErr       []string
	}{
		{
			name:             "no profile named",
			profileName:      "",
			existingProfiles: []string{"default"},
		},
		{
			name:             "profile exists with an override file",
			profileName:      "qa",
			existingProfiles: []string{"default", "qa"},
		},
		{
			name:             "profile does not exist",
			profileName:      "qa-typo",
			existingProfiles: []string{"default", "qa"},
			wantErr: []string{
				`profile "qa-typo" not found for cluster "dev"`,
				"expected: chart-overrides/dev/qa-typo/",
				"available: default, qa",
			},
		},
		{
			name:             "profile exists but is empty",
			profileName:      "hollow",
			existingProfiles: []string{"default"},
			emptyProfiles:    []string{"hollow"},
			wantErr: []string{
				`profile "hollow" for cluster "dev" contains no override file`,
				"directory: chart-overrides/dev/hollow/",
				"known charts: my-chart",
			},
		},
		{
			name:             "no profile tree at all, and no profile named",
			profileName:      "",
			existingProfiles: nil,
		},
		{
			name:             "profile named against a cluster with no tree",
			profileName:      "qa",
			existingProfiles: nil,
			wantErr: []string{
				`profile "qa" not found for cluster "dev"`,
				"available: none",
			},
		},
		{
			name:             "profile name is not a single path segment",
			profileName:      "a/b",
			existingProfiles: []string{"default"},
			wantErr:          []string{"profile"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for _, name := range tt.existingProfiles {
				writeLayerFile(t, root, "dev", name, "my-chart")
			}
			for _, name := range tt.emptyProfiles {
				dir := filepath.Join(root, filepath.FromSlash(Dir("dev", name)))
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("mkdir %s: %v", dir, err)
				}
			}

			err := ValidateProfileDir(root, "dev", tt.profileName, []string{"my-chart"})

			if len(tt.wantErr) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected an error containing %q, got success", tt.wantErr)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to contain %q", err.Error(), want)
				}
			}
		})
	}
}

// writeLayerFile creates one override file in a layer directory.
func writeLayerFile(t *testing.T, root, cluster, profileName, chart string) {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(Dir(cluster, profileName)))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, FileName(chart)), []byte("replicas: 1\n"), 0o644); err != nil {
		t.Fatalf("write override file: %v", err)
	}
}

// TestValidateProfileDirRejectsAnUnusableClusterSegment covers the guard on the
// cluster name.
//
// ValidateProfileDir is exported and builds a filesystem path from its
// arguments, so it defends its own contract rather than trusting that every
// caller checked first. A cluster segment containing a separator would escape
// the override tree; an empty one would resolve to the tree's root.
func TestValidateProfileDirRejectsAnUnusableClusterSegment(t *testing.T) {
	tests := []struct {
		name    string
		cluster string
	}{
		{name: "empty cluster", cluster: ""},
		{name: "cluster with a path separator", cluster: "dev/prod"},
		{name: "cluster that is a parent reference", cluster: ".."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeLayerFile(t, root, "dev", "qa", "my-chart")

			err := ValidateProfileDir(root, tt.cluster, "qa", []string{"my-chart"})
			if err == nil {
				t.Fatal("expected an error naming the cluster segment, got success")
			}
			if !strings.Contains(err.Error(), "cluster") {
				t.Fatalf("error = %q, want it to name the cluster segment", err.Error())
			}
		})
	}
}

// TestValidateProfileDirReportsAnUnreadableProfileDirectory covers the branch
// that distinguishes "the profile is not there" from "the profile is there and
// cannot be read".
//
// The two must not collapse. A profile path that is a regular file, or a
// directory that cannot be listed, is a broken tree — reporting it as "profile
// not found, available: ..." would send the user to create something that
// already exists.
func TestValidateProfileDirReportsAnUnreadableProfileDirectory(t *testing.T) {
	t.Run("profile path is a regular file", func(t *testing.T) {
		root := t.TempDir()
		writeLayerFile(t, root, "dev", "default", "my-chart")

		// A file where the profile directory should be: ReadDir fails with
		// ENOTDIR, which is not ErrNotExist, so this must not be reported as a
		// missing profile.
		path := filepath.Join(root, filepath.FromSlash(Dir("dev", "qa")))
		if err := os.WriteFile(path, []byte("not a directory\n"), 0o644); err != nil {
			t.Fatalf("write file at profile path: %v", err)
		}

		err := ValidateProfileDir(root, "dev", "qa", []string{"my-chart"})
		if err == nil {
			t.Fatal("expected an error for an unreadable profile directory, got success")
		}
		if !strings.Contains(err.Error(), "reading profile directory chart-overrides/dev/qa") {
			t.Fatalf("error = %q, want the unreadable-directory report", err.Error())
		}
		if strings.Contains(err.Error(), "not found") {
			t.Errorf("a broken tree must not be reported as a missing profile: %v", err)
		}
	})

	t.Run("cluster directory cannot be listed", func(t *testing.T) {
		root := t.TempDir()
		clusterDir := filepath.Join(root, RootDir, "dev")
		if err := os.MkdirAll(clusterDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", clusterDir, err)
		}

		// Searchable but not readable: the missing profile below it still
		// resolves to ErrNotExist, but enumerating the available profiles
		// fails. Callers must see that failure rather than an "available:
		// none" list that is merely unread.
		if err := os.Chmod(clusterDir, 0o111); err != nil {
			t.Fatalf("chmod %s: %v", clusterDir, err)
		}
		t.Cleanup(func() { _ = os.Chmod(clusterDir, 0o755) })

		if readableAnyway(clusterDir) {
			t.Skip("process can read a mode-0111 directory (running as root): the condition cannot be created here")
		}

		err := ValidateProfileDir(root, "dev", "qa", []string{"my-chart"})
		if err == nil {
			t.Fatal("expected the profile enumeration failure to surface, got success")
		}
		if !strings.Contains(err.Error(), "listing profiles under chart-overrides/dev") {
			t.Fatalf("error = %q, want the profile-enumeration failure", err.Error())
		}
	})
}

// readableAnyway reports whether dir can still be listed despite its mode.
//
// It probes the actual capability rather than testing for uid 0, because the
// question is "can this process read it", which is also answered by
// CAP_DAC_READ_SEARCH or by a filesystem that does not enforce the mode. A
// skip based on a guess would be a test that silently stops testing.
func readableAnyway(dir string) bool {
	_, err := os.ReadDir(dir)
	return err == nil
}
