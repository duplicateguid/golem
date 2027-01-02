package builder

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	bloodEntryManifest = "Package {\n    name: \"app\"\n    entry: \"app.main\"\n}\n"
	bloodLibManifest   = "Package {\n    name: \"app\"\n}\n"
	bloodTestProject   = "app"
)

// bloodBuild is one Blood build against a temporary HOME, cache folder and
// PATH, with docker replaced by a recording runner.
type bloodBuild struct {
	*bloodFixture
	project string
	runner  *fakeRunner
}

func newBloodBuild(t *testing.T, ci string, manifests map[string]string) *bloodBuild {
	t.Helper()
	b := &bloodBuild{bloodFixture: newBloodFixture(t), runner: &fakeRunner{}}
	t.Setenv("CI", ci)
	t.Setenv("XDG_CACHE_HOME", b.path("cache"))
	t.Setenv("BLOOD_PKG_CACHE", "")
	t.Setenv("BLOOD_CACHE_DIR", "")
	t.Setenv("PATH", b.path("no-tools"))
	setPullRegistry(t, "")
	b.project = b.path("work/" + bloodTestProject)
	if err := os.MkdirAll(b.project, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range manifests {
		writeFile(t, filepath.Join(b.project, name), content)
	}
	orig := Runner
	Runner = b.runner
	t.Cleanup(func() { Runner = orig })
	return b
}

func (b *bloodBuild) options() BloodBuildOptions {
	return BloodBuildOptions{ProjectDir: b.project, ArtifactDir: b.path("out")}
}

// programBuilds makes the runner write the program, as blood build does.
func (b *bloodBuild) programBuilds() {
	Runner = &fileCreatingRunner{fakeRunner: b.runner, files: map[string]string{
		filepath.Join(b.project, bloodArtifactsDir, bloodTestProject): "binary",
	}}
}

func (b *bloodBuild) args(t *testing.T) []string {
	t.Helper()
	if len(b.runner.Args) != 1 {
		t.Fatalf("docker ran %d times", len(b.runner.Args))
	}
	return b.runner.Args[0]
}

// flagValues returns every value that follows flag.
func flagValues(args []string, flag string) []string {
	var values []string
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			values = append(values, args[i+1])
		}
	}
	return values
}

func TestBuildBloodProjectArguments(t *testing.T) {
	goldenEnv := []string{"HOME=/tmp", "BLOOD_CACHE_DIR=/tmp/blood-cache", "BLOOD_TOOLCHAIN_AUTO=1"}
	localEnv := append(slices.Clone(goldenEnv), "BLOOD_PKG_CACHE=/tmp/blood-pkgs")
	emptyDir := ""
	tests := []struct {
		name       string
		ci         string
		manifest   string
		edit       func(o *BloodBuildOptions)
		commands   string
		env        []string
		mounts     []string
		extra      []string
		noPkgMount bool
	}{
		{name: "local executable", manifest: bloodEntryManifest, commands: "check,test,lint,build", env: localEnv,
			mounts: []string{bloodRootTarget, bloodCheckTarget, bloodPkgsTarget}},
		{name: "local library", manifest: bloodLibManifest, commands: "check,test,lint", env: localEnv,
			mounts: []string{bloodRootTarget, bloodCheckTarget, bloodPkgsTarget}},
		{name: "local update", manifest: bloodLibManifest,
			edit:     func(o *BloodBuildOptions) { o.UpdateBlood = true },
			commands: "check,test,lint",
			env:      append(append(slices.Clone(goldenEnv), bloodUpdateEnv), "BLOOD_PKG_CACHE=/tmp/blood-pkgs"),
			mounts:   []string{bloodRootTarget, bloodCheckTarget, bloodPkgsTarget}},
		{name: "local with nothing mounted", manifest: bloodLibManifest,
			edit:     func(o *BloodBuildOptions) { o.BloodDir = &emptyDir },
			commands: "check,test,lint", env: goldenEnv},
		{name: "local caller env comes last", manifest: bloodLibManifest,
			edit: func(o *BloodBuildOptions) {
				o.ExtraEnv = []string{"BLOOD_PKG_CACHE=/elsewhere"}
			},
			commands: "check,test,lint", env: append(slices.Clone(localEnv), "BLOOD_PKG_CACHE=/elsewhere"),
			mounts: []string{bloodRootTarget, bloodCheckTarget, bloodPkgsTarget}},
		{name: "CI", ci: "true", manifest: bloodEntryManifest, commands: "check,test,lint,build", env: goldenEnv},
		{name: "CI update", ci: "true", manifest: bloodLibManifest,
			edit:     func(o *BloodBuildOptions) { o.UpdateBlood = true },
			commands: "check,test,lint", env: append(slices.Clone(goldenEnv), bloodUpdateEnv)},
		{name: "caller env comes last", ci: "true", manifest: bloodLibManifest,
			edit: func(o *BloodBuildOptions) {
				o.ExtraEnv = []string{"BLOOD_VERSION=0.0.28"}
				o.ExtraArgs = []string{"--test-arg", "-k"}
			},
			commands: "check,test,lint", env: append(slices.Clone(goldenEnv), "BLOOD_VERSION=0.0.28"),
			extra: []string{"--test-arg", "-k"}},
		{name: "entry is passed", ci: "true", manifest: bloodLibManifest,
			edit:     func(o *BloodBuildOptions) { o.Entry = "app.other" },
			commands: "check,test,lint,build", env: goldenEnv, extra: []string{"--entry", "app.other"}},
		{name: "entry is dropped for a library", ci: "true", manifest: bloodLibManifest,
			edit:     func(o *BloodBuildOptions) { o.Entry = "app.other"; o.ProjectType = ProjectTypeLibrary },
			commands: "check,test,lint", env: goldenEnv},
		{name: "skip validation", ci: "true", manifest: bloodEntryManifest,
			edit:     func(o *BloodBuildOptions) { o.SkipValidation = true; o.SkipLint = true },
			commands: "build", env: goldenEnv},
		{name: "skip validation of a library", ci: "true", manifest: bloodLibManifest,
			edit:     func(o *BloodBuildOptions) { o.SkipValidation = true },
			commands: "check", env: goldenEnv},
		{name: "skip lint", ci: "true", manifest: bloodEntryManifest,
			edit:     func(o *BloodBuildOptions) { o.SkipLint = true },
			commands: "check,test,build", env: goldenEnv},
		{name: "skip lint of a library", ci: "true", manifest: bloodLibManifest,
			edit:     func(o *BloodBuildOptions) { o.SkipLint = true },
			commands: "check,test", env: goldenEnv},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ci := tt.ci
			if ci == "" {
				ci = "false"
			}
			b := newBloodBuild(t, ci, map[string]string{bloodPackageManifest: tt.manifest})
			b.programBuilds()
			opts := b.options()
			if tt.edit != nil {
				tt.edit(&opts)
			}
			if err := BuildBloodProject(opts); err != nil {
				t.Fatalf("BuildBloodProject: %v", err)
			}
			args := b.args(t)
			if got := flagValues(args, "-e"); !slices.Equal(got, tt.env) {
				t.Errorf("env = %v, want %v", got, tt.env)
			}
			assertBloodMounts(t, args, b.project, tt.mounts)
			assertBloodImageArgs(t, args, tt.commands, tt.extra)
		})
	}
}

// assertBloodMounts checks the targets of the host mounts and that the project
// is mounted at /app.
func assertBloodMounts(t *testing.T, args []string, project string, hostTargets []string) {
	t.Helper()
	mounts := flagValues(args, flagMount)
	app := "type=bind,src=" + filepath.ToSlash(project) + ",dst=/app"
	if len(mounts) == 0 || mounts[len(mounts)-1] != app {
		t.Fatalf("mounts = %v, want %q last", mounts, app)
	}
	var targets []string
	for _, m := range mounts[:len(mounts)-1] {
		_, target, _ := strings.Cut(m, ",dst=")
		targets = append(targets, target)
	}
	if !slices.Equal(targets, hostTargets) {
		t.Errorf("host mount targets = %v, want %v", targets, hostTargets)
	}
}

// assertBloodImageArgs checks what follows the image: build.sh's arguments.
func assertBloodImageArgs(t *testing.T, args []string, commands string, extra []string) {
	t.Helper()
	at := slices.Index(args, DefaultBloodBuildImage)
	if at < 0 {
		t.Fatalf("image %s not in %v", DefaultBloodBuildImage, args)
	}
	want := append([]string{"--commands", commands, "--name", bloodTestProject}, extra...)
	if got := args[at+1:]; !slices.Equal(got, want) {
		t.Errorf("image args = %v, want %v", got, want)
	}
	if got := flagValues(args[:at], "--pull"); !slices.Equal(got, []string{PullPolicyAlways}) {
		t.Errorf("pull = %v", got)
	}
}

func TestBuildBloodProjectCopiesProgram(t *testing.T) {
	b := newBloodBuild(t, "true", map[string]string{bloodPackageManifest: bloodEntryManifest})
	b.programBuilds()
	if err := BuildBloodProject(b.options()); err != nil {
		t.Fatalf("BuildBloodProject: %v", err)
	}
	if _, err := os.Stat(filepath.Join(b.path("out"), bloodTestProject)); err != nil {
		t.Errorf("program not copied: %v", err)
	}
}

func TestBuildBloodProjectDefaultArtifactDir(t *testing.T) {
	b := newBloodBuild(t, "true", map[string]string{bloodPackageManifest: bloodEntryManifest})
	b.programBuilds()
	t.Chdir(b.root)
	if err := BuildBloodProject(BloodBuildOptions{ProjectDir: b.project}); err != nil {
		t.Fatalf("BuildBloodProject: %v", err)
	}
	if _, err := os.Stat(b.path("artifacts/projects/app/app")); err != nil {
		t.Errorf("program not copied: %v", err)
	}
}

// Only what this build wrote is copied: the project's artifacts folder keeps
// the programs of builds under other names, and reports of earlier runs.
func TestBuildBloodProjectCopiesOnlyItsOutput(t *testing.T) {
	const report = "test-results/TEST-results.xml"
	tests := []struct {
		name string
		edit func(o *BloodBuildOptions)
		want []string
	}{
		{name: "executable", edit: func(*BloodBuildOptions) {}, want: []string{bloodTestProject, report}},
		{name: "library", edit: func(o *BloodBuildOptions) { o.ProjectType = ProjectTypeLibrary }, want: []string{report}},
		{name: "tests skipped", edit: func(o *BloodBuildOptions) { o.SkipValidation = true }, want: []string{bloodTestProject}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBloodBuild(t, "true", map[string]string{bloodPackageManifest: bloodEntryManifest})
			for _, left := range []string{"earlier", report} {
				writeFile(t, filepath.Join(b.project, bloodArtifactsDir, left), "left behind")
			}
			opts := b.options()
			tt.edit(&opts)
			if opts.ProjectType == ProjectTypeLibrary {
				leaveArtifacts(t, filepath.Join(b.project, bloodArtifactsDir), []string{bloodTestProject})
			} else {
				b.programBuilds()
			}
			if err := BuildBloodProject(opts); err != nil {
				t.Fatalf("BuildBloodProject: %v", err)
			}
			for _, rel := range []string{bloodTestProject, "earlier", report} {
				_, err := os.Stat(filepath.Join(b.path("out"), rel))
				if copied, want := err == nil, slices.Contains(tt.want, rel); copied != want {
					t.Errorf("%s copied = %v, want %v", rel, copied, want)
				}
			}
		})
	}
}

// Files the user asked the build to write, through extra arguments, are copied
// too: whatever is new or modified in the project's artifacts folder.
func TestBuildBloodProjectCopiesWhatTheBuildChanged(t *testing.T) {
	tests := []struct {
		name  string
		left  []string
		write []string
		want  []string
		not   []string
	}{
		{name: "new file", left: []string{"earlier"}, write: []string{"app.h"},
			want: []string{"app.h"}, not: []string{"earlier"}},
		{name: "rewritten file", left: []string{"app.h", "earlier"}, write: []string{"app.h"},
			want: []string{"app.h"}, not: []string{"earlier"}},
		{name: "new file in an old folder", left: []string{"gen/old.h", "docs/old"}, write: []string{"gen/new.h"},
			want: []string{"gen/new.h", "gen/old.h"}, not: []string{"docs/old"}},
		{name: "rewritten file in an old folder", left: []string{"gen/app.h"}, write: []string{"gen/app.h"},
			want: []string{"gen/app.h"}},
		{name: "no artifacts folder before", write: []string{"app.h"}, want: []string{"app.h"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBloodBuild(t, "true", map[string]string{bloodPackageManifest: bloodEntryManifest})
			artifacts := filepath.Join(b.project, bloodArtifactsDir)
			leaveArtifacts(t, artifacts, tt.left)
			files := map[string]string{filepath.Join(artifacts, bloodTestProject): "binary"}
			for _, rel := range tt.write {
				files[filepath.Join(artifacts, rel)] = "written"
			}
			Runner = &fileCreatingRunner{fakeRunner: b.runner, files: files}
			if err := BuildBloodProject(b.options()); err != nil {
				t.Fatalf("BuildBloodProject: %v", err)
			}
			for _, rel := range append(tt.want, bloodTestProject) {
				if _, err := os.Stat(filepath.Join(b.path("out"), rel)); err != nil {
					t.Errorf("%s not copied: %v", rel, err)
				}
			}
			for _, rel := range tt.not {
				if _, err := os.Stat(filepath.Join(b.path("out"), rel)); !os.IsNotExist(err) {
					t.Errorf("%s was copied: %v", rel, err)
				}
			}
		})
	}
}

// leaveArtifacts writes files as an earlier build would have, an hour ago,
// along with the folders that hold them.
func leaveArtifacts(t *testing.T, dir string, files []string) {
	t.Helper()
	earlier := time.Now().Add(-time.Hour)
	for _, rel := range files {
		path := filepath.Join(dir, rel)
		writeFile(t, path, "left behind")
		for ; path != dir; path = filepath.Dir(path) {
			if err := os.Chtimes(path, earlier, earlier); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestArtifactTimes(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "real", "sub", "file"), "x")
	link := filepath.Join(root, "link")
	if err := os.Symlink("real", link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	tests := []struct {
		name string
		dir  string
		want []string
	}{
		{name: "folder", dir: filepath.Join(root, "real"), want: []string{"sub", "sub/file"}},
		{name: "symlinked folder", dir: link, want: []string{"sub", "sub/file"}},
		{name: "missing", dir: filepath.Join(root, "none")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := slices.Sorted(maps.Keys(artifactTimes(tt.dir)))
			if !slices.Equal(got, tt.want) {
				t.Errorf("paths = %v, want %v", got, tt.want)
			}
		})
	}
}

// A library build leaves no program, and that is not an error.
func TestBuildBloodProjectWorkspaceLibrary(t *testing.T) {
	b := newBloodBuild(t, "true", map[string]string{bloodWorkspaceManifest: "Workspace {}\n"})
	if err := BuildBloodProject(b.options()); err != nil {
		t.Fatalf("BuildBloodProject: %v", err)
	}
	if got := flagValues(b.args(t), "--commands"); !slices.Equal(got, []string{"check,test,lint"}) {
		t.Errorf("commands = %v", got)
	}
}

func TestBuildBloodProjectErrors(t *testing.T) {
	const manifest = bloodPackageManifest
	tests := []struct {
		name  string
		setup func(t *testing.T, b *bloodBuild, o *BloodBuildOptions)
		want  string
	}{
		{name: "no project directory", setup: func(_ *testing.T, _ *bloodBuild, o *BloodBuildOptions) { o.ProjectDir = " " },
			want: "project directory is required"},
		{name: "bad env", setup: func(_ *testing.T, _ *bloodBuild, o *BloodBuildOptions) { o.ExtraEnv = []string{"1BAD=x"} },
			want: "invalid environment variable"},
		{name: "unsafe name", setup: func(_ *testing.T, _ *bloodBuild, o *BloodBuildOptions) { o.ProjectName = ".." },
			want: "invalid project name"},
		{name: "unknown type", setup: func(_ *testing.T, _ *bloodBuild, o *BloodBuildOptions) { o.ProjectType = "plugin" },
			want: "unknown project type"},
		{name: "bad pull policy", setup: func(_ *testing.T, _ *bloodBuild, o *BloodBuildOptions) { o.PullPolicy = "often" },
			want: "invalid pull policy"},
		{name: "no manifest", setup: func(t *testing.T, b *bloodBuild, _ *BloodBuildOptions) {
			if err := os.Remove(filepath.Join(b.project, manifest)); err != nil {
				t.Fatal(err)
			}
		}, want: "no package.blood or workspace.blood found"},
		{name: "blood-dir without an install", setup: func(t *testing.T, b *bloodBuild, o *BloodBuildOptions) {
			dir := b.path("flag")
			o.BloodDir = &dir
			expectNothingStarted(t, b)
		}, want: "no complete Blood install in --blood-dir"},
		{name: "blood-dir is not the default version", setup: func(t *testing.T, b *bloodBuild, o *BloodBuildOptions) {
			b.installerLayout("flag")
			b.install("flag/toolchains/v0.0.27")
			dir := b.path("flag/toolchains/v0.0.27")
			o.BloodDir = &dir
			expectNothingStarted(t, b)
		}, want: "--env BLOOD_VERSION=0.0.27"},
		{name: "no home folder", setup: func(t *testing.T, _ *bloodBuild, _ *BloodBuildOptions) { t.Setenv("HOME", "") },
			want: "finding the home folder: $HOME is not defined; set HOME, or pass --blood-dir \"\""},
		{name: "relative cache folder", setup: func(t *testing.T, _ *bloodBuild, _ *BloodBuildOptions) {
			t.Setenv("XDG_CACHE_HOME", "relative")
		}, want: "XDG_CACHE_HOME, or pass --blood-dir \"\""},
		{name: "mount folder cannot be created", setup: func(t *testing.T, b *bloodBuild, _ *BloodBuildOptions) {
			b.file("cache", 0o644)
		}, want: "creating Blood folder"},
		{name: "docker fails", setup: func(_ *testing.T, b *bloodBuild, _ *BloodBuildOptions) {
			b.runner.Err = errors.New("exit status 1")
		}, want: "blood build failed: exit status 1"},
		{name: "no program", setup: func(*testing.T, *bloodBuild, *BloodBuildOptions) {},
			want: "produced no"},
		{name: "program of an earlier build", setup: func(t *testing.T, b *bloodBuild, _ *BloodBuildOptions) {
			writeFile(t, filepath.Join(b.project, bloodArtifactsDir, bloodTestProject), "stale")
		}, want: "produced no"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBloodBuild(t, "false", map[string]string{manifest: bloodEntryManifest})
			opts := b.options()
			tt.setup(t, b, &opts)
			err := BuildBloodProject(opts)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want %q", err, tt.want)
			}
		})
	}
}

// expectNothingStarted checks after the test that no container ran and no host
// folder was created.
func expectNothingStarted(t *testing.T, b *bloodBuild) {
	t.Helper()
	t.Cleanup(func() {
		if len(b.runner.Args) != 0 {
			t.Errorf("docker ran: %v", b.runner.Args)
		}
		if _, err := os.Stat(b.path("cache")); !os.IsNotExist(err) {
			t.Errorf("host folders were created: %v", err)
		}
	})
}

// CI and an empty --blood-dir must not need the user's folders.
func TestResolveLocalBloodHostNeedsNoFolders(t *testing.T) {
	empty := ""
	tests := []struct {
		name     string
		ci       string
		bloodDir *string
	}{
		{name: "CI", ci: "true"},
		{name: "empty blood-dir", ci: "false", bloodDir: &empty},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CI", tt.ci)
			t.Setenv("HOME", "")
			t.Setenv("XDG_CACHE_HOME", "")
			host, err := resolveLocalBloodHost(tt.bloodDir, t.TempDir(), false)
			if err != nil || len(host.Mounts) != 0 {
				t.Errorf("host = %+v, err = %v", host, err)
			}
		})
	}
}

func TestRemoveStaleProgram(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, bloodTestProject)
	writeFile(t, program, "old")
	if err := removeStaleProgram(program); err != nil || isRegularFile(program) {
		t.Errorf("program kept: %v", err)
	}
	if err := removeStaleProgram(dir); err != nil {
		t.Errorf("a directory is left alone: %v", err)
	}
}

func TestBloodResolveDefaults(t *testing.T) {
	setPullRegistry(t, testPullRegistry)
	o := BloodBuildOptions{ProjectDir: "projects/tool"}
	o.resolveBloodDefaults()
	want := BloodBuildOptions{
		ProjectDir:  "projects/tool",
		ProjectName: "tool",
		ArtifactDir: filepath.Join("artifacts", "projects", "tool"),
		BuildImage:  testPullRegistry + "/duplicateguid/golem/build-blood:1-latest",
		PullPolicy:  PullPolicyAlways,
	}
	if o.ProjectName != want.ProjectName || o.ArtifactDir != want.ArtifactDir ||
		o.BuildImage != want.BuildImage || o.PullPolicy != want.PullPolicy {
		t.Errorf("got %+v, want %+v", o, want)
	}

	o = BloodBuildOptions{ProjectDir: "p", BuildImage: "localhost/build-blood:1-latest"}
	o.resolveBloodDefaults()
	if o.PullPolicy != PullPolicyMissing {
		t.Errorf("pull policy of a local image = %q", o.PullPolicy)
	}
}

func TestDetectBloodProjectType(t *testing.T) {
	const (
		pkg = bloodPackageManifest
		ws  = bloodWorkspaceManifest
	)
	tests := []struct {
		name   string
		files  map[string]string
		entry  string
		want   ProjectType
		reason string
	}{
		{name: "entry field", files: map[string]string{pkg: bloodEntryManifest}, want: ProjectTypeExecutable, reason: "has an entry field"},
		{name: "one line", files: map[string]string{pkg: `Package { name: "a", entry :"a.main" }`}, want: ProjectTypeExecutable, reason: "has an entry field"},
		{name: "value on the next line", files: map[string]string{pkg: "Package {\n entry:\n  \"a.main\" // the program\n}"}, want: ProjectTypeExecutable, reason: "has an entry field"},
		{name: "no entry", files: map[string]string{pkg: bloodLibManifest}, want: ProjectTypeLibrary, reason: "has no entry field"},
		{name: "commented out", files: map[string]string{pkg: "Package {\n    // entry: \"a.main\"\n}"}, want: ProjectTypeLibrary, reason: "has no entry field"},
		{name: "after a trailing comment", files: map[string]string{pkg: "Package {\n    name: \"a\" // entry: \"a.main\"\n}"}, want: ProjectTypeLibrary, reason: "has no entry field"},
		{name: "inside a string", files: map[string]string{pkg: `Package { description: "see \"entry: x\" // entry: y" }`}, want: ProjectTypeLibrary, reason: "has no entry field"},
		{name: "after a string with slashes", files: map[string]string{pkg: `Package { url: "https://x.y", entry: "a.main" }`}, want: ProjectTypeExecutable, reason: "has an entry field"},
		{name: "workspace root", files: map[string]string{ws: "Workspace {}"}, want: ProjectTypeLibrary, reason: "--entry builds one of its programs"},
		{name: "workspace root with entry", files: map[string]string{ws: "Workspace {}", pkg: bloodEntryManifest}, want: ProjectTypeExecutable, reason: "has an entry field"},
		{name: "--entry", files: map[string]string{ws: "Workspace {}"}, entry: "a.main", want: ProjectTypeExecutable, reason: "--entry is given"},
		{name: "no manifest", want: ProjectTypeLibrary, reason: "no package.blood found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, content := range tt.files {
				writeFile(t, filepath.Join(dir, name), content)
			}
			got, reason := DetectBloodProjectType(dir, tt.entry)
			if got != tt.want || !strings.Contains(reason, tt.reason) {
				t.Errorf("got %s (%s), want %s (%s)", got, reason, tt.want, tt.reason)
			}
		})
	}
}
