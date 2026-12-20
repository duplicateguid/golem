package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

const (
	describedMarker = "described"
	nextDescVersion = "1.3.0"
	forceDescVer    = "1.4.0"
)

// bumpDescSource rewrites the manifest of the plugin at src to version.
func bumpDescSource(t *testing.T, src, version string) {
	t.Helper()
	manifest := validManifestYAML(descName, version, descCommand) + "describe: true\n"
	if err := os.WriteFile(filepath.Join(src, ManifestFileName), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
}

func disableDescPlugin(t *testing.T, pluginDir string) {
	t.Helper()
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(st *store.State) error {
		st.Plugin(descName).Enabled = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func describeStatusOf(t *testing.T, pluginDir, version string) string {
	t.Helper()
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.State()
	if err != nil {
		t.Fatal(err)
	}
	return st.Plugin(descName).Versions[version].Describe
}

// TestDescribe_NeverRunsADisabledPlugin: update and install --force place a
// new version of a disabled plugin, and its code must not run to describe it.
func TestDescribe_NeverRunsADisabledPlugin(t *testing.T) {
	skipWithoutShell(t)
	marker := filepath.Join(t.TempDir(), describedMarker)
	body := "touch '" + marker + "'; " + answerDoc
	pluginDir, src := installDescPlugin(t, true, body, mustJSON(t, descDoc()))
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("the enabled plugin was not described: %v", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	disableDescPlugin(t, pluginDir)

	bumpDescSource(t, src, nextDescVersion)
	res, err := UpdateWithOpts(descName, pluginDir, UpdateOpts{})
	if err != nil || res.NewVersion != nextDescVersion || res.UpToDate {
		t.Fatalf("UpdateWithOpts = %+v, %v", res, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("update ran the code of a disabled plugin to describe it")
	}
	if got := describeStatusOf(t, pluginDir, nextDescVersion); got == store.DescribeOK {
		t.Errorf("updated version status = %q", got)
	}

	bumpDescSource(t, src, forceDescVer)
	if _, err := InstallDetailed(src, pluginDir, InstallOpts{Force: true}); err != nil {
		t.Fatalf("InstallDetailed: %v", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("install --force ran the code of a disabled plugin to describe it")
	}
	if got := describeStatusOf(t, pluginDir, forceDescVer); got == store.DescribeOK {
		t.Errorf("forced version status = %q", got)
	}
}
