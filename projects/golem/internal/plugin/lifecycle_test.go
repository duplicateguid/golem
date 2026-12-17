package plugin

import (
	"archive/tar"
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/charmbracelet/log"
)

// ---------------------------------------------------------------------------
// shared fixtures
//
// Nothing in this file touches the network or any real plugin directory. The
// code under test downloads a remote tarball, extracts it and executes its
// install hook through `sh -c`, and a failing-first run executes that code
// unfixed — so every path is a t.TempDir() and every asset is served from a
// local httptest server.
// ---------------------------------------------------------------------------

// sourceManifest renders a valid v2 manifest. The hook is quoted because an
// unquoted `install: true` is a YAML bool and will not unmarshal into a string.
func sourceManifest(name, version, hook string) string {
	body := fmt.Sprintf(`apiVersion: golem.udit.ca/v2
name: %s
version: %s
shortDescription: lifecycle probe
golemMajor: 1
examples: ["gol %s"]
command: ./bin/b
`, name, version, name)
	if hook != "" {
		body += fmt.Sprintf("hooks:\n  install: %q\n", hook)
	}
	return body
}

// writePluginSource lays out a local plugin source tree and returns its path.
func writePluginSource(t *testing.T, root, name, version, hook string) string {
	t.Helper()
	dir := filepath.Join(root, "src-"+name)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatalf("creating source dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "b"), []byte("#!/bin/sh\ntrue\n"), 0o755); err != nil {
		t.Fatalf("writing source binary: %v", err)
	}
	writeSourceManifest(t, dir, name, version, hook)
	return dir
}

func writeSourceManifest(t *testing.T, dir, name, version, hook string) {
	t.Helper()
	body := []byte(sourceManifest(name, version, hook))
	if err := os.WriteFile(filepath.Join(dir, ManifestFileName), body, 0o644); err != nil {
		t.Fatalf("writing source manifest: %v", err)
	}
}

// tarGz builds a gzip-compressed tar from a name→content map of regular files.
func tarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)

	for path, content := range files {
		mode := int64(0o644)
		if strings.HasPrefix(path, "bin/") {
			mode = 0o755
		}
		hdr := &tar.Header{Name: path, Mode: mode, Size: int64(len(content)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("writing tar header %s: %v", path, err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatalf("writing tar body %s: %v", path, err)
		}
	}

	if err := tw.Close(); err != nil {
		t.Fatalf("closing tar writer: %v", err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatalf("closing gzip writer: %v", err)
	}
	return buf.Bytes()
}

// pluginTarGz builds a release tarball for a plugin.
func pluginTarGz(t *testing.T, name, version, hook string) []byte {
	t.Helper()
	return tarGz(t, map[string][]byte{
		ManifestFileName: []byte(sourceManifest(name, version, hook)),
		"bin/b":          []byte("#!/bin/sh\ntrue\n"),
	})
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// captureLog redirects the shared logger for the duration of the test.
func captureLog(t *testing.T) func() string {
	t.Helper()
	var buf bytes.Buffer
	prevLevel := log.GetLevel()
	log.SetOutput(&buf)
	log.SetLevel(log.DebugLevel)
	t.Cleanup(func() {
		log.SetOutput(os.Stderr)
		log.SetLevel(prevLevel)
	})
	return buf.String
}

// installedVersion returns the version in the installed manifest, or "" when
// the plugin is absent or its manifest no longer parses.
func installedVersion(t *testing.T, pluginDir, name string) string {
	t.Helper()
	m, err := installedManifestOf(pluginDir, name)
	if err != nil {
		return ""
	}
	return m.Version
}

// serveAsset starts a local server for body and stubs the `gh api` call so
// fetchReleaseAsset resolves it. digest is advertised verbatim as the digest
// GitHub publishes for the asset; an empty digest advertises none, which is how
// a release with no published digest is simulated.
func serveAsset(t *testing.T, body []byte, digest string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	advertiseAsset(t, srv.URL+"/asset.tar.gz", digest)
}

// serveHonestAsset serves body advertising body's own digest.
func serveHonestAsset(t *testing.T, body []byte) {
	t.Helper()
	serveAsset(t, body, "sha256:"+sha256Hex(body))
}

// advertiseAsset stubs `gh api` so fetchReleaseAsset resolves assetURL, and
// `gh release download` so the asset is fetched from it. An empty digest
// lists the placeholder, matching a release whose asset carries no published
// digest.
func advertiseAsset(t *testing.T, assetURL, digest string) {
	t.Helper()
	tag := fmt.Sprintf("v0.0.%d", fixtureTagSeq.Add(1))
	advertiseListing(t, strings.Join([]string{releaseAssetName(), assetURL, cmp.Or(digest, noDigest), tag}, " "))
}

// fixtureTagSeq gives every asset advertiseAsset lists a release of its own,
// so serving another asset never reads as the same release changing.
var fixtureTagSeq atomic.Int64

// advertiseReleaseAsset stubs `gh api` with the listing line queryReleaseAssets
// produces: the asset's name, URL, published digest (the placeholder when
// there is none) and its release's tag.
func advertiseReleaseAsset(t *testing.T, assetURL, digest, tag string) {
	t.Helper()
	advertiseListing(t, strings.Join([]string{releaseAssetName(), assetURL, cmp.Or(digest, noDigest), tag}, " "))
}

// advertiseListing stubs `gh api` to answer with one asset listing line, and
// `gh release download` to fetch that line's asset URL from the local test
// server into the requested --output file.
func advertiseListing(t *testing.T, line string) {
	t.Helper()
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		if name != "gh" {
			return nil, fmt.Errorf("unexpected command %q", name)
		}
		if len(args) > 1 && args[0] == "release" && args[1] == "download" {
			return nil, ghReleaseDownloadFromListing(line, args)
		}
		return []byte(line + "\n"), nil
	})
}

// ghReleaseDownloadFromListing stands in for `gh release download`: it GETs
// the URL of the listing line from the local test server and writes the body
// to the --output argument.
func ghReleaseDownloadFromListing(line string, args []string) error {
	fields := strings.Fields(line)
	out := flagValue(args, "--output")
	if len(fields) < 2 || out == "" {
		return fmt.Errorf("gh release download: no asset URL in %q or no --output in %q", line, args)
	}
	resp, err := http.Get(fields[1])
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	return os.WriteFile(out, body, 0o600)
}

// flagValue returns the value of the "<flag>=<value>" argument in args, or "".
func flagValue(args []string, flag string) string {
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, flag+"="); ok {
			return v
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// `plugin update` must not re-enable a plugin the user disabled
// ---------------------------------------------------------------------------

// TestUpdate_PreservesDisabledState covers that. `internal/preflight/plugin.go`
// states the contract in prose — "Disabling a plugin is a deliberate user
// action, so it is reported distinctly and never re-enabled automatically" —
// and tells the user so in as many words. updateFromLocal and applyReleaseUpdate
// both osRemoveAll the installed directory, destroying the `enabled: false` the
// user wrote, and then write the *upstream* manifest, which carries no enabled
// key at all; IsEnabled treats a nil Enabled as true.
//
// Both source types are driven, because applyReleaseUpdate has the identical
// shape and fixing only updateFromLocal would leave the defect reachable one
// source type over.
func TestUpdate_PreservesDisabledState(t *testing.T) {
	tests := []struct {
		name          string
		sourceType    string
		startDisabled bool
	}{
		{name: "local_disabled_stays_disabled", sourceType: "local", startDisabled: true},
		{name: "local_enabled_stays_enabled", sourceType: "local", startDisabled: false},
		{name: "release_disabled_stays_disabled", sourceType: "release", startDisabled: true},
		{name: "release_enabled_stays_enabled", sourceType: "release", startDisabled: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pluginDir := t.TempDir()
			upgrade := installUpdatableFixture(t, pluginDir, tt.sourceType)

			if tt.startDisabled {
				if err := SetEnabled(pluginDir, "dis", false); err != nil {
					t.Fatalf("SetEnabled(false) error = %v", err)
				}
			}
			assertEnabledOnDisk(t, pluginDir, "dis", !tt.startDisabled)

			upgrade()

			result, err := Update("dis", pluginDir)
			if err != nil {
				t.Fatalf("Update() error = %v", err)
			}
			if result.NewVersion != "1.1.0" {
				t.Fatalf("Update() NewVersion = %q, want 1.1.0 — the update did not happen, "+
					"so the enablement assertion below would be vacuous", result.NewVersion)
			}

			assertEnabledOnDisk(t, pluginDir, "dis", !tt.startDisabled)
			if result.Disabled != tt.startDisabled {
				t.Errorf("UpdateResult.Disabled = %v, want %v — the state must be reported, "+
					"not merely preserved on disk", result.Disabled, tt.startDisabled)
			}
		})
	}
}

// installUpdatableFixture installs plugin "dis" v1.0.0 from the given source
// type and returns a func that makes v1.1.0 available.
func installUpdatableFixture(t *testing.T, pluginDir, sourceType string) func() {
	t.Helper()
	switch sourceType {
	case "local":
		src := writePluginSource(t, t.TempDir(), "dis", "1.0.0", "")
		if _, err := Install(src, pluginDir, InstallOpts{}); err != nil {
			t.Fatalf("Install() error = %v", err)
		}
		return func() { writeSourceManifest(t, src, "dis", "1.1.0", "") }
	case "release":
		serveHonestAsset(t, pluginTarGz(t, "dis", "1.0.0", ""))
		if _, err := Install("org/repo", pluginDir, InstallOpts{}); err != nil {
			t.Fatalf("Install() error = %v", err)
		}
		return func() { serveHonestAsset(t, pluginTarGz(t, "dis", "1.1.0", "")) }
	default:
		t.Fatalf("unhandled source type %q", sourceType)
		return nil
	}
}

// assertEnabledOnDisk reads the installed manifest and asserts its effective
// enabled state, failing loudly if it no longer parses.
func assertEnabledOnDisk(t *testing.T, pluginDir, name string, want bool) {
	t.Helper()
	// The enabled state is the store's, read as every reader reads it.
	m, err := installedManifestOf(pluginDir, name)
	if err != nil {
		t.Fatalf("installed manifest for %q does not parse: %v", name, err)
	}
	if got := m.IsEnabled(); got != want {
		t.Errorf("plugin %q IsEnabled() = %v, want %v\n--- state ---\n%+v", name, got, want,
			testState(t, pluginDir).Plugin(name))
	}
}

// ---------------------------------------------------------------------------
// A failed install must leave nothing behind
// ---------------------------------------------------------------------------

// TestInstall_HookFailureInstallsNothing covers the core case. An install that
// fails after the destination is created leaves the partial directory on disk,
// so `plugin list` says nothing is installed while `plugin install` refuses to
// reinstall it.
//
// The assertion is the *state of the plugin directory*, not that the call
// returned an error: the unfixed code also returns an error, so `err != nil`
// would pass without the fix and prove nothing.
func TestInstall_HookFailureInstallsNothing(t *testing.T) {
	pluginDir := t.TempDir()
	src := writePluginSource(t, t.TempDir(), "badhook", "1.0.0", "exit 7")

	_, err := Install(src, pluginDir, InstallOpts{})
	if err == nil {
		t.Fatal("Install() = nil, want the install-hook failure reported")
	}
	if !strings.Contains(err.Error(), "install hook") {
		t.Errorf("Install() error = %v, want it to name the install hook", err)
	}

	assertNotInstalled(t, pluginDir, "badhook")
}

// TestInstall_RetryAfterFailureIsNotRefused covers the wedge: the user fixes
// whatever made the hook fail and runs the exact same command again.
func TestInstall_RetryAfterFailureIsNotRefused(t *testing.T) {
	pluginDir := t.TempDir()
	src := writePluginSource(t, t.TempDir(), "badhook", "1.0.0", "exit 7")

	if _, err := Install(src, pluginDir, InstallOpts{}); err == nil {
		t.Fatal("Install() = nil, want the first install to fail")
	}

	writeSourceManifest(t, src, "badhook", "1.0.0", "true")

	if _, err := Install(src, pluginDir, InstallOpts{}); err != nil {
		t.Fatalf("retrying the install after fixing the hook failed: %v", err)
	}
	if got := installedVersion(t, pluginDir, "badhook"); got != "1.0.0" {
		t.Errorf("installed version = %q, want 1.0.0", got)
	}
}

// TestInstall_ForceFailureRestoresPreviousInstall asserts that a failed
// --force install leaves the plugin dir exactly as it was. --force is the
// documented recovery path, so it is the one that must not destroy a working
// install on its way to failing.
func TestInstall_ForceFailureRestoresPreviousInstall(t *testing.T) {
	pluginDir := t.TempDir()
	good := writePluginSource(t, t.TempDir(), "keep", "1.0.0", "")
	if _, err := Install(good, pluginDir, InstallOpts{}); err != nil {
		t.Fatalf("installing the good version: %v", err)
	}

	bad := writePluginSource(t, t.TempDir(), "keep", "2.0.0", "exit 7")
	if _, err := Install(bad, pluginDir, InstallOpts{Force: true}); err == nil {
		t.Fatal("Install(--force) = nil, want the install-hook failure reported")
	}

	if got := installedVersion(t, pluginDir, "keep"); got != "1.0.0" {
		t.Errorf("installed version = %q, want 1.0.0 — a failed --force install "+
			"must leave the plugin dir exactly as it was", got)
	}
	keep := filepath.Join(StoreDirFor(pluginDir), "keep")
	if _, err := os.Stat(filepath.Join(keep, "1.0.0", "bin", "b")); err != nil {
		t.Errorf("previous install's binary is gone after a failed --force install: %v", err)
	}

	assertOnlyEntries(t, keep, "1.0.0")
}

// TestInstall_AlreadyInstalledNamesRecoveryPaths covers the third
// contradiction: the refusal names neither `--force` nor `gol plugin
// remove`, so from the user's point of view the plugin is both absent and
// un-installable. It also names `gol plugin update`, the path for a user
// who reran an install to get a newer version.
func TestInstall_AlreadyInstalledNamesRecoveryPaths(t *testing.T) {
	pluginDir := t.TempDir()
	src := writePluginSource(t, t.TempDir(), "twice", "1.0.0", "")
	if _, err := Install(src, pluginDir, InstallOpts{}); err != nil {
		t.Fatalf("first install: %v", err)
	}

	_, err := Install(src, pluginDir, InstallOpts{})
	if err == nil {
		t.Fatal("second Install() = nil, want it refused without --force")
	}
	for _, want := range []string{"gol plugin update twice", "--force", "gol plugin remove twice"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Install() error = %q, want it to name %q", err, want)
		}
	}
}

// TestInstall_ReleaseFailureInstallsNothing drives the same atomicity property
// through the release path, whose destination is populated by moveDir rather
// than copyDir.
func TestInstall_ReleaseFailureInstallsNothing(t *testing.T) {
	pluginDir := t.TempDir()
	serveHonestAsset(t, pluginTarGz(t, "relbad", "1.0.0", "exit 7"))

	if _, err := Install("org/repo", pluginDir, InstallOpts{}); err == nil {
		t.Fatal("Install() = nil, want the install-hook failure reported")
	}
	assertNotInstalled(t, pluginDir, "relbad")
	assertOnlyEntries(t, pluginDir)
}

// assertNotInstalled asserts the plugin directory is absent, naming what was
// left behind when it is not.
func assertNotInstalled(t *testing.T, pluginDir, name string) {
	t.Helper()
	dest := filepath.Join(pluginDir, name)
	if _, err := os.Stat(dest); os.IsNotExist(err) {
		return
	}
	entries, _ := os.ReadDir(dest)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	t.Fatalf("failed install left %s behind containing %v; a failed install must be atomic", dest, names)
}

// assertOnlyEntries asserts the plugin dir contains exactly the named entries.
// A rollback that leaves scratch directories behind puts them exactly where
// Discover will find them and report them as broken plugins.
func assertOnlyEntries(t *testing.T, pluginDir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(pluginDir)
	if err != nil {
		t.Fatalf("reading plugin dir: %v", err)
	}
	got := make([]string, 0, len(entries))
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("plugin dir contains %v, want exactly %v", got, want)
	}
}

// ---------------------------------------------------------------------------
// The release asset must be verified before it is extracted and executed
// ---------------------------------------------------------------------------

// zeroDigest is a syntactically valid SHA-256 that no real asset will match.
const zeroDigest = "0000000000000000000000000000000000000000000000000000000000000000"

func goodPluginTar(t *testing.T) []byte { return pluginTarGz(t, "vfy", "1.0.0", "") }

func notATarball(*testing.T) []byte { return []byte("this is not a tarball") }

// resolveDigest expands the "self" sentinel to the body's own digest.
func resolveDigest(spec string, body []byte) string {
	if spec == "self" {
		return "sha256:" + sha256Hex(body)
	}
	return spec
}

// resolveChecksum expands the "self" sentinel to the body's own digest.
func resolveChecksum(spec string, body []byte) string {
	if spec == "self" {
		return sha256Hex(body)
	}
	return spec
}

// TestInstallFromRelease_IntegrityVerification covers that: the installer
// downloads a remote tarball, extracts it, and runs its `hooks.install` through
// `sh -c` with no integrity verification of any kind.
//
// Every case asserts the *specific* failure and whether the plugin dir ends up
// populated, because the unfixed code fails for unrelated reasons on some of
// these inputs; a bare `err != nil` could not tell the two apart.
func TestInstallFromRelease_IntegrityVerification(t *testing.T) {
	tests := []struct {
		name string
		// body is what the server actually serves.
		body func(*testing.T) []byte
		// digest is advertised as the asset's published digest. "" advertises
		// none; "self" advertises the served bytes' own.
		digest string
		// checksum is what the user passed via --checksum, with the same
		// "self" sentinel.
		checksum string
		// wantErrContains is the specific failure required; empty means the
		// install must succeed.
		wantErrContains []string
		// wantNotErrContains guards an ordering claim: text that must NOT
		// appear, because a later stage should never have been reached.
		wantNotErrContains string
		// wantLogContains is text required in the log output.
		wantLogContains string
	}{
		{
			name:   "published_digest_matches",
			body:   goodPluginTar,
			digest: "self",
		},
		{
			name:            "published_digest_does_not_match",
			body:            goodPluginTar,
			digest:          "sha256:" + zeroDigest,
			wantErrContains: []string{"integrity", "sha256"},
		},
		{
			name:            "no_digest_published_warns_loudly",
			body:            goodPluginTar,
			digest:          "",
			wantLogContains: "not verified",
		},
		{
			name:     "user_checksum_matches",
			body:     goodPluginTar,
			digest:   "",
			checksum: "self",
		},
		{
			// The user's pin must win over a digest published beside the
			// asset: an attacker who can replace the asset can replace the
			// digest, so only the user-supplied value survives a compromised
			// release.
			name:            "user_checksum_overrides_a_matching_published_digest",
			body:            goodPluginTar,
			digest:          "self",
			checksum:        zeroDigest,
			wantErrContains: []string{"integrity", "sha256"},
		},
		{
			name:            "user_checksum_is_malformed",
			body:            goodPluginTar,
			digest:          "self",
			checksum:        "not-a-digest",
			wantErrContains: []string{"checksum"},
		},
		{
			// Verification must happen before extraction, so a substituted
			// asset is reported as an integrity failure rather than as
			// whatever the tampered bytes happen to break next.
			name:               "not_a_tarball_with_a_wrong_digest_fails_as_integrity",
			body:               notATarball,
			digest:             "sha256:" + zeroDigest,
			wantErrContains:    []string{"integrity"},
			wantNotErrContains: "extracting release",
		},
		{
			// Regression guard: verification must not swallow a genuine
			// extraction failure when the bytes are exactly what was
			// published. This case already holds before the fix.
			name:            "not_a_tarball_with_a_matching_digest_still_fails_to_extract",
			body:            notATarball,
			digest:          "self",
			wantErrContains: []string{"extracting release"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pluginDir := t.TempDir()
			body := tt.body(t)

			serveAsset(t, body, resolveDigest(tt.digest, body))

			logs := captureLog(t)
			opts := InstallOpts{Checksum: resolveChecksum(tt.checksum, body)}
			_, err := Install("org/repo", pluginDir, opts)

			assertIntegrityOutcome(t, err, tt.wantErrContains, pluginDir, "vfy")
			if tt.wantNotErrContains != "" && err != nil &&
				strings.Contains(err.Error(), tt.wantNotErrContains) {
				t.Errorf("Install() error = %q, but %q means a later stage ran on unverified bytes",
					err, tt.wantNotErrContains)
			}
			if tt.wantLogContains != "" && !strings.Contains(strings.ToLower(logs()), tt.wantLogContains) {
				t.Errorf("log does not disclose that the asset was unverified; want %q, got:\n%s",
					tt.wantLogContains, logs())
			}
		})
	}
}

// assertIntegrityOutcome asserts the specific failure (or success) and that the
// plugin directory reflects it. A rejected asset must never be left extracted.
func assertIntegrityOutcome(t *testing.T, err error, wantErr []string, pluginDir, name string) {
	t.Helper()
	// The plugin's directory in the store holds its versions.
	dest := filepath.Join(StoreDirFor(pluginDir), name)

	if len(wantErr) == 0 {
		if err != nil {
			t.Fatalf("Install() error = %v, want the verified asset to install", err)
		}
		if activeVersionOf(t, pluginDir, name) == "" {
			t.Fatal("verified asset did not install")
		}
		return
	}

	if err == nil {
		t.Fatalf("Install() = nil, want it rejected naming %v", wantErr)
	}
	for _, w := range wantErr {
		if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(w)) {
			t.Errorf("Install() error = %q, want it to name %q", err, w)
		}
	}
	if entries, _ := os.ReadDir(dest); len(entries) != 0 || activeVersionOf(t, pluginDir, name) != "" {
		t.Errorf("a rejected asset was left extracted at %s: %v", dest, entries)
	}
}

// TestInstallFromRelease_RedirectToAnotherHost asserts a redirect to a
// different host serving different bytes is caught. The redirect itself is
// legitimate — GitHub redirects asset downloads to a separate object host — so
// the defence cannot be a host check. This asserts the digest is what catches
// it.
func TestInstallFromRelease_RedirectToAnotherHost(t *testing.T) {
	honest := pluginTarGz(t, "vfy", "1.0.0", "")
	tampered := pluginTarGz(t, "vfy", "6.6.6", "")

	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(tampered)
	}))
	t.Cleanup(elsewhere.Close)

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+"/asset.tar.gz", http.StatusFound)
	}))
	t.Cleanup(redirector.Close)

	// The release advertises the honest asset's digest; the redirect delivers
	// different bytes, which is exactly a substitution.
	advertiseAsset(t, redirector.URL+"/asset.tar.gz", "sha256:"+sha256Hex(honest))

	pluginDir := t.TempDir()
	_, err := Install("org/repo", pluginDir, InstallOpts{})

	assertIntegrityOutcome(t, err, []string{"integrity", "sha256"}, pluginDir, "vfy")
	if got := installedVersion(t, pluginDir, "vfy"); got == "6.6.6" {
		t.Error("the tampered payload was installed")
	}
}

// TestInstall_ChecksumRejectedForNonReleaseSources asserts --checksum is
// refused where it cannot apply rather than silently ignored. A flag that
// appears to pin an install but does nothing is worse than no flag.
func TestInstall_ChecksumRejectedForNonReleaseSources(t *testing.T) {
	pluginDir := t.TempDir()
	src := writePluginSource(t, t.TempDir(), "loc", "1.0.0", "")

	_, err := Install(src, pluginDir, InstallOpts{Checksum: zeroDigest})
	if err == nil {
		t.Fatal("Install() = nil, want --checksum refused for a local source")
	}
	if !strings.Contains(err.Error(), "checksum") {
		t.Errorf("Install() error = %q, want it to name the checksum", err)
	}
	if _, statErr := os.Stat(filepath.Join(pluginDir, "loc")); !os.IsNotExist(statErr) {
		t.Error("a refused install populated the plugin dir")
	}
}

// TestUpdateFromRelease_VerifiesIntegrity asserts the update path verifies too.
// updateFromRelease performs the same download-extract-execute as install, so
// verifying only at install time leaves the identical hole one command over.
func TestUpdateFromRelease_VerifiesIntegrity(t *testing.T) {
	pluginDir := t.TempDir()
	serveHonestAsset(t, pluginTarGz(t, "vfy", "1.0.0", ""))
	if _, err := Install("org/repo", pluginDir, InstallOpts{}); err != nil {
		t.Fatalf("installing the release fixture: %v", err)
	}

	// The update advertises a digest that does not match what it serves.
	serveAsset(t, pluginTarGz(t, "vfy", "2.0.0", ""), "sha256:"+zeroDigest)

	_, err := Update("vfy", pluginDir)
	if err == nil {
		t.Fatal("Update() = nil, want the substituted asset rejected")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "integrity") {
		t.Errorf("Update() error = %q, want it to name the integrity failure", err)
	}
	if got := installedVersion(t, pluginDir, "vfy"); got != "1.0.0" {
		t.Errorf("installed version = %q, want the 1.0.0 install left intact", got)
	}
}

// TestInstall_UnpinnedGitSourceIsDisclosed asserts the git-clone fallback
// discloses that it resolves a mutable ref. The requirement accepts
// disclosure where verification is not available, but it has to actually be
// disclosed.
func TestInstall_UnpinnedGitSourceIsDisclosed(t *testing.T) {
	pluginDir := t.TempDir()

	// No release assets, so installFromRelease falls back to the git clone.
	stubRunCommand(t, func(string, ...string) ([]byte, error) {
		return nil, fmt.Errorf("no releases")
	})
	stubRunGit(t, func(args ...string) (string, error) {
		if args[0] != "clone" {
			return "", fmt.Errorf("unexpected git %v", args)
		}
		return "", writeClonedPlugin(args[len(args)-1], "gitp")
	})

	logs := captureLog(t)
	if _, err := Install("org/repo", pluginDir, InstallOpts{}); err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	if !strings.Contains(strings.ToLower(logs()), "not verified") {
		t.Errorf("git-clone install did not disclose that the checkout is unverified; log:\n%s", logs())
	}
}

// writeClonedPlugin lays out what a clone of a plugin repo would leave behind.
func writeClonedPlugin(dest, name string) error {
	if err := os.MkdirAll(filepath.Join(dest, "bin"), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dest, "bin", "b"), []byte("#!/bin/sh\ntrue\n"), 0o755); err != nil {
		return err
	}
	body := []byte(sourceManifest(name, "1.0.0", ""))
	return os.WriteFile(filepath.Join(dest, ManifestFileName), body, 0o644)
}
