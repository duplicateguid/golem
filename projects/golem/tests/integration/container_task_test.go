//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type taskResolutionCase struct {
	name, source, body string
	wantFailure        bool
}

func TestLocalIntegrationResolvesStandaloneTask(t *testing.T) {
	setup, _, found := strings.Cut(jqContainerCommands(t)["task"], `JQ_DIR="`)
	if !found {
		t.Fatal("local container task has no tool setup boundary")
	}
	for _, tc := range []taskResolutionCase{
		{"explicit binary", "explicit", "#!/bin/sh\nprintf '3.52.0\\n'\n", false},
		{"aqua resolves real binary", "aqua", "#!/bin/sh\nprintf '3.52.0\\n'\n", false},
		{"standalone PATH binary", "path", "#!/bin/sh\nprintf '3.52.0\\n'\n", false},
		{"Aqua proxy without real binary", "path", "#!/bin/sh\nexec aqua \"$@\"\n", true},
		{"target-only explicit binary is not run on host", "explicit", "#!/bin/sh\n: > '@HOST_MARKER@'\nexit 126\n", false},
		{"failing automatic binary", "path", "#!/bin/sh\nexit 7\n", true},
		{"missing binary", "missing", "", true},
		{"no Task available", "none", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertTaskResolution(t, setup, tc)
		})
	}
}

func assertTaskResolution(t *testing.T, setup string, tc taskResolutionCase) {
	t.Helper()
	bin, candidate := standaloneTaskFixture(t, tc.source, tc.body)
	t.Cleanup(func() {
		if _, err := os.Stat(filepath.Join(bin, "host-executed")); !os.IsNotExist(err) {
			t.Fatalf("explicit Task was executed on the host: %v", err)
		}
	})
	run := exec.Command("bash", "-c", setup+`printf '%s\n' "$TASK_BIN"`)
	run.Env = taskResolutionEnv(bin)
	if tc.source == "explicit" || tc.source == "missing" {
		run.Env = append(run.Env, "GOLEM_TASK_BIN="+candidate)
	}
	out, err := run.CombinedOutput()
	if tc.wantFailure {
		if err == nil || !strings.Contains(string(out), "error: no standalone Task binary") {
			t.Fatalf("expected explicit missing Task failure; err=%v\n%s", err, out)
		}
		return
	}
	if err != nil {
		t.Fatalf("Task resolution failed: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != candidate {
		t.Errorf("resolved Task = %q, want %q", out, candidate)
	}
}

func taskResolutionEnv(bin string) []string {
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, "GOLEM_TASK_BIN=")
	})
	return append(env, "PATH="+bin)
}

func TestLocalIntegrationInvalidExplicitTaskDoesNotFallBack(t *testing.T) {
	setup, _, found := strings.Cut(jqContainerCommands(t)["task"], `JQ_DIR="`)
	if !found {
		t.Fatal("local container task has no tool setup boundary")
	}
	bin, fallback := standaloneTaskFixture(t, "aqua", "#!/bin/sh\nexit 0\n")
	nonExecutable := filepath.Join(t.TempDir(), "task")
	writeFile(t, nonExecutable, "#!/bin/sh\nexit 0\n")
	for _, tc := range []struct {
		name, path string
	}{
		{"empty", ""},
		{"relative", "task"},
		{"missing", filepath.Join(t.TempDir(), "absent-task")},
		{"directory", filepath.Dir(fallback)},
		{"not executable", nonExecutable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := exec.Command("bash", "-c", setup+`printf '%s\n' "$TASK_BIN"`)
			run.Env = append(taskResolutionEnv(bin), "GOLEM_TASK_BIN="+tc.path)
			out, err := run.CombinedOutput()
			if err == nil || !strings.Contains(string(out), "GOLEM_TASK_BIN must name an absolute regular executable file; no fallback") {
				t.Fatalf("invalid explicit Task did not fail closed: %v\n%s", err, out)
			}
		})
	}
}

func standaloneTaskFixture(t *testing.T, source, body string) (bin, candidate string) {
	t.Helper()
	root := t.TempDir()
	bin = filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	env, err := exec.LookPath("env")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(env, filepath.Join(bin, "env")); err != nil {
		t.Fatal(err)
	}
	candidate = filepath.Join(root, "real-task")
	if source == "path" {
		candidate = filepath.Join(bin, "task")
	}
	if body != "" {
		writeJQFixtureExecutable(t, candidate, strings.ReplaceAll(body, "@HOST_MARKER@", filepath.Join(bin, "host-executed")))
	}
	if source == "aqua" {
		writeJQFixtureExecutable(t, filepath.Join(bin, "aqua"),
			fmt.Sprintf("#!/bin/sh\n[ \"$*\" = 'which task' ] || exit 1\nprintf '%%s\\n' '%s'\n", candidate))
		writeJQFixtureExecutable(t, filepath.Join(bin, "task"), "#!/bin/sh\nexec aqua \"$@\"\n")
	}
	return bin, candidate
}

func TestLocalIntegrationMountsAndRequiresTask(t *testing.T) {
	command := jqContainerCommands(t)["task"]
	for _, want := range []string{
		`TASK_BIN="$(resolve_task)"`,
		`env -i PATH= "$candidate" --version`,
		`--mount "type=bind,src=$TASK_BIN,dst=/usr/local/bin/task,readonly"`,
		`/usr/bin/env -i PATH= /usr/local/bin/task --version || {`,
		`error: mounted Task cannot run in the hardened Go image`,
	} {
		if !strings.Contains(command, want) {
			t.Errorf("local integration container no longer requires %q", want)
		}
	}
	_, shell, found := strings.Cut(command, "-c '")
	if !found {
		t.Fatal("local integration has no container shell command")
	}
	shell = strings.TrimSuffix(strings.TrimSpace(shell), "'")
	for _, tc := range []struct {
		name, task string
		wantRun    bool
	}{
		{"working Task", "#!/bin/sh\n[ \"$*\" = '--version' ]\n", true},
		{"incompatible Task", "#!/bin/sh\nexit 126\n", false},
		{"Aqua proxy", "#!/bin/sh\nexec aqua \"$@\"\n", false},
		{"missing Task", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertContainerTaskGate(t, shell, tc.task, tc.wantRun)
		})
	}
}

func assertContainerTaskGate(t *testing.T, shell, task string, wantRun bool) {
	t.Helper()
	dir := t.TempDir()
	if task != "" {
		writeJQFixtureExecutable(t, filepath.Join(dir, "task"), task)
	}
	pin := manifestPin(t, "jqlang/jq")
	writeJQFixtureExecutable(t, filepath.Join(dir, "jq"), "#!/bin/sh\nprintf '%s\\n' '"+pin+"'\n")
	writeJQFixtureExecutable(t, filepath.Join(dir, "go"), "#!/bin/sh\n: > \"$TEST_MARKER\"\n")
	// The proxy would succeed with the container's ambient PATH. Its rejection
	// must come from the isolated probe, not just from Aqua being absent.
	writeJQFixtureExecutable(t, filepath.Join(dir, "aqua"), "#!/bin/sh\nexit 0\n")
	marker := filepath.Join(dir, "tests-ran")
	command := exec.Command("bash", "-c", strings.ReplaceAll(shell, "/usr/local/bin", dir))
	command.Env = append(os.Environ(), "PATH="+dir, "GOLEM_JQ_VERSION="+pin, "TEST_MARKER="+marker)
	out, err := command.CombinedOutput()
	if (err == nil) != wantRun {
		t.Fatalf("container failure=%v, want tests running=%v\n%s", err, wantRun, out)
	}
	if !wantRun && !strings.Contains(string(out), "error: mounted Task cannot run") {
		t.Fatalf("container did not explain the Task failure:\n%s", out)
	}
	_, statErr := os.Stat(marker)
	if wantRun && statErr != nil {
		t.Fatalf("tests did not run with working Task: %v", statErr)
	}
	if !wantRun && !os.IsNotExist(statErr) {
		t.Fatalf("tests ran without working Task: %v", statErr)
	}
}
