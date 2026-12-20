package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSplitRange_SpacedOperatorHint(t *testing.T) {
	cases := []struct {
		source   string
		wantHint bool
	}{
		{source: "semver@>= 1.2.3", wantHint: true},
		{source: "semver@>=1.0.0 < 2.0.0", wantHint: true},
		{source: "semver@= 1.0.0", wantHint: true},
		{source: "semver@^^1"},
		{source: "semver@soon"},
	}
	for _, tc := range cases {
		t.Run(tc.source, func(t *testing.T) {
			_, _, err := splitRange(tc.source)
			if err == nil {
				t.Fatal("no error")
			}
			if got := strings.Contains(err.Error(), "no space between"); got != tc.wantHint {
				t.Errorf("hint shown = %v, want %v: %v", got, tc.wantHint, err)
			}
		})
	}
}

func TestSplitSource_RangeAfterRepo(t *testing.T) {
	_, _, err := splitSource("acme/plugins:tools@^1.2", "")
	if err == nil {
		t.Fatal("a range after a repo is accepted")
	}
	for _, want := range []string{"puts a version range after a repo", "`gol plugin install 'tools@^1.2' --repo acme/plugins`"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
	if name, repo, err := splitSource("acme/plugins:tools", ""); err != nil || name != "tools" || repo != "acme/plugins" {
		t.Errorf("splitSource = %q, %q, %v", name, repo, err)
	}
}

func TestOwnRepoInstall_OlderInRangeVersionSuggestsReinstall(t *testing.T) {
	t.Chdir(t.TempDir())
	useIndexConfigDir(t)
	pluginDir := t.TempDir()
	rel := newOwnRelease(t)
	rel.publish(t, "1.0.1", ownAsset())
	if _, err := Install(ownName+"@^1", pluginDir, InstallOpts{}); err != nil {
		t.Fatal(err)
	}
	rel.publish(t, "1.1.0", ownAsset())

	_, err := Install(ownName+"@^1", pluginDir, InstallOpts{})
	assertErrParts(t, err, []string{"is already installed", "`gol plugin install 'semver@^1' --force`", "ignores the range"})
	if strings.Contains(err.Error(), "`gol plugin update semver`") {
		t.Errorf("the hint names update, which ignores the range: %v", err)
	}
}

// TestUpdate_LogsManifestWarnings: a golemMajor outside its golemVersion is
// logged when an update places the manifest, as an install does.
func TestUpdate_LogsManifestWarnings(t *testing.T) {
	skipWithoutShell(t)
	src, pluginDir := t.TempDir(), t.TempDir()
	writeDescPlugin(t, src, false, "exit 0", nil)
	stubRunShell(t, func(string, string) error { return nil })
	if _, err := Install(src, pluginDir, InstallOpts{}); err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)
	manifest := validManifestYAML(descName, nextDescVersion, descCommand) + "golemVersion: \">=2.0.0 <3.0.0\"\n"
	if err := os.WriteFile(filepath.Join(src, ManifestFileName), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if res, err := UpdateWithOpts(descName, pluginDir, UpdateOpts{}); err != nil || res.NewVersion != nextDescVersion {
		t.Fatalf("UpdateWithOpts = %+v, %v", res, err)
	}
	if !strings.Contains(logs(), "is outside") {
		t.Errorf("the update did not warn:\n%s", logs())
	}
}
