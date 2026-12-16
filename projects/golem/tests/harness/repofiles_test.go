package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFindRepoRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".github", "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(root, "projects", "golem", "tests", "integration", "docsagreement")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()

	cases := []struct {
		name    string
		env     string
		start   string
		want    string
		wantErr bool
	}{
		{name: "env names the root", env: root, start: outside, want: root},
		{name: "env wins over an ancestor", env: root, start: nested, want: root},
		{name: "env not a root is an error, not a fallback", env: outside, start: nested, wantErr: true},
		{name: "walks up from a nested package", start: nested, want: root},
		{name: "start is the root", start: root, want: root},
		{name: "no root above start", start: outside, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := FindRepoRoot(tc.env, tc.start)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("FindRepoRoot(%q, %q) = %q, want an error", tc.env, tc.start, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("FindRepoRoot(%q, %q): %v", tc.env, tc.start, err)
			}
			if got != tc.want {
				t.Fatalf("FindRepoRoot(%q, %q) = %q, want %q", tc.env, tc.start, got, tc.want)
			}
		})
	}
}

func TestContainsWholeToken(t *testing.T) {
	cases := []struct {
		name     string
		haystack string
		want     string
		expect   bool
	}{
		{name: "exact version", haystack: "verified against v3.16.3 today", want: "v3.16.3", expect: true},
		{name: "sentence-ending dot", haystack: "verified against v3.16.3.", want: "v3.16.3", expect: true},
		{name: "longer patch", haystack: "verified against v3.16.30", want: "v3.16.3"},
		{name: "extra segment", haystack: "verified against v3.16.3.1", want: "v3.16.3"},
		{name: "task name prefix", haystack: "run `task helm-equivalence`", want: "task helm-equiv"},
		{name: "exact task name", haystack: "run `task helm-equivalence`", want: "task helm-equivalence", expect: true},
		{name: "one extended occurrence rejects", haystack: "v3.16.3 and v3.16.30", want: "v3.16.3"},
		{name: "absent", haystack: "nothing here", want: "v3.16.3"},
		{name: "empty want", haystack: "anything", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ContainsWholeToken(tc.haystack, tc.want); got != tc.expect {
				t.Fatalf("ContainsWholeToken(%q, %q) = %t, want %t", tc.haystack, tc.want, got, tc.expect)
			}
		})
	}
}

// fatalRecorder is a testing.TB whose Fatal and Skip families record the
// outcome and stop the calling goroutine, as the real ones do, so a helper's
// "fail, never skip" contract can be observed without failing or skipping the
// enclosing test. Skips are intercepted too: forwarded to the real test, a
// helper regressed to skipping would turn this test into a SKIP, not a FAIL.
type fatalRecorder struct {
	testing.TB
	failed bool
	msg    string
}

func (r *fatalRecorder) Helper() {}

func (r *fatalRecorder) Skip(args ...any) {
	r.msg = "skipped: " + fmt.Sprint(args...)
	runtime.Goexit()
}

func (r *fatalRecorder) Skipf(format string, args ...any) {
	r.msg = "skipped: " + fmt.Sprintf(format, args...)
	runtime.Goexit()
}

func (r *fatalRecorder) SkipNow() {
	r.msg = "skipped"
	runtime.Goexit()
}

func (r *fatalRecorder) Fatal(args ...any) {
	r.failed, r.msg = true, fmt.Sprint(args...)
	runtime.Goexit()
}

func (r *fatalRecorder) Fatalf(format string, args ...any) {
	r.failed, r.msg = true, fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// runRecorded runs fn against a fatalRecorder on its own goroutine, so a
// Goexit from Fatal ends only that goroutine.
func runRecorded(t *testing.T, fn func(testing.TB) string) (*fatalRecorder, string) {
	t.Helper()
	rec := &fatalRecorder{TB: t}
	var got string
	done := make(chan struct{})
	go func() {
		defer close(done)
		got = fn(rec)
	}()
	<-done
	return rec, got
}

// newRepoRoot creates a directory that FindRepoRoot accepts as a repository
// root, plus a nested directory beneath it.
func newRepoRoot(t *testing.T) (root, nested string) {
	t.Helper()
	root = t.TempDir()
	nested = filepath.Join(root, "projects", "golem")
	for _, dir := range []string{filepath.Join(root, ".github", "scripts"), nested} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root, nested
}

// RepoRoot must fail, never skip, when it cannot find the root: a guard that
// skips itself is indistinguishable from one that passes.
func TestRepoRoot(t *testing.T) {
	root, nested := newRepoRoot(t)
	outside := t.TempDir()

	cases := []struct {
		name     string
		env      string
		cwd      string
		want     string
		wantFail string
	}{
		{name: "env names the root", env: root, cwd: outside, want: root},
		{name: "walks up from the working directory", cwd: nested, want: root},
		{name: "env not a root fails", env: outside, cwd: nested, wantFail: EnvRepoRoot},
		{name: "no root anywhere fails", cwd: outside, wantFail: "fails instead of skipping"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(EnvRepoRoot, tc.env)
			t.Chdir(tc.cwd)

			rec, got := runRecorded(t, func(tb testing.TB) string { return RepoRoot(tb) })
			if tc.wantFail != "" {
				if !rec.failed {
					t.Fatalf("RepoRoot returned %q, want a fatal failure", got)
				}
				if !strings.Contains(rec.msg, tc.wantFail) {
					t.Fatalf("failure %q does not mention %q", rec.msg, tc.wantFail)
				}
				return
			}
			if rec.failed {
				t.Fatalf("RepoRoot failed: %s", rec.msg)
			}
			if got != tc.want {
				t.Fatalf("RepoRoot = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHelmEquivalenceTask(t *testing.T) {
	cases := []struct {
		name string
		// src is the helm_equivalence_test.go content; empty means no file.
		src      string
		want     string
		wantFail string
	}{
		{name: "reads the const", src: "package chartprofile\n\nconst helmEquivalenceTask = \"task helm-equivalence\"\n",
			want: "task helm-equivalence"},
		{name: "reads a renamed task", src: "const (\n\thelmEquivalenceTask   =   \"task other\"\n)\n", want: "task other"},
		{name: "no const fails", src: "package chartprofile\n", wantFail: "no helmEquivalenceTask const"},
		{name: "missing file fails", wantFail: "reading"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if tc.src != "" {
				dir := filepath.Join(root, "projects", "golem", "internal", "chartprofile")
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "helm_equivalence_test.go"), []byte(tc.src), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			rec, got := runRecorded(t, func(tb testing.TB) string { return HelmEquivalenceTask(tb, root) })
			if tc.wantFail != "" {
				if !rec.failed {
					t.Fatalf("HelmEquivalenceTask returned %q, want a fatal failure", got)
				}
				if !strings.Contains(rec.msg, tc.wantFail) {
					t.Fatalf("failure %q does not mention %q", rec.msg, tc.wantFail)
				}
				return
			}
			if rec.failed {
				t.Fatalf("HelmEquivalenceTask failed: %s", rec.msg)
			}
			if got != tc.want {
				t.Fatalf("HelmEquivalenceTask = %q, want %q", got, tc.want)
			}
		})
	}
}
