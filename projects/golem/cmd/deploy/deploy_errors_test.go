package deploy

import (
	"fmt"
	"os"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

func TestPrereleaseNameFrom(t *testing.T) {
	tests := []struct {
		name string
		deps Deps
		want string
	}{
		{name: "nil GetPrereleaseName returns empty", deps: Deps{GetPrereleaseName: nil}, want: ""},
		{name: "provided returns value", deps: Deps{GetPrereleaseName: func() string { return "rc.1" }}, want: "rc.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := prereleaseNameFrom(tt.deps); got != tt.want {
				t.Errorf("prereleaseNameFrom() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSetPrereleaseEnv_RestoreBehaviour(t *testing.T) {
	const key = "GOLEM_DEPLOY_PRERELEASE"

	t.Run("restores previous value", func(t *testing.T) {
		t.Setenv(key, "prev-value")

		cleanup := setPrereleaseEnv("new-value")
		if got := os.Getenv(key); got != "new-value" {
			t.Errorf("during: %s = %q, want %q", key, got, "new-value")
		}
		cleanup()
		if got := os.Getenv(key); got != "prev-value" {
			t.Errorf("after restore: %s = %q, want %q", key, got, "prev-value")
		}
	})

	t.Run("unsets when previously absent", func(t *testing.T) {
		// Seed then remove so the var is genuinely absent when setPrereleaseEnv runs;
		// t.Setenv registers restoration of the ambient value.
		t.Setenv(key, "seed")
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unsetenv: %v", err)
		}

		cleanup := setPrereleaseEnv("new-value")
		if got := os.Getenv(key); got != "new-value" {
			t.Errorf("during: %s = %q, want %q", key, got, "new-value")
		}
		cleanup()
		// Assert the effective value after restore (empty), never absence.
		if got := os.Getenv(key); got != "" {
			t.Errorf("after restore: effective %s = %q, want empty", key, got)
		}
	})
}

func TestRunFullDeploy_TestChartsFailure(t *testing.T) {
	d := Deps{
		RunFullBuild: func(*taskrunner.TaskRunner, bool, bool) (string, error) { return "1.0.0", nil },
		ResolveVersion: func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
		},
		GetPrereleaseName: func() string { return "" },
		Verbose:           func() bool { return false },
		GenerateSBOM:      func() bool { return false },
		ContainerDir:      func() string { return "./images" },
	}

	defer stubGuard(&configGetCluster, func(string) (*config.ClusterConfig, error) {
		return &config.ClusterConfig{Registries: []string{"r"}, KubeContext: "ctx"}, nil
	})()
	defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error { return nil })()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return true })()
	defer stubGuard(&deps.TaskRunner, taskRunnerFromRunWithVars(func(_, task string, _ map[string]string) error {
		if task == "test-charts" {
			return fmt.Errorf("helm test boom")
		}
		return nil
	}))()

	err := runFullDeploy(d, "prod", false, true)
	if err == nil {
		t.Fatal("expected test-charts failure, got nil")
	}
	if !contains(err.Error(), "failed to test charts") {
		t.Errorf("error = %v, want the test-charts-wrapped error", err)
	}
}
