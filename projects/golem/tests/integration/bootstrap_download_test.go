//go:build integration && linux

package integration

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// These tests run the bootstrap task's real shell, rendered from taskfile.yml,
// against stand-ins for gh, curl, git, mise and go on a PATH that holds nothing
// else from the network. Nothing reaches GitHub, and HOME is a temp directory.

const (
	bootstrapTestVersion = "1.10.2" // the latest release
	bootstrapTestRepo    = "duplicateguid/golem"
	releasedGolOutput    = "released-gol"
	sourceGolOutput      = "source-gol"
)

// bootstrapFakes are the stand-ins. Each appends its argv to $FAKE_LOG and
// behaves as the FAKE_* variables select.
var bootstrapFakes = map[string]string{
	"gh": `#!/bin/sh
echo "gh $*" >> "$FAKE_LOG"
case "$1" in
auth) [ "$*" = "auth status --hostname github.com" ] || { echo "unexpected: gh $*" >&2; exit 96; }
  [ "$FAKE_GH_AUTH" = 1 ] && exit 0; echo "You are not logged into any GitHub hosts." >&2; exit 1 ;;
api) [ "$*" = "api repos/` + bootstrapTestRepo + `/releases/latest --jq .tag_name" ] || { echo "unexpected: gh $*" >&2; exit 96; }
  echo "hint: on stderr" >&2
  [ -z "$FAKE_LOOKUP" ] && { echo "${FAKE_TAG:-` + bootstrapTestVersion + `}"; exit 0; }
  echo '{"message":"failed"}'; echo "gh: $FAKE_LOOKUP" >&2; exit 1 ;;
release)
  out=""; prev=""
  for a in "$@"; do [ "$prev" = "--output" ] && out="$a"; prev="$a"; done
  case "$FAKE_GH_DOWNLOAD" in
  ok) if [ -n "$FAKE_RELEASED_FILE" ]; then cat "$FAKE_RELEASED_FILE" > "$out"; exit 0; fi
    printf '#!/bin/sh\necho ` + releasedGolOutput + `\n' > "$out"; exit 0 ;;
  *) echo "$FAKE_GH_DOWNLOAD" >&2; exit 1 ;;
  esac ;;
esac
exit 97
`,
	"curl": `#!/bin/sh
echo "curl $*" >> "$FAKE_LOG"
out=""; prev=""
for a in "$@"; do [ "$prev" = "-o" ] && out="$a"; prev="$a"; done
case "$*" in *%{url_effective}*)
  case "$FAKE_LOOKUP" in
  "") printf '200 https://github.com/` + bootstrapTestRepo + `/releases/tag/%s' "${FAKE_TAG:-` + bootstrapTestVersion + `}" ;;
  none) printf '200 https://github.com/` + bootstrapTestRepo + `/releases' ;;
  offline) printf '000 x'; echo "curl: (6) Could not resolve host" >&2; exit 6 ;;
  *) printf '%s x' "$FAKE_LOOKUP" ;;
  esac; exit 0 ;;
esac
if [ "$FAKE_CURL" = 200 ]; then printf '#!/bin/sh\necho ` + releasedGolOutput + `\n' > "$out"; exit 0; fi
echo "curl: (22) The requested URL returned error: $FAKE_CURL" >&2; exit 22
`,
	"git": `#!/bin/sh
echo "git $*" >> "$FAKE_LOG"
exit 0
`,
	"mise": `#!/bin/sh
echo "mise $*" >> "$FAKE_LOG"
while [ "$1" != "--" ]; do shift; done
shift
exec "$@"
`,
	"go": `#!/bin/sh
echo "go $*" >> "$FAKE_LOG"
out=""; prev=""
for a in "$@"; do [ "$prev" = "-o" ] && out="$a"; prev="$a"; done
printf '#!/bin/sh\necho ` + sourceGolOutput + `\n' > "$out"
`,
}

// bootstrapSystemTools are the real commands the task needs besides the fakes.
var bootstrapSystemTools = []string{"sh", "bash", "mkdir", "dirname", "mktemp", "rm", "awk", "chmod", "mv", "cat"}

// bootstrapScript renders the bootstrap task's command with dest as the
// install path, the way go-task would.
func bootstrapScript(t *testing.T, dest string) string {
	t.Helper()
	entry, ok := loadRootTaskfile(t).Tasks["bootstrap"]
	if !ok || len(entry.Cmds) != 1 {
		t.Fatal("the bootstrap task must have exactly one command")
	}
	var cmd struct {
		Cmd string `yaml:"cmd"`
	}
	if err := entry.Cmds[0].Decode(&cmd); err != nil || cmd.Cmd == "" {
		t.Fatalf("cannot read the bootstrap command: %v", err)
	}
	script := strings.NewReplacer(
		"{{.GOLEM_BOOTSTRAP}}", dest,
		"{{.BOOTSTRAP_REPO}}", bootstrapTestRepo,
		"{{.CLI_BINARY_NAME}}", "gol",
		"{{.PROJECT_DIR}}", "projects/golem",
		"{{.GIT_COMMIT}}", "abc1234",
		"{{.BUILD_DATE}}", "2026-01-01",
	).Replace(cmd.Cmd)
	if strings.Contains(script, "{{") {
		t.Fatalf("the bootstrap command uses a template variable this test does not render:\n%s", script)
	}
	return script
}

type bootstrapRun struct {
	out, log string
	err      error
	dest     string
}

// runBootstrap runs the rendered task in a sandboxed checkout. withGh decides
// whether gh is on PATH at all, and installed is the script of the bootstrap
// that is there already, if any.
func runBootstrap(t *testing.T, withGh bool, installed string, env map[string]string) bootstrapRun {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	work := filepath.Join(root, "work")
	for _, d := range []string{bin, filepath.Join(work, "projects", "golem"), filepath.Join(root, "home")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range bootstrapFakes {
		if name == "gh" && !withGh {
			continue
		}
		writeExecutable(t, filepath.Join(bin, name), body)
	}
	for _, tool := range bootstrapSystemTools {
		real, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s not available: %v", tool, err)
		}
		if err := os.Symlink(real, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		"mise.toml":             "[tools]\ngo = \"1.27.4\"\n",
		"version.yaml":          "major: 1\nminor: 0\npatch: 0\n",
		"projects/golem/go.mod": "module example.com/golem\n",
	} {
		if err := os.WriteFile(filepath.Join(work, path), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	dest := filepath.Join(root, "home", "bootstrap", "gol")
	if installed != "" {
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		writeExecutable(t, dest, installed)
	}
	logFile := filepath.Join(root, "fake.log")
	cmd := exec.Command(filepath.Join(bin, "bash"), "-c", bootstrapScript(t, dest))
	cmd.Dir = work
	cmd.Env = []string{"PATH=" + bin, "HOME=" + filepath.Join(root, "home"), "FAKE_LOG=" + logFile}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	log, _ := os.ReadFile(logFile)
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(dest), "golem.*"))
	if len(leftovers) != 0 {
		t.Errorf("staging files left behind: %v", leftovers)
	}
	return bootstrapRun{out: string(out), log: string(log), err: err, dest: dest}
}

// installedOutput runs the installed bootstrap and returns what it prints, or
// "" when nothing was installed.
func installedOutput(t *testing.T, dest string) string {
	t.Helper()
	if _, err := os.Stat(dest); err != nil {
		return ""
	}
	out, err := exec.Command(dest).Output()
	if err != nil {
		t.Fatalf("installed bootstrap does not run: %v", err)
	}
	return strings.TrimSpace(string(out))
}

func TestBootstrapDownload(t *testing.T) {
	tests := []struct {
		name   string
		withGh bool
		env    map[string]string
		// wantInstalled is what the installed binary prints; "" means the
		// task must fail and install nothing.
		wantInstalled string
		wantOut       []string
		wantLog       []string
		notInLog      []string
	}{
		{
			name: "authenticated gh downloads the release", withGh: true,
			env:           map[string]string{"FAKE_GH_AUTH": "1", "FAKE_GH_DOWNLOAD": "ok"},
			wantInstalled: releasedGolOutput,
			wantLog:       []string{"gh release download " + bootstrapTestVersion + " --repo " + bootstrapTestRepo + " --pattern gol --output "},
			notInLog:      []string{"curl", "go build"},
		},
		{
			name: "authenticated gh with no release builds from source", withGh: true,
			env:           map[string]string{"FAKE_GH_AUTH": "1", "FAKE_LOOKUP": "Not Found (HTTP 404)"},
			wantInstalled: sourceGolOutput,
			wantOut:       []string{bootstrapTestRepo + " has no release; building golem 1.0.0 from source"},
			wantLog:       []string{"go build"},
			notInLog:      []string{"curl", "gh release"},
		},
		{
			name: "authenticated gh with an auth error stops", withGh: true,
			env:      map[string]string{"FAKE_GH_AUTH": "1", "FAKE_LOOKUP": "Bad credentials (HTTP 401)"},
			wantOut:  []string{"could not look up the latest release", "Bad credentials"},
			notInLog: []string{"go build", "curl", "gh release"},
		},
		{
			name: "a tag that is not a release version stops", withGh: true,
			env:      map[string]string{"FAKE_GH_AUTH": "1", "FAKE_TAG": "1.2.3-rc.1"},
			wantOut:  []string{"unexpected tag '1.2.3-rc.1'"},
			notInLog: []string{"go build", "gh release"},
		},
		{
			name: "authenticated gh with a missing asset stops", withGh: true,
			env:      map[string]string{"FAKE_GH_AUTH": "1", "FAKE_GH_DOWNLOAD": "no assets match the file pattern"},
			wantOut:  []string{"no assets match the file pattern"},
			notInLog: []string{"go build"},
		},
		{
			name:          "without gh the release downloads anonymously",
			env:           map[string]string{"FAKE_CURL": "200"},
			wantInstalled: releasedGolOutput,
			wantLog:       []string{"curl -fsSL --retry 2 -o ", "/releases/download/" + bootstrapTestVersion + "/gol"},
		},
		{
			name: "gh not logged in and anonymous 404 explains the private repository, then builds from source", withGh: true,
			env:           map[string]string{"FAKE_GH_AUTH": "0", "FAKE_LOOKUP": "404"},
			wantInstalled: sourceGolOutput,
			wantOut:       []string{"GitHub answered 404", "is private", "gh auth login", "building golem 1.0.0 from source"},
			wantLog:       []string{"gh auth status", "curl", "go build"},
			notInLog:      []string{"gh release", "gh api"},
		},
		{
			name:          "anonymous lookup without a release builds from source",
			env:           map[string]string{"FAKE_LOOKUP": "none"},
			wantInstalled: sourceGolOutput,
			wantOut:       []string{bootstrapTestRepo + " has no release; building"},
		},
		{
			name:     "anonymous lookup without a network stops",
			env:      map[string]string{"FAKE_LOOKUP": "offline"},
			wantOut:  []string{"could not look up the latest release", "Could not resolve host"},
			notInLog: []string{"go build", "/releases/download/"},
		},
		{
			name:     "anonymous download failing otherwise stops",
			env:      map[string]string{"FAKE_CURL": "500"},
			wantOut:  []string{"returned error: 500", "download failed: https://github.com/"},
			notInLog: []string{"go build"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := runBootstrap(t, tt.withGh, "", tt.env)
			if tt.wantInstalled == "" {
				if run.err == nil {
					t.Errorf("bootstrap succeeded, want a failure:\n%s", run.out)
				}
			} else if run.err != nil {
				t.Fatalf("bootstrap failed: %v\n%s\nlog:\n%s", run.err, run.out, run.log)
			}
			if got := installedOutput(t, run.dest); got != tt.wantInstalled {
				t.Errorf("installed bootstrap prints %q, want %q\n%s", got, tt.wantInstalled, run.out)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(run.out, want) {
					t.Errorf("output lacks %q:\n%s", want, run.out)
				}
			}
			for _, want := range tt.wantLog {
				if !strings.Contains(run.log, want) {
					t.Errorf("no call containing %q:\n%s", want, run.log)
				}
			}
			for _, unwanted := range tt.notInLog {
				if strings.Contains(run.log, unwanted) {
					t.Errorf("unexpected call containing %q:\n%s", unwanted, run.log)
				}
			}
			if strings.Contains(run.log, "--output "+run.dest+" ") {
				t.Errorf("gh downloaded straight to the live path:\n%s", run.log)
			}
		})
	}
}

// installedGolFake is an installed bootstrap. It logs its argv, reports
// $FAKE_INSTALLED or else the latest release as its version, and its
// repo-version works when $FAKE_SEMVER is "installed", or is "missing" and a
// plugin install has run. An install fails when $FAKE_SEMVER is "unavailable",
// and succeeds without giving a working plugin when it is "broken".
const installedGolFake = `#!/bin/sh
echo "gol $*" >> "$FAKE_LOG"
case "$1 $2" in
"version ") echo "${FAKE_INSTALLED:-` + bootstrapTestVersion + `}" ;;
"repo-version --json")
  [ "$FAKE_SEMVER" = installed ] && exit 0
  [ "$FAKE_SEMVER" = missing ] && [ -f "$FAKE_LOG.installed" ] && exit 0
  echo "` + probeError + `" >&2; exit 1 ;;
"plugin install") [ "$FAKE_SEMVER" = unavailable ] && exit 1; : > "$FAKE_LOG.installed" ;;
esac
`

// probeError is what installedGolFake's failing repo-version reports.
const probeError = "semver plugin probe failed"

// TestBootstrapFreshInstallInstallsTheSemverPlugin covers a machine with no
// bootstrap yet: the one just downloaded installs the plugin and probes it.
func TestBootstrapFreshInstallInstallsTheSemverPlugin(t *testing.T) {
	released := filepath.Join(t.TempDir(), "released")
	writeExecutable(t, released, installedGolFake)

	run := runBootstrap(t, true, "", map[string]string{
		"FAKE_GH_AUTH": "1", "FAKE_GH_DOWNLOAD": "ok",
		"FAKE_RELEASED_FILE": released, "FAKE_SEMVER": "missing",
	})

	if run.err != nil {
		t.Fatalf("bootstrap failed: %v\n%s", run.err, run.out)
	}
	installed := strings.Index(run.log, "gol plugin install semver")
	if installed < 0 || !strings.Contains(run.log[installed:], "gol repo-version --json") {
		t.Errorf("want an install followed by a probe:\n%s", run.log)
	}
	if strings.Contains(run.out, "warning") {
		t.Errorf("unexpected warning:\n%s", run.out)
	}
}

func TestBootstrapInstallsTheSemverPlugin(t *testing.T) {
	const (
		install = "gol plugin install "
		local   = "/checkouts/golem-plugins/projects/golem-semver"
	)
	tests := []struct {
		name, state, source string
		wantInstall         string
		wantOut             string
	}{
		{name: "missing is installed by name", state: "missing", wantInstall: install + "semver"},
		{name: "missing is installed from the named source", state: "missing", source: local, wantInstall: install + local},
		{name: "installed is left alone", state: "installed"},
		{
			name: "a failed install only warns", state: "unavailable",
			wantInstall: install + "semver", wantOut: "`task build-cli` will fail: " + probeError,
		},
		{
			name: "an install that leaves no working plugin warns", state: "broken",
			wantInstall: install + "semver", wantOut: "set GOLEM_SEMVER_SOURCE",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := runBootstrap(t, true, installedGolFake, map[string]string{
				"FAKE_GH_AUTH": "1", "FAKE_SEMVER": tt.state, "GOLEM_SEMVER_SOURCE": tt.source,
			})
			if run.err != nil {
				t.Fatalf("bootstrap failed: %v\n%s", run.err, run.out)
			}
			if tt.wantInstall == "" && strings.Contains(run.log, install) {
				t.Errorf("unexpected install:\n%s", run.log)
			}
			if !strings.Contains(run.log, tt.wantInstall) {
				t.Errorf("no call containing %q:\n%s", tt.wantInstall, run.log)
			}
			if !strings.Contains(run.out, tt.wantOut) {
				t.Errorf("output lacks %q:\n%s", tt.wantOut, run.out)
			}
		})
	}
}

// TestBootstrapUpdatesAnInstalledCompiler covers a machine that has a bootstrap.
func TestBootstrapUpdatesAnInstalledCompiler(t *testing.T) {
	tests := []struct {
		name         string
		withGh       bool
		env          map[string]string
		wantReplaced bool
		wantErr      bool
		wantOut      string
	}{
		{name: "older, with gh", withGh: true, env: map[string]string{"FAKE_INSTALLED": "1.9.9", "FAKE_GH_DOWNLOAD": "ok"},
			wantReplaced: true, wantOut: "Replacing the bootstrap 1.9.9 with the latest release, " + bootstrapTestVersion},
		{name: "older, without gh", env: map[string]string{"FAKE_INSTALLED": "1.9.9", "FAKE_CURL": "200"},
			wantReplaced: true, wantOut: "Replacing the bootstrap 1.9.9"},
		{name: "the latest already", withGh: true, wantOut: "(" + bootstrapTestVersion + "): the latest release"},
		{name: "lookup fails", withGh: true, env: map[string]string{"FAKE_INSTALLED": "1.9.9", "FAKE_LOOKUP": "connection refused"},
			wantOut: "warning: could not look up the latest release"},
		{name: "offline without gh", env: map[string]string{"FAKE_INSTALLED": "1.9.9", "FAKE_LOOKUP": "offline"},
			wantOut: "(1.9.9): it may not be the latest release"},
		{name: "no release", withGh: true, env: map[string]string{"FAKE_LOOKUP": "Not Found (HTTP 404)"}, wantOut: "has no release"},
		{name: "download fails", withGh: true, env: map[string]string{"FAKE_INSTALLED": "1.9.9", "FAKE_GH_DOWNLOAD": "no assets"},
			wantErr: true, wantOut: "could not download golem " + bootstrapTestVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"FAKE_GH_AUTH": "1", "FAKE_SEMVER": "installed"}
			maps.Copy(env, tt.env)
			run := runBootstrap(t, tt.withGh, installedGolFake, env)
			if (run.err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error %t\n%s", run.err, tt.wantErr, run.out)
			}
			replaced := readFile(t, run.dest) != installedGolFake
			if replaced != tt.wantReplaced {
				t.Errorf("replaced = %t, want %t\n%s", replaced, tt.wantReplaced, run.out)
			}
			if !tt.wantReplaced && !tt.wantErr && strings.Contains(run.log, "release download") {
				t.Errorf("downloaded a release it did not install:\n%s", run.log)
			}
			if strings.Contains(run.log, "go build") {
				t.Errorf("replaced an installed compiler with a source build:\n%s", run.log)
			}
			if !strings.Contains(run.out, tt.wantOut) {
				t.Errorf("output lacks %q:\n%s", tt.wantOut, run.out)
			}
		})
	}
}
