package deploy

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/chartprofile"
)

// bothLayers is the override tree used by the stage-labelling tests: one chart
// with a default layer and a named profile layer, which is the state in which
// every stage label is meaningful.
func bothLayers() []overrideLayer {
	return []overrideLayer{
		{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"},
		{profile: planTestProfile, chart: planTestChart, content: "pkiMode: selfsigned\n"},
	}
}

// TestProfileStage_LabelsAcrossSurfaces is the stage-applicability evidence for
// all three deploy surfaces.
//
// --profile is inert through build, image push and chart test; it applies only
// where charts are installed. Nothing in a plan previously said so, which left a
// user unable to tell a profile that was applied from one that was silently
// ignored for most of the pipeline. Each case below asserts both halves of that:
// which rows claim the profile applies, and which rows must not.
func TestProfileStage_LabelsAcrossSurfaces(t *testing.T) {
	const (
		applied     = "(profile: qa-example-1 — applied)"
		inert       = "(profile: not applicable)"
		defApplied  = "(profile: default — applied)"
		profileArgs = "--profile"
	)

	tests := []struct {
		name          string
		charts        []string
		layers        []overrideLayer
		args          []string
		activeCluster string
		// wantLabelled maps a plan row's step name to the label it must carry.
		wantLabelled map[string]string
		// wantRowsAbsent names step rows that must not appear at all, which is
		// how sub-command scoping is asserted.
		wantRowsAbsent []string
		wantNoLabels   bool
	}{
		{
			name:          "root deploy labels every stage of the full pipeline",
			charts:        []string{planTestChart},
			layers:        bothLayers(),
			args:          []string{"--cluster", planTestCluster, profileArgs, planTestProfile},
			activeCluster: "",
			wantLabelled: map[string]string{
				"Build":          inert,
				"Push images":    inert,
				"Install charts": applied,
				"Test charts":    inert,
			},
		},
		{
			name:          "deploy charts scopes labelling to the install and test steps",
			charts:        []string{planTestChart},
			layers:        bothLayers(),
			args:          []string{"charts", "--cluster", planTestCluster, profileArgs, planTestProfile},
			activeCluster: "",
			wantLabelled: map[string]string{
				"Install charts": applied,
				"Test charts":    inert,
			},
			wantRowsAbsent: []string{"Build", "Push images"},
		},
		{
			name:          "deploy chart scopes labelling to the install step alone",
			charts:        []string{planTestChart},
			layers:        bothLayers(),
			args:          []string{"chart", planTestChart, "--cluster", planTestCluster, profileArgs, planTestProfile},
			activeCluster: "",
			wantLabelled:  map[string]string{"Install charts": applied},
			// Test charts is out of scope for the singular surface, which is
			// what makes this a scoping assertion rather than a label one.
			wantRowsAbsent: []string{"Build", "Push images", "Test charts"},
		},
		{
			name:          "the default layer alone labels the stages with no --profile given",
			charts:        []string{planTestChart},
			layers:        []overrideLayer{{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"}},
			args:          []string{"--cluster", planTestCluster},
			activeCluster: "",
			wantLabelled: map[string]string{
				"Build":          inert,
				"Install charts": defApplied,
			},
		},
		{
			name:          "cluster falls back to the active cluster from config",
			charts:        []string{planTestChart},
			layers:        bothLayers(),
			args:          []string{profileArgs, planTestProfile},
			activeCluster: planTestCluster,
			wantLabelled:  map[string]string{"Install charts": applied},
		},
		{
			name:          "no profile and no override files leaves every row unlabelled",
			charts:        []string{planTestChart},
			layers:        nil,
			args:          []string{"--cluster", planTestCluster},
			activeCluster: "",
			wantNoLabels:  true,
		},
		{
			name:          "an unresolvable cluster leaves every row unlabelled",
			charts:        []string{planTestChart},
			layers:        nil,
			args:          []string{profileArgs, planTestProfile},
			activeCluster: "",
			wantNoLabels:  true,
		},
		{
			name:          "deploy images previews a stage a profile cannot reach and is not labelled",
			charts:        []string{planTestChart},
			layers:        bothLayers(),
			args:          []string{"images", "--cluster", planTestCluster, profileArgs, planTestProfile},
			activeCluster: "",
			wantNoLabels:  true,
			wantRowsAbsent: []string{
				"Build", "Install charts", "Test charts",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := profileRepo(t, tt.charts, tt.layers)
			out := runProfilePlan(t, root, tt.activeCluster, tt.args...)

			for step, want := range tt.wantLabelled {
				assertRowLabel(t, out, step, want)
			}
			for _, step := range tt.wantRowsAbsent {
				if planRow(out, step) != "" {
					t.Errorf("plan row %q is out of scope but was rendered:\n%s", step, out)
				}
			}
			if tt.wantNoLabels && strings.Contains(out, "(profile:") {
				t.Errorf("plan carries a profile label but none should render:\n%s", out)
			}
		})
	}
}

// TestProfileStage_SkippedInstallRendersNoLabels pins the coupling that makes a
// "would apply but the stage is skipped" label unnecessary.
//
// The coupling is an equality between two functions that look independent:
//
//   - taskrunner.HasSubdirs (internal/taskrunner/preflight.go), reached here via
//     the hasSubdirsFn package var from applyDeploySkipConditions, decides
//     whether install-charts is skipped.
//   - chartNames (cmd/deploy/profile.go) produces the known-chart set that
//     chartprofile.Validate and the override resolution work from.
//
// Both are os.ReadDir + entry.IsDir() over layout.DefaultHelmCharts under the same
// repoRoot — one reports *whether any* subdirectory exists, the other reports
// *which*. So install-charts skipped ⟺ the known-chart set is empty, and with an
// empty chart set a named profile is already a hard error from
// chartprofile.Validate (its directory is missing, or its files match no known
// chart) while an unnamed one resolves nothing and suppresses the labels. The
// skipped-install case is therefore diagnosed more loudly than a label could
// manage, which is why the third enum state was dropped rather than shipped
// unreachable.
//
// This test is the tripwire for that argument, not a restatement of it. It has
// been mutation-checked: seeding charts while forcing hasSubdirsFn false makes
// the plan render "Install charts  skipped (no helm-charts/ directory)  (profile:
// qa-example-1 — applied)" — a row asserting both at once — and this test fails.
// So if anyone gives install-charts a skip condition that does *not* imply "no
// charts", or moves either function off that shared directory, this goes red and
// a distinct "not reached" label becomes worth adding back.
//
// Do not "helpfully" restore the label because this test asserts an absence.
func TestProfileStage_SkippedInstallRendersNoLabels(t *testing.T) {
	root := profileRepo(t, nil, nil)

	out := runProfilePlan(t, root, "", "--cluster", planTestCluster)

	row := planRow(out, "Install charts")
	if row == "" {
		t.Fatalf("plan is missing the Install charts row:\n%s", out)
	}
	if !strings.Contains(row, "skipped") {
		t.Errorf("Install charts row = %q, want it skipped for a repo with no helm-charts/", row)
	}
	if strings.Contains(out, "(profile:") {
		t.Errorf("a skipped install stage must carry no profile label:\n%s", out)
	}
}

// TestProfileStage_LabelsPrecedeTheOverrideSection is the composition evidence
// for T1: stage labelling is additive. The numbered plan rows gain annotations
// and T1's per-chart resolved-file and merged-values section still renders
// beneath them, unchanged.
func TestProfileStage_LabelsPrecedeTheOverrideSection(t *testing.T) {
	root := profileRepo(t, []string{planTestChart}, bothLayers())

	out := runProfilePlan(t, root, "", "--cluster", planTestCluster, "--profile", planTestProfile)

	labelAt := strings.Index(out, "(profile: qa-example-1 — applied)")
	sectionAt := strings.Index(out, "Override profile: qa-example-1 (cluster: dev)")
	if labelAt < 0 || sectionAt < 0 {
		t.Fatalf("plan must carry both the stage label and the override section:\n%s", out)
	}
	if labelAt > sectionAt {
		t.Errorf("stage label rendered after the override section; labels annotate the plan rows:\n%s", out)
	}

	// T1's output must survive verbatim, not be replaced by the labels.
	for _, want := range []string{
		"applied in order: chart-overrides/dev/default/ then chart-overrides/dev/qa-example-1/",
		"1. chart-overrides/dev/default/pki-stack-config-overrides.yaml [default]",
		"2. chart-overrides/dev/qa-example-1/pki-stack-config-overrides.yaml [profile]",
		"merged values:",
		"pkiMode: selfsigned",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stage labelling replaced T1 output; missing %q:\n%s", want, out)
		}
	}
}

// TestProfileStage_ErrorStillFollowsThePlanRows guards the ordering that
// resolving the profile earlier could have silently changed.
//
// The override tree is now resolved before the rows render, so the rows can
// state which stage the profile reaches. The resulting error must nonetheless
// still be reported beneath the plan, exactly as it was when resolution happened
// afterwards — a broken profile must not swallow the plan output that explains
// what was being previewed.
func TestProfileStage_ErrorStillFollowsThePlanRows(t *testing.T) {
	root := profileRepo(t, []string{planTestChart}, []overrideLayer{
		{profile: chartprofile.DefaultProfile, chart: planTestChart, content: "pkiMode: adcs\n"},
	})

	cmd := newTestCmd()
	buf := &bytes.Buffer{}
	stubPlanClusterLookup(t)
	t.Cleanup(stubGuard(&osGetwd, func() (string, error) { return root, nil }))
	t.Cleanup(stubGuard(&configActiveCluster, func() string { return "" }))
	var w io.Writer = buf
	t.Cleanup(stubGuard(&ejectWriter, w))
	t.Cleanup(resetEjectFlags)

	cmd.SetArgs([]string{"--cluster", planTestCluster, "--profile", "no-such-profile", "--plan"})
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true

	err := cmd.Execute()
	if err == nil {
		t.Fatal("a profile that does not exist must be an error")
	}
	if !strings.Contains(err.Error(), "no-such-profile") {
		t.Errorf("error = %v, want it to name the missing profile", err)
	}

	out := buf.String()
	if !strings.Contains(out, "Plan for: gol deploy") {
		t.Errorf("plan rows must still render before the error is returned:\n%s", out)
	}
	if strings.Contains(out, "(profile:") {
		t.Errorf("an unresolvable profile must not label any stage:\n%s", out)
	}
}

// assertRowLabel checks that the plan row for step carries exactly want.
func assertRowLabel(t *testing.T, out, step, want string) {
	t.Helper()

	row := planRow(out, step)
	if row == "" {
		t.Errorf("plan is missing the %q row:\n%s", step, out)
		return
	}
	if !strings.Contains(row, want) {
		t.Errorf("plan row %q = %q, want it to carry %q", step, row, want)
	}
}

// planRow returns the plan line for the named step, or "" when the step was not
// rendered. It matches on the numbered-row prefix so it cannot accidentally
// match the override section below.
func planRow(out, step string) string {
	for _, line := range strings.Split(out, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.Contains(trimmed, step) {
			continue
		}
		// Plan rows look like "  3. Install charts  built-in   → ...".
		fields := strings.Fields(trimmed)
		if len(fields) > 0 && strings.HasSuffix(fields[0], ".") {
			return line
		}
	}
	return ""
}
