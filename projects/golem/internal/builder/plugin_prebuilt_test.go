package builder

import (
	"archive/tar"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin"
)

// prebuiltTarFile returns the content of name in the tar.gz at path, and
// whether it is there.
func prebuiltTarFile(t *testing.T, path, name string) (string, bool) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("opening tar.gz: %v", err)
	}
	defer func() { _ = f.Close() }()
	gzr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("creating gzip reader: %v", err)
	}
	defer func() { _ = gzr.Close() }()
	tr := tar.NewReader(gzr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return "", false
		}
		if err != nil {
			t.Fatalf("reading tar: %v", err)
		}
		if hdr.Name != name {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("reading %s: %v", name, err)
		}
		if int64(len(data)) != hdr.Size {
			t.Fatalf("%s: read %d bytes, header says %d", name, len(data), hdr.Size)
		}
		return string(data), true
	}
}

// TestBuildPlugin_MarksPackagesThatShipTheirCommand covers `gol build
// plugin` producing an install-ready package: when the build left the
// executable command in the project, the packaged plugin.yaml carries
// `prebuilt: true` so installs skip the build hook, and the project's own
// plugin.yaml is left without it so installs from source still build.
func TestBuildPlugin_MarksPackagesThatShipTheirCommand(t *testing.T) {
	tests := []struct {
		name         string
		command      string
		setup        func(t *testing.T, projectDir string)
		wantPrebuilt bool
		wantBinary   bool
	}{
		{name: "built executable command", command: "./bin/test-plugin", wantPrebuilt: true, wantBinary: true},
		{
			name:    "command not built",
			command: "./bin/test-plugin",
			setup: func(t *testing.T, dir string) {
				if err := os.Remove(filepath.Join(dir, "bin", "test-plugin")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:    "command not executable",
			command: "./bin/test-plugin",
			setup: func(t *testing.T, dir string) {
				if runtime.GOOS == "windows" {
					t.Skip("windows has no executable bit")
				}
				if err := os.Chmod(filepath.Join(dir, "bin", "test-plugin"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			wantBinary: true,
		},
		{
			name:    "command is a symlink",
			command: "./bin/test-plugin",
			setup: func(t *testing.T, dir string) {
				bin := filepath.Join(dir, "bin", "test-plugin")
				if err := os.Rename(bin, filepath.Join(dir, "real-test-plugin")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("../real-test-plugin", bin); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			},
		},
		{
			name:    "command reached through a symlinked directory",
			command: "./bin/test-plugin",
			setup: func(t *testing.T, dir string) {
				if err := os.Rename(filepath.Join(dir, "bin"), filepath.Join(dir, "real-bin")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("real-bin", filepath.Join(dir, "bin")); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			},
		},
		{
			name:    "command in a path the package excludes",
			command: "./artifacts/test-plugin",
			setup: func(t *testing.T, dir string) {
				path := filepath.Join(dir, "artifacts", "test-plugin")
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			wantBinary: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			projectDir := filepath.Join(dir, "project")
			artifactDir := filepath.Join(dir, "artifacts-out")
			setupTestPluginProject(t, projectDir)
			manifestPath := filepath.Join(projectDir, "plugin.yaml")
			raw, err := os.ReadFile(manifestPath)
			if err != nil {
				t.Fatal(err)
			}
			raw = []byte(strings.Replace(string(raw), "./bin/test-plugin", tt.command, 1))
			if err := os.WriteFile(manifestPath, raw, 0o644); err != nil {
				t.Fatal(err)
			}
			if tt.setup != nil {
				tt.setup(t, projectDir)
			}
			stubReadVersionYAML(t, func(string) (string, error) { return "5.1.0", nil })
			stubRunPluginBuildTask(t, func(string, bool) error { return nil })

			if err := BuildPlugin(PluginBuildOptions{ProjectDir: projectDir, PluginName: "test-plugin", ArtifactDir: artifactDir}); err != nil {
				t.Fatalf("BuildPlugin() error = %v", err)
			}

			tarPath := filepath.Join(artifactDir, "golem-plugin-test-plugin-"+runtime.GOOS+"-"+runtime.GOARCH+".tar.gz")
			packaged, ok := prebuiltTarFile(t, tarPath, "plugin.yaml")
			if !ok {
				t.Fatal("package has no plugin.yaml")
			}
			m := parsePackagedManifest(t, packaged)
			if m.Prebuilt != tt.wantPrebuilt {
				t.Errorf("packaged prebuilt = %v, want %v:\n%s", m.Prebuilt, tt.wantPrebuilt, packaged)
			}
			if m.Version != "5.1.0" || m.Command != tt.command {
				t.Errorf("packaged manifest version/command = %q/%q, want the stamped 5.1.0 and %q", m.Version, m.Command, tt.command)
			}
			if _, ok := prebuiltTarFile(t, tarPath, "bin/test-plugin"); ok != tt.wantBinary {
				t.Errorf("package holds bin/test-plugin = %v, want %v", ok, tt.wantBinary)
			}
			project, err := os.ReadFile(manifestPath)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(project), "prebuilt") {
				t.Errorf("project plugin.yaml was marked prebuilt; an install from source would skip its build:\n%s", project)
			}
		})
	}
}

func parsePackagedManifest(t *testing.T, content string) *plugin.PluginManifest {
	t.Helper()
	path := filepath.Join(t.TempDir(), "plugin.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := plugin.ParseManifest(path)
	if err != nil {
		t.Fatalf("packaged manifest does not parse: %v\n%s", err, content)
	}
	return m
}

func TestSetManifestBool(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "adds the key", in: "name: x\ncommand: ./b\n", want: "name: x\ncommand: ./b\nprebuilt: true\n"},
		{name: "replaces the key", in: "name: x\nprebuilt: false\ncommand: ./b\n", want: "name: x\nprebuilt: true\ncommand: ./b\n"},
		{name: "replaces a non-boolean value", in: "prebuilt: maybe\n", want: "prebuilt: true\n"},
		{name: "not a mapping", in: "- a\n- b\n", wantErr: true},
		{name: "empty document", in: "", wantErr: true},
		{name: "not yaml", in: "a: [\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := setManifestBool([]byte(tt.in), manifestPrebuiltKey, true)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("setManifestBool() = %q, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("setManifestBool() error = %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("setManifestBool() = %q, want %q", got, tt.want)
			}
		})
	}
}
