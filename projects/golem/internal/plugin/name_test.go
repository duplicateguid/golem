package plugin

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// unsafeNames would each reach outside the named plugin's own directory, or
// name no directory at all.
func unsafeNames(t *testing.T) []string {
	t.Helper()
	return []string{"..", ".", "", "a/../..", "a/b", "../keep", "keep/.", filepath.Join(t.TempDir(), "elsewhere")}
}

// guardedPluginDir is a config directory with one plugin and one file beside
// the plugin directory. It fails unless it is under the temp directory: the
// calls under test delete directories.
func guardedPluginDir(t *testing.T) (root, pluginDir string) {
	t.Helper()
	root = t.TempDir()
	if !strings.HasPrefix(root, filepath.Clean(os.TempDir())+string(filepath.Separator)) {
		t.Fatalf("%s is not under the temp directory", root)
	}
	pluginDir = filepath.Join(root, "plugins")
	writePluginFiles(t, filepath.Join(pluginDir, "keep"), "keep", "1.0.0", "keep")
	if err := os.WriteFile(filepath.Join(root, "config.yaml"), []byte("a: b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return root, pluginDir
}

// treeOf maps every path below root to its content.
func treeOf(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			out[path] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		out[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestUnsafeNamesChangeNothing(t *testing.T) {
	calls := map[string]func(name, pluginDir string) error{
		"Remove": Remove,
		"SetEnabled": func(name, pluginDir string) error {
			return SetEnabled(pluginDir, name, false)
		},
		"UpdateWithOpts": func(name, pluginDir string) error {
			_, err := UpdateWithOpts(name, pluginDir, UpdateOpts{})
			return err
		},
		"applyReleaseUpdate": func(name, pluginDir string) error {
			m := &PluginManifest{}
			_, err := applyReleaseUpdate(name, pluginDir, m, t.TempDir(), nil, nil, &UpdateResult{})
			return err
		},
	}
	for call, fn := range calls {
		for _, name := range unsafeNames(t) {
			t.Run(call+" "+name, func(t *testing.T) {
				root, pluginDir := guardedPluginDir(t)
				before := treeOf(t, root)

				err := fn(name, pluginDir)

				if !errors.Is(err, ErrInvalidName) {
					t.Errorf("error = %v, want ErrInvalidName", err)
				}
				if !maps.Equal(before, treeOf(t, root)) {
					t.Error("the config directory changed")
				}
			})
		}
	}
}

func TestValidateInstalledAndRunnableNames(t *testing.T) {
	_, pluginDir := guardedPluginDir(t)
	writePluginFiles(t, filepath.Join(pluginDir, "My_Tool"), "My_Tool", "1.0.0", "run")
	if err := os.WriteFile(filepath.Join(pluginDir, "A_File"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name                string
		installed, runnable bool
	}{
		{name: "keep", installed: true, runnable: true},
		{name: "absent", installed: true, runnable: true},
		{name: "My_Tool", installed: true},
		{name: "my_tool"},
		{name: "A_File"},
		{name: "My_Tool/"},
		{name: "keep/../My_Tool"},
		{name: filepath.Join(pluginDir, "My_Tool")},
		{name: ".."},
		{name: "."},
		{name: ""},
		{name: "a/b"},
	}
	for _, tt := range tests {
		err := ValidateInstalledName(pluginDir, tt.name)
		if tt.installed && err != nil || !tt.installed && !errors.Is(err, ErrInvalidName) {
			t.Errorf("ValidateInstalledName(%q) = %v, want ok %v", tt.name, err, tt.installed)
		}
		err = ValidateRunnableName(pluginDir, tt.name)
		if tt.runnable && err != nil || !tt.runnable && !errors.Is(err, ErrInvalidName) {
			t.Errorf("ValidateRunnableName(%q) = %v, want ok %v", tt.name, err, tt.runnable)
		}
	}
	if err := ValidateRunnableName(pluginDir, "My_Tool"); err == nil || !strings.Contains(err.Error(), "reinstall") {
		t.Errorf("ValidateRunnableName(My_Tool) = %v, want it to say to reinstall", err)
	}
	if got, err := LocateIn(pluginDir, "My_Tool"); err != nil || got.Version != "1.0.0" {
		t.Errorf("LocateIn(My_Tool) = %+v, %v", got, err)
	}
}

// Every source refuses a manifest with an invalid name before anything is
// written.
func TestInstall_RefusesAnInvalidManifestName(t *testing.T) {
	const bad = "My_Tool"
	local := t.TempDir()
	writePluginFiles(t, local, bad, "1.0.0", "run")
	tests := []struct {
		name, source string
		opts         InstallOpts
		arrange      func(t *testing.T)
	}{
		{name: "local directory", source: local, arrange: func(*testing.T) {}},
		{name: "from source", source: "plug", opts: InstallOpts{FromSource: "acme/extras"},
			arrange: func(t *testing.T) { stubGitCloneSource(t, "plug", bad) }},
		{name: "release", source: "org/repo", arrange: func(t *testing.T) {
			serveHonestAsset(t, tarGz(t, map[string][]byte{
				ManifestFileName: []byte(sourceManifest(bad, "1.0.0", "")),
				"bin/b":          []byte("#!/bin/sh\ntrue\n"),
			}))
		}},
		{name: "git clone", source: "org/repo", arrange: func(t *testing.T) {
			stubRunCommandFail(t)
			stubRunGit(t, func(args ...string) (string, error) {
				writePluginFiles(t, args[len(args)-1], bad, "1.0.0", "run")
				return "", nil
			})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.arrange(t)
			ran := fpHooks(t)
			pluginDir := filepath.Join(t.TempDir(), "plugins")

			_, err := Install(tt.source, pluginDir, tt.opts)

			if !errors.Is(err, ErrInvalidName) {
				t.Errorf("Install() error = %v, want ErrInvalidName", err)
			}
			if _, statErr := os.Stat(pluginDir); !errors.Is(statErr, fs.ErrNotExist) {
				t.Errorf("the plugin directory was created: %v", statErr)
			}
			if len(*ran) != 0 {
				t.Errorf("hooks ran %q", *ran)
			}
		})
	}
}

func TestValidateName(t *testing.T) {
	good := []string{
		"cluster", "plugin-manager", "repo-health", "report", "setup-dev", "tools",
		"update-branches", "semver", "a1",
	}
	for _, name := range good {
		if err := ValidateName(name); err != nil {
			t.Errorf("ValidateName(%q) = %v", name, err)
		}
	}
	for _, name := range append(unsafeNames(t), "-a", "A", "a_b", "a.b", "a b", "a\n") {
		if err := ValidateName(name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("ValidateName(%q) = %v, want ErrInvalidName", name, err)
		}
	}
}

func TestValidateSource(t *testing.T) {
	dir := t.TempDir()
	writePluginFiles(t, dir, "local", "1.0.0", "local")
	tests := []struct {
		source string
		opts   InstallOpts
		ok     bool
	}{
		{source: "tools", ok: true},
		{source: "acme/extras:notes", ok: true},
		{source: "acme/extras", ok: true},
		{source: "acme/extras@v1.0.0", ok: true},
		{source: "https://github.com/acme/extras.git", ok: true},
		{source: "git@github.com:acme/extras.git", ok: true},
		{source: ".", ok: true},
		{source: "..", ok: true},
		{source: dir, ok: true},
		{source: "notes", opts: InstallOpts{FromSource: "acme/extras"}, ok: true},
		{source: "notes", opts: InstallOpts{Repo: "acme/extras"}, ok: true},
		{source: ""},
		{source: "Bad_Name"},
		{source: "acme/extras:.."},
		{source: "acme/extras:."},
		{source: "acme/extras:a/b"},
		{source: "..", opts: InstallOpts{FromSource: "acme/extras"}},
		{source: dir, opts: InstallOpts{FromSource: "acme/extras"}},
		// --repo with a path is refused by the install itself.
		{source: "..", opts: InstallOpts{Repo: "acme/extras"}, ok: true},
		{source: "Bad_Name", opts: InstallOpts{Repo: "acme/extras"}},
		{source: "semver@^1.2", ok: true},
		{source: "Bad_Name@^1"},
	}
	for _, tt := range tests {
		err := ValidateSource(tt.source, tt.opts)
		if tt.ok && err != nil || !tt.ok && !errors.Is(err, ErrInvalidName) {
			t.Errorf("ValidateSource(%q, %+v) = %v, want ok %v", tt.source, tt.opts, err, tt.ok)
		}
	}
	if err := ValidateSource("semver@one", InstallOpts{}); !errors.Is(err, ErrInvalidVersion) {
		t.Errorf("ValidateSource(semver@one) = %v, want ErrInvalidVersion", err)
	}
}
