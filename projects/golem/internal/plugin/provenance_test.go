package plugin

import (
	"cmp"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// ---------------------------------------------------------------------------
// An install must record the asset it verified, so a substitution
// between install and update is detectable
// ---------------------------------------------------------------------------

// provenanceName is the plugin every case in this file installs.
const provenanceName = "prov"

// provenanceTag is the release every case in this file installs from.
const provenanceTag = "v1.0.0"

// mutableAsset serves whatever body it currently holds, at whatever path is
// asked for, which is what a release asset replaced in place — or deleted and
// uploaded again under another name — looks like from the client side.
type mutableAsset struct {
	mu   sync.Mutex
	body []byte
	root string
	url  string
	tag  string
}

func newMutableAsset(t *testing.T, body []byte) *mutableAsset {
	t.Helper()
	a := &mutableAsset{body: body, tag: provenanceTag}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		a.mu.Lock()
		defer a.mu.Unlock()
		_, _ = w.Write(a.body)
	}))
	t.Cleanup(srv.Close)
	a.root = srv.URL
	a.url = srv.URL + releaseAssetPath(provenanceTag, "asset.tar.gz")
	return a
}

// releaseAssetPath is the path GitHub serves a release asset at.
func releaseAssetPath(tag, name string) string {
	return "/releases/download/" + tag + "/" + name
}

// replace swaps the served bytes and advertises their own digest beside them,
// as an attacker able to replace a release asset can.
func (a *mutableAsset) replace(t *testing.T, body []byte) {
	t.Helper()
	a.mu.Lock()
	a.body = body
	a.mu.Unlock()
	advertiseReleaseAsset(t, a.url, "sha256:"+sha256Hex(body), a.tag)
}

// moveTo serves the asset at another path of the same server from now on,
// listed under tag: a new release when tag is new, a renamed asset when not.
func (a *mutableAsset) moveTo(path, tag string) {
	a.url = a.root + path
	a.tag = tag
}

// snapshotInstall is what a refused update must leave untouched: the install
// record and the plugin's files.
type snapshotInstall struct {
	source SourceInfo
	files  []string
}

func takeSnapshot(t *testing.T, pluginDir string) snapshotInstall {
	t.Helper()
	return snapshotInstall{source: *installedSource(t, pluginDir), files: installedFiles(t, pluginDir)}
}

// installedFiles lists the plugin directory's entries, so a refused update
// that extracted anything is caught.
func installedFiles(t *testing.T, pluginDir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(pluginDir, provenanceName))
	if err != nil {
		t.Fatalf("listing installed plugin: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// assertUntouched asserts a refused update changed neither the install record
// nor the installed files.
func assertUntouched(t *testing.T, pluginDir string, before snapshotInstall) {
	t.Helper()
	if got := *installedSource(t, pluginDir); got != before.source {
		t.Errorf("install record changed by a refused update:\n got  %+v\n want %+v", got, before.source)
	}
	if got := installedFiles(t, pluginDir); !reflect.DeepEqual(got, before.files) {
		t.Errorf("installed files changed by a refused update: got %q, want %q", got, before.files)
	}
}

// provenanceTar builds a release tarball for provenanceName. extra lets two
// tarballs share a version but differ in bytes, the shape of a substitution
// that does not bother to change the version.
func provenanceTar(t *testing.T, version, extra string) []byte {
	t.Helper()
	files := map[string][]byte{
		ManifestFileName: []byte(sourceManifest(provenanceName, version, "")),
		"bin/b":          []byte("#!/bin/sh\ntrue\n"),
	}
	if extra != "" {
		files["extra"] = []byte(extra)
	}
	return tarGz(t, files)
}

// installedSource returns the source record of the installed plugin.
func installedSource(t *testing.T, pluginDir string) *SourceInfo {
	t.Helper()
	m, err := ParseManifest(filepath.Join(pluginDir, provenanceName, ManifestFileName))
	if err != nil {
		t.Fatalf("reading installed manifest: %v", err)
	}
	if m.Source == nil {
		t.Fatal("installed manifest has no source record")
	}
	return m.Source
}

// TestInstallFromRelease_RecordsInstalledAsset asserts an install records the
// URL the asset resolved to, the release tag and platform it was selected
// for, and the SHA-256 of the bytes it installed —
// including when there was no published digest to verify them against, which
// is exactly when the record is the only evidence of what was installed.
func TestInstallFromRelease_RecordsInstalledAsset(t *testing.T) {
	tests := []struct {
		name      string
		published bool
	}{
		{name: "published_digest", published: true},
		{name: "no_published_digest", published: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pluginDir := t.TempDir()
			body := provenanceTar(t, "1.0.0", "")
			asset := newMutableAsset(t, body)
			digest := ""
			if tt.published {
				digest = "sha256:" + sha256Hex(body)
			}
			advertiseReleaseAsset(t, asset.url, digest, provenanceTag)

			if _, err := Install("org/repo", pluginDir, InstallOpts{}); err != nil {
				t.Fatalf("Install() error = %v", err)
			}

			assertRecorded(t, pluginDir, asset.url, sha256Hex(body), provenanceTag)
		})
	}
}

// substitutionCase is one update of a recorded install in
// TestUpdateFromRelease_DetectsAssetSubstitution.
type substitutionCase struct {
	name string
	// unchanged serves the installed bytes again at update time. Otherwise
	// nextVersion and nextExtra build what is served.
	unchanged              bool
	nextVersion, nextExtra string
	// nextPath, when set, serves the next asset at another path of the same
	// server, listed under nextTag (default provenanceTag): a renamed asset
	// when the tag is unchanged, a new release when it is not.
	nextPath, nextTag string
	// recordPlatform overwrites the platform in the install record.
	recordPlatform string
	accept         bool
	// dropRecord simulates an install that predates the record.
	dropRecord bool

	wantChangedErr bool
	wantErrIn      []string
	wantUpToDate   bool
	wantChanged    bool
	wantVersion    string
	wantLog        string
}

// renamedAsset is a second asset name that fetchReleaseAsset accepts for this
// platform, sorting before any other: what an attacker able to delete and
// upload release assets would publish in the same release.
func renamedAsset() string {
	return "golem-plugin-aaa-" + runtime.GOOS + "-" + runtime.GOARCH + ".tar.gz"
}

// TestUpdateFromRelease_DetectsAssetSubstitution covers asset substitution and its follow-up.
// Previously, an update re-resolved the asset from scratch and verified it
// only against the digest published at that moment, so an asset and digest
// replaced together verified cleanly and nothing could tell the user the
// artifact had changed. The check was then keyed the check on the asset URL, which a
// rename within the same release changes, so deleting the asset and uploading
// a substitute under another name was installed silently. The check is now
// keyed on the release tag and platform.
func TestUpdateFromRelease_DetectsAssetSubstitution(t *testing.T) {
	platform := runtime.GOOS + "/" + runtime.GOARCH
	tests := []substitutionCase{
		{
			name:         "unchanged_asset_is_up_to_date",
			unchanged:    true,
			wantUpToDate: true,
			wantVersion:  "1.0.0",
		},
		{
			// The version is unchanged, so this previously reported
			// "already up-to-date" and the user learned nothing.
			name:           "substituted_at_same_version_is_refused",
			nextVersion:    "1.0.0",
			nextExtra:      "payload",
			wantChangedErr: true,
			wantVersion:    "1.0.0",
		},
		{
			// Previously this installed and reported a clean update.
			name:           "substituted_with_a_bumped_version_is_refused",
			nextVersion:    "6.6.6",
			nextExtra:      "payload",
			wantChangedErr: true,
			wantVersion:    "1.0.0",
		},
		{
			// Before this fix the new URL read as a new release, and the
			// substitute was installed and recorded silently.
			name:           "renamed_within_the_same_release_is_refused",
			nextVersion:    "1.0.1",
			nextExtra:      "payload",
			nextPath:       releaseAssetPath(provenanceTag, renamedAsset()),
			wantChangedErr: true,
			wantErrIn:      []string{"release " + provenanceTag + " for " + platform, renamedAsset()},
			wantVersion:    "1.0.0",
		},
		{
			// A published asset cannot be renamed in place, so even the same
			// bytes under a new name mean it was deleted and uploaded again.
			name:           "renamed_with_identical_bytes_is_refused",
			unchanged:      true,
			nextPath:       releaseAssetPath(provenanceTag, renamedAsset()),
			wantChangedErr: true,
			wantVersion:    "1.0.0",
		},
		{
			// The tag the listing reports keys the check, not the URL's shape.
			name:           "same_tag_at_a_url_of_another_shape_is_refused",
			nextVersion:    "1.0.1",
			nextExtra:      "payload",
			nextPath:       "/cdn/asset.tar.gz",
			wantChangedErr: true,
			wantVersion:    "1.0.0",
		},
		{
			name:        "accepted_change_at_same_version_is_installed",
			nextVersion: "1.0.0",
			nextExtra:   "rebuilt",
			accept:      true,
			wantChanged: true,
			wantVersion: "1.0.0",
		},
		{
			name:        "accepted_change_with_new_version_is_installed",
			nextVersion: "1.0.1",
			nextExtra:   "rebuilt",
			accept:      true,
			wantChanged: true,
			wantVersion: "1.0.1",
		},
		{
			name:        "accepted_rename_is_installed_and_recorded",
			nextVersion: "1.0.0",
			nextExtra:   "rebuilt",
			nextPath:    releaseAssetPath(provenanceTag, renamedAsset()),
			accept:      true,
			wantChanged: true,
			wantVersion: "1.0.0",
		},
		{
			name:        "new_release_tag_updates",
			nextVersion: "2.0.0",
			nextExtra:   "new code",
			nextPath:    releaseAssetPath("v2.0.0", "asset.tar.gz"),
			nextTag:     "v2.0.0",
			wantVersion: "2.0.0",
		},
		{
			// A record made for another platform names another asset, so
			// there is nothing to compare this platform's asset against.
			name:           "record_for_another_platform_is_not_compared",
			nextVersion:    "1.0.1",
			nextExtra:      "this platform's build",
			recordPlatform: "plan9/386",
			wantVersion:    "1.0.1",
		},
		{
			// …and is replaced even at the same version, or the check would
			// stay off for this platform's asset until a new release.
			name:           "record_for_another_platform_is_replaced_at_the_same_version",
			nextVersion:    "1.0.0",
			nextExtra:      "this platform's build",
			recordPlatform: "plan9/386",
			wantVersion:    "1.0.0",
		},
		{
			// Nothing to compare against: disclosed, not refused, so the
			// installed base is not broken by the fix.
			name:         "install_without_a_record_discloses_it",
			nextVersion:  "1.0.0",
			nextExtra:    "payload",
			dropRecord:   true,
			wantUpToDate: true,
			wantVersion:  "1.0.0",
			wantLog:      "no record",
		},
		{
			// …and the next update that installs anything writes the record.
			name:        "install_without_a_record_is_recorded_on_update",
			nextVersion: "1.0.1",
			nextExtra:   "payload",
			dropRecord:  true,
			wantVersion: "1.0.1",
			wantLog:     "no record",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runSubstitutionCase(t, tt)
		})
	}
}

// runSubstitutionCase installs the recorded fixture, serves the case's next
// asset and asserts what the update did to it.
func runSubstitutionCase(t *testing.T, tt substitutionCase) {
	t.Helper()
	pluginDir := t.TempDir()
	asset := installRecorded(t, pluginDir, tt.dropRecord)
	if tt.recordPlatform != "" {
		rewriteRecord(t, pluginDir, func(s *SourceInfo) { s.Platform = tt.recordPlatform })
	}
	before := takeSnapshot(t, pluginDir)

	next := asset.body
	if !tt.unchanged {
		next = provenanceTar(t, tt.nextVersion, tt.nextExtra)
	}
	if tt.nextPath != "" {
		asset.moveTo(tt.nextPath, cmp.Or(tt.nextTag, provenanceTag))
	}
	asset.replace(t, next)

	logs := captureLog(t)
	result, err := UpdateWithOpts(provenanceName, pluginDir, UpdateOpts{AcceptAssetChange: tt.accept})

	assertSubstitutionOutcome(t, err, tt.wantChangedErr, tt.wantErrIn...)
	if got := installedVersion(t, pluginDir, provenanceName); got != tt.wantVersion {
		t.Errorf("installed version = %q, want %q", got, tt.wantVersion)
	}
	if tt.wantLog != "" && !strings.Contains(strings.ToLower(logs()), tt.wantLog) {
		t.Errorf("log does not contain %q:\n%s", tt.wantLog, logs())
	}
	if err != nil {
		assertUntouched(t, pluginDir, before)
		return
	}
	assertUpdateResult(t, result, tt.wantUpToDate, tt.wantChanged)
	if !tt.wantUpToDate {
		assertRecorded(t, pluginDir, asset.url, sha256Hex(next), asset.tag)
	}
}

// installRecorded installs version 1.0.0 of provenanceName from a release
// asset and returns the asset, optionally erasing the install record so the
// install looks like one made before the record existed.
func installRecorded(t *testing.T, pluginDir string, dropRecord bool) *mutableAsset {
	t.Helper()
	first := provenanceTar(t, "1.0.0", "")
	asset := newMutableAsset(t, first)
	asset.replace(t, first)
	if _, err := Install("org/repo", pluginDir, InstallOpts{}); err != nil {
		t.Fatalf("installing the release fixture: %v", err)
	}
	if dropRecord {
		rewriteRecord(t, pluginDir, func(s *SourceInfo) {
			s.SHA256, s.AssetURL, s.ReleaseTag, s.Platform = "", "", "", ""
		})
	}
	return asset
}

// rewriteRecord edits the installed plugin's source record in place.
func rewriteRecord(t *testing.T, pluginDir string, edit func(*SourceInfo)) {
	t.Helper()
	path := filepath.Join(pluginDir, provenanceName, ManifestFileName)
	m, err := ParseManifest(path)
	if err != nil {
		t.Fatalf("reading installed manifest: %v", err)
	}
	edit(m.Source)
	if err := WriteManifest(path, m); err != nil {
		t.Fatalf("rewriting install record: %v", err)
	}
}

// assertSubstitutionOutcome asserts the update was refused as a changed asset,
// or was not refused at all.
func assertSubstitutionOutcome(t *testing.T, err error, wantChangedErr bool, wantErrIn ...string) {
	t.Helper()
	if !wantChangedErr {
		if err != nil {
			t.Fatalf("UpdateWithOpts() error = %v, want success", err)
		}
		return
	}
	if err == nil {
		t.Fatal("UpdateWithOpts() = nil, want the changed asset refused")
	}
	if !errors.Is(err, ErrAssetChanged) {
		t.Errorf("UpdateWithOpts() error = %v, want ErrAssetChanged", err)
	}
	if !strings.Contains(err.Error(), "--accept-asset-change") {
		t.Errorf("UpdateWithOpts() error = %q, want it to name the way to accept the change", err)
	}
	for _, want := range wantErrIn {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("UpdateWithOpts() error = %q, want it to contain %q", err, want)
		}
	}
}

func assertUpdateResult(t *testing.T, r *UpdateResult, wantUpToDate, wantChanged bool) {
	t.Helper()
	if r == nil {
		t.Fatal("UpdateWithOpts() result = nil")
	}
	if r.UpToDate != wantUpToDate {
		t.Errorf("UpToDate = %v, want %v", r.UpToDate, wantUpToDate)
	}
	if r.AssetChanged != wantChanged {
		t.Errorf("AssetChanged = %v, want %v", r.AssetChanged, wantChanged)
	}
	if wantChanged && (r.PreviousSHA256 == "" || r.NewSHA256 == "" ||
		(r.PreviousSHA256 == r.NewSHA256 && r.PreviousAssetURL == r.NewAssetURL)) {
		t.Errorf("accepted change reports %q (%q) → %q (%q), want the digest or the URL to differ",
			r.PreviousAssetURL, r.PreviousSHA256, r.NewAssetURL, r.NewSHA256)
	}
}

// assertRecorded asserts the install record names the asset now installed and
// the release slot it was installed from.
func assertRecorded(t *testing.T, pluginDir, wantURL, wantSHA, wantTag string) {
	t.Helper()
	src := installedSource(t, pluginDir)
	want := SourceInfo{AssetURL: wantURL, SHA256: wantSHA, ReleaseTag: wantTag, Platform: currentPlatform()}
	got := SourceInfo{AssetURL: src.AssetURL, SHA256: src.SHA256, ReleaseTag: src.ReleaseTag, Platform: src.Platform}
	if got != want {
		t.Errorf("install record = %+v, want %+v", got, want)
	}
}
