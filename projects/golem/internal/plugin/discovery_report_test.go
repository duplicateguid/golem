package plugin

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// ---------------------------------------------------------------------------
// Every directory in the plugin dir must be accounted for
// ---------------------------------------------------------------------------

// pluginFixture describes one directory to lay down under a plugin dir.
type pluginFixture struct {
	// dir is the directory name, which is also what the user typed to install
	// it and what they will type to ask about it.
	dir string
	// manifest is the literal plugin.yaml body. An empty string writes no
	// manifest at all.
	manifest string
	// binary, when non-empty, is written to bin/b with mode 0755 unless
	// notExecutable is set.
	binary string
	// notExecutable writes the binary without the executable bit.
	notExecutable bool
}

// write lays the fixture down under pluginDir.
func (f pluginFixture) write(t *testing.T, pluginDir string) {
	t.Helper()
	dir := filepath.Join(pluginDir, f.dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("creating %s: %v", dir, err)
	}
	if f.binary != "" {
		mode := os.FileMode(0o755)
		if f.notExecutable {
			mode = 0o644
		}
		if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
			t.Fatalf("creating bin dir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "bin", "b"), []byte(f.binary), mode); err != nil {
			t.Fatalf("writing binary: %v", err)
		}
	}
	if f.manifest != "" {
		if err := os.WriteFile(filepath.Join(dir, ManifestFileName), []byte(f.manifest), 0o644); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}
	}
}

// validManifest renders a loadable manifest for a directory of the same name.
func validManifest(name, extra string) string {
	return "apiVersion: golem.udit.ca/v2\n" +
		"name: " + name + "\n" +
		"version: 1.0.0\n" +
		"shortDescription: " + name + " probe\n" +
		"golemMajor: 1\n" +
		"examples: [\"x\"]\n" +
		"command: ./bin/b\n" +
		extra
}

const shellStub = "#!/bin/sh\ntrue\n"

// discoveryNeighbourhood is the shared fixture set: every shape a plugin
// directory can take, loadable and not. It is shared by the discovery tests and
// by the cmd-layer tests that assert `list` and `info` agree about each one,
// because this is precisely a case where the two disagree.
func discoveryNeighbourhood() []pluginFixture {
	return []pluginFixture{
		{dir: "good", manifest: validManifest("good", ""), binary: shellStub},
		{dir: "off", manifest: validManifest("off", "enabled: false\n"), binary: shellStub},
		{dir: "extra", manifest: validManifest("extra", "unknownField: 3\n"), binary: shellStub},

		{dir: "truncated", manifest: "apiVersion: golem.udit.ca/v2\nname: trunc", binary: shellStub},
		{dir: "broken", manifest: "apiVersion: golem.udit.ca/v2\nname: broken\n  bad: indent\n", binary: shellStub},
		{dir: "emptyfile", manifest: "\n", binary: shellStub},
		{dir: "futurever", manifest: strings.Replace(validManifest("futurever", ""), "golem.udit.ca/v2", "golem.udit.ca/v99", 1), binary: shellStub},
		{dir: "mismatch", manifest: validManifest("totally-different", ""), binary: shellStub},
		{dir: "quotedbool", manifest: validManifest("quotedbool", "enabled: \"false\"\n"), binary: shellStub},
		{dir: "nomanifest", binary: shellStub},
		{dir: "nobin", manifest: validManifest("nobin", "")},
		{dir: "notexec", manifest: validManifest("notexec", ""), binary: shellStub, notExecutable: true},
	}
}

// writeNeighbourhood lays down every fixture and returns the plugin dir.
func writeNeighbourhood(t *testing.T) string {
	t.Helper()
	pluginDir := t.TempDir()
	for _, f := range discoveryNeighbourhood() {
		f.write(t, pluginDir)
	}
	return pluginDir
}

// TestDiscoverAll_AccountsForEveryDirectory covers that. Discover swallows every
// per-directory error into log.Debug and drops the entry, so the error never
// reaches a caller and `plugin list` cannot report what it never receives.
//
// The assertion is not that "some directories were reported": it is that each
// named directory is reported with a reason that names its specific cause. A
// report saying "4 plugins could not be loaded" without saying which or why has
// replaced silence with a different silence.
func TestDiscoverAll_AccountsForEveryDirectory(t *testing.T) {
	pluginDir := writeNeighbourhood(t)

	loaded, unloadable, err := DiscoverAll(pluginDir)
	if err != nil {
		t.Fatalf("DiscoverAll() error = %v", err)
	}

	wantLoaded := []string{"extra", "good", "off"}
	gotLoaded := make([]string, 0, len(loaded))
	for _, p := range loaded {
		gotLoaded = append(gotLoaded, p.Manifest.Name)
	}
	sort.Strings(gotLoaded)
	if strings.Join(gotLoaded, ",") != strings.Join(wantLoaded, ",") {
		t.Errorf("DiscoverAll() loaded %v, want %v", gotLoaded, wantLoaded)
	}

	reasons := make(map[string]string, len(unloadable))
	for _, u := range unloadable {
		if u.Reason == nil {
			t.Fatalf("unloadable %q carries a nil Reason; the reason is the whole diagnostic", u.Dir)
		}
		reasons[u.Dir] = u.Reason.Error()
	}

	// Each entry names the directory and a fragment its reason must contain.
	// The fragment is specific to the cause, so a fix that reports every
	// failure as a generic "invalid plugin" does not pass.
	wantReasons := map[string]string{
		"truncated": "manifest",
		"broken":    "mapping values are not allowed",
		"emptyfile": "apiVersion",
		"futurever": "golem.udit.ca/v99",
		"mismatch":  `does not match directory name "mismatch"`,
		// yaml.v3 names the line and the offending scalar rather than the
		// key, so this is the specific text, not a hoped-for one.
		"quotedbool": "cannot unmarshal !!str `false` into bool",
		"nomanifest": "manifest not found",
		"nobin":      "command not found",
		"notexec":    "not executable",
	}

	for dir, want := range wantReasons {
		got, ok := reasons[dir]
		if !ok {
			t.Errorf("directory %q is missing from the unloadable report entirely", dir)
			continue
		}
		if !strings.Contains(got, want) {
			t.Errorf("unloadable %q reason = %q, want it to name %q", dir, got, want)
		}
	}

	if len(unloadable) != len(wantReasons) {
		t.Errorf("DiscoverAll() reported %d unloadable directories, want %d (%v)",
			len(unloadable), len(wantReasons), reasons)
	}
}

// TestDiscoverAll_PathsAreAbsolute asserts the report carries a usable path, so
// a caller can point the user at the file that needs fixing.
func TestDiscoverAll_PathsAreAbsolute(t *testing.T) {
	pluginDir := writeNeighbourhood(t)

	_, unloadable, err := DiscoverAll(pluginDir)
	if err != nil {
		t.Fatalf("DiscoverAll() error = %v", err)
	}
	if len(unloadable) == 0 {
		t.Fatal("no unloadable directories reported, so this test asserts nothing")
	}
	for _, u := range unloadable {
		if !filepath.IsAbs(u.Path) {
			t.Errorf("unloadable %q Path = %q, want an absolute path", u.Dir, u.Path)
		}
		// A plugin the migration left behind is reported where it is; one in
		// the store, at its version directory, <name>/<version>.
		if filepath.Base(u.Path) != u.Dir && filepath.Base(filepath.Dir(u.Path)) != u.Dir {
			t.Errorf("unloadable %q Path = %q, want it to end in the directory name", u.Dir, u.Path)
		}
	}
}

// TestDiscoverAll_OneCorruptPluginDoesNotHideAnother asserts the good plugin
// still loads beside a corrupt one, in both directory orders. A fix that
// aborted discovery on the first bad directory would turn a hidden plugin into
// a hidden plugin dir.
func TestDiscoverAll_OneCorruptPluginDoesNotHideAnother(t *testing.T) {
	tests := []struct {
		name  string
		first pluginFixture
	}{
		{
			name:  "corrupt_sorts_first",
			first: pluginFixture{dir: "aaa-bad", manifest: "not: [valid", binary: shellStub},
		},
		{
			name:  "corrupt_sorts_last",
			first: pluginFixture{dir: "zzz-bad", manifest: "not: [valid", binary: shellStub},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pluginDir := t.TempDir()
			pluginFixture{dir: "mmm-good", manifest: validManifest("mmm-good", ""), binary: shellStub}.write(t, pluginDir)
			tt.first.write(t, pluginDir)

			loaded, unloadable, err := DiscoverAll(pluginDir)
			if err != nil {
				t.Fatalf("DiscoverAll() error = %v", err)
			}
			if len(loaded) != 1 || loaded[0].Manifest.Name != "mmm-good" {
				t.Errorf("DiscoverAll() loaded %d plugins, want just mmm-good", len(loaded))
			}
			if len(unloadable) != 1 || unloadable[0].Dir != tt.first.dir {
				t.Errorf("DiscoverAll() unloadable = %v, want just %q", unloadable, tt.first.dir)
			}
		})
	}
}

// TestDiscoverAll_EmptyAndMissingDirs asserts the boundary cases behave, so a
// caller cannot mistake "nothing installed" for "everything broken".
func TestDiscoverAll_EmptyAndMissingDirs(t *testing.T) {
	tests := []struct {
		name string
		dir  func(*testing.T) string
	}{
		{name: "empty_string", dir: func(*testing.T) string { return "" }},
		{name: "missing_dir", dir: func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent") }},
		{name: "empty_dir", dir: func(t *testing.T) string { return t.TempDir() }},
		{
			name: "file_not_a_dir_is_skipped",
			dir: func(t *testing.T) string {
				d := t.TempDir()
				if err := os.WriteFile(filepath.Join(d, "stray.txt"), []byte("x"), 0o644); err != nil {
					t.Fatalf("writing stray file: %v", err)
				}
				return d
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loaded, unloadable, err := DiscoverAll(tt.dir(t))
			if err != nil {
				t.Fatalf("DiscoverAll() error = %v", err)
			}
			if len(loaded) != 0 {
				t.Errorf("DiscoverAll() loaded %d plugins, want 0", len(loaded))
			}
			if len(unloadable) != 0 {
				t.Errorf("DiscoverAll() reported %d unloadable dirs, want 0 — a plugin dir with "+
					"nothing in it is not a plugin dir full of broken plugins", len(unloadable))
			}
		})
	}
}

// TestDiscover_StillDropsProblems asserts the narrow Discover contract is
// unchanged, so the many existing callers that only want loadable plugins are
// not made to care about the report.
func TestDiscover_StillDropsProblems(t *testing.T) {
	pluginDir := writeNeighbourhood(t)

	plugins, err := Discover(pluginDir)
	if err != nil {
		t.Fatalf("Discover() error = %v", err)
	}
	loaded, _, err := DiscoverAll(pluginDir)
	if err != nil {
		t.Fatalf("DiscoverAll() error = %v", err)
	}
	if len(plugins) != len(loaded) {
		t.Errorf("Discover() returned %d plugins, DiscoverAll() %d — the two must agree about "+
			"what loaded, or they are two discoveries and they will drift", len(plugins), len(loaded))
	}
}

// ---------------------------------------------------------------------------
// `enabled` in a manifest is not the same fact as "this plugin is active"
// ---------------------------------------------------------------------------

// rootWithBuiltins builds a command tree standing in for golem's own, with one
// builtin and one builtin that has children.
func rootWithBuiltins() *cobra.Command {
	root := &cobra.Command{Use: "gol"}
	root.AddCommand(&cobra.Command{Use: "build"})
	root.AddCommand(&cobra.Command{Use: "cluster"})
	return root
}

// TestRegistrationProblem covers the inverse failure: a plugin whose
// name collides with a builtin is correctly refused registration, and is then
// still reported as usable. The refusal and the report must derive from the
// same fact.
func TestRegistrationProblem(t *testing.T) {
	tests := []struct {
		name            string
		manifest        *PluginManifest
		wantErrContains string
	}{
		{
			name:     "free_name_at_root",
			manifest: &PluginManifest{Name: "scan"},
		},
		{
			name:     "free_name_under_an_existing_parent",
			manifest: &PluginManifest{Name: "scan", Parent: "cluster"},
		},
		{
			name:            "collides_with_a_builtin",
			manifest:        &PluginManifest{Name: "build"},
			wantErrContains: "build",
		},
		{
			name:            "parent_does_not_exist",
			manifest:        &PluginManifest{Name: "scan", Parent: "nosuch"},
			wantErrContains: "nosuch",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := RegistrationProblem(rootWithBuiltins(), tt.manifest)

			if tt.wantErrContains == "" {
				if err != nil {
					t.Fatalf("RegistrationProblem() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("RegistrationProblem() = nil, want an error naming %q", tt.wantErrContains)
			}
			if !strings.Contains(err.Error(), tt.wantErrContains) {
				t.Errorf("RegistrationProblem() = %q, want it to name %q", err, tt.wantErrContains)
			}
		})
	}
}

// TestRegistrationProblem_IsIdempotentAcrossRegistration asserts the check
// gives the same answer before and after the plugin registers. Without that,
// the display path and Register would be reading the same tree at two moments
// and disagreeing — which is the shape of the bug, not a fix for it.
func TestRegistrationProblem_IsIdempotentAcrossRegistration(t *testing.T) {
	pluginDir := t.TempDir()
	pluginFixture{dir: "scan", manifest: validManifest("scan", ""), binary: shellStub}.write(t, pluginDir)

	plugins, err := Discover(pluginDir)
	if err != nil {
		t.Fatalf("Discover() error = %v", err)
	}
	if len(plugins) != 1 {
		t.Fatalf("Discover() returned %d plugins, want 1", len(plugins))
	}

	root := rootWithBuiltins()
	if problem := RegistrationProblem(root, plugins[0].Manifest); problem != nil {
		t.Fatalf("RegistrationProblem() before registration = %v, want nil", problem)
	}

	Register(root, plugins, func() ExecutionEnv { return ExecutionEnv{} })

	if problem := RegistrationProblem(root, plugins[0].Manifest); problem != nil {
		t.Errorf("RegistrationProblem() after registration = %v, want nil — a plugin must not "+
			"be reported as conflicting with the command it itself contributed", problem)
	}
}

// TestResolveStatus covers the reporting contract: `plugin info`
// and `plugin list` must not report `enabled` for a plugin that is not and
// cannot be registered.
func TestResolveStatus(t *testing.T) {
	tests := []struct {
		name       string
		fixture    pluginFixture
		wantStatus Status
		wantDetail string
	}{
		{
			name:       "loadable_and_free",
			fixture:    pluginFixture{dir: "scan", manifest: validManifest("scan", ""), binary: shellStub},
			wantStatus: StatusEnabled,
		},
		{
			name:       "opted_out",
			fixture:    pluginFixture{dir: "off", manifest: validManifest("off", "enabled: false\n"), binary: shellStub},
			wantStatus: StatusDisabled,
		},
		{
			name:       "enabled_but_permanently_inert",
			fixture:    pluginFixture{dir: "build", manifest: validManifest("build", ""), binary: shellStub},
			wantStatus: StatusInert,
			wantDetail: "build",
		},
		{
			// A disabled plugin whose name also collides is disabled first:
			// the user's opt-out is the fact they acted on, and re-enabling it
			// would not make it work either.
			name:       "disabled_takes_precedence_over_inert",
			fixture:    pluginFixture{dir: "build", manifest: validManifest("build", "enabled: false\n"), binary: shellStub},
			wantStatus: StatusDisabled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pluginDir := t.TempDir()
			tt.fixture.write(t, pluginDir)

			p, err := DiscoverOne(filepath.Join(pluginDir, tt.fixture.dir))
			if err != nil {
				t.Fatalf("DiscoverOne() error = %v", err)
			}

			status, detail := ResolveStatus(rootWithBuiltins(), p)
			if status != tt.wantStatus {
				t.Errorf("ResolveStatus() status = %q, want %q (detail %q)", status, tt.wantStatus, detail)
			}
			if tt.wantDetail != "" && !strings.Contains(detail, tt.wantDetail) {
				t.Errorf("ResolveStatus() detail = %q, want it to name %q", detail, tt.wantDetail)
			}
			if tt.wantStatus == StatusInert && detail == "" {
				t.Error("ResolveStatus() reported inert with no explanation")
			}
		})
	}
}

// TestDiscoverOne_ReportsWhyADirectoryFailed asserts the single-directory entry
// point carries the same reason the sweep does, so `plugin info <name>` can
// explain what `plugin list` flagged.
func TestDiscoverOne_ReportsWhyADirectoryFailed(t *testing.T) {
	pluginDir := writeNeighbourhood(t)

	_, sweepProblems, err := DiscoverAll(pluginDir)
	if err != nil {
		t.Fatalf("DiscoverAll() error = %v", err)
	}
	if len(sweepProblems) == 0 {
		t.Fatal("the fixture produced no unloadable directories, so this test asserts nothing")
	}

	for _, u := range sweepProblems {
		// `plugin info` explains the directory `plugin list` reported.
		_, oneErr := DiscoverOne(u.Path)
		if oneErr == nil {
			t.Errorf("DiscoverOne(%q) = nil, but the sweep reported %v", u.Dir, u.Reason)
			continue
		}
		if oneErr.Error() != u.Reason.Error() {
			t.Errorf("DiscoverOne(%q) = %q, but the sweep reported %q — one directory must not "+
				"have two explanations", u.Dir, oneErr, u.Reason)
		}
	}
}
