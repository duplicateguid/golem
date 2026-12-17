//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// integration:run takes its engine flags from container-run-args.sh and makes
// (and later removes) its bind-mount points with integration-mount-points.sh.
// These tests run both scripts against fakes, and check that the taskfile
// still calls them, so a regression in either fails here rather than on a
// developer's Podman host or in the next `task bootstrap`.

const (
	runArgsScript    = "container-run-args.sh"
	mountPointScript = "integration-mount-points.sh"
	keepIDFlag       = "--userns=keep-id"
	pidsLimitFlag    = "--pids-limit=-1"
	binDirName       = ".bin"
	repoDirName      = ".repo"
	binMountName     = "gol"
)

type engineCase struct {
	name       string
	version    string // `docker --version` output; empty means no docker on PATH
	rootless   string // `docker info` Rootless answer
	wantKeepID bool
	wantNoInfo bool // Docker must not be asked `docker info`
}

func TestContainerRunArgsDetectsEngine(t *testing.T) {
	cases := []engineCase{
		{name: "podman behind a docker symlink", version: "docker version 6.2.1", rootless: "true", wantKeepID: true},
		{name: "podman by its own name", version: "podman version 6.2.1", rootless: "true", wantKeepID: true},
		{name: "rootful podman", version: "docker version 6.2.1", rootless: "false"},
		{name: "docker", version: "Docker version 28.1.1, build 4eba377", rootless: "true", wantNoInfo: true},
		{name: "no engine"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runEngineCase(t, tc) })
	}
}

func runEngineCase(t *testing.T, tc engineCase) {
	script := guardScript(t, runArgsScript)
	binDir := t.TempDir()
	infoLog := filepath.Join(t.TempDir(), "info-called")
	// "no engine" is a docker that is not found: the host's own docker may
	// sit in /usr/bin, so a missing fake would not model it.
	fake := "#!/bin/sh\nexit 127\n"
	if tc.version != "" {
		fake = "#!/bin/sh\n" +
			"case \"$1\" in\n" +
			"  --version) echo '" + tc.version + "' ;;\n" +
			"  info) : > '" + infoLog + "'; echo '" + tc.rootless + "' ;;\n" +
			"  *) exit 1 ;;\n" +
			"esac\n"
	}
	if err := os.WriteFile(filepath.Join(binDir, "docker"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", script, t.TempDir())
	cmd.Env = append(os.Environ(), "PATH="+binDir+":/usr/bin:/bin")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s failed: %v", runArgsScript, err)
	}
	args := string(out)
	if !strings.Contains(args, pidsLimitFlag) {
		t.Errorf("args %q lack %s", args, pidsLimitFlag)
	}
	if got := strings.Contains(args, keepIDFlag); got != tc.wantKeepID {
		t.Errorf("args %q: %s present = %v, want %v", args, keepIDFlag, got, tc.wantKeepID)
	}
	if _, statErr := os.Stat(infoLog); tc.wantNoInfo && statErr == nil {
		t.Error("Docker was asked `docker info`; only non-Docker engines should be")
	}
}

func runMountPoints(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command("bash", append([]string{guardScript(t, mountPointScript)}, args...)...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", mountPointScript, args, err, out)
	}
	return string(out)
}

func TestMountPointsRemovesOnlyWhatItCreated(t *testing.T) {
	project := t.TempDir()
	created := runMountPoints(t, "", "create", project)
	for _, rel := range []string{binDirName, repoDirName, filepath.Join(binDirName, binMountName)} {
		if !strings.Contains(created, filepath.Join(project, rel)) {
			t.Errorf("create did not report %s: %q", rel, created)
		}
	}
	runMountPoints(t, created, "remove")
	entries, err := os.ReadDir(project)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("remove left %d entries behind in the project", len(entries))
	}
}

func TestMountPointsKeepsWhatExistedBefore(t *testing.T) {
	project := t.TempDir()
	keep := filepath.Join(project, binDirName, "keep")
	if err := os.MkdirAll(filepath.Dir(keep), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	created := runMountPoints(t, "", "create", project)
	if strings.Contains(created, filepath.Join(project, binDirName)+"\n") {
		t.Errorf("create reported the pre-existing %s: %q", binDirName, created)
	}
	runMountPoints(t, created, "remove")
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("pre-existing file was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(project, repoDirName)); !os.IsNotExist(err) {
		t.Errorf("created %s was not removed: %v", repoDirName, err)
	}
}

func TestMountPointsKeepsWhatWasFilledIn(t *testing.T) {
	project := t.TempDir()
	created := runMountPoints(t, "", "create", project)
	written := filepath.Join(project, binDirName, binMountName)
	if err := os.WriteFile(written, []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	runMountPoints(t, created, "remove")
	if _, err := os.Stat(written); err != nil {
		t.Errorf("a mount point that gained content was removed: %v", err)
	}
}

// Empty mount points look exactly like the ones create makes, so only create's
// report keeps remove away from the ones that were already there.
func TestMountPointsKeepsEmptyOnesThatExistedBefore(t *testing.T) {
	cases := []struct {
		name    string
		makeGol func(gol, target string) error
	}{
		{name: "empty file", makeGol: func(gol, _ string) error { return os.WriteFile(gol, nil, 0o644) }},
		{name: "symlink to an empty file", makeGol: symlinkToEmptyFile},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project := t.TempDir()
			gol := filepath.Join(project, binDirName, binMountName)
			repo := filepath.Join(project, repoDirName)
			for _, dir := range []string{filepath.Dir(gol), repo} {
				if err := os.Mkdir(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := tc.makeGol(gol, filepath.Join(t.TempDir(), "target")); err != nil {
				t.Fatal(err)
			}
			created := runMountPoints(t, "", "create", project)
			if created != "" {
				t.Errorf("create reported what already existed: %q", created)
			}
			runMountPoints(t, created, "remove")
			assertExist(t, gol, repo)
		})
	}
}

// A symlink that took the place of a created mount point is not what create
// made, even when it leads to an empty file.
func TestMountPointsKeepsASymlinkThatReplacedOne(t *testing.T) {
	project := t.TempDir()
	created := runMountPoints(t, "", "create", project)
	gol := filepath.Join(project, binDirName, binMountName)
	if err := os.Remove(gol); err != nil {
		t.Fatal(err)
	}
	if err := symlinkToEmptyFile(gol, filepath.Join(t.TempDir(), "target")); err != nil {
		t.Fatal(err)
	}
	runMountPoints(t, created, "remove")
	assertExist(t, gol)
}

func symlinkToEmptyFile(link, target string) error {
	if err := os.WriteFile(target, nil, 0o644); err != nil {
		return err
	}
	return os.Symlink(target, link)
}

// assertExist checks each path is still there, without following symlinks.
func assertExist(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("%s was removed: %v", path, err)
		}
	}
}

// mountPointsCreated returns what create makes in an empty project, as
// slash-separated paths relative to it.
func mountPointsCreated(t *testing.T) map[string]bool {
	t.Helper()
	project := t.TempDir()
	created := map[string]bool{}
	for _, path := range strings.Fields(runMountPoints(t, "", "create", project)) {
		rel, err := filepath.Rel(project, path)
		if err != nil {
			t.Fatal(err)
		}
		created[filepath.ToSlash(rel)] = true
	}
	return created
}

// nestedMountTarget matches a mount target below the projects/golem mount at /app.
var nestedMountTarget = regexp.MustCompile(`\b(?:dst|target|destination)=/app/([^,"\s]+)`)

// assertNestedMountsCreated checks every mount point nested under /app in one
// container command is one the helper creates.
func assertNestedMountsCreated(t *testing.T, i int, cmd string, created map[string]bool) {
	t.Helper()
	targets := nestedMountTarget.FindAllStringSubmatch(cmd, -1)
	if len(targets) == 0 {
		t.Errorf("integration:run command %d has no mount under /app to check", i)
	}
	for _, m := range targets {
		if !created[m[1]] {
			t.Errorf("integration:run command %d mounts /app/%s, which %s does not create", i, m[1], mountPointScript)
		}
	}
}

// TestIntegrationRunUsesGuardedScripts fails if integration:run stops taking
// its engine flags from container-run-args.sh or stops removing the mount
// points it creates, or mounts over one the helper does not create.
func TestIntegrationRunUsesGuardedScripts(t *testing.T) {
	var taskfile struct {
		Tasks map[string]struct {
			Vars map[string]struct {
				Sh string
			}
			Cmds []struct {
				Cmd string
			}
		}
	}
	path := filepath.Join(repoRootForGuards(t), "tasks", "integration.yml")
	if err := yaml.Unmarshal([]byte(readFile(t, path)), &taskfile); err != nil {
		t.Fatal(err)
	}
	run := taskfile.Tasks["run"]
	if !strings.Contains(run.Vars["HOST_RUN_ARGS"].Sh, runArgsScript) {
		t.Errorf("HOST_RUN_ARGS no longer comes from %s", runArgsScript)
	}
	var dockerRuns []string
	for _, c := range run.Cmds {
		if strings.Contains(c.Cmd, "docker run") {
			dockerRuns = append(dockerRuns, c.Cmd)
		}
	}
	if len(dockerRuns) == 0 {
		t.Fatal("integration:run has no container command")
	}
	created := mountPointsCreated(t)
	for i, cmd := range dockerRuns {
		assertMountPointsCleanedUp(t, i, cmd)
		assertNestedMountsCreated(t, i, cmd, created)
	}
}

// assertMountPointsCleanedUp checks one container command creates its mount
// points through the helper and removes them from an EXIT trap set before.
func assertMountPointsCleanedUp(t *testing.T, i int, cmd string) {
	t.Helper()
	ordered := []string{
		`MOUNT_POINTS="{{.ROOT_DIR}}/.github/scripts/` + mountPointScript + `"`,
		`| bash "$MOUNT_POINTS" remove`,
		"trap cleanup EXIT",
		`CREATED="$(bash "$MOUNT_POINTS" create`,
		"docker run",
	}
	last := -1
	for _, want := range ordered {
		at := strings.Index(cmd, want)
		if at < 0 {
			t.Errorf("integration:run command %d lacks %q", i, want)
			continue
		}
		if at < last {
			t.Errorf("integration:run command %d: %q is out of order", i, want)
		}
		last = at
	}
	if strings.Contains(cmd, "mkdir -p \"{{.ROOT_DIR}}/projects/golem/"+binDirName) {
		t.Errorf("integration:run command %d creates mount points outside the helper", i)
	}
}
