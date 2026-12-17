package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// These tests pin the contract that a config file Golem cannot read is
// never silently downgraded to "the config is empty". Only a genuinely absent
// file may be seeded with defaults; every other read failure is fatal and must
// leave the file byte-for-byte untouched.
//
// The defect they cover is a composition, not a single bad branch: viper's read
// error was logged and execution continued, a config repair pass then saw an
// empty in-memory config, legitimately concluded the required clusters were
// missing, and wrote them out — over the user's file. So every assertion below
// checks the *file on disk* as well as the returned error; asserting only on the
// error would pass against code that still overwrites.

// strptr returns a pointer to s, so a table case can distinguish "no config
// file at all" (nil) from "an empty config file" ("") — the two behave
// differently and the difference is the whole point of the absent-file case.
func strptr(s string) *string { return &s }

type unreadableConfigCase struct {
	name string

	// makeDir creates the config directory before InitConfig runs.
	// When false the directory is absent too (true first-run).
	makeDir bool
	// contents is the config.yaml body. nil means the file is not created.
	contents *string
	// fileMode is the mode for config.yaml; 0 means 0644.
	fileMode os.FileMode
	// dirMode is applied to the config directory after the file is written;
	// 0 means leave it writable.
	dirMode os.FileMode
	// needsNonRoot skips the case under uid 0, where permission bits are
	// not enforced and the scenario cannot be set up at all.
	needsNonRoot bool

	wantErr bool
	// wantErrContains are substrings the error must name, so the user can
	// find the offending file and the parse failure inside it.
	wantErrContains []string
	// wantBytesUnchanged asserts config.yaml is identical afterwards.
	wantBytesUnchanged bool
	// wantContains are substrings config.yaml must hold afterwards.
	wantContains []string
	// wantAbsent asserts that reading created neither the file nor, when it
	// was not there, the directory.
	wantAbsent bool
}

// reportedConfig is the exact file from the original reproducer.
const reportedConfig = "clusters:\n  prod:\n    kube-context: keepme\n[[[ typo\n"

func unreadableConfigCases() []unreadableConfigCase {
	return append(readableConfigCases(), fatalConfigCases()...)
}

// readableConfigCases are the inputs viper can parse, and the absent file of a
// first run. None is rewritten by loading it.
func readableConfigCases() []unreadableConfigCase {
	return []unreadableConfigCase{
		{
			name:       "absent config file is not created",
			makeDir:    true,
			wantAbsent: true,
		},
		{
			name:       "absent config directory is not created",
			wantAbsent: true,
		},
		{
			name:     "empty file parses as an empty config",
			makeDir:  true,
			contents: strptr(""),
			// Parses cleanly, so it is not reseeded with defaults.
			wantBytesUnchanged: true,
		},
		{
			name:         "valid config keeps its settings",
			makeDir:      true,
			contents:     strptr("auto-update: false\nclusters:\n  prod:\n    kube-context: keepme\n"),
			wantContains: []string{"keepme", "auto-update: false"},
		},
		{
			name:         "valid config with an unrecognised key keeps the key",
			makeDir:      true,
			contents:     strptr("auto-update: false\nnot-a-golem-key: hello\n"),
			wantContains: []string{"not-a-golem-key: hello"},
		},
	}
}

// fatalConfigCases are the inputs viper cannot turn into a config. Every one of
// them must abort with an error and leave the file exactly as it was.
func fatalConfigCases() []unreadableConfigCase {
	return []unreadableConfigCase{
		{
			name:               "reported bug: a trailing typo must not cost the file",
			makeDir:            true,
			contents:           strptr(reportedConfig),
			wantErr:            true,
			wantErrContains:    []string{"config.yaml", "yaml:"},
			wantBytesUnchanged: true,
			wantContains:       []string{"keepme"},
		},
		{
			name:               "truncated file",
			makeDir:            true,
			contents:           strptr("clusters:\n  prod:\n    kube-context: keepme\n    registries: [a, b\n"),
			wantErr:            true,
			wantErrContains:    []string{"config.yaml", "yaml:"},
			wantBytesUnchanged: true,
		},
		{
			name:               "one badly indented key",
			makeDir:            true,
			contents:           strptr("auto-update: false\n  kube-context: keepme\n"),
			wantErr:            true,
			wantErrContains:    []string{"config.yaml", "yaml:"},
			wantBytesUnchanged: true,
		},
		{
			name:               "valid YAML of the wrong shape: a top-level sequence",
			makeDir:            true,
			contents:           strptr("- keepme\n- second\n"),
			wantErr:            true,
			wantErrContains:    []string{"config.yaml", "yaml:"},
			wantBytesUnchanged: true,
		},
		{
			name:               "valid YAML of the wrong shape: a top-level scalar",
			makeDir:            true,
			contents:           strptr("keepme\n"),
			wantErr:            true,
			wantErrContains:    []string{"config.yaml", "yaml:"},
			wantBytesUnchanged: true,
		},
		{
			// A read-only FILE was the only thing that ever protected this
			// config: viper's write failed, so the file survived by accident.
			name:               "malformed file that is read-only",
			makeDir:            true,
			contents:           strptr(reportedConfig),
			fileMode:           0o444,
			needsNonRoot:       true,
			wantErr:            true,
			wantBytesUnchanged: true,
		},
		{
			// A read-only DIRECTORY protected nothing: viper rewrites the
			// existing file, which needs write permission on the file, not on
			// the directory. This is the case that was DESTROYED at HEAD.
			name:               "malformed file in a read-only directory",
			makeDir:            true,
			contents:           strptr(reportedConfig),
			dirMode:            0o555,
			needsNonRoot:       true,
			wantErr:            true,
			wantBytesUnchanged: true,
			wantContains:       []string{"keepme"},
		},
		{
			name:               "unreadable file",
			makeDir:            true,
			contents:           strptr(reportedConfig),
			fileMode:           0o000,
			needsNonRoot:       true,
			wantErr:            true,
			wantErrContains:    []string{"config.yaml"},
			wantBytesUnchanged: true,
		},
	}
}

func TestInitConfig_UnreadableConfigIsFatalAndWritesNothing(t *testing.T) {
	for _, tc := range unreadableConfigCases() {
		t.Run(tc.name, func(t *testing.T) {
			if tc.needsNonRoot && os.Getuid() == 0 {
				t.Skip("permission bits are not enforced for root")
			}
			resetViper()

			dir := filepath.Join(t.TempDir(), "golem")
			cfgPath := filepath.Join(dir, "config.yaml")
			before := tc.setup(t, dir, cfgPath)
			configDir = dir

			err := InitConfig()

			tc.assertErr(t, err)
			tc.assertFile(t, dir, cfgPath, before)
		})
	}
}

// setup materialises the case on disk and returns the original file bytes.
func (tc unreadableConfigCase) setup(t *testing.T, dir, cfgPath string) []byte {
	t.Helper()
	if !tc.makeDir {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	// Restore permissions before t.TempDir's own cleanup tries to remove the
	// tree; cleanups run last-registered-first, so these run first.
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	t.Cleanup(func() { _ = os.Chmod(cfgPath, 0o644) })

	var before []byte
	if tc.contents != nil {
		mode := tc.fileMode
		if mode == 0 {
			mode = 0o644
		}
		if err := os.WriteFile(cfgPath, []byte(*tc.contents), mode); err != nil {
			t.Fatalf("write %s: %v", cfgPath, err)
		}
		before = []byte(*tc.contents)
	}
	if tc.dirMode != 0 {
		if err := os.Chmod(dir, tc.dirMode); err != nil {
			t.Fatalf("chmod %s: %v", dir, err)
		}
	}
	return before
}

func (tc unreadableConfigCase) assertErr(t *testing.T, err error) {
	t.Helper()
	if !tc.wantErr {
		if err != nil {
			t.Fatalf("InitConfig() = %v, want nil", err)
		}
		return
	}
	if err == nil {
		t.Fatal("InitConfig() = nil, want an error: a config Golem cannot read must never be treated as an empty one")
	}
	var unreadable *UnreadableConfigError
	if !errors.As(err, &unreadable) {
		t.Fatalf("InitConfig() error is %T, want *UnreadableConfigError so callers can tell this apart from a first run", err)
	}
	for _, want := range tc.wantErrContains {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func (tc unreadableConfigCase) assertFile(t *testing.T, dir, cfgPath string, before []byte) {
	t.Helper()
	if tc.wantAbsent {
		tc.assertNothingCreated(t, dir)
		return
	}
	if tc.fileMode == 0o000 {
		// The case deliberately made the file unreadable; restore just enough
		// to inspect what is left of it.
		if err := os.Chmod(cfgPath, 0o644); err != nil {
			t.Fatalf("chmod %s: %v", cfgPath, err)
		}
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("config file is missing after InitConfig: %v", err)
	}
	if tc.wantBytesUnchanged && !bytes.Equal(before, after) {
		t.Errorf("config file was rewritten.\n--- before ---\n%s\n--- after ---\n%s", before, after)
	}
	for _, want := range tc.wantContains {
		if !strings.Contains(string(after), want) {
			t.Errorf("config file no longer contains %q; contents:\n%s", want, after)
		}
	}
	if tc.wantErr {
		// "Write nothing" includes not leaving a backup behind: the report records
		// that the destroyed file had no recoverable copy anywhere, so a fix
		// that quietly starts dropping .bak files is a different contract and
		// must be an explicit, documented one.
		if names := dirEntryNames(t, dir); len(names) != 1 || names[0] != "config.yaml" {
			t.Errorf("InitConfig wrote to the config dir despite a fatal read error: %v", names)
		}
	}
}

func (tc unreadableConfigCase) assertNothingCreated(t *testing.T, dir string) {
	t.Helper()
	if !tc.makeDir {
		if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Lstat(%s) = %v, want the directory left absent", dir, err)
		}
		return
	}
	if names := dirEntryNames(t, dir); len(names) != 0 {
		t.Errorf("InitConfig created %v", names)
	}
}

func dirEntryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

// TestInitConfig_UnreadableConfigIsNotSilentlyRunWithDefaults covers the
// secondary finding in the report. When the write happened to be blocked, the failure
// inverted rather than disappearing: Golem exited 0 and ran with an empty
// config, so every setting in the malformed file was silently ignored — the
// same defect either destroys your settings or discards them, and never says
// which. Reporting the read failure is what removes both halves.
func TestInitConfig_UnreadableConfigIsNotSilentlyRunWithDefaults(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("permission bits are not enforced for root")
	}
	resetViper()

	dir := filepath.Join(t.TempDir(), "golem")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	cfgPath := filepath.Join(dir, "config.yaml")
	// auto-update is deliberately set to the opposite of its default, so a
	// silent fallback to defaults is observable rather than indistinguishable.
	const malformed = "auto-update: false\nclusters:\n  prod:\n    kube-context: keepme\n[[[ typo\n"
	if err := os.WriteFile(cfgPath, []byte(malformed), 0o444); err != nil {
		t.Fatalf("write %s: %v", cfgPath, err)
	}
	t.Cleanup(func() { _ = os.Chmod(cfgPath, 0o644) })
	configDir = dir

	err := InitConfig()

	if err == nil {
		t.Fatal("InitConfig() = nil: Golem would run on with auto-update defaulted back to true, silently ignoring the file")
	}
	if !AutoUpdate() {
		t.Error("guard: expected the in-memory config to have fallen back to defaults, which is exactly why continuing is unsafe")
	}
	if viper.GetString("clusters.prod.kube-context") != "" {
		t.Error("guard: expected the malformed file to have contributed nothing to the in-memory config")
	}
}
