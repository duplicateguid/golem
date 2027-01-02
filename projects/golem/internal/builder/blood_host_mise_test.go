package builder

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	miseInstall = "data/mise/installs/blood/0.0.30"
	miseLatest  = "data/mise/installs/blood/latest"
	// miseTestTimeout is ample for a script that answers at once.
	miseTestTimeout = 30 * time.Second
)

// mise puts a mise program on PATH, with Blood only as one of its shims, and an
// install of mise's that nothing else leads to.
func (f *bloodFixture) mise() {
	f.t.Helper()
	f.file("bin/mise", 0o755)
	f.symlink(f.path("bin/mise"), "shims/blood")
	f.install(miseInstall)
	f.symlink("0.0.30", miseLatest)
	f.setPath("shims", "bin")
}

// stubMiseWhich replaces the call of mise and returns the calls made, each as
// the program and the project folder.
func stubMiseWhich(t *testing.T, output string, err error) *[][2]string {
	t.Helper()
	calls := &[][2]string{}
	orig := miseWhichBloodFn
	miseWhichBloodFn = func(mise, projectDir string) (string, error) {
		*calls = append(*calls, [2]string{mise, projectDir})
		return output, err
	}
	t.Cleanup(func() { miseWhichBloodFn = orig })
	return calls
}

// miseScript writes an executable shell script and returns its path.
func miseScript(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == goosWindows {
		t.Skip("needs a POSIX shell")
	}
	path := filepath.Join(t.TempDir(), miseBinaryName)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// The order is PATH, mise, ~/.blood, and mise is asked only when its answer can
// be used.
func TestResolveBloodHostMise(t *testing.T) {
	const homeRoot = "home/.blood"
	fromMise := BloodMount{Source: miseInstall, Target: bloodManagedTarget, ReadOnly: true}
	fromHome := BloodMount{Source: homeRoot, Target: bloodRootTarget}
	empty := ""
	tests := []struct {
		name     string
		setup    func(f *bloodFixture)
		edit     func(f *bloodFixture, in *BloodHostInput)
		answer   string // relative to the fixture root
		err      error
		want     BloodMount // Source is relative to the fixture root; empty means no mount
		notAsked bool
	}{
		{name: "shims only", answer: miseLatest + "/blood", want: fromMise},
		{name: "before ~/.blood", setup: func(f *bloodFixture) { f.installerLayout(homeRoot) },
			answer: miseLatest + "/blood", want: fromMise},
		{name: "after PATH", setup: func(f *bloodFixture) { f.install("onpath"); f.setPath("shims", "bin", "onpath") },
			answer: miseLatest + "/blood", notAsked: true,
			want: BloodMount{Source: "onpath", Target: bloodManagedTarget, ReadOnly: true}},
		{name: "mise uses an install made by Blood's installer", setup: func(f *bloodFixture) { f.installerLayout("x") },
			answer: "x/default/blood", want: BloodMount{Source: "x", Target: bloodRootTarget}},
		{name: "the caller chooses the release", edit: func(_ *bloodFixture, in *BloodHostInput) { in.ChoosesRelease = true },
			notAsked: true, want: fromHome},
		{name: "the caller chooses the release, Blood on PATH",
			setup:    func(f *bloodFixture) { f.install("onpath"); f.setPath("shims", "bin", "onpath") },
			edit:     func(_ *bloodFixture, in *BloodHostInput) { in.ChoosesRelease = true },
			notAsked: true, want: BloodMount{Source: "onpath", Target: bloodManagedTarget, ReadOnly: true}},
		{name: "mise missing", setup: func(f *bloodFixture) { f.setPath("shims") }, notAsked: true, want: fromHome},
		{name: "mise fails", err: errors.New("exit status 1"), answer: miseLatest + "/blood", want: fromHome},
		{name: "incomplete install", setup: func(f *bloodFixture) { f.file("half/blood", 0o755) },
			answer: "half/blood", want: fromHome},
		{name: "incomplete install, complete ~/.blood",
			setup:  func(f *bloodFixture) { f.file("half/blood", 0o755); f.install(homeRoot) },
			answer: "half/blood", want: BloodMount{Source: homeRoot, Target: bloodManagedTarget, ReadOnly: true}},
		{name: "another host system", edit: func(_ *bloodFixture, in *BloodHostInput) { in.GOARCH = "arm64" },
			notAsked: true, want: BloodMount{Source: "cache/golem/blood", Target: bloodRootTarget}},
		{name: "blood-dir", setup: func(f *bloodFixture) { f.installerLayout("flag") },
			edit:     func(f *bloodFixture, in *BloodHostInput) { dir := f.path("flag"); in.BloodDir = &dir },
			notAsked: true, want: BloodMount{Source: "flag", Target: bloodRootTarget}},
		{name: "empty blood-dir", edit: func(_ *bloodFixture, in *BloodHostInput) { in.BloodDir = &empty }, notAsked: true},
		{name: "CI", edit: func(f *bloodFixture, _ *BloodHostInput) { f.t.Setenv("CI", "true") }, notAsked: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newBloodFixture(t)
			f.mise()
			if tt.setup != nil {
				tt.setup(f)
			}
			in := f.input()
			in.ProjectDir = f.path("work/app")
			if tt.edit != nil {
				tt.edit(f, &in)
			}
			calls := stubMiseWhich(t, f.path(tt.answer)+"\n", tt.err)

			host := f.resolve(in)

			assertMiseMount(t, f, host, tt.want)
			wantCall := [2]string{f.path("bin/mise"), in.ProjectDir}
			if asked := len(*calls) == 1 && (*calls)[0] == wantCall; asked == tt.notAsked || len(*calls) > 1 {
				t.Errorf("calls of mise = %v, want none: %v", *calls, tt.notAsked)
			}
		})
	}
}

// assertMiseMount checks the install mount, whose source in want is relative to
// the fixture root, or that nothing is mounted when want is empty.
func assertMiseMount(t *testing.T, f *bloodFixture, host BloodHost, want BloodMount) {
	t.Helper()
	if want.Source == "" {
		if len(host.Mounts) != 0 {
			t.Errorf("mounts = %+v, want none", host.Mounts)
		}
		return
	}
	want.Source = f.path(want.Source)
	if got := installMount(t, host); got != want {
		t.Errorf("install mount = %+v, want %+v", got, want)
	}
}

func TestBloodBinaryFromMiseOutput(t *testing.T) {
	const install = miseInstall + "/blood"
	tests := []struct {
		name   string
		setup  func(f *bloodFixture)
		output func(f *bloodFixture) string
		want   string // relative to the fixture root; empty means refused
	}{
		{name: "one line", output: func(f *bloodFixture) string { return f.path(install) + "\n" }, want: install},
		{name: "no line end", output: func(f *bloodFixture) string { return f.path(install) }, want: install},
		{name: "symlinks are resolved", output: func(f *bloodFixture) string { return f.path(miseLatest+"/blood") + "\n" }, want: install},
		{name: "folder with a space and a colon", setup: func(f *bloodFixture) { f.install("my data:1") },
			output: func(f *bloodFixture) string { return f.path("my data:1/blood") + "\n" }, want: "my data:1/blood"},
		{name: "empty", output: func(*bloodFixture) string { return "" }},
		{name: "empty line", output: func(*bloodFixture) string { return "\n" }},
		{name: "relative", output: func(*bloodFixture) string { return install + "\n" }},
		{name: "two lines", output: func(f *bloodFixture) string { return f.path(install) + "\n" + f.path(install) + "\n" }},
		{name: "warning before the path", output: func(f *bloodFixture) string { return "mise WARN old\n" + f.path(install) + "\n" }},
		{name: "blank line after the path", output: func(f *bloodFixture) string { return f.path(install) + "\n\n" }},
		{name: "missing file", output: func(f *bloodFixture) string { return f.path("gone/blood") + "\n" }},
		{name: "folder of the install", output: func(f *bloodFixture) string { return f.path(miseInstall) + "\n" }},
		{name: "shim", output: func(f *bloodFixture) string { return f.path("shims/blood") + "\n" }},
		{name: "comma", setup: func(f *bloodFixture) { f.install("a,readonly=false") },
			output: func(f *bloodFixture) string { return f.path("a,readonly=false/blood") + "\n" }},
		{name: "link to a folder with a comma",
			setup:  func(f *bloodFixture) { f.install("a,b"); f.symlink(f.path("a,b"), "plain") },
			output: func(f *bloodFixture) string { return f.path("plain/blood") + "\n" }},
		{name: "quote", setup: func(f *bloodFixture) { f.install(`a"b`) },
			output: func(f *bloodFixture) string { return f.path(`a"b/blood`) + "\n" }},
		{name: "line end in the folder name", setup: func(f *bloodFixture) { f.install("a\nb") },
			output: func(f *bloodFixture) string { return f.path("a\nb/blood") + "\n" }},
		{name: "home folder", setup: func(f *bloodFixture) { f.install("home") },
			output: func(f *bloodFixture) string { return f.path("home/blood") + "\n" }},
		{name: "parent of the home folder", setup: func(f *bloodFixture) { f.install(".") },
			output: func(f *bloodFixture) string { return f.path("blood") + "\n" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newBloodFixture(t)
			f.mise()
			if tt.setup != nil {
				tt.setup(f)
			}
			// A relative answer must be refused although it leads to an install.
			t.Chdir(f.root)
			want := ""
			if tt.want != "" {
				want = f.path(tt.want)
			}
			if got := bloodBinaryFromMiseOutput(tt.output(f), f.home); got != want {
				t.Errorf("binary = %q, want %q", got, want)
			}
		})
	}
}

func TestExecutableOnPath(t *testing.T) {
	tests := []struct {
		name  string
		setup func(f *bloodFixture)
		want  string
	}{
		{name: "first match", setup: func(f *bloodFixture) {
			f.file("a/mise", 0o755)
			f.file("b/mise", 0o755)
			f.setPath("none", "a", "b")
		}, want: "a/mise"},
		{name: "not executable", setup: func(f *bloodFixture) {
			f.file("a/mise", 0o644)
			f.file("b/mise", 0o755)
			f.setPath("a", "b")
		}, want: "b/mise"},
		{name: "folder", setup: func(f *bloodFixture) { f.file("a/mise/file", 0o644); f.setPath("a") }},
		{name: "relative entry", setup: func(f *bloodFixture) { f.file("a/mise", 0o755); f.env["PATH"] = "a" }},
		{name: "no PATH", setup: func(*bloodFixture) {}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newBloodFixture(t)
			tt.setup(f)
			t.Chdir(f.root)
			want := ""
			if tt.want != "" {
				want = f.path(tt.want)
			}
			if got := executableOnPath(f.env["PATH"], miseBinaryName); got != want {
				t.Errorf("path = %q, want %q", got, want)
			}
		})
	}
}

func TestMiseWhichBlood(t *testing.T) {
	const sleepSeconds = 20
	tests := []struct {
		name    string
		script  string
		timeout time.Duration
		want    string // "PROJECT" stands for the project folder
		wantErr bool
		errHas  []string
		errLack string
	}{
		{name: "answers in the project folder", script: `echo "$(pwd -P) $*"`, timeout: miseTestTimeout, want: "PROJECT which blood\n"},
		{name: "messages are not part of the answer", script: "echo warning >&2; echo /x/blood", timeout: miseTestTimeout, want: "/x/blood\n"},
		{name: "fails after an answer", script: "echo /x/blood; exit 1", timeout: miseTestTimeout, wantErr: true},
		{name: "fails with messages", script: "printf 'one\\ntwo\\nthree\\nfour\\n' >&2; exit 1",
			timeout: miseTestTimeout, wantErr: true, errHas: []string{"exit status 1", "one\ntwo\nthree"}, errLack: "four"},
		{name: "slow", script: "echo /x/blood; exec sleep 20", timeout: 100 * time.Millisecond, wantErr: true,
			errHas: []string{"did not answer within 100ms"}},
		{name: "slow with a child that keeps the output open", script: "echo /x/blood; sleep 20; exit 0",
			timeout: 100 * time.Millisecond, wantErr: true},
		{name: "exits but leaves a child that keeps the output open", script: "echo /x/blood; sleep 20 &",
			timeout: miseTestTimeout, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()

			got, err := miseWhichBlood(miseScript(t, tt.script), project, tt.timeout)

			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want one: %v", err, tt.wantErr)
			}
			assertErrorText(t, err, tt.errHas, tt.errLack)
			if want := strings.Replace(tt.want, "PROJECT", project, 1); got != want {
				t.Errorf("output = %q, want %q", got, want)
			}
			if took := time.Since(start); took >= sleepSeconds*time.Second {
				t.Errorf("took %v: the timeout does not bound the call", took)
			}
		})
	}
}

// assertErrorText checks that err holds every text in has, and not lack.
func assertErrorText(t *testing.T, err error, has []string, lack string) {
	t.Helper()
	for _, want := range has {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want %q in it", err, want)
		}
	}
	if lack != "" && err != nil && strings.Contains(err.Error(), lack) {
		t.Errorf("error = %v, want no %q in it", err, lack)
	}
}

// A build must not hang on mise.
func TestMiseTimeoutIsShort(t *testing.T) {
	if miseTimeout < time.Second || miseTimeout > 10*time.Second {
		t.Errorf("miseTimeout = %v, want a few seconds", miseTimeout)
	}
}

func TestMiseWhichBloodCannotStart(t *testing.T) {
	if got, err := miseWhichBlood(filepath.Join(t.TempDir(), miseBinaryName), t.TempDir(), miseTestTimeout); err == nil {
		t.Errorf("want an error, got %q", got)
	}
}

// The whole way: a build asks the mise on PATH, in the project folder, and
// mounts the install it names, unless the caller chooses the Blood release.
func TestBuildBloodProjectUsesMise(t *testing.T) {
	if !isBloodNativeHost(BloodHostInput{GOOS: runtime.GOOS, GOARCH: runtime.GOARCH}) {
		t.Skip("only x86-64 Linux uses the host's own install")
	}
	tests := []struct {
		name     string
		update   bool
		env      []string
		host     string // BLOOD_VERSION on the host
		hostUp   string // BLOOD_UPDATE on the host
		fromHome bool
	}{
		{name: "plain build"},
		{name: "update", update: true, fromHome: true},
		{name: "version", env: []string{"BLOOD_VERSION=0.0.28"}, fromHome: true},
		{name: "version of the host", env: []string{bloodVersionKey}, host: "0.0.28", fromHome: true},
		{name: "empty version", env: []string{"BLOOD_VERSION="}, host: "0.0.28"},
		{name: "version the host does not set", env: []string{bloodVersionKey}},
		{name: "version of the host that is not passed", host: "0.0.28"},
		{name: "update from env", env: []string{"BLOOD_UPDATE=1"}, fromHome: true},
		{name: "update of the host", env: []string{bloodUpdateKey}, hostUp: "1", fromHome: true},
		{name: "update the host does not set", env: []string{bloodUpdateKey}},
		{name: "update off", env: []string{"BLOOD_UPDATE=0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newBloodBuild(t, "false", map[string]string{bloodPackageManifest: bloodLibManifest})
			b.install(miseInstall)
			writeFile(t, filepath.Join(b.project, "answer"), b.path(miseInstall)+"/blood\n")
			t.Setenv("PATH", filepath.Dir(miseScript(t, `read -r line < answer; echo "$line"`)))
			t.Setenv(bloodVersionKey, tt.host)
			t.Setenv(bloodUpdateKey, tt.hostUp)
			opts := b.options()
			opts.UpdateBlood, opts.ExtraEnv = tt.update, tt.env

			if err := BuildBloodProject(opts); err != nil {
				t.Fatalf("BuildBloodProject: %v", err)
			}

			want := "type=bind,src=" + b.path(miseInstall) + ",dst=" + bloodManagedTarget + ",readonly"
			if tt.fromHome {
				want = "type=bind,src=" + filepath.Join(b.home, bloodHomeDir) + ",dst=" + bloodRootTarget
			}
			if mounts := flagValues(b.args(t), flagMount); !slices.Contains(mounts, want) {
				t.Errorf("mounts = %v, want %q", mounts, want)
			}
		})
	}
}

func TestBloodChoosesRelease(t *testing.T) {
	tests := []struct {
		name   string
		update bool
		env    []string
		host   map[string]string // the host's BLOOD_ variables; others are unset
		want   bool
	}{
		{name: "nothing"},
		{name: "update", update: true, want: true},
		{name: "version", env: []string{"A=1", "BLOOD_VERSION=0.0.28"}, want: true},
		{name: "last entry wins", env: []string{"BLOOD_VERSION=0.0.28", "BLOOD_VERSION="}},
		{name: "another variable", env: []string{"BLOOD_VERSIONS=0.0.28"}},
		{name: "bare version of the host", env: []string{bloodVersionKey},
			host: map[string]string{bloodVersionKey: "0.0.28"}, want: true},
		{name: "bare version the host does not set", env: []string{"BLOOD_VERSION=0.0.28", bloodVersionKey}, want: true},
		{name: "bare version the host sets empty", env: []string{"BLOOD_VERSION=0.0.28", bloodVersionKey},
			host: map[string]string{bloodVersionKey: ""}},
		{name: "update from env", env: []string{"BLOOD_UPDATE=1"}, want: true},
		{name: "update off", env: []string{"BLOOD_UPDATE=0"}},
		{name: "update that build.sh ignores", env: []string{"BLOOD_UPDATE=true"}},
		{name: "last update entry wins", env: []string{"BLOOD_UPDATE=1", "BLOOD_UPDATE=0"}},
		{name: "bare update of the host", env: []string{bloodUpdateKey},
			host: map[string]string{bloodUpdateKey: "1"}, want: true},
		{name: "bare update the host does not set", env: []string{bloodUpdateKey}},
		{name: "update of the host that is not passed", host: map[string]string{bloodUpdateKey: "1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, key := range []string{bloodVersionKey, bloodUpdateKey} {
				value, set := tt.host[key]
				t.Setenv(key, value) // restores the variable after the test
				if !set {
					if err := os.Unsetenv(key); err != nil {
						t.Fatal(err)
					}
				}
			}
			opts := BloodBuildOptions{UpdateBlood: tt.update, ExtraEnv: tt.env}
			if got := opts.choosesRelease(); got != tt.want {
				t.Errorf("choosesRelease() = %v, want %v", got, tt.want)
			}
		})
	}
}
