package globalcfg

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	policyStd   = "  - type: standard\n    ref: semver(\">= 3.0.0\")\n"
	policyGolem = "  - name: golem\n    type: local\n    path: golem-registry.yaml\n"
	allowStd    = "  - registry: standard\n"
	allowGolem  = "  - registry: golem\n"
	allowGH     = "  - name: cli/cli\n    registry: standard\n"
	policyHead  = "# yaml-language-server: $schema=https://raw.githubusercontent.com/aquaproj/aqua/main/json-schema/policy.json\n\n# Created by `gol tools` so aqua accepts the Golem local registry (golem).\n# It also allows every registry your aqua global config already uses.\n"
	userConfig  = "registries:\n  - type: standard\n    ref: v4.0.0\n  - name: mine\n    type: github_content\n    repo_owner: me\n    repo_name: reg\n    ref: v1.0.0\n    path: registry.yaml\n    unknown: dropped\n  - name: local-tools\n    type: local\n    path: ../tools/registry.yaml\n  - name: mine\n    type: local\n    path: dup.yaml\n  - type: local\n    path: nameless.yaml\n" + policyGolem + "packages: []\n"
	userPolicy  = "# my policy\nregistries:\n  - name: corp # corp registry\n    type: local\n    path: corp.yaml\npackages:\n  - registry: corp\n"
	readyPolicy = "registries:\n  - type: standard\n    ref: semver(\">= 4.0.0\")\n" + policyGolem + "packages:\n  - registry: golem\n  - name: x/y\n  - {}\n"
)

func TestMergePolicyExisting(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		actions []Action
	}{
		{"append to user policy", userPolicy,
			"# my policy\nregistries:\n  - name: corp # corp registry\n    type: local\n    path: corp.yaml\n" + policyStd + policyGolem +
				"packages:\n  - registry: corp\n" + allowGH + allowGolem,
			[]Action{Added, Added, Added, Added}},
		{"already complete (empty entry allows all of standard)", readyPolicy,
			readyPolicy, []Action{Untouched, Untouched, Untouched, Untouched}},
		{"empty policy", "", "registries:\n" + policyStd + policyGolem + "packages:\n" + allowGH + allowGolem,
			[]Action{Added, Added, Added, Added}},
		{"restricted standard policy is narrowed, not widened", "packages:\n  - name: x/y\n    registry: standard\n",
			"packages:\n  - name: x/y\n    registry: standard\n" + allowGH + allowGolem + "registries:\n" + policyStd + policyGolem,
			[]Action{Added, Added, Added, Added}},
		{"package already allowed by name", "packages:\n  - name: cli/cli\n",
			"packages:\n  - name: cli/cli\n" + allowGolem + "registries:\n" + policyStd + policyGolem,
			[]Action{Added, Added, Untouched, Added}},
		{"version-restricted package gets an allow of its own", "packages:\n  - name: cli/cli\n    version: v1.0.0\n",
			"packages:\n  - name: cli/cli\n    version: v1.0.0\n" + allowGH + allowGolem + "registries:\n" + policyStd + policyGolem,
			[]Action{Added, Added, Added, Added}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := mustParse(t, tc.in)
			got, changes, err := MergePolicy(doc, nil, sameDirPaths(t), []string{"cli/cli"})
			if err != nil {
				t.Fatal(err)
			}
			if got != doc {
				t.Error("existing policy not edited in place")
			}
			if s := mustBytes(t, got); s != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", s, tc.want)
			}
			if a := actions(changes); !slices.Equal(a, tc.actions) {
				t.Errorf("actions = %v, want %v", a, tc.actions)
			}
		})
	}
}

func TestMergePolicyExistingErrors(t *testing.T) {
	tests := []struct {
		name     string
		in       string
		conflict bool
	}{
		{"golem conflict", "registries:\n  - name: golem\n    type: local\n    path: elsewhere.yaml\n", true},
		{"registries not a list", "registries: x\n", false},
		{"packages not a list", "packages: {}\n", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := mustParse(t, tc.in)
			before := mustBytes(t, doc)
			_, _, err := MergePolicy(doc, nil, sameDirPaths(t), nil)
			if err == nil {
				t.Fatal("want error")
			}
			var conflict *RegistryConflictError
			if errors.As(err, &conflict) != tc.conflict {
				t.Errorf("conflict = %v, err %v", !tc.conflict, err)
			}
			if mustBytes(t, doc) != before {
				t.Error("policy mutated")
			}
		})
	}
}

func TestMergePolicyCreate(t *testing.T) {
	tests := []struct {
		name   string
		config *Document
		want   string
		count  int
	}{
		{"carries user registries over", mustParse(t, userConfig),
			policyHead + "registries:\n" + policyStd + policyGolem +
				"  - name: mine\n    type: github_content\n    repo_owner: me\n    repo_name: reg\n    path: registry.yaml\n" +
				"  - name: local-tools\n    type: local\n    path: ../tools/registry.yaml\n" +
				"packages:\n" + allowStd + allowGolem + "  - registry: mine\n  - registry: local-tools\n", 8},
		{"no config", nil, policyHead + "registries:\n" + policyStd + policyGolem + "packages:\n" + allowStd + allowGolem, 4},
		{"config with bad registries", mustParse(t, "registries: 1\n"), policyHead + "registries:\n" + policyStd + policyGolem + "packages:\n" + allowStd + allowGolem, 4},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc, changes, err := MergePolicy(nil, tc.config, sameDirPaths(t), []string{"cli/cli"})
			if err != nil {
				t.Fatal(err)
			}
			if s := mustBytes(t, doc); s != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", s, tc.want)
			}
			if got, want := actions(changes), slices.Repeat([]Action{Added}, tc.count); !slices.Equal(got, want) {
				t.Errorf("actions = %v, want %v", got, want)
			}
		})
	}
}

func TestMergePolicyPathsAcrossDirectories(t *testing.T) {
	root := t.TempDir()
	cfgDir, polDir := filepath.Join(root, "cfg"), filepath.Join(root, "pol")
	paths := Paths{
		GlobalConfig: filepath.Join(cfgDir, GlobalConfigFile),
		Policy:       filepath.Join(polDir, PolicyFile),
		Registry:     filepath.Join(cfgDir, RegistryFile),
	}
	const relGolem = "path: ../cfg/" + RegistryFile
	tests := []struct {
		name     string
		policy   string
		want     []string
		without  []string
		conflict bool
	}{
		{"missing golem registry written relative to the policy", "registries: []\npackages: []\n", []string{relGolem}, nil, false},
		{"relative equivalent untouched", "registries:\n  - name: golem\n    type: local\n    path: ../cfg/" + RegistryFile + "\npackages: []\n",
			[]string{relGolem}, []string{"path: " + RegistryFile}, false},
		{"absolute equivalent untouched", "registries:\n  - name: golem\n    type: local\n    path: " + paths.Registry + "\npackages: []\n",
			[]string{"path: " + paths.Registry}, []string{relGolem}, false},
		{"config-relative path is a different file", "registries:\n  - name: golem\n    type: local\n    path: " + RegistryFile + "\npackages: []\n", nil, nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := mergePolicyExpectingConflict(t, tc.policy, paths, tc.conflict)
			if !ok {
				return
			}
			s := mustBytes(t, got)
			assertContainsAll(t, s, tc.want)
			assertLinesAbsent(t, s, tc.without)
		})
	}
}

// mergePolicyExpectingConflict merges policy and checks whether it failed with
// a registry conflict; ok reports a successful merge whose result to inspect.
func mergePolicyExpectingConflict(t *testing.T, policy string, paths Paths, conflict bool) (*Document, bool) {
	t.Helper()
	got, _, err := MergePolicy(mustParse(t, policy), nil, paths, nil)
	var ce *RegistryConflictError
	if errors.As(err, &ce) != conflict {
		t.Fatalf("err = %v, conflict want %v", err, conflict)
	}
	if conflict {
		return nil, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return got, true
}

func TestMergePolicyCreateRebasesLocalPaths(t *testing.T) {
	root := t.TempDir()
	paths := Paths{
		GlobalConfig: filepath.Join(root, "cfg", GlobalConfigFile),
		Policy:       filepath.Join(root, "pol", PolicyFile),
		Registry:     filepath.Join(root, "cfg", RegistryFile),
	}
	abs := filepath.Join(root, "abs.yaml")
	config := mustParse(t, "registries:\n  - name: rel\n    type: local\n    path: tools/r.yaml\n"+
		"  - name: abs\n    type: local\n    path: "+abs+"\n"+
		"  - name: std\n    type: standard\n    ref: v4.0.0\n"+
		"  - name: gh\n    type: github_content\n    repo_owner: o\n    repo_name: n\n    ref: v1.0.0\n    path: r.yaml\n")
	doc, _, err := MergePolicy(nil, config, paths, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := mustBytes(t, doc)
	for _, w := range []string{"path: ../cfg/" + RegistryFile, "path: ../cfg/tools/r.yaml", "path: " + abs, "  - name: std\n    type: standard\n", "name: gh\n    type: github_content\n    repo_owner: o\n    repo_name: n\n    path: r.yaml\n"} {
		if !strings.Contains(s, w) {
			t.Errorf("missing %q in:\n%s", w, s)
		}
	}
	if strings.Contains(s, "ref: v") {
		t.Errorf("ref copied:\n%s", s)
	}
}
