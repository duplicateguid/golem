package eject

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/generators"
)

// TestRunCIEject_ExpandsThinToFat drives `eject ci` end to end through the
// command wiring: it renders the fat orchestration from the detected repo,
// overwrites the thin wrapper on disk, and reports the expansion. A second run
// is an idempotent no-op.
func TestRunCIEject_ExpandsThinToFat(t *testing.T) {
	root := t.TempDir()
	// A detected project so the fat render includes the build/publish jobs.
	if err := os.MkdirAll(filepath.Join(root, "projects", "api"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Seed a thin-ish ci.yaml to be overwritten (kept marker so it is "owned").
	wf := filepath.Join(root, ".github", "workflows")
	if err := os.MkdirAll(wf, 0o755); err != nil {
		t.Fatal(err)
	}
	thin := "# golem:keep ci-schema=2 — golem will not overwrite this file\nname: ci (golem)\njobs:\n  ci:\n    uses: x\n"
	if err := os.WriteFile(filepath.Join(wf, "ci.yaml"), []byte(thin), 0o644); err != nil {
		t.Fatal(err)
	}

	prevWd := getwdFn
	getwdFn = func() (string, error) { return root, nil }
	t.Cleanup(func() { getwdFn = prevWd })

	cmd := newCIEjectCmd(testDeps())
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--yes"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("eject ci returned error: %v", err)
	}

	abs := filepath.Join(wf, "ci.yaml")
	got, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("read ci.yaml: %v", err)
	}
	body := string(got)
	// The thin wrapper was replaced by the fat inline orchestration.
	for _, want := range []string{"set_version:", "build_projects:", "publish_release:", "golem-version@" + generators.ReusableCIRef} {
		if !strings.Contains(body, want) {
			t.Errorf("ejected ci.yaml missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "uses: x") {
		t.Error("thin wrapper content was not overwritten")
	}
	if !generators.IsOwned(generators.OwnershipTarget{
		Root: root,
		Path: ".github/workflows/ci.yaml",
		Kind: generators.KindWorkflow,
	}) {
		t.Error("ejected fat ci.yaml is not owned (keep marker missing)")
	}
	if !strings.Contains(out.String(), "inline CI orchestration") {
		t.Errorf("output = %q, want an expansion summary", out.String())
	}

	// Second run is an idempotent no-op.
	out.Reset()
	cmd2 := newCIEjectCmd(testDeps())
	cmd2.SetOut(&out)
	cmd2.SetArgs([]string{"--yes"})
	if err := cmd2.Execute(); err != nil {
		t.Fatalf("second eject ci returned error: %v", err)
	}
	if !strings.Contains(out.String(), "already holds") {
		t.Errorf("second run output = %q, want an idempotent notice", out.String())
	}
}

// TestRunCIEject_RegisteredUnderEject asserts `ci` is wired into the eject tree.
func TestRunCIEject_RegisteredUnderEject(t *testing.T) {
	cmd := NewEjectCmd(testDeps())
	var found bool
	for _, c := range cmd.Commands() {
		if c.Name() == "ci" {
			found = true
			break
		}
	}
	if !found {
		t.Error("`eject ci` subcommand is not registered under `eject`")
	}
}
