//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestTaskfileGitCommitUsesExactlyEightCharacters(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRootForGuards(t), "taskfile.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Vars struct {
			GitCommit struct {
				Sh string `yaml:"sh"`
			} `yaml:"GIT_COMMIT"`
		} `yaml:"vars"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	script := doc.Vars.GitCommit.Sh
	if script == "" {
		t.Fatal("root Taskfile is missing GIT_COMMIT's shell expression")
	}
	tests := []struct {
		name   string
		abbrev string
	}{
		{name: "short abbreviation", abbrev: "7"},
		{name: "long abbreviation", abbrev: "12"},
		{name: "full abbreviation", abbrev: "40"},
		{name: "non-git directory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			want := "unknown"
			if tt.abbrev != "" {
				dir = (repoFixture{}).scaffold(t)
				_ = runMetadataGit(t, dir, "config", "core.abbrev", tt.abbrev)
				full := runMetadataGit(t, dir, "rev-parse", "HEAD")
				if len(full) < 8 {
					t.Fatalf("git returned a short full SHA: %q", full)
				}
				want = full[:8]
			}
			cmd := exec.Command("sh", "-c", script)
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("GIT_COMMIT expression failed: %v\n%s", err, out)
			}
			if got := strings.TrimSpace(string(out)); got != want {
				t.Errorf("GIT_COMMIT = %q, want %q", got, want)
			}
		})
	}
}

func runMetadataGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
