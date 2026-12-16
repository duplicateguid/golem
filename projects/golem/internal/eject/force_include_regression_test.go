package eject

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Regression tests for two defects found while covering the unit-ownership
// engine. Both concern EjectUnit doing something irreversible or repo-breaking
// on a path the conflict policy was supposed to guard.

// rgWrite writes content to dir/name.
func rgWrite(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// rgSeed is the fresh rendered default for build-projects, and rgRootPristine
// is a root taskfile whose copy of that task is byte-identical to it.
const (
	rgSeed = "desc: fresh default\ncmds:\n  - echo fresh\n"

	rgRootPristine = "version: \"3\"\n\ntasks:\n  build-projects:\n" +
		"    desc: fresh default\n    cmds:\n      - echo fresh\n"

	rgRootCustom = "version: \"3\"\n\ntasks:\n  build-projects:\n" +
		"    desc: CUSTOM root\n    cmds:\n      - echo custom-root\n"

	rgSibCustom = "version: \"3\"\n\ntasks:\n  build-projects:\n" +
		"    desc: CUSTOM sibling\n    cmds:\n      - echo custom-sibling\n"

	rgSibPristine = "version: \"3\"\n\ntasks:\n  build-projects:\n" +
		"    desc: fresh default\n    cmds:\n      - echo fresh\n"
)

// TestEjectUnit_ForceConfirmsWhenAnyCopyIsCustomized pins the destructive-overwrite
// gate across BOTH files. A --force re-seed deletes the root copy and the sibling
// copy before writing the fresh default, so content is at risk whenever *either*
// differs from that default.
//
// The regression case is the third one. It is the exact state a repo lands in
// after a buggy `update workspace` — the pristine default re-seeded
// into the root while the user's migrated task sits in the sibling — and
// `eject --force` is the documented recovery for it. Checking only the root copy
// reads "pristine", skips the gate, and silently discards the user's sibling.
func TestEjectUnit_ForceConfirmsWhenAnyCopyIsCustomized(t *testing.T) {
	tests := []struct {
		name        string
		root        string
		sibling     string
		wantConfirm bool
	}{
		{
			name:        "both copies customized",
			root:        rgRootCustom,
			sibling:     rgSibCustom,
			wantConfirm: true,
		},
		{
			name:        "root customized, sibling pristine",
			root:        rgRootCustom,
			sibling:     rgSibPristine,
			wantConfirm: true,
		},
		{
			name:        "root pristine, sibling customized",
			root:        rgRootPristine,
			sibling:     rgSibCustom,
			wantConfirm: true,
		},
		{
			name:        "both copies pristine",
			root:        rgRootPristine,
			sibling:     rgSibPristine,
			wantConfirm: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			rgWrite(t, dir, "taskfile.yml", tt.root)
			rgWrite(t, dir, "golem-tasks.yaml", tt.sibling)

			var confirmed []string
			_, err := EjectUnit(UnitOptions{
				RepoRoot:   dir,
				Name:       "build-projects",
				Seed:       []byte(rgSeed),
				SourceFile: "taskfile.yml",
				Force:      true,
				Confirm: func(tasks []string) bool {
					confirmed = append([]string{}, tasks...)
					return false
				},
			})

			gotConfirm := len(confirmed) > 0
			if gotConfirm != tt.wantConfirm {
				t.Fatalf("Confirm called = %v, want %v (err=%v)", gotConfirm, tt.wantConfirm, err)
			}
			if !tt.wantConfirm {
				return
			}
			// Confirm returned false, so the run must abort writing nothing.
			var confErr *ConfirmationError
			if !asConfirmationError(err, &confErr) {
				t.Fatalf("err = %v, want *ConfirmationError", err)
			}
			assertFileContains(t, filepath.Join(dir, "golem-tasks.yaml"), tt.sibling)
			assertFileContains(t, filepath.Join(dir, "taskfile.yml"), tt.root)
		})
	}
}

// TestEjectUnit_ForceDeclinedPreservesCustomizedSibling is the narrow regression
// for the data-loss half of the same defect: with the gate correctly triggered
// and the user declining, the customized sibling body must survive verbatim.
func TestEjectUnit_ForceDeclinedPreservesCustomizedSibling(t *testing.T) {
	dir := t.TempDir()
	rgWrite(t, dir, "taskfile.yml", rgRootPristine)
	rgWrite(t, dir, "golem-tasks.yaml", rgSibCustom)

	_, err := EjectUnit(UnitOptions{
		RepoRoot:   dir,
		Name:       "build-projects",
		Seed:       []byte(rgSeed),
		SourceFile: "taskfile.yml",
		Force:      true,
		Confirm:    func([]string) bool { return false },
	})
	if err == nil {
		t.Fatal("EjectUnit() error = nil, want a ConfirmationError abort")
	}

	got, readErr := os.ReadFile(filepath.Join(dir, "golem-tasks.yaml"))
	if readErr != nil {
		t.Fatalf("read sibling: %v", readErr)
	}
	if !strings.Contains(string(got), "CUSTOM sibling") {
		t.Errorf("customized sibling body was discarded; file now:\n%s", got)
	}
}

// TestEjectUnit_NoDanglingIncludeWhenNothingEjected pins that the root taskfile
// is never left pointing at a managed override that does not exist. go-task
// refuses to run when an include target is missing, so wiring the include for a
// unit that seeds nothing breaks the repo's taskfile outright rather than merely
// failing to eject.
//
// A whole-file unit whose rendered seed carries no `tasks:` block reaches this:
// it yields zero seed tasks, so the sibling is never written.
func TestEjectUnit_NoDanglingIncludeWhenNothingEjected(t *testing.T) {
	tests := []struct {
		name string
		seed string
	}{
		{name: "rendered taskfile has no tasks block", seed: "version: \"3\"\n"},
		{name: "rendered taskfile has an empty tasks block", seed: "version: \"3\"\ntasks: {}\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()

			res, err := EjectUnit(UnitOptions{
				RepoRoot:   dir,
				Name:       "taskfile.yml",
				Seed:       []byte(tt.seed),
				SourceFile: "taskfile.yml",
			})
			if err != nil {
				t.Fatalf("EjectUnit() error = %v", err)
			}
			if len(res.Tasks) != 0 {
				t.Fatalf("Tasks = %+v, want none", res.Tasks)
			}
			if res.IncludeAdded {
				t.Error("IncludeAdded = true, but no override file was written")
			}

			siblingPath := filepath.Join(dir, DefaultSiblingFile)
			if _, statErr := os.Stat(siblingPath); statErr == nil {
				return // an override was written after all; an include is legitimate
			}
			root, readErr := os.ReadFile(filepath.Join(dir, "taskfile.yml"))
			if readErr != nil {
				if os.IsNotExist(readErr) {
					return // nothing written at all, which is fine
				}
				t.Fatalf("read root: %v", readErr)
			}
			if strings.Contains(string(root), DefaultSiblingFile) {
				t.Errorf("root taskfile includes %q but that file does not exist:\n%s",
					DefaultSiblingFile, root)
			}
		})
	}
}

// TestEjectUnit_IncludeStillWiredWhenSiblingExists guards the fix from
// over-reaching: a run that seeds nothing new because the task is already
// migrated must still repair a missing include, since the override is on disk.
func TestEjectUnit_IncludeStillWiredWhenSiblingExists(t *testing.T) {
	dir := t.TempDir()
	rgWrite(t, dir, "taskfile.yml", "version: \"3\"\ntasks: {}\n")
	rgWrite(t, dir, "golem-tasks.yaml", rgSibPristine)

	res, err := EjectUnit(UnitOptions{
		RepoRoot:   dir,
		Name:       "build-projects",
		Seed:       []byte(rgSeed),
		SourceFile: "taskfile.yml",
	})
	if err != nil {
		t.Fatalf("EjectUnit() error = %v", err)
	}
	if !res.IncludeAdded {
		t.Error("IncludeAdded = false, want the include repaired for an existing override")
	}

	root, readErr := os.ReadFile(filepath.Join(dir, "taskfile.yml"))
	if readErr != nil {
		t.Fatalf("read root: %v", readErr)
	}
	if !strings.Contains(string(root), DefaultSiblingFile) {
		t.Errorf("root taskfile missing include for %q:\n%s", DefaultSiblingFile, root)
	}
}

// assertFileContains fails when the file at path does not hold exactly want.
func assertFileContains(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", filepath.Base(path), err)
	}
	if string(got) != want {
		t.Errorf("%s was modified by an aborted run:\ngot:\n%s\nwant:\n%s",
			filepath.Base(path), got, want)
	}
}

// asConfirmationError reports whether err is a *ConfirmationError, assigning it
// to target when so.
func asConfirmationError(err error, target **ConfirmationError) bool {
	ce, ok := err.(*ConfirmationError)
	if ok {
		*target = ce
	}
	return ok
}
