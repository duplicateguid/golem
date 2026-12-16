package eject

import (
	"errors"
	"strings"
	"testing"
)

// ejectSection ejects a single managed-section unit with the given flags and
// confirm hook. Name != SourceFile ("taskfile.yml") makes it a section unit.
func ejectSection(repoRoot, name, seed string, force, yes bool, confirm func([]string) bool) (*Result, error) {
	return EjectUnit(UnitOptions{
		RepoRoot:   repoRoot,
		Name:       name,
		Seed:       []byte(seed),
		SourceFile: "taskfile.yml",
		Force:      force,
		AssumeYes:  yes,
		Confirm:    confirm,
	})
}

const conflictRoot = `version: "3"

tasks:
  build-projects:
    desc: root customized
    cmds:
      - echo root
`

const conflictSibling = `version: "3"

tasks:
  build-projects:
    desc: sibling customized
    cmds:
      - echo sibling
`

// TestEjectUnit_Conflict covers the collision / --force / --yes / confirm policy
// for a section unit across each state × flag combination.
func TestEjectUnit_Conflict(t *testing.T) {
	const seed = "desc: fresh default\ncmds:\n  - echo fresh"

	confirmYes := func([]string) bool { return true }
	confirmNo := func([]string) bool { return false }

	cases := []struct {
		name        string
		root        string
		sibling     string
		force       bool
		yes         bool
		confirm     func([]string) bool
		confirmNil  bool
		wantErr     any // nil, *CollisionError or *ConfirmationError
		wantAction  Action
		wantConfirm bool // confirm must have been invoked
		sibHas      []string
		sibNot      []string
		rootNot     []string
	}{
		{
			name:    "collision without force aborts writing nothing",
			root:    conflictRoot,
			sibling: conflictSibling,
			wantErr: &CollisionError{},
			sibHas:  []string{"sibling customized"},
			sibNot:  []string{"fresh default"},
		},
		{
			name:        "collision with force and confirm reseeds",
			root:        conflictRoot,
			sibling:     conflictSibling,
			force:       true,
			confirm:     confirmYes,
			wantAction:  ActionReseeded,
			wantConfirm: true,
			sibHas:      []string{"fresh default", "gol eject task"},
			sibNot:      []string{"sibling customized", "root customized"},
			rootNot:     []string{"build-projects:"},
		},
		{
			name:       "collision with force and --yes skips confirm",
			root:       conflictRoot,
			sibling:    conflictSibling,
			force:      true,
			yes:        true,
			confirm:    confirmNo, // would decline, but --yes bypasses it
			wantAction: ActionReseeded,
			sibHas:     []string{"fresh default"},
			sibNot:     []string{"sibling customized"},
			rootNot:    []string{"build-projects:"},
		},
		{
			name:        "collision with force and declined confirm aborts",
			root:        conflictRoot,
			sibling:     conflictSibling,
			force:       true,
			confirm:     confirmNo,
			wantErr:     &ConfirmationError{},
			wantConfirm: true,
			sibHas:      []string{"sibling customized"},
			sibNot:      []string{"fresh default"},
		},
		{
			name:       "force with nil confirm fails closed (no TTY)",
			root:       conflictRoot,
			sibling:    conflictSibling,
			force:      true,
			confirmNil: true,
			wantErr:    &ConfirmationError{},
			sibHas:     []string{"sibling customized"},
			sibNot:     []string{"fresh default"},
		},
		{
			name:       "migrated customized with force and --yes reseeds",
			sibling:    conflictSibling,
			force:      true,
			yes:        true,
			wantAction: ActionReseeded,
			sibHas:     []string{"fresh default"},
			sibNot:     []string{"sibling customized"},
		},
		{
			name:       "absent with force seeds without confirm",
			force:      true,
			confirm:    confirmNo, // must not be consulted for a non-destructive seed
			wantAction: ActionSeeded,
			sibHas:     []string{"fresh default"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.root != "" {
				writeFile(t, dir, "taskfile.yml", tc.root)
			}
			if tc.sibling != "" {
				writeFile(t, dir, DefaultSiblingFile, tc.sibling)
			}

			var confirmCalled bool
			var confirm func([]string) bool
			if !tc.confirmNil {
				confirm = func(tasks []string) bool {
					confirmCalled = true
					if tc.confirm != nil {
						return tc.confirm(tasks)
					}
					return false
				}
			}

			res, err := ejectSection(dir, "build-projects", seed, tc.force, tc.yes, confirm)

			assertConflictErr(t, tc.wantErr, err)
			if tc.wantErr == nil {
				if res.Tasks[0].Action != tc.wantAction {
					t.Fatalf("action = %v, want %v", res.Tasks[0].Action, tc.wantAction)
				}
			}
			if tc.wantConfirm && !confirmCalled {
				t.Error("confirm was expected to be invoked but was not")
			}

			assertContains(t, readFile(t, dir, DefaultSiblingFile), tc.sibHas, tc.sibNot)
			if tc.root != "" {
				root := readFile(t, dir, "taskfile.yml")
				assertContains(t, root, nil, tc.rootNot)
			}
		})
	}
}

// assertConflictErr asserts err matches the expected error type (nil, a
// *CollisionError or a *ConfirmationError).
func assertConflictErr(t *testing.T, want any, err error) {
	t.Helper()
	switch want.(type) {
	case nil:
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	case *CollisionError:
		var ce *CollisionError
		if !errors.As(err, &ce) {
			t.Fatalf("error = %v, want *CollisionError", err)
		}
	case *ConfirmationError:
		var ce *ConfirmationError
		if !errors.As(err, &ce) {
			t.Fatalf("error = %v, want *ConfirmationError", err)
		}
	default:
		t.Fatalf("unhandled want error type %T", want)
	}
}

// assertContains checks that content contains every has substring and none of
// the not substrings.
func assertContains(t *testing.T, content string, has, not []string) {
	t.Helper()
	for _, want := range has {
		if !strings.Contains(content, want) {
			t.Errorf("content missing %q\n---\n%s", want, content)
		}
	}
	for _, notWant := range not {
		if strings.Contains(content, notWant) {
			t.Errorf("content should not contain %q\n---\n%s", notWant, content)
		}
	}
}

// TestEjectUnit_ForcePristineSkipsConfirm verifies that force-re-seeding a
// pristine managed task (already byte-identical to the seed) is non-destructive
// and never prompts.
func TestEjectUnit_ForcePristineSkipsConfirm(t *testing.T) {
	const seed = "desc: fresh default\ncmds:\n  - echo fresh"
	dir := t.TempDir()

	// Seed it once (absent → seeded), leaving a pristine managed copy.
	if _, err := ejectSection(dir, "build-projects", seed, false, false, nil); err != nil {
		t.Fatalf("initial seed: %v", err)
	}

	confirm := func([]string) bool {
		t.Fatal("confirm must not be called for a pristine re-seed")
		return false
	}
	res, err := ejectSection(dir, "build-projects", seed, true, false, confirm)
	if err != nil {
		t.Fatalf("force re-seed pristine: %v", err)
	}
	if res.Tasks[0].Action != ActionReseeded {
		t.Fatalf("action = %v, want re-seeded", res.Tasks[0].Action)
	}
}
