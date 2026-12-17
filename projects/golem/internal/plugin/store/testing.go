package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// testFileMode is the mode InstallForTest writes every file with: a stand-in
// command must be executable, and nothing here is secret.
const testFileMode = 0o755

// InstallForTest installs the plugin whose plugin.yaml is manifest, with
// files (paths relative to the plugin, slash-separated) beside it, as the
// active, verified version of the store at dir, replacing that version if it
// is there. It is for tests that need an installed plugin without running an
// install: the layout and state it writes are those of an install (§7.2).
func InstallForTest(dir, manifest string, files map[string]string) error {
	var head struct {
		Name    string `yaml:"name"`
		Version string `yaml:"version"`
	}
	if err := yaml.Unmarshal([]byte(manifest), &head); err != nil {
		return fmt.Errorf("reading the test plugin's manifest: %w", err)
	}
	s, err := Open(dir)
	if err != nil {
		return err
	}
	vdir, err := s.VersionPath(head.Name, head.Version)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(vdir); err != nil {
		return err
	}
	if err := writeTestFiles(vdir, manifest, files); err != nil {
		return err
	}
	return s.Update(func(st *State) error {
		st.Install(head.Name, head.Version, "", &Version{InstalledAt: Now(), Verified: true, Describe: DescribeStatic})
		return nil
	})
}

// writeTestFiles writes the manifest and files of a test plugin into vdir.
func writeTestFiles(vdir, manifest string, files map[string]string) error {
	all := map[string]string{"plugin.yaml": manifest}
	for rel, body := range files {
		all[rel] = body
	}
	for rel, body := range all {
		path := filepath.Join(vdir, filepath.FromSlash(rel))
		if !filepath.IsLocal(filepath.FromSlash(rel)) {
			return errors.New("test plugin file " + rel + " is outside the plugin")
		}
		if err := os.MkdirAll(filepath.Dir(path), testFileMode); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(body), testFileMode); err != nil { //nolint:gosec // a stand-in command must be executable
			return err
		}
	}
	return nil
}
