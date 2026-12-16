//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	golemReleaseDir  = "golem-release"
	golemReleaseSh   = "golem-release.sh"
	verifyAssetsSh   = "verify-release-assets.sh"
	releaseTestRepo  = "example/golem"
	releaseServerURL = "https://github.example"
)

// gitIn runs git in dir with an isolated identity and config.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + actionSystemPath, "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// releaseSandbox is an action sandbox whose work dir is a clone with an
// origin holding the tag 1.0.0 and two commits after it.
func releaseSandbox(t *testing.T) *actionSandbox {
	t.Helper()
	s := newActionSandbox(t)
	work := filepath.Join(s.dir, "work")
	origin := filepath.Join(s.dir, "origin.git")
	gitIn(t, s.dir, "init", "-q", "--bare", origin)
	gitIn(t, work, "init", "-q")
	gitIn(t, work, "commit", "-q", "--allow-empty", "-m", "first")
	gitIn(t, work, "tag", "1.0.0")
	gitIn(t, work, "commit", "-q", "--allow-empty", "-m", "feat: second")
	gitIn(t, work, "commit", "-q", "--allow-empty", "-m", "fix: third")
	gitIn(t, work, "remote", "add", "origin", origin)
	gitIn(t, work, "push", "-q", "origin", "HEAD:refs/heads/main", "refs/tags/1.0.0")
	s.env["GITHUB_REPOSITORY"] = releaseTestRepo
	s.env["GITHUB_SERVER_URL"] = releaseServerURL
	return s
}

func TestGolemReleaseCheckTag(t *testing.T) {
	cases := []struct {
		tag  string
		want string
	}{
		{tag: "1.0.0", want: "exists=true"},
		{tag: "1.1.0", want: "exists=false"},
	}
	for _, tc := range cases {
		t.Run(tc.tag, func(t *testing.T) {
			s := releaseSandbox(t)
			s.env["VERSION_TAG"] = tc.tag
			run := s.run(golemReleaseDir, golemReleaseSh, "check-tag")
			requireSuccess(t, run)
			if strings.TrimSpace(run.output) != tc.want {
				t.Errorf("GITHUB_OUTPUT = %q, want %q", run.output, tc.want)
			}
		})
	}
	t.Run("an unreachable origin fails", func(t *testing.T) {
		s := releaseSandbox(t)
		gitIn(t, filepath.Join(s.dir, "work"), "remote", "set-url", "origin", filepath.Join(s.dir, "gone.git"))
		s.env["VERSION_TAG"] = "1.0.0"
		run := s.run(golemReleaseDir, golemReleaseSh, "check-tag")
		requireFailure(t, run, "Could not query origin")
		if run.output != "" {
			t.Errorf("GITHUB_OUTPUT = %q, want none: the tag's existence is unknown", run.output)
		}
	})
	for _, bad := range []string{"", "1.0.0 --upload-pack=x", "-1.0.0", "1.0.0\n::warning::injected"} {
		t.Run("refuses "+bad, func(t *testing.T) {
			s := releaseSandbox(t)
			s.env["VERSION_TAG"] = bad
			run := s.run(golemReleaseDir, golemReleaseSh, "check-tag")
			requireFailure(t, run, "not a valid release tag")
			requireNoInjectedCommand(t, run.out, "::warning::injected")
		})
	}
}

func TestGolemReleaseCheckTagReleaseShape(t *testing.T) {
	cases := []struct {
		tag       string
		isRelease string
		ok        bool
	}{
		{tag: "1.1.0", isRelease: "true", ok: true},
		{tag: "v10.20.30", isRelease: "true", ok: true},
		{tag: "1.1.0-alpha.1", isRelease: "true"},
		{tag: "1.1", isRelease: "true"},
		{tag: "1.1.0.1", isRelease: "true"},
		{tag: "x1.1.0", isRelease: "true"},
		{tag: "1.1.0-alpha.1", isRelease: "True"},
		{tag: "1.1.0-alpha.1", isRelease: "TRUE"},
		{tag: "1.1.0", isRelease: "True", ok: true},
		{tag: "1.1.0-alpha.1", isRelease: "false", ok: true},
	}
	for _, tc := range cases {
		t.Run(tc.tag+" is_release="+tc.isRelease, func(t *testing.T) {
			s := releaseSandbox(t)
			s.env["VERSION_TAG"] = tc.tag
			// What the action's `inputs.is_release == 'true'` hands the script:
			// GitHub compares strings ignoring case.
			s.env["IS_RELEASE"] = strconv.FormatBool(strings.EqualFold(tc.isRelease, "true"))
			run := s.run(golemReleaseDir, golemReleaseSh, "check-tag")
			if !tc.ok {
				requireFailure(t, run, "is_release is 'true' but version_tag")
				return
			}
			requireSuccess(t, run)
		})
	}
}

// TestGolemReleaseActionPassesIsReleaseToCheckTag keeps the shape check above
// wired into the action: without the env the script never sees is_release.
func TestGolemReleaseActionPassesIsReleaseToCheckTag(t *testing.T) {
	for _, step := range readCompositeAction(t, golemReleaseDir).Runs.Steps {
		if commandsMention(step.commands(), golemReleaseSh+`" check-tag`) {
			if got, want := step.Env["IS_RELEASE"], "${{ inputs.is_release == 'true' }}"; got != want {
				t.Errorf("check-tag IS_RELEASE = %q, want %q", got, want)
			}
			return
		}
	}
	t.Fatal("golem-release has no check-tag step")
}

const pruneReleases = `[
 {"id": 1, "tag_name": "1.1.0-alpha.1.ha", "prerelease": true},
 {"id": 2, "tag_name": "1.1.0-alpha.2.hb", "prerelease": true},
 {"id": 3, "tag_name": "1.1.0", "prerelease": false},
 {"id": 4, "tag_name": "1.10.0-alpha.1.hc", "prerelease": true},
 {"id": 5, "tag_name": "v1.1.0-alpha.3.hd", "prerelease": true},
 {"id": 6, "tag_name": "1.1.0-lts", "prerelease": false},
 {"id": 7, "tag_name": "1.1.1-alpha.1", "prerelease": true},
 {"id": 8, "tag_name": "1.1.10-alpha.1", "prerelease": true}
]`

func TestGolemReleasePrune(t *testing.T) {
	cases := []struct {
		name    string
		tag     string
		failDel string
		deleted []string
		kept    []string
		report  string
	}{
		{name: "prerelease keeps only itself", tag: "1.1.0-alpha.2.hb", deleted: []string{"1.1.0-alpha.1.ha"},
			kept: []string{"1.1.0-alpha.2.hb", "1.1.0", "1.1.0-lts", "1.10.0-alpha.1.hc", "v1.1.0-alpha.3.hd"}, report: "Removed 1 "},
		{name: "release removes every prerelease of its version", tag: "1.1.0",
			deleted: []string{"1.1.0-alpha.1.ha", "1.1.0-alpha.2.hb"},
			kept:    []string{"1.1.0", "1.1.0-lts", "1.10.0-alpha.1.hc", "v1.1.0-alpha.3.hd"}, report: "Removed 2 "},
		{name: "a version is not a prefix of a longer one", tag: "1.1.1", deleted: []string{"1.1.1-alpha.1"},
			kept: []string{"1.1.10-alpha.1"}, report: "Removed 1 "},
		{name: "v prefix matches only v tags", tag: "v1.1.0", deleted: []string{"v1.1.0-alpha.3.hd"},
			kept: []string{"1.1.0-alpha.1.ha", "1.1.0-alpha.2.hb"}, report: "Removed 1 "},
		{name: "a failed delete warns and continues", tag: "1.1.0", failDel: "releases/1",
			deleted: []string{"1.1.0-alpha.2.hb"}, report: "Removed 1 "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := releaseSandbox(t)
			s.env["VERSION_TAG"] = tc.tag
			s.env["FAKE_GH_RELEASES"] = s.write("releases.json", pruneReleases)
			s.env["FAKE_GH_FAIL_DELETE"] = tc.failDel
			run := s.run(golemReleaseDir, golemReleaseSh, "prune")
			requireSuccess(t, run)
			deletes := deleteCalls(run.log)
			for _, tag := range tc.deleted {
				if !strings.Contains(deletes, "git/refs/tags/"+tag+"\n") {
					t.Errorf("%s was not deleted; DELETE calls:\n%s", tag, deletes)
				}
			}
			for _, keep := range tc.kept {
				if !strings.Contains(pruneReleases, `"`+keep+`"`) {
					t.Fatalf("%s is not a tag of the fixture", keep)
				}
				if strings.Contains(deletes, "git/refs/tags/"+keep+"\n") {
					t.Errorf("%s must be kept; DELETE calls:\n%s", keep, deletes)
				}
			}
			if !strings.Contains(run.out, tc.report) {
				t.Errorf("want %q in the output:\n%s", tc.report, run.out)
			}
			if tc.failDel != "" && !strings.Contains(run.out, "::warning::Failed to delete") {
				t.Errorf("a failed delete must warn:\n%s", run.out)
			}
		})
	}
}

// deleteCalls returns the DELETE calls the fake gh logged, one per line.
func deleteCalls(log string) string {
	var b strings.Builder
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, "-X DELETE") {
			_, _ = b.WriteString(line + "\n")
		}
	}
	return b.String()
}

func TestGolemReleasePruneToleratesAListingFailure(t *testing.T) {
	s := releaseSandbox(t)
	s.env["VERSION_TAG"] = "1.1.0"
	s.env["FAKE_GH_API_FAIL"] = "1"
	run := s.run(golemReleaseDir, golemReleaseSh, "prune")
	requireSuccess(t, run)
	if !strings.Contains(run.out, "::warning::Failed to list releases") {
		t.Errorf("want a warning:\n%s", run.out)
	}
}

func TestGolemReleaseNeedsTheRepository(t *testing.T) {
	for _, command := range []string{"prune", "notes", "summary"} {
		t.Run(command, func(t *testing.T) {
			s := newActionSandbox(t)
			s.env["VERSION_TAG"] = "1.1.0"
			s.env["GITHUB_REPOSITORY"] = "not a repo"
			requireFailure(t, s.run(golemReleaseDir, golemReleaseSh, command), "GITHUB_REPOSITORY")
		})
	}
	t.Run("no command", func(t *testing.T) {
		requireFailure(t, newActionSandbox(t).run(golemReleaseDir, golemReleaseSh), "usage")
	})
}

func TestGolemReleaseNotes(t *testing.T) {
	cases := []struct {
		name     string
		releases string
		noGit    bool
		want     []string
		notWant  []string
	}{
		{name: "since the previous stable release",
			releases: `[{"tag_name":"1.1.0","prerelease":false},{"tag_name":"1.1.0-alpha.1","prerelease":true},{"tag_name":"1.0.0","prerelease":false}]`,
			want:     []string{"## What's Changed", "- feat: second", "- fix: third", releaseServerURL + "/" + releaseTestRepo + "/compare/1.0.0...1.1.0"},
			notWant:  []string{"- first"}},
		{name: "falls back to a prerelease",
			releases: `[{"tag_name":"1.0.0","prerelease":true}]`,
			want:     []string{"/compare/1.0.0...1.1.0"}},
		{name: "no previous release lists recent commits",
			releases: `[]`,
			want:     []string{"- first", "- fix: third", "/commits/1.1.0"}},
		{name: "no history at all",
			releases: `[]`, noGit: true,
			want: []string{"- Release 1.1.0"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var s *actionSandbox
			if tc.noGit {
				s = newActionSandbox(t)
				s.env["GITHUB_REPOSITORY"] = releaseTestRepo
				s.env["GITHUB_SERVER_URL"] = releaseServerURL
			} else {
				s = releaseSandbox(t)
			}
			notes := filepath.Join(s.dir, "notes.md")
			s.env["VERSION_TAG"] = "1.1.0"
			s.env["NOTES_FILE"] = notes
			s.env["FAKE_GH_RELEASES"] = s.write("releases.json", tc.releases)
			requireSuccess(t, s.run(golemReleaseDir, golemReleaseSh, "notes"))
			raw, err := os.ReadFile(notes) //nolint:gosec // test temp file
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(string(raw), want) {
					t.Errorf("notes lack %q:\n%s", want, raw)
				}
			}
			for _, notWant := range tc.notWant {
				if strings.Contains(string(raw), notWant) {
					t.Errorf("notes must not contain %q:\n%s", notWant, raw)
				}
			}
		})
	}
}

func TestGolemReleaseSummary(t *testing.T) {
	cases := []struct {
		exists string
		want   string
	}{
		{exists: "true", want: "release_url=\n"},
		{exists: "false", want: "release_url=" + releaseServerURL + "/" + releaseTestRepo + "/releases/tag/1.1.0\n"},
	}
	for _, tc := range cases {
		t.Run(tc.exists, func(t *testing.T) {
			s := newActionSandbox(t)
			s.env["VERSION_TAG"] = "1.1.0"
			s.env["GITHUB_REPOSITORY"] = releaseTestRepo
			s.env["GITHUB_SERVER_URL"] = releaseServerURL
			s.env["TAG_EXISTS"] = tc.exists
			run := s.run(golemReleaseDir, golemReleaseSh, "summary")
			requireSuccess(t, run)
			if run.output != tc.want {
				t.Errorf("GITHUB_OUTPUT = %q, want %q", run.output, tc.want)
			}
		})
	}
}

// TestVerifyReleaseAssets drives the asset guard against fixture trees. Its
// contract is "will the uploader attach anything": it must count exactly the
// regular files the uploader's pattern rules match, and fail an empty release.
func TestVerifyReleaseAssets(t *testing.T) {
	tree := []string{
		"dist/a.zip", "dist/b.zip", "dist/my report.pdf", "dist/c,d.txt", "dist/x!y.bin",
		"dist/.hidden", "dist/sub/deep.tar.gz", "dist/v01.txt", "dist/v02.txt",
		"dist/p1.txt", "dist/p2.txt", "dist/p3.txt", "dist/la.txt", "dist/lb.txt",
		"empty-dir/.keep", "home/asset.bin",
	}
	cases := []struct {
		name  string
		files string
		fail  string // FAIL_ON_NO_ASSETS
		count string
		error bool
	}{
		{name: "nothing requested", files: " \n\t", count: "0"},
		{name: "plain files", files: "dist/a.zip\ndist/b.zip", count: "2"},
		{name: "comma separated", files: "dist/a.zip, dist/b.zip", count: "2"},
		{name: "comma inside braces is not a separator", files: "dist/{a,b}.zip", count: "2"},
		{name: "overlapping alternatives count once", files: "dist/{a,a}.zip", count: "1"},
		{name: "nested braces", files: "dist/{a,{b,z}}.zip", count: "2"},
		{name: "numeric range", files: "dist/p{1..3}.txt", count: "3"},
		{name: "descending range with step", files: "dist/p{3..1..2}.txt", count: "2"},
		{name: "zero-padded range", files: "dist/v{01..02}.txt", count: "2"},
		{name: "letter range", files: "dist/l{a..b}.txt", count: "2"},
		{name: "descending letter range", files: "dist/l{b..a}.txt", count: "2"},
		{name: "oversized range is literal", files: "dist/p{1..99999}.txt", error: true},
		{name: "overflowing range is literal", files: "dist/p{1..99999999999999999999}.txt", error: true},
		{name: "single-item braces are literal", files: "dist/{a}.zip", error: true},
		{name: "unbalanced brace is literal", files: "dist/{a.zip", error: true},
		{name: "globstar", files: "dist/**/*.tar.gz", count: "1"},
		{name: "dotfiles match", files: "empty-dir/*", count: "1"},
		{name: "directories are not assets", files: "dist/sub", error: true},
		{name: "escaped space", files: `dist/my\ report.pdf`, count: "1"},
		{name: "embedded space is part of the pattern", files: "dist/my report.pdf", count: "1"},
		{name: "escaped comma", files: `dist/{c\,d,zz}.txt`, count: "1"},
		{name: "escaped bang is literal", files: `dist/x\!y.bin`, count: "1"},
		{name: "bracket class", files: "dist/[ab].zip", count: "2"},
		{name: "negated bracket class", files: "dist/[!a].zip", count: "1"},
		{name: "tilde expands to HOME", files: "~/asset.bin", count: "1"},
		{name: "CRLF tolerated", files: "dist/a.zip\r\ndist/b.zip\r\n", count: "2"},
		{name: "partial match uploads what it found", files: "dist/a.zip\nnope/*", count: "1"},
		{name: "nothing matched fails", files: "nope/*", error: true},
		{name: "space-separated files are one pattern", files: "dist/a.zip dist/b.zip", error: true},
		{name: "escaped bang is not an extglob negation", files: `dist/\!(a).zip`, error: true},
		{name: "nothing matched only warns when told", files: "nope/*", fail: "false", count: "0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newActionSandbox(t)
			work := filepath.Join(s.dir, "work")
			for _, f := range tree {
				path := filepath.Join(work, f)
				if strings.HasPrefix(f, "home/") {
					path = filepath.Join(s.dir, f)
				}
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s.env["HOME"] = filepath.Join(s.dir, "home")
			s.env["FILES"] = tc.files
			if tc.fail != "" {
				s.env["FAIL_ON_NO_ASSETS"] = tc.fail
			}
			run := s.run(golemReleaseDir, verifyAssetsSh)
			if tc.error {
				requireFailure(t, run, "no files matched any pattern")
				return
			}
			requireSuccess(t, run)
			if want := "asset_count=" + tc.count + "\n"; run.output != want {
				t.Errorf("GITHUB_OUTPUT = %q, want %q\n%s", run.output, want, run.out)
			}
		})
	}
}
