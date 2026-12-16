package eject

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
)

// dirLayout prepares <root>/<dir> in one of the states ProjectDirs and
// ContainerDirs must tell apart, returning false when the state cannot be
// produced in this environment (permission bits do not bind root).
type dirLayout func(t *testing.T, root, dir string) bool

func layoutAbsent(*testing.T, string, string) bool { return true }

func layoutEmpty(t *testing.T, root, dir string) bool {
	mkdirs(t, root, dir)
	return true
}

func layoutPresent(t *testing.T, root, dir string) bool {
	mkdirs(t, root, dir+"/alpha", dir+"/beta", dir+"/.hidden")
	writeFile(t, filepath.Join(root, dir), "loose.txt", "x")
	return true
}

func layoutUnreadable(t *testing.T, root, dir string) bool {
	if os.Geteuid() == 0 {
		return false
	}
	mkdirs(t, root, dir+"/alpha")
	path := filepath.Join(root, dir)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatalf("chmod %s: %v", path, err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o755) })
	return true
}

func layoutNotADirectory(t *testing.T, root, dir string) bool {
	writeFile(t, root, dir, "not a directory\n")
	return true
}

// TestSubdirListings pins the contract of ProjectDirs and ContainerDirs:
// an absent directory is a graceful skip, but a directory that exists and cannot
// be listed is an error naming it — never an empty listing that eject would
// silently seed from.
func TestSubdirListings(t *testing.T) {
	listers := []struct {
		dir  string
		list func(string) ([]string, error)
	}{
		{dir: "projects", list: ProjectDirs},
		{dir: "containers", list: ContainerDirs},
	}
	tests := []struct {
		name    string
		layout  dirLayout
		want    []string
		wantErr bool
	}{
		{name: "absent", layout: layoutAbsent},
		{name: "empty", layout: layoutEmpty},
		{name: "present", layout: layoutPresent, want: []string{"alpha", "beta"}},
		{name: "unreadable", layout: layoutUnreadable, wantErr: true},
		{name: "not a directory", layout: layoutNotADirectory, wantErr: true},
	}
	for _, l := range listers {
		for _, tc := range tests {
			t.Run(l.dir+"/"+tc.name, func(t *testing.T) {
				root := t.TempDir()
				if !tc.layout(t, root, l.dir) {
					t.Skip("permission bits are not enforced for root")
				}
				got, err := l.list(root)
				if tc.wantErr {
					if err == nil {
						t.Fatalf("listing %s/ = %v, nil; want an error", l.dir, got)
					}
					if !strings.Contains(err.Error(), l.dir) {
						t.Errorf("error %q does not name %s/", err, l.dir)
					}
					return
				}
				if err != nil {
					t.Fatalf("listing %s/: unexpected error %v", l.dir, err)
				}
				if !slices.Equal(got, tc.want) {
					t.Errorf("listing %s/ = %v, want %v", l.dir, got, tc.want)
				}
			})
		}
	}
}

func TestHasProjects(t *testing.T) {
	tests := []struct {
		name    string
		layout  dirLayout
		want    bool
		wantErr bool
	}{
		{name: "absent", layout: layoutAbsent},
		{name: "empty", layout: layoutEmpty},
		{name: "present", layout: layoutPresent, want: true},
		{name: "unreadable", layout: layoutUnreadable, wantErr: true},
		{name: "not a directory", layout: layoutNotADirectory, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if !tc.layout(t, root, "projects") {
				t.Skip("permission bits are not enforced for root")
			}
			got, err := HasProjects(root)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("HasProjects = %v, nil; want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("HasProjects: unexpected error %v", err)
			}
			if got != tc.want {
				t.Errorf("HasProjects = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestCommandFor_BuildPropagatesListingErrors asserts a faulty projects/ or
// containers/ fails build command construction instead of seeding an empty
// build-projects or dropping every stage-artifacts-<container>.
func TestCommandFor_BuildPropagatesListingErrors(t *testing.T) {
	tests := []struct {
		name   string
		dir    string
		layout dirLayout
	}{
		{name: "projects is a file", dir: "projects", layout: layoutNotADirectory},
		{name: "projects unreadable", dir: "projects", layout: layoutUnreadable},
		{name: "containers is a file", dir: "containers", layout: layoutNotADirectory},
		{name: "containers unreadable", dir: "containers", layout: layoutUnreadable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if !tc.layout(t, root, tc.dir) {
				t.Skip("permission bits are not enforced for root")
			}
			cmd, err := CommandFor("build", root)
			if err == nil {
				t.Fatalf("CommandFor(build) succeeded with %d steps; want an error naming %s/", len(cmd.Steps), tc.dir)
			}
			if !strings.Contains(err.Error(), tc.dir) {
				t.Errorf("error %q does not name %s/", err, tc.dir)
			}
		})
	}
}

func TestLanguageDefault(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "go.mod", "module x\n")
	lang, _ := LanguageDefault(dir)
	if lang != builder.LanguageGo {
		t.Errorf("LanguageDefault = %v, want go", lang)
	}

	unknown := t.TempDir()
	if lang, _ := LanguageDefault(unknown); lang != builder.LanguageUnknown {
		t.Errorf("LanguageDefault(empty) = %v, want unknown", lang)
	}
}

func TestCommandFor_ExpandsOwnershipSet(t *testing.T) {
	dir := t.TempDir()
	mkdirs(t, dir, "projects/pickle", "projects/pkidiag", "containers/api")
	writeFile(t, filepath.Join(dir, "projects/pickle"), "go.mod", "module pickle\n")

	cmd, err := CommandFor("build", dir)
	if err != nil {
		t.Fatalf("CommandFor: %v", err)
	}
	names := taskNames(cmd)
	for _, want := range []string{
		"validate-charts", "build-projects", "build-pickle", "build-pkidiag",
		"generate-sbom", "build-charts", "stage-artifacts", "stage-artifacts-api", "build-images",
	} {
		if !names[want] {
			t.Errorf("build ownership set missing %q; got %v", want, names)
		}
	}
}

func TestCommandFor_Static(t *testing.T) {
	tests := map[string][]string{
		"validate": {"validate-charts", "validate-security"},
		"deploy":   {"deploy-build", "push-images", "install-charts", "test-charts"},
		"publish":  {"publish-images"},
	}
	for name, want := range tests {
		t.Run(name, func(t *testing.T) {
			cmd, err := CommandFor(name, t.TempDir())
			if err != nil {
				t.Fatalf("CommandFor(%s): %v", name, err)
			}
			names := taskNames(cmd)
			for _, w := range want {
				if !names[w] {
					t.Errorf("%s missing %q; got %v", name, w, names)
				}
			}
		})
	}
}

func TestCommandFor_Unknown(t *testing.T) {
	if _, err := CommandFor("frobnicate", t.TempDir()); err == nil {
		t.Fatal("expected error for unknown command")
	}
}

func TestCommandFor_ProvisionalSeedsAreValidYAML(t *testing.T) {
	dir := t.TempDir()
	mkdirs(t, dir, "projects/svc", "containers/api")
	for _, name := range EjectableCommands() {
		cmd, err := CommandFor(name, dir)
		if err != nil {
			t.Fatalf("CommandFor(%s): %v", name, err)
		}
		for _, s := range cmd.Steps {
			if _, err := buildValueNode(s.Seed); err != nil {
				t.Errorf("%s/%s seed is not valid YAML: %v", name, s.TaskName, err)
			}
		}
	}
}

func taskNames(cmd Command) map[string]bool {
	names := make(map[string]bool)
	for _, s := range cmd.Steps {
		names[s.TaskName] = true
	}
	return names
}

// TestCommandFor_BuildRejectsContainersGenerateRejects asserts eject refuses the
// container layouts RenderPlan refuses rather than seeding a
// stage-artifacts-<container> task two containers share or the markers cannot
// carry, and keeps deriving names through generators.StageArtifactsTaskName.
func TestCommandFor_BuildRejectsContainersGenerateRejects(t *testing.T) {
	tests := []struct {
		name       string
		containers []string
		wantErr    []string
		wantTask   string
	}{
		{name: "flat control", containers: []string{"api"}, wantTask: "stage-artifacts-api"},
		{name: "no containers"},
		{name: "a/b collides with a-b", containers: []string{"a/b", "a-b"}, wantErr: []string{`"a/b"`, `"a-b"`}},
		{name: "space", containers: []string{"my runner"}, wantErr: []string{`"my runner"`}},
		{name: "colon", containers: []string{"a:b"}, wantErr: []string{`"a:b"`}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for _, c := range tc.containers {
				dir := filepath.Join(root, "containers", filepath.FromSlash(c))
				mkdirs(t, root, filepath.Join("containers", filepath.FromSlash(c)))
				writeFile(t, dir, "Dockerfile", "FROM scratch\n")
			}
			cmd, err := CommandFor("build", root)
			if tc.wantErr != nil {
				if err == nil {
					t.Fatalf("CommandFor(build) succeeded for containers %q; want an error", tc.containers)
				}
				for _, want := range tc.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q does not mention %s", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("CommandFor(build): %v", err)
			}
			if tc.wantTask != "" && !taskNames(cmd)[tc.wantTask] {
				t.Errorf("build ownership set missing %q; got %v", tc.wantTask, taskNames(cmd))
			}
		})
	}
}
