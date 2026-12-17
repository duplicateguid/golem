package globalcfg

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files")

const (
	stdRef       = "v4.583.0"
	taskName     = "go-task/task"
	jqName       = "jqlang/jq"
	helmName     = "helm/helm"
	ghName       = "cli/cli"
	syftName     = "anchore/syft"
	grypeName    = "anchore/grype"
	dockerName   = "docker/cli"
	privtoolName = "privtool"
	fixture      = "user-aqua.yaml"
)

var std = StandardRegistry{Ref: stdRef}

// fixtureTools is the tool list the golden fixture is merged with.
func fixtureTools() []Tool {
	return []Tool{
		{Name: taskName, Version: "v3.54.0", Min: "3.50.0", Installable: true},
		{Name: jqName, Version: "jq-1.8.2", Min: "1.7.0", Installable: true},
		{Name: helmName, Version: "v4.3.1", Min: "3.16.3", Installable: true},
		{Name: ghName, Version: "v2.65.0", Min: "2.0.0", Installable: true},
		{Name: syftName, Version: "v1.57.0", Min: "1.0.0", Installable: true},
		{Name: grypeName, Version: "v0.121.2", Min: "0.100.0", Installable: true},
		{Name: dockerName, Version: "v27.5.1", Min: "24.0.0"},
		{Name: privtoolName, Version: "v1.0.0", Registry: RegistryLocal, Installable: true},
	}
}

func fixtureProbes() map[string]Probe {
	return map[string]Probe{
		ghName:    {Versions: []string{"2.70.0"}},
		grypeName: {Versions: []string{"0.50.0", "0.60.0"}},
		taskName:  {Versions: []string{"3.60.0"}},
	}
}

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// golden compares got with testdata/name, rewriting it under -update.
func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := readTestdata(t, name)
	if string(got) != string(want) {
		t.Fatalf("%s mismatch:\n--- got\n%s\n--- want\n%s", name, got, want)
	}
}

func mustParse(t *testing.T, s string) *Document {
	t.Helper()
	d, err := ParseDocument([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func mustBytes(t *testing.T, d *Document) string {
	t.Helper()
	b, err := d.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func actions(cs []Change) []Action {
	out := make([]Action, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Action)
	}
	return out
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// assertContainsAll fails for each of want missing from s.
func assertContainsAll(t *testing.T, s string, want []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(s, w) {
			t.Errorf("missing %q in:\n%s", w, s)
		}
	}
}

// assertLinesAbsent fails for each of lines present in s as a whole line end.
func assertLinesAbsent(t *testing.T, s string, lines []string) {
	t.Helper()
	for _, w := range lines {
		if strings.Contains(s, w+"\n") {
			t.Errorf("unexpected %q in:\n%s", w, s)
		}
	}
}
