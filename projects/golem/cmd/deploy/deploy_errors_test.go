package deploy

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/pipeline"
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
		ContainerDir:      func() string { return "./containers" },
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

func TestRunDeployTimeline_PipelineBuildError(t *testing.T) {
	defer stubGuard(&genericDeployPipelineFn, func(Deps, string, *config.ClusterConfig, bool, bool) (*pipeline.Pipeline, error) {
		return nil, fmt.Errorf("cannot build pipeline")
	})()

	d := Deps{GetPrereleaseName: func() string { return "" }}
	err := runDeployTimeline(d, "prod", &config.ClusterConfig{}, false, false)
	if err == nil {
		t.Fatal("expected pipeline build error, got nil")
	}
	if !contains(err.Error(), "cannot build pipeline") {
		t.Errorf("error = %v, want the pipeline-build error", err)
	}
}

func TestGenericDeployPipeline_GetwdError(t *testing.T) {
	defer stubGuard(&osGetwd, func() (string, error) { return "", os.ErrPermission })()

	d := Deps{GetPrereleaseName: func() string { return "" }}
	_, err := genericDeployPipeline(d, "prod", &config.ClusterConfig{}, false, false)
	if err == nil {
		t.Fatal("expected getwd error, got nil")
	}
	if !contains(err.Error(), "failed to get working directory") {
		t.Errorf("error = %v, want the getwd-wrapped error", err)
	}
}

// pushStepFor builds the pipeline and returns its "Push container images" step's
// Run function, so its closure can be exercised directly.
func pushStepFor(t *testing.T, d Deps, clusterCfg *config.ClusterConfig) pipeline.StepFunc {
	t.Helper()
	defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
	defer stubGuard(&hasSubdirsFn, func(string) bool { return false })()
	p, err := genericDeployPipeline(d, "prod", clusterCfg, false, false)
	if err != nil {
		t.Fatalf("building pipeline: %v", err)
	}
	for _, s := range p.Steps {
		if s.Name == "Push container images" {
			return s.Run
		}
	}
	t.Fatal("push-images step not found in pipeline")
	return nil
}

func TestGenericDeployPipeline_PushStepClosure(t *testing.T) {
	baseDeps := func(vr *version.VersionResult, verErr error) Deps {
		return Deps{
			ResolveVersion:    func(string) (*version.VersionResult, error) { return vr, verErr },
			GetPrereleaseName: func() string { return "" },
			ContainerDir:      func() string { return "./containers" },
		}
	}
	cfg := &config.ClusterConfig{Registries: []string{"reg.example.com"}}

	t.Run("getwd error inside closure", func(t *testing.T) {
		run := pushStepFor(t, baseDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil), cfg)
		defer stubGuard(&osGetwd, func() (string, error) { return "", os.ErrPermission })()
		err := run(context.Background(), &bytes.Buffer{})
		if err == nil || !contains(err.Error(), "failed to get working directory") {
			t.Fatalf("err = %v, want getwd-wrapped error", err)
		}
	})

	t.Run("resolve version error", func(t *testing.T) {
		run := pushStepFor(t, baseDeps(nil, fmt.Errorf("git blew up")), cfg)
		defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
		err := run(context.Background(), &bytes.Buffer{})
		if err == nil || !contains(err.Error(), "failed to compute version for release tag") {
			t.Fatalf("err = %v, want version-wrapped error", err)
		}
	})

	t.Run("release tag selection", func(t *testing.T) {
		cases := []struct {
			name      string
			isRelease bool
			wantTag   string
		}{
			{name: "prerelease uses latest-dev", isRelease: false, wantTag: "latest-dev"},
			{name: "release uses empty tag", isRelease: true, wantTag: ""},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var gotTag string
				run := pushStepFor(t, baseDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: tc.isRelease}, nil), cfg)
				defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
				defer stubGuard(&builderPushAll, func(_, _, _, tag, _ string, _ builder.PushOptions) error {
					gotTag = tag
					return nil
				})()
				if err := run(context.Background(), &bytes.Buffer{}); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if gotTag != tc.wantTag {
					t.Errorf("release tag = %q, want %q", gotTag, tc.wantTag)
				}
			})
		}
	})

	t.Run("push failure", func(t *testing.T) {
		run := pushStepFor(t, baseDeps(&version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil), cfg)
		defer stubGuard(&osGetwd, func() (string, error) { return "/w", nil })()
		defer stubGuard(&builderPushAll, func(_, _, _, _, _ string, _ builder.PushOptions) error {
			return fmt.Errorf("registry down")
		})()
		err := run(context.Background(), &bytes.Buffer{})
		if err == nil || !contains(err.Error(), "failed to push images to reg.example.com") {
			t.Fatalf("err = %v, want push-wrapped error naming the registry", err)
		}
	})
}
