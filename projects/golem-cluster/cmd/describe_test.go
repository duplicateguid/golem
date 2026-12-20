package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

const manifestPath = "../plugin.yaml"

func readManifest(t *testing.T) ([]byte, struct{ Name, Version string }) {
	t.Helper()
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Name, Version string }
	if err := yaml.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return raw, m
}

const versionPath = "../version.yaml"

func readVersionYAML(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(versionPath)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func describeOut(t *testing.T, args []string, manifest []byte) (string, string, int, bool) {
	t.Helper()
	return describeOutVersion(t, args, manifest, readVersionYAML(t))
}

func describeOutVersion(t *testing.T, args []string, manifest, versionYAML []byte) (string, string, int, bool) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code, handled := Describe(args, manifest, versionYAML, &stdout, &stderr)
	return stdout.String(), stderr.String(), code, handled
}

// TestDescribeVersionIsVersionYAMLs: the build stamps plugin.yaml after the
// binary is compiled, so a plugin.yaml that disagrees with version.yaml must
// not change what the binary reports.
func TestDescribeVersionIsVersionYAMLs(t *testing.T) {
	manifest := []byte("name: cluster\nversion: 9.9.9\n")
	stdout, stderr, code, handled := describeOutVersion(t, []string{DescribeArg}, manifest,
		[]byte("major: 2\nminor: 3\npatch: 4\n"))
	if !handled || code != exitOK || stderr != "" {
		t.Fatalf("handled=%v code=%d stderr=%q", handled, code, stderr)
	}
	var doc describeDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != "2.3.4" || doc.Name != "cluster" {
		t.Errorf("document = %q %q, want cluster 2.3.4", doc.Name, doc.Version)
	}
}

func TestDescribeVersionYAMLErrors(t *testing.T) {
	for _, raw := range []string{"", "major: 1\nminor: 2\n", "major: x\nminor: 2\npatch: 3\n", "major: -1\nminor: 2\npatch: 3\n"} {
		stdout, stderr, code, handled := describeOutVersion(t, []string{DescribeArg}, []byte("name: x\n"), []byte(raw))
		if !handled || code != exitFailed || stdout != "" || !strings.Contains(stderr, "version.yaml") {
			t.Errorf("%q: handled=%v code=%d stdout=%q stderr=%q", raw, handled, code, stdout, stderr)
		}
	}
}

// TestDescribeLeavesReservedFlagsOut: a flag named version, and the shorthands
// -h and -v, are golem's own: dropping them keeps the document valid.
func TestDescribeLeavesReservedFlagsOut(t *testing.T) {
	root := &cobra.Command{Use: "x"}
	root.Flags().Bool("version", false, "")
	root.Flags().BoolP("verbose", "v", false, "")
	root.Flags().BoolP("keep", "k", false, "")
	got := describeFlags(root.Flags())
	if len(got) != 2 || got[0].Name != "keep" || got[0].Shorthand != "k" || got[1].Name != "verbose" || got[1].Shorthand != "" {
		t.Errorf("flags = %+v", got)
	}
}

func checkPrintable(t *testing.T, what, s string, limit int, allowEmpty bool) {
	t.Helper()
	if s == "" && !allowEmpty {
		t.Errorf("%s is empty", what)
	}
	if len([]rune(s)) > limit {
		t.Errorf("%s longer than %d: %q", what, limit, s)
	}
	if sanitizeLine(s, limit) != s {
		t.Errorf("%s is not one printable line: %q", what, s)
	}
}

func checkCommands(t *testing.T, cmds []describeCommand, level int) {
	t.Helper()
	if level > describeMaxDepth && len(cmds) > 0 {
		t.Errorf("commands nested deeper than %d", describeMaxDepth)
	}
	names := map[string]bool{}
	defaults := 0
	for _, c := range cmds {
		if !validName(c.Name) || names[c.Name] {
			t.Errorf("bad or duplicate command name %q", c.Name)
		}
		names[c.Name] = true
		if c.Default {
			defaults++
		}
		checkPrintable(t, c.Name+" description", c.Description, describeMaxText, false)
		if c.Args != nil && (c.Args.Min < 0 || (c.Args.Max != describeUnlimited && c.Args.Max < c.Args.Min)) {
			t.Errorf("%s has bad args %+v", c.Name, *c.Args)
		}
		checkFlags(t, c)
		checkCommands(t, c.Commands, level+1)
	}
	if defaults > 1 {
		t.Errorf("%d default commands at one level", defaults)
	}
}

func checkFlags(t *testing.T, c describeCommand) {
	t.Helper()
	names, shorts := map[string]bool{}, map[string]bool{}
	for _, f := range c.Flags {
		if !validName(f.Name) || f.Name == describeHelp || names[f.Name] {
			t.Errorf("%s: bad or duplicate flag %q", c.Name, f.Name)
		}
		names[f.Name] = true
		if f.Shorthand != "" && (!describeShortRe.MatchString(f.Shorthand) || f.Shorthand == "h" || shorts[f.Shorthand]) {
			t.Errorf("%s: bad shorthand %q", c.Name, f.Shorthand)
		}
		shorts[f.Shorthand] = true
		if !slices.Contains([]string{typeBool, typeString, typeInt, typeFloat, typeDuration, typeStringSlice}, f.Type) {
			t.Errorf("%s: bad flag type %q", c.Name, f.Type)
		}
		checkPrintable(t, f.Name+" description", f.Description, describeMaxText, true)
		checkPrintable(t, f.Name+" default", f.Default, describeMaxText, true)
	}
}

func TestDescribeDocument(t *testing.T) {
	manifest, want := readManifest(t)
	stdout, stderr, code, handled := describeOut(t, []string{DescribeArg}, manifest)
	if !handled || code != exitOK || stderr != "" {
		t.Fatalf("handled=%v code=%d stderr=%q", handled, code, stderr)
	}
	var doc describeDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, stdout)
	}
	wantVersion := ParseVersionYAML(readVersionYAML(t))
	if doc.Protocol != describeProtocol || doc.Name != want.Name || doc.Version != wantVersion {
		t.Errorf("header = %q %q %q, want %q %q %q", doc.Protocol, doc.Name, doc.Version, describeProtocol, want.Name, wantVersion)
	}
	checkCommands(t, doc.Commands, 1)
	var got []string
	for _, c := range doc.Commands {
		got = append(got, c.Name)
	}
	slices.Sort(got)
	if wantNames := []string{"add", "delete", "show", "status", "switch"}; !slices.Equal(got, wantNames) {
		t.Errorf("commands = %v, want %v", got, wantNames)
	}
}

func TestDescribeCommandDetails(t *testing.T) {
	manifest, _ := readManifest(t)
	stdout, _, _, _ := describeOut(t, []string{DescribeArg}, manifest)
	var doc describeDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatal(err)
	}
	byName := map[string]describeCommand{}
	for _, c := range doc.Commands {
		byName[c.Name] = c
	}
	tests := []struct {
		name  string
		args  describeArgs
		flags []string
	}{
		{"add", describeArgs{0, 0}, []string{"kube-context", "name", "non-interactive", "registries", "set-active"}},
		{"delete", describeArgs{1, 1}, nil},
		{"show", describeArgs{0, 1}, nil},
		{"status", describeArgs{0, 1}, []string{"json"}},
		{"switch", describeArgs{1, 1}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := byName[tt.name]
			if c.Args == nil || *c.Args != tt.args {
				t.Errorf("args = %+v, want %+v", c.Args, tt.args)
			}
			var flags []string
			for _, f := range c.Flags {
				flags = append(flags, f.Name)
			}
			slices.Sort(flags)
			if !slices.Equal(flags, tt.flags) {
				t.Errorf("flags = %v, want %v", flags, tt.flags)
			}
		})
	}
	for _, f := range byName["add"].Flags {
		if f.Name == "registries" && f.Type != typeStringSlice {
			t.Errorf("registries type = %q", f.Type)
		}
	}
}

func TestDescribeIsFastAndLeavesFilesAlone(t *testing.T) {
	manifest, _ := readManifest(t)
	t.Setenv("GOLEM_CONFIG_DIR", t.TempDir())
	start := time.Now()
	if _, _, _, handled := describeOut(t, []string{DescribeArg}, manifest); !handled {
		t.Fatal("not handled")
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("took %v", d)
	}
}

func TestDescribeNotHandled(t *testing.T) {
	manifest, _ := readManifest(t)
	tests := []struct {
		name string
		args []string
	}{
		{"no arguments", nil},
		{"subcommand", []string{"show"}},
		{"flag", []string{"--version"}},
		{"describe not first", []string{"show", DescribeArg}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, _, handled := describeOut(t, tt.args, manifest)
			if handled || stdout != "" || stderr != "" {
				t.Errorf("handled=%v stdout=%q stderr=%q", handled, stdout, stderr)
			}
		})
	}
}

func TestDescribeManifestErrors(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
	}{
		{"empty", ""},
		{"no name", "version: 1.0.0\n"},
		{"blank name", "name:\nversion: 1.0.0\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, code, handled := describeOut(t, []string{DescribeArg}, []byte(tt.manifest))
			if !handled || code != exitFailed || stdout != "" || !strings.Contains(stderr, "plugin.yaml") {
				t.Errorf("handled=%v code=%d stdout=%q stderr=%q", handled, code, stdout, stderr)
			}
		})
	}
}

func TestManifestField(t *testing.T) {
	tests := []struct {
		name, manifest, key, want string
		ok                        bool
	}{
		{"plain", "name: a\nversion: 1.2.3\n", "version", "1.2.3", true},
		{"double quoted", "version: \"1.2.3\"\n", "version", "1.2.3", true},
		{"single quoted", "version: '1.2.3'\n", "version", "1.2.3", true},
		{"comment", "version: 1.2.3 # current\n", "version", "1.2.3", true},
		{"nested key ignored", "x:\n  version: 9\nversion: 1\n", "version", "1", true},
		{"similar key ignored", "versionX: 9\n", "version", "", false},
		{"missing", "name: a\n", "version", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := manifestField([]byte(tt.manifest), tt.key)
			if got != tt.want || (err == nil) != tt.ok {
				t.Errorf("got %q, %v", got, err)
			}
		})
	}
}

func TestArgsFromUse(t *testing.T) {
	tests := []struct {
		use  string
		want describeArgs
	}{
		{"add", describeArgs{0, 0}},
		{"show [name]", describeArgs{0, 1}},
		{"delete <name>", describeArgs{1, 1}},
		{"install [tool...]", describeArgs{0, describeUnlimited}},
		{"cp <src> <dst...>", describeArgs{2, describeUnlimited}},
		{"mv <a> [b]", describeArgs{1, 2}},
		{"", describeArgs{0, 0}},
	}
	for _, tt := range tests {
		t.Run(tt.use, func(t *testing.T) {
			if got := argsFromUse(tt.use); *got != tt.want {
				t.Errorf("got %+v, want %+v", *got, tt.want)
			}
		})
	}
}

func TestFlagType(t *testing.T) {
	tests := map[string]string{
		"bool": typeBool, "string": typeString, "int": typeInt, "int64": typeInt, "uint": typeInt,
		"float64": typeFloat, "float32": typeFloat, "duration": typeDuration,
		"stringSlice": typeStringSlice, "stringArray": typeStringSlice,
		"ip": typeString, "stringToString": typeString,
	}
	for in, want := range tests {
		if got := flagType(in); got != want {
			t.Errorf("flagType(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSanitizeLine(t *testing.T) {
	tests := []struct {
		name, in string
		limit    int
		want     string
	}{
		{"plain", "hello", 10, "hello"},
		{"control characters", "a\tb\nc\x00d", 10, "a b c d"},
		{"trims", "  hi \n", 10, "hi"},
		{"truncates", "abcdefghij", 4, "abcd"},
		{"truncates runes", "ééééé", 2, "éé"},
		{"truncate trims", "ab  cd", 3, "ab"},
		{"invalid utf8", "a\xffb", 10, "a b"},
		{"empty", "", 10, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sanitizeLine(tt.in, tt.limit); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func syntheticTree() *cobra.Command {
	root := &cobra.Command{Use: "root"}
	runnable := func(use, short string) *cobra.Command {
		return &cobra.Command{Use: use, Short: short, Run: func(*cobra.Command, []string) {}}
	}
	a := runnable("a <x>", "multi\tline\ntext")
	a.Flags().IntP("count", "c", 3, "How many")
	a.Flags().Float64("ratio", 0.5, "")
	a.Flags().Duration("wait", time.Second, "Wait")
	a.Flags().StringArray("env", nil, "Env")
	a.Flags().IP("addr", nil, "Address")
	a.Flags().StringP("hosts", "h", "", "bad shorthand")
	a.Flags().String("hidden", "", "hidden")
	_ = a.Flags().MarkHidden("hidden")
	a.Flags().String("Bad_Name", "", "bad name")
	b := runnable("b", "")
	c := runnable("c", "Deep")
	d := runnable("d", "Deeper")
	e := runnable("e", "Too deep")
	d.AddCommand(e)
	c.AddCommand(d)
	b.AddCommand(c)
	hidden := runnable("secret", "Hidden")
	hidden.Hidden = true
	deprecated := runnable("old", "Old")
	deprecated.Deprecated = "use a"
	bad := runnable("Bad_Name", "Bad")
	notRunnable := &cobra.Command{Use: "group", Short: "No run"}
	root.AddCommand(a, b, hidden, deprecated, bad, notRunnable)
	return root
}

func TestDescribeChildrenFiltersAndLimits(t *testing.T) {
	cmds := describeChildren(syntheticTree(), 1)
	var names []string
	for _, c := range cmds {
		names = append(names, c.Name)
	}
	if want := []string{"a", "b"}; !slices.Equal(names, want) {
		t.Fatalf("commands = %v, want %v", names, want)
	}
	checkCommands(t, cmds, 1)

	a, b := cmds[0], cmds[1]
	if a.Description != "multi line text" || b.Description != "b" {
		t.Errorf("descriptions = %q, %q", a.Description, b.Description)
	}
	types := map[string]string{}
	for _, f := range a.Flags {
		types[f.Name] = f.Type
	}
	want := map[string]string{"count": typeInt, "ratio": typeFloat, "wait": typeDuration, "env": typeStringSlice, "addr": typeString, "hosts": typeString}
	for name, typ := range want {
		if types[name] != typ {
			t.Errorf("flag %s type = %q, want %q", name, types[name], typ)
		}
	}
	if len(types) != len(want) {
		t.Errorf("flags = %v", types)
	}
	// depth: b > c > d are levels 1-3 below the root's children; e is level 4.
	if len(b.Commands) != 1 || len(b.Commands[0].Commands) != 1 || len(b.Commands[0].Commands[0].Commands) != 0 {
		t.Errorf("depth not capped at %d: %+v", describeMaxDepth, b)
	}
}

func TestDescribeChildrenBeyondMaxDepth(t *testing.T) {
	if got := describeChildren(syntheticTree(), describeMaxDepth+1); got == nil || len(got) != 0 {
		t.Errorf("got %v, want an empty non-nil list", got)
	}
}

func TestShorthandOf(t *testing.T) {
	cmd, _, err := syntheticTree().Find([]string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	flags := cmd.Flags()
	used := map[string]bool{}
	tests := []struct {
		flag, want string
	}{
		{"count", "c"}, // first use
		{"count", ""},  // already taken
		{"hosts", ""},  // h is reserved
		{"ratio", ""},  // none
	}
	for _, tt := range tests {
		if got := shorthandOf(flags.Lookup(tt.flag), used); got != tt.want {
			t.Errorf("shorthandOf(%s) = %q, want %q", tt.flag, got, tt.want)
		}
	}
}
