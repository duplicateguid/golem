//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const artifactProvenanceScript = "assert-artifact-provenance.sh"

// provenanceBinary only accepts version --json, so a return to checking plain
// version suffixes cannot accidentally pass these fixtures.
func provenanceBinary(t *testing.T, versionOutput string, exitCode int) string {
	t.Helper()

	stub := fmt.Sprintf(`#!/usr/bin/env bash
if [ "$#" -eq 2 ] && [ "$1" = "version" ] && [ "$2" = "--json" ]; then
  printf '%%s' '%s'
  exit %d
fi
echo "unexpected args: $*" >&2
exit 1
`, strings.ReplaceAll(versionOutput, "'", "'\"'\"'"), exitCode)

	path := filepath.Join(t.TempDir(), "gol")
	writeFile(t, path, stub)
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatalf("chmod stub: %v", err)
	}
	return path
}

func TestAssertArtifactProvenance(t *testing.T) {
	script := guardScript(t, artifactProvenanceScript)

	const (
		headSHA    = "bb0701916c8eff3b4b8f0c188da5ce47dd805965"
		sha256     = "bb0701916c8eff3b4b8f0c188da5ce47dd805965bb0701916c8eff3b4b8f0c18"
		stableJSON = `{"version":"5.0.0","commit":"bb070191"}`
		rcJSON     = `{"version":"5.0.0-rc1.42.hbb07019","commit":"bb070191"}`
		invalid    = "ARTIFACT CANNOT REPORT VALID COMMIT JSON"
		mismatch   = "ARTIFACT WAS BUILT FROM A DIFFERENT COMMIT"
	)

	tests := []struct {
		name, versionJSON          string
		exitCode                   int
		dirty, headSHA, wantOutput string
	}{
		{"stable eight-character commit", stableJSON, 0, "false", headSHA, ""},
		{"RC uses JSON not its seven-character coordinate", rcJSON, 0, "false", headSHA, ""},
		{"longer commit prefix", `{"version":"5.0.0","commit":"bb0701916c8e"}`, 0, "false", headSHA, ""},
		{"full commit", fmt.Sprintf(`{"version":"5.0.0","commit":%q}`, headSHA), 0, "false", headSHA, ""},
		{"SHA256 full commit", fmt.Sprintf(`{"version":"5.0.0","commit":%q}`, sha256), 0, "false", sha256, ""},
		{"SHA256 truncated commit", stableJSON, 0, "false", sha256, ""},
		{"uppercase hex", `{"version":"5.0.0","commit":"BB070191"}`, 0, "false", strings.ToUpper(headSHA), ""},
		{"JSON is authoritative over suffix", `{"version":"5.0.0-rc1.42.h4718eed2","commit":"bb070191"}`, 0, "false", headSHA, ""},
		{"stale stable artifact", `{"version":"5.0.0","commit":"4718eed2"}`, 0, "false", headSHA, mismatch},
		{"matching suffix cannot hide mismatch", `{"version":"5.0.0-rc1.42.hbb070191","commit":"4718eed2"}`, 0, "false", headSHA, mismatch},
		{"matching suffix cannot hide unknown", `{"version":"5.0.0-rc1.42.hbb070191","commit":"unknown"}`, 0, "false", headSHA, invalid},
		{"dirty stable tree", stableJSON, 0, "true", headSHA, "WORKING TREE IS DIRTY"},
		{"dirty RC tree", rcJSON, 0, "true", headSHA, "WORKING TREE IS DIRTY"},
		{"missing HEAD", stableJSON, 0, "false", "", "NO COMMIT TO ATTRIBUTE THE ARTIFACT TO"},
		{"abbreviated HEAD", stableJSON, 0, "false", headSHA[:12], "INVALID HEAD COMMIT"},
		{"nonhex HEAD", stableJSON, 0, "false", strings.Repeat("g", 40), "INVALID HEAD COMMIT"},
		{"wrong HEAD width", stableJSON, 0, "false", headSHA + "0", "INVALID HEAD COMMIT"},
		{"HEAD newline", stableJSON, 0, "false", headSHA + "\n", "INVALID HEAD COMMIT"},
		{"version command fails despite valid JSON", stableJSON, 1, "false", headSHA, "ARTIFACT CANNOT REPORT ITS VERSION"},
		{"artifact prints nothing", "", 0, "false", headSHA, "ARTIFACT CANNOT REPORT ITS VERSION"},
		{"plain version instead of JSON", "5.0.0", 0, "false", headSHA, invalid},
		{"whitespace output", " \n", 0, "false", headSHA, invalid},
		{"malformed JSON", `{"version":"5.0.0","commit":`, 0, "false", headSHA, invalid},
		{"noisy stdout", "noise\n" + stableJSON, 0, "false", headSHA, invalid},
		{"multiple JSON documents", stableJSON + "\n" + stableJSON, 0, "false", headSHA, invalid},
		{"array payload", "[" + stableJSON + "]", 0, "false", headSHA, invalid},
		{"null payload", "null", 0, "false", headSHA, invalid},
		{"string payload", `"bb070191"`, 0, "false", headSHA, invalid},
		{"missing version", `{"commit":"bb070191"}`, 0, "false", headSHA, invalid},
		{"empty version", `{"version":"","commit":"bb070191"}`, 0, "false", headSHA, invalid},
		{"nonstring version", `{"version":5,"commit":"bb070191"}`, 0, "false", headSHA, invalid},
		{"missing commit", `{"version":"5.0.0"}`, 0, "false", headSHA, invalid},
		{"null commit", `{"version":"5.0.0","commit":null}`, 0, "false", headSHA, invalid},
		{"nonstring commit", `{"version":"5.0.0","commit":12345678}`, 0, "false", headSHA, invalid},
		{"unknown commit", `{"version":"5.0.0","commit":"unknown"}`, 0, "false", headSHA, invalid},
		{"empty commit", `{"version":"5.0.0","commit":""}`, 0, "false", headSHA, invalid},
		{"arbitrary short prefix", `{"version":"5.0.0","commit":"b"}`, 0, "false", headSHA, invalid},
		{"seven characters are not proof", `{"version":"5.0.0","commit":"bb07019"}`, 0, "false", headSHA, invalid},
		{"nonhex commit", `{"version":"5.0.0","commit":"bb07019g"}`, 0, "false", headSHA, invalid},
		{"commit whitespace", `{"version":"5.0.0","commit":"bb070191 "}`, 0, "false", headSHA, invalid},
		{"commit trailing newline", `{"version":"5.0.0","commit":"bb070191\n"}`, 0, "false", headSHA, invalid},
		{"commit contains NUL", `{"version":"5.0.0","commit":"bb070191\u0000"}`, 0, "false", headSHA, invalid},
		{"commit too long", fmt.Sprintf(`{"version":"5.0.0","commit":%q}`, sha256+"0"), 0, "false", sha256, invalid},
		{"commit longer than full HEAD", fmt.Sprintf(`{"version":"5.0.0","commit":%q}`, headSHA+"0"), 0, "false", headSHA, mismatch},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			binary := provenanceBinary(t, tc.versionJSON, tc.exitCode)

			out, failed := runGuard(t, script,
				"--binary", binary,
				"--head-sha", tc.headSHA,
				"--dirty", tc.dirty,
			)

			wantFailure := tc.wantOutput != ""
			if failed != wantFailure {
				t.Fatalf("guard failure = %v, want %v\noutput:\n%s", failed, wantFailure, out)
			}
			if tc.wantOutput != "" && !strings.Contains(out, tc.wantOutput) {
				t.Fatalf("output does not mention %q\noutput:\n%s", tc.wantOutput, out)
			}
			if !wantFailure && !strings.Contains(out, "matches HEAD "+tc.headSHA) {
				t.Fatalf("guard did not identify the matched HEAD:\n%s", out)
			}
		})
	}
}

// TestAssertArtifactProvenanceFailsClosed pins the behaviour that decides
// whether this guard is worth having: anything it cannot evaluate must fail.
// ENOTDIR induces the filesystem failure because CI runs as uid 0, where chmod
// produces no permission error.
func TestAssertArtifactProvenanceFailsClosed(t *testing.T) {
	script := guardScript(t, artifactProvenanceScript)

	regularFile := filepath.Join(t.TempDir(), "not-a-dir")
	writeFile(t, regularFile, "")

	const headSHA = "bb0701916c8eff3b4b8f0c188da5ce47dd805965"

	tests := []struct {
		name string
		args []string
	}{
		{name: "no arguments", args: nil},
		{name: "unknown flag", args: []string{"--nope", "x"}},
		{name: "missing dirty value", args: []string{"--binary", "/bin/true", "--head-sha", headSHA}},
		{name: "non-boolean dirty value", args: []string{"--binary", "/bin/true", "--head-sha", headSHA, "--dirty", "maybe"}},
		{name: "flag with no value", args: []string{"--binary"}},
		{name: "absent binary", args: []string{"--binary", filepath.Join(t.TempDir(), "absent"), "--head-sha", headSHA, "--dirty", "false"}},
		{name: "nonexecutable binary", args: []string{"--binary", regularFile, "--head-sha", headSHA, "--dirty", "false"}},
		{name: "directory instead of binary", args: []string{"--binary", t.TempDir(), "--head-sha", headSHA, "--dirty", "false"}},
		{name: "binary path under a regular file", args: []string{"--binary", filepath.Join(regularFile, "gol"), "--head-sha", headSHA, "--dirty", "false"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, failed := runGuard(t, script, tc.args...); !failed {
				t.Fatal("guard passed on an unusable input; it must fail closed")
			}
		})
	}
}

func TestAssertArtifactProvenanceRequiresJQ(t *testing.T) {
	script := guardScript(t, artifactProvenanceScript)
	binary := provenanceBinary(t, `{"version":"5.0.0","commit":"bb070191"}`, 0)
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(bash, script, "--binary", binary,
		"--head-sha", "bb0701916c8eff3b4b8f0c188da5ce47dd805965", "--dirty", "false")
	command.Env = append(os.Environ(), "PATH="+t.TempDir())
	out, err := command.CombinedOutput()
	if err == nil {
		t.Fatal("guard passed without jq")
	}
	if !strings.Contains(string(out), "JQ IS REQUIRED TO VERIFY ARTIFACT PROVENANCE") {
		t.Fatalf("missing dependency was not explained:\n%s", out)
	}
}

// TestVerifyArtifactTaskIsWired fails if the claim-time gate stops being
// reachable. `verify-artifact` is the only thing standing between "both
// commands exited 0" and "this commit was validated", so its removal must not
// be a silent one-line deletion.
func TestVerifyArtifactTaskIsWired(t *testing.T) {
	taskfile := filepath.Join(repoRootForGuards(t), "taskfile.yml")

	contents, err := os.ReadFile(taskfile)
	if err != nil {
		t.Fatalf("read root taskfile: %v", err)
	}

	for _, want := range []string{"verify-artifact:", artifactProvenanceScript} {
		if !strings.Contains(string(contents), want) {
			t.Fatalf("root taskfile no longer contains %q: the artifact provenance gate "+
				"is unreachable, so a validation claim can again be made about a binary "+
				"built from another commit", want)
		}
	}

}

func TestVerifyArtifactTaskDetectsDirtyTree(t *testing.T) {
	contents, err := os.ReadFile(filepath.Join(repoRootForGuards(t), "taskfile.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var taskfile struct {
		Tasks struct {
			VerifyArtifact struct {
				Vars struct {
					TreeDirty struct {
						Sh string `yaml:"sh"`
					} `yaml:"TREE_DIRTY"`
				} `yaml:"vars"`
			} `yaml:"verify-artifact"`
		} `yaml:"tasks"`
	}
	if err := yaml.Unmarshal(contents, &taskfile); err != nil {
		t.Fatal(err)
	}
	script := taskfile.Tasks.VerifyArtifact.Vars.TreeDirty.Sh
	if script == "" {
		t.Fatal("verify-artifact has no TREE_DIRTY shell command")
	}
	for _, tc := range []struct {
		name, status, want string
		exitCode           int
	}{
		{"clean", "", "false\n", 0},
		{"dirty", " M version.yaml", "true\n", 0},
		{"git status failed", "", "", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			git := filepath.Join(dir, "git")
			stub := fmt.Sprintf("#!/bin/sh\nprintf '%%s' '%s'\nexit %d\n", tc.status, tc.exitCode)
			if err := os.WriteFile(git, []byte(stub), 0o755); err != nil {
				t.Fatal(err)
			}
			command := exec.Command("bash", "-c", script)
			command.Dir = dir
			command.Env = append(os.Environ(), "PATH="+dir+string(filepath.ListSeparator)+os.Getenv("PATH"))
			out, err := command.CombinedOutput()
			if (err != nil) != (tc.exitCode != 0) {
				t.Fatalf("TREE_DIRTY error = %v, expected exit %d\n%s", err, tc.exitCode, out)
			}
			if string(out) != tc.want {
				t.Errorf("TREE_DIRTY output = %q, want %q", out, tc.want)
			}
		})
	}
}
