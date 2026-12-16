package builder

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// predicateRunner fails a RunCmd invocation when the supplied predicate matches
// the command's argv. It wraps fakeRunner so successful calls are recorded and
// their env/args remain inspectable.
type predicateRunner struct {
	*fakeRunner
	fail func(args []string) bool
	err  error
}

func (p *predicateRunner) RunCmd(label string, cmd *exec.Cmd) error {
	if cmd != nil && p.fail != nil && p.fail(cmd.Args) {
		p.fakeRunner.mu.Lock()
		p.fakeRunner.Commands = append(p.fakeRunner.Commands, label)
		p.fakeRunner.mu.Unlock()
		return p.err
	}
	return p.fakeRunner.RunCmd(label, cmd)
}

// installPredicateRunner swaps in a predicateRunner and restores the original.
func installPredicateRunner(t *testing.T, err error, fail func(args []string) bool) {
	t.Helper()
	orig := Runner
	Runner = &predicateRunner{fakeRunner: &fakeRunner{}, fail: fail, err: err}
	t.Cleanup(func() { Runner = orig })
}

// TestParseAliases_OpenError covers the non-IsNotExist open failure by placing
// the Dockerfile under a regular file so the aliases path is un-openable
// (ENOTDIR).
func TestParseAliases_OpenError(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}
	_, err := ParseAliases(filepath.Join(blocker, "Dockerfile"))
	if err == nil {
		t.Fatal("ParseAliases() error = nil, want an open failure")
	}
	if !strings.Contains(err.Error(), "opening aliases file") {
		t.Errorf("ParseAliases() error = %v, want it to mention opening the aliases file", err)
	}
}

// TestParseCopySources_SkipsUnderspecifiedLines covers the len(args) < 2
// continue branch: a COPY line with a single operand yields no sources.
func TestParseCopySources_SkipsUnderspecifiedLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Dockerfile")
	content := "FROM scratch\nCOPY onlyone\nCOPY --chmod=0755 alsoone\n"
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}
	sources, err := ParseCopySources(path)
	if err != nil {
		t.Fatalf("ParseCopySources() error = %v", err)
	}
	if len(sources) != 0 {
		t.Errorf("ParseCopySources() = %v, want no sources for underspecified COPY lines", sources)
	}
}

// TestDiscoverDockerfiles_ParseErrorPropagates covers the walk callback branch
// that returns a parse error, reached when a discovered Dockerfile has a
// malformed aliases file.
func TestDiscoverDockerfiles_ParseErrorPropagates(t *testing.T) {
	dir := t.TempDir()
	imgDir := filepath.Join(dir, "img")
	if err := os.MkdirAll(imgDir, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(imgDir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(imgDir, AliasesFile), longLine(), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}

	_, err := DiscoverDockerfiles(dir)
	if err == nil {
		t.Fatal("DiscoverDockerfiles() error = nil, want the alias parse failure to propagate")
	}
	if !strings.Contains(err.Error(), "walking container directory") {
		t.Errorf("DiscoverDockerfiles() error = %v, want it to mention walking the container directory", err)
	}
}

// TestFindOne_DiscoverErrorPropagates covers the FindOne branch that returns a
// DiscoverDockerfiles error. The requested name has no direct-path Dockerfile,
// forcing discovery, which then fails on a malformed aliases file.
func TestFindOne_DiscoverErrorPropagates(t *testing.T) {
	dir := t.TempDir()
	imgDir := filepath.Join(dir, "img")
	if err := os.MkdirAll(imgDir, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(imgDir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(imgDir, AliasesFile), longLine(), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}

	_, err := FindOne(dir, "does-not-match-directly")
	if err == nil {
		t.Fatal("FindOne() error = nil, want the discovery failure to propagate")
	}
}

// TestFindOneByDirectPath_StatError covers the non-IsNotExist stat error, hit
// when the candidate directory is actually a regular file (ENOTDIR on the
// nested Dockerfile path).
func TestFindOneByDirectPath_StatError(t *testing.T) {
	dir := t.TempDir()
	// A regular file where a subdirectory named "img" is expected.
	if err := os.WriteFile(filepath.Join(dir, "img"), []byte("x"), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}
	_, err := FindOne(dir, "img")
	if err == nil {
		t.Fatal("FindOne() error = nil, want a stat failure on the nested Dockerfile path")
	}
}

// TestFindOneByDirectPath_AliasParseError covers the direct-path branch that
// wraps a ParseAliases failure for a directly resolvable image.
func TestFindOneByDirectPath_AliasParseError(t *testing.T) {
	dir := t.TempDir()
	imgDir := filepath.Join(dir, "img")
	if err := os.MkdirAll(imgDir, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(imgDir, "Dockerfile"), []byte("FROM scratch\n"), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := os.WriteFile(filepath.Join(imgDir, AliasesFile), longLine(), 0644); err != nil {
		t.Fatalf("setup: %v", err)
	}

	_, err := FindOne(dir, "img")
	if err == nil {
		t.Fatal("FindOne() error = nil, want the alias parse failure to propagate")
	}
	if !strings.Contains(err.Error(), "aliases") {
		t.Errorf("FindOne() error = %v, want it to mention aliases", err)
	}
}

// TestPushImage_ReleaseTagFailure covers the removeAndTag failure for the
// image's own release tag (no aliases involved).
func TestPushImage_ReleaseTagFailure(t *testing.T) {
	want := errors.New("docker refused")
	installPredicateRunner(t, want, func(args []string) bool {
		return len(args) >= 2 && args[1] == "tag" && contains(args, "registry.example.com/myimage:rc1")
	})

	img := DockerImage{Name: "myimage"}
	err := PushImage(img, "1.2.3", "1.2.3", "rc1", "registry.example.com", PushOptions{})
	if err == nil {
		t.Fatal("PushImage() error = nil, want the release tag failure to propagate")
	}
	if !errors.Is(err, want) {
		t.Errorf("PushImage() error = %v, want it to wrap %v", err, want)
	}
}

// TestPushAlias_FailureBranches covers the alias release-tag removeAndTag,
// alias partial-version removeAndTag, and alias push failures.
func TestPushAlias_FailureBranches(t *testing.T) {
	img := DockerImage{Name: "myimage", Aliases: []string{"alias-one"}}

	tests := []struct {
		name string
		fail func(args []string) bool
	}{
		{
			name: "alias release tag",
			fail: func(args []string) bool {
				return len(args) >= 2 && args[1] == "tag" && contains(args, "registry.example.com/alias-one:rc1")
			},
		},
		{
			name: "alias partial-version tag",
			fail: func(args []string) bool {
				return len(args) >= 2 && args[1] == "tag" && contains(args, "registry.example.com/alias-one:1-rc1")
			},
		},
		{
			name: "alias push",
			fail: func(args []string) bool {
				return len(args) >= 2 && args[1] == "push" && contains(args, "registry.example.com/alias-one:1.2.3")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := errors.New("docker refused")
			installPredicateRunner(t, want, tt.fail)

			err := PushImage(img, "1.2.3", "1.2.3", "rc1", "registry.example.com", PushOptions{})
			if err == nil {
				t.Fatal("PushImage() error = nil, want the alias failure to propagate")
			}
			if !errors.Is(err, want) {
				t.Errorf("PushImage() error = %v, want it to wrap %v", err, want)
			}
		})
	}
}

func contains(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}
