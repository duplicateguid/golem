package plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"runtime"
	"strings"

	"github.com/charmbracelet/log"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

// placement puts one version of a plugin into the store (§7.2).
//
// Every install and update fills a staging directory beside the plugin's
// versions, runs the hook there, and only then renames it into place and
// writes the state that makes it active. Until that write nothing a reader
// sees has changed, so `gol plugin install` exiting non-zero means nothing
// was installed, and a failed update leaves the installed version as it was.
// The store's lock is held from staging to the state write.
type placement struct {
	s       *store.Store
	name    string
	staging string
	commit  func(string) error
	abort   func()
	unlock  func()
}

// beginPlacement takes the store's lock and stages a new version of name.
// Unless replace is set, a plugin already in the store is refused, as an
// install over an install always was.
func beginPlacement(pluginDir, name string, replace bool) (*placement, error) {
	return beginPlacementAt(pluginDir, name, replace, "")
}

// beginPlacementAt is beginPlacement into the staging directory that
// reserveStaging named, or a new one when staging is "".
func beginPlacementAt(pluginDir, name string, replace bool, staging string) (*placement, error) {
	// Nothing is created for a name that cannot be a directory of the store.
	if _, err := ChildDir(pluginDir, name); err != nil {
		return nil, err
	}
	if err := store.ValidateName(name); err != nil {
		return nil, fmt.Errorf("%w %q: %w", ErrInvalidName, name, err)
	}
	s, err := writableStore(pluginDir)
	if err != nil {
		return nil, err
	}
	unlock, err := s.Lock()
	if err != nil {
		return nil, err
	}
	if !replace {
		if err := refuseInstalled(s, name); err != nil {
			unlock()
			return nil, err
		}
	}
	staging, commit, abort, err := stageDir(s, name, staging)
	if err != nil {
		unlock()
		return nil, err
	}
	return &placement{s: s, name: name, staging: staging, commit: commit, abort: abort, unlock: unlock}, nil
}

// stageDir creates the staging directory of name: want when it is not "", else
// a new one.
func stageDir(s *store.Store, name, want string) (string, func(string) error, func(), error) {
	if want == "" {
		return s.Stage(name)
	}
	commit, abort, err := s.StageAt(name, want)
	return want, commit, abort, err
}

// reserveStaging names the staging directory a hook of name will run in,
// before the store is locked or anything is created, so that the question
// asked about the hook and the hook's working directory are one value.
func reserveStaging(pluginDir, name string) (string, error) {
	if _, err := ChildDir(pluginDir, name); err != nil {
		return "", err
	}
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		return "", err
	}
	if err := store.ValidateName(name); err != nil {
		return "", fmt.Errorf("%w %q: %w", ErrInvalidName, name, err)
	}
	return s.ReserveStaging(name)
}

// refuseInstalledIn is refuseInstalled for the store of pluginDir, read
// without its lock: an early answer, which placement checks again locked.
func refuseInstalledIn(pluginDir, name string) error {
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		return err
	}
	return refuseInstalled(s, name)
}

// allowHook asks consent for the hook of name, naming the directory it will
// run in, and returns that directory. The store is not locked and nothing is
// created: a refusal leaves no trace, and an open question blocks no other
// gol. The directory is handed on to the placement that runs the hook.
func allowHook(pluginDir, name string, gate hookGate) (string, error) {
	staging, err := reserveStaging(pluginDir, name)
	if err != nil {
		return "", err
	}
	if gate == nil {
		return staging, nil
	}
	return staging, gate(staging)
}

// refuseInstalled refuses an install of name when it is installed.
func refuseInstalled(s *store.Store, name string) error {
	st, err := s.State()
	if err != nil {
		return err
	}
	p := st.Plugin(name)
	if p == nil {
		return nil
	}
	return fmt.Errorf(
		"plugin already installed at %s — upgrade it with `gol plugin update %s`, "+
			"overwrite it with `gol plugin install <source> --force`, or discard it with "+
			"`gol plugin remove %s`",
		s.VersionDir(name, p.Active), name, name)
}

// fill moves (or copies, when keep is set) the tree at src into the staging
// directory.
func (pl *placement) fill(src string, keep bool) error {
	if keep {
		return copyDirFn(src, pl.staging)
	}
	if err := os.Remove(pl.staging); err != nil {
		return err
	}
	return moveDirFn(src, pl.staging)
}

// close releases the lock and removes the staging directory if it was not
// committed. Every placement defers it.
func (pl *placement) close() {
	pl.abort()
	pl.unlock()
}

// versionDir is where version of the plugin will be, "" when the version
// cannot name a directory.
func (pl *placement) versionDir(version string) string {
	return pl.s.VersionDir(pl.name, version)
}

// install renames the staged tree to version and makes it active, recording
// src: a directory already holding that version is replaced. The version the
// plugin ran before becomes previous; pruning then applies (§7.4).
func (pl *placement) install(version string, src *SourceInfo) error {
	if err := store.ValidateVersion(version); err != nil {
		return fmt.Errorf("refusing to install %s: %w", pl.name, err)
	}
	restore, discard, err := pl.displace(version)
	if err != nil {
		return err
	}
	if err := pl.commit(version); err != nil {
		_ = restore()
		return err
	}
	rec := &store.Version{InstalledAt: store.Now(), Describe: store.DescribeStatic, Source: toStoreSource(src)}
	err = pl.s.Update(func(st *store.State) error {
		st.Install(pl.name, version, stateRepo(src), rec)
		return nil
	})
	if err != nil {
		_ = osRemoveAll(pl.versionDir(version))
		_ = restore()
		return err
	}
	discard()
	if err := pl.s.Prune(pl.name); err != nil {
		log.Warn("could not prune old plugin versions", "plugin", pl.name, "err", err)
	}
	return nil
}

// displace sets aside a directory already holding version, so the staged one
// can take its place.
func (pl *placement) displace(version string) (restore func() error, discard func(), err error) {
	noop := func() error { return nil }
	if _, statErr := os.Lstat(pl.versionDir(version)); statErr != nil {
		return noop, func() {}, nil
	}
	return pl.s.Displace(pl.name, version)
}

// ---------------------------------------------------------------------------
// release asset integrity
// ---------------------------------------------------------------------------

// checksumSourceUser and checksumSourcePublished name where an expected digest
// came from, for the error a user reads when it does not match.
const (
	checksumSourceUser      = "supplied with --checksum"
	checksumSourcePublished = "published by GitHub for this asset"
)

// verifyAsset checks the downloaded bytes against an expected SHA-256 before
// anything is extracted or executed.
//
// The two sources of truth are not equivalent and the order matters. The digest
// GitHub publishes alongside an asset detects corruption in transit and an
// asset replaced after publication, but an attacker able to replace the asset
// can replace the digest beside it — so it is not a defence against a
// compromised release. A digest the user supplies out of band is, which is why
// it takes precedence whenever both are present.
//
// When neither is available the install proceeds and says so, loudly: the
// stated expectation accepts disclosure where verification is not possible, but
// silence is not one of the options.
//
// It returns the SHA-256 of the downloaded bytes whether or not there was a
// digest to check them against, because that is what gets recorded as the
// identity of the installed asset.
func verifyAsset(path string, asset releaseAsset, userChecksum string) (string, error) {
	got, err := fileSHA256(path)
	if err != nil {
		return "", err
	}

	expected, source := expectedDigest(userChecksum, asset.Digest)
	if expected == "" {
		log.Warn("plugin release asset is NOT verified — the release publishes no digest and "+
			"no --checksum was given, so a substituted asset cannot be detected",
			"asset", asset.Name, "url", asset.URL)
		return got, nil
	}

	if got != expected {
		return "", asKind(fmt.Errorf(
			"integrity check failed for release asset %q: its sha256 is %s but %s is %s; "+
				"refusing to extract or execute it",
			asset.Name, got, source, expected), ErrChecksumMismatch)
	}

	log.Debug("release asset verified", "asset", asset.Name, "sha256", got, "expected-from", source)
	return got, nil
}

// ErrAssetChanged reports that a release asset re-resolved by `plugin update`
// is not the asset that was installed from the same release for the same
// platform: its bytes differ, or it is served under another URL.
var ErrAssetChanged = errors.New("release asset changed since it was installed")

// releaseDownloadSegment precedes the tag in a GitHub release asset URL,
// "https://github.com/<org>/<repo>/releases/download/<tag>/<asset>".
const releaseDownloadSegment = "/releases/download/"

// releaseSlot is where a release asset sits: the release it belongs to and the
// platform it was selected for. A release offers exactly one asset per
// platform, so two assets in the same slot are meant to be the same asset.
type releaseSlot struct {
	tag, platform string
}

// currentPlatform is the "<os>/<arch>" release assets are selected for.
func currentPlatform() string {
	return runtime.GOOS + "/" + runtime.GOARCH
}

// tagFromAssetURL reads the release tag out of a GitHub release asset URL.
// The tag may itself contain slashes ("plugins/<name>/<version>"), so it is
// everything between the download segment and the asset's file name. It
// returns "" for a URL of any other shape.
func tagFromAssetURL(assetURL string) string {
	_, rest, found := strings.Cut(assetURL, releaseDownloadSegment)
	if !found {
		return ""
	}
	i := strings.LastIndex(rest, "/")
	if i <= 0 {
		return ""
	}
	tag, err := url.PathUnescape(rest[:i])
	if err != nil {
		return ""
	}
	return tag
}

// installedSlot is the slot recorded at install. A record written before the
// slot was has only the asset URL, which still names the tag, and
// could only have been selected for this machine's platform.
func installedSlot(s *SourceInfo) (releaseSlot, bool) {
	slot := releaseSlot{tag: s.ReleaseTag, platform: s.Platform}
	if slot.tag == "" {
		slot.tag = tagFromAssetURL(s.AssetURL)
	}
	if slot.platform == "" {
		slot.platform = currentPlatform()
	}
	return slot, slot.tag != ""
}

// AssetRelease returns the release tag and platform that `plugin update` keys
// this record's substitution check on, and whether both were recorded rather
// than inferred from an older record. The tag is empty when there is no
// release asset record, or none can be inferred.
func (s *SourceInfo) AssetRelease() (tag, platform string, recorded bool) {
	if s == nil || s.SHA256 == "" {
		return "", "", false
	}
	slot, ok := installedSlot(s)
	if !ok {
		return "", "", false
	}
	return slot.tag, slot.platform, s.ReleaseTag != "" && s.Platform != ""
}

// recordedForAnotherPlatform reports whether s records a release asset
// selected for a platform other than this machine's.
func recordedForAnotherPlatform(s *SourceInfo) bool {
	return s != nil && s.SHA256 != "" && s.Platform != "" && s.Platform != currentPlatform()
}

// resolvedSlot is the slot of the asset an update re-resolved.
func resolvedSlot(asset releaseAsset) (releaseSlot, bool) {
	slot := releaseSlot{tag: asset.Tag, platform: currentPlatform()}
	if slot.tag == "" {
		slot.tag = tagFromAssetURL(asset.URL)
	}
	return slot, slot.tag != ""
}

// isAssetChange reports whether asset, whose bytes hash to got, replaces the
// installed asset rather than succeeding it.
//
// The slot decides. A new tag, or another platform, is a different release
// asset whose bytes and URL are expected to differ. Within one slot the asset
// is meant to be fixed, so any difference is a change — including a new URL
// with the same bytes, because a release asset cannot be renamed without being
// deleted and uploaded again, which is exactly what a substitution does. When
// either slot cannot be determined, the URL is the only identity left, as it
// was before the slot was recorded.
func isAssetChange(installed *SourceInfo, asset releaseAsset, got string) bool {
	was, wasKnown := installedSlot(installed)
	now, nowKnown := resolvedSlot(asset)
	if !wasKnown || !nowKnown {
		return installed.AssetURL == asset.URL && installed.SHA256 != got
	}
	if was != now {
		return false
	}
	return installed.AssetURL != asset.URL || installed.SHA256 != got
}

// movedByRename reports whether asset is the installed one after its repo was
// renamed from renamedFrom: the same bytes, at the recorded URL with only the
// repo's name replaced. A repo change that is no rename passes "".
func movedByRename(installed *SourceInfo, asset releaseAsset, got, renamedFrom string) bool {
	if renamedFrom == "" || installed.SHA256 != got {
		return false
	}
	was := githubURLPrefix + renamedFrom + releaseDownloadSegment
	path, ok := cutPrefixFold(installed.AssetURL, was)
	return ok && strings.EqualFold(asset.URL, githubURLPrefix+asset.Repo+releaseDownloadSegment+path)
}

// cutPrefixFold is strings.CutPrefix ignoring case, as GitHub does for owner
// and repo names.
func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return "", false
	}
	return s[len(prefix):], true
}

// checkAssetProvenance compares a re-resolved release asset against the record
// of what was installed, answering "is this the asset I installed from this
// release?".
//
// That is a different question from the one verifyAsset answers ("are these
// the bytes that were published?"), and the first does not imply the second:
// whoever can replace a release asset can replace the digest published beside
// it, and the replacement then verifies cleanly. The record is the only thing
// that can tell the two apart.
//
// An asset from the same release tag and platform that differs from the record
// — in its bytes or its URL — is either a re-release with rebuilt artifacts or
// a substitution, and nothing on this side can tell which, so it is refused
// unless the user accepts that specific change. It reports whether an accepted
// change occurred. The one difference that is no change is a renamed repo
// (renamedFrom) serving the same bytes, see movedByRename.
func checkAssetProvenance(name string, installed *SourceInfo, asset releaseAsset, got, renamedFrom string, accept bool) (bool, error) {
	if installed == nil || installed.SHA256 == "" {
		log.Warn("no record of the release asset this plugin was installed from, so a change "+
			"to it since installation cannot be detected; one is recorded on its next "+
			"update or reinstall", "plugin", name)
		return false, nil
	}
	if !isAssetChange(installed, asset, got) || movedByRename(installed, asset, got, renamedFrom) {
		return false, nil
	}
	if !accept {
		return false, fmt.Errorf(
			"%w: %s was installed from %s with sha256 %s, and %s now serves %s with sha256 %s. "+
				"A published release asset should never change: this is either a re-release "+
				"with rebuilt artifacts or a substituted asset, and nothing was extracted or "+
				"executed. If you trust the change, accept it with "+
				"`gol plugin update %s --accept-asset-change`",
			ErrAssetChanged, name, installed.AssetURL, installed.SHA256,
			describeSlot(asset), asset.URL, got, name)
	}

	log.Warn("accepting a changed release asset at the user's request",
		"plugin", name, "was", installed.AssetURL, "now", asset.URL,
		"was-sha256", installed.SHA256, "now-sha256", got)
	return true, nil
}

// describeSlot names the release an asset came from for an error message.
func describeSlot(asset releaseAsset) string {
	slot, ok := resolvedSlot(asset)
	if !ok {
		return "the same release"
	}
	return fmt.Sprintf("release %s for %s", slot.tag, slot.platform)
}

// expectedDigest resolves which digest to check against, and where it came
// from. It returns an empty digest when there is nothing to check against.
//
// userChecksum has already been validated by validateChecksumOpt, so a
// malformed value never reaches a download. A malformed *published* digest is
// not an error the user can act on, so it is reported and treated as absent
// rather than failing an install that was never asked to be pinned.
func expectedDigest(userChecksum, publishedDigest string) (digest, source string) {
	if userChecksum != "" {
		normalized, err := normalizeSHA256(userChecksum)
		if err == nil {
			return normalized, checksumSourceUser
		}
	}
	if publishedDigest == "" {
		return "", ""
	}
	normalized, err := normalizeSHA256(publishedDigest)
	if err != nil {
		log.Warn("ignoring an unrecognised digest published for this asset",
			"digest", publishedDigest, "err", err)
		return "", ""
	}
	return normalized, checksumSourcePublished
}

// validateChecksumOpt rejects a --checksum that cannot be applied or cannot be
// parsed, before any network request is made. A flag that appears to pin an
// install and silently does nothing is worse than no flag.
func validateChecksumOpt(source string, opts InstallOpts) error {
	if opts.Checksum == "" {
		return nil
	}
	if opts.FromSource != "" || (!namedSource(source) && isLocalPath(source)) {
		return fmt.Errorf(
			"--checksum verifies a downloaded release asset and does not apply to %q; omit it",
			source)
	}
	_, err := normalizeSHA256(opts.Checksum)
	return err
}

// normalizeSHA256 accepts a bare hex digest or a "sha256:<hex>" form and
// returns the lowercase hex.
func normalizeSHA256(s string) (string, error) {
	v := strings.ToLower(strings.TrimSpace(s))
	v = strings.TrimPrefix(v, "sha256:")

	if len(v) != sha256.Size*2 {
		return "", fmt.Errorf(
			"invalid sha256 checksum %q: expected %d hex characters, optionally prefixed with \"sha256:\"",
			s, sha256.Size*2)
	}
	if _, err := hex.DecodeString(v); err != nil {
		return "", fmt.Errorf("invalid sha256 checksum %q: %w", s, err)
	}
	return v, nil
}

// fileSHA256 streams the file at path through SHA-256 so a large asset is not
// buffered in memory.
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("opening downloaded asset: %w", err)
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hashing downloaded asset: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
