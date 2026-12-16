package publish

import (
	"context"
	"errors"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/floatingtags"
	"github.com/duplicateguid/golem/projects/golem/internal/version"

	"github.com/spf13/viper"
)

// setFloatingConfig sets a floating-tags viper key for the duration of the test
// and clears it afterwards. These tests must not run in parallel because they
// mutate global viper state.
func setFloatingConfig(t *testing.T, key, value string) {
	t.Helper()
	prev := viper.GetString(key)
	viper.Set(key, value)
	t.Cleanup(func() { viper.Set(key, prev) })
}

func TestResolveFloatingRepoKey_FromConfig(t *testing.T) {
	savePublishVars(t)
	tests := []struct {
		name      string
		isRelease bool
		key       string
		value     string
		want      string
	}{
		{name: "release", isRelease: true, key: "floating-tags.release-repo-key", value: "rel-local", want: "rel-local"},
		{name: "prerelease", isRelease: false, key: "floating-tags.prerelease-repo-key", value: "pre-local", want: "pre-local"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			floatingRepoKey = ""
			setFloatingConfig(t, tt.key, tt.value)
			got, err := resolveFloatingRepoKey(tt.isRelease)
			if err != nil {
				t.Fatalf("resolveFloatingRepoKey: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestResolveFloatingRepoKey_FlagOverridesConfig(t *testing.T) {
	savePublishVars(t)
	floatingRepoKey = "from-flag"
	setFloatingConfig(t, "floating-tags.release-repo-key", "from-config")
	got, err := resolveFloatingRepoKey(true)
	if err != nil {
		t.Fatalf("resolveFloatingRepoKey: %v", err)
	}
	if got != "from-flag" {
		t.Errorf("flag should win, got %q", got)
	}
}

func TestResolveFloatingRepoKey_PrereleaseMissing_NamesChannel(t *testing.T) {
	savePublishVars(t)
	floatingRepoKey = ""
	setFloatingConfig(t, "floating-tags.prerelease-repo-key", "")
	_, err := resolveFloatingRepoKey(false)
	if err == nil {
		t.Fatal("expected error when prerelease repo key is unset")
	}
	if got := err.Error(); !contains(got, "prerelease") {
		t.Errorf("error should name the prerelease channel, got %q", got)
	}
}

func TestResolveFloatingBaseURL_FromConfig(t *testing.T) {
	savePublishVars(t)
	floatingArtURL = ""
	setFloatingConfig(t, "floating-tags.artifactory-url", "https://art.config/artifactory")
	got, err := resolveFloatingBaseURL()
	if err != nil {
		t.Fatalf("resolveFloatingBaseURL: %v", err)
	}
	if got != "https://art.config/artifactory" {
		t.Errorf("got %q", got)
	}
}

func TestResolveFloatingBaseURL_Missing(t *testing.T) {
	savePublishVars(t)
	floatingArtURL = ""
	setFloatingConfig(t, "floating-tags.artifactory-url", "")
	if _, err := resolveFloatingBaseURL(); err == nil {
		t.Fatal("expected error when no base URL configured")
	}
}

func TestRunFloatingTagRefresh_MissingBaseURL_Exits(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishUser = "u"
	publishToken = "p"
	floatingArtURL = ""
	setFloatingConfig(t, "floating-tags.artifactory-url", "")

	var exitCode int
	osExitFn = func(c int) { exitCode = c }
	refreshFloatingTagsFn = func(_ context.Context, _ floatingtags.RegistryClient, _ floatingtags.Options) (floatingtags.Report, error) {
		t.Fatal("refresh must not run without base URL")
		return floatingtags.Report{}, nil
	}
	stubDiscoveredImages(builder.DockerImage{Name: "argus-api"})

	runFloatingTagRefresh(&version.VersionResult{VersionTag: "2.0.13", BaseVersion: "2.0.13", IsRelease: true})
	if exitCode != 1 {
		t.Errorf("expected exit code 1, got %d", exitCode)
	}
}

func TestRunFloatingTagRefresh_InvalidPattern_Exits(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishUser = "u"
	publishToken = "p"
	floatingArtURL = "https://art.example/artifactory"
	floatingRepoKey = "rel-local"
	floatingTagPattern = "([" // invalid regex

	var exitCode int
	osExitFn = func(c int) { exitCode = c }
	refreshFloatingTagsFn = func(_ context.Context, _ floatingtags.RegistryClient, _ floatingtags.Options) (floatingtags.Report, error) {
		t.Fatal("refresh must not run with an invalid pattern")
		return floatingtags.Report{}, nil
	}
	stubDiscoveredImages(builder.DockerImage{Name: "argus-api"})

	runFloatingTagRefresh(&version.VersionResult{VersionTag: "2.0.13", BaseVersion: "2.0.13", IsRelease: true})
	if exitCode != 1 {
		t.Errorf("expected exit code 1, got %d", exitCode)
	}
}

func TestPrintFloatingReport_AllBranches(t *testing.T) {
	report := floatingtags.Report{
		Results: []floatingtags.TagResult{
			{Image: "alpha", Tag: "latest", NewDigest: "sha256:new"},
			{Image: "beta", Tag: "2.0.13", Skipped: true, Err: errors.New("not found")},
			{Image: "gamma", Tag: "2-latest", Err: errors.New("boom")},
		},
		Refreshed: 1,
		Skipped:   1,
		Failed:    1,
	}
	// Exercises the success, skipped, and failed formatting branches plus the
	// summary line. Output goes to stdout/logger; we assert it does not panic.
	printFloatingReport(report)
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
