//go:build integration && linux

package integration

// Tests for golem-prune.yaml and the golem-prune-releases action, against a fake
// `gh`: no network, token or repository is touched.

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	pruneWorkflow    = "golem-prune.yaml"
	pruneAction      = "golem-prune-releases"
	pruneScript      = "prune-releases.sh"
	pruneReleasesJob = "releases"
	pruneImagesJob   = "images"
	pruneDefaultRef  = "github.ref == format('refs/heads/{0}', github.event.repository.default_branch)"

	envKeep   = "KEEP"
	envDelete = "DELETE"
	envPages  = "PAGES"
)

// fakePruneGh answers the listing with $PAGES and logs deletions to
// $GH_DIR/calls. FAIL is a part of the call that must fail.
const fakePruneGh = `#!/usr/bin/env bash
set -euo pipefail
if [ -n "${FAIL:-}" ] && [[ "$*" == *"$FAIL"* ]]; then echo "gh: failed" >&2; exit 1; fi
case "$*" in
  "api --paginate repos/example/golem/releases?per_page=100") printf '%s' "$PAGES" ;;
  "release delete "*) printf '%s\n' "$*" >> "$GH_DIR/calls" ;;
  *) echo "unexpected gh call: $*" >&2; exit 2 ;;
esac
`

// releasePage is one page of full releases, as the API lists it.
func releasePage(t *testing.T, tags ...string) string {
	t.Helper()
	page := make([]map[string]any, 0, len(tags))
	for _, tag := range tags {
		page = append(page, bloodRelease(tag, false, false))
	}
	return marshalReleases(t, page)
}

func marshalReleases(t *testing.T, releases []map[string]any) string {
	t.Helper()
	out, err := json.Marshal(releases)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func pruneScriptPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(repoRootForGuards(t), ".github", "actions", pruneAction, pruneScript)
}

// runPrune runs the script and returns its output and the tags it deleted.
func runPrune(t *testing.T, env map[string]string) (string, []string, error) {
	t.Helper()
	dir := t.TempDir()
	all := map[string]string{
		"PATH": withPath(fakeBin(t, "gh", fakePruneGh)), envGhDir: dir,
		"REPO": refreshRepo, envKeep: "2", envDelete: gateTrue,
	}
	maps.Copy(all, env)
	out, err := runBash(t, dir, all, pruneScriptPath(t))
	var deleted []string
	for line := range strings.Lines(readIfPresent(filepath.Join(dir, "calls"))) {
		tag, found := strings.CutSuffix(strings.TrimSpace(line), " --repo "+refreshRepo+" --yes")
		if !found {
			t.Errorf("unexpected deletion %q", line)
		}
		deleted = append(deleted, strings.TrimPrefix(tag, "release delete "))
	}
	return out, deleted, err
}

func TestPruneReleases(t *testing.T) {
	unfinished := marshalReleases(t, []map[string]any{
		bloodRelease("1.0.0", true, false), bloodRelease("1.0.1", false, true),
	})
	tests := []struct {
		name  string
		pages string
		keep  string
		want  []string
	}{
		{name: "in version order, not list order", pages: releasePage(t, "1.9.0", "1.10.0", "1.2.0", "1.11.0"),
			want: []string{"1.2.0", "1.9.0"}},
		{name: "over several pages", pages: releasePage(t, "1.4.0", "1.3.0") + releasePage(t, "1.2.0", "1.1.0"),
			want: []string{"1.1.0", "1.2.0"}},
		{name: "the last of each major stays", pages: releasePage(t, "3.1.0", "3.0.0", "2.5.0", "2.4.0", "1.9.9", "1.9.8"),
			want: []string{"1.9.8", "2.4.0"}},
		{name: "as many as are kept", pages: releasePage(t, "1.1.0", "1.0.0")},
		{name: "fewer than are kept", pages: releasePage(t, "1.1.0", "1.0.0"), keep: "20"},
		{name: "tags with a v", pages: releasePage(t, "v0.5.9", "v0.5.10", "v0.5.11"), want: []string{"v0.5.9"}},
		{name: "no releases", pages: "[]"},
		{name: "other tags are left alone", pages: releasePage(t, "1.3.0", "1.2.0", "v1", "vv1.0.0", "plugins/x/1.0.0", "1.0.0-rc.1", "1.0.0\n", "1.0", "01.0.0")},
		{name: "drafts and prereleases are left alone", pages: releasePage(t, "1.3.0", "1.2.0") + unfinished},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{envPages: tt.pages}
			if tt.keep != "" {
				env[envKeep] = tt.keep
			}
			out, deleted, err := runPrune(t, env)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if !slices.Equal(deleted, tt.want) {
				t.Errorf("deleted %v, want %v\n%s", deleted, tt.want, out)
			}
		})
	}
}

func TestPruneReleasesOnlyLists(t *testing.T) {
	out, deleted, err := runPrune(t, map[string]string{
		envPages: releasePage(t, "1.3.0", "1.2.0", "1.1.0", "1.0.0"), envDelete: gateFalse,
	})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(deleted) != 0 {
		t.Errorf("deleted %v", deleted)
	}
	if want := "Would delete 2 releases (nothing was deleted): 1.0.0 1.1.0"; !strings.Contains(out, want) {
		t.Errorf("output has no %q:\n%s", want, out)
	}
}

func TestPruneReleasesFails(t *testing.T) {
	pages := releasePage(t, "1.3.0", "1.2.0", "1.1.0", "1.0.0")
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"no repository", map[string]string{"REPO": ""}, "REPO is not owner/name"},
		{"keep nothing", map[string]string{envKeep: "0"}, "KEEP is '0'"},
		{"keep is not a number", map[string]string{envKeep: "all"}, "KEEP is 'all'"},
		{"delete is not a boolean", map[string]string{envDelete: ""}, "DELETE is ''"},
		{"listing fails", map[string]string{envFail: "--paginate"}, "could not list the releases"},
		{"unreadable listing", map[string]string{envPages: "{"}, "could not read the releases"},
		{"deletion fails", map[string]string{envFail: "release delete"}, "could not delete the release 1.0.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{envPages: pages}
			maps.Copy(env, tt.env)
			out, deleted, err := runPrune(t, env)
			if err == nil {
				t.Errorf("no error:\n%s", out)
			}
			if len(deleted) != 0 {
				t.Errorf("deleted %v", deleted)
			}
			if !strings.Contains(out, tt.want) {
				t.Errorf("output has no %q:\n%s", tt.want, out)
			}
		})
	}
}

// publishedImages are the directories of images/ that have a Dockerfile.
func publishedImages(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(repoRootForGuards(t), "images", "*", "Dockerfile"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no images found: %v", err)
	}
	images := make([]string, 0, len(files))
	for _, file := range files {
		images = append(images, filepath.Base(filepath.Dir(file)))
	}
	return images
}

// TestCIPrunesEveryImage keeps the list in ci.yaml complete.
func TestCIPrunesEveryImage(t *testing.T) {
	job := readCICallerJob(t, ciPruneVersionsJob)
	want := make([]string, 0, 8)
	for _, image := range publishedImages(t) {
		want = append(want, "golem/"+image)
	}
	got := strings.Split(job.With["images"], ",")
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("images = %v, want every image: %v", got, want)
	}
	if got := job.With["delete"]; got != "${{ vars.PRUNE_OLD_VERSIONS == 'true' }}" {
		t.Errorf("delete = %s", got)
	}
	if got := job.With["keep"]; got != "20" {
		t.Errorf("keep = %s, want 20", got)
	}
	if needs := releasePluginNeeds(job.Needs); !slices.Contains(needs, ciPublishReleaseJob) {
		t.Errorf("it does not wait for the release: needs = %v", needs)
	}
}

func TestPruneWorkflowJobs(t *testing.T) {
	tests := []struct {
		job, condition string
		permissions    map[string]string
	}{
		{pruneReleasesJob, "inputs.releases", map[string]string{permissionsContents: "write"}},
		{pruneImagesJob, "inputs.images != ''", map[string]string{permissionsPackages: "write"}},
	}
	for _, tt := range tests {
		t.Run(tt.job, func(t *testing.T) {
			job := readWorkflowJob(t, pruneWorkflow, tt.job)
			if want := "${{ " + tt.condition + " && " + pruneDefaultRef + " }}"; job.If != want {
				t.Errorf("if = %q, want %q", job.If, want)
			}
			if !maps.Equal(job.Permissions, tt.permissions) {
				t.Errorf("permissions = %v, want %v", job.Permissions, tt.permissions)
			}
		})
	}
}

func TestPruneWorkflowImages(t *testing.T) {
	step := findJobStep(t, readWorkflowJob(t, pruneWorkflow, pruneImagesJob), "the image clean-up",
		stepUses("dataaxiom/ghcr-cleanup-action@"))
	with := step.step.With
	for input, want := range map[string]string{
		"use-regex":     gateTrue, // exclude-tags is a wildcard without it
		"keep-n-tagged": "${{ steps.count.outputs.others }}",
		"dry-run":       "${{ !inputs.delete }}",
	} {
		if with[input] != want {
			t.Errorf("%s = %q, want %q", input, with[input], want)
		}
	}
	kept := regexp.MustCompile(with["exclude-tags"])
	for tag, want := range map[string]bool{"1-latest": true, "12-latest": true, "1.21-latest": false, "1.21.0": false} {
		if kept.MatchString(tag) != want {
			t.Errorf("exclude-tags matches %s: %t, want %t", tag, !want, want)
		}
	}
}

func TestPruneImageCount(t *testing.T) {
	step := findJobStep(t, readWorkflowJob(t, pruneWorkflow, pruneImagesJob), "the count", stepWithID("count"))
	for keep, want := range map[string]string{
		"20": "others=19", "2": "others=1", "1": "", "0": "", "": "", "-3": "", "1.5": "", "08": "",
	} {
		t.Run("keep "+keep, func(t *testing.T) {
			env := commandFiles(t)
			env[envKeep] = keep
			out, err := runBash(t, t.TempDir(), env, "-c", step.step.Run)
			if (err != nil) != (want == "") {
				t.Fatalf("error = %v\n%s", err, out)
			}
			if got := strings.TrimSpace(readIfPresent(env["GITHUB_OUTPUT"])); got != want {
				t.Errorf("output = %q, want %q", got, want)
			}
		})
	}
}
