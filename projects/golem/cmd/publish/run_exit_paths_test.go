package publish

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/builder"
	"github.com/duplicateguid/golem/projects/golem/internal/floatingtags"
	"github.com/duplicateguid/golem/projects/golem/internal/registry"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// errBoom is a shared sentinel error for failure-path tests in this package.
var errBoom = errors.New("boom")

// chdirToRemovedDir switches the process CWD into a fresh directory that is then
// deleted, so subsequent direct os.Getwd()/filepath.Abs() calls fail. It records
// the original directory and restores it on cleanup. Because it mutates the
// process-global CWD it must only be used in non-parallel (sub)tests.
func chdirToRemovedDir(t *testing.T) {
	t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	sub := filepath.Join(t.TempDir(), "gone")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Chdir(sub); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.RemoveAll(sub); err != nil {
		t.Fatalf("removeall: %v", err)
	}
}

// TestImagesCmdRun_GetwdFailure covers the top-of-Run getwd guard of the images
// sub-command. os.Getwd is called directly, so a removed CWD is the only
// test-only way to make it fail.
func TestImagesCmdRun_GetwdFailure(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	resolveCalled := false
	d := Deps{
		ResolveVersion: func(string) (*version.VersionResult, error) {
			resolveCalled = true
			return &version.VersionResult{VersionTag: "1.0.0", IsRelease: true}, nil
		},
		Verbose: func() bool { return false },
	}
	cmd := NewPublishCmd(d)
	target := findSubcommand(cmd, "images")
	if target == nil {
		t.Fatal("images sub-command not found")
	}
	publishRegistry = "reg.example.com"

	exitCode := -1
	osExitFn = func(c int) { exitCode = c }

	chdirToRemovedDir(t)
	target.Run(target, nil)

	if exitCode != 1 {
		t.Errorf("exit code = %d, want 1 on getwd failure", exitCode)
	}
	if resolveCalled {
		t.Error("ResolveVersion must not run after the getwd guard fails")
	}
}

func TestImagesCmdRun_RefreshFloatingTags(t *testing.T) {
	saveFnVars(t)
	savePublishVars(t)

	setupPublishRepo(t, emptyTaskfile)

	publishRegistry = "reg.example.com"
	publishUser = "u"
	publishToken = "p"
	refreshFloatingTags = true
	floatingArtURL = "https://art.example/artifactory"
	floatingRepoKey = "rel-local"

	pushAllFn = func(string, string, string, string, string, builder.PushOptions) error { return nil }
	dockerLoginFn = func(string, string, string) error { return nil }
	discoverImagesFn = func(string) ([]builder.DockerImage, error) {
		return []builder.DockerImage{{Name: "argus-api"}}, nil
	}
	newRegistryClientFn = func(registry.Config) floatingtags.RegistryClient { return nil }
	refreshCalled := false
	refreshFloatingTagsFn = func(context.Context, floatingtags.RegistryClient, floatingtags.Options) (floatingtags.Report, error) {
		refreshCalled = true
		return floatingtags.Report{Refreshed: 1}, nil
	}
	exitCode := -1
	osExitFn = func(c int) { exitCode = c }

	d := Deps{
		ResolveVersion: func(string) (*version.VersionResult, error) {
			return &version.VersionResult{VersionTag: "2.0.13", BaseVersion: "2.0.13", IsRelease: true}, nil
		},
		Verbose: func() bool { return false },
	}
	cmd := NewPublishCmd(d)
	target := findSubcommand(cmd, "images")
	if target == nil {
		t.Fatal("images sub-command not found")
	}
	// NewPublishCmd resets flag vars; re-apply after building the command.
	publishRegistry = "reg.example.com"
	publishUser = "u"
	publishToken = "p"
	refreshFloatingTags = true
	floatingArtURL = "https://art.example/artifactory"
	floatingRepoKey = "rel-local"

	_ = captureStdout(t, func() { target.Run(target, nil) })

	if !refreshCalled {
		t.Error("expected the floating-tag refresh to run when --refresh-floating-tags is set")
	}
	if exitCode != -1 {
		t.Errorf("exit code = %d, want no exit", exitCode)
	}
}

// TestNewRegistryClientFn_Default exercises the default newRegistryClientFn
// closure, asserting it constructs a non-nil registry client.
func TestNewRegistryClientFn_Default(t *testing.T) {
	got := newRegistryClientFn(registry.Config{BaseURL: "https://art.example", RepoKey: "rel-local"})
	if got == nil {
		t.Fatal("newRegistryClientFn returned a nil client")
	}
}
