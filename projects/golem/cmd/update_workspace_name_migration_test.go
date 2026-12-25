package cmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"udit.ca/golem/internal/generators"
)

func TestPrintNameMigrationSummary(t *testing.T) {
	migrated := generators.NameMigration{Files: []generators.NameMigrationFile{
		{Path: "taskfile.yml"},
		{Path: "old-tasks.yaml", RenamedTo: "golem-tasks.yaml"},
	}}
	kept := generators.NameMigration{Kept: []generators.NameMigrationKept{
		{Path: "old-build-tasks.yaml", Reason: "golem-build-tasks.yaml already exists"},
	}}
	manual := generators.NameMigration{Manual: []generators.NameMigrationManual{
		{Path: "nightly.yaml", Text: "- run: old build"},
	}}
	incomplete := generators.NameMigration{Incomplete: []generators.NameMigrationIncomplete{
		{Path: "ci.yaml", Missing: []string{"`GOLEM_TOKEN` under `secrets:`"}},
	}}
	const upToDate = "up to date"
	tests := []struct {
		name   string
		res    generators.UpdateWorkspaceResult
		want   []string
		absent []string
	}{
		{
			name:   "nothing to migrate",
			res:    generators.UpdateWorkspaceResult{},
			want:   []string{upToDate},
			absent: []string{generators.PreviousName},
		},
		{
			name: "migrated files are listed",
			res:  generators.UpdateWorkspaceResult{NameMigration: migrated},
			want: []string{
				"Migrated 2 file(s)", generators.PreviousName,
				"  • taskfile.yml\n", "  • old-tasks.yaml -> golem-tasks.yaml\n",
			},
			absent: []string{upToDate},
		},
		{
			name: "report-only names the files and how to apply",
			res:  generators.UpdateWorkspaceResult{ReportOnly: true, NameMigration: migrated},
			want: []string{
				"report-only: 2 file(s) would be migrated", "  • taskfile.yml\n",
				"Run `gol update workspace` locally",
			},
			absent: []string{upToDate, "Migrated", "golem-managed file(s) out of date"},
		},
		{
			name: "report-only with drift too",
			res: generators.UpdateWorkspaceResult{
				ReportOnly: true, NameMigration: migrated,
				HasDrift: true, DriftCount: 1, DriftedPaths: []string{".gitignore"},
			},
			want:   []string{"1 golem-managed file(s) out of date", "  • .gitignore\n"},
			absent: []string{upToDate},
		},
		{
			name:   "a kept override is not called up to date",
			res:    generators.UpdateWorkspaceResult{NameMigration: kept},
			want:   []string{"old-build-tasks.yaml keeps its previous name: golem-build-tasks.yaml already exists."},
			absent: []string{upToDate, "by hand:"},
		},
		{
			name:   "report-only with only a kept override",
			res:    generators.UpdateWorkspaceResult{ReportOnly: true, NameMigration: kept},
			want:   []string{"golem-build-tasks.yaml already exists"},
			absent: []string{upToDate, "locally"},
		},
		{
			name: "a moved workflow that lacks an input is named",
			res:  generators.UpdateWorkspaceResult{NameMigration: incomplete},
			want: []string{
				"ci.yaml now calls the current workflow without `GOLEM_TOKEN` under `secrets:`; add it by hand:",
				"while the Golem repositories are private",
			},
			absent: []string{upToDate, "the run fails"},
		},
		{
			name:   "a report-only run says what would happen",
			res:    generators.UpdateWorkspaceResult{ReportOnly: true, NameMigration: incomplete},
			want:   []string{"ci.yaml would call the current workflow without `GOLEM_TOKEN` under `secrets:`"},
			absent: []string{upToDate, "now calls"},
		},
		{
			name: "lines left to change are listed",
			res:  generators.UpdateWorkspaceResult{NameMigration: manual},
			want: []string{
				"1 line(s) still use the previous name", generators.PreviousName,
				"  • nightly.yaml: - run: old build\n",
			},
			absent: []string{upToDate, "Migrated"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			printUpdateWorkspaceSummary(&out, tc.res)
			for _, w := range tc.want {
				if !strings.Contains(out.String(), w) {
					t.Errorf("output lacks %q:\n%s", w, out.String())
				}
			}
			for _, a := range tc.absent {
				if strings.Contains(out.String(), a) {
					t.Errorf("output holds %q:\n%s", a, out.String())
				}
			}
		})
	}
}

func TestRunUpdateWorkspaceNamesMigratedFilesOnFailure(t *testing.T) {
	boom := errors.New("boom")
	swapFunc(t, &updateWorkspaceFn,
		func(string, string, generators.UpdateWorkspaceOptions) (generators.UpdateWorkspaceResult, error) {
			return generators.UpdateWorkspaceResult{NameMigration: generators.NameMigration{
				Files: []generators.NameMigrationFile{{Path: "taskfile.yml"}},
			}}, boom
		})
	var out strings.Builder
	cmd := &cobra.Command{}
	cmd.SetOut(&out)

	err := runUpdateWorkspace(cmd, nil)

	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if !strings.Contains(out.String(), "  • taskfile.yml\n") {
		t.Errorf("output does not name the migrated file:\n%s", out.String())
	}
}

func TestUpdateWorkspaceHelpDescribesTheNameMigration(t *testing.T) {
	if !strings.Contains(updateWorkspaceCmd.Long, "previous name\n     ("+generators.PreviousName+")") {
		t.Errorf("help does not describe the migration:\n%s", updateWorkspaceCmd.Long)
	}
	if !strings.Contains(updateWorkspaceCmd.Long, "gains the current\n     `with:` block") {
		t.Errorf("help does not describe completing an old render:\n%s", updateWorkspaceCmd.Long)
	}
	if !strings.Contains(updateWorkspaceCmd.Long, "apart from the two ci.yaml changes step 3 may offer") ||
		!strings.Contains(updateWorkspaceCmd.Long, "The previous-name migration (step 0) changes") {
		t.Errorf("help claims keep-marked files are never changed:\n%s", updateWorkspaceCmd.Long)
	}
}
