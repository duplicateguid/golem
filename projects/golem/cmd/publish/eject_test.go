package publish

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// saveEjectVars snapshots the per-command plan flag structs and the task-runner
// stub so tests can mutate them freely; it restores them on cleanup.
func saveEjectVars(t *testing.T) {
	t.Helper()
	pub, img := publishEjectFlags, imagesEjectFlags
	rt := runTaskFn
	t.Cleanup(func() {
		publishEjectFlags, imagesEjectFlags = pub, img
		runTaskFn = rt
	})
}

// captureStdout redirects os.Stdout for the duration of fn and returns whatever
// was written. The publish command prints via fmt.Printf (os.Stdout).
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()
	fn()
	_ = w.Close()
	os.Stdout = orig
	return <-done
}

// setupPublishRepo creates a minimal golem repo (version.yaml + optional
// taskfile.yml) in a temp dir and chdirs into it for the test.
func setupPublishRepo(t *testing.T, taskfile string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "version.yaml"), []byte("major: 1\nminor: 0\npatch: 0\n"), 0644); err != nil {
		t.Fatalf("writing version.yaml: %v", err)
	}
	if taskfile != "" {
		if err := os.WriteFile(filepath.Join(dir, "taskfile.yml"), []byte(taskfile), 0644); err != nil {
			t.Fatalf("writing taskfile.yml: %v", err)
		}
	}
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	return dir
}

// pipelineDeps returns Deps whose ResolveVersion succeeds, for exercising the
// full publish pipeline.
func pipelineDeps() Deps {
	return Deps{
		ResolveVersion: func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "1.0.0", BaseVersion: "1.0.0", IsRelease: true}, nil
		},
		Verbose: func() bool { return false },
	}
}

// emptyTaskfile is a minimal root taskfile with no owned tasks.
const emptyTaskfile = "version: \"3\"\n\ntasks: {}\n"

// publishImagesTaskfile is a root taskfile that defines the publish-images
// override task directly, so the resolver reports it as ejected.
const publishImagesTaskfile = "version: \"3\"\n\ntasks:\n  publish-images:\n    cmds:\n      - echo ejected\n"

// TestPlanFlagsRegistered asserts every publish command exposes the plan flags
// and that the removed inline eject flags are gone (--dry-run is reserved on
// `images` for its floating-tag preview, so it is checked only on the root).
func TestPlanFlagsRegistered(t *testing.T) {
	cmd := newTestCmd()

	if cmd.Flags().Lookup("plan") == nil {
		t.Error("publish missing --plan flag")
	}
	if cmd.Flags().Lookup("dry-run") == nil {
		t.Error("publish missing --dry-run alias")
	}
	for _, name := range []string{"eject", "force", "yes"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Errorf("publish still registers removed flag --%s", name)
		}
	}

	for _, sub := range []string{"images"} {
		s := findSubcommand(cmd, sub)
		if s == nil {
			t.Fatalf("sub-command %q not found", sub)
		}
		if s.Flags().Lookup("plan") == nil {
			t.Errorf("%s missing --plan flag", sub)
		}
		for _, name := range []string{"eject", "force", "yes"} {
			if s.Flags().Lookup(name) != nil {
				t.Errorf("%s still registers removed flag --%s", sub, name)
			}
		}
	}
}

// TestPublishRun_BuiltinWhenNotEjected asserts the resolver routing is
// transparent when nothing is ejected: the built-in path runs.
func TestPublishRun_BuiltinWhenNotEjected(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)
	saveEjectVars(t)

	setupPublishRepo(t, emptyTaskfile)

	pushCalled := false
	osExitFn = func(int) {}
	pushAllFn = func(string, string, string, string, string, builder.PushOptions) error { pushCalled = true; return nil }
	runTaskFn = func(string, string, map[string]string) error {
		t.Error("runTaskFn should not run when no task is ejected")
		return nil
	}

	cmd := NewPublishCmd(pipelineDeps())
	publishRegistry = "reg.example.com"
	_ = captureStdout(t, func() { cmd.Run(cmd, nil) })

	if !pushCalled {
		t.Error("built-in PushAll did not run for a non-ejected repo")
	}
}

// TestPublishRun_OverrideTaskReplacesBuiltin asserts bare publish runs a
// publish-images override task instead of pushing images itself.
func TestPublishRun_OverrideTaskReplacesBuiltin(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)
	saveEjectVars(t)

	setupPublishRepo(t, publishImagesTaskfile)

	osExitFn = func(c int) { t.Errorf("unexpected exit %d", c) }
	pushAllFn = func(string, string, string, string, string, builder.PushOptions) error {
		t.Error("built-in PushAll must not run when publish-images is overridden")
		return nil
	}
	var ran []string
	runTaskFn = func(_, task string, _ map[string]string) error {
		ran = append(ran, task)
		return nil
	}

	cmd := NewPublishCmd(pipelineDeps())
	_ = captureStdout(t, func() { cmd.Run(cmd, nil) })

	if len(ran) != 1 || ran[0] != taskPublishImages {
		t.Errorf("overriding tasks run = %v, want [%s]", ran, taskPublishImages)
	}
}

// TestPublishPlan_LabelsBuiltinVsTask covers the --plan preview: the step is
// labelled built-in when nothing is ejected, and an overriding task is labelled
// `task` with its exact invocation. The plan executes nothing.
func TestPublishPlan_LabelsBuiltinVsTask(t *testing.T) {
	tests := []struct {
		name        string
		taskfile    string
		wantContain []string
		wantAbsent  []string
	}{
		{
			name:        "no override: built-in",
			taskfile:    emptyTaskfile,
			wantContain: []string{"Plan for: gol publish", "built-in"},
			wantAbsent:  []string{"task       →"},
		},
		{
			name:        "publish-images override labelled as task",
			taskfile:    publishImagesTaskfile,
			wantContain: []string{"task       → task publish-images"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveFnVars(t)
			savePublishVars(t)
			saveEjectVars(t)

			dir := setupPublishRepo(t, tt.taskfile)
			osExitFn = func(int) {}

			cmd := NewPublishCmd(pipelineDeps())
			publishEjectFlags.Plan = true
			out := captureStdout(t, func() { cmd.Run(cmd, nil) })

			for _, want := range tt.wantContain {
				if !strings.Contains(out, want) {
					t.Errorf("plan output missing %q in:\n%s", want, out)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(out, absent) {
					t.Errorf("plan output unexpectedly contains %q in:\n%s", absent, out)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "golem-publish-tasks.yaml")); err == nil {
				t.Error("plan wrote golem-publish-tasks.yaml; want no filesystem changes")
			}
		})
	}
}

// TestPublishImagesPlan_Scoping asserts `gol publish images --plan` previews
// only the publish-images step.
func TestPublishImagesPlan_Scoping(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)
	saveEjectVars(t)

	setupPublishRepo(t, emptyTaskfile)
	osExitFn = func(int) {}

	cmd := NewPublishCmd(pipelineDeps())
	images := findSubcommand(cmd, "images")
	if images == nil {
		t.Fatal("images sub-command not found")
	}
	imagesEjectFlags.Plan = true
	out := captureStdout(t, func() { images.Run(images, nil) })

	if !strings.Contains(out, "publish-images") && !strings.Contains(out, "Publish images") {
		t.Errorf("images --plan should preview the publish-images step:\n%s", out)
	}
}

// TestRemovedEjectFlags_ErrorCleanly asserts the inline --eject/--force/--yes
// removed flags are not silently accepted: invoking the command with any
// of them fails cleanly with an "unknown flag" error (and never runs the
// pipeline). The registration-level checks assert the flags are absent; this
// asserts the resulting behaviour on the actual command.
func TestRemovedEjectFlags_ErrorCleanly(t *testing.T) {
	for _, flag := range []string{"--eject", "--force", "--yes"} {
		t.Run(flag, func(t *testing.T) {
			cmd := newTestCmd()
			cmd.SetArgs([]string{flag})
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true

			err := cmd.Execute()
			if err == nil {
				t.Fatalf("%s: expected an unknown-flag error, got nil", flag)
			}
			if !strings.Contains(err.Error(), "unknown flag") {
				t.Errorf("%s: error = %q, want it to mention \"unknown flag\"", flag, err.Error())
			}
		})
	}
}
