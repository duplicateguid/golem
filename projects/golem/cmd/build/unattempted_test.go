package build

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// This file covers the `gol build` call sites: a failed run must name
// the projects and images it therefore never attempted.

// projectsRepo scaffolds a repository whose projects/ contains the named
// directories.
func projectsRepo(t *testing.T, names ...string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "version.yaml"), []byte("major: 1\nminor: 0\npatch: 0\n"), 0o644); err != nil {
		t.Fatalf("write version.yaml: %v", err)
	}
	for _, n := range names {
		if err := os.MkdirAll(filepath.Join(root, projectsDirName, n), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", n, err)
		}
	}
	return root
}

// TestBuildProjectsDefault_ReportsUnattempted is the reproduction: two
// projects, the first fails, and the second is currently never mentioned.
func TestBuildProjectsDefault_ReportsUnattempted(t *testing.T) {
	failure := errors.New("DELIBERATE TEST FAILURE in aaa")

	tests := []struct {
		name string
		// projects, in the order buildProjectsDefault will visit them.
		projects []string
		// failOn is the project whose build fails; "" means none do.
		failOn string
		// wantLine is the exact coverage line the run must print, or "" when it
		// must print none.
		wantLine string
		// wantBuilt is how many projects the run should have attempted.
		wantBuilt int
	}{
		{
			name:      "first of two fails: the second is named",
			projects:  []string{"aaa", "zzz"},
			failOn:    "aaa",
			wantLine:  "1 of 2 projects not attempted after aaa failed: zzz",
			wantBuilt: 1,
		},
		{
			// The issue's second observation: reversing the order makes the
			// output *look* complete. It is complete, so no line is owed.
			name:      "last of two fails: nothing was left unattempted",
			projects:  []string{"aaa", "zzz"},
			failOn:    "zzz",
			wantLine:  "",
			wantBuilt: 2,
		},
		{
			name:      "first of three fails: both remaining are named",
			projects:  []string{"aaa", "mmm", "zzz"},
			failOn:    "aaa",
			wantLine:  "2 of 3 projects not attempted after aaa failed: mmm, zzz",
			wantBuilt: 1,
		},
		{
			name:      "nothing fails: a complete run prints no coverage line",
			projects:  []string{"aaa", "zzz"},
			failOn:    "",
			wantLine:  "",
			wantBuilt: 2,
		},
		{
			name:      "single project fails: there is nothing to report",
			projects:  []string{"only"},
			failOn:    "only",
			wantLine:  "",
			wantBuilt: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initTestDeps(t)
			root := projectsRepo(t, tt.projects...)

			var attempted []string
			buildProjectByLangFn = func(_, name string) error {
				attempted = append(attempted, name)
				if name == tt.failOn {
					return failure
				}
				return nil
			}

			var err error
			out := captureStdout(t, func() { err = buildProjectsDefault(root) })

			assertFailurePropagated(t, err, tt.failOn != "", failure)
			if len(attempted) != tt.wantBuilt {
				t.Errorf("attempted %v, want %d projects", attempted, tt.wantBuilt)
			}
			assertCoverageLine(t, out, tt.wantLine)
		})
	}
}

// assertFailurePropagated checks the run's own error is unchanged — the
// coverage line is additional information, not a replacement for the failure,
// and wrapping it would break every caller that inspects the cause.
func assertFailurePropagated(t *testing.T, err error, wantFailure bool, cause error) {
	t.Helper()
	switch {
	case wantFailure && !errors.Is(err, cause):
		t.Errorf("err = %v, want it to wrap %v", err, cause)
	case !wantFailure && err != nil:
		t.Errorf("unexpected error: %v", err)
	}
}

// assertCoverageLine checks stdout for the expected coverage line, and — when
// none is expected — that no coverage line was printed at all.
func assertCoverageLine(t *testing.T, out, want string) {
	t.Helper()
	if want == "" {
		if strings.Contains(out, "not attempted") {
			t.Errorf("output reports un-attempted work when there was none:\n%s", out)
		}
		return
	}
	if !strings.Contains(out, want) {
		t.Errorf("output missing %q:\n%s", want, out)
	}
}

// TestBuildNamedProjects_ReportsUnattempted covers the explicit-names loop,
// which has the same shape as buildProjectsDefault and therefore had the same
// silence.
func TestBuildNamedProjects_ReportsUnattempted(t *testing.T) {
	initTestDeps(t)
	failure := errors.New("build of alpha failed")

	buildProjectByLangFn = func(_, name string) error {
		if name == "alpha" {
			return failure
		}
		return nil
	}

	var err error
	out := captureStdout(t, func() {
		err = buildNamedProjects(nil, mustGetwd(t), []string{"alpha", "beta", "gamma"})
	})

	if !errors.Is(err, failure) {
		t.Fatalf("err = %v, want it to wrap %v", err, failure)
	}
	assertCoverageLine(t, out, "2 of 3 projects not attempted after alpha failed: beta, gamma")
}
