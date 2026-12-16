//go:build integration && linux

package integration

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem/tests/harness"
)

// Toolchain pin tracking guard.
//
// The toolchain manifest, the runner image's Dockerfile, aqua-version.txt and
// the workflows' syft pin are bumped by Renovate custom regex managers in
// .github/renovate.json. A regex manager fails silently: a pin it stops
// matching drops off the Dependency Dashboard and simply ages. This guard
// applies the managers' own regexes to the real files, the way Renovate does,
// and fails when a pin is not tracked, is tracked twice, or when pins that must
// move together (syft/grype, the two aqua pins) would land in different
// pull requests. Whether a tracked bump is ACCEPTABLE is not decided here:
// guard_toolchain_manifest_ranges_test rejects a pin outside core's range.

const (
	toolchainRenovateDockerfile   = "containers/golem-runner/Dockerfile"
	toolchainRenovateAquaVersion  = "projects/golem-tools/manifest/aqua-version.txt"
	toolchainRenovateRegistryDep  = "aquaproj/aqua-registry"
	toolchainRenovateAquaDep      = "aquaproj/aqua"
	toolchainRenovateInstallerDep = "aquaproj/aqua-installer"
	toolchainRenovateSyftDep      = "anchore/syft"
	toolchainRenovateGrypeDep     = "anchore/grype"
	toolchainRenovateAnnotation   = "# renovate:"
	toolchainRenovateNullGroupRaw = "null"
	toolchainRenovateCustomRegex  = "custom.regex"
	toolchainRenovateActions      = "github-actions"
	toolchainRenovateMajor        = "major"
	toolchainRenovateGroupName    = "toolchain"
)

type toolchainRenovateConfig struct {
	CustomManagers []toolchainRenovateManager `json:"customManagers"`
	PackageRules   []toolchainRenovateRule    `json:"packageRules"`
}

type toolchainRenovateManager struct {
	ManagerFilePatterns []string `json:"managerFilePatterns"`
	MatchStrings        []string `json:"matchStrings"`
	DepNameTemplate     string   `json:"depNameTemplate"`
	DatasourceTemplate  string   `json:"datasourceTemplate"`
}

type toolchainRenovateRule struct {
	MatchManagers    []string `json:"matchManagers"`
	MatchDepNames    []string `json:"matchDepNames"`
	MatchFileNames   []string `json:"matchFileNames"`
	MatchUpdateTypes []string `json:"matchUpdateTypes"`
	Enabled          *bool    `json:"enabled"`
	// GroupName stays raw so an explicit `null` (leave every group) is told
	// apart from an absent key (keep the group an earlier rule set).
	GroupName json.RawMessage `json:"groupName"`
}

// toolchainRenovateDep is one dependency a custom manager extracts.
type toolchainRenovateDep struct {
	File         string
	DepName      string
	CurrentValue string
	Datasource   string
}

func loadToolchainRenovateConfig(t *testing.T, root string) toolchainRenovateConfig {
	t.Helper()
	var cfg toolchainRenovateConfig
	if err := json.Unmarshal([]byte(readRepoText(t, root, renovateConfigRelPath)), &cfg); err != nil {
		t.Fatalf("parsing %s: %v", renovateConfigRelPath, err)
	}
	return cfg
}

// toolchainRenovateExtract applies every custom manager covering file to body,
// as Renovate does, and returns what they extract.
func toolchainRenovateExtract(t *testing.T, cfg toolchainRenovateConfig, file, body string) []toolchainRenovateDep {
	t.Helper()
	var deps []toolchainRenovateDep
	for _, m := range cfg.CustomManagers {
		if !anyPatternMatches(t, m.ManagerFilePatterns, file) {
			continue
		}
		for _, ms := range m.MatchStrings {
			re, err := regexp.Compile(ms)
			if err != nil {
				t.Fatalf("compiling matchString %q: %v", ms, err)
			}
			deps = append(deps, toolchainRenovateMatches(re, m, file, body)...)
		}
	}
	return deps
}

func toolchainRenovateMatches(re *regexp.Regexp, m toolchainRenovateManager, file, body string) []toolchainRenovateDep {
	var deps []toolchainRenovateDep
	for _, match := range re.FindAllStringSubmatch(body, -1) {
		dep := toolchainRenovateDep{File: file, DepName: m.DepNameTemplate, Datasource: m.DatasourceTemplate}
		for i, name := range re.SubexpNames() {
			switch name {
			case "depName":
				dep.DepName = match[i]
			case "currentValue":
				dep.CurrentValue = match[i]
			case "datasource":
				dep.Datasource = match[i]
			}
		}
		deps = append(deps, dep)
	}
	return deps
}

// toolchainRenovateSite is one place a dependency is written: its depName, the
// file, and the Renovate manager that extracts it there.
type toolchainRenovateSite struct {
	DepName string
	File    string
	Manager string
	// UpdateType is the Renovate update type being resolved ("" = any).
	UpdateType string
}

// applies reports whether rule matches site. An empty matcher matches
// everything, as in Renovate.
func (r toolchainRenovateRule) applies(site toolchainRenovateSite) bool {
	return (len(r.MatchManagers) == 0 || slices.Contains(r.MatchManagers, site.Manager)) &&
		(len(r.MatchDepNames) == 0 || slices.Contains(r.MatchDepNames, site.DepName)) &&
		(len(r.MatchFileNames) == 0 || slices.ContainsFunc(r.MatchFileNames, func(g string) bool {
			ok, _ := filepath.Match(g, site.File)
			return ok
		})) &&
		(len(r.MatchUpdateTypes) == 0 || site.UpdateType == "" || slices.Contains(r.MatchUpdateTypes, site.UpdateType))
}

// toolchainRenovateGroup resolves the group site lands in: the last matching
// rule that sets groupName wins, and `null` clears it. "" means its own pull
// request (within this repository's config).
func toolchainRenovateGroup(t *testing.T, cfg toolchainRenovateConfig, site toolchainRenovateSite) string {
	t.Helper()
	group := ""
	for _, r := range cfg.PackageRules {
		if len(r.GroupName) == 0 || !r.applies(site) {
			continue
		}
		if string(r.GroupName) == toolchainRenovateNullGroupRaw {
			group = ""
			continue
		}
		if err := json.Unmarshal(r.GroupName, &group); err != nil {
			t.Fatalf("groupName %s: %v", r.GroupName, err)
		}
	}
	return group
}

// toolchainRenovateEnabled resolves whether Renovate updates site.
func toolchainRenovateEnabled(cfg toolchainRenovateConfig, site toolchainRenovateSite) bool {
	enabled := true
	for _, r := range cfg.PackageRules {
		if r.Enabled != nil && r.applies(site) {
			enabled = *r.Enabled
		}
	}
	return enabled
}

// toolchainRenovateStandardRef reads the manifest's standard registry ref.
func toolchainRenovateStandardRef(data []byte) (string, error) {
	var doc struct {
		Registries []struct {
			Type string `yaml:"type"`
			Ref  string `yaml:"ref"`
		} `yaml:"registries"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return "", err
	}
	for _, r := range doc.Registries {
		if r.Type == "standard" {
			return r.Ref, nil
		}
	}
	return "", fmt.Errorf("no standard registry")
}

// toolchainRenovateManifestFindings compares the manifest's packages and
// standard registry ref against what Renovate extracts from the manifest.
// Every pinned public package must be tracked exactly once at its pin and be
// enabled; a golem-registry package must not be updated.
func toolchainRenovateManifestFindings(pkgs []harness.ManifestPackage, standardRef string,
	deps []toolchainRenovateDep, enabled func(string) bool,
) []string {
	byName := map[string][]toolchainRenovateDep{}
	for _, d := range deps {
		byName[d.DepName] = append(byName[d.DepName], d)
	}
	var findings []string
	for name, ds := range byName {
		if len(ds) > 1 {
			findings = append(findings, fmt.Sprintf("%s is extracted %d times; one pin must have one manager", name, len(ds)))
		}
	}
	for _, pkg := range pkgs {
		if f := toolchainRenovatePackageFinding(pkg, byName[pkg.Name], enabled); f != "" {
			findings = append(findings, f)
		}
	}
	ref := byName[toolchainRenovateRegistryDep]
	if len(ref) == 0 || ref[0].CurrentValue != standardRef {
		findings = append(findings, fmt.Sprintf("the standard registry ref %s is not tracked as %s; "+
			"keep its `# renovate: depName=%s` annotation", standardRef, toolchainRenovateRegistryDep, toolchainRenovateRegistryDep))
	}
	sort.Strings(findings)
	return findings
}

func toolchainRenovatePackageFinding(pkg harness.ManifestPackage, ds []toolchainRenovateDep, enabled func(string) bool) string {
	if pkg.Registry != "" {
		if len(ds) > 0 && enabled(pkg.Name) {
			return fmt.Sprintf("%s resolves through the %s registry but Renovate updates it; "+
				"golem-registry packages are bumped by hand (disable it in a packageRule)", pkg.Name, pkg.Registry)
		}
		return ""
	}
	if pkg.Version == "" {
		return ""
	}
	switch {
	case len(ds) == 0:
		return fmt.Sprintf("%s@%s is not tracked by any Renovate custom manager", pkg.Name, pkg.Version)
	case ds[0].CurrentValue == "" || !strings.HasSuffix(pkg.Version, ds[0].CurrentValue):
		return fmt.Sprintf("%s@%s is extracted with the value %q", pkg.Name, pkg.Version, ds[0].CurrentValue)
	case !enabled(pkg.Name):
		return fmt.Sprintf("%s is a public package but Renovate updates are disabled for it", pkg.Name)
	}
	return ""
}

func TestToolchainRenovateTracksManifestPins(t *testing.T) {
	root := repoRootForGuards(t)
	cfg := loadToolchainRenovateConfig(t, root)
	body := readRepoText(t, root, harness.ToolchainManifestRelPath)
	ref, err := toolchainRenovateStandardRef([]byte(body))
	if err != nil {
		t.Fatalf("%s: %v", harness.ToolchainManifestRelPath, err)
	}
	deps := toolchainRenovateExtract(t, cfg, harness.ToolchainManifestRelPath, body)
	enabled := func(dep string) bool {
		return toolchainRenovateEnabled(cfg, toolchainRenovateSite{DepName: dep, File: harness.ToolchainManifestRelPath, Manager: toolchainRenovateCustomRegex})
	}
	for _, f := range toolchainRenovateManifestFindings(harness.ToolchainManifestPackages(t), ref, deps, enabled) {
		t.Error(f)
	}
}

// TestToolchainRenovateManifestFindings proves the manifest comparison can
// fail: a guard that is silent on the real files proves nothing unless it
// reports the defects it exists for.
func TestToolchainRenovateManifestFindings(t *testing.T) {
	const manifest = "projects/golem-tools/manifest/aqua.yaml"
	pkgs := []harness.ManifestPackage{
		{Name: "cli/cli", Version: "v2.102.0"},
		{Name: "jqlang/jq", Version: "jq-1.7.1"},
		{Name: "hauler-dev/hauler", Version: "v1.2.0", Registry: "golem"},
		{Name: "mintaka", Version: "v1.2.0", Registry: "golem"},
		{Name: "idp", Registry: "golem"},
	}
	agree := []toolchainRenovateDep{
		{File: manifest, DepName: "cli/cli", CurrentValue: "v2.102.0"},
		{File: manifest, DepName: "jqlang/jq", CurrentValue: "1.7.1"},
		{File: manifest, DepName: "hauler-dev/hauler", CurrentValue: "v1.2.0"},
		{File: manifest, DepName: toolchainRenovateRegistryDep, CurrentValue: "v4.320.0"},
	}
	without := func(name string) []toolchainRenovateDep {
		return slices.DeleteFunc(slices.Clone(agree), func(d toolchainRenovateDep) bool { return d.DepName == name })
	}
	cases := []struct {
		name     string
		deps     []toolchainRenovateDep
		disabled []string
		want     []string
	}{
		{name: "agreeing config", deps: agree, disabled: []string{"hauler-dev/hauler"}},
		{name: "untracked public package", deps: without("cli/cli"), disabled: []string{"hauler-dev/hauler"},
			want: []string{"cli/cli@v2.102.0 is not tracked"}},
		{name: "public package tracked twice",
			deps:     append(slices.Clone(agree), toolchainRenovateDep{File: manifest, DepName: "jqlang/jq", CurrentValue: "1.7.1"}),
			disabled: []string{"hauler-dev/hauler"}, want: []string{"jqlang/jq is extracted 2 times"}},
		{name: "golem-registry package left enabled", deps: agree,
			want: []string{"hauler-dev/hauler resolves through the golem registry"}},
		{name: "public package disabled", deps: agree, disabled: []string{"hauler-dev/hauler", "cli/cli"},
			want: []string{"cli/cli is a public package but Renovate updates are disabled"}},
		{name: "registry ref untracked", deps: without(toolchainRenovateRegistryDep), disabled: []string{"hauler-dev/hauler"},
			want: []string{"the standard registry ref v4.320.0 is not tracked"}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			enabled := func(dep string) bool { return !slices.Contains(tt.disabled, dep) }
			got := toolchainRenovateManifestFindings(pkgs, "v4.320.0", tt.deps, enabled)
			if len(got) != len(tt.want) {
				t.Fatalf("findings = %q, want %d matching %q", got, len(tt.want), tt.want)
			}
			for i, want := range tt.want {
				if !strings.Contains(got[i], want) {
					t.Errorf("finding %d = %q, want it to contain %q", i, got[i], want)
				}
			}
		})
	}
}

// TestToolchainRenovateTracksImagePins checks the pins outside the manifest:
// every annotated Dockerfile ARG, aqua-version.txt, and every workflow syft pin.
func TestToolchainRenovateTracksImagePins(t *testing.T) {
	root := repoRootForGuards(t)
	cfg := loadToolchainRenovateConfig(t, root)

	dockerfile := readRepoText(t, root, toolchainRenovateDockerfile)
	annotated := strings.Count(dockerfile, toolchainRenovateAnnotation)
	if got := toolchainRenovateExtract(t, cfg, toolchainRenovateDockerfile, dockerfile); len(got) != annotated || annotated == 0 {
		t.Errorf("%s has %d `%s` ARG lines but Renovate extracts %d: %+v",
			toolchainRenovateDockerfile, annotated, toolchainRenovateAnnotation, len(got), got)
	}

	aquaVersion := strings.TrimSpace(readRepoText(t, root, toolchainRenovateAquaVersion))
	got := toolchainRenovateExtract(t, cfg, toolchainRenovateAquaVersion, aquaVersion+"\n")
	if len(got) != 1 || got[0].DepName != toolchainRenovateAquaDep || got[0].CurrentValue != aquaVersion {
		t.Errorf("%s (%s) is extracted as %+v, want one %s dependency", toolchainRenovateAquaVersion, aquaVersion, got, toolchainRenovateAquaDep)
	}

	for _, path := range workflowFiles(t) {
		rel := filepath.ToSlash(strings.TrimPrefix(path, root+string(filepath.Separator)))
		body := readFile(t, path)
		sites, _ := syftPinsIn(filepath.Base(path), body)
		deps := toolchainRenovateExtract(t, cfg, rel, body)
		if len(deps) != len(sites) {
			t.Errorf("%s pins syft %d times but Renovate extracts %d: %+v", rel, len(sites), len(deps), deps)
		}
		for _, d := range deps {
			if d.DepName != toolchainRenovateSyftDep {
				t.Errorf("%s: a workflow pin is extracted as %s, want %s", rel, d.DepName, toolchainRenovateSyftDep)
			}
		}
	}
}

// TestToolchainRenovateGroupsCoupledPins checks that pins which must move
// together share one pull request, and that nothing else joins it. A site's
// manager matters: the workflows' aqua-installer action is extracted by
// Renovate's built-in github-actions manager, not by a custom one.
func TestToolchainRenovateGroupsCoupledPins(t *testing.T) {
	root := repoRootForGuards(t)
	cfg := loadToolchainRenovateConfig(t, root)
	manifest := harness.ToolchainManifestRelPath
	const workflow = ".github/workflows/build_golem.yml"

	coupled := []struct {
		name  string
		sites []toolchainRenovateSite
	}{
		{name: "syft and grype", sites: []toolchainRenovateSite{
			{DepName: toolchainRenovateSyftDep, File: manifest, Manager: toolchainRenovateCustomRegex},
			{DepName: toolchainRenovateGrypeDep, File: manifest, Manager: toolchainRenovateCustomRegex},
			{DepName: toolchainRenovateSyftDep, File: workflow, Manager: toolchainRenovateCustomRegex},
		}},
		{name: "aqua (Dockerfile ARG and aqua-version.txt)", sites: []toolchainRenovateSite{
			{DepName: toolchainRenovateAquaDep, File: toolchainRenovateDockerfile, Manager: toolchainRenovateCustomRegex},
			{DepName: toolchainRenovateAquaDep, File: toolchainRenovateAquaVersion, Manager: toolchainRenovateCustomRegex},
		}},
		{name: "aqua-installer (Dockerfile ARG and workflow action)", sites: []toolchainRenovateSite{
			{DepName: toolchainRenovateInstallerDep, File: toolchainRenovateDockerfile, Manager: toolchainRenovateCustomRegex},
			{DepName: toolchainRenovateInstallerDep, File: workflow, Manager: toolchainRenovateActions},
		}},
	}
	for _, c := range coupled {
		t.Run(c.name, func(t *testing.T) {
			sites := c.sites
			// Non-major bumps of every pin share the single toolchain group.
			for _, s := range sites {
				s.UpdateType = "minor"
				if got := toolchainRenovateGroup(t, cfg, s); got != toolchainRenovateGroupName {
					t.Errorf("%+v is in group %q for a minor bump, want %q", s, got, toolchainRenovateGroupName)
				}
			}
			// Major bumps leave it and reunite in a coupled group.
			for i := range sites {
				sites[i].UpdateType = toolchainRenovateMajor
			}
			group := toolchainRenovateGroup(t, cfg, sites[0])
			if group == "" || group == toolchainRenovateGroupName {
				t.Fatalf("%+v has no coupled major group (got %q)", sites[0], group)
			}
			for _, s := range sites[1:] {
				if got := toolchainRenovateGroup(t, cfg, s); got != group {
					t.Errorf("%+v is in group %q, want %q", s, got, group)
				}
			}
			toolchainRenovateRequireExclusiveGroup(t, cfg, group, sites)
		})
	}
}

// TestToolchainRenovateUncoupledMajorsStandAlone checks that a major bump of a
// pin outside every coupled group is its own pull request, not part of the
// toolchain group or the org-wide "all dependencies" group.
func TestToolchainRenovateUncoupledMajorsStandAlone(t *testing.T) {
	root := repoRootForGuards(t)
	cfg := loadToolchainRenovateConfig(t, root)
	sites := []toolchainRenovateSite{
		{DepName: "cli/cli", File: harness.ToolchainManifestRelPath, Manager: toolchainRenovateCustomRegex},
		{DepName: toolchainRenovateRegistryDep, File: harness.ToolchainManifestRelPath, Manager: toolchainRenovateCustomRegex},
	}
	for _, s := range sites {
		t.Run(s.DepName, func(t *testing.T) {
			s.UpdateType = "minor"
			if got := toolchainRenovateGroup(t, cfg, s); got != toolchainRenovateGroupName {
				t.Errorf("%+v is in group %q for a minor bump, want %q", s, got, toolchainRenovateGroupName)
			}
			s.UpdateType = toolchainRenovateMajor
			if got := toolchainRenovateGroup(t, cfg, s); got != "" || !toolchainRenovateExplicitlyUngrouped(cfg, s) {
				t.Errorf("%+v is in group %q for a major bump, want an explicit `groupName: null` so it leaves the org-wide group", s, got)
			}
		})
	}
}

// toolchainRenovateExplicitlyUngrouped reports whether the last groupName
// rule applying to site is null. An absent rule would leave site in the
// org-wide "all dependencies" group inherited from the org preset.
func toolchainRenovateExplicitlyUngrouped(cfg toolchainRenovateConfig, site toolchainRenovateSite) bool {
	last := ""
	for _, r := range cfg.PackageRules {
		if len(r.GroupName) > 0 && r.applies(site) {
			last = string(r.GroupName)
		}
	}
	return last == toolchainRenovateNullGroupRaw
}

// toolchainRenovateRequireExclusiveGroup fails when a manifest dependency
// outside sites lands in group.
func toolchainRenovateRequireExclusiveGroup(t *testing.T, cfg toolchainRenovateConfig, group string, sites []toolchainRenovateSite) {
	t.Helper()
	manifest := harness.ToolchainManifestRelPath
	for _, d := range toolchainRenovateExtract(t, cfg, manifest, readRepoText(t, repoRootForGuards(t), manifest)) {
		member := slices.ContainsFunc(sites, func(s toolchainRenovateSite) bool { return s.DepName == d.DepName })
		site := toolchainRenovateSite{DepName: d.DepName, File: manifest, Manager: toolchainRenovateCustomRegex, UpdateType: toolchainRenovateMajor}
		if !member && toolchainRenovateGroup(t, cfg, site) == group {
			t.Errorf("%s joins group %q, which is reserved for pins that must move together", d.DepName, group)
		}
	}
}
