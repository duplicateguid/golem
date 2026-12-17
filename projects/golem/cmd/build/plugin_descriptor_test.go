package build

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/descriptor"
)

const (
	rootDescriptor = `apiVersion: golem.udit.ca/v1
kind: PluginRepo
plugins:
  - name: alpha
    path: projects/golem-alpha
    shortDescription: First
  - name: beta
    path: projects/golem-beta
    shortDescription: Second
  - name: unbuilt
    path: projects/golem-unbuilt
    shortDescription: Third
`
	fragmentHeader = "apiVersion: golem.udit.ca/v1\nkind: PluginRepo\nplugins:\n"
)

func fragment(name, version, platform string) string {
	return fragmentHeader +
		"  - name: " + name + "\n" +
		"    path: projects/golem-" + name + "\n" +
		"    shortDescription: from the fragment\n" +
		"    version: \"" + version + "\"\n" +
		"    platforms: [" + platform + "]\n"
}

// writeTree writes each file, keyed by slash path, below a new directory.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func readRelease(t *testing.T, path string) *descriptor.Repo {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := descriptor.Parse(data)
	if err != nil {
		t.Fatalf("parsing %s: %v\n%s", path, err, data)
	}
	return repo
}

func TestExecutePluginDescriptorMergesFragments(t *testing.T) {
	dir := writeTree(t, map[string]string{
		descriptor.FileName:                            rootDescriptor,
		"downloads/beta/" + descriptor.FileName:        fragment("beta", "2.0.0", "linux/amd64"),
		"downloads/alpha-linux/" + descriptor.FileName: fragment("alpha", "1.0.0", "linux/amd64"),
		"downloads/notes.yaml":                         "not: a descriptor\n",
		"extra/alpha-windows.yaml":                     fragment("alpha", "1.0.0", "windows/amd64"),
	})
	// The output is inside a searched directory, so a second run finds it.
	out := filepath.Join(dir, "downloads", descriptor.FileName)
	inputs := []string{filepath.Join(dir, "downloads"), filepath.Join(dir, "extra", "alpha-windows.yaml")}

	var first []byte
	for run := range 2 {
		if err := executePluginDescriptor(dir, out, inputs); err != nil {
			t.Fatalf("run %d: executePluginDescriptor() error = %v", run, err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if run == 0 {
			first = data
		} else if string(data) != string(first) {
			t.Errorf("second run changed the result:\n%s\nwas:\n%s", data, first)
		}
	}

	repo := readRelease(t, out)
	if len(repo.Plugins) != 2 {
		t.Fatalf("release lists %d plugins, want the 2 built: %+v", len(repo.Plugins), repo.Plugins)
	}
	alpha := repo.Plugins[0]
	if alpha.Name != "alpha" || alpha.Version != "1.0.0" || alpha.ShortDescription != "First" ||
		!slices.Equal(alpha.Platforms, []string{"linux/amd64", "windows/amd64"}) {
		t.Errorf("alpha = %+v, want the root entry at 1.0.0 on both platforms", alpha)
	}
}

func TestExecutePluginDescriptorFails(t *testing.T) {
	const fragments = "fragments"
	good := fragment("alpha", "1.0.0", "linux/amd64")
	tests := []struct {
		name    string
		files   map[string]string
		input   string
		out     string
		wantErr string
	}{
		{
			name:    "no root descriptor",
			files:   map[string]string{fragments + "/" + descriptor.FileName: good},
			wantErr: "reading descriptor",
		},
		{
			name:    "invalid root descriptor",
			files:   map[string]string{descriptor.FileName: "kind: Other\n"},
			wantErr: "parsing",
		},
		{
			name:    "missing input",
			files:   map[string]string{descriptor.FileName: rootDescriptor},
			wantErr: "searching",
		},
		{
			name: "no fragment",
			files: map[string]string{
				descriptor.FileName:         rootDescriptor,
				fragments + "/unrelated.md": "",
			},
			wantErr: "no descriptor fragment found",
		},
		{
			name: "invalid fragment",
			files: map[string]string{
				descriptor.FileName:                     rootDescriptor,
				fragments + "/a/" + descriptor.FileName: "kind: Other\n",
			},
			wantErr: "parsing",
		},
		{
			name: "two versions",
			files: map[string]string{
				descriptor.FileName:                     rootDescriptor,
				fragments + "/a/" + descriptor.FileName: good,
				fragments + "/b/" + descriptor.FileName: fragment("alpha", "1.1.0", "linux/arm64"),
			},
			wantErr: "two versions",
		},
		{
			name: "output below a file",
			files: map[string]string{
				descriptor.FileName:                     rootDescriptor,
				fragments + "/a/" + descriptor.FileName: good,
			},
			out:     descriptor.FileName + "/out.yaml",
			wantErr: "creating the output directory",
		},
		{
			name: "output is a directory",
			files: map[string]string{
				descriptor.FileName:                     rootDescriptor,
				fragments + "/a/" + descriptor.FileName: good,
			},
			out:     fragments,
			wantErr: "writing the release descriptor",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := writeTree(t, tt.files)
			out := tt.out
			if out == "" {
				out = "release.yaml"
			}
			err := executePluginDescriptor(dir, filepath.Join(dir, filepath.FromSlash(out)),
				[]string{filepath.Join(dir, fragments)})
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("executePluginDescriptor() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestPluginDescriptorCmd(t *testing.T) {
	cmd := mustFindSubCmd(t, newTestCmd(), "plugin-descriptor")
	if err := cmd.Args(cmd, nil); err == nil {
		t.Error("expected a fragment argument to be required")
	}
	out := cmd.Flags().Lookup(descriptorOutFlag)
	if out == nil || out.Annotations["cobra_annotation_bash_completion_one_required_flag"] == nil {
		t.Error("expected --out to be a required flag")
	}

	dir := writeTree(t, map[string]string{
		descriptor.FileName:         rootDescriptor,
		"in/" + descriptor.FileName: fragment("beta", "2.0.0", "linux/amd64"),
	})
	// The command wrapper writes its log below the working directory.
	t.Chdir(dir)
	build := newTestCmd()
	build.SetArgs([]string{"plugin-descriptor", "--out", "release.yaml", "in"})
	if err := build.Execute(); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if repo := readRelease(t, filepath.Join(dir, "release.yaml")); len(repo.Plugins) != 1 {
		t.Errorf("release = %+v, want only beta", repo.Plugins)
	}
}

func TestPluginNoDescriptorFlag(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "descriptors by default", args: []string{"plugin", "demo"}},
		{name: "--no-descriptor", args: []string{"plugin", "demo", "--no-descriptor"}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var captured builder.PluginBuildOptions
			stubBuildPluginFn(t, func(opts builder.PluginBuildOptions) error {
				captured = opts
				return nil
			})
			t.Chdir(t.TempDir())
			cmd := newTestCmd()
			cmd.SetArgs(tt.args)
			if err := cmd.Execute(); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if captured.NoDescriptor != tt.want {
				t.Errorf("NoDescriptor = %v, want %v", captured.NoDescriptor, tt.want)
			}
		})
	}
}
