//go:build integration && linux

package integration

// Behaviour tests for image-refresh.yml and .github/scripts/image-refresh.sh,
// against a fake `gh`: no network, token or repository is touched.

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	imageRefreshWorkflow = "image-refresh.yml"
	imageRefreshScript   = "image-refresh.sh"

	refreshFindBlood  = "find-blood"
	refreshRequireApp = "require-app"
	refreshApply      = "apply"
	refreshPublish    = "publish"

	refreshBloodJob = "blood"
	refreshPRJob    = "pull-request"

	refreshDockerfile = "images/build-blood/Dockerfile"
	refreshVersion    = "version.yaml"
	refreshArchive    = "fake archive"
	refreshRepo       = "example/golem"
	refreshRef        = "refs/heads/chore/image-refresh"
	refreshTitle      = "chore: refresh the build images"
	// The commit the fake gh answers with.
	refreshCommit = "cccccccccccccccccccccccccccccccccccccccc"

	envBloodRelease = "BLOOD_RELEASE"
	envBloodSHA256  = "BLOOD_SHA256"
	envGhDir        = "GH_DIR"
	envReleases     = "RELEASES"
	envFail         = "FAIL"
	envExistingRef  = "EXISTING_REF"
	envOpenPulls    = "OPEN_PULLS"
	envTagRefs      = "TAG_REFS"
	envBloodNewest  = "BLOOD_NEWEST"

	releaseTagRefs = `[{"ref":"refs/tags/1.21.9"}]`

	nothingNewer = "There is no Blood release to move to"
	noArchive    = "has an archive blood-X.Y.Z-linux-x86_64.tar.gz"
)

// fakeRefreshGh logs every call to $GH_DIR/calls and keeps each request body in
// $GH_DIR/<method>-<path>. FAIL is a part of the call that must fail.
const fakeRefreshGh = `#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >> "$GH_DIR/calls"
if [ -n "${FAIL:-}" ] && [[ "$*" == *"$FAIL"* ]]; then echo "gh: failed" >&2; exit 1; fi
option() { # option <name> <args...> prints the value after name
  local name="$1"; shift
  while [ $# -gt 0 ]; do
    if [ "$1" = "$name" ]; then printf '%s' "$2"; return; fi
    shift
  done
}
answer() { jq -r "$(option --jq "$@")"; }
commit="$(printf 'c%.0s' {1..40})"
case "$*" in
  "api --paginate repos/anomalyco/blood/releases?per_page=100") printf '%s' "$RELEASES" ;;
  "release download "*) printf 'fake archive' > "$(option --dir "$@")/$(option --pattern "$@")" ;;
  "release verify-asset "*|"pr merge "*) ;;
  *git/matching-refs/tags/*) printf '%s' "${TAG_REFS-[]}" | answer "$@" ;;
  *git/matching-refs/*) printf '%s' "${EXISTING_REF:-[]}" | answer "$@" ;;
  "api --method GET repos/example/golem/pulls "*) printf '%s' "${OPEN_PULLS:-[]}" | answer "$@" ;;
  *"--input -"*)
    path="${4#repos/example/golem/}"
    cat > "$GH_DIR/$3-${path//\//_}"
    printf '{"sha":"%s","ref":"x","number":7}' "${API_SHA-$commit}" | answer "$@" ;;
  *) echo "unexpected gh call: $*" >&2; exit 2 ;;
esac
`

// bloodRelease renders one release as the API lists it.
func bloodRelease(tag string, draft, prerelease bool, assets ...string) map[string]any {
	list := make([]map[string]string, 0, len(assets))
	for _, asset := range assets {
		list = append(list, map[string]string{"name": asset, "state": "uploaded"})
	}
	return map[string]any{"tag_name": tag, "draft": draft, "prerelease": prerelease, "assets": list}
}

// unfinishedRelease has the Linux archive's name, but its upload did not finish.
func unfinishedRelease(version string) map[string]any {
	release := fullRelease(version)
	for _, asset := range release["assets"].([]map[string]string) {
		asset["state"] = "starter"
	}
	return release
}

// fullRelease is a release of version with its Linux archive.
func fullRelease(version string) map[string]any {
	return bloodRelease("v"+version, false, false, "SHA256SUMS.txt", "blood-"+version+"-linux-x86_64.tar.gz")
}

func bloodDockerfile(release, sum string) string {
	return "# build-blood\nARG BASE_IMAGE=example\n" + bloodLines(release, sum) +
		"FROM ${BASE_IMAGE} AS fetch\nARG BLOOD_RELEASE\nARG BLOOD_SHA256\nRUN echo \"${BLOOD_RELEASE}\"\n"
}

func bloodLines(release, sum string) string {
	return "ARG BLOOD_RELEASE=" + release + "\nARG BLOOD_SHA256=" + sum + "\n"
}

func sumOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// refreshFixture is a git repository holding the two files the refresh changes.
type refreshFixture struct {
	dir string
	env map[string]string
}

func newRefreshFixture(t *testing.T, dockerfile, version string) refreshFixture {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(refreshDockerfile)), 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, refreshDockerfile), dockerfile)
	writeFile(t, filepath.Join(dir, refreshVersion), version)
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "chore: fixture")

	env := commandFiles(t)
	env["PATH"] = withPath(fakeBin(t, "gh", fakeRefreshGh))
	env[envGhDir] = t.TempDir()
	env["REPO"] = refreshRepo
	env[envTagRefs] = releaseTagRefs
	return refreshFixture{dir: dir, env: env}
}

// defaultRefreshFixture has Blood 0.0.9 and golem 1.21.9.
func defaultRefreshFixture(t *testing.T) refreshFixture {
	t.Helper()
	return newRefreshFixture(t, bloodDockerfile("0.0.9", sumOf("old")), versionYAML("1.21.9", ""))
}

func (f refreshFixture) run(t *testing.T, command string, env map[string]string) (string, error) {
	t.Helper()
	all := maps.Clone(f.env)
	maps.Copy(all, env)
	return runBash(t, f.dir, all, guardScript(t, imageRefreshScript), command)
}

func (f refreshFixture) file(t *testing.T, name string) string {
	t.Helper()
	return readFile(t, filepath.Join(f.dir, name))
}

func (f refreshFixture) calls() string {
	return readIfPresent(filepath.Join(f.env[envGhDir], "calls"))
}

// request decodes the body sent to the API for <method>-<path>.
func (f refreshFixture) request(t *testing.T, name string, into any) {
	t.Helper()
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(f.env[envGhDir], name))), into); err != nil {
		t.Fatalf("request %s: %v", name, err)
	}
}

func TestImageRefreshFindBlood(t *testing.T) {
	otherTool := bloodRelease("bgrep-v9.9.9", false, false, "blood-9.9.9-linux-x86_64.tar.gz")
	cases := []struct {
		name        string
		releases    []map[string]any
		fail        string
		wantFail    bool
		want        string
		wantVersion string
		wantNewest  string // defaults to wantVersion, else the current 0.0.9
	}{
		{name: "newer, compared as numbers", releases: []map[string]any{fullRelease("0.0.9"), fullRelease("0.0.10"), fullRelease("0.0.8")},
			want: "Blood 0.0.10 is newer than 0.0.9", wantVersion: "0.0.10"},
		{name: "a higher minor beats a higher patch", releases: []map[string]any{fullRelease("0.0.30"), fullRelease("0.1.0")},
			want: "Blood 0.1.0", wantVersion: "0.1.0"},
		{name: "same version", releases: []map[string]any{fullRelease("0.0.9")}, want: nothingNewer},
		{name: "never down", releases: []map[string]any{fullRelease("0.0.8")}, want: nothingNewer, wantNewest: "0.0.8"},
		{name: "other tools", releases: []map[string]any{otherTool, fullRelease("0.0.9")}, want: nothingNewer},
		{name: "other tools only", releases: []map[string]any{otherTool}, wantFail: true, want: noArchive},
		{name: "draft and prerelease", releases: []map[string]any{
			bloodRelease("v0.0.12", true, false, "blood-0.0.12-linux-x86_64.tar.gz"),
			bloodRelease("v0.0.11", false, true, "blood-0.0.11-linux-x86_64.tar.gz"), fullRelease("0.0.9")}, want: nothingNewer},
		{name: "newest without the archive", releases: []map[string]any{
			bloodRelease("v0.0.11", false, false, "blood-0.0.11-macos-arm64.tar.gz"), fullRelease("0.0.10")},
			want: "::warning::Blood 0.0.11 has no linux-x86_64.tar.gz archive", wantVersion: "0.0.10", wantNewest: "0.0.11"},
		{name: "newer without the archive, nothing else newer", releases: []map[string]any{
			bloodRelease("v0.0.11", false, false, "blood-0.0.11-macos-arm64.tar.gz"), fullRelease("0.0.9")},
			want: nothingNewer, wantNewest: "0.0.11"},
		{name: "archive not uploaded", releases: []map[string]any{unfinishedRelease("0.0.11"), fullRelease("0.0.10")},
			want: "::warning::Blood 0.0.11 has no", wantVersion: "0.0.10", wantNewest: "0.0.11"},
		{name: "no archive at all", releases: []map[string]any{bloodRelease("v0.0.11", false, false, "other.tar.gz")},
			wantFail: true, want: noArchive},
		{name: "malformed tags", releases: []map[string]any{
			fullRelease("0.0.10-rc.1"), fullRelease("0.0.010"), fullRelease("0.11"), fullRelease("0.0.11;id"),
			fullRelease("0.0.11$(id)"), fullRelease("0.0.11\n"), fullRelease("0.0.9999999999"), fullRelease("0.0.9")}, want: nothingNewer},
		{name: "no releases", releases: []map[string]any{}, wantFail: true, want: noArchive},
		{name: "listing fails", fail: "--paginate", wantFail: true, want: "could not list the releases"},
		{name: "unreadable listing", wantFail: true, want: "could not read the releases"},
		{name: "download fails", releases: []map[string]any{fullRelease("0.0.10")}, fail: "release download",
			wantFail: true, want: "could not download"},
		{name: "verification fails", releases: []map[string]any{fullRelease("0.0.10")}, fail: "verify-asset",
			wantFail: true, want: "is not the file that Blood 0.0.10 was released with"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := defaultRefreshFixture(t)
			releases, err := json.Marshal(tc.releases)
			if err != nil {
				t.Fatal(err)
			}
			out, err := f.run(t, refreshFindBlood, map[string]string{envReleases: string(releases), envFail: tc.fail})
			requireOutcome(t, out, err, tc.wantFail, tc.want)

			wantOutput, wantCall := "", ""
			if !tc.wantFail {
				wantOutput = findBloodOutput(tc.wantVersion, tc.wantNewest)
			}
			if tc.wantVersion != "" {
				wantCall = "release verify-asset v" + tc.wantVersion + " "
			}
			requireFindBloodResult(t, f, wantOutput, wantCall)
		})
	}
}

// requireFindBloodResult also expects the download directory to be gone.
func requireFindBloodResult(t *testing.T, f refreshFixture, output, call string) {
	t.Helper()
	if got := readIfPresent(f.env[envGithubOutput]); got != output {
		t.Errorf("outputs = %q, want %q", got, output)
	}
	requireContains(t, "gh calls", f.calls(), call)
	if left, _ := filepath.Glob(filepath.Join(f.env[envRunnerTemp], "image-refresh.*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// findBloodOutput is what find-blood writes. An empty moved means the fixture's
// own pair is kept.
func findBloodOutput(moved, newest string) string {
	release, sum := moved, sumOf(refreshArchive)
	if moved == "" {
		release, sum = "0.0.9", sumOf("old")
	}
	return "blood_release=" + release + "\nblood_sha256=" + sum +
		"\nblood_newest=" + cmp.Or(newest, release) + "\n"
}

// TestImageRefreshRefusesAnUnexpectedDockerfile: each line must be there exactly
// once, in the contract's form, for both commands that read them.
func TestImageRefreshRefusesAnUnexpectedDockerfile(t *testing.T) {
	sum := sumOf("old")
	good := bloodLines("0.0.9", sum)
	releases, err := json.Marshal([]map[string]any{fullRelease("0.0.10")})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, dockerfile, want string }{
		{name: "no release line", dockerfile: "ARG BLOOD_SHA256=" + sum + "\n", want: "exactly one line 'ARG BLOOD_RELEASE=...'"},
		{name: "no hash line", dockerfile: "ARG BLOOD_RELEASE=0.0.9\n", want: "exactly one line 'ARG BLOOD_SHA256=...'"},
		{name: "release line twice", dockerfile: good + "ARG BLOOD_RELEASE=0.0.9\n", want: "found 2"},
		{name: "hash line twice", dockerfile: good + "ARG BLOOD_SHA256=" + sum + "\n", want: "found 2"},
		{name: "malformed release", dockerfile: bloodLines("latest", sum), want: "malformed"},
		{name: "malformed hash", dockerfile: bloodLines("0.0.9", "abc"), want: "malformed"},
	}
	for _, tc := range cases {
		for _, command := range []string{refreshFindBlood, refreshApply} {
			t.Run(tc.name+"/"+command, func(t *testing.T) {
				f := newRefreshFixture(t, tc.dockerfile, versionYAML("1.0.0", ""))
				out, err := f.run(t, command, map[string]string{
					envReleases: string(releases), envBloodRelease: "0.0.10", envBloodSHA256: sumOf("new"),
				})
				requireOutcome(t, out, err, true, tc.want)
				if got := f.file(t, refreshDockerfile); got != tc.dockerfile {
					t.Errorf("Dockerfile changed:\n%s", got)
				}
			})
		}
	}
}

func TestImageRefreshApply(t *testing.T) {
	oldSum, newSum := sumOf("old"), sumOf("new")
	unchanged := bloodDockerfile("0.0.9", oldSum)
	cases := []struct {
		name           string
		version        string
		release        string
		sum            string
		wantFail       bool
		want           string
		wantDockerfile string
		wantVersion    string
	}{
		{name: "new Blood", release: "0.0.10", sum: newSum, want: "1.21.9 -> 1.21.10",
			wantDockerfile: bloodDockerfile("0.0.10", newSum), wantVersion: versionYAML("1.21.10", "")},
		{name: "no new Blood", release: "0.0.9", sum: oldSum, want: "1.21.9 -> 1.21.10", wantVersion: versionYAML("1.21.10", "")},
		{name: "nothing handed over", wantFail: true, want: "BLOOD_RELEASE is not a version"},
		{name: "main has caught up", release: "0.0.9", sum: newSum, want: "is not newer", wantVersion: versionYAML("1.21.10", "")},
		{name: "never down", release: "0.0.8", sum: newSum, want: "is not newer", wantVersion: versionYAML("1.21.10", "")},
		{name: "release without hash", release: "0.0.10", wantFail: true, want: "BLOOD_SHA256 is not a sha256"},
		{name: "hash without release", sum: newSum, wantFail: true, want: "BLOOD_RELEASE is not a version"},
		{name: "release with a sed command", release: "0.0.10/e id", sum: newSum, wantFail: true, want: "is not a version"},
		{name: "release with a second line", release: "0.0.10\nRUN id", sum: newSum, wantFail: true, want: "is not a version"},
		{name: "hash with a second line", release: "0.0.10", sum: newSum + "\nRUN id", wantFail: true, want: "is not a sha256"},
		{name: "no patch", version: "major: 1\nminor: 2\n", release: "0.0.9", sum: oldSum, wantFail: true, want: "exactly one line 'patch: ...'"},
		{name: "patch twice", version: versionYAML("1.0.0", "patch: 1"), release: "0.0.9", sum: oldSum, wantFail: true, want: "found 2"},
		{name: "malformed patch", version: versionYAML("1.0.x", ""), release: "0.0.9", sum: oldSum, wantFail: true, want: "malformed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.version == "" {
				tc.version = versionYAML("1.21.9", "")
			}
			if tc.wantDockerfile == "" {
				tc.wantDockerfile = unchanged
			}
			if tc.wantFail {
				tc.wantVersion = tc.version
			}
			f := newRefreshFixture(t, unchanged, tc.version)
			out, err := f.run(t, refreshApply, map[string]string{envBloodRelease: tc.release, envBloodSHA256: tc.sum})
			requireOutcome(t, out, err, tc.wantFail, tc.want)
			requireRefreshFile(t, f, refreshDockerfile, tc.wantDockerfile)
			requireRefreshFile(t, f, refreshVersion, tc.wantVersion)
		})
	}
}

func requireRefreshFile(t *testing.T, f refreshFixture, name, want string) {
	t.Helper()
	if got := f.file(t, name); got != want {
		t.Errorf("%s =\n%s\nwant\n%s", name, got, want)
	}
}

func TestImageRefreshRequireApp(t *testing.T) {
	const idSecret, keySecret = "IMAGE_REFRESH_APP_ID", "IMAGE_REFRESH_APP_PRIVATE_KEY"
	cases := []struct {
		name, id, key, want string
		wantFail            bool
	}{
		{name: "both", id: "true", key: "true"},
		{name: "none", id: "false", key: "false", wantFail: true, want: "missing repository secret(s): " + idSecret + " " + keySecret + "."},
		{name: "no id", id: "false", key: "true", wantFail: true, want: "secret(s): " + idSecret + "."},
		{name: "no key", id: "true", wantFail: true, want: "secret(s): " + keySecret + "."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := defaultRefreshFixture(t).run(t, refreshRequireApp,
				map[string]string{"APP_ID_SET": tc.id, "APP_PRIVATE_KEY_SET": tc.key})
			requireOutcome(t, out, err, tc.wantFail, tc.want)
		})
	}
}

// openPull is an open pull request from head's chore/image-refresh.
func openPull(number, head string) string {
	return `[{"number":` + number + `,"head":{"repo":{"full_name":"` + head + `"}},"base":{"repo":{"full_name":"` + refreshRepo + `"}}}]`
}

func TestImageRefreshPublish(t *testing.T) {
	const noBlood = "Blood stays at 0.0.9"
	const (
		neverMerged = "Last week's refresh never merged: pull request #7"
		notReleased = "main is at 1.21.9, which has no release tag"
	)
	existingRef := `[{"ref":"` + refreshRef + `"}]`
	cases := []struct {
		name      string
		release   string
		newest    string // defaults to the Blood the pull request ends up with
		env       map[string]string
		refCall   string
		pullCall  string
		wantTitle string
		wantBody  string
		wantFail  string // publish does all of it, then fails with this
	}{
		{name: "first, with a new Blood", release: "0.0.10", refCall: "POST-git_refs", pullCall: "POST-pulls",
			wantTitle: refreshTitle + " and move Blood to 0.0.10", wantBody: "Blood moves from 0.0.9 to [0.0.10]("},
		{name: "first, same Blood", refCall: "POST-git_refs", pullCall: "POST-pulls",
			wantTitle: refreshTitle, wantBody: noBlood},
		{name: "newer Blood without the archive", newest: "0.0.11", refCall: "POST-git_refs", pullCall: "POST-pulls",
			wantTitle: refreshTitle, wantBody: "Blood stays at 0.0.9. Blood [0.0.11]("},
		{name: "moves, but a newer one lacks the archive", release: "0.0.10", newest: "0.0.11", refCall: "POST-git_refs",
			pullCall: "POST-pulls", wantTitle: refreshTitle + " and move Blood to 0.0.10", wantBody: "is newer than 0.0.10, but has no linux-x86_64 archive"},
		{name: "replaces an open one", env: map[string]string{envExistingRef: existingRef, envOpenPulls: openPull("7", refreshRepo)},
			refCall: "PATCH-git_refs_heads_chore_image-refresh", pullCall: "PATCH-pulls_7",
			wantTitle: refreshTitle, wantBody: noBlood, wantFail: neverMerged},
		{name: "main was not released", env: map[string]string{envTagRefs: `[{"ref":"refs/tags/1.21.90"}]`},
			refCall: "POST-git_refs", pullCall: "POST-pulls", wantTitle: refreshTitle, wantBody: noBlood, wantFail: notReleased},
		{name: "open, and main was not released", env: map[string]string{
			envExistingRef: existingRef, envOpenPulls: openPull("7", refreshRepo), envTagRefs: "[]"},
			refCall: "PATCH-git_refs_heads_chore_image-refresh", pullCall: "PATCH-pulls_7",
			wantTitle: refreshTitle, wantBody: noBlood, wantFail: neverMerged},
		{name: "ignores a longer branch name and a fork", env: map[string]string{
			envExistingRef: `[{"ref":"` + refreshRef + `-2"}]`, envOpenPulls: openPull("66", "fork/golem")},
			refCall: "POST-git_refs", pullCall: "POST-pulls", wantTitle: refreshTitle, wantBody: noBlood},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := appliedRefreshFixture(t, tc.release)
			env := map[string]string{envBloodNewest: cmp.Or(tc.newest, tc.release, "0.0.9")}
			maps.Copy(env, tc.env)
			out, err := f.run(t, refreshPublish, env)
			requireOutcome(t, out, err, tc.wantFail != "", cmp.Or(tc.wantFail, "releases 1.21.10"))

			requireRefreshCommit(t, f, tc.wantTitle)
			requireBranchRequest(t, f, tc.refCall)
			requirePullRequest(t, f, tc.pullCall, tc.wantTitle, tc.wantBody)
			requireContains(t, "gh calls", f.calls(), "-f head=example:chore/image-refresh",
				"pr merge 7 --repo "+refreshRepo+" --auto --rebase --match-head-commit "+refreshCommit)
		})
	}
}

// appliedRefreshFixture is the default one after apply, with Blood moved to
// release unless that is empty.
func appliedRefreshFixture(t *testing.T, release string) refreshFixture {
	t.Helper()
	f := defaultRefreshFixture(t)
	env := map[string]string{envBloodRelease: "0.0.9", envBloodSHA256: sumOf("old")}
	if release != "" {
		env = map[string]string{envBloodRelease: release, envBloodSHA256: sumOf("new")}
	}
	if out, err := f.run(t, refreshApply, env); err != nil {
		t.Fatalf("apply: %v\n%s", err, out)
	}
	return f
}

// requireBranchRequest: an existing branch is forced, a missing one created.
func requireBranchRequest(t *testing.T, f refreshFixture, call string) {
	t.Helper()
	var ref struct {
		SHA   string
		Force bool
	}
	f.request(t, call, &ref)
	if ref.SHA != refreshCommit || ref.Force != strings.HasPrefix(call, "PATCH") {
		t.Errorf("branch request = %+v", ref)
	}
}

// requirePullRequest also holds the title to the repository's own check.
func requirePullRequest(t *testing.T, f refreshFixture, call, title, body string) {
	t.Helper()
	var pull struct{ Title, Body string }
	f.request(t, call, &pull)
	if pull.Title != title {
		t.Errorf("title = %q, want %q", pull.Title, title)
	}
	requireContains(t, "body", pull.Body, body, "released as 1.21.10 (from 1.21.9)")

	out, err := runBash(t, f.dir, map[string]string{envPRTitle: pull.Title}, guardScript(t, prTitleScript))
	requireOutcome(t, out, err, false, "")
}

// requireRefreshCommit checks that the commit holds the two files as they are in
// the work tree, and nothing else.
func requireRefreshCommit(t *testing.T, f refreshFixture, message string) {
	t.Helper()
	var tree struct {
		BaseTree string `json:"base_tree"`
		Tree     []struct{ Path, Mode, Type, Content string }
	}
	f.request(t, "POST-git_trees", &tree)
	if len(tree.Tree) != 2 || tree.BaseTree == "" {
		t.Fatalf("tree request = %+v", tree)
	}
	for i, path := range []string{refreshDockerfile, refreshVersion} {
		entry := tree.Tree[i]
		if entry.Path != path || entry.Mode != "100644" || entry.Type != "blob" || entry.Content != f.file(t, path) {
			t.Errorf("tree entry %d = %+v, want %s as it is in the work tree", i, entry, path)
		}
	}
	var commit struct {
		Message string
		Parents []string
	}
	f.request(t, "POST-git_commits", &commit)
	if commit.Message != message || len(commit.Parents) != 1 {
		t.Errorf("commit request = %+v, want message %q and one parent", commit, message)
	}
}

func TestImageRefreshPublishFails(t *testing.T) {
	cases := []struct {
		name      string
		env       map[string]string
		skipApply bool
		want      string
	}{
		{name: "nothing applied", skipApply: true, want: "run apply first"},
		{name: "no repository", env: map[string]string{"REPO": ""}, want: "REPO is not owner/name"},
		{name: "no newest Blood", env: map[string]string{envBloodNewest: ""}, want: "BLOOD_NEWEST is not a version"},
		{name: "newest Blood with a second line", env: map[string]string{envBloodNewest: "0.0.10\nid"}, want: "BLOOD_NEWEST is not a version"},
		{name: "tree refused", env: map[string]string{envFail: "git/trees"}, want: "gh: failed"},
		{name: "commit refused", env: map[string]string{envFail: "git/commits"}, want: "gh: failed"},
		{name: "no sha in the answer", env: map[string]string{"API_SHA": ""}, want: "returned no tree"},
		{name: "branch lookup fails", env: map[string]string{envFail: "matching-refs/heads"}, want: "gh: failed"},
		{name: "branch refused", env: map[string]string{envFail: "POST repos/example/golem/git/refs"}, want: "gh: failed"},
		{name: "pull request lookup fails", env: map[string]string{envFail: "GET repos/example/golem/pulls"}, want: "gh: failed"},
		{name: "pull request refused", env: map[string]string{envFail: "POST repos/example/golem/pulls"}, want: "gh: failed"},
		{name: "auto-merge refused", env: map[string]string{envFail: "pr merge"}, want: "gh: failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := defaultRefreshFixture(t)
			if !tc.skipApply {
				f = appliedRefreshFixture(t, "")
			}
			env := map[string]string{envBloodNewest: "0.0.9"}
			maps.Copy(env, tc.env)
			out, err := f.run(t, refreshPublish, env)
			requireOutcome(t, out, err, true, tc.want)
			if tc.env[envFail] != "pr merge" && strings.Contains(f.calls(), "pr merge") {
				t.Errorf("a failed run turned on auto-merge:\n%s", f.calls())
			}
		})
	}
}

// TestImageRefreshTagLookupFails: the failure is not read as a missing or an
// existing tag, and what is already known is still reported.
func TestImageRefreshTagLookupFails(t *testing.T) {
	out, err := appliedRefreshFixture(t, "").run(t, refreshPublish, map[string]string{
		envBloodNewest: "0.0.9", envOpenPulls: openPull("7", refreshRepo), envFail: "matching-refs/tags"})
	requireOutcome(t, out, err, true, "could not look up the release tag 1.21.9. Last week's refresh never merged")
	if strings.Contains(out, "has no release tag") {
		t.Errorf("a failed lookup was read as a missing tag:\n%s", out)
	}
}

func TestImageRefreshUnknownCommand(t *testing.T) {
	out, err := defaultRefreshFixture(t).run(t, "other", nil)
	requireOutcome(t, out, err, true, "usage:")
}

// TestImageRefreshWorkflowKeepsTheAppTokenApart pins what the workflow's safety
// rests on: the job that handles the release has no secret, and the App's token
// is asked for after the checks, with two permissions, for the last step only.
func TestImageRefreshWorkflowKeepsTheAppTokenApart(t *testing.T) {
	doc := readChecksDoc(t, imageRefreshWorkflow)
	triggers := slices.Sorted(maps.Keys(doc.On))
	if !slices.Equal(triggers, []string{"schedule", "workflow_dispatch"}) {
		t.Errorf("on = %v", triggers)
	}
	if len(doc.Permissions) != 0 {
		t.Errorf("workflow permissions = %v, want none", doc.Permissions)
	}
	for name, job := range doc.Jobs {
		requireReadOnly(t, name, job.Permissions)
		for _, step := range job.Steps {
			requireSafeStep(t, step)
		}
	}
	requireNoSecrets(t, doc.Jobs[refreshBloodJob].Steps)
	requirePullRequestSteps(t, doc.Jobs[refreshPRJob].Steps)
}

func requireNoSecrets(t *testing.T, steps []jobStep) {
	t.Helper()
	for _, step := range steps {
		for _, values := range []map[string]string{step.Env, step.With} {
			for name, value := range values {
				if strings.Contains(value, "secrets.") {
					t.Errorf("step %q of the download job reads a secret in %s", step.label(), name)
				}
			}
		}
	}
}

// requirePullRequestSteps: the token comes after the checks, and only publish
// gets it.
func requirePullRequestSteps(t *testing.T, steps []jobStep) {
	t.Helper()
	var order []string
	for _, step := range steps {
		switch {
		case strings.HasPrefix(step.Uses, "actions/create-github-app-token@"):
			order = append(order, "token")
			requireTokenRequest(t, step.With)
		case step.Run != "":
			order = append(order, step.Run[strings.LastIndex(step.Run, " ")+1:])
		}
		if usesToken := strings.Contains(step.Env["GH_TOKEN"], "steps.app.outputs.token"); usesToken != strings.HasSuffix(step.Run, refreshPublish) {
			t.Errorf("step %q: App token = %v", step.label(), usesToken)
		}
	}
	if want := []string{refreshRequireApp, refreshApply, "token", refreshPublish}; !slices.Equal(order, want) {
		t.Errorf("steps = %v, want %v", order, want)
	}
}

// TestImageRefreshWorkflowHandsOverBlood: a mistyped or missing name here gives
// an empty value at run time, not an error.
func TestImageRefreshWorkflowHandsOverBlood(t *testing.T) {
	doc := readChecksDoc(t, imageRefreshWorkflow)
	requireValues(t, "outputs", doc.Jobs[refreshBloodJob].Outputs, map[string]string{
		"release": "${{ steps.find.outputs.blood_release }}",
		"sha256":  "${{ steps.find.outputs.blood_sha256 }}",
		"newest":  "${{ steps.find.outputs.blood_newest }}",
	})
	if id := doc.stepByName(t, refreshBloodJob, "Find and verify the newest Blood release").ID; id != "find" {
		t.Errorf("find-blood step id = %q", id)
	}
	requireValues(t, "apply env", doc.stepByName(t, refreshPRJob, "Change the versions").Env, map[string]string{
		envBloodRelease: "${{ needs.blood.outputs.release }}",
		envBloodSHA256:  "${{ needs.blood.outputs.sha256 }}",
	})
	requireValues(t, "publish env", doc.stepByName(t, refreshPRJob, "Push the branch and open the pull request").Env, map[string]string{
		"GH_TOKEN":     "${{ steps.app.outputs.token }}",
		"REPO":         "${{ github.repository }}",
		envBloodNewest: "${{ needs.blood.outputs.newest }}",
	})

	var needs struct {
		Jobs map[string]struct {
			Needs any `yaml:"needs"`
		} `yaml:"jobs"`
	}
	path := filepath.Join(repoRootForGuards(t), ".github", "workflows", imageRefreshWorkflow)
	if err := yaml.Unmarshal([]byte(readFile(t, path)), &needs); err != nil {
		t.Fatal(err)
	}
	if got := needs.Jobs[refreshPRJob].Needs; got != refreshBloodJob {
		t.Errorf("%s needs %v, want %s", refreshPRJob, got, refreshBloodJob)
	}
}

func requireValues(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	if !maps.Equal(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// requireTokenRequest: two permissions, and no owner or repositories, which
// keeps the token to this repository.
func requireTokenRequest(t *testing.T, with map[string]string) {
	t.Helper()
	want := map[string]string{
		"client-id":                "${{ secrets.IMAGE_REFRESH_APP_ID }}",
		"private-key":              "${{ secrets.IMAGE_REFRESH_APP_PRIVATE_KEY }}",
		"permission-contents":      "write",
		"permission-pull-requests": "write",
	}
	if !maps.Equal(with, want) {
		t.Errorf("token request = %v, want %v", with, want)
	}
}
