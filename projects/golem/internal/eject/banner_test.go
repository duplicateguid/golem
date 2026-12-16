package eject

import (
	"strings"
	"testing"
)

// The head comment on an ejected task told users two false things.
//
// It named `--eject --force`, a flag pair that does not exist on any command —
// the inline flags were removed and replaced by the `gol eject`
// subcommands, so the banner was stale before it ever shipped. And it opened
// with "Managed by golem", the phrase used everywhere else in the codebase to
// mean "your edits will be overwritten", at the head of the one file whose
// entire purpose is that the USER owns it after ejecting. A user reading it
// learns both that a nonexistent flag re-seeds their file and that golem may
// rewrite a file it never touches.
//
// Asserted failing without the production change: the seeded
// sibling's head comment read "Managed by golem — safe to customize. Re-seed
// with `--eject --force`."

// TestEjectedBannerNamesTheRealReseedCommand is table-driven over the banner's
// three obligations: name the real command, name the specific task, and claim
// no ownership golem does not have.
func TestEjectedBannerNamesTheRealReseedCommand(t *testing.T) {
	tests := []struct {
		name        string
		task        string
		wantContain []string
		wantAbsent  []string
	}{
		{
			name:        "project build task",
			task:        "build-api",
			wantContain: []string{"gol eject task build-api --force"},
			wantAbsent:  []string{"--eject --force", "Managed by golem"},
		},
		{
			name:        "hyphenated task name is interpolated verbatim",
			task:        "stage-artifacts-api",
			wantContain: []string{"gol eject task stage-artifacts-api --force"},
			wantAbsent:  []string{"--eject", "Managed by golem"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ejectedBanner(tc.task)
			for _, want := range tc.wantContain {
				if !strings.Contains(got, want) {
					t.Errorf("banner %q does not name %q", got, want)
				}
			}
			for _, absent := range tc.wantAbsent {
				if strings.Contains(got, absent) {
					t.Errorf("banner %q still carries %q", got, absent)
				}
			}
		})
	}
}

// TestSeededSiblingCarriesTheCorrectedBanner is the reachability half.
//
// The banner appears only on the SEED / re-seed path and not
// on the `moved` path, so a unit test of the string alone would not show that
// the corrected text actually reaches a user's file. This ejects a task that is
// absent from the root taskfile — the seed path — and reads the banner back off
// disk.
func TestSeededSiblingCarriesTheCorrectedBanner(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "taskfile.yml", "version: \"3\"\n\ntasks:\n  other:\n    cmds:\n      - echo hi\n")

	res := ejectUnitSection(t, dir, "build-api", "desc: Build api project\ncmds:\n  - cmd: gol build go api\n")
	if len(res.Tasks) != 1 || res.Tasks[0].Action != ActionSeeded {
		t.Fatalf("expected exactly one seeded task, got %+v", res.Tasks)
	}

	sibling := readFile(t, dir, res.SiblingFile)
	if !strings.Contains(sibling, "gol eject task build-api --force") {
		t.Errorf("seeded sibling does not name the real re-seed command:\n%s", sibling)
	}
	for _, stale := range []string{"--eject --force", "Managed by golem"} {
		if strings.Contains(sibling, stale) {
			t.Errorf("seeded sibling still carries %q:\n%s", stale, sibling)
		}
	}
}
