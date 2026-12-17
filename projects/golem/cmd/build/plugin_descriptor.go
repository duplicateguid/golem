package build

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdlog"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/descriptor"

	"github.com/spf13/cobra"
)

// descriptorOutFlag is the required output flag of plugin-descriptor.
const descriptorOutFlag = "out"

func newPluginDescriptorCmd() *cobra.Command {
	var root, out string

	cmd := &cobra.Command{
		Use:   "plugin-descriptor <fragment-or-dir>...",
		Short: "Merge plugin descriptor fragments for a release",
		Long: `Write the ` + descriptor.FileName + ` of a release that carries several plugins.

Each "gol build plugin" writes a fragment describing the plugin it packaged.
This command takes the repository's root descriptor and overlays the version,
golemVersion and platforms of each fragment on the matching entry. Directories
are searched for ` + descriptor.FileName + ` files. Root entries without a
fragment are left out.

It fails if no fragment is found, if a fragment names a plugin the root
descriptor does not list, or if two fragments give one plugin different
versions.

Examples:
  gol build plugin-descriptor --out release/` + descriptor.FileName + ` ./fragments
  gol build plugin-descriptor --root ../plugins --out out.yaml a/` + descriptor.FileName,
		Args: cobra.MinimumNArgs(1),
		RunE: cmdlog.WrapRunE("build", wireRunners, func(_ *cobra.Command, args []string) error {
			return executePluginDescriptor(root, out, args)
		}),
	}

	cmd.Flags().StringVar(&root, "root", ".", "Directory holding the repository's "+descriptor.FileName)
	cmd.Flags().StringVar(&out, descriptorOutFlag, "", "File to write the release descriptor to (required)")
	// The flag is declared on the line above, so marking it cannot fail.
	_ = cmd.MarkFlagRequired(descriptorOutFlag)

	return cmd
}

// executePluginDescriptor merges the fragments found in inputs onto the root
// descriptor of the repository at root and writes the result to out.
func executePluginDescriptor(root, out string, inputs []string) error {
	base, err := readDescriptor(filepath.Join(root, descriptor.FileName))
	if err != nil {
		return err
	}

	paths, err := findFragments(inputs, out)
	if err != nil {
		return err
	}
	fragments := make([]*descriptor.Repo, 0, len(paths))
	for _, path := range paths {
		fragment, err := readDescriptor(path)
		if err != nil {
			return err
		}
		fragments = append(fragments, fragment)
	}

	merged, err := descriptor.Merge(base, fragments...)
	if err != nil {
		return err
	}
	if err := writeDescriptor(out, merged); err != nil {
		return err
	}

	cmdlog.Printf("Wrote %s for %d plugin(s)\n", out, len(merged.Plugins))
	return nil
}

// findFragments returns the files named by inputs: each file as given, and each
// directory's descriptor files at any depth. A descriptor found at out is an
// earlier result, not a fragment.
func findFragments(inputs []string, out string) ([]string, error) {
	var found []string
	for _, input := range inputs {
		err := filepath.WalkDir(input, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if isFragment(path, input, entry, out) {
				found = append(found, path)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("searching %s for descriptor fragments: %w", input, err)
		}
	}
	if len(found) == 0 {
		return nil, errors.New("no descriptor fragment found")
	}
	return found, nil
}

// isFragment reports whether the walked path is a fragment: the input itself
// when it is a file, else a descriptor file below it other than out.
func isFragment(path, input string, entry fs.DirEntry, out string) bool {
	if entry.IsDir() {
		return false
	}
	if path == input {
		return true
	}
	return entry.Name() == descriptor.FileName && filepath.Clean(path) != filepath.Clean(out)
}

func readDescriptor(path string) (*descriptor.Repo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading descriptor: %w", err)
	}
	repo, err := descriptor.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return repo, nil
}

func writeDescriptor(path string, repo *descriptor.Repo) error {
	data, err := descriptor.Marshal(repo)
	if err != nil {
		return fmt.Errorf("encoding the release descriptor: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("creating the output directory: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("writing the release descriptor: %w", err)
	}
	return nil
}
