package globalcfg

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

func testPaths(t *testing.T) Paths {
	t.Helper()
	root := t.TempDir()
	env := map[string]string{EnvXDGConfigHome: filepath.Join(root, "xdg")}
	p, err := ResolvePaths(func(k string) string { return env[k] }, filepath.Join(root, "home"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		out[e.Name()] = readFile(t, filepath.Join(dir, e.Name()))
	}
	return out
}

func TestApplyExistingConfigTwice(t *testing.T) {
	p := testPaths(t)
	writeFile(t, p.GlobalConfig, string(readTestdata(t, fixture)), 0o600)

	r, err := Apply(p, fixtureTools(), fixtureProbes(), std, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Config.Wrote || r.Config.Backup != p.GlobalConfig+backupSuffix {
		t.Errorf("config: %+v", r.Config)
	}
	assertFile(t, r.Config.Backup, string(readTestdata(t, fixture)), 0o600)
	assertFile(t, p.GlobalConfig, string(readTestdata(t, "user-aqua.merged.yaml")), 0o600)
	if !r.PolicyFile.Wrote || r.PolicyFile.Existed || !r.RegistryFile.Wrote {
		t.Errorf("policy %+v registry %+v", r.PolicyFile, r.RegistryFile)
	}
	if !strings.Contains(readFile(t, p.Policy), "  - registry: local-tools\n") {
		t.Errorf("policy does not carry user registries:\n%s", readFile(t, p.Policy))
	}
	if readFile(t, p.Registry) != string(manifest.Files()[manifest.RegistryFile]) {
		t.Error("registry file is not the embedded registry")
	}

	assertIdempotent(t, p)
}

// assertIdempotent re-runs Apply and requires no write, no backup and
// byte-identical files.
func assertIdempotent(t *testing.T, p Paths) {
	t.Helper()
	before := snapshot(t, filepath.Dir(p.GlobalConfig))
	r, err := Apply(p, fixtureTools(), fixtureProbes(), std, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []FileResult{r.Config, r.PolicyFile, r.RegistryFile} {
		if f.Wrote || f.Changed || f.Backup != "" || !f.Existed {
			t.Errorf("second run touched %+v", f)
		}
	}
	if after := snapshot(t, filepath.Dir(p.GlobalConfig)); !maps.Equal(after, before) {
		t.Errorf("second run changed the directory: %v", after)
	}
}

func TestApplyCreatesMissingFiles(t *testing.T) {
	p := testPaths(t)
	tools := []Tool{{Name: ghName, Version: "v2.65.0", Min: "2.0.0", Installable: true}}
	r, err := Apply(p, tools, nil, std, Options{RegistryData: []byte("packages: []\n")})
	if err != nil {
		t.Fatal(err)
	}
	want := "# " + strings.ReplaceAll(configHeader, "\n", "\n# ") + "\n" +
		"registries:\n  - type: standard\n    ref: v4.583.0\n" + policyGolem + "packages:\n  - name: cli/cli@v2.65.0\n"
	want = strings.ReplaceAll(want, "# \n", "\n")
	if got := readFile(t, p.GlobalConfig); got != want {
		t.Errorf("config:\n%s\nwant:\n%s", got, want)
	}
	for _, f := range []FileResult{r.Config, r.PolicyFile, r.RegistryFile} {
		if !f.Wrote || f.Existed || f.Backup != "" {
			t.Errorf("%+v", f)
		}
		if fi, err := os.Stat(f.Path); err != nil || fi.Mode().Perm() != 0o644 {
			t.Errorf("%s mode: %v", f.Path, err)
		}
	}
	if readFile(t, p.Registry) != "packages: []\n" {
		t.Error("registry override not written")
	}
}

func TestApplyRewritesRegistryFile(t *testing.T) {
	p := testPaths(t)
	writeFile(t, p.Registry, "stale\n", 0o644)
	r, err := Apply(p, nil, nil, std, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !r.RegistryFile.Wrote || r.RegistryFile.Backup != p.Registry+".bak" {
		t.Errorf("%+v", r.RegistryFile)
	}
}

func TestApplyPolicyFromEnvIsMergedInPlace(t *testing.T) {
	p := testPaths(t)
	p.Policy = filepath.Join(filepath.Dir(p.GlobalConfig), "elsewhere", "policy.yaml")
	writeFile(t, p.Policy, userPolicy, 0o640)
	r, err := Apply(p, nil, nil, std, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !r.PolicyFile.Wrote || r.PolicyFile.Backup != p.Policy+".bak" {
		t.Errorf("%+v", r.PolicyFile)
	}
	if got := readFile(t, p.Policy); !strings.HasPrefix(got, "# my policy\n") || !strings.Contains(got, "path: ../"+RegistryFile+"\n") {
		t.Errorf("policy:\n%s", got)
	}
}

func TestPlanWritesNothing(t *testing.T) {
	p := testPaths(t)
	writeFile(t, p.GlobalConfig, string(readTestdata(t, fixture)), 0o644)
	r, err := Plan(p, fixtureTools(), fixtureProbes(), std)
	if err != nil {
		t.Fatal(err)
	}
	if !r.DryRun || !r.Config.Changed || r.Config.Wrote || !r.PolicyFile.Changed || r.PolicyFile.Wrote {
		t.Errorf("%+v", r)
	}
	if got := snapshot(t, filepath.Dir(p.GlobalConfig)); len(got) != 1 {
		t.Errorf("dry run wrote files: %v", got)
	}
}

func TestApplyErrorsWriteNothing(t *testing.T) {
	conflict := "registries:\n  - name: golem\n    type: local\n    path: x.yaml\n"
	tests := []struct {
		name       string
		config     string
		policy     string
		isConflict bool
	}{
		{"config golem conflict", conflict, "", true},
		{"policy golem conflict", "packages: []\n", conflict, true},
		{"config not a mapping", "- a\n", "", false},
		{"policy not yaml", "packages: []\n", "a: [\n", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := testPaths(t)
			writeFile(t, p.GlobalConfig, tc.config, 0o644)
			if tc.policy != "" {
				writeFile(t, p.Policy, tc.policy, 0o644)
			}
			before := snapshot(t, filepath.Dir(p.GlobalConfig))
			_, err := Apply(p, fixtureTools(), nil, std, Options{})
			if err == nil {
				t.Fatal("want error")
			}
			var c *RegistryConflictError
			if errors.As(err, &c) != tc.isConflict {
				t.Errorf("conflict mismatch: %v", err)
			}
			after := snapshot(t, filepath.Dir(p.GlobalConfig))
			if len(after) != len(before) {
				t.Errorf("files written: %v", after)
			}
		})
	}
}

func TestApplyBadInputs(t *testing.T) {
	p := testPaths(t)
	if _, err := Apply(p, nil, nil, StandardRegistry{Ref: "main"}, Options{}); err == nil {
		t.Error("bad ref: want error")
	}
	dirAsConfig := testPaths(t)
	if err := os.MkdirAll(dirAsConfig.GlobalConfig, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(dirAsConfig, nil, nil, std, Options{}); err == nil {
		t.Error("config is a directory: want error")
	}
	dirAsPolicy := testPaths(t)
	if err := os.MkdirAll(dirAsPolicy.Policy, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(dirAsPolicy, nil, nil, std, Options{}); err == nil {
		t.Error("policy is a directory: want error")
	}
	dirAsRegistry := testPaths(t)
	if err := os.MkdirAll(dirAsRegistry.Registry, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(dirAsRegistry, nil, nil, std, Options{}); err == nil {
		t.Error("registry is a directory: want error")
	}
}

// sameDirPaths places config, policy and registry in one fresh directory.
func sameDirPaths(t *testing.T) Paths {
	t.Helper()
	dir := t.TempDir()
	return Paths{
		GlobalConfig: filepath.Join(dir, GlobalConfigFile),
		Policy:       filepath.Join(dir, PolicyFile),
		Registry:     filepath.Join(dir, RegistryFile),
	}
}
