package builder

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// This file covers PushAll: a push that stops on the first failure must
// say which images it therefore did not push. On a publish that is not cosmetic
// — it is what decides whether a rollback is needed.
//
// PushAll pushes bounded-parallel, so which images the fail-fast gate stops
// depends on how many had already started. These tests pin the bound to 1,
// making the un-attempted set exactly the images after the failing one and the
// expected line deterministic; TestPushParallel_FailFastSkipsUnstarted covers
// the gate at higher bounds.

// pushFixture creates a container directory holding one Dockerfile per name.
func pushFixture(t *testing.T, names ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, n := range names {
		dir := filepath.Join(root, n)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", n, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
			t.Fatalf("write Dockerfile for %s: %v", n, err)
		}
	}
	return root
}

// failOnRunner is a runner that fails every command containing the given
// substring and succeeds otherwise, so one image's push can be made to fail
// while the rest would have succeeded.
type failOnRunner struct {
	*fakeRunner
	substring string
	err       error
}

func (f *failOnRunner) RunCmd(label string, cmd *exec.Cmd) error {
	if cmd != nil {
		for _, a := range cmd.Args {
			if strings.Contains(a, f.substring) {
				return f.err
			}
		}
	}
	return f.fakeRunner.RunCmd(label, cmd)
}

// TestPushAll_ReportsUnattempted asserts the coverage line, including the case
// where none is owed.
func TestPushAll_ReportsUnattempted(t *testing.T) {
	pushFailure := errors.New("docker tag exited with error: exit status 1")

	tests := []struct {
		name string
		// images, which DiscoverDockerfiles returns in sorted order.
		images []string
		// failOn is the image whose push fails.
		failOn string
		// wantLine is the coverage line owed, or "" when none is.
		wantLine string
	}{
		{
			name:     "first of two fails: the second is named",
			images:   []string{"svc-a", "svc-b"},
			failOn:   "svc-a",
			wantLine: "1 of 2 images not attempted after svc-a failed: svc-b",
		},
		{
			name:     "last of two fails: nothing was left unattempted",
			images:   []string{"svc-a", "svc-b"},
			failOn:   "svc-b",
			wantLine: "",
		},
		{
			name:     "first of three fails: both remaining are named",
			images:   []string{"svc-a", "svc-b", "svc-c"},
			failOn:   "svc-a",
			wantLine: "2 of 3 images not attempted after svc-a failed: svc-b, svc-c",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig := Runner
			origMax := MaxParallelPushes
			t.Cleanup(func() { Runner = orig; MaxParallelPushes = origMax })
			MaxParallelPushes = 1
			Runner = &failOnRunner{fakeRunner: &fakeRunner{}, substring: tt.failOn, err: pushFailure}

			dir := pushFixture(t, tt.images...)

			var err error
			out := captureStderr(t, func() {
				err = PushAll(dir, "1.2.4", "1.2", "", "localhost:5000", PushOptions{})
			})

			if !errors.Is(err, pushFailure) {
				t.Fatalf("err = %v, want it to wrap %v", err, pushFailure)
			}
			if !strings.Contains(err.Error(), tt.failOn) {
				t.Errorf("err = %v, want it to name the failing image %q", err, tt.failOn)
			}
			if tt.wantLine == "" {
				if strings.Contains(out, "not attempted") {
					t.Errorf("stderr reports un-attempted work when there was none:\n%s", out)
				}
				return
			}
			if !strings.Contains(out, tt.wantLine) {
				t.Errorf("stderr missing %q:\n%s", tt.wantLine, out)
			}
		})
	}
}

// TestPushAll_SuccessPrintsNoCoverageLine is the preservation guard: a complete
// push must not gain output it did not have before.
func TestPushAll_SuccessPrintsNoCoverageLine(t *testing.T) {
	_, cleanup := installFakeRunner(nil)
	defer cleanup()

	dir := pushFixture(t, "svc-a", "svc-b")

	var err error
	out := captureStderr(t, func() {
		err = PushAll(dir, "1.2.4", "1.2", "", "localhost:5000", PushOptions{})
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(out, "not attempted") {
		t.Errorf("a complete push reported un-attempted work:\n%s", out)
	}
}
