package ejectresolver

import (
	"os"
	"path/filepath"
	"testing"
)

// TestIncludeSpec_TaskfileBeatsDir pins the precedence documented on
// includeSpec: when an include declares BOTH `taskfile:` and `dir:`, the
// taskfile names the file and `dir:` only sets the working directory, so
// `taskfile:` wins.
//
// A mutation audit found this line executed at 99.2% package coverage and never
// discriminated: inverting the precedence left ejectresolver, eject AND ejectcli
// green, because NO fixture in the suite declares both keys. The statement ran
// on every include; the branch that chooses between them never had two things to
// choose from.
//
// Why it matters rather than being a tidiness point: with the precedence
// inverted, an include carrying both keys resolves to the wrong taskfile, its
// tasks drop out of the ownership set, and `gol eject` runs the built-in
// instead of the user's override — the exact failure this package exists to
// prevent, and a silent one.
//
// The expected direction is NOT taken from the doc comment. It was measured
// against real go-task v3.52.0: an include declaring `taskfile: from-taskfile
// .yaml` alongside `dir: subdir` listed `from-taskfile-key`, not
// `from-dir-key`. That measurement is what makes this assertion authoritative
// rather than a restatement of the comment it is meant to police.
//
// Verified against MUTANT-INCLUDE-PRECEDENCE: reordering includeSpec's mapping
// branch so `dir:` is consulted first and `taskfile:` only fills an empty path.
// Both subtests fail under it; the whole package passes without this test.
func TestIncludeSpec_TaskfileBeatsDir(t *testing.T) {
	// Declares both keys, pointing at two different files that define two
	// differently-named tasks. Exactly one of them can win.
	const rootBothKeys = "version: \"3\"\n" +
		"includes:\n" +
		"  both:\n" +
		"    taskfile: from-taskfile.yaml\n" +
		"    dir: subdir\n" +
		"    flatten: true\n" +
		"tasks: {}\n"
	const taskfileKeyFile = "version: \"3\"\n" +
		"tasks:\n" +
		"  from-taskfile-key:\n" +
		"    cmds:\n" +
		"      - echo taskfile\n"
	const dirKeyFile = "version: \"3\"\n" +
		"tasks:\n" +
		"  from-dir-key:\n" +
		"    cmds:\n" +
		"      - echo dir\n"

	tests := []struct {
		name  string
		query string
		want  bool
	}{
		{
			name:  "taskfile: key is the one resolved",
			query: "from-taskfile-key",
			want:  true,
		},
		{
			name:  "dir: key is not resolved when taskfile: is present",
			query: "from-dir-key",
			want:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "taskfile.yml", rootBothKeys)
			writeFile(t, dir, "from-taskfile.yaml", taskfileKeyFile)

			sub := filepath.Join(dir, "subdir")
			if err := os.MkdirAll(sub, 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, sub, "taskfile.yml", dirKeyFile)

			if got := defaultExists(dir, tt.query); got != tt.want {
				t.Errorf("defaultExists(%q) = %v, want %v", tt.query, got, tt.want)
			}
		})
	}
}
