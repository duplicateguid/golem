package publish

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/floatingtags"
	"github.com/duplicateguid/golem/projects/golem/internal/registry"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// stubDiscoveredImages overrides the image-discovery seam so runFloatingTagRefresh
// resolves a fixed set of container images without touching the filesystem.
func stubDiscoveredImages(imgs ...builder.DockerImage) {
	discoverImagesFn = func(string) ([]builder.DockerImage, error) { return imgs, nil }
}

func TestImagesCmd_HasRefreshFlag(t *testing.T) {
	cmd := newImagesCmd()
	for _, name := range []string{"refresh-floating-tags", "artifactory-url", "repo-key", "tag-pattern", "target-tag", "dry-run", "fail-fast"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("expected --%s flag on images command", name)
		}
	}
	if f := cmd.Flags().Lookup("refresh-floating-tags"); f != nil && f.DefValue != "false" {
		t.Errorf("refresh-floating-tags should default to false, got %q", f.DefValue)
	}
}

func TestPublishCmd_NoRefreshSubcommand(t *testing.T) {
	cmd := newTestCmd()
	for _, c := range cmd.Commands() {
		if c.Name() == "refresh-floating-tags" {
			t.Error("refresh-floating-tags should be a flag on 'publish images', not a standalone subcommand")
		}
	}
}

func TestRunFloatingTagRefresh_HappyPath(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishUser = "u"
	publishToken = "p"
	floatingArtURL = "https://art.example/artifactory"
	floatingRepoKey = "rel-local"
	refreshFloatingTags = true

	var gotCfg registry.Config
	newRegistryClientFn = func(cfg registry.Config) floatingtags.RegistryClient {
		gotCfg = cfg
		return nil
	}
	var gotOpts floatingtags.Options
	refreshFloatingTagsFn = func(_ context.Context, _ floatingtags.RegistryClient, o floatingtags.Options) (floatingtags.Report, error) {
		gotOpts = o
		return floatingtags.Report{Refreshed: 2}, nil
	}
	stubDiscoveredImages(builder.DockerImage{Name: "argus-api"})
	var exitCode = -1
	osExitFn = func(c int) { exitCode = c }

	runFloatingTagRefresh(&version.VersionResult{VersionTag: "2.0.13", BaseVersion: "2.0.13", IsRelease: true})

	if exitCode != -1 {
		t.Fatalf("expected no exit, got code %d", exitCode)
	}
	if gotCfg.BaseURL != "https://art.example/artifactory" || gotCfg.RepoKey != "rel-local" {
		t.Errorf("unexpected client config: %+v", gotCfg)
	}
	if gotCfg.Username != "u" || gotCfg.Password != "p" {
		t.Errorf("creds not threaded: %+v", gotCfg)
	}
	if gotOpts.TargetTag != "2.0.13" {
		t.Errorf("expected target tag from version tag, got %q", gotOpts.TargetTag)
	}
	if len(gotOpts.Images) != 1 || gotOpts.Images[0] != "argus-api" {
		t.Errorf("refresh must be scoped to discovered images, got %v", gotOpts.Images)
	}
}

// TestRunFloatingTagRefresh_PrereleaseUsesVersionTag guards the prerelease path:
// the immutable tag actually pushed is the full version tag (e.g.
// "2.0.13-dev.5"), not the base version "2.0.13" (which is never pushed for
// prereleases), so the refresh target must default to VersionTag.
func TestRunFloatingTagRefresh_PrereleaseUsesVersionTag(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishUser = "u"
	publishToken = "p"
	floatingArtURL = "https://art.example/artifactory"
	floatingRepoKey = "pre-local"
	refreshFloatingTags = true

	newRegistryClientFn = func(registry.Config) floatingtags.RegistryClient { return nil }
	var gotOpts floatingtags.Options
	refreshFloatingTagsFn = func(_ context.Context, _ floatingtags.RegistryClient, o floatingtags.Options) (floatingtags.Report, error) {
		gotOpts = o
		return floatingtags.Report{Refreshed: 3}, nil
	}
	stubDiscoveredImages(builder.DockerImage{Name: "argus-api"})
	osExitFn = func(int) {}

	runFloatingTagRefresh(&version.VersionResult{VersionTag: "2.0.13-dev.5", BaseVersion: "2.0.13", IsRelease: false})

	if gotOpts.TargetTag != "2.0.13-dev.5" {
		t.Errorf("prerelease target must be the full version tag, got %q", gotOpts.TargetTag)
	}
}

func TestRunFloatingTagRefresh_TargetTagOverride(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishUser = "u"
	publishToken = "p"
	floatingArtURL = "https://art.example/artifactory"
	floatingRepoKey = "rel-local"
	floatingTargetTag = "9.9.9"

	newRegistryClientFn = func(registry.Config) floatingtags.RegistryClient { return nil }
	var gotOpts floatingtags.Options
	refreshFloatingTagsFn = func(_ context.Context, _ floatingtags.RegistryClient, o floatingtags.Options) (floatingtags.Report, error) {
		gotOpts = o
		return floatingtags.Report{}, nil
	}
	stubDiscoveredImages(builder.DockerImage{Name: "argus-api"})
	osExitFn = func(int) {}

	runFloatingTagRefresh(&version.VersionResult{BaseVersion: "2.0.13", IsRelease: true})

	if gotOpts.TargetTag != "9.9.9" {
		t.Errorf("expected --target-tag override, got %q", gotOpts.TargetTag)
	}
}

func TestRunFloatingTagRefresh_MissingCreds_Exits(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishUser = ""
	publishToken = ""
	floatingArtURL = "https://art.example/artifactory"
	floatingRepoKey = "rel-local"
	t.Setenv("CI_ARTIFACTORY_USR", "")
	_ = os.Unsetenv("CI_ARTIFACTORY_USR")
	t.Setenv("CI_ARTIFACTORY_PAT", "")
	_ = os.Unsetenv("CI_ARTIFACTORY_PAT")

	var exitCode int
	osExitFn = func(c int) { exitCode = c }
	refreshFloatingTagsFn = func(context.Context, floatingtags.RegistryClient, floatingtags.Options) (floatingtags.Report, error) {
		t.Fatal("refresh must not run without creds")
		return floatingtags.Report{}, nil
	}
	stubDiscoveredImages(builder.DockerImage{Name: "argus-api"})

	runFloatingTagRefresh(&version.VersionResult{BaseVersion: "2.0.13", IsRelease: true})

	if exitCode != 1 {
		t.Errorf("expected exit code 1, got %d", exitCode)
	}
}

func TestRunFloatingTagRefresh_FailedReport_Exits(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishUser = "u"
	publishToken = "p"
	floatingArtURL = "https://art.example/artifactory"
	floatingRepoKey = "rel-local"

	newRegistryClientFn = func(registry.Config) floatingtags.RegistryClient { return nil }
	refreshFloatingTagsFn = func(context.Context, floatingtags.RegistryClient, floatingtags.Options) (floatingtags.Report, error) {
		return floatingtags.Report{Failed: 1}, nil
	}
	stubDiscoveredImages(builder.DockerImage{Name: "argus-api"})
	var exitCode int
	osExitFn = func(c int) { exitCode = c }

	runFloatingTagRefresh(&version.VersionResult{BaseVersion: "2.0.13", IsRelease: true})

	if exitCode != 1 {
		t.Errorf("expected exit code 1 on failed report, got %d", exitCode)
	}
}

func TestRunFloatingTagRefresh_MissingRepoKey_Exits(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishUser = "u"
	publishToken = "p"
	floatingArtURL = "https://art.example/artifactory"
	floatingRepoKey = "" // no flag and no config

	var exitCode int
	osExitFn = func(c int) { exitCode = c }
	refreshFloatingTagsFn = func(context.Context, floatingtags.RegistryClient, floatingtags.Options) (floatingtags.Report, error) {
		t.Fatal("refresh must not run without repo key")
		return floatingtags.Report{}, nil
	}
	stubDiscoveredImages(builder.DockerImage{Name: "argus-api"})

	runFloatingTagRefresh(&version.VersionResult{BaseVersion: "2.0.13", IsRelease: true})

	if exitCode != 1 {
		t.Errorf("expected exit code 1, got %d", exitCode)
	}
}

func TestResolveFloatingPattern_Invalid(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)
	floatingTagPattern = "([" // invalid regex
	if _, err := resolveFloatingPattern(); err == nil {
		t.Fatal("expected error for invalid pattern")
	}
}

func TestRunFloatingTagRefresh_FatalError_Exits(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishUser = "u"
	publishToken = "p"
	floatingArtURL = "https://art.example/artifactory"
	floatingRepoKey = "rel-local"

	newRegistryClientFn = func(registry.Config) floatingtags.RegistryClient { return nil }
	refreshFloatingTagsFn = func(context.Context, floatingtags.RegistryClient, floatingtags.Options) (floatingtags.Report, error) {
		return floatingtags.Report{}, errors.New("catalog boom")
	}
	stubDiscoveredImages(builder.DockerImage{Name: "argus-api"})
	var exitCode int
	osExitFn = func(c int) { exitCode = c }

	runFloatingTagRefresh(&version.VersionResult{BaseVersion: "2.0.13", IsRelease: true})

	if exitCode != 1 {
		t.Errorf("expected exit code 1 on fatal error, got %d", exitCode)
	}
}

// TestRunFloatingTagRefresh_ScopesToPublishedImages proves the refresh is
// scoped to exactly the images built in this run — names plus every pushed
// alias — and never falls back to the whole-registry catalog scan.
func TestRunFloatingTagRefresh_ScopesToPublishedImages(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishUser = "u"
	publishToken = "p"
	floatingArtURL = "https://art.example/artifactory"
	floatingRepoKey = "rel-local"

	newRegistryClientFn = func(registry.Config) floatingtags.RegistryClient { return nil }
	var gotOpts floatingtags.Options
	refreshFloatingTagsFn = func(_ context.Context, _ floatingtags.RegistryClient, o floatingtags.Options) (floatingtags.Report, error) {
		gotOpts = o
		return floatingtags.Report{}, nil
	}
	stubDiscoveredImages(
		builder.DockerImage{Name: "argus-api"},
		builder.DockerImage{Name: "argus-web", Aliases: []string{"argus-web-legacy"}},
	)
	osExitFn = func(int) {}

	runFloatingTagRefresh(&version.VersionResult{VersionTag: "2.0.13", BaseVersion: "2.0.13", IsRelease: true})

	want := []string{"argus-api", "argus-web", "argus-web-legacy"}
	if len(gotOpts.Images) != len(want) {
		t.Fatalf("expected %v, got %v", want, gotOpts.Images)
	}
	for i, name := range want {
		if gotOpts.Images[i] != name {
			t.Errorf("Images[%d] = %q, want %q (full: %v)", i, gotOpts.Images[i], name, gotOpts.Images)
		}
	}
}

func TestResolvePublishedImages_DeduplicatesAndSkipsEmptyNames(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	tests := []struct {
		name string
		imgs []builder.DockerImage
		want []string
	}{
		{
			name: "deduplicates names and aliases in first-seen order",
			imgs: []builder.DockerImage{
				{Name: "argus-api", Aliases: []string{"argus-api-latest", "argus-api-latest", ""}},
				{Name: "argus-api-latest", Aliases: []string{"argus-web", "argus-api"}},
				{Name: "", Aliases: []string{"argus-worker", "argus-web"}},
			},
			want: []string{"argus-api", "argus-api-latest", "argus-web", "argus-worker"},
		},
		{
			name: "skips empty only",
			imgs: []builder.DockerImage{
				{Name: "", Aliases: []string{"", ""}},
			},
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stubDiscoveredImages(tt.imgs...)
			got, err := resolvePublishedImages()
			if err != nil {
				t.Fatalf("resolvePublishedImages: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("resolvePublishedImages() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestRunFloatingTagRefresh_NoImages_Skips proves that when no images are
// discovered the refresh is skipped entirely rather than passing an empty
// Images slice (which would re-trigger the whole-registry catalog scan).
func TestRunFloatingTagRefresh_NoImages_Skips(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishUser = "u"
	publishToken = "p"
	floatingArtURL = "https://art.example/artifactory"
	floatingRepoKey = "rel-local"

	newRegistryClientFn = func(registry.Config) floatingtags.RegistryClient {
		t.Fatal("client must not be built when there are no images")
		return nil
	}
	refreshFloatingTagsFn = func(context.Context, floatingtags.RegistryClient, floatingtags.Options) (floatingtags.Report, error) {
		t.Fatal("refresh must not run when there are no images")
		return floatingtags.Report{}, nil
	}
	stubDiscoveredImages()
	exitCode := -1
	osExitFn = func(c int) { exitCode = c }

	runFloatingTagRefresh(&version.VersionResult{VersionTag: "2.0.13", BaseVersion: "2.0.13", IsRelease: true})

	if exitCode != -1 {
		t.Errorf("expected no exit on empty image set, got code %d", exitCode)
	}
}

// TestRunFloatingTagRefresh_DiscoverError_Exits proves a discovery failure
// aborts the refresh with a non-zero exit instead of silently refreshing.
func TestRunFloatingTagRefresh_DiscoverError_Exits(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	publishUser = "u"
	publishToken = "p"
	floatingArtURL = "https://art.example/artifactory"
	floatingRepoKey = "rel-local"

	refreshFloatingTagsFn = func(context.Context, floatingtags.RegistryClient, floatingtags.Options) (floatingtags.Report, error) {
		t.Fatal("refresh must not run when discovery fails")
		return floatingtags.Report{}, nil
	}
	discoverImagesFn = func(string) ([]builder.DockerImage, error) {
		return nil, errors.New("discover boom")
	}
	var exitCode int
	osExitFn = func(c int) { exitCode = c }

	runFloatingTagRefresh(&version.VersionResult{BaseVersion: "2.0.13", IsRelease: true})

	if exitCode != 1 {
		t.Errorf("expected exit code 1 on discovery error, got %d", exitCode)
	}
}
