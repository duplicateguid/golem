package generators

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// installChartsLineFromTemplate returns the install-charts command line as it
// appears in the embedded taskfile template, with the template's own escaping
// of task variables ({{"{{.X}}"}}) unwrapped so it can be compared against the
// generator's format string.
func installChartsLineFromTemplate(t *testing.T) string {
	t.Helper()

	raw, err := TemplatesFS.ReadFile("templates/taskfile/taskfile.yml.tmpl")
	if err != nil {
		t.Fatalf("read embedded taskfile template: %v", err)
	}

	lines := strings.Split(string(raw), "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "- gol deploy chart ") {
			continue
		}
		return unwrapTemplateVars(strings.TrimPrefix(trimmed, "- "))
	}
	t.Fatal("embedded taskfile template has no install-charts command line")
	return ""
}

// unwrapTemplateVars turns the template's escaped form {{"{{.X}}"}} back into
// the literal {{.X}} the generator emits directly.
func unwrapTemplateVars(s string) string {
	r := strings.NewReplacer(`{{"`, "", `"}}`, "", `\"`, `"`)
	return r.Replace(s)
}

// taskVarsIn extracts the ordered list of {{.VAR}} references from a command
// line.
func taskVarsIn(s string) []string {
	var vars []string
	rest := s
	for {
		open := strings.Index(rest, "{{.")
		if open < 0 {
			return vars
		}
		rest = rest[open+len("{{."):]
		close := strings.Index(rest, "}}")
		if close < 0 {
			return vars
		}
		vars = append(vars, strings.TrimSpace(rest[:close]))
		rest = rest[close+len("}}"):]
	}
}

// TestInstallChartsEmittersAgreeOnProfileArg pins the two emitters of the
// install-charts task to each other on PROFILE_ARG.
//
// There are two representations of one truth here: the generator's
// installChartsCmdFormat (the live path) and the embedded taskfile template.
// They have already drifted once — the generator carries VERBOSE_ARG and the
// template does not — with nothing asserting they agree, so the drift went
// unnoticed. If PROFILE_ARG is added to only one of them, a repo generating via
// the other silently accepts --profile and deploys default values.
//
// The assertion is deliberately scoped to PROFILE_ARG rather than to full
// equality: the pre-existing VERBOSE_ARG divergence is tracked separately, and
// widening this test now would either fail on a defect it does not own or bless
// it.
func TestInstallChartsEmittersAgreeOnProfileArg(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{name: "generator", line: installChartsCmdFormat},
		{name: "embedded template", line: installChartsLineFromTemplate(t)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vars := taskVarsIn(tt.line)
			if !contains(vars, "PROFILE_ARG") {
				t.Errorf("install-charts command %q does not forward PROFILE_ARG (vars: %v)", tt.line, vars)
			}
			if !contains(vars, "CLUSTER_ARG") {
				t.Errorf("install-charts command %q does not forward CLUSTER_ARG (vars: %v)", tt.line, vars)
			}
			if !strings.Contains(tt.line, "gol deploy chart ") {
				t.Errorf("install-charts command %q no longer routes through the singular deploy surface", tt.line)
			}
		})
	}
}

// TestProfileArgIsDeclaredWhereItIsUsed guards the other half of the contract:
// a command line referencing {{.PROFILE_ARG}} needs the variable declared, or
// task expansion fails outright.
func TestProfileArgIsDeclaredWhereItIsUsed(t *testing.T) {
	raw, err := TemplatesFS.ReadFile("templates/taskfile/taskfile.yml.tmpl")
	if err != nil {
		t.Fatalf("read embedded taskfile template: %v", err)
	}

	sources := map[string]string{
		"generator chart vars": chartVarsYAML,
		"embedded template":    string(raw),
	}
	for name, src := range sources {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(src, "PROFILE_ARG:") {
				t.Errorf("%s uses PROFILE_ARG without declaring it", name)
			}
		})
	}
}

// TestTestChartsCarriesNoProfileArg documents the deliberate asymmetry: helm
// tests run against what is already deployed, so a profile has nothing to
// apply. Without this, a future "consistency" change would quietly add it.
func TestTestChartsCarriesNoProfileArg(t *testing.T) {
	if contains(taskVarsIn(testChartsCmdFormat), "PROFILE_ARG") {
		t.Errorf("test-charts must not carry PROFILE_ARG: %q", testChartsCmdFormat)
	}
}

// TestChartEmittersForwardNamespaceArg pins NAMESPACE_ARG to both emitters of
// the install-charts and test-charts tasks, and to their variable
// declarations. Dropping it from install-charts makes 'deploy charts
// --namespace' fail its handoff check; dropping it from test-charts makes
// 'deploy --run-helm-tests --namespace' test the wrong namespace.
func TestChartEmittersForwardNamespaceArg(t *testing.T) {
	raw, err := TemplatesFS.ReadFile("templates/taskfile/taskfile.yml.tmpl")
	if err != nil {
		t.Fatalf("read embedded taskfile template: %v", err)
	}
	template := unwrapTemplateVars(string(raw))

	tests := []struct {
		name string
		src  string
		want string
	}{
		{name: "generator install-charts", src: installChartsCmdFormat, want: "{{.NAMESPACE_ARG}}"},
		{name: "generator test-charts", src: testChartsCmdFormat, want: "{{.NAMESPACE_ARG}}"},
		{name: "embedded template install-charts", src: installChartsLineFromTemplate(t), want: "{{.NAMESPACE_ARG}}"},
		{name: "generator chart vars", src: chartVarsYAML, want: "NAMESPACE_ARG:"},
		{name: "embedded template vars", src: template, want: "NAMESPACE_ARG:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(tt.src, tt.want) {
				t.Errorf("%s does not contain %q", tt.name, tt.want)
			}
		})
	}

	for _, line := range strings.Split(template, "\n") {
		if strings.Contains(line, "- helm test ") && !strings.Contains(line, "{{.NAMESPACE_ARG}}") {
			t.Errorf("embedded template test-charts line does not forward NAMESPACE_ARG: %q", line)
		}
	}
}

// TestEjectedChartTasksRunTheGuardedChild pins the bodies `gol eject task`
// seeds for install-charts and test-charts: every command runs the golem child
// for one chart and forwards NAMESPACE_ARG as its own argument. The children
// refuse a namespace the deploy did not hand them; a raw `helm` call, or
// a command that dropped the variable, would install or test in the kube
// context's namespace instead. Unlike a substring check, this parses the
// body's cmds, so a comment or a desc naming the variable does not satisfy it.
func TestEjectedChartTasksRunTheGuardedChild(t *testing.T) {
	root, ctx := generatedWorkspace(t)
	g := NewTaskfileGenerator(ctx)
	files, err := g.Render(root)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	units := make(map[string]string)
	for _, f := range files {
		for _, u := range f.Units {
			units[u.Name] = string(u.Content)
		}
	}
	tests := []struct {
		task  string
		child string
	}{
		{"install-charts", "gol deploy chart "},
		{"test-charts", "gol test chart "},
	}
	for _, tc := range tests {
		t.Run(tc.task, func(t *testing.T) {
			seed, ok := units[tc.task]
			if !ok {
				t.Fatalf("no %s unit to eject", tc.task)
			}
			var body struct {
				Cmds []string `yaml:"cmds"`
			}
			if err := yaml.Unmarshal([]byte(stripIndent(seed)), &body); err != nil {
				t.Fatalf("parsing the %s seed: %v\n%s", tc.task, err, seed)
			}
			if len(body.Cmds) == 0 {
				t.Fatalf("the %s seed runs no command:\n%s", tc.task, seed)
			}
			for _, c := range body.Cmds {
				if !strings.HasPrefix(c, tc.child) || !containsField(c, "{{.NAMESPACE_ARG}}") {
					t.Errorf("%s runs %q; want %q for one chart, forwarding {{.NAMESPACE_ARG}}", tc.task, c, tc.child)
				}
			}
		})
	}
}

// stripIndent removes the common task-body indentation from a unit seed so it
// parses as a standalone mapping.
func stripIndent(body string) string {
	lines := strings.Split(body, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimPrefix(l, taskBodyIndent)
	}
	return strings.Join(lines, "\n")
}

// containsField reports whether want is one of s's whitespace-separated
// fields.
func containsField(s, want string) bool {
	for _, f := range strings.Fields(s) {
		if f == want {
			return true
		}
	}
	return false
}
