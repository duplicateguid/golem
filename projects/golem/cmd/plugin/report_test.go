package plugin

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/spf13/cobra"
)

// ---------------------------------------------------------------------------
// `plugin list` must account for every directory, and `plugin info`
// must not contradict it
// ---------------------------------------------------------------------------

// reportFixture is one plugin directory laid down for the report tests.
type reportFixture struct {
	dir      string
	manifest string
	withBin  bool
	// wantStatus is what BOTH `plugin list` and `plugin info` must report.
	wantStatus string
	// wantReason is a fragment the diagnostic must contain wherever it is
	// surfaced. Empty for plugins that load and register.
	wantReason string
}

const reportShellStub = "#!/bin/sh\ntrue\n"

func reportManifest(name, extra string) string {
	return "apiVersion: golem.udit.ca/v2\n" +
		"name: " + name + "\n" +
		"version: 1.0.0\n" +
		"shortDescription: " + name + " probe\n" +
		"golemMajor: 1\n" +
		"examples: [\"x\"]\n" +
		"command: ./bin/b\n" +
		extra
}

// reportNeighbourhood is the fixture set the list/info agreement is asserted
// over. This is precisely a case where the two commands disagree about the same
// directory, so every shape is driven through both.
func reportNeighbourhood() []reportFixture {
	return []reportFixture{
		{dir: "good", manifest: reportManifest("good", ""), withBin: true, wantStatus: "enabled"},
		{dir: "off", manifest: reportManifest("off", "enabled: false\n"), withBin: true, wantStatus: "disabled"},
		{
			dir: "build", manifest: reportManifest("build", ""), withBin: true,
			wantStatus: "inert", wantReason: "build",
		},
		{
			dir: "broken", manifest: "apiVersion: golem.udit.ca/v2\nname: broken\n  bad: indent\n", withBin: true,
			wantStatus: "invalid", wantReason: "mapping values are not allowed",
		},
		{
			dir: "mismatch", manifest: reportManifest("totally-different", ""), withBin: true,
			wantStatus: "invalid", wantReason: `does not match directory name "mismatch"`,
		},
		{
			dir: "nobin", manifest: reportManifest("nobin", ""), withBin: false,
			wantStatus: "invalid", wantReason: "command not found",
		},
		{
			dir: "quotedbool", manifest: reportManifest("quotedbool", "enabled: \"false\"\n"), withBin: true,
			wantStatus: "invalid", wantReason: "cannot unmarshal !!str `false` into bool",
		},
		{
			// The residue of a failed install: one that failed after writing the manifest
			// but before producing a binary.
			dir: "halfinstalled", manifest: reportManifest("halfinstalled", ""), withBin: false,
			wantStatus: "invalid", wantReason: "command not found",
		},
	}
}

// setupReportFixtures lays every fixture down under an isolated config dir and
// returns the plugin dir. It asserts the redirection took before returning, so
// no test can operate on a real plugin directory.
func setupReportFixtures(t *testing.T) string {
	t.Helper()
	configDir := t.TempDir()
	restore := config.OverrideConfigDir(configDir)
	t.Cleanup(restore)

	pluginDir := config.PluginDir()
	if !strings.HasPrefix(pluginDir, configDir) {
		t.Fatalf("config override did not take: PluginDir() = %q, want it under %q", pluginDir, configDir)
	}
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		t.Fatalf("creating plugin dir: %v", err)
	}

	for _, f := range reportNeighbourhood() {
		dir := filepath.Join(pluginDir, f.dir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("creating %s: %v", dir, err)
		}
		if f.withBin {
			if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
				t.Fatalf("creating bin dir: %v", err)
			}
			if err := os.WriteFile(filepath.Join(dir, "bin", "b"), []byte(reportShellStub), 0o755); err != nil {
				t.Fatalf("writing binary: %v", err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "plugin.yaml"), []byte(f.manifest), 0o644); err != nil {
			t.Fatalf("writing manifest: %v", err)
		}
	}
	return pluginDir
}

// rootWithList builds a command tree with a `build` builtin so the inert case
// is reachable, and returns the root plus a buffer holding its output.
func rootWithList(t *testing.T, args ...string) (*cobra.Command, *bytes.Buffer) {
	t.Helper()
	root := &cobra.Command{Use: "gol"}
	root.AddCommand(&cobra.Command{Use: "build", Short: "built-in build"})
	root.AddCommand(newListCmd())

	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{"list"}, args...))
	return root, &out
}

// TestList_AccountsForEveryPluginDirectory covers this: `plugin list`, whose
// help text is "List installed plugins", silently omits any installed plugin
// that fails discovery — no count, no warning, nothing at the default log
// level.
//
// The assertion names each directory and requires its specific reason to be
// present, because a report that says "4 plugins could not be loaded" without
// saying which or why has replaced silence with a different silence.
func TestList_AccountsForEveryPluginDirectory(t *testing.T) {
	setupReportFixtures(t)

	root, out := rootWithList(t)
	if err := root.Execute(); err != nil {
		t.Fatalf("plugin list error = %v", err)
	}
	got := out.String()

	for _, f := range reportNeighbourhood() {
		if !strings.Contains(got, f.dir) {
			t.Errorf("plugin list does not mention directory %q at all:\n%s", f.dir, got)
			continue
		}
		if f.wantReason != "" && !strings.Contains(got, f.wantReason) {
			t.Errorf("plugin list does not explain %q; want a reason naming %q. Output:\n%s",
				f.dir, f.wantReason, got)
		}
	}
}

// TestList_StatusIsTheEffectiveStatus asserts the STATUS column states what the
// plugin will actually do. `enabled` in a manifest is a statement of intent;
// "this plugin is active" is a separate fact.
func TestList_StatusIsTheEffectiveStatus(t *testing.T) {
	setupReportFixtures(t)

	root, out := rootWithList(t)
	if err := root.Execute(); err != nil {
		t.Fatalf("plugin list error = %v", err)
	}

	statuses := parseListStatuses(t, out.String())
	for _, f := range reportNeighbourhood() {
		got, ok := statuses[f.dir]
		if !ok {
			t.Errorf("plugin list has no row for %q:\n%s", f.dir, out.String())
			continue
		}
		if got != f.wantStatus {
			t.Errorf("plugin list status for %q = %q, want %q", f.dir, got, f.wantStatus)
		}
	}
}

// parseListStatuses extracts name→status from the table `plugin list` prints.
// It fails the test if it matches nothing, because a parser that silently
// matches nothing turns every assertion built on it into a vacuous one.
func parseListStatuses(t *testing.T, out string) map[string]string {
	t.Helper()
	statuses := make(map[string]string)
	valid := map[string]bool{"enabled": true, "disabled": true, "invalid": true, "inert": true}

	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[0] == "NAME" {
			continue
		}
		if valid[fields[3]] {
			statuses[fields[0]] = fields[3]
		}
	}
	if len(statuses) == 0 {
		t.Fatalf("parsed no status rows out of `plugin list` output; the parser sees nothing, "+
			"so every assertion built on it would be vacuous. Output:\n%s", out)
	}
	return statuses
}

// TestListAndInfoAgree is the heart of it: `plugin list` omits a plugin
// entirely while `plugin info` reports it `Status: enabled`. Two commands
// reading the same directory must not describe it two ways.
func TestListAndInfoAgree(t *testing.T) {
	setupReportFixtures(t)

	root, out := rootWithList(t)
	if err := root.Execute(); err != nil {
		t.Fatalf("plugin list error = %v", err)
	}
	listStatuses := parseListStatuses(t, out.String())

	for _, f := range reportNeighbourhood() {
		t.Run(f.dir, func(t *testing.T) {
			infoStatus, infoOut := runInfoForTest(t, f.dir)

			listStatus, ok := listStatuses[f.dir]
			if !ok {
				t.Fatalf("plugin list has no row for %q", f.dir)
			}
			if infoStatus != listStatus {
				t.Errorf("plugin info reports %q as %q but plugin list reports %q.\n--- info ---\n%s",
					f.dir, infoStatus, listStatus, infoOut)
			}
			if infoStatus != f.wantStatus {
				t.Errorf("plugin info status for %q = %q, want %q", f.dir, infoStatus, f.wantStatus)
			}
			if f.wantReason != "" && !strings.Contains(infoOut, f.wantReason) {
				t.Errorf("plugin info for %q does not explain why; want a reason naming %q.\n%s",
					f.dir, f.wantReason, infoOut)
			}
		})
	}
}

// runInfoForTest runs `plugin info <name>` under a root carrying the `build`
// builtin and returns the reported status plus the full output.
func runInfoForTest(t *testing.T, name string) (string, string) {
	t.Helper()
	root := &cobra.Command{Use: "gol"}
	root.AddCommand(&cobra.Command{Use: "build", Short: "built-in build"})
	root.AddCommand(newInfoCmd())

	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"info", name})

	if err := root.Execute(); err != nil {
		t.Fatalf("plugin info %s error = %v (output: %s)", name, err, out.String())
	}

	for _, line := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(line, "Status:") {
			return strings.Fields(line)[1], out.String()
		}
	}
	t.Fatalf("plugin info %s printed no Status line:\n%s", name, out.String())
	return "", ""
}

// TestInfo_UnknownPluginStillErrors asserts that reporting on a broken plugin
// did not turn "no such plugin" into a silent success.
func TestInfo_UnknownPluginStillErrors(t *testing.T) {
	setupReportFixtures(t)

	root := &cobra.Command{Use: "gol"}
	root.AddCommand(newInfoCmd())
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"info", "no-such-plugin"})

	err := root.Execute()
	if err == nil {
		t.Fatalf("plugin info no-such-plugin = nil, want an error. Output:\n%s", out.String())
	}
	if !strings.Contains(err.Error(), "no-such-plugin") {
		t.Errorf("error = %q, want it to name the plugin asked about", err)
	}
}

// TestList_JSONReportsTheSameFacts asserts the machine-readable output carries
// the same account as the table. A JSON consumer that cannot see the broken
// plugins is the same omission, one format over.
func TestList_JSONReportsTheSameFacts(t *testing.T) {
	setupReportFixtures(t)

	root, out := rootWithList(t, "--json")
	// The fixtures are a legacy layout, so stderr carries the migration note.
	root.SetErr(io.Discard)
	if err := root.Execute(); err != nil {
		t.Fatalf("plugin list --json error = %v", err)
	}

	var entries []struct {
		Name    string `json:"name"`
		Status  string `json:"status"`
		Problem string `json:"problem"`
	}
	if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
		t.Fatalf("plugin list --json produced invalid JSON: %v\n%s", err, out.String())
	}

	byName := make(map[string]string, len(entries))
	problems := make(map[string]string, len(entries))
	for _, e := range entries {
		byName[e.Name] = e.Status
		problems[e.Name] = e.Problem
	}

	for _, f := range reportNeighbourhood() {
		got, ok := byName[f.dir]
		if !ok {
			t.Errorf("plugin list --json omits %q entirely:\n%s", f.dir, out.String())
			continue
		}
		if got != f.wantStatus {
			t.Errorf("plugin list --json status for %q = %q, want %q", f.dir, got, f.wantStatus)
		}
		if f.wantReason != "" && !strings.Contains(problems[f.dir], f.wantReason) {
			t.Errorf("plugin list --json problem for %q = %q, want it to name %q",
				f.dir, problems[f.dir], f.wantReason)
		}
	}
}

// TestList_EmptyPluginDirIsStillEmpty asserts the new reporting did not turn an
// empty plugin dir into a wall of diagnostics.
func TestList_EmptyPluginDirIsStillEmpty(t *testing.T) {
	configDir := t.TempDir()
	restore := config.OverrideConfigDir(configDir)
	t.Cleanup(restore)

	if err := os.MkdirAll(config.PluginDir(), 0o755); err != nil {
		t.Fatalf("creating plugin dir: %v", err)
	}

	root, out := rootWithList(t)
	if err := root.Execute(); err != nil {
		t.Fatalf("plugin list error = %v", err)
	}
	if !strings.Contains(out.String(), "No plugins installed.") {
		t.Errorf("plugin list on an empty dir = %q, want the no-plugins message", out.String())
	}
}

// TestList_ProblemsAreOneLineEach asserts a diagnostic never breaks the table
// it is printed in. yaml errors span two lines, and the `weird` fixture — a
// manifest whose `enabled` key holds a sequence — produces exactly that.
func TestList_ProblemsAreOneLineEach(t *testing.T) {
	setupReportFixtures(t)

	root, out := rootWithList(t)
	if err := root.Execute(); err != nil {
		t.Fatalf("plugin list error = %v", err)
	}

	inProblems := false
	seen := 0
	for _, line := range strings.Split(out.String(), "\n") {
		switch {
		case strings.HasSuffix(line, "installed but not usable:"):
			inProblems = true
			continue
		case strings.HasPrefix(line, "Run `gol plugin info"):
			inProblems = false
			continue
		case !inProblems || strings.TrimSpace(line) == "":
			continue
		}

		seen++
		if !strings.HasPrefix(line, "  ") {
			t.Errorf("problem line is not indented, so it is a continuation of the previous one: %q", line)
		}
		if len(strings.Fields(line)) < 3 {
			t.Errorf("problem line %q has no name/status/reason triple", line)
		}
	}

	if seen == 0 {
		t.Fatalf("found no problem lines, so this test asserts nothing. Output:\n%s", out.String())
	}
}

// TestList_ProblemsEndWithReinstallHint asserts the problem report says how to
// recover a plugin that is not usable, such as one whose manifest predates the
// current schema.
func TestList_ProblemsEndWithReinstallHint(t *testing.T) {
	setupReportFixtures(t)

	root, out := rootWithList(t)
	if err := root.Execute(); err != nil {
		t.Fatalf("plugin list error = %v", err)
	}
	if !strings.Contains(out.String(), reinstallHint) {
		t.Errorf("plugin list output lacks the reinstall hint %q:\n%s", reinstallHint, out.String())
	}
}

// TestInstallCmd_ChecksumFlag asserts the pinning flag is actually wired to the
// command, since a flag that exists only in the help text pins nothing.
func TestInstallCmd_ChecksumFlag(t *testing.T) {
	cmd := newInstallCmd(func() string { return "" })

	flag := cmd.Flags().Lookup("checksum")
	if flag == nil {
		t.Fatal("expected a --checksum flag on `plugin install`")
	}
	if flag.DefValue != "" {
		t.Errorf("--checksum default = %q, want empty", flag.DefValue)
	}
	if !strings.Contains(cmd.Long, "--checksum") {
		t.Error("help text does not mention --checksum")
	}
}
