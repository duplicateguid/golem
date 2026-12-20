package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

const (
	descName    = "descplug"
	descVersion = "1.2.0"
	descCommand = "descplug"
	descDocFile = "doc.json"
)

// descDoc is a valid describe document of descplug.
func descDoc() DescribeDoc {
	return DescribeDoc{
		Protocol: DescribeProtocol, Name: descName, Version: descVersion, GolemVersion: ">=1.0.0 <2.0.0",
		Commands: []DescribedCommand{
			{Name: "up", Description: "Create it", Default: true,
				Args: &DescribedArgs{Min: 0, Max: 1, Completion: &Completion{Kind: completionDynamic}},
				Flags: []DescribedFlag{
					{Name: "wait", Shorthand: "w", Type: "bool", Description: "Wait", Default: "false"},
					{Name: "profile", Type: "string", Default: "small",
						Completion: &Completion{Kind: completionStatic, Values: []string{"small", "large"}}},
				}},
			{Name: "down", Description: "Delete it", Commands: []DescribedCommand{
				{Name: "all", Description: "Everything", Args: &DescribedArgs{Max: -1, Completion: &Completion{Kind: completionFiles}}},
			}},
		},
	}
}

func descManifest() *PluginManifest {
	return &PluginManifest{Name: descName, Version: descVersion, Describe: true}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestParseDescribe(t *testing.T) {
	cases := []struct {
		name    string
		edit    func(*DescribeDoc)
		raw     string
		wantErr string
	}{
		{name: "valid"},
		{name: "wrong protocol", edit: func(d *DescribeDoc) { d.Protocol = "x/v9" }, wantErr: "protocol"},
		{name: "another name", edit: func(d *DescribeDoc) { d.Name = "other" }, wantErr: "names itself"},
		{name: "another version", edit: func(d *DescribeDoc) { d.Version = "9.9.9" }, wantErr: "says version"},
		{name: "bad golemVersion", edit: func(d *DescribeDoc) { d.GolemVersion = "soon" }, wantErr: "golemVersion"},
		{name: "path-like command", edit: func(d *DescribeDoc) { d.Commands[0].Name = "../up" }, wantErr: "command name"},
		{name: "flag-like command", edit: func(d *DescribeDoc) { d.Commands[0].Name = "-up" }, wantErr: "command name"},
		{name: "upper-case command", edit: func(d *DescribeDoc) { d.Commands[0].Name = "Up" }, wantErr: "command name"},
		{name: "long command", edit: func(d *DescribeDoc) { d.Commands[0].Name = strings.Repeat("a", 65) }, wantErr: "command name"},
		{name: "twice", edit: func(d *DescribeDoc) { d.Commands[1].Name = "up" }, wantErr: "described twice"},
		{name: "two defaults", edit: func(d *DescribeDoc) { d.Commands[1].Default = true }, wantErr: "more than one default"},
		{name: "too deep", edit: func(d *DescribeDoc) {
			d.Commands[1].Commands[0].Commands = []DescribedCommand{{Name: "x", Commands: []DescribedCommand{{Name: "y"}}}}
		}, wantErr: "nest deeper"},
		{name: "negative min", edit: func(d *DescribeDoc) { d.Commands[0].Args.Min = -1 }, wantErr: "args min"},
		{name: "max below min", edit: func(d *DescribeDoc) { d.Commands[0].Args.Min, d.Commands[0].Args.Max = 2, 1 }, wantErr: "args min"},
		{name: "help flag", edit: func(d *DescribeDoc) { d.Commands[0].Flags[0].Name = "help" }, wantErr: "golem's own"},
		{name: "h shorthand", edit: func(d *DescribeDoc) { d.Commands[0].Flags[0].Shorthand = "h" }, wantErr: "shorthand"},
		{name: "long shorthand", edit: func(d *DescribeDoc) { d.Commands[0].Flags[0].Shorthand = "ww" }, wantErr: "shorthand"},
		{name: "symbol shorthand", edit: func(d *DescribeDoc) { d.Commands[0].Flags[0].Shorthand = "-" }, wantErr: "shorthand"},
		{name: "flag-like flag", edit: func(d *DescribeDoc) { d.Commands[0].Flags[0].Name = "--x" }, wantErr: "flag name"},
		{name: "unknown type", edit: func(d *DescribeDoc) { d.Commands[0].Flags[0].Type = "map" }, wantErr: "type"},
		{name: "duplicate flag", edit: func(d *DescribeDoc) { d.Commands[0].Flags[1].Name = "wait" }, wantErr: "described twice"},
		{name: "duplicate shorthand", edit: func(d *DescribeDoc) { d.Commands[0].Flags[1].Shorthand = "w" }, wantErr: "described twice"},
		{name: "too many flags", edit: func(d *DescribeDoc) {
			for i := range describeMaxFlags {
				d.Commands[1].Flags = append(d.Commands[1].Flags, DescribedFlag{Name: fmt.Sprintf("f%d", i), Type: "bool"})
			}
			d.Commands[1].Flags = append(d.Commands[1].Flags, DescribedFlag{Name: "last", Type: "bool"})
		}, wantErr: "flags"},
		{name: "unknown completion", edit: func(d *DescribeDoc) { d.Commands[0].Args.Completion.Kind = "shell" }, wantErr: "completion kind"},
		{name: "path-like value", edit: func(d *DescribeDoc) { d.Commands[0].Flags[1].Completion.Values[0] = "/etc/passwd" }, wantErr: "completion value"},
		{name: "flag-like value", edit: func(d *DescribeDoc) { d.Commands[0].Flags[1].Completion.Values[0] = "--force" }, wantErr: "completion value"},
		{name: "value with a tab", edit: func(d *DescribeDoc) { d.Commands[0].Flags[1].Completion.Values[0] = "a\tb" }, wantErr: "completion value"},
		{name: "too many values", edit: func(d *DescribeDoc) {
			d.Commands[0].Flags[1].Completion.Values = strings.Fields(strings.Repeat("v ", describeMaxValues+1))
		}, wantErr: "completion values"},
		{name: "too many commands", edit: func(d *DescribeDoc) {
			for i := range describeMaxNodes {
				d.Commands = append(d.Commands, DescribedCommand{Name: fmt.Sprintf("c%d", i)})
			}
		}, wantErr: "more than"},
		{name: "not json", raw: "Usage: descplug [command]\n", wantErr: "not a describe document"},
		{name: "trailing output", raw: `{"protocol":"` + DescribeProtocol + `","name":"descplug","version":"1.2.0"} more`,
			wantErr: "continues"},
		{name: "unknown keys are ignored", raw: `{"protocol":"` + DescribeProtocol +
			`","name":"descplug","version":"1.2.0","future":{"x":1},"commands":[{"name":"a","later":true}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseDescribe(caseOutput(t, tc.raw, tc.edit), descManifest())
			assertErrText(t, err, tc.wantErr)
		})
	}
}

// caseOutput is raw, or when it is "" the valid document changed by edit.
func caseOutput(t *testing.T, raw string, edit func(*DescribeDoc)) []byte {
	t.Helper()
	if raw != "" {
		return []byte(raw)
	}
	doc := descDoc()
	if edit != nil {
		edit(&doc)
	}
	return mustJSON(t, doc)
}

// assertErrText fails unless err is nil for want "", or holds want.
func assertErrText(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" && err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

func TestParseDescribe_CleansText(t *testing.T) {
	doc := descDoc()
	doc.Commands[0].Description = "Create\x1b[31m it\nnow" + strings.Repeat("x", 300)
	doc.Commands[0].Flags[0].Default = "fa\x07lse"
	doc.Commands[1].Args = &DescribedArgs{Completion: &Completion{Kind: completionNone, Values: []string{"/x"}}}
	got, err := parseDescribe(mustJSON(t, doc), descManifest())
	if err != nil {
		t.Fatal(err)
	}
	desc := got.Commands[0].Description
	if strings.ContainsAny(desc, "\x1b\n") || len([]rune(desc)) != describeMaxText || !strings.HasPrefix(desc, "Create[31m itnow") {
		t.Errorf("description = %q", desc)
	}
	if got.Commands[0].Flags[0].Default != "false" {
		t.Errorf("default = %q", got.Commands[0].Flags[0].Default)
	}
	if got.Commands[1].Args.Completion.Values != nil {
		t.Error("values kept for a kind that is not static")
	}
}

func TestCappedBuffer(t *testing.T) {
	b := &cappedBuffer{limit: 4}
	for _, s := range []string{"ab", "cde", "f"} {
		if n, err := b.Write([]byte(s)); err != nil || n != len(s) {
			t.Fatalf("Write(%q) = %d, %v", s, n, err)
		}
	}
	if b.String() != "abcd" || !b.overflow {
		t.Errorf("buffer = %q, overflow %v", b.String(), b.overflow)
	}
}

func skipWithoutShell(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("plugin scripts are POSIX shell")
	}
}

// writeDescPlugin writes descplug into dir: a manifest that opts in when
// describe is true, a script whose describe answer is body, and doc.json.
// Running the plugin any other way touches dir/ran.
func writeDescPlugin(t *testing.T, dir string, describe bool, body string, doc []byte) {
	t.Helper()
	manifest := validManifestYAML(descName, descVersion, descCommand)
	if describe {
		manifest += "describe: true\n"
	}
	script := "#!/bin/sh\nif [ \"$1\" = \"" + DescribeArg + "\" ]; then\n" + body + "\nfi\ntouch '" +
		filepath.Join(dir, "ran") + "'\n"
	files := map[string][]byte{ManifestFileName: []byte(manifest), descCommand: []byte(script), descDocFile: doc}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// answerDoc is a describe body printing doc.json, only when GOLEM_DESCRIBE
// is set.
const answerDoc = `[ "$GOLEM_DESCRIBE" = 1 ] || exit 9; cat "$GOLEM_PLUGIN_DIR/` + descDocFile + `"; exit 0`

func TestDescribe_RunsThePlugin(t *testing.T) {
	skipWithoutShell(t)
	defer swapDescribeTimeouts(t, 2*time.Second)()
	cases := []struct {
		name, body, wantErr string
	}{
		{name: "answers", body: answerDoc},
		{name: "exits non-zero", body: "echo boom >&2; exit 3", wantErr: "exit status 3"},
		{name: "hangs", body: "exec sleep 30", wantErr: "no answer within"},
		{name: "prints too much", body: `head -c 2000000 /dev/zero; exit 0`, wantErr: "output over"},
		{name: "prints garbage", body: "echo 'Usage: descplug'; exit 0", wantErr: "not a describe document"},
		{name: "reads stdin", body: "cat; exit 0", wantErr: "not a describe document"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "hangs" {
				defer swapDescribeTimeouts(t, 200*time.Millisecond)()
			}
			dir := t.TempDir()
			writeDescPlugin(t, dir, true, tc.body, mustJSON(t, descDoc()))
			dp := &DiscoveredPlugin{Manifest: descManifest(), Dir: dir, BinaryPath: filepath.Join(dir, descCommand)}
			start := time.Now()
			doc, err := Describe(dp)
			if time.Since(start) > 5*time.Second {
				t.Errorf("describe took %s", time.Since(start))
			}
			assertDescribed(t, doc, err, tc.wantErr)
		})
	}
}

// assertDescribed checks a Describe result: the two commands of descDoc, or
// an ErrDescribe holding wantErr.
func assertDescribed(t *testing.T, doc *DescribeDoc, err error, wantErr string) {
	t.Helper()
	assertErrText(t, err, wantErr)
	if err != nil && !errors.Is(err, ErrDescribe) {
		t.Errorf("err = %v, want ErrDescribe", err)
	}
	if err == nil && len(doc.Commands) != 2 {
		t.Errorf("Describe = %+v", doc)
	}
}

func swapDescribeTimeouts(t *testing.T, d time.Duration) func() {
	t.Helper()
	timeout, delay := describeTimeout, describeWaitDelay
	describeTimeout, describeWaitDelay = d, 100*time.Millisecond
	return func() { describeTimeout, describeWaitDelay = timeout, delay }
}

func captureDescribeWarnings(t *testing.T) *[]string {
	t.Helper()
	var got []string
	orig := describeWarn
	describeWarn = func(msg string) { got = append(got, msg) }
	t.Cleanup(func() { describeWarn = orig })
	return &got
}

func installDescPlugin(t *testing.T, describe bool, body string, doc []byte) (pluginDir, src string) {
	t.Helper()
	src, pluginDir = t.TempDir(), t.TempDir()
	writeDescPlugin(t, src, describe, body, doc)
	stubRunShell(t, func(string, string) error { return nil })
	if _, err := Install(src, pluginDir, InstallOpts{}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	return pluginDir, src
}

func describeStatus(t *testing.T, pluginDir string) string {
	t.Helper()
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.State()
	if err != nil {
		t.Fatal(err)
	}
	return st.Plugin(descName).Versions[descVersion].Describe
}

func discoverDesc(t *testing.T, pluginDir string) *DiscoveredPlugin {
	t.Helper()
	plugins, err := Discover(pluginDir)
	if err != nil || len(plugins) != 1 {
		t.Fatalf("Discover = %v, %v", plugins, err)
	}
	return plugins[0]
}

func TestInstall_Describes(t *testing.T) {
	skipWithoutShell(t)
	warnings := captureDescribeWarnings(t)
	pluginDir, src := installDescPlugin(t, true, answerDoc, mustJSON(t, descDoc()))

	if got := describeStatus(t, pluginDir); got != store.DescribeOK {
		t.Fatalf("describe status = %q, want ok; warnings %q", got, *warnings)
	}
	if _, err := os.Stat(filepath.Join(src, "ran")); err == nil {
		t.Error("the plugin ran without the describe argument")
	}
	dp := discoverDesc(t, pluginDir)
	if dp.Described == nil || dp.Described.Commands[0].Name != "up" {
		t.Fatalf("Described = %+v", dp.Described)
	}

	root := &cobra.Command{Use: "gol"}
	root.PersistentFlags().BoolP("verbose", "v", false, "")
	root.PersistentFlags().BoolP("quiet", "q", false, "")
	Register(root, []*DiscoveredPlugin{dp}, func() ExecutionEnv { return ExecutionEnv{} })
	up, _, err := root.Find([]string{descName, "up"})
	if err != nil || up.Name() != "up" || !up.DisableFlagParsing {
		t.Fatalf("Find(up) = %v, %v", up, err)
	}
	var help bytes.Buffer
	up.SetOut(&help)
	if err := up.Help(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"-w, --wait", "--profile string", `(default "small")`} {
		if !strings.Contains(help.String(), want) {
			t.Errorf("help lacks %q:\n%s", want, help.String())
		}
	}
	if all, _, err := root.Find([]string{descName, "down", "all"}); err != nil || all.Name() != "all" {
		t.Errorf("Find(down all) = %v, %v", all, err)
	}
	if len(*warnings) != 0 {
		t.Errorf("warnings = %q", *warnings)
	}
}

func TestInstall_DescribeFailsToTheManifest(t *testing.T) {
	skipWithoutShell(t)
	bad := descDoc()
	bad.Version = "6.6.6"
	cases := []struct{ name, body string }{
		{name: "garbage", body: "echo nope; exit 0"},
		{name: "crash", body: "kill -SEGV $$"},
		{name: "version mismatch", body: answerDoc},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			warnings := captureDescribeWarnings(t)
			pluginDir, _ := installDescPlugin(t, true, tc.body, mustJSON(t, bad))
			if got := describeStatus(t, pluginDir); got != store.DescribeFailed {
				t.Errorf("describe status = %q, want failed", got)
			}
			if len(*warnings) != 1 || !strings.Contains((*warnings)[0], "descplug 1.2.0 did not describe itself") ||
				!strings.Contains((*warnings)[0], "using its manifest") {
				t.Errorf("warnings = %q", *warnings)
			}
			if discoverDesc(t, pluginDir).Described != nil {
				t.Error("a failed describe is used")
			}
		})
	}
}

func TestInstall_NoOptInIsNeverAsked(t *testing.T) {
	skipWithoutShell(t)
	pluginDir, src := installDescPlugin(t, false, "touch '"+filepath.Join(t.TempDir(), "asked")+"'; exit 0", nil)
	if got := describeStatus(t, pluginDir); got != store.DescribeStatic {
		t.Errorf("describe status = %q, want static", got)
	}
	if _, err := os.Stat(filepath.Join(src, "ran")); err == nil {
		t.Error("a plugin that did not opt in was run")
	}
}

func TestDescribePlaced_SkipsWorkspaceOnly(t *testing.T) {
	skipWithoutShell(t)
	pluginDir, _ := installDescPlugin(t, false, answerDoc, mustJSON(t, descDoc()))
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		t.Fatal(err)
	}
	vdir := s.VersionDir(descName, descVersion)
	manifest := validManifestYAML(descName, descVersion, descCommand) + "describe: true\n"
	if err := os.WriteFile(filepath.Join(vdir, ManifestFileName), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(st *store.State) error {
		st.Plugin(descName).WorkspaceOnly = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	describePlaced(pluginDir, descName, descVersion)
	if got := describeStatus(t, pluginDir); got != store.DescribeStatic {
		t.Errorf("a workspace-only plugin was described: status %q", got)
	}
	if err := s.Update(func(st *store.State) error {
		st.Plugin(descName).WorkspaceOnly = false
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	describePlaced(pluginDir, descName, descVersion)
	if got := describeStatus(t, pluginDir); got != store.DescribeOK {
		t.Errorf("status = %q after the mark is cleared, want ok", got)
	}
	describePlaced(pluginDir, descName, "9.9.9") // not in the store: nothing happens
}

func TestLoadDescribed_NeverTrustsAnotherBinary(t *testing.T) {
	skipWithoutShell(t)
	pluginDir, _ := installDescPlugin(t, true, answerDoc, mustJSON(t, descDoc()))
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(s.VersionDir(descName, descVersion), descCommand)
	m := descManifest()
	if LoadDescribed(s, descName, descVersion, binary, m) == nil {
		t.Fatal("the cache is not read")
	}
	if LoadDescribed(s, descName, "1.3.0", binary, m) != nil {
		t.Error("the cache is read for another version")
	}
	other := *m
	other.Version = "1.3.0"
	if LoadDescribed(s, descName, descVersion, binary, &other) != nil {
		t.Error("the cache is read for another manifest")
	}
	// Same size and time, other bytes: trusted by the fast path. Other size:
	// hashed again and refused.
	if err := os.WriteFile(binary, []byte("#!/bin/sh\necho changed\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if LoadDescribed(s, descName, descVersion, binary, m) != nil {
		t.Error("the cache is read for changed bytes")
	}
	if LoadDescribed(s, descName, descVersion, filepath.Join(t.TempDir(), "gone"), m) != nil {
		t.Error("the cache is read for a missing binary")
	}
	path, _ := s.DescribePath(descName, descVersion)
	for _, junk := range []string{"{", `{"schema":2}`, strings.Repeat(" ", 2*describeMaxBytes+1)} {
		if err := os.WriteFile(path, []byte(junk), 0o644); err != nil {
			t.Fatal(err)
		}
		if LoadDescribed(s, descName, descVersion, binary, m) != nil {
			t.Errorf("a cache of %d bytes is read", len(junk))
		}
	}
}

func TestDescribedRegistration_LeavesTakenFlagsOut(t *testing.T) {
	doc := descDoc()
	doc.Commands[0].Flags = append(doc.Commands[0].Flags,
		DescribedFlag{Name: "quiet", Type: "bool"},
		DescribedFlag{Name: "loud", Shorthand: "q", Type: "bool"})
	dp := &DiscoveredPlugin{Manifest: descManifest(), Described: &doc, Dir: t.TempDir(), BinaryPath: "/nonexistent"}
	root := &cobra.Command{Use: "gol"}
	root.PersistentFlags().BoolP("quiet", "q", false, "")
	Register(root, []*DiscoveredPlugin{dp}, func() ExecutionEnv { return ExecutionEnv{} })
	up, _, _ := root.Find([]string{descName, "up"})
	if f := up.Flags().Lookup("loud"); f == nil || f.Shorthand != "" {
		t.Errorf("loud = %+v, want it without the taken shorthand", f)
	}
	if f := up.LocalNonPersistentFlags().Lookup("quiet"); f != nil {
		t.Error("an inherited flag was redefined")
	}
	_ = up.InheritedFlags() // merging the flag sets must not panic
}

func TestDescribedCommands_Run(t *testing.T) {
	doc := descDoc()
	dp := &DiscoveredPlugin{Manifest: descManifest(), Described: &doc, Dir: t.TempDir(), BinaryPath: "/bin/plugin"}
	var ran [][]string
	orig := execCommandFn
	execCommandFn = func(_ string, args, _ []string) error { ran = append(ran, args); return nil }
	t.Cleanup(func() { execCommandFn = orig })

	cases := []struct {
		args []string
		want string
	}{
		{args: []string{descName}, want: "up"},
		{args: []string{descName, "--wait"}, want: "up --wait"},
		{args: []string{descName, "up", "x", "--profile", "large"}, want: "up x --profile large"},
		{args: []string{descName, "down", "all", "a"}, want: "down all a"},
		{args: []string{descName, "down", "z"}, want: "down z"},
	}
	for _, tc := range cases {
		root := &cobra.Command{Use: "gol"}
		Register(root, []*DiscoveredPlugin{dp}, func() ExecutionEnv { return ExecutionEnv{} })
		root.SetArgs(tc.args)
		ran = nil
		if err := root.Execute(); err != nil {
			t.Errorf("%q: %v", tc.args, err)
			continue
		}
		if len(ran) != 1 || strings.Join(ran[0], " ") != tc.want {
			t.Errorf("%q ran %q, want %q", tc.args, ran, tc.want)
		}
	}
}

func TestDescribedCommands_GroupsHelpAndUnknown(t *testing.T) {
	doc := DescribeDoc{Protocol: DescribeProtocol, Name: descName, Version: descVersion, Commands: []DescribedCommand{
		{Name: "net", Commands: []DescribedCommand{{Name: "show", Default: true}, {Name: "set"}}},
		{Name: "ping"},
	}}
	dp := &DiscoveredPlugin{Manifest: descManifest(), Described: &doc, Dir: t.TempDir(), BinaryPath: "/bin/plugin"}
	var ran [][]string
	orig := execCommandFn
	execCommandFn = func(_ string, args, _ []string) error { ran = append(ran, args); return nil }
	t.Cleanup(func() { execCommandFn = orig })

	cases := []struct {
		args    []string
		want    string
		wantErr bool
	}{
		{args: []string{descName}},
		{args: []string{descName, "net"}, want: "net show"},
		{args: []string{descName, "net", "--all"}, want: "net show --all"},
		{args: []string{descName, "net", "bogus"}, wantErr: true},
		{args: []string{descName, "ping", "--help"}},
		{args: []string{descName, "ping", "-c", "1"}, want: "ping -c 1"},
	}
	for _, tc := range cases {
		root := &cobra.Command{Use: "gol", SilenceErrors: true, SilenceUsage: true}
		root.SetOut(&bytes.Buffer{})
		Register(root, []*DiscoveredPlugin{dp}, func() ExecutionEnv { return ExecutionEnv{} })
		root.SetArgs(tc.args)
		ran = nil
		err := root.Execute()
		if (err != nil) != tc.wantErr {
			t.Errorf("%q: err = %v, want error %v", tc.args, err, tc.wantErr)
		}
		got := ""
		if len(ran) == 1 {
			got = strings.Join(ran[0], " ")
		}
		if got != tc.want {
			t.Errorf("%q ran %q, want %q", tc.args, ran, tc.want)
		}
	}
}

func TestDescribedValue(t *testing.T) {
	v := &describedValue{typ: "int", val: "1"}
	if err := v.Set("2"); err != nil || v.String() != "2" || v.Type() != "int" {
		t.Errorf("value = %+v", v)
	}
}

func TestDescribedCompletion(t *testing.T) {
	doc := descDoc()
	dp := &DiscoveredPlugin{Manifest: descManifest(), Described: &doc, Dir: t.TempDir(), BinaryPath: "/bin/plugin"}
	var argv []string
	orig := runPluginCompletionFn
	runPluginCompletionFn = func(_, _ string, a, _ []string) ([]byte, error) {
		argv = a
		return []byte("alpha\tFirst \x1b[1mone\nbeta\n:4\n"), nil
	}
	t.Cleanup(func() { runPluginCompletionFn = orig })

	root := &cobra.Command{Use: "gol"}
	Register(root, []*DiscoveredPlugin{dp}, func() ExecutionEnv { return ExecutionEnv{} })
	up, _, _ := root.Find([]string{descName, "up"})
	got, directive := up.ValidArgsFunction(up, []string{"a"}, "b")
	if strings.Join(argv, " ") != "__complete up a b" {
		t.Errorf("argv = %q", argv)
	}
	if len(got) != 2 || got[0] != "alpha\tFirst [1mone" || directive != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("completion = %q, %d", got, directive)
	}

	dp.LockErr = errors.New("locked")
	if got, _ := up.ValidArgsFunction(up, nil, ""); got != nil {
		t.Errorf("a plugin that cannot run completed: %q", got)
	}
	dp.LockErr = nil
	runPluginCompletionFn = func(string, string, []string, []string) ([]byte, error) { return nil, errors.New("boom") }
	if got, d := up.ValidArgsFunction(up, nil, ""); got != nil || d != cobra.ShellCompDirectiveNoFileComp {
		t.Errorf("a failed completion = %q, %d", got, d)
	}
}

func TestCompletionFor(t *testing.T) {
	cases := []struct {
		kind string
		want cobra.ShellCompDirective
	}{
		{completionNone, cobra.ShellCompDirectiveNoFileComp},
		{completionFiles, cobra.ShellCompDirectiveDefault},
		{completionDirs, cobra.ShellCompDirectiveFilterDirs},
		{completionStatic, cobra.ShellCompDirectiveNoFileComp},
	}
	for _, tc := range cases {
		fn := completionFor(&Completion{Kind: tc.kind, Values: []string{"a"}}, nil, nil, "", nil)
		if _, d := fn(nil, nil, ""); d != tc.want {
			t.Errorf("%s: directive %d, want %d", tc.kind, d, tc.want)
		}
	}
	if completionFor(nil, nil, nil, "", nil) != nil {
		t.Error("no completion gave a function")
	}
}

func TestParseCompletion(t *testing.T) {
	got, d := parseCompletion([]byte("a\nb"))
	if len(got) != 2 || d != cobra.ShellCompDirectiveDefault {
		t.Errorf("no directive: %q, %d", got, d)
	}
	for _, bad := range []string{":x\n", ":64\n", ":-1\n", ":99999999999999999999\n"} {
		got, d = parseCompletion([]byte(bad))
		if len(got) != 0 || d != cobra.ShellCompDirectiveNoFileComp {
			t.Errorf("bad directive %q: %q, %d", bad, got, d)
		}
	}
	if _, d = parseCompletion([]byte("a\n:63\n")); d != cobra.ShellCompDirective(63) {
		t.Errorf("largest directive = %d", d)
	}
	got, _ = parseCompletion([]byte(strings.Repeat("v\n", completionMaxLines+5) + ":0\n"))
	if len(got) != completionMaxLines {
		t.Errorf("kept %d lines", len(got))
	}
}

func TestDynamicFlagCompletion(t *testing.T) {
	doc := descDoc()
	doc.Commands[0].Flags[1].Completion = &Completion{Kind: completionDynamic}
	dp := &DiscoveredPlugin{Manifest: descManifest(), Described: &doc, Dir: t.TempDir(), BinaryPath: "/bin/plugin"}
	var argv []string
	orig := runPluginCompletionFn
	runPluginCompletionFn = func(_, _ string, a, _ []string) ([]byte, error) { argv = a; return []byte("x\n:4\n"), nil }
	t.Cleanup(func() { runPluginCompletionFn = orig })
	root := &cobra.Command{Use: "gol"}
	Register(root, []*DiscoveredPlugin{dp}, func() ExecutionEnv { return ExecutionEnv{} })
	root.SetArgs([]string{cobra.ShellCompRequestCmd, descName, "up", "--profile", ""})
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&bytes.Buffer{})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if strings.Join(argv, " ") != "__complete up --profile " || !strings.Contains(out.String(), "x") {
		t.Errorf("argv = %q, output %q", argv, out.String())
	}
}
