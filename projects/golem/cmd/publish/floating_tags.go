package publish

import (
	"context"
	"fmt"
	"regexp"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/ejectcli"
	"github.com/duplicateguid/golem/projects/golem/internal/floatingtags"
	"github.com/duplicateguid/golem/projects/golem/internal/registry"
	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/version"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

// Floating-tag refresh flags for `gol publish images --refresh-floating-tags`.
var (
	refreshFloatingTags bool
	floatingArtURL      string
	floatingRepoKey     string
	floatingTagPattern  string
	floatingTargetTag   string
	floatingDryRun      bool
	floatingFailFast    bool
)

// refreshFloatingTagsFn is the orchestration seam, overridable in tests.
var refreshFloatingTagsFn = floatingtags.Refresh

// discoverImagesFn discovers the container images to refresh; overridable in
// tests. It resolves to the exact images built under the container dir so the
// floating-tag refresh is scoped to just those and never the whole registry.
var discoverImagesFn = builder.DiscoverDockerfiles

// newClientFn builds a registry client; overridable in tests.
var newRegistryClientFn = func(cfg registry.Config) floatingtags.RegistryClient {
	return registry.New(cfg)
}

const floatingTagRefreshErrorFormat = "floating-tag refresh: %v"

// addFloatingTagFlags registers the floating-tag refresh flags on the `images`
// command. The --refresh-floating-tags toggle itself is added separately so it
// can carry its own description.
func addFloatingTagFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&floatingArtURL, "artifactory-url", "",
		"Artifactory base URL for floating-tag refresh (overrides floating-tags.artifactory-url config)")
	cmd.Flags().StringVar(&floatingRepoKey, "repo-key", "",
		"Artifactory repository key for floating-tag refresh (overrides channel-derived config)")
	cmd.Flags().StringVar(&floatingTagPattern, "tag-pattern", "",
		"Regular expression matching floating tags (overrides floating-tags.tag-pattern config)")
	cmd.Flags().StringVar(&floatingTargetTag, "target-tag", "",
		"Immutable source tag to re-point floating tags at (defaults to the resolved version, i.e. `mintaka repo-version`)")
	cmd.Flags().BoolVar(&floatingDryRun, ejectcli.FlagDryRun, false,
		"Print the planned delete+re-PUT operations without mutating the registry")
	cmd.Flags().BoolVar(&floatingFailFast, "fail-fast", false,
		"Abort on the first refresh failure instead of continuing and collecting all results")
}

// resolveFloatingRepoKey picks the repository key from the explicit flag, then
// the channel-specific config value, returning an error when none is set.
func resolveFloatingRepoKey(isRelease bool) (string, error) {
	if floatingRepoKey != "" {
		return floatingRepoKey, nil
	}
	if isRelease {
		if k := config.FloatingTagsReleaseRepoKey(); k != "" {
			return k, nil
		}
	} else if k := config.FloatingTagsPrereleaseRepoKey(); k != "" {
		return k, nil
	}
	return "", fmt.Errorf("no repository key configured: set --repo-key or floating-tags.%s-repo-key", channelName(isRelease))
}

func channelName(isRelease bool) string {
	if isRelease {
		return "release"
	}
	return "prerelease"
}

// resolveFloatingBaseURL returns the configured Artifactory base URL.
func resolveFloatingBaseURL() (string, error) {
	if floatingArtURL != "" {
		return floatingArtURL, nil
	}
	if u := config.FloatingTagsArtifactoryURL(); u != "" {
		return u, nil
	}
	return "", fmt.Errorf("no Artifactory base URL configured: set --artifactory-url or floating-tags.artifactory-url")
}

// resolveFloatingPattern compiles the configured/overridden floating-tag regex.
func resolveFloatingPattern() (*regexp.Regexp, error) {
	pat := floatingTagPattern
	if pat == "" {
		pat = config.FloatingTagsPattern()
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		return nil, fmt.Errorf("invalid tag pattern %q: %w", pat, err)
	}
	return re, nil
}

// resolvePublishedImages returns the names of every image — plus every pushed
// alias — discovered under publishContainerDir. The floating-tag refresh is
// scoped to exactly this set so it only re-points tags for the images this
// pipeline built/tagged/pushed and never touches unrelated images elsewhere in
// the Artifactory repository.
func resolvePublishedImages() ([]string, error) {
	imgs, err := discoverImagesFn(publishContainerDir)
	if err != nil {
		return nil, fmt.Errorf("discovering images in %q: %w", publishContainerDir, err)
	}
	// Preallocate for one name per image plus every alias, so images with
	// aliases don't force the slice to grow mid-append.
	capacity := len(imgs)
	for _, img := range imgs {
		capacity += len(img.Aliases)
	}
	names := make([]string, 0, capacity)
	seen := make(map[string]struct{}, capacity)
	addName := func(name string) {
		if name == "" {
			return
		}
		if _, ok := seen[name]; ok {
			return
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	for _, img := range imgs {
		addName(img.Name)
		for _, alias := range img.Aliases {
			addName(alias)
		}
	}
	return names, nil
}

// runFloatingTagRefresh performs the registry-side floating-tag refresh for the
// resolved version. It exits non-zero via osExitFn on any error or partial
// failure. Invoked after push when --refresh-floating-tags is set.
func runFloatingTagRefresh(result *version.VersionResult) {
	// Scope the refresh to exactly the images built in this run. An empty
	// Options.Images would make floatingtags.Refresh fall back to the registry
	// catalog and re-point tags for every image in the repo, so we must always
	// pass an explicit, non-empty list.
	images, err := resolvePublishedImages()
	if err != nil {
		log.Errorf(floatingTagRefreshErrorFormat, err)
		osExitFn(1)
		return
	}
	if len(images) == 0 {
		fmt.Println("No container images found to refresh floating tags for; skipping.")
		return
	}

	user, token, missing := resolveCredentials()
	if len(missing) > 0 {
		for _, m := range missing {
			log.Errorf("floating-tag refresh: missing credential: %s", m)
		}
		osExitFn(1)
		return
	}

	baseURL, err := resolveFloatingBaseURL()
	if err != nil {
		log.Errorf(floatingTagRefreshErrorFormat, err)
		osExitFn(1)
		return
	}
	repoKey, err := resolveFloatingRepoKey(result.IsRelease)
	if err != nil {
		log.Errorf(floatingTagRefreshErrorFormat, err)
		osExitFn(1)
		return
	}
	pattern, err := resolveFloatingPattern()
	if err != nil {
		log.Errorf(floatingTagRefreshErrorFormat, err)
		osExitFn(1)
		return
	}

	targetTag := floatingTargetTag
	if targetTag == "" {
		targetTag = result.VersionTag
	}

	client := newRegistryClientFn(registry.Config{
		BaseURL:        baseURL,
		RepoKey:        repoKey,
		Username:       user,
		Password:       token,
		Verbose:        taskrunner.IsVerbose(),
		CredentialHint: "$CI_ARTIFACTORY_USR:$CI_ARTIFACTORY_PAT",
		PrintCommand:   taskrunner.PrintVerboseShellCommand,
	})

	fmt.Printf("Refreshing floating tags for %d image(s) in %s/%s (target %s)...\n", len(images), baseURL, repoKey, targetTag)
	report, err := refreshFloatingTagsFn(context.Background(), client, floatingtags.Options{
		TargetTag:  targetTag,
		TagPattern: pattern,
		Images:     images,
		DryRun:     floatingDryRun,
		FailFast:   floatingFailFast,
	})
	printFloatingReport(report)
	if err != nil {
		log.Errorf("floating-tag refresh failed: %v", err)
		osExitFn(1)
		return
	}
	if report.Failed > 0 {
		log.Errorf("floating-tag refresh: %d tag(s) failed", report.Failed)
		osExitFn(1)
		return
	}
}

func printFloatingReport(report floatingtags.Report) {
	for _, r := range report.Results {
		switch {
		case r.Skipped:
			log.Debugf("  %s:%s skipped", r.Image, r.Tag)
		case r.Err != nil:
			log.Errorf("  %s:%s FAILED: %v", r.Image, r.Tag, r.Err)
		default:
			fmt.Printf("  %s:%s -> %s\n", r.Image, r.Tag, r.NewDigest)
		}
	}
	fmt.Printf("Floating-tag refresh summary: refreshed=%d skipped=%d failed=%d\n",
		report.Refreshed, report.Skipped, report.Failed)
}
