package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

const (
	manifestFile = "plugin.yaml"
	versionFile  = "version.yaml"
)

var manifestLine = regexp.MustCompile(`(?m)^(name|version): *"?([^"\n]+?)"? *$`)

// fileManifest reads name and version straight from plugin.yaml.
func fileManifest(t *testing.T) (raw []byte, name, version string) {
	t.Helper()
	raw, err := os.ReadFile(manifestFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range manifestLine.FindAllSubmatch(raw, -1) {
		if string(m[1]) == manifestName {
			name = string(m[2])
		} else {
			version = string(m[2])
		}
	}
	if name == "" || version == "" {
		t.Fatalf("no name/version in %s", manifestFile)
	}
	// The version the plugin reports is version.yaml's: the build stamps
	// plugin.yaml only after it has compiled the binary.
	rawVersion, err := os.ReadFile(versionFile)
	if err != nil {
		t.Fatal(err)
	}
	if version, err = versionFromYAML(rawVersion); err != nil {
		t.Fatal(err)
	}
	return raw, name, version
}

func describe(args []string, manifest []byte) (stdout, stderr string, code int, handled bool) {
	return describeWith(args, manifest, versionYAML)
}

func describeWith(args []string, manifest, version []byte) (stdout, stderr string, code int, handled bool) {
	var out, errOut bytes.Buffer
	code, handled = describeMain(args, manifest, version, &out, &errOut)
	return out.String(), errOut.String(), code, handled
}

// TestDescribeVersionIsVersionYAMLs: a plugin.yaml that disagrees with
// version.yaml, as it does until the build stamps it, changes nothing.
func TestDescribeVersionIsVersionYAMLs(t *testing.T) {
	stdout, stderr, code, handled := describeWith([]string{describeArg}, []byte("name: x\nversion: 9.9.9\n"),
		[]byte("major: 2\nminor: 3\npatch: 4\n"))
	if !handled || code != exitOK || stderr != "" || !strings.Contains(stdout, `"version":"2.3.4"`) {
		t.Errorf("handled=%v code=%d stdout=%q stderr=%q", handled, code, stdout, stderr)
	}
}

func TestDescribeVersionYAMLErrors(t *testing.T) {
	for _, raw := range []string{"", "major: 1\nminor: 2\n", "major: x\nminor: 2\npatch: 3\n", "major: -1\nminor: 2\npatch: 3\n"} {
		stdout, stderr, code, handled := describeWith([]string{describeArg}, []byte("name: x\n"), []byte(raw))
		if !handled || code != exitFailed || stdout != "" || !strings.Contains(stderr, "version.yaml") {
			t.Errorf("%q: handled=%v code=%d stdout=%q stderr=%q", raw, handled, code, stdout, stderr)
		}
	}
}

func TestEmbeddedVersionIsVersionYAML(t *testing.T) {
	raw, err := os.ReadFile(versionFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, versionYAML) {
		t.Error("embedded version differs from version.yaml")
	}
}

type parsedDoc struct {
	Protocol string
	Name     string
	Version  string
	Commands []any
}

func checkDoc(t *testing.T, stdout string) {
	t.Helper()
	_, name, version := fileManifest(t)
	var doc parsedDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, stdout)
	}
	if doc.Protocol != describeProtocol || doc.Name != name || doc.Version != version {
		t.Errorf("got %+v, want %q %q %q", doc, describeProtocol, name, version)
	}
	if doc.Commands == nil || len(doc.Commands) != 0 || !strings.Contains(stdout, `"commands":[]`) {
		t.Errorf("commands should be an empty list: %s", stdout)
	}
}

func TestDescribeDocument(t *testing.T) {
	raw, _, _ := fileManifest(t)
	stdout, stderr, code, handled := describe([]string{describeArg}, raw)
	if !handled || code != exitOK || stderr != "" {
		t.Fatalf("handled=%v code=%d stderr=%q", handled, code, stderr)
	}
	checkDoc(t, stdout)
}

// TestDescribeProcess runs this test binary with the describe argument: init
// answers it and exits before the tests, or main's flag handling, ever start.
func TestDescribeProcess(t *testing.T) {
	cmd := exec.Command(os.Args[0], describeArg)
	cmd.Stdin = nil
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("run: %v\n%s", err, errOut.String())
	}
	checkDoc(t, out.String())
}

func TestDescribeHandling(t *testing.T) {
	raw, _, _ := fileManifest(t)
	tests := []struct {
		name        string
		args        []string
		wantHandled bool
	}{
		{"describe", []string{describeArg}, true},
		{"describe with trailing args", []string{describeArg, "x"}, true},
		{"no arguments", nil, false},
		{"flag", []string{flagPlain}, false},
		{"describe not first", []string{flagPlain, describeArg}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, _, _, handled := describe(tt.args, raw)
			if handled != tt.wantHandled || (stdout != "") != tt.wantHandled {
				t.Errorf("handled=%v stdout=%q", handled, stdout)
			}
		})
	}
}

func TestDescribeManifestErrors(t *testing.T) {
	tests := []struct {
		name, manifest string
	}{
		{"empty", ""},
		{"no name", "version: 1.0.0\n"},
		{"blank name", "name:\nversion: 1.0.0\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, code, handled := describe([]string{describeArg}, []byte(tt.manifest))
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

func TestEmbeddedManifestIsThePluginYAML(t *testing.T) {
	raw, err := os.ReadFile(manifestFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, manifestYAML) {
		t.Error("embedded manifest differs from plugin.yaml")
	}
}
