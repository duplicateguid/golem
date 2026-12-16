package builder

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/log"
)

// The manifest is a file in a directory the user names and can write. It is
// input, so the tests below treat it as hostile input rather than as golem's
// own bookkeeping.

// TestOwnedArtifactNames_ManifestCannotEscapeTheDirectory covers manifest
// entries that would address something outside the artifact directory.
func TestOwnedArtifactNames_ManifestCannotEscapeTheDirectory(t *testing.T) {
	sep := string(filepath.Separator)
	hostile := []string{
		"",
		".",
		"..",
		".." + sep,
		".." + sep + "..",
		".." + sep + ".." + sep + "etc",
		sep,
		sep + "etc",
		sep + "home" + sep + "someone",
		"sub" + sep + "app",
		"a/b",
		artifactManifestName,
	}

	for _, entry := range hostile {
		t.Run(entry, func(t *testing.T) {
			if got := ownedArtifactNames(nil, []string{entry}); len(got) != 0 {
				t.Errorf("ownedArtifactNames(nil, [%q]) = %v, want it dropped", entry, got)
			}
			if got := ownedArtifactNames([]string{entry}, nil); len(got) != 0 {
				t.Errorf("ownedArtifactNames([%q], nil) = %v, want it dropped", entry, got)
			}
		})
	}
}

// TestCleanOwnedArtifacts_HostileManifestLeavesNeighboursAlone is the
// behavioural half: a manifest naming paths outside the artifact directory must
// not reach them.
func TestCleanOwnedArtifacts_HostileManifestLeavesNeighboursAlone(t *testing.T) {
	base := t.TempDir()
	neighbour := filepath.Join(base, "neighbour")
	writeFixtureFile(t, filepath.Join(neighbour, "important.txt"), "irreplaceable")

	dir := filepath.Join(base, "out")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}

	sep := string(filepath.Separator)
	hostile := []string{
		".." + sep + "neighbour",
		neighbour,
		"..",
		filepath.Join(base, "neighbour", "important.txt"),
	}
	if err := writeArtifactManifest(dir, hostile); err != nil {
		t.Fatalf("setup: %v", err)
	}
	// writeArtifactManifest sanitises on the way in, so also plant a manifest
	// written by something other than golem.
	raw := `{"version":1,"entries":["../neighbour","..","/etc"]}`
	if err := os.WriteFile(filepath.Join(dir, artifactManifestName), []byte(raw), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}

	if err := cleanOwnedArtifacts(dir, nil, ""); err != nil {
		t.Fatalf("cleanOwnedArtifacts() error = %v", err)
	}

	if _, err := os.Stat(filepath.Join(neighbour, "important.txt")); err != nil {
		t.Errorf("a manifest entry reached outside the artifact directory: %v", err)
	}
	if _, err := os.Stat(base); err != nil {
		t.Errorf("the artifact directory's parent was removed: %v", err)
	}
}

// TestCleanOwnedArtifacts_SymlinkEntryDoesNotFollow covers a manifest entry
// that is a plain name but resolves elsewhere: removing it must unlink the
// symlink, never the directory it points at.
func TestCleanOwnedArtifacts_SymlinkEntryDoesNotFollow(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	writeFixtureFile(t, filepath.Join(target, "important.txt"), "irreplaceable")

	dir := filepath.Join(base, "out")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	link := mustSymlink(t, target, filepath.Join(dir, "app"))

	if err := writeArtifactManifest(dir, []string{"app"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	if err := cleanOwnedArtifacts(dir, nil, ""); err != nil {
		t.Fatalf("cleanOwnedArtifacts() error = %v", err)
	}

	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Error("the recorded symlink survived, want it removed")
	}
	if _, err := os.Stat(filepath.Join(target, "important.txt")); err != nil {
		t.Errorf("removal followed the symlink and destroyed its target: %v", err)
	}
}

// TestUnownedArtifactNames covers what the warning reports. Without a manifest
// golem owns nothing, so an artifact left by a build that predates the
// manifest survives — that outcome is accepted only when the build says
// what it left behind, so the reporting must not be silent or vacuous.
func TestUnownedArtifactNames(t *testing.T) {
	tests := []struct {
		name     string
		existing []string
		owned    []string
		want     []string
	}{
		{name: "everything owned", existing: []string{"app"}, owned: []string{"app"}, want: nil},
		{name: "unrecorded survivor is reported", existing: []string{"app", "myapp.exe"}, owned: []string{"app"}, want: []string{"myapp.exe"}},
		{name: "the manifest is never reported", existing: []string{"app"}, owned: []string{"app"}, want: nil},
		{name: "empty directory", want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range tt.existing {
				writeFixtureFile(t, filepath.Join(dir, name), "x")
			}
			if err := writeArtifactManifest(dir, tt.owned); err != nil {
				t.Fatalf("setup: %v", err)
			}

			got := unownedArtifactNames(dir, tt.owned)

			if len(got) != len(tt.want) {
				t.Fatalf("unownedArtifactNames() = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("unownedArtifactNames() = %v, want %v", got, tt.want)
				}
			}
		})
	}
}

// TestWarnUnownedArtifacts_NamesTheSurvivors checks the warning is emitted and
// names the entry. A claim that golem "warns about what it left behind" is
// worth exactly as much as the assertion behind it.
func TestWarnUnownedArtifacts_NamesTheSurvivors(t *testing.T) {
	dir := t.TempDir()
	writeFixtureFile(t, filepath.Join(dir, "myapp"), "x")
	writeFixtureFile(t, filepath.Join(dir, "myapp.exe"), "x")

	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	warnUnownedArtifacts(dir, []string{"myapp"})

	out := buf.String()
	if !strings.Contains(out, "myapp.exe") {
		t.Errorf("warning = %q, want it to name the survivor myapp.exe", out)
	}
	if !strings.Contains(out, "did not produce") {
		t.Errorf("warning = %q, want it to say the entries were not produced by this build", out)
	}

	buf.Reset()
	warnUnownedArtifacts(dir, []string{"myapp", "myapp.exe"})
	if buf.Len() != 0 {
		t.Errorf("warning = %q, want silence when everything is owned", buf.String())
	}
}

// TestRelocateArtifacts_UnrecordedStaleSurvivesAndIsReported pins the sequence
// the manifest cannot rescue: a binary left by a build that predates the
// manifest is not golem's to remove, so it survives — and is named, on both
// the build that first records a manifest and the one after it.
func TestRelocateArtifacts_UnrecordedStaleSurvivesAndIsReported(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "out")
	// A binary from before the manifest existed: no manifest accompanies it.
	writeFixtureFile(t, filepath.Join(dst, "myapp.exe"), "PRE-MANIFEST")

	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	for _, build := range []string{"first", "second"} {
		buf.Reset()
		src := t.TempDir()
		writeFixtureFile(t, filepath.Join(src, "myapp"), build)

		if err := relocateArtifacts(src, dst); err != nil {
			t.Fatalf("%s relocateArtifacts() error = %v", build, err)
		}

		if _, err := os.Stat(filepath.Join(dst, "myapp.exe")); err != nil {
			t.Fatalf("%s build removed an artifact golem never recorded: %v", build, err)
		}
		if !strings.Contains(buf.String(), "myapp.exe") {
			t.Errorf("%s build left myapp.exe behind without naming it; log = %q", build, buf.String())
		}
	}
}
