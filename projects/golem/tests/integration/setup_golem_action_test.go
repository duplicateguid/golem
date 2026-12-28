//go:build integration && linux

package integration

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The composite actions under .github/actions keep their logic in scripts
// beside action.yml. These tests run those scripts the way the action steps
// do, with the runner's command files in a temp dir and fake `gol`, `gh` and
// `aqua` first on a PATH that holds nothing else but the system directories,
// so no real release, token or golem is ever touched.

const (
	sourceArtifact = "artifact"
	sourceRelease  = "release"

	// actionSystemPath is the rest of PATH for an action script: enough for
	// bash, jq, git and coreutils, and no developer-installed gol.
	actionSystemPath = "/usr/local/sbin:/usr/sbin:/usr/bin:/sbin:/bin"

	fakeGolVersion = "1.2.3"
	setupGolemDir  = "setup-golem"
	setupGolemSh   = "setup-golem.sh"
	errorMarker    = "::error::"
	tokenHint      = "check that github-token (GOLEM_TOKEN) has read access"

	// toolchainAquaVersionRelPath is the file that holds the aqua version the
	// toolchain is pinned to.
	toolchainAquaVersionRelPath = "toolchain/aqua-version.txt"
)

// fakeGol answers the gol commands the actions run and logs every call.
const fakeGol = `#!/bin/sh
printf 'gol %s\n' "$*" >> "$FAKE_LOG"
case "$1" in
version)
  [ -z "$FAKE_GOL_NO_VERSION" ] || exit 1
  printf '{"version":"` + fakeGolVersion + `"}\n' ;;
repo-version)
  [ -z "$FAKE_REPO_VERSION_EXIT" ] || exit "$FAKE_REPO_VERSION_EXIT"
  printf '%s\n' "$FAKE_REPO_VERSION" ;;
esac
exit 0
`

// fakeGh serves `gh release download` and `gh api` from files named in its
// environment and logs every call.
const fakeGh = `#!/bin/sh
printf 'gh %s\n' "$*" >> "$FAKE_LOG"
[ -z "$FAKE_GH_STDERR" ] || printf '%s\n' "$FAKE_GH_STDERR" >&2
case "$1" in
release)
  [ -z "$FAKE_GH_DOWNLOAD_FAIL" ] || exit 1
  dir=""
  while [ $# -gt 0 ]; do
    if [ "$1" = "--dir" ]; then dir="$2"; fi
    shift
  done
  [ -n "$FAKE_GH_NO_ASSET" ] || cp "$FAKE_GOL" "$dir/gol"
  exit 0 ;;
api)
  if [ "$2" = "-X" ]; then
    case "$4" in *"$FAKE_GH_FAIL_DELETE"*) [ -z "$FAKE_GH_FAIL_DELETE" ] || exit 1 ;; esac
    exit 0
  fi
  [ -z "$FAKE_GH_API_FAIL" ] || exit 1
  expr=""
  while [ $# -gt 0 ]; do
    if [ "$1" = "--jq" ]; then expr="$2"; fi
    shift
  done
  if [ -n "$expr" ]; then
    jq -r "$expr" "$FAKE_GH_RELEASES"
  else
    cat "$FAKE_GH_RELEASES"
  fi ;;
esac
exit 0
`

// actionRun is what one script run left behind.
type actionRun struct {
	out    string // combined stdout and stderr
	env    string // GITHUB_ENV
	path   string // GITHUB_PATH
	output string // GITHUB_OUTPUT
	log    string // calls to the fakes
	err    error
}

// actionSandbox holds the fakes and command files of one script run.
type actionSandbox struct {
	t    *testing.T
	dir  string
	bin  string
	env  map[string]string
	path []string
}

func newActionSandbox(t *testing.T) *actionSandbox {
	t.Helper()
	dir := t.TempDir()
	s := &actionSandbox{t: t, dir: dir, bin: filepath.Join(dir, "bin"), env: map[string]string{}}
	for _, sub := range []string{"bin", "home", "work"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s.writeExe(filepath.Join(dir, "fake-gol"), fakeGol)
	s.writeExe(filepath.Join(s.bin, "gh"), fakeGh)
	s.forwardTool("jq")
	s.path = []string{s.bin}
	return s
}

func (s *actionSandbox) writeExe(path, body string) {
	s.t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil { //nolint:gosec // test fakes must be executable
		s.t.Fatal(err)
	}
}

func (s *actionSandbox) write(name, body string) string {
	s.t.Helper()
	path := filepath.Join(s.dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		s.t.Fatal(err)
	}
	return path
}

// forwardTool makes the host's name runnable in the sandbox without putting the
// rest of the host PATH (which may hold a real gol) in front of the scripts.
// The forwarder runs it with the host PATH and HOME, from the test's own
// directory, so a version-manager shim that resolves by directory still finds
// it. Scripts therefore pass forwarded tools stdin or absolute paths only.
func (s *actionSandbox) forwardTool(name string) {
	s.t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		s.t.Fatalf("the action scripts need %s on the host: %v", name, err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		s.t.Fatal(err)
	}
	path, home := os.Getenv("PATH"), os.Getenv("HOME")
	if strings.Contains(path+home+cwd, "'") {
		s.t.Fatal("PATH, HOME or the working directory contains a single quote; cannot forward " + name)
	}
	s.writeExe(filepath.Join(s.bin, name),
		"#!/bin/sh\ncd '"+cwd+"' || exit 1\nPATH='"+path+"' HOME='"+home+"' exec "+name+" \"$@\"\n")
}

// hostEnvForActions is the host environment minus everything that steers the
// scripts or the fakes, so forwarded host tools keep their own configuration
// while every input the scripts read comes from the test.
func hostEnvForActions() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		steering := false
		for _, prefix := range []string{"GITHUB_", "RUNNER_", "GH_", "GOLEM_", "FAKE_", "GIT_"} {
			steering = steering || strings.HasPrefix(name, prefix)
		}
		if !steering {
			env = append(env, kv)
		}
	}
	return env
}

// golOnPath puts the fake gol on PATH, as if setup-golem had run.
func (s *actionSandbox) golOnPath() {
	s.t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.dir, "fake-gol"))
	if err != nil {
		s.t.Fatal(err)
	}
	s.writeExe(filepath.Join(s.bin, "gol"), string(raw))
}

// aquaOnPath puts a no-op aqua on PATH.
func (s *actionSandbox) aquaOnPath() {
	s.writeExe(filepath.Join(s.bin, "aqua"), "#!/bin/sh\nexit 0\n")
}

func readIfPresent(path string) string {
	raw, err := os.ReadFile(path) //nolint:gosec // test temp file
	if err != nil {
		return ""
	}
	return string(raw)
}

// run executes .github/actions/<action>/<script> with args in the sandbox's work dir.
func (s *actionSandbox) run(action, script string, args ...string) actionRun {
	s.t.Helper()
	path := filepath.Join(repoRootForGuards(s.t), ".github", "actions", action, script)
	files := map[string]string{}
	for _, f := range []string{"GITHUB_ENV", "GITHUB_PATH", "GITHUB_OUTPUT"} {
		files[f] = s.write(strings.ToLower(f), "")
	}
	logFile := s.write("fake-log", "")

	cmd := exec.Command("bash", append([]string{path}, args...)...)
	cmd.Dir = filepath.Join(s.dir, "work")
	cmd.Env = append(hostEnvForActions(), []string{
		"PATH=" + strings.Join(append(append([]string{}, s.path...), actionSystemPath), ":"),
		"HOME=" + filepath.Join(s.dir, "home"),
		"FAKE_LOG=" + logFile,
		"FAKE_GOL=" + filepath.Join(s.dir, "fake-gol"),
	}...)
	for k, v := range files {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	for k, v := range s.env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	return actionRun{
		out:    string(out),
		env:    readIfPresent(files["GITHUB_ENV"]),
		path:   readIfPresent(files["GITHUB_PATH"]),
		output: readIfPresent(files["GITHUB_OUTPUT"]),
		log:    readIfPresent(logFile),
		err:    err,
	}
}

// releaseList renders tags as the releases API's JSON: published stable
// releases, followed by the extra entries verbatim.
func releaseList(tags []string, extra ...string) string {
	entries := make([]string, 0, len(tags)+len(extra))
	for _, tag := range tags {
		entries = append(entries, `{"tag_name":"`+tag+`","draft":false,"prerelease":false}`)
	}
	return "[" + strings.Join(append(entries, extra...), ",") + "]"
}

// requireFailure fails unless the run failed with an ::error:: naming want.
func requireFailure(t *testing.T, run actionRun, want string) {
	t.Helper()
	var exitErr *exec.ExitError
	if !errors.As(run.err, &exitErr) {
		t.Fatalf("want a failing exit, got %v\n%s", run.err, run.out)
	}
	if !strings.Contains(run.out, errorMarker) || !strings.Contains(run.out, want) {
		t.Fatalf("want an %s annotation containing %q, got:\n%s", errorMarker, want, run.out)
	}
}

func requireSuccess(t *testing.T, run actionRun) {
	t.Helper()
	if run.err != nil {
		t.Fatalf("script failed: %v\n%s", run.err, run.out)
	}
}

// requireNoInjectedCommand fails when any output line starts a workflow command
// other than the script's own annotation: a control character in an input must
// not be able to start one.
func requireNoInjectedCommand(t *testing.T, out, injected string) {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, injected) {
			t.Fatalf("an input started its own workflow command %q:\n%s", line, out)
		}
	}
}

// runSetupGolemInstall runs the install command in mode with fixtures that
// let it succeed. TestSetupGolemPinIsImmutable uses it as its behavioural half.
func runSetupGolemInstall(t *testing.T, mode string) actionRun {
	t.Helper()
	s := newActionSandbox(t)
	s.env["SOURCE"] = mode
	switch mode {
	case sourceArtifact:
		artifact := filepath.Join(s.dir, "artifact")
		if err := os.MkdirAll(artifact, 0o755); err != nil {
			t.Fatal(err)
		}
		s.write("artifact/gol", fakeGol)
		s.env["ARTIFACT_DIR"] = artifact
	case sourceRelease:
		s.env["VERSION"] = "1-latest"
		s.env["GOLEM_REPO"] = "example/golem"
		s.env["INSTALL_DIR"] = filepath.Join(s.dir, "install")
		s.env["FAKE_GH_RELEASES"] = s.write("releases.json", releaseList([]string{"1.0.0"}))
	}
	return s.run(setupGolemDir, setupGolemSh, "install")
}

func TestSetupGolemInstallFromArtifact(t *testing.T) {
	run := runSetupGolemInstall(t, sourceArtifact)
	requireSuccess(t, run)
	if !strings.HasSuffix(strings.TrimSpace(run.path), "/artifact") {
		t.Errorf("GITHUB_PATH = %q, want the artifact directory", run.path)
	}
	if !strings.Contains(run.env, "GOLEM_BOOTSTRAP=/") || !strings.Contains(run.env, "/artifact/gol") {
		t.Errorf("GITHUB_ENV = %q, want GOLEM_BOOTSTRAP at the artifact's gol", run.env)
	}
	for _, want := range []string{"golem-version=" + fakeGolVersion, "golem-path=/"} {
		if !strings.Contains(run.output, want) {
			t.Errorf("GITHUB_OUTPUT lacks %q:\n%s", want, run.output)
		}
	}
	info, err := os.Stat(strings.TrimPrefix(strings.TrimSpace(run.env), "GOLEM_BOOTSTRAP="))
	if err != nil || info.Mode()&0o111 == 0 {
		t.Errorf("the designated gol is not executable: %v", err)
	}
}

func TestSetupGolemInstallFailures(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{name: "unknown source", env: map[string]string{"SOURCE": "cache"}, want: "Unknown source"},
		{name: "artifact dir unset", env: map[string]string{"SOURCE": sourceArtifact}, want: "ARTIFACT_DIR"},
		{name: "artifact without gol", env: map[string]string{"SOURCE": sourceArtifact, "ARTIFACT_DIR": "/nonexistent"}, want: "holds no 'gol'"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newActionSandbox(t)
			for k, v := range tc.env {
				s.env[k] = v
			}
			requireFailure(t, s.run(setupGolemDir, setupGolemSh, "install"), tc.want)
		})
	}
	t.Run("no command", func(t *testing.T) {
		requireFailure(t, newActionSandbox(t).run(setupGolemDir, setupGolemSh), "usage")
	})
}

func TestSetupGolemInstallFromRelease(t *testing.T) {
	// The draft and the flagged prerelease have plain X.Y.Z tags, so only
	// their flags can keep them out.
	releases := releaseList(
		[]string{"1.2.0", "1.10.0", "1.9.9", "2.0.0", "1.11.0-rc.1", "v1.12.0", "plugins/semver/1.0.0"},
		`{"tag_name":"1.20.0","draft":true,"prerelease":false}`,
		`{"tag_name":"1.30.0","draft":false,"prerelease":true}`,
	)
	cases := []struct {
		name    string
		version string
		want    string // the tag downloaded
		listed  bool   // whether releases were listed
	}{
		{name: "major line picks the numeric maximum", version: "1-latest", want: "1.10.0", listed: true},
		{name: "minor line", version: "1.9-latest", want: "1.9.9", listed: true},
		{name: "leading v and whitespace", version: " v2-latest ", want: "2.0.0", listed: true},
		{name: "exact", version: "v1.4.0", want: "1.4.0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newActionSandbox(t)
			s.env["SOURCE"] = sourceRelease
			s.env["VERSION"] = tc.version
			s.env["GOLEM_REPO"] = "example/golem"
			s.env["INSTALL_DIR"] = filepath.Join(s.dir, "install")
			s.env["FAKE_GH_RELEASES"] = s.write("releases.json", releases)
			run := s.run(setupGolemDir, setupGolemSh, "install")
			requireSuccess(t, run)
			if want := "gh release download " + tc.want + " --repo example/golem --pattern gol"; !strings.Contains(run.log, want) {
				t.Errorf("want %q in the calls:\n%s", want, run.log)
			}
			// --paginate: the highest matching release may not be on the first page.
			if got := strings.Contains(run.log, "gh api --paginate "); got != tc.listed {
				t.Errorf("listed all releases = %t, want %t:\n%s", got, tc.listed, run.log)
			}
			if !strings.Contains(run.env, "GOLEM_BOOTSTRAP="+filepath.Join(s.dir, "install", "gol")) {
				t.Errorf("GITHUB_ENV = %q, want the downloaded gol designated", run.env)
			}
		})
	}
}

func TestSetupGolemInstallFromReleaseFailures(t *testing.T) {
	cases := []struct {
		name    string
		version string
		env     map[string]string
		want    string
	}{
		{name: "no matching line", version: "3-latest", want: "No stable golem release"},
		{name: "partial version", version: "1.2", want: "Invalid golem version"},
		{name: "wildcard", version: "1.x", want: "Invalid golem version"},
		{name: "empty", version: "", want: "Invalid golem version"},
		{name: "release without gol", version: "1.0.0", env: map[string]string{"FAKE_GH_NO_ASSET": "1"}, want: "has no 'gol' asset"},
		{name: "releases cannot be listed", version: "1-latest", env: map[string]string{"FAKE_GH_API_FAIL": "1"},
			want: "Could not list the releases of example/golem; " + tokenHint},
		{name: "release cannot be downloaded", version: "1.0.0", env: map[string]string{"FAKE_GH_DOWNLOAD_FAIL": "1"},
			want: "Could not download 'gol' from release 1.0.0 of example/golem; check that the release has that asset and " + tokenHint},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newActionSandbox(t)
			s.env["SOURCE"] = sourceRelease
			s.env["VERSION"] = tc.version
			s.env["GOLEM_REPO"] = "example/golem"
			s.env["INSTALL_DIR"] = filepath.Join(s.dir, "install")
			s.env["FAKE_GH_RELEASES"] = s.write("releases.json", releaseList([]string{"1.0.0", "2.0.0"}))
			for k, v := range tc.env {
				s.env[k] = v
			}
			requireFailure(t, s.run(setupGolemDir, setupGolemSh, "install"), tc.want)
		})
	}
	t.Run("a newline in the version cannot start a command", func(t *testing.T) {
		s := newActionSandbox(t)
		s.env["SOURCE"] = sourceRelease
		s.env["VERSION"] = "1.x\n::warning::injected"
		s.env["GOLEM_REPO"] = "example/golem"
		s.env["INSTALL_DIR"] = filepath.Join(s.dir, "install")
		run := s.run(setupGolemDir, setupGolemSh, "install")
		requireFailure(t, run, "Invalid golem version")
		requireNoInjectedCommand(t, run.out, "::warning::injected")
	})
}

func TestSetupGolemReleaseUsesGolAlreadyOnPath(t *testing.T) {
	s := newActionSandbox(t)
	s.golOnPath()
	s.env["SOURCE"] = sourceRelease
	s.env["VERSION"] = "9-latest\n::warning::injected"
	s.env["FAKE_GOL_NO_VERSION"] = "1"
	run := s.run(setupGolemDir, setupGolemSh, "install")
	requireSuccess(t, run)
	requireNoInjectedCommand(t, run.out, "::warning::injected")
	if strings.Contains(run.log, "gh ") {
		t.Errorf("a gol already on PATH must be used as-is, but gh was called:\n%s", run.log)
	}
	if !strings.Contains(run.env, "GOLEM_BOOTSTRAP="+filepath.Join(s.bin, "gol")) {
		t.Errorf("GITHUB_ENV = %q, want the gol on PATH designated", run.env)
	}
	if !strings.Contains(run.out, "did not report a version") || !strings.Contains(run.output, "golem-version=\n") {
		t.Errorf("a gol without `version --json` must warn and output an empty version:\n%s\n%s", run.out, run.output)
	}
}

func TestSetupGolemPlugins(t *testing.T) {
	cases := []struct {
		name      string
		plugins   string
		toolchain string
		aqua      bool
		want      []string // gol calls, in order
		fail      string
	}{
		{name: "default plugin", plugins: "semver", toolchain: "none", want: []string{"gol plugin install semver"}},
		{name: "toolchain defaults to none", plugins: "semver", want: []string{"gol plugin install semver"}},
		{name: "no plugins", plugins: "", toolchain: "none"},
		{name: "tools toolchain", plugins: "semver", toolchain: "tools", aqua: true,
			want: []string{"gol plugin install semver", "gol plugin install tools", "gol tools install --yes"}},
		{name: "tools listed once", plugins: " tools\n semver ", toolchain: "tools", aqua: true,
			want: []string{"gol plugin install tools", "gol plugin install semver", "gol tools install --yes"}},
		{name: "tools without aqua", plugins: "", toolchain: "tools", fail: "needs aqua"},
		{name: "unknown toolchain", plugins: "", toolchain: "all", fail: "Unknown toolchain"},
		{name: "path-like plugin name", plugins: "../evil", toolchain: "none", fail: "Invalid plugin name"},
		{name: "glob is not expanded", plugins: "*", toolchain: "none", fail: "Invalid plugin name '*'"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newActionSandbox(t)
			s.golOnPath()
			if tc.aqua {
				s.aquaOnPath()
			}
			s.env["PLUGINS"] = tc.plugins
			if tc.toolchain != "" {
				s.env["TOOLCHAIN"] = tc.toolchain
			}
			run := s.run(setupGolemDir, setupGolemSh, "plugins")
			if tc.fail != "" {
				requireFailure(t, run, tc.fail)
				return
			}
			requireSuccess(t, run)
			got := strings.Split(strings.TrimSpace(run.log), "\n")
			if len(tc.want) == 0 {
				got = nil
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Errorf("gol calls = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestSetupGolemExportsAquaConfig: aqua reads its global config and policy only
// from the environment, so without these exports a later step finds the
// installed tools' shims but cannot run them.
func TestSetupGolemExportsAquaConfig(t *testing.T) {
	const home = "/home/runner"
	defaultConfig := home + "/.config/aquaproj-aqua/"
	cases := []struct {
		name      string
		toolchain string
		env       map[string]string
		wantEnv   []string
		wantPath  string
	}{
		{name: "no toolchain", toolchain: "none"},
		{name: "defaults", toolchain: "tools",
			wantEnv:  []string{"AQUA_GLOBAL_CONFIG=" + defaultConfig + "aqua.yaml", "AQUA_POLICY_CONFIG=" + defaultConfig + "aqua-policy.yaml"},
			wantPath: home + "/.local/share/aquaproj-aqua/bin"},
		{name: "XDG and root dirs", toolchain: "tools",
			env:      map[string]string{"XDG_CONFIG_HOME": "/cfg", "AQUA_ROOT_DIR": "/aqua"},
			wantEnv:  []string{"AQUA_GLOBAL_CONFIG=/cfg/aquaproj-aqua/aqua.yaml", "AQUA_POLICY_CONFIG=/cfg/aquaproj-aqua/aqua-policy.yaml"},
			wantPath: "/aqua/bin"},
		{name: "caller's config list", toolchain: "tools",
			env:      map[string]string{"AQUA_GLOBAL_CONFIG": ":/mine/aqua.yaml:/other/aqua.yaml"},
			wantEnv:  []string{"AQUA_POLICY_CONFIG=/mine/aqua-policy.yaml"},
			wantPath: home + "/.local/share/aquaproj-aqua/bin"},
		{name: "caller's config and policy", toolchain: "tools",
			env:      map[string]string{"AQUA_GLOBAL_CONFIG": "/mine/aqua.yaml", "AQUA_POLICY_CONFIG": "/mine/p.yaml"},
			wantPath: home + "/.local/share/aquaproj-aqua/bin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newActionSandbox(t)
			s.golOnPath()
			s.aquaOnPath()
			for _, name := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "AQUA_ROOT_DIR", "AQUA_GLOBAL_CONFIG", "AQUA_POLICY_CONFIG"} {
				s.env[name] = ""
			}
			s.env["HOME"] = home
			s.env["TOOLCHAIN"] = tc.toolchain
			maps.Copy(s.env, tc.env)
			run := s.run(setupGolemDir, setupGolemSh, "plugins")
			requireSuccess(t, run)
			if got := strings.Fields(run.env); !slices.Equal(got, tc.wantEnv) {
				t.Errorf("GITHUB_ENV = %q, want %q", got, tc.wantEnv)
			}
			if got := strings.TrimSpace(run.path); got != tc.wantPath {
				t.Errorf("GITHUB_PATH = %q, want %q", got, tc.wantPath)
			}
		})
	}
}

// TestSetupGolemAquaPinMatchesTheManifest keeps the aqua version the action
// installs equal to the toolchain manifest's pin; the action runs in callers'
// repositories, where the manifest is not present to read.
func TestSetupGolemAquaPinMatchesTheManifest(t *testing.T) {
	root := repoRootForGuards(t)
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(toolchainAquaVersionRelPath)))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimSpace(string(raw))
	found := 0
	for _, s := range readCompositeAction(t, setupGolemDir).Runs.Steps {
		if !strings.HasPrefix(s.Uses, "aquaproj/aqua-installer@") {
			continue
		}
		found++
		if got := s.With["aqua_version"]; got != want {
			t.Errorf("setup-golem installs aqua %q, the manifest pins %q", got, want)
		}
	}
	if found != 1 {
		t.Fatalf("setup-golem has %d aqua-installer steps, want 1", found)
	}
}

// compositeAction is the subset of an action.yml the guards read.
type compositeAction struct {
	Inputs map[string]any `yaml:"inputs"`
	Runs   struct {
		Steps []jobStep `yaml:"steps"`
	} `yaml:"runs"`
}

// readCompositeAction decodes .github/actions/<name>/action.yml.
func readCompositeAction(t *testing.T, name string) compositeAction {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRootForGuards(t), ".github", "actions", name, "action.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var action compositeAction
	if err := yaml.Unmarshal(raw, &action); err != nil {
		t.Fatalf("parsing action %s: %v", name, err)
	}
	return action
}
