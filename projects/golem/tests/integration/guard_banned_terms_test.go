//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	bannedTermsScript = "assert-no-banned-terms.sh"
	stagedFlag        = "--staged"
	cleanContent      = "registry.example.com\n"
	notesFile         = "notes.txt"
	goSumFile         = "go.sum"
)

// bannedSamples is one sample per term in the script's tables, so a term dropped
// from a table fails here. Each is assembled from fragments so that this file
// does not match the guard it tests.
var bannedSamples = []string{
	"j" + "si",
	"4si" + "ght",
	"four" + "sight",
	"ba" + "rc",
	"deploy" + "ctl",
	"j" + "sitelecom",
	"no" + "va.",
	"d" + "vm",
	previousNameSample,
}

// previousNameSample is the tool's former name.
const previousNameSample = "sir" + "ius"

// oldVersionToolSample is the old name of the versioning tool. The guard holds
// it against the working tree and the index, not against commit ranges.
const oldVersionToolSample = "min" + "taka"

// previousNameFiles are the only files whose content may hold either name.
var previousNameFiles = []string{
	"projects/golem/internal/generators/previous_name.go",
	"projects/golem/internal/generators/testdata/previous_name_workspace.txtar",
}

// bannedRepo creates a git repository in a temporary directory holding files.
func bannedRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	bannedGit(t, dir, "init", "--quiet")
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", name, err)
		}
		writeFile(t, path, content)
	}
	return dir
}

func bannedGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=tester", "GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=tester", "GIT_COMMITTER_EMAIL=tester@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func bannedCommit(t *testing.T, dir, message string) {
	t.Helper()
	bannedGit(t, dir, "add", "-A")
	bannedGit(t, dir, "commit", "--quiet", "--allow-empty", "-m", message)
}

func assertBanned(t *testing.T, dir string, wantFailure bool, args ...string) {
	t.Helper()
	out, failed := runGuard(t, guardScript(t, bannedTermsScript), append([]string{"--repo", dir}, args...)...)
	if failed != wantFailure {
		t.Fatalf("guard failure = %v, want %v\noutput:\n%s", failed, wantFailure, out)
	}
}

func TestBannedTermsGuardDetectsEveryTerm(t *testing.T) {
	for _, term := range bannedSamples {
		placements := map[string]map[string]string{
			"content":    {notesFile: "see " + strings.ToUpper(term) + " here\n"},
			"file name":  {"dir/x-" + term + "y": cleanContent},
			"binary":     {"blob.bin": "\x00\x01" + term + "\x00"},
			"go.sum mod": {goSumFile: "example.com/" + term + "/mod v1.0.0 h1:abc=\n"},
		}
		for where, files := range placements {
			t.Run(term+" in "+where, func(t *testing.T) {
				assertBanned(t, bannedRepo(t, files), true)
			})
		}
	}
}

func TestBannedTermsGuardWorktreeAndIndex(t *testing.T) {
	term := bannedSamples[0]
	hash := "h1:AAAA" + term + "BBBB="
	tests := []struct {
		name        string
		files       map[string]string
		wantFailure bool
	}{
		{name: "clean tree", files: map[string]string{notesFile: cleanContent}},
		{name: "hash in go.sum", files: map[string]string{goSumFile: "example.com/mod v1.0.0 " + hash + "\n"}},
		{name: "hash in nested lock file", files: map[string]string{
			"a/pnpm-lock.yaml": "integrity: sha512-xx" + term + "yy==\n",
			"a/uv.lock":        "hash = \"sha256:" + term + "00\"\n",
		}},
		{name: "ignored file", files: map[string]string{".gitignore": "local\n", "local": term}},
		{name: "hash outside a checksum file", files: map[string]string{notesFile: hash}, wantFailure: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := bannedRepo(t, tc.files)
			assertBanned(t, dir, tc.wantFailure)
			bannedGit(t, dir, "add", "-A")
			assertBanned(t, dir, tc.wantFailure, stagedFlag)
		})
	}
}

func TestBannedTermsGuardReadsTheIndexNotTheWorktree(t *testing.T) {
	dir := bannedRepo(t, map[string]string{notesFile: bannedSamples[0]})
	bannedGit(t, dir, "add", "-A")
	writeFile(t, filepath.Join(dir, notesFile), cleanContent)

	assertBanned(t, dir, true, stagedFlag)
	assertBanned(t, dir, false)
}

func TestBannedTermsGuardCommitRange(t *testing.T) {
	term := bannedSamples[0]

	t.Run("clean history", func(t *testing.T) {
		dir := bannedRepo(t, map[string]string{notesFile: cleanContent})
		bannedCommit(t, dir, "chore: clean")
		assertBanned(t, dir, false, "HEAD")
	})

	t.Run("term in a commit message", func(t *testing.T) {
		dir := bannedRepo(t, map[string]string{notesFile: cleanContent})
		bannedCommit(t, dir, "chore: from "+term)
		assertBanned(t, dir, true, "HEAD")
	})

	for name, files := range map[string]map[string]string{
		"content removed by a later commit": {notesFile: term},
		"name removed by a later commit":    {term + ".txt": cleanContent},
		"checksum column in history":        {goSumFile: "example.com/" + term + " v1 h1:a=\n"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := bannedRepo(t, files)
			bannedCommit(t, dir, "chore: one")
			for file := range files {
				if err := os.Remove(filepath.Join(dir, file)); err != nil {
					t.Fatalf("remove %s: %v", file, err)
				}
			}
			bannedCommit(t, dir, "chore: two")

			assertBanned(t, dir, false)
			assertBanned(t, dir, true, "HEAD")
			assertBanned(t, dir, false, "HEAD~1..HEAD")
		})
	}
}

func TestBannedTermsGuardFailsClosed(t *testing.T) {
	repo := bannedRepo(t, nil)
	tests := []struct {
		name string
		args []string
	}{
		{name: "not a repository", args: []string{"--repo", t.TempDir()}},
		{name: "missing directory", args: []string{"--repo", filepath.Join(t.TempDir(), "absent")}},
		{name: "repo flag without a value", args: []string{"--repo"}},
		{name: "unknown range", args: []string{"--repo", repo, "nope..HEAD"}},
		{name: "unknown option", args: []string{"--repo", repo, "--nope"}},
		{name: "too many arguments", args: []string{"--repo", repo, "a", "b"}},
	}

	script := guardScript(t, bannedTermsScript)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if out, failed := runGuard(t, script, tc.args...); !failed {
				t.Fatalf("guard passed on an unusable input; it must fail closed\n%s", out)
			}
		})
	}
}

func TestBannedTermsGuardPreviousNameAllowlist(t *testing.T) {
	retired := bannedSamples[0]
	for _, allowed := range previousNameFiles {
		tests := []struct {
			name        string
			files       map[string]string
			message     string
			wantFailure bool
		}{
			{name: "previous name in the listed file", files: map[string]string{allowed: previousNameSample}},
			{name: "retired term in the listed file", files: map[string]string{allowed: retired}, wantFailure: true},
			{name: "previous name beside the listed file", files: map[string]string{
				filepath.Join(filepath.Dir(allowed), notesFile): previousNameSample,
			}, wantFailure: true},
			{name: "same file name elsewhere", files: map[string]string{
				filepath.Base(allowed): previousNameSample,
			}, wantFailure: true},
			{name: "previous name in a commit message", files: map[string]string{allowed: cleanContent},
				message: "chore: from " + previousNameSample, wantFailure: true},
		}
		for _, tc := range tests {
			t.Run(filepath.Base(allowed)+" "+tc.name, func(t *testing.T) {
				dir := bannedRepo(t, tc.files)
				bannedGit(t, dir, "add", "-A")
				message := tc.message
				if message == "" {
					message = "chore: one"
					assertBanned(t, dir, tc.wantFailure)
					assertBanned(t, dir, tc.wantFailure, stagedFlag)
				}
				bannedCommit(t, dir, message)
				assertBanned(t, dir, tc.wantFailure, "HEAD")
			})
		}
	}
}

func TestBannedTermsGuardOldVersionToolName(t *testing.T) {
	sample := strings.ToUpper(oldVersionToolSample)
	allowed := previousNameFiles[0]
	tests := []struct {
		name        string
		files       map[string]string
		wantFailure bool
	}{
		{name: "content", files: map[string]string{notesFile: "see " + sample + " here\n"}, wantFailure: true},
		{name: "file name", files: map[string]string{"dir/x-" + oldVersionToolSample: cleanContent}, wantFailure: true},
		{name: "checksum file column", files: map[string]string{
			goSumFile: "example.com/" + oldVersionToolSample + " v1 h1:abc=\n",
		}, wantFailure: true},
		{name: "listed file", files: map[string]string{allowed: oldVersionToolSample}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := bannedRepo(t, tc.files)
			assertBanned(t, dir, tc.wantFailure)
			bannedGit(t, dir, "add", "-A")
			assertBanned(t, dir, tc.wantFailure, stagedFlag)
			bannedCommit(t, dir, "chore: replace "+oldVersionToolSample)
			assertBanned(t, dir, false, "HEAD")
		})
	}
}

// TestRepositoryHasNoBannedTerms is the guard applied to this repository.
func TestRepositoryHasNoBannedTerms(t *testing.T) {
	assertBanned(t, repoRootForGuards(t), false)
}
