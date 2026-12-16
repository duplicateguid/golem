//go:build integration && linux

package integration

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// These guards protect the wiring, not the behaviour. The behavioural tests in
// plugin_repo_health_test.go and plugin_setup_dev_doctor_test.go run the lib/
// scripts directly; if a Taskfile stopped calling them, those tests would keep
// passing over logic nothing executes — the extraction would become decorative
// and the plugins would regress in silence.
//
// The two sides of each guard deliberately come from different files. A check
// whose expectation and whose subject render from the same source is vacuous by
// construction: it cannot notice either an invented entry or a deleted one.
// Here the expected set of checks comes from plugin.yaml and the observed set
// from Taskfile.yml, and the expected set of documented commands comes from
// plugin.yaml while the observed set comes from README.md.

var recordCallRe = regexp.MustCompile(`lib/record\.sh'\s+(PASS|WARN|FAIL|INFO)\s+([a-z][a-z0-9-]*)`)

// subcommandsFromManifest reads the check names a plugin declares.
func subcommandsFromManifest(t *testing.T, plugin string) []string {
	t.Helper()

	manifest := readPluginFile(t, plugin, "plugin.yaml")
	re := regexp.MustCompile(`(?m)^\s+-\s+name:\s+([a-z][a-z0-9-]*)\s*$`)

	var names []string
	for _, m := range re.FindAllStringSubmatch(manifest, -1) {
		names = append(names, m[1])
	}
	sort.Strings(names)
	return names
}

// TestRepoHealthTaskfileRoutesThroughLib pins that every check records its
// verdict through lib/record.sh and that the summary runs lib/summary.sh.
func TestRepoHealthTaskfileRoutesThroughLib(t *testing.T) {
	taskfile := readPluginFile(t, "golem-repo-health", "Taskfile.yml")

	t.Run("no inline verdict recording remains", func(t *testing.T) {
		// The idiom that recorded a verdict and always returned 0.
		inline := regexp.MustCompile(`echo\s+"(PASS|WARN|FAIL|INFO)\s+[a-z-]+"\s*>>`)
		if m := inline.FindAllString(taskfile, -1); len(m) > 0 {
			t.Errorf("Taskfile still records verdicts inline (%d sites): %q\n"+
				"Inline recording always returns 0, which is what made this plugin "+
				"unable to fail a pipeline. Route through lib/record.sh.", len(m), m)
		}
	})

	t.Run("no double-counting grep idiom remains", func(t *testing.T) {
		// `grep -c … || echo 0` prints a second zero rather than a missing one.
		doubled := regexp.MustCompile(`grep\s+-c[^\n]*\|\|\s*echo\s+0`)
		if m := doubled.FindAllString(taskfile, -1); len(m) > 0 {
			t.Errorf("Taskfile still uses `grep -c … || echo 0` (%d sites): %q\n"+
				"grep -c prints its count AND exits 1 on no match, so this appends "+
				"a second 0 and the counter becomes the two-line string \"0\\n0\".",
				len(m), m)
		}
	})

	t.Run("summary runs the library", func(t *testing.T) {
		if !strings.Contains(taskfile, "lib/summary.sh") {
			t.Error("Taskfile summary task no longer invokes lib/summary.sh, so the " +
				"run's exit status is decided by nothing that any test executes")
		}
	})

	t.Run("every declared check records a verdict", func(t *testing.T) {
		declared := subcommandsFromManifest(t, "golem-repo-health")

		// Prove the instrument sees a plausible number before trusting it. A
		// plugin-tree walk in this campaign reported 5 nodes where 25 existed
		// and its clean result meant nothing.
		if len(declared) < 8 {
			t.Fatalf("plugin.yaml parsed to %d subcommands (%v); expected at least 8. "+
				"The manifest pattern has stopped matching and this guard would "+
				"pass over an empty set.", len(declared), declared)
		}

		recorded := map[string]bool{}
		calls := recordCallRe.FindAllStringSubmatch(taskfile, -1)
		if len(calls) < 20 {
			t.Fatalf("found %d record.sh calls in the Taskfile; expected at least 20 "+
				"(nine checks, most with two or three verdict branches). The pattern "+
				"has stopped matching and this guard would pass vacuously.", len(calls))
		}
		for _, m := range calls {
			recorded[m[2]] = true
		}

		for _, name := range declared {
			if name == "all" {
				continue // the aggregate task; its verdict is the summary's
			}
			if !recorded[name] {
				t.Errorf("check %q is declared in plugin.yaml but never records a "+
					"verdict through lib/record.sh in Taskfile.yml", name)
			}
		}
	})

	t.Run("library scripts exist and are not empty", func(t *testing.T) {
		for _, name := range []string{"record.sh", "summary.sh"} {
			path := pluginFile(t, "golem-repo-health", "lib", name)
			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("stat %s: %v", path, err)
			}
			if info.Size() == 0 {
				t.Errorf("%s is empty", path)
			}
		}
	})
}

// TestSetupDevTaskfileRoutesThroughLib pins the same property for doctor.
func TestSetupDevTaskfileRoutesThroughLib(t *testing.T) {
	taskfile := readPluginFile(t, "golem-setup-dev", "Taskfile.yml")

	t.Run("doctor runs the library", func(t *testing.T) {
		if !strings.Contains(taskfile, "lib/doctor.sh") {
			t.Error("Taskfile doctor task no longer invokes lib/doctor.sh")
		}
	})

	t.Run("no inline check_tool definition remains", func(t *testing.T) {
		if strings.Contains(taskfile, "check_tool()") {
			t.Error("Taskfile defines check_tool inline again. A definition in a " +
				"command block cannot be executed by any test in this suite — the " +
				"container has no go-task — which is how its version comparison " +
				"went missing unnoticed. Keep it in lib/tool-check.sh.")
		}
	})

	t.Run("doctor receives every declared minimum", func(t *testing.T) {
		for _, name := range []string{"GO_MIN_VERSION", "HELM_MAJOR"} {
			if !regexp.MustCompile(name + `=`).MatchString(taskfile) {
				t.Errorf("Taskfile does not pass %s to lib/doctor.sh; doctor refuses "+
					"to run without it, so the check would abort", name)
			}
		}
	})
}

// TestPluginReadmesDocumentRealCommands covers that plugin READMEs name real commands.
func TestPluginReadmesDocumentRealCommands(t *testing.T) {
	t.Run("README paths do not claim XDG defaults", func(t *testing.T) {
		for _, readme := range pluginReadmes(t) {
			data, err := os.ReadFile(readme)
			if err != nil {
				t.Fatalf("read %s: %v", readme, err)
			}
			for _, stale := range []string{
				"${XDG_CONFIG_HOME:-$HOME/.config}/golem/plugins",
				"~/.config/golem/plugins",
			} {
				if strings.Contains(string(data), stale) {
					t.Errorf("%s documents unsupported default plugin path %q",
						filepath.Base(filepath.Dir(readme)), stale)
				}
			}
		}
	})

	t.Run("repo-health usage names its parent command", func(t *testing.T) {
		readme := readPluginFile(t, "golem-repo-health", "README.md")

		// plugin.yaml declares `parent: validate`, so the plugin registers under
		// `gol validate` and every bare `gol repo-health …` in the README
		// is a command that does not exist.
		manifest := readPluginFile(t, "golem-repo-health", "plugin.yaml")
		if !regexp.MustCompile(`(?m)^parent:\s*validate\s*$`).MatchString(manifest) {
			t.Fatalf("plugin.yaml no longer declares `parent: validate`; this guard " +
				"asserts the README matches the manifest and has lost its subject")
		}

		bare := regexp.MustCompile(`\bgol repo-health\b`)
		if m := bare.FindAllString(readme, -1); len(m) > 0 {
			t.Errorf("README documents %d invocation(s) of `gol repo-health`, "+
				"which does not exist — plugin.yaml declares `parent: validate`, "+
				"so it is `gol validate repo-health`", len(m))
		}
	})

	t.Run("every command the repo-health README documents exists", func(t *testing.T) {
		readme := readPluginFile(t, "golem-repo-health", "README.md")
		declared := map[string]bool{}
		for _, name := range subcommandsFromManifest(t, "golem-repo-health") {
			declared[name] = true
		}
		if len(declared) < 8 {
			t.Fatalf("plugin.yaml parsed to %d subcommands; expected at least 8. "+
				"The pattern has stopped matching and this guard would pass over "+
				"an empty set.", len(declared))
		}

		documented := regexp.MustCompile(`gol validate repo-health\s+([a-z][a-z0-9-]*)`)
		found := documented.FindAllStringSubmatch(readme, -1)
		if len(found) < 5 {
			t.Fatalf("found %d documented subcommands in the README; expected at "+
				"least 5. The pattern has stopped matching, so this guard would "+
				"accept a README naming nothing real.", len(found))
		}
		for _, m := range found {
			if !declared[m[1]] {
				t.Errorf("README documents `gol validate repo-health %s`, which "+
					"plugin.yaml does not declare", m[1])
			}
		}
	})
}

// pluginReadmes returns every plugin README in the repository, so a new plugin
// cannot reintroduce the wrong install path unnoticed.
func pluginReadmes(t *testing.T) []string {
	t.Helper()

	pattern := filepath.Join(repoRootForPlugins(t), "projects", "golem-*", "README.md")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatalf("glob %s: %v", pattern, err)
	}
	// Four plugin READMEs exist today (repo-health, report, setup-dev,
	// update-branches has none). Fail rather than pass over an empty glob.
	if len(matches) < 3 {
		t.Fatalf("found %d plugin READMEs at %s; expected at least 3. A glob that "+
			"matches nothing makes this guard pass unconditionally.",
			len(matches), pattern)
	}
	return matches
}
