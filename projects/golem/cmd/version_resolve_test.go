package cmd

import (
	"errors"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/semverplugin"
	"github.com/duplicateguid/golem/projects/golem/internal/version"
)

// fakeResolver records the arguments it was called with and returns canned
// results, standing in for the real plugin subprocess.
type fakeResolver struct {
	calls      int
	gotWorkDir string
	gotOpts    semverplugin.Options
	result     *version.VersionResult
	err        error
}

func (f *fakeResolver) RepoVersion(workDir string, opts semverplugin.Options) (*version.VersionResult, error) {
	f.calls++
	f.gotWorkDir = workDir
	f.gotOpts = opts
	return f.result, f.err
}

func TestResolveVersion(t *testing.T) {
	tests := []struct {
		name          string
		flagValue     string
		envValue      string // "" means the env var is left unset for this case
		setEnv        bool
		result        *version.VersionResult
		resolverErr   error
		wantPrerelase string
		wantErr       bool
		wantTag       string
	}{
		{
			name:          "flag takes precedence over env",
			flagValue:     "alpha",
			envValue:      "beta",
			setEnv:        true,
			result:        &version.VersionResult{VersionTag: "1.2.3-alpha.1.habcdef0", BaseVersion: "1.2.3"},
			wantPrerelase: "alpha",
			wantTag:       "1.2.3-alpha.1.habcdef0",
		},
		{
			name:          "falls back to GOLEM_DEPLOY_PRERELEASE env",
			flagValue:     "",
			envValue:      "beta",
			setEnv:        true,
			result:        &version.VersionResult{VersionTag: "1.2.3-beta.1.habcdef0", BaseVersion: "1.2.3"},
			wantPrerelase: "beta",
			wantTag:       "1.2.3-beta.1.habcdef0",
		},
		{
			name:          "no flag and no env yields empty prerelease",
			flagValue:     "",
			setEnv:        false,
			result:        &version.VersionResult{VersionTag: "1.2.3", BaseVersion: "1.2.3", IsRelease: true},
			wantPrerelase: "",
			wantTag:       "1.2.3",
		},
		{
			name:        "resolver error is surfaced",
			flagValue:   "",
			setEnv:      false,
			resolverErr: errors.New("golem-semver repo-version failed: boom"),
			wantErr:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeResolver{result: tt.result, err: tt.resolverErr}
			stubResolver(t, fake)
			prereleaseName = tt.flagValue
			if tt.setEnv {
				t.Setenv("GOLEM_DEPLOY_PRERELEASE", tt.envValue)
			}

			got, err := resolveVersion("/work/dir")

			if tt.wantErr {
				if err == nil {
					t.Fatal("resolveVersion() expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveVersion() error: %v", err)
			}
			assertResolved(t, fake, got, "/work/dir", tt.wantPrerelase, tt.wantTag)
		})
	}
}

// assertResolved checks the arguments the resolver received and the version
// resolveVersion returned.
func assertResolved(t *testing.T, fake *fakeResolver, got *version.VersionResult, wantWorkDir, wantPrerelease, wantTag string) {
	t.Helper()
	if fake.gotWorkDir != wantWorkDir {
		t.Errorf("workDir = %q, want %q", fake.gotWorkDir, wantWorkDir)
	}
	if fake.gotOpts.PrereleaseName != wantPrerelease {
		t.Errorf("PrereleaseName = %q, want %q", fake.gotOpts.PrereleaseName, wantPrerelease)
	}
	if got.VersionTag != wantTag {
		t.Errorf("VersionTag = %q, want %q", got.VersionTag, wantTag)
	}
}

// resetVersionCache discards memoised versions so a result cached by an
// earlier test cannot leak into the next.
func resetVersionCache() {
	versionCache.Clear()
}

// stubResolver installs fake as the semver client with an empty version cache
// and no prerelease name, restoring everything when the test ends. The env var
// is always set explicitly so the effective prerelease is deterministic
// regardless of the ambient environment.
func stubResolver(t *testing.T, fake *fakeResolver) {
	t.Helper()
	origFlag, origNew := prereleaseName, newSemverClient
	t.Cleanup(func() {
		prereleaseName, newSemverClient = origFlag, origNew
		resetVersionCache()
	})
	resetVersionCache()
	prereleaseName = ""
	t.Setenv("GOLEM_DEPLOY_PRERELEASE", "")
	newSemverClient = func() versionResolver { return fake }
}

func TestResolveVersion_Memoises(t *testing.T) {
	tests := []struct {
		name      string
		second    func(t *testing.T) string // prepares the second call; returns its workDir
		wantCalls int
	}{
		{"same workDir and prerelease reuses the result", func(*testing.T) string { return "/a" }, 1},
		{"different workDir resolves again", func(*testing.T) string { return "/b" }, 2},
		{"different prerelease resolves again", func(t *testing.T) string {
			t.Setenv("GOLEM_DEPLOY_PRERELEASE", "beta")
			return "/a"
		}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeResolver{result: &version.VersionResult{VersionTag: "1.2.3", BaseVersion: "1.2.3", IsRelease: true}}
			stubResolver(t, fake)

			if _, err := resolveVersion("/a"); err != nil {
				t.Fatalf("first resolveVersion() error: %v", err)
			}
			got, err := resolveVersion(tt.second(t))
			if err != nil {
				t.Fatalf("second resolveVersion() error: %v", err)
			}
			if got.VersionTag != "1.2.3" {
				t.Errorf("VersionTag = %q, want 1.2.3", got.VersionTag)
			}
			if fake.calls != tt.wantCalls {
				t.Errorf("resolver calls = %d, want %d", fake.calls, tt.wantCalls)
			}
		})
	}
}

func TestResolveVersion_DoesNotCacheErrors(t *testing.T) {
	fake := &fakeResolver{err: errors.New("boom")}
	stubResolver(t, fake)

	if _, err := resolveVersion("/a"); err == nil {
		t.Fatal("resolveVersion() = nil error, want the resolver error")
	}
	fake.err = nil
	fake.result = &version.VersionResult{VersionTag: "1.2.3"}
	got, err := resolveVersion("/a")
	if err != nil {
		t.Fatalf("resolveVersion() after recovery error: %v", err)
	}
	if got.VersionTag != "1.2.3" || fake.calls != 2 {
		t.Errorf("got %q after %d calls, want 1.2.3 after 2", got.VersionTag, fake.calls)
	}
}

func TestResolveVersion_DoesNotCacheNilResult(t *testing.T) {
	fake := &fakeResolver{}
	stubResolver(t, fake)

	for range 2 {
		if got, err := resolveVersion("/a"); got != nil || err != nil {
			t.Fatalf("resolveVersion() = %v, %v; want nil, nil", got, err)
		}
	}
	if fake.calls != 2 {
		t.Errorf("resolver calls = %d, want 2", fake.calls)
	}
}

func TestResolveVersion_CachedResultIsIsolatedFromCallers(t *testing.T) {
	fake := &fakeResolver{result: &version.VersionResult{VersionTag: "1.2.3"}}
	stubResolver(t, fake)

	first, err := resolveVersion("/a")
	if err != nil {
		t.Fatalf("resolveVersion() error: %v", err)
	}
	first.VersionTag = "mutated"
	fake.result.VersionTag = "mutated"

	second, err := resolveVersion("/a")
	if err != nil {
		t.Fatalf("resolveVersion() error: %v", err)
	}
	if second.VersionTag != "1.2.3" {
		t.Errorf("cached VersionTag = %q, want 1.2.3", second.VersionTag)
	}
}
