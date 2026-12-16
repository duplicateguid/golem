package publish

import (
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/ejectresolver"
)

// TestPublishPlanInvocationMatchesRun covers plan/run agreement for publish: every plan row's
// invocation must be the one rendered from the vars the run actually passes to
// the overriding task. Before the fix the plan printed a bare
// `task publish-images` while the run passed REGISTRY_ARG.
func TestPublishPlanInvocationMatchesRun(t *testing.T) {
	tests := []struct {
		name     string
		registry string
		cluster  string
		verbose  bool
		wantVar  string
	}{
		{name: "--registry", registry: "reg.example.com", wantVar: "REGISTRY_ARG='--registry reg.example.com'"},
		{name: "--cluster -v", cluster: "dev", verbose: true, wantVar: "VERBOSE_ARG=-v"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveFnVars(t)
			savePublishVars(t)
			saveEjectVars(t)
			setupPublishRepo(t, publishImagesTaskfile)
			osExitFn = func(int) {}

			d := pipelineDeps()
			d.Verbose = func() bool { return tt.verbose }
			cmd := NewPublishCmd(d)
			publishRegistry, publishCluster = tt.registry, tt.cluster

			publishEjectFlags.Plan = true
			plan := captureStdout(t, func() { cmd.Run(cmd, nil) })
			publishEjectFlags.Plan = false

			ran := map[string]map[string]string{}
			runTaskFn = func(_, task string, vars map[string]string) error {
				ran[task] = vars
				return nil
			}
			_ = captureStdout(t, func() { cmd.Run(cmd, nil) })

			if len(ran) != 1 {
				t.Fatalf("run invoked %d overriding tasks, want 1: %v", len(ran), ran)
			}
			for task, vars := range ran {
				want := "→ " + ejectresolver.Invocation(task, vars) + "  (from taskfile.yml)"
				if !strings.Contains(plan, want+"\n") {
					t.Errorf("plan has no row ending %q; plan:\n%s", want, plan)
				}
				if !strings.Contains(want, tt.wantVar) {
					t.Errorf("run invocation %q lacks %q; the agreement check would be vacuous", want, tt.wantVar)
				}
			}
		})
	}
}
