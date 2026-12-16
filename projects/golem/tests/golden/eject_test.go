//go:build golden && linux

package golden

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// TestEjectCIGolden locks in the `gol eject ci` output (F7 / T4): the
// full inline six-job orchestration, byte-for-byte. The fixture exercises every
// leaf job (projects + charts + containers), and the golden captures the
// per-job permissions blocks and the orion-actions `golem-version@v2` pin.
// A drift here should read as exactly those two things versus the
// pre-thin fat ci.yaml — nothing else.
func TestEjectCIGolden(t *testing.T) {
	t.Parallel()
	fixture := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{"projects/api", "charts/my-chart", "containers/runner"},
		files: map[string]string{
			"projects/api/go.mod":          goGoMod,
			"charts/my-chart/Chart.yaml":   "apiVersion: v2\nname: my-chart\nversion: 1.0.0\n",
			"containers/runner/Dockerfile": "FROM scratch\n",
		},
	}
	dir := fixture.scaffold(t)

	_, exitCode := runGolemWithStubs(t, dir, nil, "eject", "ci", "--yes")
	if exitCode != 0 {
		t.Fatalf("gol eject ci exited with %d", exitCode)
	}

	file := ".github/workflows/ci.yaml"
	got := normalizeGolden(readFileBytes(t, filepath.Join(dir, file)))
	golden := filepath.Join("testdata", "eject-ci", file)
	if *update {
		writeGolden(t, golden, got)
		return
	}
	want := normalizeGolden(readFileBytes(t, golden))
	if !bytes.Equal(got, want) {
		t.Errorf("%s drifted from golden:\n%s", file, diffText(want, got))
	}
}

// TestEjectCIIsNotMigratedByUpdate is the end-to-end regression test: an
// ejected fat ci.yaml has the same shape as a older fat file, and before the
// fix `gol update workspace --yes` accepted the fat→thin migration and
// rewrote it back to the thin wrapper, undoing `gol eject ci`. The ejected
// file is user-owned, so update must leave it byte-for-byte alone and must not
// offer the migration.
func TestEjectCIIsNotMigratedByUpdate(t *testing.T) {
	t.Parallel()
	fixture := repoFixture{
		versionYAML: "major: 1\nminor: 0\npatch: 0\n",
		dirs:        []string{"projects/api", "containers/runner"},
		files: map[string]string{
			"projects/api/go.mod":          goGoMod,
			"containers/runner/Dockerfile": "FROM scratch\n",
		},
	}
	dir := fixture.scaffold(t)

	if out, exitCode := runGolemWithStubs(t, dir, nil, "eject", "ci", "--yes"); exitCode != 0 {
		t.Fatalf("gol eject ci exited with %d:\n%s", exitCode, out)
	}
	ciPath := filepath.Join(dir, ".github", "workflows", "ci.yaml")
	ejected := readFileBytes(t, ciPath)

	out, exitCode := runGolemWithStubs(t, dir, nil, "update", "workspace", "--yes")
	if exitCode != 0 {
		t.Fatalf("gol update workspace exited with %d:\n%s", exitCode, out)
	}
	if strings.Contains(out, "single-entry CI") {
		t.Errorf("update offered the fat→thin migration for an ejected ci.yaml:\n%s", out)
	}
	if got := readFileBytes(t, ciPath); !bytes.Equal(got, ejected) {
		t.Errorf("update rewrote the ejected ci.yaml:\n%s", diffText(ejected, got))
	}
}
