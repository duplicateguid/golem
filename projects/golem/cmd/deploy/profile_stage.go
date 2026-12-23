package deploy

import (
	"fmt"

	"github.com/duplicateguid/golem/projects/golem/internal/eject"
)

// profileStage classifies what an override profile does at one pipeline stage.
//
// On the root `gol deploy`, --profile is inert through build, image push and
// chart test; it takes effect only where charts are installed. A flag that
// silently does nothing for most of a pipeline invites the user to assume it did
// something, so `--plan` states the applicability of every stage rather than
// only of the stage it reaches. The defect this kills is precisely that the user
// cannot otherwise tell "applied" from "silently ignored".
type profileStage int

const (
	// profileStageInert is a stage a profile cannot affect at all.
	profileStageInert profileStage = iota
	// profileStageApplied is the chart-install stage, where the resolved
	// override files become ordered helm -f arguments.
	profileStageApplied
)

// profileInertLabel is the annotation for a stage a profile cannot affect.
const profileInertLabel = "(profile: not applicable)"

// label renders the stage's plan annotation for the profile named name.
func (s profileStage) label(name string) string {
	switch s {
	case profileStageApplied:
		return fmt.Sprintf("(profile: %s — applied)", name)
	case profileStageInert:
		return profileInertLabel
	default:
		return profileInertLabel
	}
}

// profileStageFor classifies a single deploy step.
//
// install-charts is the only applicable stage, and it is applicable on every
// surface: `deploy charts` and the root `deploy` both funnel through the
// generated install-charts task, which invokes `gol deploy chart` per chart.
//
// test-charts is inert deliberately. buildTestVars carries no PROFILE_ARG
// because `helm test` runs against what is already installed, so an override
// profile has nothing left to do by then. Do not "correct" this by threading the
// profile into the test task.
//
// There is deliberately no third "would apply but the stage is skipped" state.
// install-charts is skipped exactly when helm-charts/ has no subdirectories, and that
// is the same predicate that leaves the known-chart set empty — at which point a
// named profile is already a hard error from chartprofile.Validate (the profile
// directory is missing, or its files match no known chart) and an unnamed one
// resolves nothing, so the labels never render at all. The skipped-install case
// is therefore diagnosed more strongly than a label could manage. The equality
// behind that argument, and the mutation check proving it is enforced, live at
// TestProfileStage_SkippedInstallRendersNoLabels.
func profileStageFor(step eject.Step) profileStage {
	if step.TaskName != installChartsStep {
		return profileStageInert
	}
	return profileStageApplied
}

// applyProfileStageLabels annotates every step of a deploy plan with what the
// override profile does at that stage.
//
// It runs only when the override section will render, so the two halves of a
// plan always agree: rows never claim a profile applies somewhere while the
// section below reports nothing, and a plan with no profile in play is
// unchanged.
func applyProfileStageLabels(cmd *eject.Command) {
	name := profileDisplayName()
	for i := range cmd.Steps {
		cmd.Steps[i].Note = profileStageFor(cmd.Steps[i]).label(name)
	}
}
