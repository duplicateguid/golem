package globalcfg

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestMergeConfigFixtureGolden(t *testing.T) {
	doc := mustParse(t, string(readTestdata(t, fixture)))
	res, err := MergeConfig(doc, fixtureTools(), fixtureProbes(), std, sameDirPaths(t))
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "user-aqua.merged.yaml", []byte(mustBytes(t, doc)))

	wantPkgs := map[string]struct {
		action   Action
		from, to string
		reason   string
	}{
		taskName:     {Bumped, "v3.40.0", "v3.54.0", "pinned v3.40.0 below minimum 3.50.0 -> bumped to v3.54.0"},
		jqName:       {Bumped, "jq-1.6", "jq-1.8.2", "pinned jq-1.6 below minimum 1.7.0 -> bumped to jq-1.8.2"},
		helmName:     {Untouched, "v4.9.9", "", reasonAtMin},
		ghName:       {Untouched, "", "", "found 2.70.0 on PATH >= 2.0.0"},
		syftName:     {Added, "", "v1.57.0", "not found on PATH"},
		grypeName:    {Added, "", "v0.121.2", "every copy on PATH (0.50.0, 0.60.0) is below minimum 0.100.0"},
		dockerName:   {Skipped, "", "", reasonCheckOnly},
		privtoolName: {Added, "", "v1.0.0", "not found on PATH"},
	}
	if len(res.Packages) != len(wantPkgs) {
		t.Fatalf("got %d package changes, want %d", len(res.Packages), len(wantPkgs))
	}
	for _, c := range res.Packages {
		w := wantPkgs[c.Name]
		if c.Action != w.action || c.From != w.from || c.To != w.to || c.Reason != w.reason {
			t.Errorf("%s: got %+v, want %+v", c.Name, c, w)
		}
	}
	if got := actions(res.Registries); !slices.Equal(got, []Action{Bumped, Added}) {
		t.Errorf("registries: got %v", got)
	}
	if !res.Changed() {
		t.Error("Changed() = false, want true")
	}

	// A second merge of the rendered output changes nothing and renders the
	// same bytes.
	first := mustBytes(t, doc)
	again := mustParse(t, first)
	res2, err := MergeConfig(again, fixtureTools(), fixtureProbes(), std, sameDirPaths(t))
	if err != nil {
		t.Fatal(err)
	}
	if res2.Changed() {
		t.Errorf("second merge changed: %+v", res2)
	}
	if got := mustBytes(t, again); got != first {
		t.Errorf("second render differs:\n%s", got)
	}
}

func TestMergeConfigPackages(t *testing.T) {
	jq := Tool{Name: jqName, Version: "jq-1.8.2", Min: "1.7.0", Installable: true}
	task := Tool{Name: taskName, Version: "v3.54.0", Min: "3.50.0", Installable: true}
	const regs = "registries:\n  - type: standard\n    ref: v4.583.0\n  - name: golem\n    type: local\n    path: golem-registry.yaml\n"
	tests := []struct {
		name   string
		in     string
		tool   Tool
		probe  Probe
		want   string
		action Action
	}{
		{"missing and absent from PATH is added", regs + "packages: []\n", task, Probe{},
			regs + "packages:\n  - name: go-task/task@v3.54.0\n", Added},
		{"copy >= min on PATH is not added", regs + "packages: []\n", task, Probe{Versions: []string{"3.50.0"}},
			regs + "packages: []\n", Untouched},
		{"one good copy among several is enough", regs + "packages: []\n", task, Probe{Versions: []string{"3.1.0", "v3.51.0"}},
			regs + "packages: []\n", Untouched},
		{"all copies below min are added", regs + "packages: []\n", task, Probe{Versions: []string{"3.1.0", "3.49.9"}},
			regs + "packages:\n  - name: go-task/task@v3.54.0\n", Added},
		{"unparseable PATH copy does not satisfy", regs + "packages: []\n", task, Probe{Versions: []string{"dev"}},
			regs + "packages:\n  - name: go-task/task@v3.54.0\n", Added},
		{"no minimum accepts any PATH copy", regs + "packages: []\n", Tool{Name: taskName, Version: "v3.54.0", Installable: true},
			Probe{Versions: []string{"1.0.0"}}, regs + "packages: []\n", Untouched},
		{"at min in config is untouched even if missing on PATH", regs + "packages:\n  - name: go-task/task@v3.50.0\n", task, Probe{},
			regs + "packages:\n  - name: go-task/task@v3.50.0\n", Untouched},
		{"above manifest pin is never lowered", regs + "packages:\n  - name: go-task/task@v9.0.0\n", task, Probe{},
			regs + "packages:\n  - name: go-task/task@v9.0.0\n", Untouched},
		{"below min is bumped even with good PATH copy", regs + "packages:\n  - name: go-task/task@v3.0.0\n", task,
			Probe{Versions: []string{"3.60.0"}}, regs + "packages:\n  - name: go-task/task@v3.54.0\n", Bumped},
		{"version field form bumped in place", regs + "packages:\n  - name: go-task/task\n    version: v3.0.0 # keep\n    tags: [x]\n", task, Probe{},
			regs + "packages:\n  - name: go-task/task\n    version: v3.54.0 # keep\n    tags: [x]\n", Bumped},
		{"jq prefix compared numerically", regs + "packages:\n  - name: jqlang/jq@jq-1.7.1\n", jq, Probe{},
			regs + "packages:\n  - name: jqlang/jq@jq-1.7.1\n", Untouched},
		{"jq prefix bumped", regs + "packages:\n  - name: jqlang/jq@jq-1.6\n", jq, Probe{},
			regs + "packages:\n  - name: jqlang/jq@jq-1.8.2\n", Bumped},
		{"entry without version is skipped", regs + "packages:\n  - name: go-task/task\n", task, Probe{},
			regs + "packages:\n  - name: go-task/task\n", Skipped},
		{"unparseable config version is skipped", regs + "packages:\n  - name: go-task/task@latest\n", task, Probe{},
			regs + "packages:\n  - name: go-task/task@latest\n", Skipped},
		{"duplicates: all below min bumped", regs + "packages:\n  - name: go-task/task@v9.0.0\n  - name: go-task/task@v3.0.0\n", task, Probe{},
			regs + "packages:\n  - name: go-task/task@v9.0.0\n  - name: go-task/task@v3.54.0\n", Bumped},
		{"golem tool added with registry", regs + "packages:\n", Tool{Name: privtoolName, Version: "v1.0.0", Registry: RegistryLocal, Installable: true}, Probe{},
			regs + "packages:\n  - name: privtool@v1.0.0\n    registry: golem\n", Added},
		{"explicit standard registry not written", regs + "packages:\n", Tool{Name: ghName, Version: "v2.65.0", Registry: RegistryStandard, Installable: true}, Probe{},
			regs + "packages:\n  - name: cli/cli@v2.65.0\n", Added},
		{"check-only tool never added", regs + "packages: []\n", Tool{Name: dockerName, Version: "v27.5.1", Min: "24.0.0"}, Probe{},
			regs + "packages: []\n", Skipped},
		{"check-only tool below min never bumped", regs + "packages:\n  - name: docker/cli@v20.0.0\n", Tool{Name: dockerName, Version: "v27.5.1", Min: "24.0.0"}, Probe{},
			regs + "packages:\n  - name: docker/cli@v20.0.0\n", Skipped},
		{"gated tool skipped", regs + "packages: []\n", Tool{Name: "idp", Installable: true}, Probe{},
			regs + "packages: []\n", Skipped},
		{"hand-added and non-mapping items untouched", regs + "packages:\n  - other/tool@v0.0.1\n  - name: [odd]\n  - name: go-task/taskish@v1.0.0\n", task, Probe{Versions: []string{"3.60.0"}},
			regs + "packages:\n  - other/tool@v0.0.1\n  - name: [odd]\n  - name: go-task/taskish@v1.0.0\n", Untouched},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := mustParse(t, tc.in)
			res, err := MergeConfig(doc, []Tool{tc.tool}, map[string]Probe{tc.tool.Name: tc.probe}, std, sameDirPaths(t))
			if err != nil {
				t.Fatal(err)
			}
			if got := mustBytes(t, doc); got != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
			if res.Packages[0].Action != tc.action {
				t.Errorf("action = %v (%s), want %v", res.Packages[0].Action, res.Packages[0].Reason, tc.action)
			}
		})
	}
}

func TestMergeConfigRegistries(t *testing.T) {
	const local = "  - name: golem\n    type: local\n    path: golem-registry.yaml\n"
	tests := []struct {
		name    string
		in      string
		want    string
		actions []Action
	}{
		{"empty document gets both", "", "registries:\n  - type: standard\n    ref: v4.583.0\n" + local + "packages: []\n",
			[]Action{Added, Added}},
		{"null keys become lists", "registries:\npackages:\n", "registries:\n  - type: standard\n    ref: v4.583.0\n" + local + "packages: []\n",
			[]Action{Added, Added}},
		{"older ref bumped", "registries:\n  - type: standard\n    ref: v4.1.0 # pinned\n" + local + "packages: []\n",
			"registries:\n  - type: standard\n    ref: v4.583.0 # pinned\n" + local + "packages: []\n", []Action{Bumped, Untouched}},
		{"newer ref never lowered", "registries:\n  - type: standard\n    ref: v5.0.0\n" + local + "packages: []\n",
			"registries:\n  - type: standard\n    ref: v5.0.0\n" + local + "packages: []\n", []Action{Untouched, Untouched}},
		{"unparseable ref skipped", "registries:\n  - type: standard\n    ref: main\n" + local + "packages: []\n",
			"registries:\n  - type: standard\n    ref: main\n" + local + "packages: []\n", []Action{Skipped, Untouched}},
		{"custom-named standard is not the standard registry", "registries:\n  - name: old\n    type: standard\n    ref: v3.0.0\n" + local + "packages: []\n",
			"registries:\n  - name: old\n    type: standard\n    ref: v3.0.0\n" + local + "  - type: standard\n    ref: v4.583.0\npackages: []\n", []Action{Added, Untouched}},
		{"golem with ./ path is the same entry", "registries:\n  - type: standard\n    ref: v4.583.0\n  - name: golem\n    type: local\n    path: ./golem-registry.yaml\npackages: []\n",
			"registries:\n  - type: standard\n    ref: v4.583.0\n  - name: golem\n    type: local\n    path: ./golem-registry.yaml\npackages: []\n", []Action{Untouched, Untouched}},
		{"golem with absolute path to the same file is the same entry", "", "", []Action{Untouched, Untouched}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			paths := sameDirPaths(t)
			if tc.in == "" && tc.want == "" {
				tc.in = "registries:\n  - type: standard\n    ref: v4.583.0\n  - name: golem\n    type: local\n    path: " + paths.Registry + "\npackages: []\n"
				tc.want = tc.in
			}
			doc := mustParse(t, tc.in)
			res, err := MergeConfig(doc, nil, nil, std, paths)
			if err != nil {
				t.Fatal(err)
			}
			if got := mustBytes(t, doc); got != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
			if got := actions(res.Registries); !slices.Equal(got, tc.actions) {
				t.Errorf("actions = %v, want %v", got, tc.actions)
			}
		})
	}
}

func TestMergeConfigErrorsLeaveDocumentUnchanged(t *testing.T) {
	good := []Tool{{Name: taskName, Version: "v3.54.0", Min: "3.50.0", Installable: true}}
	tests := []struct {
		name     string
		in       string
		tools    []Tool
		std      StandardRegistry
		conflict bool
		wantErr  string
	}{
		{"golem with other path", "registries:\n  - name: golem\n    type: local\n    path: other.yaml\npackages: []\n", good, std, true, "other.yaml"},
		{"golem with other type", "registries:\n  - name: golem\n    type: github_content\n    path: golem-registry.yaml\npackages: []\n", good, std, true, "github_content"},
		{"registries not a list", "registries: {}\n", good, std, false, `"registries" is not a list`},
		{"packages not a list", "packages: x\n", good, std, false, `"packages" is not a list`},
		{"bad standard ref", "packages: []\n", good, StandardRegistry{Ref: "main"}, false, "standard registry ref"},
		{"empty tool name", "packages: []\n", []Tool{{Version: "v1.0.0", Installable: true}}, std, false, "tool name"},
		{"tool name with version", "packages: []\n", []Tool{{Name: "a/b@v1", Version: "v1.0.0", Installable: true}}, std, false, "tool name"},
		{"bad min", "packages: []\n", []Tool{{Name: taskName, Version: "v1.0.0", Min: "x", Installable: true}}, std, false, "minimum"},
		{"bad version", "packages: []\n", []Tool{{Name: taskName, Version: "latest", Installable: true}}, std, false, "version"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := mustParse(t, tc.in)
			before := mustBytes(t, doc)
			_, err := MergeConfig(doc, tc.tools, nil, tc.std, sameDirPaths(t))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
			}
			var conflict *RegistryConflictError
			if got := errors.As(err, &conflict); got != tc.conflict {
				t.Errorf("errors.As conflict = %v, want %v", got, tc.conflict)
			}
			if got := mustBytes(t, doc); got != before {
				t.Errorf("document mutated:\n%s", got)
			}
		})
	}
}

func TestActionString(t *testing.T) {
	tests := []struct {
		a       Action
		want    string
		mutates bool
	}{
		{Untouched, "untouched", false},
		{Added, "added", true},
		{Bumped, "bumped", true},
		{Skipped, "skipped", false},
		{Action(42), "action(42)", false},
	}
	for _, tc := range tests {
		if got := tc.a.String(); got != tc.want {
			t.Errorf("String() = %q, want %q", got, tc.want)
		}
		if got := tc.a.Mutates(); got != tc.mutates {
			t.Errorf("%v.Mutates() = %v", tc.a, got)
		}
	}
	c := Change{Name: ghName, Action: Added, Reason: "not found on PATH"}
	if got := c.String(); got != "added     cli/cli: not found on PATH" {
		t.Errorf("Change.String() = %q", got)
	}
}

func TestMergeConfigRewrittenScalarsAreStrings(t *testing.T) {
	jq := Tool{Name: jqName, Version: "jq-1.8.2", Min: "1.7.0", Installable: true}
	const regsOK = "registries:\n  - type: standard\n    ref: v4.583.0\n"
	tests := []struct {
		name    string
		in      string
		tools   []Tool
		wantStr string
	}{
		{"float version field", regsOK + "packages:\n  - name: jqlang/jq\n    version: 1.6\n", []Tool{jq}, "jq-1.8.2"},
		{"numeric standard ref", "registries:\n  - type: standard\n    ref: 4.0\n", nil, stdRef},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := mustParse(t, tc.in)
			if _, err := MergeConfig(doc, tc.tools, nil, std, sameDirPaths(t)); err != nil {
				t.Fatal(err)
			}
			out := mustBytes(t, doc)
			if strings.Contains(out, "!!float") {
				t.Fatalf("output has !!float:\n%s", out)
			}
			if got := firstRewrittenScalar(t, out); got != tc.wantStr {
				t.Errorf("decoded %q, want %q\n%s", got, tc.wantStr, out)
			}
		})
	}
}

// firstRewrittenScalar decodes out and returns the first package version, or
// the first registry ref when there are no packages.
func firstRewrittenScalar(t *testing.T, out string) string {
	t.Helper()
	var cfg struct {
		Registries []struct{ Ref string }
		Packages   []struct{ Version string }
	}
	if err := yaml.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatalf("re-parse: %v\n%s", err, out)
	}
	if len(cfg.Packages) > 0 {
		return cfg.Packages[0].Version
	}
	return cfg.Registries[0].Ref
}

func TestMergeConfigStandardNamedFork(t *testing.T) {
	in := "registries:\n  - name: standard\n    type: github_content\n    repo_owner: me\n    ref: v1.0.0\n"
	doc := mustParse(t, in)
	res, err := MergeConfig(doc, nil, nil, std, sameDirPaths(t))
	if err != nil {
		t.Fatal(err)
	}
	out := mustBytes(t, doc)
	if strings.Count(out, "name: standard") != 1 || strings.Contains(out, "type: standard") || !strings.Contains(out, "ref: v1.0.0") {
		t.Errorf("fork modified or standard appended:\n%s", out)
	}
	if res.Registries[0].Action != Skipped || res.Registries[0].Reason == "" {
		t.Errorf("got %+v, want Skipped with reason", res.Registries[0])
	}
}

func TestMergeConfigKeepsFlowSequenceComments(t *testing.T) {
	gh := []Tool{{Name: "cli/cli", Version: "v2.65.0", Installable: true}}
	tests := []struct {
		name, in string
		tools    []Tool
		want     []string
	}{
		{"empty flow list gains items", "registries: [] # regs none\npackages: []\n", nil, []string{"registries: # regs none\n"}},
		{"non-empty flow list gains items", "packages: [{name: a/b@v1}] # mine\nregistries: []\n", gh,
			[]string{"packages: # mine\n", "registries:\n"}},
		{"flow list left alone keeps its comment", "registries: [{type: standard, ref: v5.0.0}, {name: golem, type: local, path: golem-registry.yaml}] # regs\npackages: [] # pkgs\n", gh,
			[]string{"path: golem-registry.yaml}] # regs\n", "packages: # pkgs\n"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doc := mustParse(t, tc.in)
			if _, err := MergeConfig(doc, tc.tools, nil, std, sameDirPaths(t)); err != nil {
				t.Fatal(err)
			}
			out := mustBytes(t, doc)
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("missing %q in:\n%s", w, out)
				}
			}
		})
	}
}
