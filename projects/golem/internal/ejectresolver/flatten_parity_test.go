package ejectresolver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// Flatten parity with go-task.
//
// Golem does not import go-task: it runs the pinned `task` binary across a
// process boundary and reimplements its `flatten:` reading in decodeFlatten.
// Nothing links the two at compile time, so these tests are the anchor:
//
//   - TestDecodeFlatten_PinnedLiteralSet always runs. It is the tripwire that
//     catches a gopkg.in/yaml.v3 bump changing which literals decode to true.
//   - TestDecodeFlatten_GoTaskParity executes `task` and checks the same table
//     against what go-task actually does. It is the only test that can catch
//     go-task itself drifting (Flatten changing type, or a new yaml library).
//     A go-task version bump must pass it before it lands.

const (
	// requireTaskParityEnv turns the parity test's skip-when-absent into a
	// failure, and additionally requires the binary to be the pinned version.
	requireTaskParityEnv = "GOLEM_REQUIRE_TASK_PARITY"
	// taskBinEnv points the parity test at a specific go-task binary (for
	// example the aqua-installed pinned version) instead of PATH's `task`.
	taskBinEnv = "GOLEM_TASK_BIN"

	parityIncludeKey = "inc"
	parityTaskName   = "parity-probe"
	parityTimeout    = 60 * time.Second
)

// flattenVerdict is how go-task treats an include for a given `flatten:` value.
type flattenVerdict string

const (
	verdictFlattened  flattenVerdict = "flattened"  // task reachable by its bare name
	verdictNamespaced flattenVerdict = "namespaced" // task reachable as "inc:<name>"
	verdictRejected   flattenVerdict = "rejected"   // go-task refuses the taskfile
)

// flattenLiteralCases pins the expected verdict for each `flatten:` spelling,
// as observed from go-task v3.40.0 (the supported minimum) and v3.52.0, which declare
// `Flatten bool` in go-task/task:taskfile/ast/include.go and decode it with
// gopkg.in/yaml.v3's typed-bool path (YAML 1.1 booleans accepted, any other
// !!str or an !!int rejected). decodeFlatten must return true exactly for verdictFlattened;
// for verdictRejected it must fail closed and return false.
var flattenLiteralCases = []struct {
	literal string
	want    flattenVerdict
}{
	{literal: "true", want: verdictFlattened},
	{literal: "True", want: verdictFlattened},
	{literal: "TRUE", want: verdictFlattened},
	{literal: "yes", want: verdictFlattened},
	{literal: "Yes", want: verdictFlattened},
	{literal: "YES", want: verdictFlattened},
	{literal: "on", want: verdictFlattened},
	{literal: "On", want: verdictFlattened},
	{literal: "ON", want: verdictFlattened},
	{literal: "y", want: verdictFlattened},
	{literal: "Y", want: verdictFlattened},
	{literal: "false", want: verdictNamespaced},
	{literal: "False", want: verdictNamespaced},
	{literal: "no", want: verdictNamespaced},
	{literal: "NO", want: verdictNamespaced},
	{literal: "off", want: verdictNamespaced},
	{literal: "Off", want: verdictNamespaced},
	{literal: "n", want: verdictNamespaced},
	{literal: "N", want: verdictNamespaced},
	{literal: "~", want: verdictNamespaced},
	// Quoting is not a guard: yaml.v3 matches the YAML 1.1 set against the
	// resolved string, so a quoted 'yes' flattens while a quoted "true" (not in
	// that set, and a !!str rather than a !!bool) is rejected.
	{literal: `'yes'`, want: verdictFlattened},
	{literal: `"no"`, want: verdictNamespaced},
	{literal: `"true"`, want: verdictRejected},
	{literal: "maybe", want: verdictRejected},
	{literal: "1", want: verdictRejected},
	{literal: "0", want: verdictRejected},
}

// TestDecodeFlatten_PinnedLiteralSet checks decodeFlatten against the pinned
// table without needing go-task, so it runs everywhere, including the build
// container. If it fails after a yaml bump, re-run the parity test against the
// pinned `task` before touching the table.
func TestDecodeFlatten_PinnedLiteralSet(t *testing.T) {
	for _, tt := range flattenLiteralCases {
		t.Run(tt.literal, func(t *testing.T) {
			got := decodeFlatten(scalarNodeFor(t, "v: "+tt.literal))
			if want := tt.want == verdictFlattened; got != want {
				t.Errorf("decodeFlatten(flatten: %s) = %v, want %v (pinned go-task verdict: %s)",
					tt.literal, got, want, tt.want)
			}
		})
	}
}

// TestDecodeFlatten_GoTaskParity executes go-task on a root taskfile including
// a sibling with `flatten: <literal>` and asserts that go-task's observed
// verdict matches both the pinned table and golem's own reading, through
// decodeFlatten and through the real IncludedTaskNames walk.
func TestDecodeFlatten_GoTaskParity(t *testing.T) {
	taskBin := lookupTaskBinary(t)
	checkTaskVersion(t, taskBin)

	for _, tt := range flattenLiteralCases {
		t.Run(tt.literal, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeParityTaskfiles(t, dir, tt.literal)

			observed := observeGoTaskVerdict(t, taskBin, dir)

			if observed != tt.want {
				t.Errorf("go-task drifted: flatten: %s is %s, pinned table says %s", tt.literal, observed, tt.want)
			}
			assertGolemAgrees(t, dir, tt.literal, observed)
		})
	}
}

// lookupTaskBinary resolves the go-task binary, skipping loudly (or failing,
// under GOLEM_REQUIRE_TASK_PARITY=1) when there is none.
func lookupTaskBinary(t *testing.T) string {
	t.Helper()
	if bin := os.Getenv(taskBinEnv); bin != "" {
		if _, err := os.Stat(bin); err != nil {
			t.Fatalf("%s=%q is not usable: %v", taskBinEnv, bin, err)
		}
		return bin
	}
	bin, err := exec.LookPath("task")
	if err == nil {
		return bin
	}
	msg := "UNVERIFIED: flatten parity between decodeFlatten and go-task was NOT checked, " +
		"because no `task` binary is on PATH (" + err.Error() + "). " +
		"Only the pinned literal table was asserted; go-task drift would go unnoticed. " +
		"To verify, install a supported go-task (" + goTaskRequirement(t).Range() + ") " +
		"and run: go test ./internal/ejectresolver/ -run TestDecodeFlatten_GoTaskParity " +
		"(or set " + taskBinEnv + "=/path/to/task). Set " + requireTaskParityEnv + "=1 to make this a failure."
	if parityRequired() {
		t.Fatal(msg)
	}
	t.Skip(msg)
	return ""
}

func parityRequired() bool {
	return os.Getenv(requireTaskParityEnv) == "1"
}

var semverPattern = regexp.MustCompile(`v?(\d+\.\d+\.\d+)`)

// checkTaskVersion logs the go-task version the parity is asserted against and
// requires it to lie inside core's supported task range. The installed version
// is what parity is then verified against: CI installs the toolchain
// manifest's pin, which the manifest guard allows to be any in-range version,
// so equating it with the range minimum would fail a valid pin bump before
// parity ran. Out of range is a failure only when parity is required, since a
// developer machine commonly carries another go-task.
func checkTaskVersion(t *testing.T, taskBin string) {
	t.Helper()
	got := goTaskVersion(t, taskBin)
	req := goTaskRequirement(t)
	t.Logf("asserting flatten parity against go-task %s at %s (supported: %s)", got, taskBin, req.Range())
	if ok, err := req.Satisfies(got); err == nil && ok {
		return
	}
	msg := "go-task at " + taskBin + " is " + got + " but this CLI supports " + req.Range() +
		"; parity is being verified against an unsupported version"
	if parityRequired() {
		t.Fatal(msg)
	}
	t.Log("WARNING: " + msg)
}

func goTaskVersion(t *testing.T, taskBin string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), parityTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, taskBin, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("%s --version: %v\n%s", taskBin, err, out)
	}
	m := semverPattern.FindStringSubmatch(string(out))
	if m == nil {
		t.Fatalf("cannot parse a version out of %s --version output %q", taskBin, out)
	}
	return "v" + m[1]
}

// goTaskRequirement is core's supported go-task range (toolreq). Core no longer
// embeds the toolchain manifest; the image's exact pin in
// projects/golem-tools/manifest/aqua.yaml is guarded to lie in this range.
func goTaskRequirement(t *testing.T) toolreq.Requirement {
	t.Helper()
	req, ok := toolreq.Lookup("task")
	if !ok || req.Min == "" {
		t.Fatal("toolreq declares no task requirement; the go-task parity tier has nothing to verify against")
	}
	return req
}

func writeParityTaskfiles(t *testing.T, dir, literal string) {
	t.Helper()
	writeTaskfile(t, dir, "Taskfile.yml", "version: \"3\"\n"+
		"includes:\n"+
		"  "+parityIncludeKey+":\n"+
		"    taskfile: ./sub/Taskfile.yml\n"+
		"    flatten: "+literal+"\n"+
		"tasks: {}\n")
	writeTaskfile(t, dir, "sub/Taskfile.yml", "version: \"3\"\n"+
		"tasks:\n"+
		"  "+parityTaskName+":\n"+
		"    cmds:\n"+
		"      - echo probe\n")
}

// observeGoTaskVerdict runs `task --list-all --json` in dir and classifies the
// result. A non-zero exit is go-task rejecting the taskfile.
func observeGoTaskVerdict(t *testing.T, taskBin, dir string) flattenVerdict {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), parityTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, taskBin, "--list-all", "--json", "--dir", dir, "--taskfile", filepath.Join(dir, "Taskfile.yml"))
	cmd.Dir = dir
	// Keep any go-task scratch state (.task/) inside the test's temp dir: the
	// unit suite runs from a read-only /app.
	cmd.Env = append(os.Environ(), "TASK_TEMP_DIR="+filepath.Join(dir, ".task"))
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	// A process killed at the deadline also surfaces as an *exec.ExitError; it
	// observed nothing about go-task's YAML semantics, so it must not pass as a
	// rejection.
	if ctx.Err() != nil {
		t.Fatalf("running %s: no verdict within %s: %v\n%s", taskBin, parityTimeout, ctx.Err(), stderr.String())
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		firstLine, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n")
		t.Logf("go-task rejected the taskfile (exit %d): %s", exitErr.ExitCode(), firstLine)
		return verdictRejected
	}
	if err != nil {
		t.Fatalf("running %s: %v\n%s", taskBin, err, stderr.String())
	}
	return classifyTaskList(t, out)
}

func classifyTaskList(t *testing.T, out []byte) flattenVerdict {
	t.Helper()
	var list struct {
		Tasks []struct {
			Name string `json:"name"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		t.Fatalf("decode `task --list-all --json` output: %v\n%s", err, out)
	}
	names := make(map[string]bool, len(list.Tasks))
	for _, task := range list.Tasks {
		names[task.Name] = true
	}
	bare, namespaced := names[parityTaskName], names[parityIncludeKey+":"+parityTaskName]
	switch {
	case bare && !namespaced:
		return verdictFlattened
	case namespaced && !bare:
		return verdictNamespaced
	default:
		t.Fatalf("cannot classify go-task's task list (bare=%v, namespaced=%v): %s", bare, namespaced, out)
		return ""
	}
}

// assertGolemAgrees checks decodeFlatten and IncludedTaskNames against the
// verdict go-task produced. The invariant that matters for ownership is the
// bare name: golem may claim it only when go-task flattens.
func assertGolemAgrees(t *testing.T, dir, literal string, observed flattenVerdict) {
	t.Helper()
	wantFlatten := observed == verdictFlattened
	if got := decodeFlatten(scalarNodeFor(t, "v: "+literal)); got != wantFlatten {
		t.Errorf("decodeFlatten(flatten: %s) = %v, but go-task's verdict is %s", literal, got, observed)
	}
	names := IncludedTaskNames(dir)
	if names[parityTaskName] != wantFlatten {
		t.Errorf("IncludedTaskNames claims bare %q = %v, but go-task's verdict for flatten: %s is %s (names: %v)",
			parityTaskName, names[parityTaskName], literal, observed, names)
	}
	if observed == verdictNamespaced && !names[parityIncludeKey+":"+parityTaskName] {
		t.Errorf("IncludedTaskNames is missing %q, which go-task resolves for flatten: %s (names: %v)",
			parityIncludeKey+":"+parityTaskName, literal, names)
	}
}
