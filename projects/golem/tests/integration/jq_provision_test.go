//go:build integration && linux

package integration

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

const jqProvisionScript = "provision-jq.sh"

type jqProvisionCase struct {
	name, manifest, arch, mode, wantError string
}

func TestProvisionJQ(t *testing.T) {
	const pin = "packages:\n  - name: jqlang/jq@jq-1.7.1\n"
	for _, tc := range []jqProvisionCase{
		{name: "manifest pin", manifest: pin},
		{name: "arm64 asset", manifest: pin, arch: "aarch64"},
		{name: "other exact pin", manifest: strings.ReplaceAll(pin, "1.7.1", "1.8.2")},
		{name: "inline comment", manifest: strings.TrimSpace(pin) + " # jqlang/jq@jq-9.9.9\n"},
		{name: "empty manifest", wantError: "exactly one jqlang/jq"},
		{name: "comment is not a pin", manifest: "# - name: jqlang/jq@jq-1.7.1\n", wantError: "exactly one jqlang/jq"},
		{name: "duplicate pin", manifest: pin + pin, wantError: "exactly one jqlang/jq"},
		{name: "floating pin", manifest: strings.ReplaceAll(pin, "1.7.1", "1.7"), wantError: "exactly one jqlang/jq"},
		{name: "unsafe pin", manifest: strings.ReplaceAll(pin, "1.7.1", "../latest"), wantError: "exactly one jqlang/jq"},
		{name: "missing manifest", mode: "no-manifest", wantError: "cannot read jq manifest"},
		{name: "unsupported architecture", manifest: pin, arch: "other", wantError: "unsupported host architecture"},
		{name: "missing curl", manifest: pin, mode: "no-curl", wantError: "curl is required"},
		{name: "missing sha256sum", manifest: pin, mode: "no-sha256sum", wantError: "sha256sum is required"},
		{name: "checksums download failure", manifest: pin, mode: "fail-checksums", wantError: "jq download failed"},
		{name: "binary download failure", manifest: pin, mode: "fail-binary", wantError: "jq download failed"},
		{name: "empty checksums", manifest: pin, mode: "empty-checksums", wantError: "jq download was empty"},
		{name: "empty binary", manifest: pin, mode: "empty-binary", wantError: "jq download was empty"},
		{name: "missing checksum entry", manifest: pin, mode: "missing-checksum", wantError: "exactly one SHA-256"},
		{name: "duplicate checksum entry", manifest: pin, mode: "duplicate-checksum", wantError: "exactly one SHA-256"},
		{name: "malformed checksum", manifest: pin, mode: "malformed-checksum", wantError: "exactly one SHA-256"},
		{name: "checksum mismatch", manifest: pin, mode: "mismatch", wantError: "jq checksum mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runProvisionJQCase(t, tc)
		})
	}
}

func runProvisionJQCase(t *testing.T, tc jqProvisionCase) {
	t.Helper()
	script, dest, env := jqProvisionFixture(t, tc)
	t.Cleanup(func() { assertJQProvisionCleanup(t, dest) })
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(bash, script, dest)
	command.Env = env
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if tc.wantError != "" {
		assertJQProvisionFailure(t, dest, tc.wantError, string(out), stderr.String(), err)
		return
	}
	if err != nil {
		t.Fatalf("provision jq: %v\n%s", err, &stderr)
	}
	wantVersion := "jq-1.7.1"
	if strings.Contains(tc.manifest, "jq-1.8.2") {
		wantVersion = "jq-1.8.2"
	}
	if string(out) != wantVersion+"\n" {
		t.Errorf("version = %q, want %q", out, wantVersion)
	}
	assertProvisionedJQ(t, dest, wantVersion, tc.arch)
}

func assertJQProvisionFailure(t *testing.T, dest, wantError, stdout, stderr string, err error) {
	t.Helper()
	if err == nil || !strings.Contains(stderr, wantError) {
		t.Fatalf("error = %v, expected %q\n%s", err, wantError, stderr)
	}
	if stdout != "" {
		t.Errorf("failed provision emitted success-shaped stdout: %q", stdout)
	}
	if _, err := os.Stat(filepath.Join(dest, "jq")); !os.IsNotExist(err) {
		t.Fatalf("failed provision left a mountable jq: %v", err)
	}
}

func assertJQProvisionCleanup(t *testing.T, dest string) {
	t.Helper()
	entries, err := filepath.Glob(filepath.Join(dest, ".jq-download.*"))
	if err != nil || len(entries) != 0 {
		t.Errorf("download staging was not cleaned: %v, %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(dest, "proxy-used")); !os.IsNotExist(err) {
		t.Fatalf("provisioning consulted PATH's Aqua proxy: %v", err)
	}
}

// Only the network is doubled. Hash verification uses real sha256sum; the
// downloaded test bytes deliberately differ from PATH's poisonous Aqua proxy.
func jqProvisionFixture(t *testing.T, tc jqProvisionCase) (script, dest string, env []string) {
	t.Helper()
	root := t.TempDir()
	scripts := filepath.Join(root, ".github", "scripts")
	manifestDir := filepath.Join(root, filepath.Dir(filepath.FromSlash(harness.ToolchainManifestRelPath)))
	bin := filepath.Join(root, "bin")
	dest = filepath.Join(root, "output")
	for _, dir := range []string{scripts, manifestDir, bin, dest} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script = filepath.Join(scripts, jqProvisionScript)
	writeFile(t, script, readFile(t, guardScript(t, jqProvisionScript)))
	if tc.mode != "no-manifest" {
		writeFile(t, filepath.Join(manifestDir, filepath.Base(harness.ToolchainManifestRelPath)), tc.manifest)
	}
	for _, tool := range []string{"awk", "cat", "chmod", "dirname", "mktemp", "mv", "rm", "rmdir", "sed", "sha256sum"} {
		if tc.mode == "no-"+tool {
			continue
		}
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	arch := tc.arch
	if arch == "" {
		arch = "x86_64"
	}
	writeJQFixtureExecutable(t, filepath.Join(bin, "uname"), "#!/bin/sh\nprintf '%s\\n' '"+arch+"'\n")
	writeJQFixtureExecutable(t, filepath.Join(bin, "jq"), "#!/bin/sh\n: > \"$DEST/proxy-used\"\nexit 91\n")
	writeFile(t, filepath.Join(dest, "downloaded"), "official-release-test-bytes\n")
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("official-release-test-bytes\n")))
	checksum := hash + "  jq-linux-amd64\n" + hash + "  jq-linux-arm64\n"
	switch tc.mode {
	case "missing-checksum":
		checksum = hash + "  jq-macos-amd64\n"
	case "duplicate-checksum":
		checksum += checksum
	case "malformed-checksum":
		checksum = "not-a-hash  jq-linux-amd64\n"
	case "mismatch":
		checksum = strings.Repeat("0", 64) + "  jq-linux-amd64\n"
	}
	writeFile(t, filepath.Join(dest, "checksums"), checksum)
	if tc.mode != "no-curl" {
		writeJQFixtureExecutable(t, filepath.Join(bin, "curl"), `#!/bin/sh
out=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    --output) out="$2"; shift 2 ;;
    *) url="$1"; shift ;;
  esac
done
printf '%s\n' "$url" >> "$DEST/urls"
case "$url" in
  */sha256sum.txt) kind=checksums; source="$DEST/checksums" ;;
  */jq-linux-*) kind=binary; source="$DEST/downloaded" ;;
  *) exit 90 ;;
esac
[ "$MODE" != "fail-$kind" ] || exit 22
if [ "$MODE" = "empty-$kind" ]; then
  : > "$out"
else
  cat "$source" > "$out"
fi
`)
	}
	env = append(os.Environ(), "PATH="+bin, "DEST="+dest, "MODE="+tc.mode)
	return script, dest, env
}

func writeJQFixtureExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func assertProvisionedJQ(t *testing.T, dest, version, arch string) {
	t.Helper()
	if got := readFile(t, filepath.Join(dest, "jq")); got != "official-release-test-bytes\n" {
		t.Fatalf("wrong bytes staged for the container: %q", got)
	}
	info, err := os.Stat(filepath.Join(dest, "jq"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("jq permissions = %v, want 0755", info.Mode().Perm())
	}
	asset := "jq-linux-amd64"
	if arch == "aarch64" {
		asset = "jq-linux-arm64"
	}
	url := "https://github.com/jqlang/jq/releases/download/" + version + "/"
	want := url + "sha256sum.txt\n" + url + asset + "\n"
	if got := readFile(t, filepath.Join(dest, "urls")); got != want {
		t.Errorf("download URLs = %q, want %q", got, want)
	}
}

// recordJQEntryPoint stores the one integration entry point found under name. A
// second match fails instead of silently replacing the first: every guard built
// on jqContainerCommands inspects one command per source, so a second entry point
// would run the suite without any of them having looked at it.
func recordJQEntryPoint(t *testing.T, commands map[string]string, name, command string) {
	t.Helper()
	if _, dup := commands[name]; dup {
		t.Fatalf("more than one %s integration entry point; each one must be checked for jq "+
			"provisioning, so extend jqContainerCommands rather than let one hide another", name)
	}
	commands[name] = command
}

func jqContainerCommands(t *testing.T) map[string]string {
	t.Helper()
	var workflow struct {
		Jobs map[string]struct {
			Steps []struct {
				Name, Run string
			}
		}
	}
	if err := yaml.Unmarshal([]byte(readFile(t, filepath.Join(repoRootForGuards(t), ".github", "workflows", "integration_tests.yml"))), &workflow); err != nil {
		t.Fatal(err)
	}
	var taskfile struct {
		Tasks map[string]struct {
			Cmds []struct {
				Cmd string
			}
		}
	}
	if err := yaml.Unmarshal([]byte(readFile(t, filepath.Join(repoRootForGuards(t), "tasks", "integration.yml"))), &taskfile); err != nil {
		t.Fatal(err)
	}
	commands := make(map[string]string)
	for _, step := range workflow.Jobs["integration"].Steps {
		if step.Name == "Run integration tests" {
			recordJQEntryPoint(t, commands, "workflow", step.Run)
		}
	}
	for _, command := range taskfile.Tasks["run"].Cmds {
		if strings.Contains(command.Cmd, "-tags=integration") {
			recordJQEntryPoint(t, commands, "task", command.Cmd)
		}
	}
	if len(commands) != 2 {
		t.Fatalf("expected both integration container entry points, got %v", commands)
	}
	return commands
}

func TestIntegrationContainersProvisionJQ(t *testing.T) {
	for name, command := range jqContainerCommands(t) {
		t.Run(name, func(t *testing.T) {
			for _, want := range []string{
				`JQ_VERSION="$(bash `, `/provision-jq.sh`, `mktemp -d`,
				`trap 'rm -f "$JQ_DIR/jq"; rmdir "$JQ_DIR"' EXIT`,
				`-e "GOLEM_JQ_VERSION=$JQ_VERSION"`,
				`--mount "type=bind,src=$JQ_DIR/jq,dst=/usr/local/bin/jq,readonly"`,
				`export PATH="/usr/local/bin:$PATH"`, `actual="$(jq --version)" || exit 1`,
				`if [ "$actual" != "$GOLEM_JQ_VERSION" ]; then`,
			} {
				if !strings.Contains(command, want) {
					t.Errorf("%s no longer wires jq with %q", name, want)
				}
			}
			if strings.Index(command, "/provision-jq.sh") > strings.Index(command, "docker run") {
				t.Error("jq must be provisioned before starting the container")
			}
			if name == "workflow" && !strings.Contains(command, `$RUNNER_TEMP/golem-integration-jq.`) {
				t.Error("CI jq must be staged on the volume shared with DinD")
			}
		})
	}
}

type jqRuntimeCase struct {
	name, version string
	code          int
	wantFailure   bool
}

func TestIntegrationContainerRejectsWrongJQ(t *testing.T) {
	pin := manifestPin(t, "jqlang/jq")
	for name, command := range jqContainerCommands(t) {
		_, shell, found := strings.Cut(command, "-c '")
		if !found {
			t.Fatalf("%s has no container shell command", name)
		}
		shell = strings.TrimSuffix(strings.TrimSpace(shell), "'")
		for _, tc := range []jqRuntimeCase{
			{"pinned", pin, 0, false},
			{"wrong version", "jq-0.0.0", 0, true},
			{"empty version", "", 0, true},
			{"failing binary", pin, 7, true},
			{"missing jq", "", -1, true},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				runJQContainerCase(t, shell, pin, tc)
			})
		}
	}

}

func runJQContainerCase(t *testing.T, shell, pin string, tc jqRuntimeCase) {
	t.Helper()
	dir := t.TempDir()
	if tc.code >= 0 {
		writeJQFixtureExecutable(t, filepath.Join(dir, "jq"),
			fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' '%s'\nexit %d\n", tc.version, tc.code))
	}
	writeJQFixtureExecutable(t, filepath.Join(dir, "task"), "#!/bin/sh\nexit 0\n")
	writeJQFixtureExecutable(t, filepath.Join(dir, "go"), "#!/bin/sh\n: > \"$TEST_MARKER\"\n")
	// Model the container's bind-mount directory without writing to
	// the host's /usr/local/bin or consulting its tools.
	run := exec.Command("bash", "-c", strings.ReplaceAll(shell, "/usr/local/bin", dir))
	marker := filepath.Join(dir, "tests-ran")
	run.Env = append(os.Environ(), "PATH="+dir, "GOLEM_JQ_VERSION="+pin, "TEST_MARKER="+marker)
	out, err := run.CombinedOutput()
	if (err != nil) != tc.wantFailure {
		t.Fatalf("container shell failed = %v, want %v\n%s", err, tc.wantFailure, out)
	}
	_, statErr := os.Stat(marker)
	if tc.wantFailure && !os.IsNotExist(statErr) {
		t.Fatalf("tests ran without verified jq: %v", statErr)
	}
	if !tc.wantFailure && statErr != nil {
		t.Fatalf("tests did not run with pinned jq: %v", statErr)
	}
}
