//go:build integration && linux

package integration

// The install and uninstall tasks in tasks/go.yml must put the completion file
// where golem itself says it belongs, never in a legacy directory. These run
// the real tasks under a temporary HOME with a stand-in binary whose unique
// name keeps the tasks away from any installed golem.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	guardBinary      = "golemguard"
	completionHeader = "# bash completion V2 for " + guardBinary
	bashrcName       = ".bashrc"

	fakeGolemScript = `#!/bin/sh
case "$*" in
  "completion bash --print-path") printf '%s\n' "$GUARD_COMPLETION_PATH" ;;
  "completion bash") echo "` + completionHeader + `" ;;
  *) exit 1 ;;
esac
`
)

// installFixture is a temporary HOME with the stand-in binary ready to install.
type installFixture struct {
	home, installDir, taskfile string
	env                        []string
}

func newInstallFixture(t *testing.T, configured string) installFixture {
	t.Helper()
	if _, err := exec.LookPath("task"); err != nil {
		t.Skip("task is not installed")
	}
	root := t.TempDir()
	f := installFixture{
		home:       filepath.Join(root, "home"),
		installDir: filepath.Join(root, "bin"),
		taskfile:   filepath.Join(root, "Taskfile.yml"),
	}
	artifacts := filepath.Join(root, "artifacts")
	stubs := filepath.Join(root, "stubs")
	for _, dir := range []string{f.home, artifacts, stubs} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeExecutable(t, filepath.Join(artifacts, guardBinary), fakeGolemScript)
	writeExecutable(t, filepath.Join(stubs, "sudo"), "#!/bin/sh\nexit 97\n")
	writeFile(t, filepath.Join(f.home, bashrcName), "")
	writeFile(t, f.taskfile, `version: "3"
vars:
  IS_CI: "false"
  GO_BINARY_NAME: `+guardBinary+`
  GO_ARTIFACT_DIR: `+artifacts+`
includes:
  go: `+filepath.Join(repoRootForGuards(t), "tasks", "go.yml")+`
tasks:
  install: {cmds: [{task: "go:install", vars: {GO_INSTALL_NAME: "{{.GO_INSTALL_NAME}}"}}]}
  uninstall: {cmds: [{task: "go:uninstall"}]}
`)
	f.env = append(os.Environ(),
		"HOME="+f.home,
		// Only the environment can redirect the install: tasks/go.yml declares
		// GO_INSTALL_DIR itself, which overrides a var set in this Taskfile.
		"GO_INSTALL_DIR="+f.installDir,
		"PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GUARD_COMPLETION_PATH="+strings.ReplaceAll(configured, "@HOME@", f.home),
		"TASK_TEMP_DIR="+filepath.Join(root, "task-state"),
	)
	return f
}

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	writeFile(t, path, content)
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

func (f installFixture) task(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command("task", append([]string{"--taskfile", f.taskfile, "--dir", filepath.Dir(f.taskfile)}, args...)...)
	cmd.Env = f.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("task %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (f installFixture) bashrc(t *testing.T) string {
	t.Helper()
	return readFile(t, filepath.Join(f.home, bashrcName))
}

func TestInstallTaskWritesCompletionWhereGolemReports(t *testing.T) {
	const configured = "@HOME@/.config/golem/gol.completion"
	tests := []struct {
		name, configured, installName, want string
	}{
		{name: "default location", configured: configured, want: configured},
		{name: "custom file", configured: "@HOME@/my dir/comp.sh", want: "@HOME@/my dir/comp.sh"},
		{name: "second name gets its own file", configured: configured, installName: guardBinary + "-dev",
			want: "@HOME@/.config/golem/" + guardBinary + "-dev.completion"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newInstallFixture(t, tt.configured)
			args := []string{"install", "GO_INSTALL_NAME=" + tt.installName}
			f.task(t, args...)
			f.task(t, args...)

			installed := tt.installName
			if installed == "" {
				installed = guardBinary
			}
			if _, err := os.Stat(filepath.Join(f.installDir, installed)); err != nil {
				t.Errorf("binary was not installed into the fixture: %v", err)
			}
			want := strings.ReplaceAll(tt.want, "@HOME@", f.home)
			if got := readFile(t, want); strings.TrimSpace(got) != completionHeader {
				t.Errorf("%s = %q, want the completion script", want, got)
			}
			assertAbsent(t, filepath.Join(f.home, ".golem"), "install must not create a legacy dir")
			if got := f.bashrc(t); strings.Count(got, `source "`+want+`"`) != 1 {
				t.Errorf(".bashrc must source %s exactly once:\n%s", want, got)
			}
		})
	}
}

// A line already written in the "~/" or "$HOME/" form is left alone.
func TestInstallTaskKeepsAnEquivalentSourceLine(t *testing.T) {
	for _, home := range []string{"~", "$HOME", "${HOME}"} {
		line := "source " + home + "/.config/golem/custom.sh\n"
		f := newInstallFixture(t, "@HOME@/.config/golem/custom.sh")
		writeFile(t, filepath.Join(f.home, bashrcName), line)
		f.task(t, "install")
		if got := f.bashrc(t); got != line {
			t.Errorf(".bashrc = %q, want it unchanged (%q)", got, line)
		}
	}
}

func TestInstallTaskReplacesALegacySourceLine(t *testing.T) {
	f := newInstallFixture(t, "@HOME@/.config/golem/gol.completion")
	writeFile(t, filepath.Join(f.home, bashrcName),
		"alias a=b\n# Source "+guardBinary+" bash completion\n[ -f /etc/golem/"+guardBinary+".completion ] && source /etc/golem/"+guardBinary+".completion\n")
	f.task(t, "install")
	got := f.bashrc(t)
	if strings.Contains(got, "/etc/golem") || !strings.Contains(got, "alias a=b") ||
		!strings.Contains(got, "gol.completion") {
		t.Errorf(".bashrc not updated:\n%s", got)
	}
}

func TestUninstallTaskRemovesGeneratedCompletion(t *testing.T) {
	tests := []struct {
		name, content string
		removed       bool
	}{
		{name: "generated script", content: completionHeader + "\n", removed: true},
		{name: "some other file", content: "mine\n"},
		{name: "another program's script", content: "# bash completion V2 for other\n"},
		{name: "a longer name", content: completionHeader + "-extra\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newInstallFixture(t, "@HOME@/comp.sh")
			f.task(t, "install")
			binary := filepath.Join(f.installDir, guardBinary)
			if _, err := os.Stat(binary); err != nil {
				t.Fatalf("binary was not installed into the fixture: %v", err)
			}
			path := filepath.Join(f.home, "comp.sh")
			writeFile(t, path, tt.content)
			f.task(t, "uninstall")

			assertAbsent(t, binary, "uninstall removes the binary")
			if _, err := os.Stat(path); os.IsNotExist(err) != tt.removed {
				t.Errorf("%s removed = %v, want %v", path, os.IsNotExist(err), tt.removed)
			}
		})
	}
}

// The line sourcing a configured file whose name the task cannot guess goes
// too, however it spells HOME; other lines stay.
func TestUninstallTaskRemovesTheConfiguredSourceLine(t *testing.T) {
	const kept = "alias a=b\n"
	for _, home := range []string{"@HOME@", "~", "$HOME", "${HOME}"} {
		f := newInstallFixture(t, "@HOME@/custom.sh")
		f.task(t, "install")
		line := "source " + strings.ReplaceAll(home, "@HOME@", f.home) + "/custom.sh\n"
		writeFile(t, filepath.Join(f.home, bashrcName), kept+line)
		f.task(t, "uninstall")
		if got := f.bashrc(t); got != kept {
			t.Errorf(".bashrc = %q, want only %q", got, kept)
		}
	}
}
