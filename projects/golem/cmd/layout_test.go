package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
)

// layoutTree is a root with `build images`, `plugin list` and `update`, the
// first carrying a --container-dir flag bound to the returned string.
func layoutTree(t *testing.T, layoutFile string) (root *cobra.Command, containerDir *string) {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile(filepath.Join(dir, ".golem.yaml"), []byte(layoutFile), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "docker"), 0o750); err != nil {
		t.Fatal(err)
	}
	containerDir = new(string)
	root = &cobra.Command{Use: "gol"}
	build, images := &cobra.Command{Use: "build"}, &cobra.Command{Use: "images"}
	images.Flags().StringVar(containerDir, containerDirFlag, "./images", "")
	build.AddCommand(images)
	plugin := &cobra.Command{Use: "plugin"}
	plugin.AddCommand(&cobra.Command{Use: "list"})
	root.AddCommand(build, plugin, &cobra.Command{Use: "update"})
	return root, containerDir
}

func find(t *testing.T, root *cobra.Command, args ...string) *cobra.Command {
	t.Helper()
	cmd, _, err := root.Find(args)
	if err != nil {
		t.Fatal(err)
	}
	return cmd
}

func TestApplyLayoutContainerDir(t *testing.T) {
	tests := []struct {
		name, file, flag, want string
		cmd                    []string
	}{
		{name: "no override", file: "", cmd: []string{"build", "images"}, want: "./images"},
		{name: "override", file: "dirs: {images: docker}", cmd: []string{"build", "images"}, want: "./docker"},
		{name: "a parent reads its subcommand's flag", file: "dirs: {images: docker}", cmd: []string{"build"}, want: "./docker"},
		{name: "an explicit flag wins", file: "dirs: {images: docker}", flag: "./images", cmd: []string{"build", "images"}, want: "./images"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, containerDir := layoutTree(t, tt.file)
			cmd := find(t, root, tt.cmd...)
			if tt.flag != "" {
				if err := cmd.Flags().Set(containerDirFlag, tt.flag); err != nil {
					t.Fatal(err)
				}
			}
			if err := applyLayout(cmd); err != nil {
				t.Fatalf("applyLayout() error = %v", err)
			}
			if *containerDir != tt.want {
				t.Errorf("container dir = %q, want %q", *containerDir, tt.want)
			}
		})
	}
}

func TestApplyLayoutInvalidFile(t *testing.T) {
	root, _ := layoutTree(t, "dirs: {image: docker}")
	for _, tt := range []struct {
		cmd     []string
		wantErr bool
	}{
		{[]string{"build"}, true},
		{[]string{"build", "images"}, true},
		{[]string{"plugin", "list"}, false},
		{[]string{"update"}, false},
	} {
		if err := applyLayout(find(t, root, tt.cmd...)); (err != nil) != tt.wantErr {
			t.Errorf("applyLayout(%v) error = %v, want error %v", tt.cmd, err, tt.wantErr)
		}
	}
}
