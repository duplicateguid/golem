package plugin

import (
	"errors"
	"runtime"
	"testing"
)

// TestCoreTrackInstall_RangeIsThePluginsOwnVersion: a core-track plugin has
// its own version (§1.4), so `name@range` is checked against it, not against
// the version of the gol whose release holds it.
func TestCoreTrackInstall_RangeIsThePluginsOwnVersion(t *testing.T) {
	const (
		golVersion    = "1.0.0"
		pluginVersion = "0.1.0"
	)
	cases := []struct {
		name, source string
		wantErr      bool
	}{
		{name: "the plugin's version is in the range", source: "tools@^0.1"},
		{name: "gol's version is in the range, the plugin's is not", source: "tools@^1", wantErr: true},
		{name: "no range", source: "tools"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			pluginDir := t.TempDir()
			rel := newFPRelease(t)
			rel.publish(golVersion, runtime.GOOS, runtime.GOARCH, fpTarball(t, "tools", pluginVersion, true, true))
			fpHooks(t)

			m, err := Install(tc.source, pluginDir, InstallOpts{CLIVersion: golVersion})
			if tc.wantErr {
				if !errors.Is(err, ErrNoRelease) {
					t.Fatalf("Install(%s) err = %v, want ErrNoRelease", tc.source, err)
				}
				if _, statErr := installedManifestOf(pluginDir, "tools"); statErr == nil {
					t.Error("a refused install was placed")
				}
				return
			}
			if err != nil || m.Version != pluginVersion {
				t.Fatalf("Install(%s) = %v, %v; want v%s", tc.source, m, err, pluginVersion)
			}
		})
	}
}
