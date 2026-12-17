package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const locateName = "locme"

// installForLocate writes plugin name under a new plugin dir, recording src.
func installForLocate(t *testing.T, src *SourceInfo) string {
	t.Helper()
	pluginDir := t.TempDir()
	installTestPlugin(t, pluginDir, locateName, "1.2.3")
	if src != nil {
		setTestSource(t, pluginDir, locateName, src)
	}
	return pluginDir
}

// writeBrokenPlugin leaves a flat-layout plugin directory whose manifest does
// not parse, which the migration leaves behind as unloadable.
func writeBrokenPlugin(t *testing.T, pluginDir, name string) {
	t.Helper()
	dir := filepath.Join(pluginDir, name)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFileName), []byte("name: ["), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLocateIn(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(t *testing.T) string
		lookup   string
		wantErr  error
		wantRepo string
	}{
		{name: "release install names its repo", lookup: locateName, wantRepo: "acme/tools",
			setup: func(t *testing.T) string {
				return installForLocate(t, &SourceInfo{Type: sourceTypeRelease, URL: "https://github.com/acme/tools.git"})
			}},
		{name: "git install names no repo", lookup: locateName,
			setup: func(t *testing.T) string {
				return installForLocate(t, &SourceInfo{Type: "git", URL: "https://github.com/acme/tools.git"})
			}},
		{name: "unrecorded install", lookup: locateName,
			setup: func(t *testing.T) string { return installForLocate(t, nil) }},
		{name: "not installed", lookup: "absent", wantErr: ErrNotInstalled,
			setup: func(t *testing.T) string { return t.TempDir() }},
		{name: "no plugin dir", lookup: locateName, wantErr: ErrNotInstalled,
			setup: func(*testing.T) string { return "" }},
		{name: "a path is not a name", lookup: "../" + locateName, wantErr: ErrNotInstalled,
			setup: func(t *testing.T) string { return installForLocate(t, nil) }},
		{name: "reserved name", lookup: "NUL", wantErr: ErrNotInstalled,
			setup: func(t *testing.T) string { return t.TempDir() }},
		{name: "unloadable", lookup: locateName, wantErr: ErrUnloadable,
			setup: func(t *testing.T) string {
				d := t.TempDir()
				writeBrokenPlugin(t, d, locateName)
				return d
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pluginDir := tt.setup(t)
			got, err := LocateIn(pluginDir, tt.lookup)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("LocateIn error = %v, want %v", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("LocateIn error = %v", err)
			}
			want := Located{Name: locateName, Version: "1.2.3",
				Dir: filepath.Join(StoreDirFor(pluginDir), locateName, "1.2.3"), Repo: tt.wantRepo}
			if got != want {
				t.Errorf("LocateIn = %+v, want %+v", got, want)
			}
		})
	}
}

func TestLocateAndLocateAll(t *testing.T) {
	pluginDir := installForLocate(t, nil)
	writeBrokenPlugin(t, pluginDir, "broken")
	orig := locatePluginDirFn
	locatePluginDirFn = func() string { return pluginDir }
	t.Cleanup(func() { locatePluginDirFn = orig })

	if got, err := Locate(locateName); err != nil || got.Version != "1.2.3" {
		t.Errorf("Locate = %+v, %v", got, err)
	}
	all, unloadable, err := LocateAll()
	if err != nil || len(all) != 1 || all[0].Name != locateName || len(unloadable) != 1 || unloadable[0].Dir != "broken" {
		t.Errorf("LocateAll = %+v, %+v, %v", all, unloadable, err)
	}

	if found, err := DiscoverLocated(pluginDir); err != nil || len(found) != 1 || found[0].Manifest.Name != locateName {
		t.Errorf("DiscoverLocated = %+v, %v", found, err)
	}

	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LocateAllIn(notADir); err == nil {
		t.Error("LocateAllIn(a file) = nil error")
	}
	if _, err := DiscoverLocated(notADir); err == nil {
		t.Error("DiscoverLocated(a file) = nil error")
	}
}
