package builder

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// fakeRunner implements taskrunner.CommandRunner for tests.
// It records every command invoked and returns a configurable error.
type fakeRunner struct {
	mu       sync.Mutex
	Err      error      // error to return from RunCmd
	Commands []string   // labels recorded
	Args     [][]string // args recorded per invocation
	envs     [][]string // cmd.Env recorded per invocation
}

func (f *fakeRunner) RunCmd(label string, cmd *exec.Cmd) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Commands = append(f.Commands, label)
	if cmd != nil {
		f.Args = append(f.Args, cmd.Args)
		f.envs = append(f.envs, cmd.Env)
		if f.Err == nil {
			createStubOutput(cmd)
		}
	}
	return f.Err
}

// createStubOutput materialises the file the recorded command was asked to
// write with "-o", the way a real compiler would.
//
// Without it a stubbed build produces no binaries at all, which is why every
// Go-build test in this package could assert the arguments of a build whose
// output never existed — and why nothing here noticed that a build can lose a
// platform's binary and still report success. A fake that records an
// intent it never carries out cannot be used to check a post-condition.
func createStubOutput(cmd *exec.Cmd) {
	rel, ok := outputArg(cmd.Args)
	if !ok {
		return
	}
	path := resolveStubOutputPath(cmd, rel)
	if path == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte("stub-binary"), 0o644)
}

// outputArg returns the value following "-o" in args.
func outputArg(args []string) (string, bool) {
	for i, a := range args {
		if a == "-o" && i+1 < len(args) {
			return args[i+1], true
		}
	}
	return "", false
}

// resolveStubOutputPath turns the command's "-o" value into a host path.
//
// The local path passes an absolute output and sets cmd.Dir. The CI path passes
// a container-relative "artifacts/<name>" and no Dir, so it is resolved against
// the bind mount's source — the same translation the container performs. An
// unresolvable relative path yields "" rather than a file written next to the
// test process.
func resolveStubOutputPath(cmd *exec.Cmd, rel string) string {
	if filepath.IsAbs(rel) {
		return rel
	}
	if cmd.Dir != "" {
		return filepath.Join(cmd.Dir, rel)
	}
	if src, ok := bindMountSource(cmd.Args); ok {
		return filepath.Join(src, rel)
	}
	return ""
}

// bindMountSource extracts src= from the project bind mount — the one whose
// destination is exactly /app. Cache and local-replace mounts share the
// "type=bind" prefix and appear first in the argument list, so matching on the
// destination rather than the prefix is what picks the project out of them.
//
// The value is taken by trimming the fixed prefix and suffix rather than by
// splitting on commas: a t.TempDir() path can itself contain a comma, and a
// comma-split silently truncates it to a directory that does not exist.
func bindMountSource(args []string) (string, bool) {
	const prefix, suffix = "type=bind,src=", ",dst=/app"
	for _, a := range args {
		if !strings.HasPrefix(a, prefix) || !strings.HasSuffix(a, suffix) {
			continue
		}
		src := strings.TrimSuffix(strings.TrimPrefix(a, prefix), suffix)
		if src == "" {
			continue
		}
		return filepath.FromSlash(src), true
	}
	return "", false
}

// Env returns the recorded cmd.Env for the invocation at idx, or nil if no
// such invocation was recorded.
func (f *fakeRunner) Env(idx int) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if idx < 0 || idx >= len(f.envs) {
		return nil
	}
	return f.envs[idx]
}

// fileCreatingRunner wraps fakeRunner but also creates files when RunCmd is
// called, simulating Docker builds that produce output files.
type fileCreatingRunner struct {
	*fakeRunner
	files map[string]string // path → content to create
}

func (f *fileCreatingRunner) RunCmd(label string, cmd *exec.Cmd) error {
	// Create the simulated output files
	for path, content := range f.files {
		dir := filepath.Dir(path)
		_ = os.MkdirAll(dir, 0755)
		_ = os.WriteFile(path, []byte(content), 0644)
	}
	return f.fakeRunner.RunCmd(label, cmd)
}

// selectiveFileCreatingRunner wraps fakeRunner but creates different files
// based on the call index. This simulates Docker builds where the "test"
// command (first call) creates coverage but the "build" command (second call)
// does not.
type selectiveFileCreatingRunner struct {
	*fakeRunner
	callFiles map[int]map[string]string // call index → files to create
	count     *int
}

func (s *selectiveFileCreatingRunner) RunCmd(label string, cmd *exec.Cmd) error {
	idx := *s.count
	*s.count++
	if files, ok := s.callFiles[idx]; ok {
		for path, content := range files {
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				return fmt.Errorf("selectiveFileCreatingRunner: mkdir %s: %w", filepath.Dir(path), err)
			}
			if err := os.WriteFile(path, []byte(content), 0644); err != nil {
				return fmt.Errorf("selectiveFileCreatingRunner: write %s: %w", path, err)
			}
		}
	}
	return s.fakeRunner.RunCmd(label, cmd)
}

// installFakeRunner replaces the package-level Runner with a fakeRunner
// and returns the fake and a cleanup function that restores the original.
func installFakeRunner(err error) (*fakeRunner, func()) {
	orig := Runner
	fake := &fakeRunner{Err: err}
	Runner = fake
	return fake, func() { Runner = orig }
}

// stubGuard saves the value at target, replaces it with replacement, and
// returns a function that restores the original. Usage:
//
//	defer stubGuard(&someVar, fakeValue)()
func stubGuard[T any](target *T, replacement T) func() {
	orig := *target
	*target = replacement
	return func() { *target = orig }
}

// conditionalErrRunner wraps fakeRunner but returns an error only after
// a certain number of successful calls. This is useful for testing functions
// that make multiple runner calls where only a later one should fail
// (e.g. build succeeds but SBOM generation fails).
type conditionalErrRunner struct {
	*fakeRunner
	failAfter int // number of successful calls before failing
	err       error
	count     *int
}

func (c *conditionalErrRunner) RunCmd(label string, cmd *exec.Cmd) error {
	*c.count++
	if *c.count > c.failAfter {
		c.fakeRunner.mu.Lock()
		c.fakeRunner.Commands = append(c.fakeRunner.Commands, label)
		c.fakeRunner.mu.Unlock()
		return c.err
	}
	return c.fakeRunner.RunCmd(label, cmd)
}
