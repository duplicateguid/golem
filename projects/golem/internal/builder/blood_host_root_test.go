package builder

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A root that is the home folder or a parent of it is never mounted writable:
// only the version folder is, read-only.
func TestResolveBloodHostRootHoldingHome(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(f *bloodFixture)
		bloodDir string // relative to the fixture root; empty means PATH
		source   string
	}{
		{
			name:   "home",
			setup:  func(f *bloodFixture) { f.installerLayout("home"); f.setPath("home/bin") },
			source: "home/toolchains/v0.0.28",
		},
		{
			name:   "parent of home",
			setup:  func(f *bloodFixture) { f.installerLayout("."); f.setPath("bin") },
			source: "toolchains/v0.0.28",
		},
		{
			name: "symlinked HOME",
			setup: func(f *bloodFixture) {
				f.installerLayout("real/user")
				f.symlink(f.path("real/user"), "home")
				f.setPath("home/bin")
			},
			source: "real/user/toolchains/v0.0.28",
		},
		{
			name: "parent of a symlinked HOME",
			setup: func(f *bloodFixture) {
				f.installerLayout("real")
				f.file("real/user/notes.txt", 0o644)
				f.symlink(f.path("real/user"), "home")
				f.setPath("real/bin")
			},
			source: "real/toolchains/v0.0.28",
		},
		{
			name:     "blood-dir is home",
			setup:    func(f *bloodFixture) { f.installerLayout("home") },
			bloodDir: "home", source: "home/toolchains/v0.0.28",
		},
		{
			name: "blood-dir is another version below home",
			setup: func(f *bloodFixture) {
				f.installerLayout("home")
				f.install("home/toolchains/v0.0.27")
			},
			bloodDir: "home/toolchains/v0.0.27", source: "home/toolchains/v0.0.27",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newBloodFixture(t)
			tt.setup(f)
			in := f.input()
			if tt.bloodDir != "" {
				dir := f.path(tt.bloodDir)
				in.BloodDir = &dir
			}

			got := installMount(t, f.resolve(in))

			want := BloodMount{Source: f.path(tt.source), Target: bloodManagedTarget, ReadOnly: true}
			if got != want {
				t.Errorf("install mount = %+v, want %+v", got, want)
			}
		})
	}
}

// The folder Blood would be installed into is rejected when it leads to the
// home folder or a parent of it.
func TestResolveBloodHostInstallFolderHoldingHome(t *testing.T) {
	tests := []struct {
		name         string
		link, target string
		goarch       string
	}{
		{name: "~/.blood is home", link: "home/.blood", target: "."},
		{name: "~/.blood is a parent of home", link: "home/.blood", target: ".."},
		{name: "cache folder of another host", link: "cache/golem/blood", target: "../../home", goarch: "arm64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newBloodFixture(t)
			if err := os.MkdirAll(f.home, 0o755); err != nil {
				t.Fatal(err)
			}
			f.symlink(tt.target, tt.link)
			in := f.input()
			if tt.goarch != "" {
				in.GOARCH = tt.goarch
			}

			host, err := ResolveBloodHost(in)

			if err == nil || !strings.Contains(err.Error(), f.path(tt.link)+" leads to ") ||
				!strings.Contains(err.Error(), bloodNoHostHint) {
				t.Fatalf("error = %v, host = %+v", err, host)
			}
			if len(host.Mounts) > 0 || len(host.Dirs) > 0 {
				t.Errorf("want nothing to mount or create, got %+v", host)
			}
		})
	}
}

func TestHoldsHome(t *testing.T) {
	f := newBloodFixture(t)
	if err := os.MkdirAll(f.home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(f.root)
	tests := []struct {
		name string
		dir  string
		home string
		want bool
	}{
		{name: "file system root", dir: string(filepath.Separator), home: f.home, want: true},
		{name: "home", dir: f.home, home: f.home, want: true},
		{name: "relative home", dir: f.root, home: "home", want: true},
		{name: "home that does not exist", dir: f.root, home: f.path("gone"), want: true},
		{name: "below home", dir: f.path("home/.blood"), home: f.home},
		{name: "sibling with the same prefix", dir: f.path("hom"), home: f.home},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := holdsHome(tt.dir, tt.home); got != tt.want {
				t.Errorf("holdsHome(%q, %q) = %v, want %v", tt.dir, tt.home, got, tt.want)
			}
		})
	}
}

// --blood-dir is an error whenever the blood it leads to is not in the default
// version folder, and works for the folders of an install that lead to it.
func TestResolveBloodHostBloodDirLeadsTo(t *testing.T) {
	const root = "home/.blood"
	tests := []struct {
		name    string
		setup   func(f *bloodFixture)
		dir     string
		wantErr bool
	}{
		{name: "root", dir: root},
		{name: "default", dir: root + "/default"},
		{name: "bin", dir: root + "/bin"},
		{name: "blood link to another version", dir: "shim", wantErr: true,
			setup: func(f *bloodFixture) { f.symlink(f.path(root+"/toolchains/v0.0.27/blood"), "shim/blood") }},
		{name: "default link to another version", dir: "other", wantErr: true,
			setup: func(f *bloodFixture) { f.symlink(f.path(root+"/toolchains/v0.0.27"), "other/default") }},
		{name: "bin link to another version", dir: "other", wantErr: true,
			setup: func(f *bloodFixture) { f.symlink(f.path(root+"/toolchains/v0.0.27/blood"), "other/bin/blood") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newBloodFixture(t)
			f.installerLayout(root)
			f.install(root + "/toolchains/v0.0.27")
			if tt.setup != nil {
				tt.setup(f)
			}
			in := f.input()
			dir := f.path(tt.dir)
			in.BloodDir = &dir

			host, err := ResolveBloodHost(in)

			if tt.wantErr {
				want := "--blood-dir " + f.path(root) + " --env BLOOD_VERSION=0.0.27"
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("error = %v, want %q", err, want)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveBloodHost: %v", err)
			}
			want := BloodMount{Source: f.path(root), Target: bloodRootTarget}
			if got := installMount(t, host); got != want {
				t.Errorf("install mount = %+v, want %+v", got, want)
			}
		})
	}
}
