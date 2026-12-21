package builder

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const testProjectRel = "projects/app"

func makeRepoProject(t *testing.T) (string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(root, filepath.FromSlash(testProjectRel))
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	return root, project
}

func TestContainerMountArgs_Default(t *testing.T) {
	_, project := makeRepoProject(t)
	writeGoMod(t, project, "module example.com/app\n\ngo 1.21\n")

	args, err := containerMountArgs(project, GoBuildOptions{ExtraEnv: []string{"A=1"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{"-e", "A=1", flagMount, fmt.Sprintf(fmtBindMount, filepath.ToSlash(project))}
	if !slices.Equal(args, want) {
		t.Errorf("args mismatch:\n  want %v\n  got  %v", want, args)
	}
}

func TestContainerMountArgs_MountRepo(t *testing.T) {
	root, project := makeRepoProject(t)
	stubRepoRoot(t, root)

	args, err := containerMountArgs(project, GoBuildOptions{MountRepo: true, ExtraEnv: []string{"A=1"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	dst := "/repo/" + testProjectRel
	want := []string{
		"-e", "A=1",
		flagMount, fmt.Sprintf(fmtBindMountRO, filepath.ToSlash(root), "/repo"),
		flagMount, fmt.Sprintf(fmtBindMountRW, filepath.ToSlash(project), dst),
		flagWorkdir, dst,
		"-e", "ENTRYPOINT_WORKDIR=" + dst,
		"-e", "TEST_RESULTS_DIR=" + dst + "/artifacts/test-results",
	}
	if !slices.Equal(args, want) {
		t.Errorf("args mismatch:\n  want %v\n  got  %v", want, args)
	}
}

func TestRepoMountArgs_Errors(t *testing.T) {
	tests := []struct {
		name string
		root func(t *testing.T) (string, bool)
	}{
		{name: "not in a git repository", root: func(*testing.T) (string, bool) { return "", false }},
		{name: "project outside the root", root: func(t *testing.T) (string, bool) { return t.TempDir(), true }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, project := makeRepoProject(t)
			root, ok := tt.root(t)
			orig := repoRootForDirFn
			repoRootForDirFn = func(string) (string, bool) { return root, ok }
			t.Cleanup(func() { repoRootForDirFn = orig })

			_, err := containerMountArgs(project, GoBuildOptions{MountRepo: true})
			if !errors.Is(err, errProjectNotInRepo) {
				t.Errorf("expected errProjectNotInRepo, got %v", err)
			}
		})
	}
}

func TestContainerMountArgs_EntrypointWorkdirEnv(t *testing.T) {
	_, project := makeRepoProject(t)
	for _, entry := range []string{"ENTRYPOINT_WORKDIR=/x", "ENTRYPOINT_WORKDIR"} {
		opts := GoBuildOptions{MountRepo: true, ExtraEnv: []string{entry}}
		if _, err := containerMountArgs(project, opts); !errors.Is(err, errReservedEnv) {
			t.Errorf("%q with mountRepo: expected errReservedEnv, got %v", entry, err)
		}

		opts.MountRepo = false
		args, err := containerMountArgs(project, opts)
		if err != nil || !slices.Contains(args, entry) {
			t.Errorf("%q without mountRepo: want it passed through, got %v (err %v)", entry, args, err)
		}
	}
}

func TestBuildVCSArgs(t *testing.T) {
	off := []string{argBuildVCSOff}
	tests := []struct {
		name string
		opts GoBuildOptions
		want []string
	}{
		{name: "flag off", opts: GoBuildOptions{}, want: nil},
		{name: "flag on", opts: GoBuildOptions{MountRepo: true}, want: off},
		{name: "set in args", opts: GoBuildOptions{MountRepo: true, ExtraArgs: []string{"-buildvcs=true"}}, want: nil},
		{name: "set in GOFLAGS", opts: GoBuildOptions{MountRepo: true, ExtraEnv: []string{"GOFLAGS=-mod=mod -buildvcs=auto"}}, want: nil},
		{name: "unrelated GOFLAGS", opts: GoBuildOptions{MountRepo: true, ExtraEnv: []string{"GOFLAGS=-mod=mod"}}, want: off},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := buildVCSArgs(tt.opts); !slices.Equal(got, tt.want) {
				t.Errorf("want %v, got %v", tt.want, got)
			}
		})
	}
}
