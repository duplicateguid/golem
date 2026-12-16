package eject

import (
	"fmt"
	"strings"
)

// RenderResult produces the human-readable summary printed after an Eject run.
// It reports, per owned task, the action taken (seeded/moved/skipped/re-seeded),
// whether the managed include was wired, and — for a real (non-dry-run) eject —
// a hint on how to customize and run the command. It is side-effect free.
func RenderResult(res *Result) string {
	var b strings.Builder
	verb := "Ejected"
	if res.DryRun {
		verb = "[dry-run] would eject"
	}

	if len(res.Tasks) == 0 {
		_, _ = fmt.Fprintf(&b, "%s %s: nothing to eject\n", verb, res.Command)
		return b.String()
	}

	_, _ = fmt.Fprintf(&b, "%s %s → %s\n", verb, res.Command, res.SiblingFile)
	width := taskNameWidth(res.Tasks)
	for _, t := range res.Tasks {
		_, _ = fmt.Fprintf(&b, "  %-*s  %s\n", width, t.TaskName, t.Action)
	}
	if res.IncludeAdded {
		_, _ = fmt.Fprintf(&b, "  include %q wired into the root taskfile\n", res.SiblingFile)
	}
	if !res.DryRun {
		_, _ = fmt.Fprintf(&b, "\nEdit %s to customize, then run `gol %s`.\n", res.SiblingFile, res.Command)
	}
	return b.String()
}

// taskNameWidth returns the column width for task names so summary output aligns.
func taskNameWidth(tasks []TaskResult) int {
	width := 0
	for _, t := range tasks {
		if len(t.TaskName) > width {
			width = len(t.TaskName)
		}
	}
	return width
}
