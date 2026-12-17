package config

// Every write of config.yaml goes through this file: under the config lock, to
// a temporary file that then takes the place of the old one.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/viper"
)

const (
	// stagedConfigPattern names the temporary file; viper picks its output
	// format from the extension.
	stagedConfigPattern = ".config-*.yaml"

	// ownerWrite is the permission bit a user clears to make a file read-only.
	ownerWrite os.FileMode = 0o200

	errWritingFmt = "writing %s: %w"
)

var (
	// linkFn is the seam through which a new config.yaml is linked into place.
	linkFn = os.Link

	errReadOnlyConfig = errors.New("the file is read-only")
	errNoConfigPath   = errors.New("no config directory is available")
)

// MakeDir creates dir and any missing parents. A missing config directory on
// the way is created first, with its own restricted mode, so that writing
// something below it cannot leave it readable by other users.
func MakeDir(dir string) error {
	if base := ConfigDir(); base != "" && isWithin(dir, base) {
		if err := makeConfigDir(base); err != nil {
			return err
		}
	}
	return os.MkdirAll(dir, 0o755)
}

// EnsureConfigFile writes the default config.yaml when there is none, creating
// the config directory for it. An existing file is left as it is.
func EnsureConfigFile() error {
	return withConfigLock(func(path, target string) error {
		if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return writeConfigFile(path, target)
	})
}

// updateConfigFile is how config.yaml is changed. Holding the config lock, it
// re-reads the file, so that nothing saved since this process loaded it is
// lost, applies mutate and replaces the file. An error from mutate is returned
// as it is, and nothing is written.
func updateConfigFile(mutate func() error) error {
	var mutateErr error
	err := withConfigLock(func(path, target string) error {
		if err := refreshFromFile(path); err != nil {
			return err
		}
		if mutateErr = mutate(); mutateErr != nil {
			return nil
		}
		return writeConfigFile(path, target)
	})
	if mutateErr != nil {
		return mutateErr
	}
	if err != nil {
		return fmt.Errorf(errSaveConfig, err)
	}
	return nil
}

// withConfigLock runs fn holding the config lock, with the path of config.yaml
// and the file it resolves to.
func withConfigLock(fn func(path, target string) error) error {
	path, err := preparedConfigPath()
	if err != nil {
		return err
	}
	target, err := resolveTarget(path)
	if err != nil {
		return fmt.Errorf(errLockingFmt, path, err)
	}
	unlock, err := lockTarget(target)
	if err != nil {
		return err
	}
	defer unlock()
	return fn(path, target)
}

// preparedConfigPath returns the config.yaml a write goes to, creating the
// config directory, or its fallback, when the file belongs there.
func preparedConfigPath() (string, error) {
	path := ConfigFilePath()
	if path == "" {
		return "", errNoConfigPath
	}
	if configDir == "" || filepath.Dir(path) != configDir {
		return path, nil
	}
	if err := ensureConfigDir(); err != nil {
		return "", err
	}
	if filepath.Dir(path) != configDir { // ensureConfigDir fell back
		path = filepath.Join(configDir, configFileName)
		viper.SetConfigFile(path)
	}
	return path, nil
}

// refreshFromFile rebuilds the loaded settings from path, when it exists. A
// file that cannot be parsed is reported and left alone: writing over it would
// destroy it.
func refreshFromFile(path string) error {
	probe := viper.New()
	probe.SetConfigFile(path)
	probe.SetConfigType("yaml")
	switch err := probe.ReadInConfig(); {
	case configFileMissing(err):
		return nil
	case err != nil:
		return &UnreadableConfigError{Path: path, Err: err}
	}
	return reloadFromConfigFile(path)
}

// writeConfigFile replaces the file atomically with the loaded settings, so no
// reader sees it partly written. A symlinked config.yaml keeps its link, an
// existing file keeps its mode and owner, and a file holding a secret is never
// left readable by other users. The caller holds the config lock.
func writeConfigFile(path, target string) error {
	mode, exists, err := targetMode(target)
	if err != nil {
		return fmt.Errorf(errWritingFmt, path, err)
	}
	if configHasSecrets() {
		mode &= secretConfigFileMode
	}
	staged, err := stageConfig(path, target, mode)
	if err != nil {
		return fmt.Errorf(errWritingFmt, path, err)
	}
	defer func() { _ = os.Remove(staged) }() // no-op once renamed

	publish := publishNew
	if exists {
		keepOwner(staged, target)
		publish = os.Rename
	} else {
		keepOwner(staged, filepath.Dir(target))
	}
	if err := publish(staged, target); err != nil {
		return fmt.Errorf(errWritingFmt, path, err)
	}
	return nil
}

// publishNew puts staged at target, where there was no file. It links rather
// than renames: link fails when a file has appeared meanwhile, from a writer
// that takes no lock, instead of replacing it. Where link fails for any other
// reason, as on filesystems without hard links, it renames; the config lock
// still serialises the writers that take it.
func publishNew(staged, target string) error {
	err := linkFn(staged, target)
	if err == nil || errors.Is(err, os.ErrExist) {
		return err
	}
	return os.Rename(staged, target)
}

// targetMode returns the mode the replacement of target must carry, and whether
// target exists.
func targetMode(target string) (os.FileMode, bool, error) {
	info, err := os.Stat(target)
	if errors.Is(err, os.ErrNotExist) {
		return defaultConfigFileMode, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	// A rename would replace a file the user made read-only on purpose.
	if info.Mode().Perm()&ownerWrite == 0 {
		return 0, false, errReadOnlyConfig
	}
	return info.Mode().Perm(), true, nil
}

// stageConfig writes the loaded settings to a temporary file beside target,
// which is created 0600 so a secret is never exposed, and then given mode.
func stageConfig(path, target string, mode os.FileMode) (string, error) {
	tmp, err := os.CreateTemp(filepath.Dir(target), stagedConfigPattern)
	if err != nil {
		return "", err
	}
	staged := tmp.Name()
	err = tmp.Close()
	if err == nil {
		err = viper.WriteConfigAs(staged) // viper syncs what it writes
	}
	// WriteConfigAs may rebind viper to what it wrote.
	viper.SetConfigFile(path)
	if err == nil {
		err = os.Chmod(staged, mode)
	}
	if err != nil {
		_ = os.Remove(staged)
		return "", err
	}
	return staged, nil
}
