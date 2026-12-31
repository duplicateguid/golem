package builder

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// bloodFixture is a temporary home, cache folder and environment, so no test
// reaches the real ~/.blood.
type bloodFixture struct {
	t    *testing.T
	root string
	home string
	env  map[string]string
}

func newBloodFixture(t *testing.T) *bloodFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CI", "false")
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	return &bloodFixture{t: t, root: root, home: home, env: map[string]string{}}
}

func (f *bloodFixture) path(rel string) string {
	return filepath.Join(f.root, filepath.FromSlash(rel))
}

func (f *bloodFixture) file(rel string, mode os.FileMode) {
	f.t.Helper()
	p := f.path(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), mode); err != nil {
		f.t.Fatal(err)
	}
}

// install writes a complete install into the folder rel.
func (f *bloodFixture) install(rel string) {
	f.t.Helper()
	f.file(rel+"/blood", 0o755)
	f.file(rel+"/std-store/sysroot.k2", 0o644)
}

func (f *bloodFixture) symlink(target, rel string) {
	f.t.Helper()
	p := f.path(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		f.t.Fatal(err)
	}
}

// installerLayout writes what Blood's installer leaves in the folder rel.
func (f *bloodFixture) installerLayout(rel string) {
	f.t.Helper()
	f.install(rel + "/toolchains/v0.0.28")
	f.symlink("toolchains/v0.0.28", rel+"/default")
	f.symlink("../default/blood", rel+"/bin/blood")
}

func (f *bloodFixture) setPath(rels ...string) {
	dirs := make([]string, len(rels))
	for i, rel := range rels {
		dirs[i] = f.path(rel)
	}
	f.env["PATH"] = strings.Join(dirs, string(os.PathListSeparator))
}

func (f *bloodFixture) input() BloodHostInput {
	return BloodHostInput{
		GOOS:     "linux",
		GOARCH:   "amd64",
		Getenv:   func(k string) string { return f.env[k] },
		HomeDir:  f.home,
		CacheDir: f.path("cache"),
	}
}

func (f *bloodFixture) resolve(in BloodHostInput) BloodHost {
	f.t.Helper()
	host, err := ResolveBloodHost(in)
	if err != nil {
		f.t.Fatalf("ResolveBloodHost: %v", err)
	}
	return host
}

func installMount(t *testing.T, host BloodHost) BloodMount {
	t.Helper()
	for _, m := range host.Mounts {
		if m.Target == bloodRootTarget || m.Target == bloodManagedTarget {
			return m
		}
	}
	t.Fatalf("no install mount in %+v", host.Mounts)
	return BloodMount{}
}

func TestResolveBloodHostInstall(t *testing.T) {
	const (
		homeRoot = "home/.blood"
		golemDir = "cache/golem/blood"
	)
	tests := []struct {
		name     string
		setup    func(f *bloodFixture)
		bloodDir string // relative to the fixture root; "-" means not given
		goos     string
		goarch   string
		source   string
		managed  bool
		created  bool
	}{
		{name: "none found creates ~/.blood", source: homeRoot, created: true},
		{name: "installer layout in ~/.blood", setup: func(f *bloodFixture) { f.installerLayout(homeRoot) }, source: homeRoot},
		{name: "by hand in ~/.blood", setup: func(f *bloodFixture) { f.install(homeRoot) }, source: homeRoot, managed: true},
		{
			name: "blood-dir is an installer root",
			setup: func(f *bloodFixture) {
				f.installerLayout("flag")
				f.install("onpath")
				f.setPath("onpath")
			},
			bloodDir: "flag", source: "flag",
		},
		{name: "blood-dir is a folder placed by hand", setup: func(f *bloodFixture) { f.install("flag") }, bloodDir: "flag", source: "flag", managed: true},
		{name: "blood-dir is a version folder", setup: func(f *bloodFixture) { f.installerLayout("flag") }, bloodDir: "flag/toolchains/v0.0.28", source: "flag"},
		{
			name: "PATH before ~/.blood",
			setup: func(f *bloodFixture) {
				f.installerLayout(homeRoot)
				f.installerLayout("other")
				f.setPath("other/bin")
			},
			source: "other",
		},
		{
			name: "symlink on PATH to a moved installer root",
			setup: func(f *bloodFixture) {
				f.installerLayout("moved")
				f.symlink(f.path("moved/bin/blood"), "usr/bin/blood")
				f.setPath("usr/bin")
			},
			source: "moved",
		},
		{
			name: "symlink on PATH to a package manager folder",
			setup: func(f *bloodFixture) {
				f.install("pkg/lib/blood-0.0.28")
				f.symlink(f.path("pkg/lib/blood-0.0.28/blood"), "pkg/bin/blood")
				f.setPath("pkg/bin")
			},
			source: "pkg/lib/blood-0.0.28", managed: true,
		},
		{
			name: "toolchains folder without a version name",
			setup: func(f *bloodFixture) {
				f.install("x/toolchains/current")
				f.setPath("x/toolchains/current")
			},
			source: "x/toolchains/current", managed: true,
		},
		{
			name: "archive unpacked into the home toolchains folder, without default",
			setup: func(f *bloodFixture) {
				f.install("home/toolchains/v0.0.28")
				f.setPath("home/toolchains/v0.0.28")
			},
			source: "home/toolchains/v0.0.28", managed: true,
		},
		{
			name: "dangling default is no installer root",
			setup: func(f *bloodFixture) {
				f.install("x/toolchains/v0.0.28")
				f.symlink("toolchains/gone", "x/default")
				f.setPath("x/toolchains/v0.0.28")
			},
			source: "x/toolchains/v0.0.28", managed: true,
		},
		{
			name: "toolchains folder that only starts with v",
			setup: func(f *bloodFixture) {
				f.install("x/toolchains/vendor")
				f.symlink("toolchains/vendor", "x/default")
				f.setPath("x/toolchains/vendor")
			},
			source: "x/toolchains/vendor", managed: true,
		},
		{
			name: "shim on PATH is skipped",
			setup: func(f *bloodFixture) {
				f.file("shims/blood", 0o755)
				f.install("real")
				f.setPath("shims", "real")
			},
			source: "real", managed: true,
		},
		{
			name: "symlink to another program is skipped",
			setup: func(f *bloodFixture) {
				f.install("multi")
				f.file("multi/launcher", 0o755)
				f.symlink(f.path("multi/launcher"), "usr/bin/blood")
				f.setPath("usr/bin")
			},
			source: homeRoot, created: true,
		},
		{
			name: "binary that cannot run is skipped",
			setup: func(f *bloodFixture) {
				f.file("noexec/blood", 0o644)
				f.file("noexec/std-store/sysroot.k2", 0o644)
				f.setPath("noexec")
			},
			source: homeRoot, created: true,
		},
		{
			name: "directory named blood is skipped",
			setup: func(f *bloodFixture) {
				f.file("odd/blood/file", 0o644)
				f.setPath("odd")
			},
			source: homeRoot, created: true,
		},
		{
			name:   "install without its standard library is incomplete",
			setup:  func(f *bloodFixture) { f.file(homeRoot+"/toolchains/v1/blood", 0o755) },
			source: homeRoot, created: true,
		},
		{
			name:   "relative PATH entries are ignored",
			setup:  func(f *bloodFixture) { f.install("rel"); f.env["PATH"] = "rel"; f.t.Chdir(f.root) },
			source: homeRoot, created: true,
		},
		{
			name: "darwin ignores PATH and ~/.blood",
			setup: func(f *bloodFixture) {
				f.installerLayout(homeRoot)
				f.install("onpath")
				f.setPath("onpath")
			},
			goos: "darwin", goarch: "arm64", source: golemDir, created: true,
		},
		{name: "windows", goos: "windows", source: golemDir, created: true},
		{
			name:   "linux arm64",
			setup:  func(f *bloodFixture) { f.installerLayout(homeRoot) },
			goarch: "arm64", source: golemDir, created: true,
		},
		{
			name:  "blood-dir also applies on other hosts",
			setup: func(f *bloodFixture) { f.installerLayout("flag") },
			goos:  "darwin", goarch: "arm64", bloodDir: "flag", source: "flag",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newBloodFixture(t)
			if tt.setup != nil {
				tt.setup(f)
			}
			in := f.input()
			if tt.goos != "" {
				in.GOOS = tt.goos
			}
			if tt.goarch != "" {
				in.GOARCH = tt.goarch
			}
			if tt.bloodDir != "" {
				dir := f.path(tt.bloodDir)
				in.BloodDir = &dir
			}

			host := f.resolve(in)

			want := BloodMount{Source: f.path(tt.source), Target: bloodRootTarget}
			if tt.managed {
				want.Target, want.ReadOnly = bloodManagedTarget, true
			}
			if got := installMount(t, host); got != want {
				t.Errorf("install mount = %+v, want %+v", got, want)
			}
			if got := slices.Contains(host.Dirs, want.Source); got != tt.created {
				t.Errorf("created = %v, want %v (dirs %v)", got, tt.created, host.Dirs)
			}
		})
	}
}

func TestResolveBloodHostPackagesAndCheck(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{name: "BLOOD_PKG_CACHE", env: map[string]string{"BLOOD_PKG_CACHE": "a", "BLOOD_CACHE_DIR": "b", "XDG_CACHE_HOME": "c"}, want: "a"},
		{name: "BLOOD_CACHE_DIR", env: map[string]string{"BLOOD_CACHE_DIR": "b", "XDG_CACHE_HOME": "c"}, want: "b/v1/pkgs"},
		{name: "XDG_CACHE_HOME", env: map[string]string{"XDG_CACHE_HOME": "c"}, want: "c/blood/v1/pkgs"},
		{name: "home", want: "home/.cache/blood/v1/pkgs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newBloodFixture(t)
			for k, v := range tt.env {
				f.env[k] = f.path(v)
			}

			host := f.resolve(f.input())

			check := f.path("cache/golem/blood-check")
			pkgs := f.path(tt.want)
			for _, want := range []BloodMount{
				{Source: check, Target: bloodCheckTarget},
				{Source: pkgs, Target: bloodPkgsTarget},
			} {
				if !slices.Contains(host.Mounts, want) || !slices.Contains(host.Dirs, want.Source) {
					t.Errorf("missing %+v in %+v", want, host)
				}
			}
			if want := []string{"BLOOD_PKG_CACHE=/tmp/blood-pkgs"}; !slices.Equal(host.Env, want) {
				t.Errorf("env = %v, want %v", host.Env, want)
			}
		})
	}
}

// A --blood-dir without a complete install is an error, although PATH and
// ~/.blood hold complete ones.
func TestResolveBloodHostIncompleteBloodDir(t *testing.T) {
	tests := []struct {
		name         string
		setup        func(f *bloodFixture)
		goos, goarch string
	}{
		{name: "no standard library", setup: func(f *bloodFixture) { f.file("flag/blood", 0o755) }},
		{name: "not executable", setup: func(f *bloodFixture) {
			f.file("flag/blood", 0o644)
			f.file("flag/std-store/sysroot.k2", 0o644)
		}},
		{name: "missing folder"},
		{name: "not a Linux host", goos: "darwin", goarch: "arm64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newBloodFixture(t)
			f.installerLayout("home/.blood")
			f.install("onpath")
			f.setPath("onpath")
			if tt.setup != nil {
				tt.setup(f)
			}
			in := f.input()
			if tt.goos != "" {
				in.GOOS, in.GOARCH = tt.goos, tt.goarch
			}
			dir := f.path("flag")
			in.BloodDir = &dir

			host, err := ResolveBloodHost(in)

			want := "no complete Blood install in --blood-dir " + dir
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %v, want %q", err, want)
			}
			if len(host.Mounts) > 0 || len(host.Dirs) > 0 {
				t.Errorf("want nothing to mount or create, got %+v", host)
			}
		})
	}
}

func TestResolveBloodHostNothing(t *testing.T) {
	empty, missing := "", "/no/blood/here"
	tests := []struct {
		name     string
		ci       string
		bloodDir *string
		want     int
	}{
		{name: "local", ci: "false", want: 3},
		{name: "CI", ci: "true"},
		{name: "empty blood-dir", ci: "false", bloodDir: &empty},
		{name: "CI ignores a blood-dir without an install", ci: "true", bloodDir: &missing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newBloodFixture(t)
			t.Setenv("CI", tt.ci)
			in := f.input()
			in.BloodDir = tt.bloodDir

			host := f.resolve(in)

			if len(host.Mounts) != tt.want {
				t.Errorf("mounts = %+v, want %d", host.Mounts, tt.want)
			}
			if tt.want == 0 && (len(host.Dirs) > 0 || len(host.Env) > 0) {
				t.Errorf("want nothing, got %+v", host)
			}
			if _, err := os.Stat(f.home); !os.IsNotExist(err) {
				t.Errorf("resolving must not create folders: %v", err)
			}
		})
	}
}

func TestResolveBloodHostWithoutUserFolders(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(in *BloodHostInput)
	}{
		{name: "no home", mutate: func(in *BloodHostInput) { in.HomeDir = "" }},
		{name: "no cache", mutate: func(in *BloodHostInput) { in.CacheDir = "" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := newBloodFixture(t).input()
			tt.mutate(&in)
			if _, err := ResolveBloodHost(in); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

func TestBloodHostDockerArgs(t *testing.T) {
	f := newBloodFixture(t)
	host := BloodHost{
		Dirs: []string{f.path("made")},
		Mounts: []BloodMount{
			{Source: f.path("made"), Target: bloodRootTarget},
			{Source: f.path("ro"), Target: bloodManagedTarget, ReadOnly: true},
		},
		Env: []string{"A=b"},
	}

	got, err := host.DockerArgs()
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		"--mount", "type=bind,src=" + filepath.ToSlash(f.path("made")) + ",dst=/tmp/.blood",
		"--mount", "type=bind,src=" + filepath.ToSlash(f.path("ro")) + ",dst=/opt/blood-host,readonly",
		"-e", "A=b",
	}
	if !slices.Equal(got, want) {
		t.Errorf("args = %v, want %v", got, want)
	}
	if info, err := os.Stat(f.path("made")); err != nil || !info.IsDir() {
		t.Errorf("folder not created: %v", err)
	}
}

func TestBloodHostDockerArgsCreateFailure(t *testing.T) {
	f := newBloodFixture(t)
	f.file("plain", 0o644)
	if _, err := (BloodHost{Dirs: []string{f.path("plain/sub")}}).DockerArgs(); err == nil {
		t.Fatal("want an error")
	}
}
