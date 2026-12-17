//go:build integration && linux

package integration

import (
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
	bootstrapTestVersion = "1.0.0"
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
release)
  out=""; prev=""
  for a in "$@"; do [ "$prev" = "--output" ] && out="$a"; prev="$a"; done
  case "$FAKE_GH_DOWNLOAD" in
  ok) if [ -n "$FAKE_RELEASED_FILE" ]; then cat "$FAKE_RELEASED_FILE" > "$out"; exit 0; fi
    printf '#!/bin/sh\necho ` + releasedGolOutput + `\n' > "$out"; exit 0 ;;
  notfound) echo "release not found" >&2; exit 1 ;;
  *) echo "$FAKE_GH_DOWNLOAD" >&2; exit 1 ;;
  esac ;;
esac
exit 97
`,
	"curl": `#!/bin/sh
echo "curl $*" >> "$FAKE_LOG"
out=""; prev=""
for a in "$@"; do [ "$prev" = "-o" ] && out="$a"; prev="$a"; done
if [ "$FAKE_CURL" = 200 ]; then printf '#!/bin/sh\necho ` + releasedGolOutput + `\n' > "$out"; printf 200; exit 0; fi
printf '%s' "$FAKE_CURL"; exit 22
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
		"{{.BOOTSTRAP_VERSION}}", bootstrapTestVersion,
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
// whether gh is on PATH at all.
func runBootstrap(t *testing.T, withGh bool, env map[string]string) bootstrapRun {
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
			name: "authenticated gh with no such release builds from source", withGh: true,
			env:           map[string]string{"FAKE_GH_AUTH": "1", "FAKE_GH_DOWNLOAD": "notfound"},
			wantInstalled: sourceGolOutput,
			wantOut:       []string{"No release " + bootstrapTestVersion + " in " + bootstrapTestRepo + "; building golem 1.0.0 from source"},
			wantLog:       []string{"go build"},
			notInLog:      []string{"curl"},
		},
		{
			name: "authenticated gh with an auth error stops", withGh: true,
			env:      map[string]string{"FAKE_GH_AUTH": "1", "FAKE_GH_DOWNLOAD": "HTTP 401: Bad credentials"},
			wantOut:  []string{"gh release download " + bootstrapTestVersion + " --repo " + bootstrapTestRepo + " failed", "Bad credentials"},
			notInLog: []string{"go build", "curl"},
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
			wantLog:       []string{"curl -fsSL --retry 2 -o "},
		},
		{
			name: "gh not logged in and anonymous 404 explains the private repository, then builds from source", withGh: true,
			env:           map[string]string{"FAKE_GH_AUTH": "0", "FAKE_CURL": "404"},
			wantInstalled: sourceGolOutput,
			wantOut:       []string{"GitHub answered 404", "is private", "gh auth login", "building golem 1.0.0 from source"},
			wantLog:       []string{"gh auth status", "curl", "go build"},
			notInLog:      []string{"gh release"},
		},
		{
			name:     "anonymous download failing otherwise stops",
			env:      map[string]string{"FAKE_CURL": "500"},
			wantOut:  []string{"download failed (curl exit 22, HTTP 500)"},
			notInLog: []string{"go build"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := runBootstrap(t, tt.withGh, tt.env)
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

// pinnedGolFake is an already pinned bootstrap. It logs its argv, and its
// repo-version works when $FAKE_SEMVER is "installed", or is "missing" and a
// plugin install has run. An install fails when $FAKE_SEMVER is "unavailable",
// and succeeds without giving a working plugin when it is "broken".
const pinnedGolFake = `#!/bin/sh
echo "gol $*" >> "$FAKE_LOG"
case "$1 $2" in
"repo-version --json")
  [ "$FAKE_SEMVER" = installed ] && exit 0
  [ "$FAKE_SEMVER" = missing ] && [ -f "$FAKE_LOG.installed" ] && exit 0
  echo "` + probeError + `" >&2; exit 1 ;;
"plugin install") [ "$FAKE_SEMVER" = unavailable ] && exit 1; : > "$FAKE_LOG.installed" ;;
esac
`

// probeError is what pinnedGolFake's failing repo-version reports.
const probeError = "semver plugin probe failed"

// TestBootstrapFreshInstallInstallsTheSemverPlugin covers a machine with no
// bootstrap yet: the one just downloaded installs the plugin and probes it.
func TestBootstrapFreshInstallInstallsTheSemverPlugin(t *testing.T) {
	released := filepath.Join(t.TempDir(), "released")
	writeExecutable(t, released, pinnedGolFake)

	run := runBootstrap(t, true, map[string]string{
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
			root := t.TempDir()
			dest := filepath.Join(root, "gol")
			writeExecutable(t, dest, pinnedGolFake)
			logFile := filepath.Join(root, "fake.log")
			cmd := exec.Command("bash", "-c", bootstrapScript(t, dest))
			cmd.Dir = root
			cmd.Env = []string{
				"PATH=" + os.Getenv("PATH"), "HOME=" + root, "FAKE_LOG=" + logFile,
				"FAKE_SEMVER=" + tt.state, "GOLEM_SEMVER_SOURCE=" + tt.source,
			}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("bootstrap failed: %v\n%s", err, out)
			}
			log, err := os.ReadFile(logFile)
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantInstall == "" && strings.Contains(string(log), install) {
				t.Errorf("unexpected install:\n%s", log)
			}
			if !strings.Contains(string(log), tt.wantInstall) {
				t.Errorf("no call containing %q:\n%s", tt.wantInstall, log)
			}
			if !strings.Contains(string(out), tt.wantOut) {
				t.Errorf("output lacks %q:\n%s", tt.wantOut, out)
			}
		})
	}
}
