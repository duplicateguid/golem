//go:build integration && linux

package integration

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Orion pin tracking guard.
//
// The Orion refs Golem emits into generated CI are Go constants in
// internal/generators. Nothing moved them: ReusableActionsVersion sat on a stale
// v1 while orion-actions was on 2.x, and it was found by accident.
// .github/renovate.json now tracks every annotated constant as a dependency.
//
// A Renovate regex manager fails silently: a pin it no longer matches simply
// drops off the Dependency Dashboard. This test is the check that notices. It
// parses the manager's regex out of renovate.json rather than restating it, so
// it tests the config Renovate actually reads.

const (
	renovateConfigRelPath = ".github/renovate.json"
	generatorsRelDir      = "projects/golem/internal/generators"
	orionConstantsFile    = "ci_orchestrator_generator.go"
)

// orionRef matches an Orion reference with its ref, as written in a template or
// generator source: duplicateguid/orion-(actions|workflows)/<path>@<ref>.
var orionRef = regexp.MustCompile(`duplicateguid/orion-(?:actions|workflows)/[^\s@"'` + "`" + `]+@(\S+)`)

// interpolatedConstant extracts the constant name from a template ref such as
// {{.ReusableWorkflowsVersion}}.
var interpolatedConstant = regexp.MustCompile(`^\{\{\s*\.(\w+)\s*\}\}`)

type renovateConfig struct {
	CustomManagers []struct {
		ManagerFilePatterns []string `json:"managerFilePatterns"`
		MatchStrings        []string `json:"matchStrings"`
	} `json:"customManagers"`
	PackageRules []struct {
		MatchDepNames []string `json:"matchDepNames"`
		GroupSlug     string   `json:"groupSlug"`
	} `json:"packageRules"`
}

// TestOrionPinsAreRenovateTracked asserts three things:
//   - every Orion ref a template or generator emits interpolates a constant,
//     never a literal ref Renovate cannot see;
//   - every such constant is extracted by the Renovate custom manager, with a
//     datasource, an upstream package and a current value;
//   - every tracked constant has its own pull-request group, so two pins are
//     never bumped together.
func TestOrionPinsAreRenovateTracked(t *testing.T) {
	root := repoRootForGuards(t)
	cfg := loadRenovateConfig(t, root)
	manager := generatorsManagerRegex(t, cfg)

	src := readRepoText(t, root, filepath.Join(generatorsRelDir, orionConstantsFile))
	tracked := extractTrackedPins(t, manager, src)
	if len(tracked) == 0 {
		t.Fatalf("the Renovate custom manager extracts no pins from %s", orionConstantsFile)
	}

	for _, name := range emittedOrionConstants(t, filepath.Join(root, generatorsRelDir)) {
		if _, ok := tracked[name]; !ok {
			t.Errorf("%s is interpolated into an Orion ref but Renovate does not track it; "+
				"add a `// renovate:` annotation directly above it (docs/content/docs/development/orion-pins.md)", name)
		}
	}

	grouped := ownGroups(cfg)
	for name := range tracked {
		if !grouped[name] {
			t.Errorf("%s has no packageRules entry giving it its own groupSlug; "+
				"it would ride in the org-wide group and could be bumped alongside another pin", name)
		}
	}
}

func loadRenovateConfig(t *testing.T, root string) renovateConfig {
	t.Helper()
	var cfg renovateConfig
	if err := json.Unmarshal([]byte(readRepoText(t, root, renovateConfigRelPath)), &cfg); err != nil {
		t.Fatalf("parsing %s: %v", renovateConfigRelPath, err)
	}
	return cfg
}

// generatorsManagerRegex returns the compiled match string of the custom
// manager whose file patterns cover the Orion constants file.
func generatorsManagerRegex(t *testing.T, cfg renovateConfig) *regexp.Regexp {
	t.Helper()
	target := generatorsRelDir + "/" + orionConstantsFile
	for _, m := range cfg.CustomManagers {
		if !anyPatternMatches(t, m.ManagerFilePatterns, target) {
			continue
		}
		if len(m.MatchStrings) != 1 {
			t.Fatalf("the Orion custom manager has %d matchStrings, want 1", len(m.MatchStrings))
		}
		re, err := regexp.Compile(m.MatchStrings[0])
		if err != nil {
			t.Fatalf("compiling the Orion custom manager's matchString: %v", err)
		}
		return re
	}
	t.Fatalf("no custom manager in %s covers %s", renovateConfigRelPath, target)
	return nil
}

// anyPatternMatches reports whether one of Renovate's /regex/ file patterns
// matches path.
func anyPatternMatches(t *testing.T, patterns []string, path string) bool {
	t.Helper()
	for _, p := range patterns {
		if !strings.HasPrefix(p, "/") || !strings.HasSuffix(p, "/") {
			continue
		}
		re, err := regexp.Compile(strings.TrimSuffix(strings.TrimPrefix(p, "/"), "/"))
		if err != nil {
			t.Fatalf("compiling managerFilePattern %q: %v", p, err)
		}
		if re.MatchString(path) {
			return true
		}
	}
	return false
}

// extractTrackedPins applies the manager regex to src the way Renovate does
// and returns the extracted dependencies by depName.
func extractTrackedPins(t *testing.T, re *regexp.Regexp, src string) map[string]map[string]string {
	t.Helper()
	pins := map[string]map[string]string{}
	for _, match := range re.FindAllStringSubmatch(src, -1) {
		fields := map[string]string{}
		for i, name := range re.SubexpNames() {
			if name != "" {
				fields[name] = match[i]
			}
		}
		for _, required := range []string{"depName", "datasource", "packageName", "currentValue"} {
			if fields[required] == "" {
				t.Errorf("Renovate extracted a pin with no %s: %q", required, match[0])
			}
		}
		pins[fields["depName"]] = fields
	}
	return pins
}

// emittedOrionConstants sweeps the generator sources and templates for Orion
// refs. A literal ref is an error — Renovate cannot see it. An interpolated
// ref contributes its constant name. testdata is skipped: it holds what
// earlier releases emitted, recorded verbatim, which golem never emits again.
func emittedOrionConstants(t *testing.T, dir string) []string {
	t.Helper()
	names := map[string]bool{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && d.Name() == "testdata" {
			return fs.SkipDir
		}
		if err != nil || d.IsDir() || strings.HasSuffix(path, "_test.go") {
			return err
		}
		data, readErr := os.ReadFile(path) //nolint:gosec // repo-owned source tree
		if readErr != nil {
			return readErr
		}
		for _, m := range orionRef.FindAllStringSubmatch(string(data), -1) {
			constant := interpolatedConstant.FindStringSubmatch(m[1])
			if constant == nil {
				t.Errorf("%s emits a literal Orion ref %q that Renovate cannot track; "+
					"hold the ref in an annotated constant and interpolate it", path, m[0])
				continue
			}
			names[constant[1]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("sweeping %s: %v", dir, err)
	}
	if len(names) == 0 {
		t.Fatalf("found no interpolated Orion refs under %s — the sweep is broken", dir)
	}

	sorted := make([]string, 0, len(names))
	for name := range names {
		sorted = append(sorted, name)
	}
	sort.Strings(sorted)
	return sorted
}

// ownGroups returns the depNames that a packageRules entry places, alone, in a
// dedicated group.
func ownGroups(cfg renovateConfig) map[string]bool {
	grouped := map[string]bool{}
	for _, rule := range cfg.PackageRules {
		if rule.GroupSlug != "" && len(rule.MatchDepNames) == 1 {
			grouped[rule.MatchDepNames[0]] = true
		}
	}
	return grouped
}

func readRepoText(t *testing.T, root, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, rel)) //nolint:gosec // repo-owned file
	if err != nil {
		t.Fatalf("reading %s: %v", rel, err)
	}
	return string(data)
}
