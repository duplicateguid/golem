package updater

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/spf13/viper"
)

// resetConfig clears viper state and sets up a temporary config directory.
func resetConfig(t *testing.T) string {
	t.Helper()
	viper.Reset()

	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, ".golem")
	if err := os.MkdirAll(cfgDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Write a minimal config so viper can load it.
	cfgPath := filepath.Join(cfgDir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("auto-update: false\n"), 0644); err != nil {
		t.Fatal(err)
	}

	viper.SetConfigName("config")
	viper.SetConfigType("yaml")
	viper.AddConfigPath(cfgDir)
	viper.SetDefault("auto-update", false)
	viper.SetDefault("last-update-check", "")
	viper.SetDefault("completion-file", "")
	_ = viper.ReadInConfig()

	return cfgDir
}

// stubRunCommand replaces runCommand for the duration of a test.
func stubRunCommand(t *testing.T, fn func(string, ...string) ([]byte, error)) {
	t.Helper()
	orig := runCommand
	runCommand = fn
	t.Cleanup(func() { runCommand = orig })
}

// stubRunCompletionCommand replaces runCompletionCommand for a test.
func stubRunCompletionCommand(t *testing.T, out []byte, err error) {
	t.Helper()
	orig := runCompletionCommand
	runCompletionCommand = func(string, ...string) ([]byte, error) { return out, err }
	t.Cleanup(func() { runCompletionCommand = orig })
}

// stubRunCommandPassthrough replaces runCommandPassthrough for a test.
func stubRunCommandPassthrough(t *testing.T, fn func(string, ...string) error) {
	t.Helper()
	orig := runCommandPassthrough
	runCommandPassthrough = fn
	t.Cleanup(func() { runCommandPassthrough = orig })
}

// stubLookPath replaces lookPath for the duration of a test.
func stubLookPath(t *testing.T, fn func(string) (string, error)) {
	t.Helper()
	orig := lookPath
	lookPath = fn
	t.Cleanup(func() { lookPath = orig })
}

// stubRename replaces osRename for the duration of a test.
func stubRename(t *testing.T, fn func(string, string) error) {
	t.Helper()
	orig := osRename
	osRename = fn
	t.Cleanup(func() { osRename = orig })
}

// noopReplace neutralises the two filesystem effects of the final placement --
// creating the staging directory and renaming into place -- so that tests
// exercising the surrounding logic never write to the real install directory.
//
// It replaces the former noopRemoveFile, which served the same purpose when
// the destructive step was an unlink of the running binary.
func noopReplace(t *testing.T) {
	t.Helper()
	stubMkdirTemp(t, t.TempDir())
	stubRename(t, func(string, string) error { return nil })
}

// stubChmodFile replaces chmodFile for the duration of a test.
func stubChmodFile(t *testing.T, fn func(string, os.FileMode) error) {
	t.Helper()
	orig := chmodFile
	chmodFile = fn
	t.Cleanup(func() { chmodFile = orig })
}

// noopChmodFile stubs chmodFile to do nothing.
func noopChmodFile(t *testing.T) {
	t.Helper()
	stubChmodFile(t, func(string, os.FileMode) error { return nil })
}

func TestCheckAndUpdate_SkipsDevBuild(t *testing.T) {
	resetConfig(t)

	for _, ver := range []string{"dev", ""} {
		_, err := CheckAndUpdate(ver)
		if err != nil {
			t.Errorf("expected nil for version %q, got %v", ver, err)
		}
	}
}

func TestCheckAndUpdate_SkipsWhenDisabled(t *testing.T) {
	resetConfig(t)
	// auto-update defaults to false, so CheckAndUpdate should skip.

	_, err := CheckAndUpdate("3.1.0")
	if err != nil {
		t.Errorf("expected nil when auto-update disabled, got %v", err)
	}
}

func TestCheckAndUpdate_SkipsWhenCheckedRecently(t *testing.T) {
	resetConfig(t)
	viper.Set("auto-update", true)
	viper.Set("last-update-check", time.Now().Format(time.RFC3339))

	// Even with a mock that would return a newer version, it should skip.
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		t.Fatal("should not have called gh")
		return nil, nil
	})

	_, err := CheckAndUpdate("3.1.0")
	if err != nil {
		t.Errorf("expected nil when recently checked, got %v", err)
	}
}

func TestCheckAndUpdate_AlreadyUpToDate(t *testing.T) {
	resetConfig(t)
	viper.Set("auto-update", true)

	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		// Return same version as current.
		return []byte("3.1.0\n"), nil
	})

	_, err := CheckAndUpdate("3.1.0")
	if err != nil {
		t.Errorf("expected nil when up to date, got %v", err)
	}
}

func TestCheckAndUpdate_NewerAvailable(t *testing.T) {
	attestEverything(t)
	resetConfig(t)
	viper.Set("auto-update", true)

	// Ensure the gh guard passes even when gh is not installed.
	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	ghAPICalled := false
	downloadCalled := false

	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		ghAPICalled = true
		// Return a newer version for the API call.
		return []byte("3.2.0\n"), nil
	})

	noopReplace(t)
	noopChmodFile(t)
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		downloadCalled = true
		return nil
	})

	tag, err := CheckAndUpdate("3.1.0")
	if err != ErrUpdateApplied {
		t.Errorf("expected ErrUpdateApplied, got %v", err)
	}
	if tag == "" {
		t.Error("expected non-empty tag on update")
	}
	if !ghAPICalled {
		t.Error("expected gh API to be called")
	}
	if !downloadCalled {
		t.Error("expected download to be called")
	}
}

func TestIsNewer(t *testing.T) {
	tests := []struct {
		current string
		latest  string
		want    bool
	}{
		{"3.1.0", "3.2.0", true},
		{"3.1.0", "3.1.0", false},
		{"3.2.0", "3.1.0", false},
		{"3.1.0", "4.0.0", true},
		{"3.1.0", "3.1.1", true},
		// Pre-release of same version is NOT newer than the release.
		{"3.1.0", "3.1.0-alpha.1", false},
		// But a pre-release IS newer than a release of a lower version.
		{"3.0.0", "3.1.0-alpha.1", true},
		// A release IS newer than a pre-release of the same version.
		{"3.1.0-alpha.1", "3.1.0", true},
		{"", "3.1.0", false},
		{"3.1.0", "", false},
	}

	for _, tt := range tests {
		got := isNewer(tt.current, tt.latest)
		if got != tt.want {
			t.Errorf("isNewer(%q, %q) = %v, want %v", tt.current, tt.latest, got, tt.want)
		}
	}
}

func TestCompareSemver(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "2.0.0", -1},
		{"2.0.0", "1.0.0", 1},
		{"1.0.0", "1.0.0", 0},
		{"1.2.3", "1.2.4", -1},
		{"1.2.4", "1.2.3", 1},
		{"1.3.0", "1.2.9", 1},
		// Pre-release vs release (same base): release wins.
		{"1.0.0-alpha.1", "1.0.0", -1},
		{"1.0.0", "1.0.0-rc.1", 1},
		// Pre-release vs pre-release (same base): compare identifiers.
		{"1.0.0-alpha.1", "1.0.0-alpha.2", -1},
		{"1.0.0-alpha.1", "1.0.0-beta.1", -1},
		{"1.0.0-rc.1", "1.0.0-alpha.1", 1},
		// Pre-release with different base version: base version dominates.
		{"1.0.0-rc.1", "2.0.0-alpha.1", -1},
		// Dev build identifier (with commit hash suffix).
		{"4.2.0-alpha.5.h3b51683d", "4.2.0", -1},
		{"4.2.0-alpha.5.h3b51683d", "4.2.0-rc.1", -1},
	}

	for _, tt := range tests {
		got := compareSemver(tt.a, tt.b)
		if got != tt.want {
			t.Errorf("compareSemver(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestParseSemver(t *testing.T) {
	tests := []struct {
		input string
		want  semver
	}{
		{"3.1.0", semver{3, 1, 0, ""}},
		{"1.2.3-alpha.1", semver{1, 2, 3, "alpha.1"}},
		{"3.0.0", semver{3, 0, 0, ""}},
		{"4.2.0-alpha.5.h3b51683d", semver{4, 2, 0, "alpha.5.h3b51683d"}},
		// The release action preserves a "v" prefix when a tag carries one, so
		// such a tag must not parse as major 0 and vanish from major-line
		// comparisons.
		{"v5.0.0", semver{5, 0, 0, ""}},
		{"v4.2.0-alpha.1", semver{4, 2, 0, "alpha.1"}},
	}

	for _, tt := range tests {
		got := parseSemver(tt.input)
		if got != tt.want {
			t.Errorf("parseSemver(%q) = %v, want %v", tt.input, got, tt.want)
		}
	}
}

func TestBinaryPattern(t *testing.T) {
	// On the current platform, just verify it returns a non-empty string.
	p := binaryPattern()
	if p == "" {
		t.Error("expected non-empty binary pattern")
	}
}

func TestLastUpdateCheckRoundTrip(t *testing.T) {
	resetConfig(t)

	// Initially should be zero.
	if last := config.LastUpdateCheck(); !last.IsZero() {
		t.Errorf("expected zero time initially, got %v", last)
	}

	now := time.Now().Truncate(time.Second)
	config.SetLastUpdateCheck(now)

	got := config.LastUpdateCheck()
	if !got.Equal(now) {
		t.Errorf("round-trip failed: set %v, got %v", now, got)
	}
}

func TestForceUpdate_SkipsDevBuild(t *testing.T) {
	resetConfig(t)

	for _, ver := range []string{"dev", ""} {
		_, err := ForceUpdate(ver, false)
		if err != nil {
			t.Errorf("expected nil for version %q, got %v", ver, err)
		}
	}
}

func TestForceUpdate_WorksWhenAutoUpdateDisabled(t *testing.T) {
	attestEverything(t)
	resetConfig(t)
	// auto-update is false by default; ForceUpdate should still proceed.

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	ghAPICalled := false
	downloadCalled := false

	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		ghAPICalled = true
		return []byte("3.2.0\n"), nil
	})

	noopReplace(t)
	noopChmodFile(t)
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		downloadCalled = true
		return nil
	})

	tag, err := ForceUpdate("3.1.0", false)
	if err != ErrUpdateApplied {
		t.Errorf("expected ErrUpdateApplied, got %v", err)
	}
	if tag == "" {
		t.Error("expected non-empty tag on update")
	}
	if !ghAPICalled {
		t.Error("expected gh API to be called")
	}
	if !downloadCalled {
		t.Error("expected download to be called")
	}
}

func TestForceUpdate_IgnoresThrottle(t *testing.T) {
	attestEverything(t)
	resetConfig(t)
	// Set last-update-check to now so throttle would normally block.
	viper.Set("last-update-check", time.Now().Format(time.RFC3339))

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	ghAPICalled := false

	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		ghAPICalled = true
		return []byte("3.2.0\n"), nil
	})

	noopReplace(t)
	noopChmodFile(t)
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		return nil
	})

	_, err := ForceUpdate("3.1.0", false)
	if err != ErrUpdateApplied {
		t.Errorf("expected ErrUpdateApplied, got %v", err)
	}
	if !ghAPICalled {
		t.Error("expected gh API to be called despite recent check")
	}
}

// --- Tests for new helpers ---

func TestLatestPreReleaseTag(t *testing.T) {
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("3.2.0-rc.1\n"), nil
	})

	tag, err := latestPreReleaseTag()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tag != "3.2.0-rc.1" {
		t.Errorf("expected 3.2.0-rc.1, got %q", tag)
	}
}

func TestLatestPreReleaseTag_NoneFound(t *testing.T) {
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("null\n"), nil
	})

	_, err := latestPreReleaseTag()
	if err == nil {
		t.Error("expected error when no prerelease found")
	}
}

func TestReleaseExists_Found(t *testing.T) {
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("3.1.0\n"), nil
	})

	err := releaseExists("3.1.0")
	if err != nil {
		t.Errorf("expected nil, got %v", err)
	}
}

func TestReleaseExists_NotFound(t *testing.T) {
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("Not Found\n"), fmt.Errorf("exit status 1")
	})

	err := releaseExists("99.99.99")
	if err == nil {
		t.Error("expected error for non-existent release")
	}
}

func TestFetchReleaseBody(t *testing.T) {
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("## What's Changed\n- Fix bug\n"), nil
	})

	body, err := FetchReleaseBody("3.2.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if body != "## What's Changed\n- Fix bug" {
		t.Errorf("unexpected body: %q", body)
	}
}

func TestForceUpdatePrerelease_NewerAvailable(t *testing.T) {
	attestEverything(t)
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	callCount := 0
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		callCount++
		// First call: latestPreReleaseTag
		if callCount == 1 {
			return []byte("3.3.0-rc.1\n"), nil
		}
		// Second call: latestReleaseTag (stable)
		return []byte("3.2.0\n"), nil
	})

	noopReplace(t)
	noopChmodFile(t)
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		return nil
	})

	tag, err := ForceUpdatePrerelease("3.1.0", false)
	if err != ErrUpdateApplied {
		t.Errorf("expected ErrUpdateApplied, got %v", err)
	}
	if tag != "3.3.0-rc.1" {
		t.Errorf("expected tag 3.3.0-rc.1, got %q", tag)
	}
}

func TestForceUpdatePrerelease_NotNewerThanStable(t *testing.T) {
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	callCount := 0
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		callCount++
		if callCount == 1 {
			// prerelease tag
			return []byte("3.1.0-rc.1\n"), nil
		}
		// stable tag
		return []byte("3.2.0\n"), nil
	})

	_, err := ForceUpdatePrerelease("3.1.0", false)
	if err == nil {
		t.Error("expected error when prerelease is not newer than stable")
	}
}

func TestForceUpdateToVersion_Exists(t *testing.T) {
	attestEverything(t)
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("3.0.0\n"), nil
	})

	noopReplace(t)
	noopChmodFile(t)
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		return nil
	})

	tag, err := ForceUpdateToVersion("3.1.0", "3.0.0")
	if err != ErrUpdateApplied {
		t.Errorf("expected ErrUpdateApplied, got %v", err)
	}
	if tag != "3.0.0" {
		t.Errorf("expected tag 3.0.0, got %q", tag)
	}
}

func TestForceUpdateToVersion_NotFound(t *testing.T) {
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("Not Found\n"), fmt.Errorf("exit status 1")
	})

	_, err := ForceUpdateToVersion("3.1.0", "99.99.99")
	if err == nil {
		t.Error("expected error for non-existent version")
	}
}

// ---------- Additional tests for expanded coverage ----------

func TestCheckAndUpdate_GhNotOnPath(t *testing.T) {
	resetConfig(t)
	viper.Set("auto-update", true)

	stubLookPath(t, func(file string) (string, error) {
		return "", fmt.Errorf("not found")
	})

	tag, err := CheckAndUpdate("3.1.0")
	if err != nil {
		t.Errorf("expected nil (non-fatal), got %v", err)
	}
	if tag != "" {
		t.Errorf("expected empty tag, got %q", tag)
	}
}

func TestCheckAndUpdate_LatestReleaseTagFails(t *testing.T) {
	resetConfig(t)
	viper.Set("auto-update", true)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("network error"), fmt.Errorf("exit status 1")
	})

	tag, err := CheckAndUpdate("3.1.0")
	if err != nil {
		t.Errorf("expected nil (non-fatal), got %v", err)
	}
	if tag != "" {
		t.Errorf("expected empty tag, got %q", tag)
	}
}

func TestCheckAndUpdate_DownloadFails(t *testing.T) {
	resetConfig(t)
	viper.Set("auto-update", true)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("4.0.0\n"), nil
	})

	noopReplace(t)
	noopChmodFile(t)
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		return fmt.Errorf("download failed")
	})

	tag, err := CheckAndUpdate("3.1.0")
	// Download failure is non-fatal; returns nil error and empty tag.
	if err != nil {
		t.Errorf("expected nil (non-fatal), got %v", err)
	}
	if tag != "" {
		t.Errorf("expected empty tag after download failure, got %q", tag)
	}
}

func TestForceUpdate_GhNotOnPath(t *testing.T) {
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "", fmt.Errorf("not found")
	})

	tag, err := ForceUpdate("3.1.0", false)
	// ForceUpdate still uses the silent skip path for missing gh.
	if err != nil {
		t.Errorf("expected nil, got %v", err)
	}
	if tag != "" {
		t.Errorf("expected empty tag, got %q", tag)
	}
}

func TestForceUpdate_AlreadyUpToDate(t *testing.T) {
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("3.1.0\n"), nil
	})

	tag, err := ForceUpdate("3.1.0", false)
	if err != nil {
		t.Errorf("expected nil when already up to date, got %v", err)
	}
	if tag != "" {
		t.Errorf("expected empty tag, got %q", tag)
	}
}

func TestForceUpdatePrerelease_SkipsDevBuild(t *testing.T) {
	resetConfig(t)

	for _, ver := range []string{"dev", ""} {
		tag, err := ForceUpdatePrerelease(ver, false)
		if ver == "" && err != nil {
			t.Errorf("expected nil for version %q, got %v", ver, err)
		}
		if tag != "" {
			t.Errorf("expected empty tag for version %q, got %q", ver, tag)
		}
	}
}

func TestForceUpdatePrerelease_GhNotOnPath(t *testing.T) {
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "", fmt.Errorf("not found")
	})

	_, err := ForceUpdatePrerelease("3.1.0", false)
	if err == nil {
		t.Error("expected error when gh not on PATH")
	}
}

func TestForceUpdateToVersion_SkipsDevBuild(t *testing.T) {
	resetConfig(t)

	for _, ver := range []string{"dev", ""} {
		tag, err := ForceUpdateToVersion(ver, "3.0.0")
		if err != nil {
			t.Errorf("expected nil for version %q, got %v", ver, err)
		}
		if tag != "" {
			t.Errorf("expected empty tag for version %q, got %q", ver, tag)
		}
	}
}

func TestForceUpdateToVersion_GhNotOnPath(t *testing.T) {
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "", fmt.Errorf("not found")
	})

	_, err := ForceUpdateToVersion("3.1.0", "3.0.0")
	if err == nil {
		t.Error("expected error when gh not on PATH")
	}
}

func TestForceUpdateToVersion_DownloadFails(t *testing.T) {
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("3.0.0\n"), nil
	})

	noopReplace(t)
	noopChmodFile(t)
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		return fmt.Errorf("download error")
	})

	_, err := ForceUpdateToVersion("3.1.0", "3.0.0")
	if err == nil {
		t.Error("expected error when download fails")
	}
}

func TestLatestReleaseTag_Success(t *testing.T) {
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("3.5.0\n"), nil
	})

	tag, err := latestReleaseTag()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tag != "3.5.0" {
		t.Errorf("expected 3.5.0, got %q", tag)
	}
}

func TestLatestReleaseTag_EmptyTag(t *testing.T) {
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("  \n"), nil
	})

	_, err := latestReleaseTag()
	if err == nil {
		t.Error("expected error for empty tag")
	}
}

func TestLatestReleaseTag_CommandFails(t *testing.T) {
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("err"), fmt.Errorf("exit 1")
	})

	_, err := latestReleaseTag()
	if err == nil {
		t.Error("expected error when command fails")
	}
}

func TestReleaseExists_EmptyResult(t *testing.T) {
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("  \n"), nil
	})

	err := releaseExists("3.0.0")
	if err == nil {
		t.Error("expected error for empty result")
	}
}

func TestFetchReleaseBody_Error(t *testing.T) {
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return nil, fmt.Errorf("api error")
	})

	_, err := FetchReleaseBody("3.0.0")
	if err == nil {
		t.Error("expected error")
	}
}

func TestParseSemver_Malformed(t *testing.T) {
	tests := []struct {
		input string
		want  semver
	}{
		{"not-a-version", semver{0, 0, 0, "a-version"}},
		{"1.2", semver{1, 2, 0, ""}},
		{"", semver{0, 0, 0, ""}},
	}
	for _, tt := range tests {
		got := parseSemver(tt.input)
		if got != tt.want {
			t.Errorf("parseSemver(%q) = %v, want %v", tt.input, got, tt.want)
		}
	}
}

func TestIsNewer_PrereleaseSuffix(t *testing.T) {
	// A pre-release of a higher base version is newer.
	if !isNewer("3.1.0", "3.2.0-rc.1") {
		t.Error("3.2.0-rc.1 should be newer than 3.1.0 (higher base version)")
	}
	// A release is newer than any pre-release of the same base version.
	if isNewer("3.2.0", "3.2.0-rc.1") {
		t.Error("3.2.0-rc.1 should NOT be newer than 3.2.0 (release > prerelease)")
	}
	// A dev build pre-release should see a stable release of the same base as newer.
	if !isNewer("4.2.0-alpha.5.h3b51683d", "4.2.0") {
		t.Error("4.2.0 should be newer than 4.2.0-alpha.5.h3b51683d (release > prerelease)")
	}
	// A dev build pre-release should see a higher pre-release identifier as newer.
	if !isNewer("4.2.0-alpha.1", "4.2.0-rc.1") {
		t.Error("4.2.0-rc.1 should be newer than 4.2.0-alpha.1")
	}
}

func TestLatestPreReleaseTag_CommandFails(t *testing.T) {
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("error"), fmt.Errorf("exit 1")
	})

	_, err := latestPreReleaseTag()
	if err == nil {
		t.Error("expected error when command fails")
	}
}

// ---------- defaultRunCommand / defaultRunCommandPassthrough ----------

func TestDefaultRunCommand(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		out, err := defaultRunCommand("echo", "hello")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := strings.TrimSpace(string(out)); got != "hello" {
			t.Errorf("output = %q, want %q", got, "hello")
		}
	})

	t.Run("error", func(t *testing.T) {
		_, err := defaultRunCommand("false")
		if err == nil {
			t.Error("expected error from 'false' command, got nil")
		}
	})
}

func TestDefaultRunCommandPassthrough(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		if err := defaultRunCommandPassthrough("true"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("error", func(t *testing.T) {
		if err := defaultRunCommandPassthrough("false"); err == nil {
			t.Error("expected error from 'false' command, got nil")
		}
	})
}

// ---------- regenerateCompletion ----------

func TestRegenerateCompletion_ErrorPaths(t *testing.T) {
	// The filesystem failures use path nesting rather than chmod so they are
	// produced under uid 0 too, where CI runs.
	tests := []struct {
		name    string
		setup   func(t *testing.T) string // returns completion-file dest
		cmdFail bool                      // whether runCommand should fail
	}{
		{
			name: "command returns error",
			setup: func(t *testing.T) string {
				t.Helper()
				return filepath.Join(t.TempDir(), "comp", "gol.bash")
			},
			cmdFail: true,
		},
		{
			name: "mkdir fails",
			setup: func(t *testing.T) string {
				t.Helper()
				// A regular file where a parent directory must go: ENOTDIR.
				blocker := filepath.Join(t.TempDir(), "blocker")
				if err := os.WriteFile(blocker, []byte("not a directory"), 0644); err != nil {
					t.Fatal(err)
				}
				return filepath.Join(blocker, "subdir", "gol.bash")
			},
		},
		{
			name: "write file fails",
			setup: func(t *testing.T) string {
				t.Helper()
				// A directory at the destination path: the write hits EISDIR.
				dest := filepath.Join(t.TempDir(), "gol.bash")
				if err := os.Mkdir(dest, 0755); err != nil {
					t.Fatal(err)
				}
				return dest
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetConfig(t)
			dest := tt.setup(t)
			viper.Set("completion-file", dest)

			if tt.cmdFail {
				stubRunCompletionCommand(t, nil, fmt.Errorf("command failed"))
			} else {
				stubRunCompletionCommand(t, []byte(testCompletion), nil)
			}

			// Must not panic regardless of error path.
			regenerateCompletion()
		})
	}
}

// ---------- ForceUpdatePrerelease edge cases ----------

func TestForceUpdatePrerelease_LatestStableTagFails(t *testing.T) {
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	callCount := 0
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		callCount++
		if callCount == 1 {
			return []byte("3.3.0-rc.1\n"), nil
		}
		return nil, fmt.Errorf("api error")
	})

	_, err := ForceUpdatePrerelease("3.1.0", false)
	if err == nil {
		t.Fatal("expected error when stable tag lookup fails")
	}
	if !strings.Contains(err.Error(), "could not determine latest stable release") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestForceUpdatePrerelease_DownloadFails(t *testing.T) {
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	callCount := 0
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		callCount++
		if callCount == 1 {
			return []byte("3.3.0-rc.1\n"), nil
		}
		return []byte("3.2.0\n"), nil
	})

	noopReplace(t)
	noopChmodFile(t)
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		return fmt.Errorf("download failed")
	})

	_, err := ForceUpdatePrerelease("3.1.0", false)
	if err == nil {
		t.Fatal("expected error when download fails")
	}
	if !strings.Contains(err.Error(), "download failed") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestForceUpdatePrerelease_PreTagFetchFails(t *testing.T) {
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return nil, fmt.Errorf("gh api failed")
	})

	_, err := ForceUpdatePrerelease("3.1.0", false)
	if err == nil {
		t.Fatal("expected error when prerelease tag lookup fails")
	}
}

func TestForceUpdatePrerelease_PreNotNewerThanStable(t *testing.T) {
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	callCount := 0
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		callCount++
		if callCount == 1 {
			// latestPreReleaseTag returns 3.2.0-rc.1
			return []byte("3.2.0-rc.1\n"), nil
		}
		// latestReleaseTag returns 3.3.0 (stable is NEWER than prerelease)
		return []byte("3.3.0\n"), nil
	})

	_, err := ForceUpdatePrerelease("3.1.0", false)
	if err == nil {
		t.Fatal("expected error when prerelease is not newer than stable")
	}
	if !strings.Contains(err.Error(), "not newer than latest stable") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestForceUpdatePrerelease_DevBuildUpdatesToPrerelease(t *testing.T) {
	attestEverything(t)
	// When the user runs "task dev" and then "gol update --latest-prerelease",
	// the update should succeed even though the local dev build has a similar
	// or higher pre-release ordinal than the GitHub pre-release.
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	callCount := 0
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		callCount++
		if callCount == 1 {
			// latestPreReleaseTag returns 4.2.0-rc.1
			return []byte("4.2.0-rc.1\n"), nil
		}
		// latestReleaseTag returns 4.1.0 (stable is older than prerelease)
		return []byte("4.1.0\n"), nil
	})

	noopReplace(t)
	noopChmodFile(t)
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		return nil
	})

	// Dev build version that would previously block the update.
	tag, err := ForceUpdatePrerelease("4.2.0-alpha.5.h3b51683d", false)
	if err != ErrUpdateApplied {
		t.Fatalf("expected ErrUpdateApplied, got %v", err)
	}
	if tag != "4.2.0-rc.1" {
		t.Errorf("expected tag 4.2.0-rc.1, got %q", tag)
	}
}

func TestRegenerateCompletion_Success(t *testing.T) {
	resetConfig(t)
	dest := filepath.Join(t.TempDir(), "comp", "gol.bash")
	viper.Set("completion-file", dest)

	stubRunCompletionCommand(t, []byte(testCompletion), nil)

	regenerateCompletion()

	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("expected completion file to be written: %v", err)
	}
	if string(data) != testCompletion {
		t.Errorf("unexpected content: %q", string(data))
	}
}

func TestResolveExecutable_ReturnsPath(t *testing.T) {
	p, err := resolveExecutable()
	if err != nil {
		t.Fatalf("resolveExecutable failed: %v", err)
	}
	if p == "" {
		t.Error("expected non-empty executable path")
	}
}

func TestBinaryPattern_NonEmpty(t *testing.T) {
	p := binaryPattern()
	if p == "" {
		t.Error("expected non-empty binary pattern")
	}
	if runtime.GOOS == "linux" && p != "gol" {
		t.Errorf("expected 'gol' on linux, got %q", p)
	}
}

func TestDownloadRelease_SetsExecutablePermission(t *testing.T) {
	attestEverything(t)
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})
	noopReplace(t)
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		return nil
	})

	var chmodPath string
	var chmodMode os.FileMode
	stubChmodFile(t, func(path string, mode os.FileMode) error {
		chmodPath = path
		chmodMode = mode
		return nil
	})

	err := downloadRelease("v3.2.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if runtime.GOOS != "windows" {
		if chmodPath == "" {
			t.Fatal("expected chmod to be called")
		}
		if chmodMode != 0755 {
			t.Errorf("expected mode 0755, got %04o", chmodMode)
		}
	}
}

func TestDownloadRelease_ChmodError(t *testing.T) {
	attestEverything(t)
	if runtime.GOOS == "windows" {
		t.Skip("chmod not called on windows")
	}
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})
	noopReplace(t)
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		return nil
	})
	stubChmodFile(t, func(string, os.FileMode) error {
		return fmt.Errorf("permission denied")
	})

	err := downloadRelease("v3.2.0")
	if err == nil {
		t.Fatal("expected error when chmod fails")
	}
	if !strings.Contains(err.Error(), "executable permission") {
		t.Errorf("expected executable permission error, got: %v", err)
	}
}

// ---------- needsSudo tests ----------

func TestNeedsSudo(t *testing.T) {
	tests := []struct {
		dir  string
		want bool
	}{
		{"/usr/bin", true},
		{"/usr/local/bin", true},
		{"/usr/share/something", true},
		{"/home/user/bin", false},
		{"/tmp/golem", false},
		{"./bin", false},
	}
	for _, tt := range tests {
		if got := needsSudo(tt.dir); got != tt.want {
			t.Errorf("needsSudo(%q) = %v, want %v", tt.dir, got, tt.want)
		}
	}
}

// ---------- downloadReleaseWithSudo tests ----------

func TestDownloadReleaseWithSudo_Success(t *testing.T) {
	attestEverything(t)
	if runtime.GOOS == "windows" {
		t.Skip("sudo tests not applicable on Windows")
	}

	tmpDir := t.TempDir()
	origMkdir := osMkdirTemp
	osMkdirTemp = func(dir, pattern string) (string, error) { return tmpDir, nil }
	t.Cleanup(func() { osMkdirTemp = origMkdir })

	removedAll := false
	origRemoveAll := osRemoveAll
	osRemoveAll = func(path string) error { removedAll = true; return nil }
	t.Cleanup(func() { osRemoveAll = origRemoveAll })

	var passthroughCalls []string
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		call := name + " " + strings.Join(args, " ")
		passthroughCalls = append(passthroughCalls, call)
		if name == "gh" {
			// Simulate gh creating the binary in the temp dir.
			binaryPath := filepath.Join(tmpDir, "gol")
			if err := os.WriteFile(binaryPath, []byte("binary"), 0644); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	})

	t.Setenv("USER", "testuser")

	err := downloadReleaseWithSudo("v3.2.0", "/usr/bin/gol", "/usr/bin", "gol")
	if err != nil {
		t.Fatalf("expected nil error, got %v", err)
	}

	if len(passthroughCalls) != 3 {
		t.Fatalf("expected 3 passthrough calls, got %d: %v", len(passthroughCalls), passthroughCalls)
	}
	if !strings.Contains(passthroughCalls[0], "gh release download") {
		t.Errorf("first call should be gh, got %q", passthroughCalls[0])
	}
	if !strings.Contains(passthroughCalls[1], "sudo install") {
		t.Errorf("second call should be sudo install, got %q", passthroughCalls[1])
	}
	if !strings.Contains(passthroughCalls[1], "-o testuser") {
		t.Errorf("sudo install should use -o testuser, got %q", passthroughCalls[1])
	}
	// The install stages to a sibling name; the destination changes only here.
	if !strings.Contains(passthroughCalls[2], "sudo mv -f") {
		t.Errorf("third call should move the staged binary into place, got %q", passthroughCalls[2])
	}
	if !removedAll {
		t.Error("expected temp dir to be cleaned up")
	}
}

func TestDownloadReleaseWithSudo_GhFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sudo tests not applicable on Windows")
	}

	tmpDir := t.TempDir()
	origMkdir := osMkdirTemp
	osMkdirTemp = func(dir, pattern string) (string, error) { return tmpDir, nil }
	t.Cleanup(func() { osMkdirTemp = origMkdir })

	origRemoveAll := osRemoveAll
	osRemoveAll = func(path string) error { return nil }
	t.Cleanup(func() { osRemoveAll = origRemoveAll })

	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		if name == "gh" {
			return fmt.Errorf("gh download error")
		}
		return nil
	})

	err := downloadReleaseWithSudo("v3.2.0", "/usr/bin/gol", "/usr/bin", "gol")
	if err == nil {
		t.Fatal("expected error when gh fails")
	}
}

func TestDownloadReleaseWithSudo_SudoInstallFails(t *testing.T) {
	attestEverything(t)
	if runtime.GOOS == "windows" {
		t.Skip("sudo tests not applicable on Windows")
	}

	tmpDir := t.TempDir()
	origMkdir := osMkdirTemp
	osMkdirTemp = func(dir, pattern string) (string, error) { return tmpDir, nil }
	t.Cleanup(func() { osMkdirTemp = origMkdir })

	origRemoveAll := osRemoveAll
	osRemoveAll = func(path string) error { return nil }
	t.Cleanup(func() { osRemoveAll = origRemoveAll })

	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		if name == "sudo" {
			return fmt.Errorf("sudo: password required")
		}
		return nil
	})

	t.Setenv("USER", "testuser")

	err := downloadReleaseWithSudo("v3.2.0", "/usr/bin/gol", "/usr/bin", "gol")
	if err == nil {
		t.Fatal("expected error when sudo fails")
	}
	// The first sudo command is now the staging install, so that is what fails
	// here. Either way the message must promise the install survived.
	if !strings.Contains(err.Error(), "could not stage the new binary") {
		t.Errorf("expected staging error, got: %v", err)
	}
	if !strings.Contains(err.Error(), "still runnable") {
		t.Errorf("expected the message to state the binary survives, got: %v", err)
	}
}

// ---------- comparePrerelease / compareOneID / helpers ----------

func TestComparePrerelease(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		// Both empty (both releases): equal.
		{"", "", 0},
		// Release > pre-release.
		{"", "alpha.1", 1},
		{"alpha.1", "", -1},
		// Identical pre-release.
		{"alpha.1", "alpha.1", 0},
		// Alphabetic ordering of first identifier.
		{"alpha.1", "beta.1", -1},
		{"rc.1", "alpha.1", 1},
		// Numeric ordering of second identifier.
		{"alpha.1", "alpha.2", -1},
		{"alpha.10", "alpha.2", 1},
		// Fewer identifiers < more identifiers (when prefix matches).
		{"alpha.1", "alpha.1.h3b51683d", -1},
		// Numeric < alphanumeric per semver spec.
		{"1", "alpha", -1},
	}
	for _, tt := range tests {
		got := comparePrerelease(tt.a, tt.b)
		if got != tt.want {
			t.Errorf("comparePrerelease(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestCompareOneID(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1", "2", -1},
		{"10", "2", 1},
		{"alpha", "beta", -1},
		{"1", "alpha", -1}, // numeric < alphanumeric
		{"alpha", "1", 1},  // alphanumeric > numeric
		{"abc", "abc", 0},
	}
	for _, tt := range tests {
		got := compareOneID(tt.a, tt.b)
		if got != tt.want {
			t.Errorf("compareOneID(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

// ---------- dev build → stable update ----------

func TestCheckAndUpdate_DevBuildSeesStableAsNewer(t *testing.T) {
	attestEverything(t)
	// A dev build like "4.2.0-alpha.5.h3b51683d" should see stable "4.2.0" as newer.
	resetConfig(t)

	viper.Set("auto-update", true)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		return []byte("4.2.0\n"), nil
	})

	noopReplace(t)
	noopChmodFile(t)
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		return nil
	})

	tag, err := CheckAndUpdate("4.2.0-alpha.5.h3b51683d")
	if err != ErrUpdateApplied {
		t.Fatalf("expected ErrUpdateApplied, got %v", err)
	}
	if tag != "4.2.0" {
		t.Errorf("expected tag 4.2.0, got %q", tag)
	}
}

func TestForceUpdatePrerelease_SameBaseAsCurrentInstalls(t *testing.T) {
	attestEverything(t)
	// Even when the GitHub pre-release has the same base version as the current
	// dev build, --latest-prerelease should install it (no currentVersion check).
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	callCount := 0
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		callCount++
		if callCount == 1 {
			return []byte("4.2.0-alpha.1\n"), nil
		}
		return []byte("4.1.0\n"), nil
	})

	noopReplace(t)
	noopChmodFile(t)
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		return nil
	})

	// Current version has higher ordinal than the pre-release on GitHub,
	// but since we skip the currentVersion check, this should still install.
	tag, err := ForceUpdatePrerelease("4.2.0-alpha.5.h3b51683d", false)
	if err != ErrUpdateApplied {
		t.Fatalf("expected ErrUpdateApplied, got %v", err)
	}
	if tag != "4.2.0-alpha.1" {
		t.Errorf("expected tag 4.2.0-alpha.1, got %q", tag)
	}
}

func TestForceUpdatePrerelease_StableCurrentInstalls(t *testing.T) {
	attestEverything(t)
	// User has a stable release and asks for --latest-prerelease of a higher version.
	resetConfig(t)

	stubLookPath(t, func(file string) (string, error) {
		return "/usr/bin/" + file, nil
	})

	callCount := 0
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		callCount++
		if callCount == 1 {
			return []byte("4.3.0-rc.1\n"), nil
		}
		return []byte("4.2.0\n"), nil
	})

	noopReplace(t)
	noopChmodFile(t)
	stubRunCommandPassthrough(t, func(name string, args ...string) error {
		return nil
	})

	tag, err := ForceUpdatePrerelease("4.2.0", false)
	if err != ErrUpdateApplied {
		t.Fatalf("expected ErrUpdateApplied, got %v", err)
	}
	if tag != "4.3.0-rc.1" {
		t.Errorf("expected tag 4.3.0-rc.1, got %q", tag)
	}
}
