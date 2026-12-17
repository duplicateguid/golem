package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

const (
	handWritten = "# mine\nclusters:\n  theirs:\n    kube-context: x\n"
	remoteURL   = "oci://registry.example/charts"
)

// loadDir points the package at dir and loads it, as a command would.
func loadDir(t *testing.T, dir string) {
	t.Helper()
	resetViper()
	t.Cleanup(resetViper)
	SetConfigDir(dir)
	if err := InitConfig(); err != nil {
		t.Fatalf("InitConfig() = %v", err)
	}
}

// writeRaw writes content to dir's config.yaml with mode and returns its path.
func writeRaw(t *testing.T, dir, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, configFileName)
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func readRaw(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func assertPerm(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s mode = %#o, want %#o", path, got, want)
	}
}

func assertOnly(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("%s holds %v, want %v", dir, got, want)
	}
}

func addRemote() error { return AddHelmRemote("mine", HelmRemoteConfig{URL: remoteURL}) }

func TestInitConfig_CreatesNothing(t *testing.T) {
	tests := []struct {
		name string
		set  func(t *testing.T, root string)
	}{
		{name: "default directory", set: func(t *testing.T, root string) {
			t.Setenv(EnvConfigDir, "")
			t.Setenv(envHome, root)
			t.Setenv(envXDGConfigHome, filepath.Join(root, "xdg"))
		}},
		{name: "--config directory", set: func(_ *testing.T, root string) {
			SetConfigDir(filepath.Join(root, "new", "deeper"))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)
			root := t.TempDir()
			tt.set(t, root)

			if err := InitConfig(); err != nil {
				t.Fatalf("InitConfig() = %v", err)
			}
			assertOnly(t, root)
			if !AutoUpdate() {
				t.Error("the defaults are not in force")
			}
			if path, ok := configWriteTarget(); !ok {
				t.Errorf("configWriteTarget() = (%q, false), want a creatable directory", path)
			}
		})
	}
}

func TestConfigDirAvailable(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		dir     string
		wantErr bool
	}{
		{name: "existing", dir: root},
		{name: "creatable", dir: filepath.Join(root, "new")},
		{name: "a file", dir: file, wantErr: true},
		{name: "below a file", dir: filepath.Join(file, "below"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer OverrideConfigDir(tt.dir)()
			if err := configDirAvailable(); (err != nil) != tt.wantErr {
				t.Errorf("configDirAvailable() = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestEnsureConfigFile_CreatesDirectoryAndDefaults(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new")
	loadDir(t, dir)

	if err := EnsureConfigFile(); err != nil {
		t.Fatalf("EnsureConfigFile() = %v", err)
	}
	path := filepath.Join(dir, configFileName)
	assertPerm(t, dir, 0o700)
	assertPerm(t, path, defaultConfigFileMode)
	assertPerm(t, path+lockSuffix, lockMode)
	assertOnly(t, dir, configFileName, configFileName+lockSuffix)
	if !strings.Contains(readRaw(t, path), "auto-update: true") {
		t.Errorf("no defaults written:\n%s", readRaw(t, path))
	}
	if got := viper.ConfigFileUsed(); got != path {
		t.Errorf("viper.ConfigFileUsed() = %q, want %q", got, path)
	}
}

func TestEnsureConfigFile_LeavesAnExistingFile(t *testing.T) {
	dir := t.TempDir()
	path := writeRaw(t, dir, handWritten, 0o644)
	loadDir(t, dir)

	if err := EnsureConfigFile(); err != nil {
		t.Fatalf("EnsureConfigFile() = %v", err)
	}
	if got := readRaw(t, path); got != handWritten {
		t.Errorf("an existing file was rewritten:\n%s", got)
	}
}

func TestWrite_NewFileHoldingASecretIsPrivate(t *testing.T) {
	dir := t.TempDir()
	loadDir(t, dir)
	viper.Set(keyClusters, map[string]any{"a": map[string]any{"password": "hunter2"}})

	if err := addRemote(); err != nil {
		t.Fatalf("AddHelmRemote() = %v", err)
	}
	assertPerm(t, filepath.Join(dir, configFileName), secretConfigFileMode)
}

func TestWrite_Modes(t *testing.T) {
	tests := []struct {
		name    string
		content string
		mode    os.FileMode
		want    os.FileMode
		wantErr error
	}{
		{name: "kept", content: handWritten, mode: 0o640, want: 0o640},
		{name: "secret narrows", content: "clusters:\n  a:\n    password: p\n", mode: 0o644, want: secretConfigFileMode},
		{name: "read-only refused", content: handWritten, mode: 0o444, want: 0o444, wantErr: errReadOnlyConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeRaw(t, dir, tt.content, tt.mode)
			loadDir(t, dir)

			if err := addRemote(); !errors.Is(err, tt.wantErr) {
				t.Fatalf("AddHelmRemote() = %v, want %v", err, tt.wantErr)
			}
			assertPerm(t, path, tt.want)
			assertOnly(t, dir, configFileName, configFileName+lockSuffix)
		})
	}
}

// What another process saved after this one loaded the file, the cluster plugin
// in particular, must survive this one's write.
func TestWrite_KeepsWhatWasSavedSinceTheLoad(t *testing.T) {
	dir := t.TempDir()
	writeRaw(t, dir, "clusters: {}\n", 0o644)
	loadDir(t, dir)
	writeRaw(t, dir, handWritten, 0o644)

	if err := addRemote(); err != nil {
		t.Fatalf("AddHelmRemote() = %v", err)
	}
	loadDir(t, dir)
	if got := ClusterNames(); len(got) != 1 || got[0] != "theirs" {
		t.Errorf("clusters = %v, want [theirs]", got)
	}
	if got := HelmRemoteNames(); len(got) != 1 || got[0] != "mine" {
		t.Errorf("helm remotes = %v, want [mine]", got)
	}
}

func TestWrite_LeavesAFileThatStoppedParsing(t *testing.T) {
	const broken = "clusters:\n\tbroken: [\n"
	dir := t.TempDir()
	writeRaw(t, dir, handWritten, 0o644)
	loadDir(t, dir)
	path := writeRaw(t, dir, broken, 0o644)

	var unreadable *UnreadableConfigError
	if err := addRemote(); !errors.As(err, &unreadable) {
		t.Fatalf("AddHelmRemote() = %v, want *UnreadableConfigError", err)
	}
	SetLastUpdateCheck(lastCheck)
	if got := readRaw(t, path); got != broken {
		t.Errorf("an unreadable file was written over:\n%s", got)
	}
	if !LastUpdateCheck().Equal(lastCheck) {
		t.Errorf("LastUpdateCheck() = %v, want it kept for this run", LastUpdateCheck())
	}
}

func TestWrite_KeepsASymlink(t *testing.T) {
	real, dir := t.TempDir(), t.TempDir()
	target := writeRaw(t, real, handWritten, 0o644)
	link := filepath.Join(dir, configFileName)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	loadDir(t, dir)

	if err := addRemote(); err != nil {
		t.Fatalf("AddHelmRemote() = %v", err)
	}
	if got, err := os.Readlink(link); err != nil || got != target {
		t.Errorf("Readlink() = %q, %v, want the link kept", got, err)
	}
	if !strings.Contains(readRaw(t, target), remoteURL) {
		t.Errorf("the target was not written:\n%s", readRaw(t, target))
	}
	assertOnly(t, real, configFileName, configFileName+lockSuffix)
}

func TestWrite_NewFileWhenLinkFails(t *testing.T) {
	const theirs = "theirs: true\n"
	tests := []struct {
		name    string
		link    func(staged, target string) error
		wantErr error
		want    string
	}{
		{name: "no hard links", want: "auto-update: true", link: func(staged, target string) error {
			return &os.LinkError{Op: "link", Old: staged, New: target, Err: errors.ErrUnsupported}
		}},
		{name: "a file appeared meanwhile", wantErr: os.ErrExist, want: theirs, link: func(staged, target string) error {
			if err := os.WriteFile(target, []byte(theirs), 0o600); err != nil {
				return err
			}
			return os.Link(staged, target)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			loadDir(t, dir)
			t.Cleanup(func() { linkFn = os.Link })
			linkFn = tt.link

			if err := EnsureConfigFile(); !errors.Is(err, tt.wantErr) {
				t.Fatalf("EnsureConfigFile() = %v, want %v", err, tt.wantErr)
			}
			if got := readRaw(t, filepath.Join(dir, configFileName)); !strings.Contains(got, tt.want) {
				t.Errorf("config.yaml = %q, want it to contain %q", got, tt.want)
			}
			assertOnly(t, dir, configFileName, configFileName+lockSuffix)
		})
	}
}

func TestWrite_Failures(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(t *testing.T, dir string)
		wantErr string
	}{
		{name: "symlink loop", wantErr: "symbolic links", arrange: func(t *testing.T, dir string) {
			if err := os.Symlink(configFileName, filepath.Join(dir, configFileName)); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "lock path is a directory", wantErr: "is a directory", arrange: func(t *testing.T, dir string) {
			if err := os.Mkdir(filepath.Join(dir, configFileName+lockSuffix), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetViper()
			t.Cleanup(resetViper)
			dir := t.TempDir()
			tt.arrange(t, dir)
			configDir = dir

			if err := EnsureConfigFile(); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("EnsureConfigFile() = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestPreparedConfigPath_Errors(t *testing.T) {
	t.Run("no config directory", func(t *testing.T) {
		resetViper()
		t.Cleanup(resetViper)
		t.Setenv(EnvConfigDir, "")
		t.Setenv(envHome, "")
		t.Setenv(envXDGConfigHome, "")
		if err := EnsureConfigFile(); !errors.Is(err, errNoConfigPath) {
			t.Errorf("EnsureConfigFile() = %v, want errNoConfigPath", err)
		}
	})
	t.Run("directory cannot be made", func(t *testing.T) {
		resetViper()
		t.Cleanup(resetViper)
		file := filepath.Join(t.TempDir(), "f")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		SetConfigDir(filepath.Join(file, "below"))
		if err := EnsureConfigFile(); err == nil {
			t.Error("EnsureConfigFile() = nil, want the mkdir failure")
		}
	})
}

func TestMigrationCreatesNothing(t *testing.T) {
	resetViper()
	t.Cleanup(resetViper)
	dir := filepath.Join(t.TempDir(), "new")
	configDir = dir

	persistMigratedCompletionFile(filepath.Join(dir, completionFileName))

	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Lstat(%s) = %v, want nothing created", dir, err)
	}
}

func TestMakeDir(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "cfg")
	defer OverrideConfigDir(base)()

	for _, dir := range []string{filepath.Join(base, "plugins"), filepath.Join(root, "other")} {
		if err := MakeDir(dir); err != nil {
			t.Fatalf("MakeDir(%s) = %v", dir, err)
		}
	}
	assertPerm(t, base, 0o700)
	if info, err := os.Stat(filepath.Join(root, "other")); err != nil || !info.IsDir() {
		t.Errorf("Stat(other) = %v, %v", info, err)
	}

	file := filepath.Join(root, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	defer OverrideConfigDir(filepath.Join(file, "cfg"))()
	if err := MakeDir(filepath.Join(file, "cfg", "plugins")); err == nil {
		t.Error("MakeDir() = nil, want the config directory's failure")
	}
}
