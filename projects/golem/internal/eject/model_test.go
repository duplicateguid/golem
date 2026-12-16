package eject

import (
	"strings"
	"testing"
)

func TestTaskStateString(t *testing.T) {
	cases := map[TaskState]string{
		StateAbsent:    "absent",
		StateRootOnly:  "root-only",
		StateMigrated:  "migrated",
		StateCollision: "collision",
		TaskState(99):  "unknown",
	}
	for s, want := range cases {
		if got := s.String(); got != want {
			t.Errorf("TaskState(%d).String() = %q, want %q", s, got, want)
		}
	}
}

func TestActionString(t *testing.T) {
	cases := map[Action]string{
		ActionSkipped:  "skipped",
		ActionSeeded:   "seeded",
		ActionMigrated: "moved",
		ActionReseeded: "re-seeded",
		Action(99):     "unknown",
	}
	for a, want := range cases {
		if got := a.String(); got != want {
			t.Errorf("Action(%d).String() = %q, want %q", a, got, want)
		}
	}
}

func TestErrorMessages(t *testing.T) {
	ce := &CollisionError{Tasks: []string{"build-images"}}
	if !strings.Contains(ce.Error(), "build-images") || !strings.Contains(ce.Error(), "--force") {
		t.Errorf("CollisionError message = %q", ce.Error())
	}
	cf := &ConfirmationError{Tasks: []string{"install-charts"}}
	if !strings.Contains(cf.Error(), "install-charts") || !strings.Contains(cf.Error(), "--yes") {
		t.Errorf("ConfirmationError message = %q", cf.Error())
	}
}
