package cmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"charm.land/huh/v2"
	"gopkg.in/yaml.v3"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/kube"
)

func TestExitCodes(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want int
		msg  string
	}{
		{name: "success", args: []string{cmdShow}, want: exitOK},
		{name: "bare invocation", want: exitOK},
		{name: "failure", args: []string{cmdShow, "missing"}, want: exitFailed, msg: errNotDefined},
		{name: "unknown flag", args: []string{cmdStatus, "--jsno"}, want: exitUsage, msg: "unknown flag"},
		{name: "missing argument", args: []string{cmdDelete}, want: exitUsage, msg: "accepts 1 arg"},
		{name: "mistyped subcommand", args: []string{"swtich"}, want: exitUnknownSubcommand, msg: cmdSwitch},
		{name: "nonsense subcommand", args: []string{"zzzzzzzz"}, want: exitUnknownSubcommand, msg: "zzzzzzzz"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := newRootCmd(newFixture(t, baseConfig).app)
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetErr(&out)
			root.SetArgs(append([]string{}, tt.args...))
			if got := execute(root, "1.2.3"); got != tt.want {
				t.Errorf("exit = %d, want %d\n%s", got, tt.want, out.String())
			}
			if !strings.Contains(strings.ToLower(out.String()), strings.ToLower(tt.msg)) {
				t.Errorf("output does not mention %q:\n%s", tt.msg, out.String())
			}
		})
	}
}

func TestExecuteUsesProcessArguments(t *testing.T) {
	args, stdout := os.Args, os.Stdout
	t.Cleanup(func() { os.Args, os.Stdout = args, stdout })
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = devNull.Close() })
	os.Args, os.Stdout = []string{"golem-cluster", "--version"}, devNull
	_ = Execute("1.2.3")
}

func TestParseVersionYAML(t *testing.T) {
	tests := map[string]string{
		"major: 0\nminor: 1\npatch: 0\n": "0.1.0",
		"major: 1\n":                     devVersion,
		"[":                              devVersion,
	}
	for in, want := range tests {
		if got := ParseVersionYAML([]byte(in)); got != want {
			t.Errorf("ParseVersionYAML(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInteractive(t *testing.T) {
	tests := []struct {
		name      string
		ci        string
		in, outTT bool
		want      bool
	}{
		{name: "terminal", in: true, outTT: true, want: true},
		{name: "false CI", ci: "false", in: true, outTT: true, want: true},
		{name: "CI", ci: "true", in: true, outTT: true},
		{name: "piped input", outTT: true},
		{name: "piped output", in: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &app{
				getenv:    func(string) string { return tt.ci },
				stdinTTY:  func() bool { return tt.in },
				stdoutTTY: func() bool { return tt.outTT },
			}
			if got := a.interactive(); got != tt.want {
				t.Errorf("interactive() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNewApp(t *testing.T) {
	t.Setenv("ACCESSIBLE", "1")
	a := newApp()
	if _, ok := a.kube.(kube.Client); !ok {
		t.Errorf("kube = %T", a.kube)
	}
	_, _ = a.stdinTTY(), a.stdoutTTY()

	var answer string
	form := huh.NewForm(huh.NewGroup(huh.NewInput().Value(&answer))).
		WithInput(strings.NewReader("typed\n")).WithOutput(io.Discard)
	if err := a.runForm(context.Background(), form); err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("runForm() error = %v", err)
	}
	if answer != "typed" {
		t.Errorf("answer = %q", answer)
	}
}

// The host registers subcommands and completes cluster names from the
// manifest, so it has to agree with the command tree.
func TestManifestMatchesCommandTree(t *testing.T) {
	raw, err := os.ReadFile("../plugin.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		APIVersion  string `yaml:"apiVersion"`
		Name        string `yaml:"name"`
		Version     string `yaml:"version"`
		Subcommands []struct {
			Name           string `yaml:"name"`
			CompletionType string `yaml:"completionType"`
		} `yaml:"subcommands"`
	}
	if err := yaml.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	version, err := os.ReadFile("../version.yaml")
	if err != nil {
		t.Fatal(err)
	}
	root := newRootCmd(newApp())
	if manifest.APIVersion != "golem.udit.ca/v2" || manifest.Name != root.Name() || manifest.Version != ParseVersionYAML(version) {
		t.Errorf("manifest = %+v", manifest)
	}

	completion := map[string]string{cmdAdd: "", cmdDelete: "clusters", cmdShow: "clusters", cmdStatus: "clusters", cmdSwitch: "clusters"}
	var declared, built []string
	for _, s := range manifest.Subcommands {
		declared = append(declared, s.Name)
		if s.CompletionType != completion[s.Name] {
			t.Errorf("%s completionType = %q, want %q", s.Name, s.CompletionType, completion[s.Name])
		}
	}
	for _, c := range root.Commands() {
		built = append(built, c.Name())
	}
	slices.Sort(declared)
	slices.Sort(built)
	if !slices.Equal(declared, built) {
		t.Errorf("manifest declares %v, the plugin has %v", declared, built)
	}
}
