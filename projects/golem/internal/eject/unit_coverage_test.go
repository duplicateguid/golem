package eject

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestSeedTasksFor_ManagedSectionError covers the buildValueNode failure branch
// in seedTasksFor for a managed-section unit (Name != SourceFile).
func TestSeedTasksFor_ManagedSectionError(t *testing.T) {
	tasks, err := seedTasksFor(UnitOptions{Name: "build", SourceFile: "taskfile.yml", Seed: []byte("a: : :\n\t- x")})
	if err == nil {
		t.Fatalf("expected error, got tasks %+v", tasks)
	}
	if tasks != nil {
		t.Errorf("expected nil tasks on error, got %+v", tasks)
	}
	if !strings.Contains(err.Error(), "parsing seed YAML") {
		t.Errorf("error %q missing 'parsing seed YAML'", err.Error())
	}
}

// TestWholeFileSeedTasks covers the parse-error branch, the no-tasks-key branch
// (returns nil), and a successful fan-out that preserves file order.
func TestWholeFileSeedTasks(t *testing.T) {
	t.Run("parse error", func(t *testing.T) {
		out, err := wholeFileSeedTasks([]byte("a: : :\n"))
		if err == nil {
			t.Fatalf("expected parse error, got %+v", out)
		}
		if !strings.Contains(err.Error(), "unexpected YAML structure") && !strings.Contains(err.Error(), "parsing") {
			t.Errorf("unexpected error text: %q", err.Error())
		}
	})

	t.Run("no tasks key", func(t *testing.T) {
		out, err := wholeFileSeedTasks([]byte("version: \"3\"\n"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(out) != 0 {
			t.Errorf("expected no seed tasks, got %+v", out)
		}
	})

	t.Run("fans out in order", func(t *testing.T) {
		seed := "version: \"3\"\ntasks:\n  build:\n    cmds: [echo b]\n  test:\n    cmds: [echo t]\n"
		out, err := wholeFileSeedTasks([]byte(seed))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(out) != 2 {
			t.Fatalf("got %d seed tasks, want 2", len(out))
		}
		if out[0].name != "build" || out[1].name != "test" {
			t.Errorf("names/order = %q,%q, want build,test", out[0].name, out[1].name)
		}
		if out[0].body == nil || out[0].body.Kind != yaml.MappingNode {
			t.Errorf("build body = %+v, want a mapping node", out[0].body)
		}
	})
}

// TestEjectTask_DefensiveStates covers the defensive StateCollision and default
// switch arms of ejectTask, which are unreachable through the guarded public
// path but must degrade to a no-op skip without mutating either mapping.
func TestEjectTask_DefensiveStates(t *testing.T) {
	cases := []struct {
		name  string
		state TaskState
	}{
		{"collision", StateCollision},
		{"unknown", TaskState(99)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &unitRun{rootTasks: mapping(), sibTasks: mapping()}
			st := seedTask{name: "build", body: scalar("desc: x")}

			action := r.ejectTask(st, tc.state)

			if action != ActionSkipped {
				t.Errorf("action = %v, want ActionSkipped", action)
			}
			// A defensive skip is only correct if it changes nothing.
			if r.sibDirty || r.rootDirty {
				t.Error("defensive skip must not mark anything dirty")
			}
			if len(r.sibTasks.Content) != 0 {
				t.Error("defensive skip must not write into the sibling")
			}
			if len(r.rootTasks.Content) != 0 {
				t.Error("defensive skip must not write into the root")
			}
		})
	}
}

// TestEjectUnit_PersistError covers the persist() write-failure branch of
// EjectUnit by directing the managed sibling under a regular file (ENOTDIR),
// which fails at the atomic write after classification succeeds.
func TestEjectUnit_PersistError(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "blocker", "x")

	res, err := EjectUnit(UnitOptions{
		RepoRoot:    dir,
		Name:        "build",
		SourceFile:  "taskfile.yml",
		Seed:        []byte("cmds: [echo build]\n"),
		SiblingFile: "blocker/sub.yaml",
		IncludeKey:  "golem-build",
	})
	if err == nil {
		t.Fatalf("expected persist error, got result %+v", res)
	}
	if res != nil {
		t.Errorf("expected nil result on persist error, got %+v", res)
	}
	if !strings.Contains(err.Error(), "creating temp file") {
		t.Errorf("error %q missing 'creating temp file'", err.Error())
	}
}
