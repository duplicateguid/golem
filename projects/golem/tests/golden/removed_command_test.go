//go:build golden && linux

package golden

// removed-vocabulary:allow-file — this guard has to name what it forbids.

import (
	"strings"
	"testing"
)

// `gol init` was removed; `gol generate` and `gol preflight`
// replaced it. Text golem writes into a user's repo must not name it.
//
// This matters more than a normal stale-docs defect because of how the keep
// marker behaves: WriteFileSkipKept skips any file that already carries
// `# golem:keep`, and AddKeepMarker no-ops on one. So a marker line naming a
// removed command is never corrected in place — it persists in the generated
// repo for the life of that repo. The only way to fix it is to not emit it.
//
// The per-file goldens pin exact bytes for the paths a driver lists, so they
// would catch a regression in those files. They would miss one in any file no
// golden pins, and a golden regenerated alongside a bad change records the bad
// text as expected. Asserting the property directly closes both gaps.
var removedCommands = []string{"gol init"}

// Matching is CASE-INSENSITIVE, and that is the whole reason this guard did not
// catch a title-cased banner.
//
// An earlier cleanup removed five sites naming `gol init` and described the blast radius as
// complete. A sixth survived — the taskfile merge banner, which spells the
// command "Golem Init Merge" in title case inside a decorative rule. This test
// ran over that banner on every golden fixture and reported the tree clean,
// because `strings.Contains` is case-sensitive and the banner does not contain
// the lowercase spelling. The blind spot was in the instrument, not the sweep's
// reach.
func namesRemovedCommand(content, cmd string) bool {
	return strings.Contains(strings.ToLower(content), strings.ToLower(cmd))
}

// TestGeneratedFilesNameNoRemovedCommand runs `generate all` over a rich repo
// and asserts that nothing it produced names a retired subcommand.
//
// Regression caught: a defect where the golem:keep marker, the taskfile
// "ADDED by" attribution, the sonar properties header, the Dockerfile OCI
// label block, and the no-projects build hint all still said `gol init` —
// the last of those instructing the reader to *run* a command that no longer
// exists.
func TestGeneratedFilesNameNoRemovedCommand(t *testing.T) {
	t.Parallel()
	fixture := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{"projects/api", "projects/web", "helm-charts/my-chart", "images/runner"},
		files: map[string]string{
			"projects/api/go.mod":             goGoMod,
			"projects/web/package.json":       "{\n  \"name\": \"web\",\n  \"version\": \"1.0.0\"\n}\n",
			"projects/web/pnpm-lock.yaml":     "lockfileVersion: \"9.0\"\n",
			"helm-charts/my-chart/Chart.yaml": "apiVersion: v2\nname: my-chart\nversion: 1.0.0\n",
			"images/runner/Dockerfile":        "FROM scratch\n",
		},
		remoteURL: "https://github.com/duplicateguid/example.git",
	}
	dir := fixture.scaffold(t)
	if out, code := runGolemWithExit(t, dir, "generate", "all"); code != 0 {
		t.Fatalf("generate all exited with %d:\n%s", code, out)
	}

	checked := 0
	tree := snapshotTree(t, dir)
	for _, rel := range sortedKeys(tree) {
		content := tree[rel]
		if content == dirMarker {
			continue
		}
		checked++
		for _, cmd := range removedCommands {
			if !namesRemovedCommand(content, cmd) {
				continue
			}
			for i, line := range strings.Split(content, "\n") {
				if namesRemovedCommand(line, cmd) {
					t.Errorf("%s:%d names the removed command %q: %q", rel, i+1, cmd, strings.TrimSpace(line))
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("generate all produced no files to scan; the assertion ran vacuously")
	}
}

// TestGeneratedKeepMarkersAreDetectable guards the other half of the reword.
// Detection keys on the `# golem:keep` prefix and never on the prose that
// follows, which is what makes the prose safe to change at all. If a reword
// ever altered the prefix, every file golem has already generated would
// silently lose its protection and be overwritten on the next run.
func TestGeneratedKeepMarkersAreDetectable(t *testing.T) {
	t.Parallel()
	fixture := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{"projects/api"},
		files:       map[string]string{"projects/api/go.mod": goGoMod},
		remoteURL:   "https://github.com/duplicateguid/example.git",
	}
	dir := fixture.scaffold(t)
	if out, code := runGolemWithExit(t, dir, "generate", "all"); code != 0 {
		t.Fatalf("generate all exited with %d:\n%s", code, out)
	}

	const keepPrefix = "# golem:keep"
	tree := snapshotTree(t, dir)
	marked := 0
	for _, rel := range sortedKeys(tree) {
		content := tree[rel]
		if content == dirMarker || !strings.Contains(content, keepPrefix) {
			continue
		}
		marked++
		// The marker must sit in the first five lines, the window both
		// HasKeepMarker and ExtractCISchema scan. A marker below it is
		// invisible to golem and the file is unprotected.
		var found bool
		lines := strings.Split(content, "\n")
		for i := 0; i < 5 && i < len(lines); i++ {
			if strings.HasPrefix(strings.TrimSpace(lines[i]), keepPrefix) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s carries %q but not within the first 5 lines, so golem cannot detect it", rel, keepPrefix)
		}
	}
	if marked == 0 {
		t.Fatal("generate all produced no keep-marked file; the assertion ran vacuously")
	}
}

// `gol cluster` left core for the first-party cluster plugin. Without the
// plugin the real binary must fail and name the command that installs it.
func TestRelocatedCommandNamesItsPlugin(t *testing.T) {
	t.Parallel()
	const hint = "gol plugin install cluster"
	dir := repoFixture{versionYAML: "major: 1\nminor: 0\npatch: 0\n"}.scaffold(t)

	for _, args := range [][]string{{"cluster"}, {"cluster", "switch", "prod"}, {"cluster", "--help"}} {
		out, code := runGolemWithExit(t, dir, args...)

		if code == 0 {
			t.Errorf("gol %s exited 0, want a failure:\n%s", strings.Join(args, " "), out)
		}
		if !strings.Contains(out, hint) {
			t.Errorf("gol %s does not name %q:\n%s", strings.Join(args, " "), hint, out)
		}
	}
}
