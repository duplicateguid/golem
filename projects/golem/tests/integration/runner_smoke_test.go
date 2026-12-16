//go:build integration && linux

package integration

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

// smoke.sh used to print "mintaka runs offline (payload baked, no runtime
// install)" whenever mintaka ran, including on hosts where the offline sandbox
// was unavailable and the command had therefore run WITH network. A
// shim that installs itself over the network satisfied the assertion and was
// reported as the opposite of what happened.
//
// These cases source the script, stub the sandbox and the tools, and assert
// that each check's reported claim matches the mode that actually ran, and that
// --require-offline turns the weaker fallback into a failure.
//
// Verified against MUTANT-FIXED-MESSAGE: reporting "mintaka runs offline"
// regardless of OFFLINE_MODE fails both mintaka fallback cases.
func TestRunnerSmokeReportsTheModeThatRan(t *testing.T) {
	const (
		bakedClaim   = "mintaka runs offline (payload baked, no runtime install)"
		weakerClaim  = "offline sandbox unavailable — not proof of a baked payload"
		notChecked   = "offline resolution NOT checked"
		mintakaCheck = "check_mintaka"
		offlineCheck = "check_offline_and_golem"

		sandbox  = "sandbox"
		isolated = "isolated"
		fallback = "fallback"
	)

	cases := []struct {
		name            string
		check           string
		mode            string
		mintakaRuns     bool
		requireOffline  bool
		wantFailures    string
		wantContains    string
		wantNotContains string
	}{
		{name: "sandbox, mintaka runs", check: mintakaCheck, mode: sandbox, mintakaRuns: true,
			wantFailures: "0", wantContains: bakedClaim},
		{name: "fallback, mintaka runs", check: mintakaCheck, mode: fallback, mintakaRuns: true,
			wantFailures: "0", wantContains: weakerClaim, wantNotContains: bakedClaim},
		{name: "fallback, mintaka runs, offline required", check: mintakaCheck, mode: fallback, mintakaRuns: true, requireOffline: true,
			wantFailures: "1", wantContains: "--require-offline", wantNotContains: bakedClaim},
		{name: "sandbox, mintaka fails", check: mintakaCheck, mode: sandbox,
			wantFailures: "1", wantContains: "mintaka did not run offline", wantNotContains: bakedClaim},
		{name: "fallback, mintaka fails", check: mintakaCheck, mode: fallback,
			wantFailures: "1", wantContains: "mintaka did not run offline", wantNotContains: weakerClaim},
		{name: "no network, mintaka runs, offline required", check: mintakaCheck, mode: isolated, mintakaRuns: true, requireOffline: true,
			wantFailures: "0", wantContains: bakedClaim},
		{name: "no network, offline resolution, offline required", check: offlineCheck, mode: isolated, requireOffline: true,
			wantFailures: "0", wantContains: "task resolves with no network"},
		{name: "sandbox, offline resolution", check: offlineCheck, mode: sandbox,
			wantFailures: "0", wantContains: "task resolves with no network"},
		{name: "fallback, offline resolution", check: offlineCheck, mode: fallback,
			wantFailures: "0", wantContains: notChecked},
		{name: "fallback, offline resolution, offline required", check: offlineCheck, mode: fallback, requireOffline: true,
			wantFailures: "1", wantContains: "--require-offline was given", wantNotContains: notChecked},
	}

	script := filepath.Join(repoRootForGuards(t), "containers", "golem-runner", "tests", "smoke.sh")

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := runSmokeCheck(t, script, tc.check, tc.mode, tc.mintakaRuns, tc.requireOffline)
			if !strings.Contains(out, "failures="+tc.wantFailures+"\n") {
				t.Errorf("want failures=%s:\n%s", tc.wantFailures, out)
			}
			if !strings.Contains(out, tc.wantContains) {
				t.Errorf("output does not contain %q:\n%s", tc.wantContains, out)
			}
			if tc.wantNotContains != "" && strings.Contains(out, tc.wantNotContains) {
				t.Errorf("output claims %q, which the mode that ran does not support:\n%s", tc.wantNotContains, out)
			}
		})
	}
}

// runSmokeCheck sources smoke.sh and runs one check against stubbed tools,
// returning its combined output followed by a "failures=N" line.
func runSmokeCheck(t *testing.T, script, check, mode string, mintakaRuns, requireOffline bool) string {
	t.Helper()

	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	mintakaExit := "1"
	if mintakaRuns {
		mintakaExit = "0"
	}
	stubs := map[string]string{
		// `unshare -rn CMD...` runs CMD; the network isolation itself is not
		// what is under test, only which branch the script took.
		"unshare": "#!/bin/sh\nshift\nexec \"$@\"\n",
		"mintaka": "#!/bin/sh\nexit " + mintakaExit + "\n",
		"aqua":    "#!/bin/sh\nexit 0\n",
		"gol":     "#!/bin/sh\necho golem-stub\n",
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil { //nolint:gosec // test stub must be executable
			t.Fatal(err)
		}
	}
	marker := filepath.Join(dir, ".mintaka-baked")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// mode selects which offline mechanism is available: the unshare sandbox,
	// a process that already has no network, or neither.
	sandboxResult, isolatedResult := "1", "1"
	switch mode {
	case "sandbox":
		sandboxResult = "0"
	case "isolated":
		isolatedResult = "0"
	}
	driver := `set -euo pipefail
source "$SMOKE_SCRIPT"
MINTAKA_MARKER="$SMOKE_MARKER"
REQUIRE_MINTAKA=true
REQUIRE_OFFLINE="$SMOKE_REQUIRE_OFFLINE"
offline_available() { return "$SMOKE_SANDBOX"; }
network_absent() { return "$SMOKE_ISOLATED"; }
resolve_one() { return 0; }
"$SMOKE_CHECK" 2>&1
echo "failures=$failures"
`
	cmd := exec.Command("bash", "-c", driver)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"SMOKE_SCRIPT="+script,
		"SMOKE_MARKER="+marker,
		"SMOKE_SANDBOX="+sandboxResult,
		"SMOKE_ISOLATED="+isolatedResult,
		"SMOKE_CHECK="+check,
		"SMOKE_CONFIG_DIR="+dir,
		"SMOKE_REQUIRE_OFFLINE="+boolWord(requireOffline),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("driving %s: %v\n%s", check, err, out)
	}
	return string(out)
}

func boolWord(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// network_absent is what lets `docker run --network=none` count as offline
// even though Docker's default seccomp profile denies unshare. It must hold
// only when every interface but lo is down, and must err towards "online".
func TestRunnerSmokeNetworkAbsent(t *testing.T) {
	cases := []struct {
		name string
		// ifaces maps interface name to its operstate; "" means no operstate
		// file. nil means the directory itself does not exist.
		ifaces map[string]string
		want   bool
	}{
		{name: "loopback only", ifaces: map[string]string{"lo": "unknown"}, want: true},
		{name: "placeholder tunnels down", ifaces: map[string]string{"lo": "unknown", "tunl0": "down", "ip6tnl0": "down"}, want: true},
		{name: "ethernet up", ifaces: map[string]string{"lo": "unknown", "eth0": "up"}},
		{name: "ethernet state unknown", ifaces: map[string]string{"lo": "unknown", "eth0": "unknown"}},
		{name: "ethernet state unreadable", ifaces: map[string]string{"lo": "unknown", "eth0": ""}},
		{name: "no loopback visible", ifaces: map[string]string{"tunl0": "down"}},
		{name: "empty", ifaces: map[string]string{}},
		{name: "missing directory"},
	}

	script := filepath.Join(repoRootForGuards(t), "containers", "golem-runner", "tests", "smoke.sh")

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			netDir := filepath.Join(t.TempDir(), "net")
			writeNetClass(t, netDir, tc.ifaces)
			cmd := exec.Command("bash", "-c", `source "$SMOKE_SCRIPT"; SYS_NET_DIR="$SMOKE_NET_DIR"; network_absent`)
			cmd.Env = append(os.Environ(), "SMOKE_SCRIPT="+script, "SMOKE_NET_DIR="+netDir)
			out, err := cmd.CombinedOutput()
			if got := err == nil; got != tc.want {
				t.Fatalf("network_absent = %t, want %t (err %v)\n%s", got, tc.want, err, out)
			}
		})
	}
}

// writeNetClass lays out a fake /sys/class/net: one directory per interface,
// holding an operstate file unless the state is "". A nil map writes nothing.
func writeNetClass(t *testing.T, dir string, ifaces map[string]string) {
	t.Helper()
	if ifaces == nil {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, state := range ifaces {
		iface := filepath.Join(dir, name)
		if err := os.Mkdir(iface, 0o755); err != nil {
			t.Fatal(err)
		}
		if state == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(iface, "operstate"), []byte(state+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// smokeScriptPath is the smoke test baked into the golem-runner image.
func smokeScriptPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(repoRootForGuards(t), "containers", "golem-runner", "tests", "smoke.sh")
}

// The image gate passes its strictness to smoke.sh as flags. A flag the parser
// drops, or reads under another name, weakens the gate while the workflow still
// reads as strict; an unknown flag must stop the run rather than be ignored.
func TestRunnerSmokeParsesItsFlags(t *testing.T) {
	cases := []struct {
		name string
		args []string
		// want is "REQUIRE_MINTAKA REQUIRE_OFFLINE BUILD_MODE ALLOW_ROOT CONFIG_DIR_ONLY"; empty
		// means the arguments must be refused.
		want string
	}{
		{name: "no flags", want: "false false false false false"},
		{name: "require offline", args: []string{"--require-offline"}, want: "false true false false false"},
		{name: "require mintaka", args: []string{"--require-mintaka"}, want: "true false false false false"},
		{name: "CI gate", args: []string{"--require-mintaka", "--require-offline"}, want: "true true false false false"},
		{name: "build and allow root", args: []string{"--build", "--allow-root"}, want: "false false true true false"},
		{name: "config dir only", args: []string{"--config-dir-only"}, want: "false false false false true"},
		{name: "unknown flag", args: []string{"--bogus"}},
		{name: "unknown flag after a known one", args: []string{"--require-offline", "--bogus"}},
		{name: "flag with a value", args: []string{"--require-offline=true"}},
	}

	script := smokeScriptPath(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := sourceSmoke(script, tc.args)
			if tc.want == "" {
				requireSmokeRefuses(t, tc.args, out, err)
				return
			}
			if err != nil {
				t.Fatalf("args %q refused: %v\n%s", tc.args, err, out)
			}
			if got := strings.TrimSpace(string(out)); got != tc.want {
				t.Fatalf("args %q parsed as %q, want %q", tc.args, got, tc.want)
			}
		})
	}
}

// requireSmokeRefuses fails unless smoke.sh stopped with its usage exit code, 2,
// and named the argument it refused.
func requireSmokeRefuses(t *testing.T, args []string, out []byte, err error) {
	t.Helper()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 2 {
		t.Fatalf("args %q: err = %v, want exit 2\n%s", args, err, out)
	}
	if !strings.Contains(string(out), "unknown argument") {
		t.Fatalf("refusal must name the argument:\n%s", out)
	}
}

// stubSmokeGolem stands in for the image's golem. It logs each call as
// "<isolated?>|<args>" and answers the two preflight calls smoke.sh makes from
// STUB_* variables; any other call fails, so an unexpected one is visible.
const stubSmokeGolem = `#!/bin/sh
printf '%s|%s\n' "${GOLEM_CONFIG_DIR:+isolated}" "$*" >> "$SMOKE_GOLEM_LOG"
case "$*" in
  "preflight --list-mandatory") printf '%b' "$STUB_LISTING"; exit "$STUB_LIST_EXIT" ;;
  "preflight --check") echo "$STUB_CHECK_OUT"; exit "$STUB_CHECK_EXIT" ;;
esac
exit 97
`

// smokeRun is the result of runSmokeFunc: the combined output, and the stub
// golem's call log.
type smokeRun struct {
	out   string
	calls string
}

// require checks the run's failure count, that its output contains want, and
// the exact golem calls it made.
func (r smokeRun) require(t *testing.T, failures, want, calls string) {
	t.Helper()
	if !strings.Contains(r.out, "failures="+failures+"\n") {
		t.Errorf("want failures=%s:\n%s", failures, r.out)
	}
	if !strings.Contains(r.out, want) {
		t.Errorf("output does not contain %q:\n%s", want, r.out)
	}
	if r.calls != calls {
		t.Errorf("golem calls = %q, want %q", r.calls, calls)
	}
}

// resolvedTools returns the tools a stubbed resolve_one was asked for, in order,
// as "<tool>|<range>" when the stub echoes "resolved:$1|$2".
func resolvedTools(out string) []string {
	var resolved []string
	for _, line := range strings.Split(out, "\n") {
		if name, ok := strings.CutPrefix(line, "resolved:"); ok {
			resolved = append(resolved, name)
		}
	}
	return resolved
}

// runSmokeFunc sources smoke.sh with a stubbed golem on PATH, runs body, and
// returns its output followed by a "failures=N" line. body runs after
// setup_golem_config, exactly as main runs the checks.
func runSmokeFunc(t *testing.T, body string, env ...string) smokeRun {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "gol"), []byte(stubSmokeGolem), 0o755); err != nil { //nolint:gosec // test stub must be executable
		t.Fatal(err)
	}
	log := filepath.Join(dir, "gol.log")
	driver := "set -euo pipefail\nsource \"$SMOKE_SCRIPT\"\nsetup_golem_config\n" + body + "\necho \"failures=$failures\"\n"
	cmd := exec.Command("bash", "-c", driver)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"SMOKE_SCRIPT="+smokeScriptPath(t),
		"SMOKE_GOLEM_LOG="+log,
		"SMOKE_DIR="+dir,
		"GOLEM_CONFIG_DIR=",
		// setup_golem_config runs mktemp -d; keep it inside the test's dir.
		"TMPDIR="+dir,
	), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("driving smoke.sh: %v\n%s", err, out)
	}
	calls, err := os.ReadFile(log)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return smokeRun{out: string(out), calls: string(calls)}
}

// Check 4 derives the public mandatory tier from `gol preflight
// --list-mandatory`. A listing that fails, or lists no public tool, must
// fail the check: an empty list makes it pass having resolved nothing. Private
// tools belong to check 5 and must not be resolved here. Field 2 of the listing
// is the version range core supports; each tool is resolved with its
// own range so the report can show it.
func TestRunnerSmokeDerivesThePublicMandatoryTier(t *testing.T) {
	cases := []struct {
		name         string
		listing      string
		listExit     string
		wantFailures string
		wantResolved []string
		wantContains string
	}{
		{name: "listing fails", listing: `task\t>=3.40.0\tpublic\n`, listExit: "1",
			wantFailures: "1", wantContains: "--list-mandatory failed"},
		{name: "empty listing", wantFailures: "1", wantContains: "listed no public mandatory tool"},
		{name: "only private tools", listing: `mintaka\t>=1.2.0\tprivate\n`,
			wantFailures: "1", wantContains: "listed no public mandatory tool"},
		{name: "public and private tools",
			listing:      `task\t>=3.40.0\tpublic\nmintaka\t>=1.2.0\tprivate\ndocker\t>=27.4.1\tpublic\n`,
			wantFailures: "0", wantResolved: []string{"task|>=3.40.0", "docker|>=27.4.1"}},
		{name: "a 0.x minimum is passed through unchanged", listing: `grype\t>=0.115.0\tpublic\n`,
			wantFailures: "0", wantResolved: []string{"grype|>=0.115.0"}},
		{name: "a line without a binary is skipped", listing: `\t>=1.0.0\tpublic\ngh\t>=2.66.0\tpublic\n`,
			wantFailures: "0", wantResolved: []string{"gh|>=2.66.0"}},
	}

	body := "resolve_one() { echo \"resolved:$1|$2\"; }\ncheck_public_tools 2>&1"
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			listExit := tc.listExit
			if listExit == "" {
				listExit = "0"
			}
			run := runSmokeFunc(t, body, "STUB_LISTING="+tc.listing, "STUB_LIST_EXIT="+listExit)
			run.require(t, tc.wantFailures, tc.wantContains, "isolated|preflight --list-mandatory\n")
			if got := resolvedTools(run.out); strings.Join(got, " ") != strings.Join(tc.wantResolved, " ") {
				t.Errorf("resolved %q, want %q", got, tc.wantResolved)
			}
		})
	}
}

// Check 7 runs the CLI's own gate over the whole mandatory tier. It must run,
// isolated from any real config, whenever mintaka is required (by flag or by a
// published image), fail with the gate's output when the gate fails, and be
// skipped only for an image that is not publishable.
func TestRunnerSmokeRunsThePreflightGate(t *testing.T) {
	const gateOutput = "preflight failed: tool hauler is 1.1.0 but this CLI supports >=1.2.0"
	cases := []struct {
		name           string
		requireMintaka bool
		imageMode      string
		checkExit      string
		wantFailures   string
		wantContains   string
		wantCalls      string
	}{
		{name: "required by flag, gate passes", requireMintaka: true, imageMode: "dev", checkExit: "0",
			wantFailures: "0", wantContains: "gol preflight --check passed", wantCalls: "isolated|preflight --check\n"},
		{name: "required by flag, gate fails", requireMintaka: true, imageMode: "dev", checkExit: "1",
			wantFailures: "1", wantContains: gateOutput, wantCalls: "isolated|preflight --check\n"},
		{name: "published image, gate fails", imageMode: "published", checkExit: "1",
			wantFailures: "1", wantContains: gateOutput, wantCalls: "isolated|preflight --check\n"},
		{name: "unpublishable image is skipped", imageMode: "dev", checkExit: "1",
			wantFailures: "0", wantContains: "skipped"},
		{name: "unknown image mode is skipped", checkExit: "1",
			wantFailures: "0", wantContains: "image mode 'unknown'"},
	}

	// An empty SMOKE_IMAGE_MODE leaves no mode file, as in an image that never
	// recorded one.
	body := `if [ -n "$SMOKE_IMAGE_MODE" ]; then printf '%s\n' "$SMOKE_IMAGE_MODE" > "$SMOKE_DIR/image-mode"; fi
IMAGE_MODE_FILE="$SMOKE_DIR/image-mode"
REQUIRE_MINTAKA="$SMOKE_REQUIRE_MINTAKA"
check_golem_preflight 2>&1`
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := runSmokeFunc(t, body,
				"SMOKE_REQUIRE_MINTAKA="+boolWord(tc.requireMintaka),
				"SMOKE_IMAGE_MODE="+tc.imageMode,
				"STUB_CHECK_EXIT="+tc.checkExit,
				"STUB_CHECK_OUT="+gateOutput)
			run.require(t, tc.wantFailures, tc.wantContains, tc.wantCalls)
		})
	}
}

// resolve_one reports each baked tool with the version range core supports for
// it, so a reader of the image gate sees the pin next to the range it
// must lie in. Without a range it keeps the plain report.
func TestRunnerSmokeReportsTheCoreRange(t *testing.T) {
	cases := []struct {
		name            string
		rangeArg        string
		wantContains    string
		wantNotContains string
	}{
		{name: "with range", rangeArg: ">=3.40.0", wantContains: "/payload/task (core range >=3.40.0)"},
		{name: "without range", wantContains: "/payload/task", wantNotContains: "core range"},
	}

	// The stub aqua's `which` answers with an executable payload, and task
	// resolves through $AQUA_ROOT_DIR/bin, as in the image.
	body := `AQUA_ROOT_DIR="$SMOKE_DIR/aqua"
mkdir -p "$AQUA_ROOT_DIR/bin" "$SMOKE_DIR/payload" "$SMOKE_DIR/stubs"
printf '#!/bin/sh\nexit 0\n' > "$AQUA_ROOT_DIR/bin/task"
printf '#!/bin/sh\nexit 0\n' > "$SMOKE_DIR/payload/task"
printf '#!/bin/sh\necho "$SMOKE_DIR/payload/$2"\n' > "$SMOKE_DIR/stubs/aqua"
chmod +x "$AQUA_ROOT_DIR/bin/task" "$SMOKE_DIR/payload/task" "$SMOKE_DIR/stubs/aqua"
PATH="$AQUA_ROOT_DIR/bin:$SMOKE_DIR/stubs:$PATH"
resolve_one task "$SMOKE_RANGE" 2>&1`
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := runSmokeFunc(t, body, "SMOKE_RANGE="+tc.rangeArg)
			run.require(t, "0", tc.wantContains, "")
			if tc.wantNotContains != "" && strings.Contains(run.out, tc.wantNotContains) {
				t.Errorf("output contains %q:\n%s", tc.wantNotContains, run.out)
			}
		})
	}
}

// smokeBasics are the real utilities the checks under test use besides the tool
// being probed. runSmokeToolCheck links only these into the stub PATH, so a tool
// a case leaves out is genuinely absent rather than found on the host.
var smokeBasics = []string{"id", "mktemp", "rm", "sed", "grep", "cat", "tr"}

// runSmokeToolCheck sources smoke.sh and runs one check with a PATH holding only
// smokeBasics and the given stub tools (name -> script body). It returns the
// combined output followed by a "failures=N" line.
func runSmokeToolCheck(t *testing.T, check string, stubs map[string]string) string {
	t.Helper()

	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range smokeBasics {
		real, err := exec.LookPath(name)
		if err != nil {
			t.Skipf("host has no %s: %v", name, err)
		}
		if err := os.Symlink(real, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil { //nolint:gosec // test stub must be executable
			t.Fatal(err)
		}
	}

	cmd := exec.Command("bash", "-c", "set -euo pipefail\nsource \"$SMOKE_SCRIPT\"\n\"$SMOKE_CHECK\" 2>&1\necho \"failures=$failures\"\n")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"PATH="+bin,
		"TMPDIR="+dir,
		"SMOKE_SCRIPT="+smokeScriptPath(t),
		"SMOKE_CHECK="+check,
		"SMOKE_CONFIG_DIR="+dir,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("driving %s: %v\n%s", check, err, out)
	}
	return string(out)
}

// requireSmokeResult fails unless out reports the wanted failure count and
// contains want.
func requireSmokeResult(t *testing.T, out, failures, want string) {
	t.Helper()
	if !strings.Contains(out, "failures="+failures+"\n") {
		t.Errorf("want failures=%s:\n%s", failures, out)
	}
	if !strings.Contains(out, want) {
		t.Errorf("output does not contain %q:\n%s", want, out)
	}
}

// Without AQUA_DISABLE_TRACKING a non-root user's aqua shim prints a
// permission-denied WRN line to stderr on every run, which breaks any
// caller capturing 2>&1. Check 9 must fail on a tool that writes to stderr or
// does not run at all, and pass only on a silent one.
func TestRunnerSmokeAquaShimsAreQuiet(t *testing.T) {
	const (
		wrn = `WRN update the last used datetime program=aqua exe_name=jq error="permission denied"`
		ver = "echo jq-1.7.1\n"

		cacheWrn     = `WRN write a registry cache file error="permission denied"`
		listTask     = "printf 'task\\t>=3.40.0\\tpublic\\n'\n"
		listTaskSyft = "printf 'task\\t>=3.40.0\\tpublic\\nsyft\\t>=1.46.0\\tpublic\\n'\n"
		quietAqua    = "exit 0\n"
		syftWarns    = "[ \"$2\" = syft ] && echo '" + cacheWrn + "' >&2\nexit 0\n"
		kubectlFails = "[ \"$2\" = kubectl ] && exit 2\nexit 0\n"
	)
	cases := []struct {
		name         string
		stubs        map[string]string
		wantFailures string
		wantContains string
	}{
		{name: "quiet jq", stubs: map[string]string{"jq": ver, "gol": listTask, "aqua": quietAqua},
			wantFailures: "0", wantContains: "jq --version: stderr is empty"},
		{name: "jq warns on stderr", stubs: map[string]string{"jq": "echo '" + wrn + "' >&2\n" + ver, "gol": listTask, "aqua": quietAqua},
			wantFailures: "1", wantContains: "update the last used datetime"},
		{name: "jq warns on stderr but still exits non-zero", stubs: map[string]string{"jq": "echo '" + wrn + "' >&2\nexit 3\n", "gol": listTask, "aqua": quietAqua},
			wantFailures: "1", wantContains: "jq --version failed"},
		{name: "an optional tool is checked too", stubs: map[string]string{"jq": ver, "gol": listTask, "aqua": quietAqua},
			wantFailures: "0", wantContains: "aqua which hauler: stderr is empty"},
		{name: "jq absent", stubs: map[string]string{"gol": listTask, "aqua": quietAqua},
			wantFailures: "1", wantContains: "jq --version failed"},
		{name: "every mandatory aqua which is quiet", stubs: map[string]string{"jq": ver, "gol": listTaskSyft, "aqua": quietAqua},
			wantFailures: "0", wantContains: "aqua which syft: stderr is empty"},
		{name: "aqua which warns about the registry cache", stubs: map[string]string{"jq": ver, "gol": listTaskSyft, "aqua": syftWarns},
			wantFailures: "1", wantContains: "registry cache is not warm"},
		{name: "aqua which fails", stubs: map[string]string{"jq": ver, "gol": listTask, "aqua": kubectlFails},
			wantFailures: "1", wantContains: "aqua which kubectl failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := runSmokeToolCheck(t, "check_aqua_quiet", tc.stubs)
			requireSmokeResult(t, out, tc.wantFailures, tc.wantContains)
		})
	}
}

// Repo taskfile targets rely on ssh-keygen and GNU coreutils, so the runner
// image has to ship them. Check 10 must fail
// when ssh-keygen is missing or cannot generate a key, and when `timeout` is
// absent, rejects --kill-after (the BusyBox applet) or is not GNU.
func TestRunnerSmokeHasSSHKeygenAndGNUTimeout(t *testing.T) {
	const (
		sshKeygen = `while [ $# -gt 0 ]; do
  if [ "$1" = -f ]; then key="$2"; fi
  shift
done
: > "$key"
echo public > "$key.pub"
`
		gnuTimeout     = "if [ \"$1\" = --version ]; then echo 'timeout (GNU coreutils) 9.5'; fi\nexit 0\n"
		busyboxTimeout = "case \"$1\" in\n  --kill-after*|--version) echo \"timeout: unrecognized option '$1'\" >&2; exit 1 ;;\nesac\nexit 0\n"
		killAfterOnly  = "if [ \"$1\" = --version ]; then echo 'timeout (uutils coreutils) 0.1'; fi\nexit 0\n"
	)
	cases := []struct {
		name         string
		stubs        map[string]string
		wantFailures string
		wantContains string
	}{
		{name: "ssh-keygen generates a key and timeout is GNU", stubs: map[string]string{"ssh-keygen": sshKeygen, "timeout": gnuTimeout},
			wantFailures: "0", wantContains: "ssh-keygen generated an ed25519 key"},
		{name: "ssh-keygen missing", stubs: map[string]string{"timeout": gnuTimeout},
			wantFailures: "1", wantContains: "ssh-keygen: not on PATH"},
		{name: "ssh-keygen cannot generate a key", stubs: map[string]string{"ssh-keygen": "exit 1\n", "timeout": gnuTimeout},
			wantFailures: "1", wantContains: "could not generate an ed25519 key"},
		{name: "BusyBox timeout rejects --kill-after", stubs: map[string]string{"ssh-keygen": sshKeygen, "timeout": busyboxTimeout},
			wantFailures: "2", wantContains: "BusyBox timeout instead of GNU coreutils"},
		{name: "timeout accepts --kill-after but is not GNU", stubs: map[string]string{"ssh-keygen": sshKeygen, "timeout": killAfterOnly},
			wantFailures: "1", wantContains: "timeout is not GNU coreutils"},
		{name: "timeout missing", stubs: map[string]string{"ssh-keygen": sshKeygen},
			wantFailures: "1", wantContains: "timeout: not on PATH"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := runSmokeToolCheck(t, "check_toolchain_parity", tc.stubs)
			requireSmokeResult(t, out, tc.wantFailures, tc.wantContains)
		})
	}
}

// optionalPublicTools returns the binaries of the manifest's optional,
// non-private packages, sorted.
func optionalPublicTools(t *testing.T) []string {
	t.Helper()
	var bins []string
	for _, pkg := range harness.ToolchainManifestPackages(t) {
		if pkg.HasTag(toolchainManifestOptionalTag) && !pkg.HasTag(toolchainManifestPrivateTag) {
			bins = append(bins, toolchainManifestBinary(pkg.Name))
		}
	}
	if len(bins) == 0 {
		t.Fatal("the manifest has no optional public tool")
	}
	slices.Sort(bins)
	return bins
}

// Core's listing covers only the required tier, so smoke.sh keeps its own list
// of the optional public tools. It must name exactly the manifest's optional,
// non-private binaries, or a baked tool goes unchecked.
func TestRunnerSmokeListsEveryOptionalPublicTool(t *testing.T) {
	want := optionalPublicTools(t)
	run := runSmokeFunc(t, `printf 'resolved:%s\n' "${OPTIONAL_PUBLIC_CMDS[@]}"`)
	got := resolvedTools(run.out)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("OPTIONAL_PUBLIC_CMDS = %v, want %v", got, want)
	}
}

// Every optional public tool is resolved, and one that does not resolve fails
// the image.
func TestRunnerSmokeChecksOptionalTools(t *testing.T) {
	cases := []struct {
		name         string
		stub         string
		wantFailures string
		wantContains string
	}{
		{name: "all resolve", stub: `resolve_one() { echo "resolved:$1"; }`, wantFailures: "0", wantContains: "resolved:hauler"},
		{name: "one does not", stub: `resolve_one() { echo "resolved:$1"; [ "$1" != helm ] || { fail "helm: not on PATH"; return 1; }; }`,
			wantFailures: "1", wantContains: "helm: not on PATH"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := runSmokeFunc(t, tc.stub+"\ncheck_optional_tools 2>&1")
			run.require(t, tc.wantFailures, tc.wantContains, "")
			got := resolvedTools(run.out)
			slices.Sort(got)
			if want := optionalPublicTools(t); !slices.Equal(got, want) {
				t.Errorf("resolved %q, want every optional tool %q", got, want)
			}
		})
	}
}

// semgrep fails as a non-root user when its log directory is not writable, and
// creates that directory on every run. The check must report the failure and
// remove only a directory it created itself.
func TestRunnerSmokeRunsSemgrep(t *testing.T) {
	const (
		makesLogDir = "mkdir -p \"${SEMGREP_LOG_FILE%/*}\"\n"
		passed      = "semgrep --version passed"
	)
	cases := []struct {
		name         string
		stubs        map[string]string
		existing     bool
		wantFailures string
		wantContains string
	}{
		{name: "runs and leaves no log directory", stubs: map[string]string{"semgrep": makesLogDir}, wantFailures: "0", wantContains: passed},
		{name: "keeps a log directory that was already there", stubs: map[string]string{"semgrep": "exit 0\n"}, existing: true, wantFailures: "0", wantContains: passed},
		{name: "cannot write its log", stubs: map[string]string{"semgrep": "echo 'PermissionError' >&2\nexit 1\n"}, wantFailures: "1", wantContains: "PermissionError"},
		{name: "missing", stubs: map[string]string{}, wantFailures: "1", wantContains: "semgrep --version failed"},
	}
	mkdir, err := exec.LookPath("mkdir")
	if err != nil {
		t.Skipf("host has no mkdir: %v", err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logDir := filepath.Join(t.TempDir(), "state")
			if tc.existing {
				if err := os.Mkdir(logDir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("SEMGREP_LOG_FILE", filepath.Join(logDir, "semgrep.log"))
			if body, ok := tc.stubs["semgrep"]; ok {
				tc.stubs["semgrep"] = strings.Replace(body, "mkdir", mkdir, 1)
			}

			out := runSmokeToolCheck(t, "check_semgrep", tc.stubs)

			requireSmokeResult(t, out, tc.wantFailures, tc.wantContains)
			if _, err := os.Stat(logDir); (err == nil) != tc.existing {
				t.Errorf("log directory present = %v, want %v", err == nil, tc.existing)
			}
		})
	}
}
