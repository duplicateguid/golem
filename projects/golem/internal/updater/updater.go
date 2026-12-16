// Package updater implements CLI self-update via GitHub Releases.
//
// Auto-update is enabled by default (auto-update: true in config.yaml in the
// directory selected by internal/config). The updater checks once per day
// whether a newer release exists on GitHub and, if so, downloads the new
// binary, regenerates shell completion, and re-executes the current command
// with the updated binary.
//
// A major version boundary is never crossed without an explicit request.
// GitHub's "latest release" endpoint is global: once a new major line is
// published there, every older installation would otherwise pull it in during
// an ordinary command and re-exec into a CLI with breaking changes it was
// never prepared for. So when the globally latest release sits on a different
// major line than the running binary, the updater installs the newest release
// on the *current* major instead, and tells the user the new major exists.
// Crossing the boundary requires "gol update --allow-major" or an exact
// "gol update --version <tag>".
//
// When the binary resides in a system directory (e.g. /usr/bin/), the
// updater downloads to a temporary directory (so gh runs as the current
// user with normal auth) and then uses `sudo install` to place the binary,
// avoiding the need to run the entire update as root.
//
// No downloaded binary is installed until its provenance is verified with
// `gh attestation verify` against the release workflow's signing identity (see
// verify.go). Verification failure is fatal to the update and leaves the
// existing binary untouched.
//
// The "gol update" command triggers an on-demand update regardless of
// the auto-update setting.
//
// All GitHub interaction is delegated to the `gh` CLI so that private-repo
// authentication is handled transparently.
package updater

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/log"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/sudoutil"
	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
)

// repo is the GitHub owner/repo used for release queries.
const repo = "duplicateguid/golem"

// checkInterval is the minimum time between update checks.
const checkInterval = 24 * time.Hour

// releaseListPageSize bounds the release page scanned when looking for the
// newest release on the running binary's major line. GitHub returns releases
// newest-first, so that release is only missed once more than this many
// releases have been published after it.
const releaseListPageSize = 100

const (
	osWindows         = "windows"
	reposPrefix       = "repos/"
	msgSkipDevBuild   = "skipping update check: dev build"
	msgUpdateComplete = "Update complete. Re-launching with updated binary...\n"

	// msgMajorAvailable is printed instead of silently installing a new major
	// version. The automatic path is throttled to once a day, so this does not
	// nag on every command.
	msgMajorAvailable = "Golem %s is available. It is a new major version, so it is never installed automatically.\n" +
		"You are on %s. When you are ready, run: gol update --allow-major\n"

	// errFmtGhAPI wraps a failed `gh api` call together with its output, which
	// carries the actual reason (rate limit, expired auth, network).
	errFmtGhAPI = "gh api: %w: %s"

	// errFmtDownload wraps a failed binary download on every explicitly
	// requested update path, so a script sees the same message whichever
	// flag it used.
	errFmtDownload = "download failed: %w"
)

// runCommand abstracts exec.Command so tests can stub it.
// The function receives (name, args...) and returns combined output + error.
var runCommand = defaultRunCommand

func defaultRunCommand(name string, args ...string) ([]byte, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return out, toolexec.Explain(name, err)
}

// lookPath abstracts exec.LookPath so tests can stub it.
var lookPath = exec.LookPath

// runCommandPassthrough runs a command with stdout/stderr connected to the
// terminal so the user can see progress (e.g. download indicators).
var runCommandPassthrough = defaultRunCommandPassthrough

func defaultRunCommandPassthrough(name string, args ...string) error {
	if name == "sudo" {
		return sudoutil.RunWithStderr(os.Stderr, args...)
	}
	cmd := exec.Command(name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return toolexec.Explain(name, cmd.Run())
}

// chmodFile abstracts os.Chmod so tests can stub it.
var chmodFile = os.Chmod

// osRename abstracts os.Rename so tests can stub it. This is the seam that
// makes the "the old binary survives a failed update" guarantee testable:
// without it there is no way to fail the final placement on demand, and a
// rollback path that has never run is indistinguishable from one that cannot.
var osRename = os.Rename

// osMkdirTemp abstracts os.MkdirTemp so tests can stub it.
var osMkdirTemp = os.MkdirTemp

// osRemoveAll abstracts os.RemoveAll so tests can stub it.
var osRemoveAll = os.RemoveAll

// osExecutable abstracts os.Executable so tests can stub it. Without this
// seam the install directory is always the go test build cache, which makes
// the needsSudo dispatch in downloadRelease unreachable from tests.
var osExecutable = os.Executable

// ErrUpdateApplied is returned by CheckAndUpdate when a new binary was
// downloaded successfully. The caller should re-exec the process.
var ErrUpdateApplied = fmt.Errorf("update applied")

// CheckAndUpdate checks for a newer release and downloads it if available.
// It never crosses a major version boundary; see the package documentation.
//
// It returns (tag, ErrUpdateApplied) when the binary was replaced, signalling
// that the caller should re-exec. Any other non-nil error is informational
// and should not block CLI execution. The tag is empty when no update occurred.
func CheckAndUpdate(currentVersion string) (string, error) {
	return doUpdate(currentVersion, false, false)
}

// ForceUpdate checks for a newer release and downloads it, bypassing the
// auto-update config setting and the 24-hour throttle. It is intended for
// the explicit "gol update" command.
//
// When allowMajor is false it stays on the running binary's major line, the
// same as the automatic path. "gol update --allow-major" sets it to true,
// which installs the newest release on any major line.
//
// It returns (tag, ErrUpdateApplied) when the binary was replaced, signalling
// that the caller should re-exec. The tag is empty when no update occurred.
func ForceUpdate(currentVersion string, allowMajor bool) (string, error) {
	return doUpdate(currentVersion, true, allowMajor)
}

// doUpdate is the shared implementation for CheckAndUpdate and ForceUpdate.
// When force is true, the auto-update config check and 24-hour throttle are
// skipped, and a failed release query is reported instead of swallowed: an
// explicitly requested update must never print "Already up to date" when it
// could not find out.
func doUpdate(currentVersion string, force, allowMajor bool) (string, error) {
	if !updateCheckAllowed(currentVersion, force) {
		return "", nil
	}

	// --- fetch latest release tag ---
	latest, err := latestReleaseTag()
	if err != nil {
		return "", nonFatalUnlessForced(force, "update check failed", err)
	}

	// Record the check time regardless of outcome.
	config.SetLastUpdateCheck(time.Now())

	// --- guard: major version boundary ---
	target, err := updateTarget(currentVersion, latest, allowMajor)
	if err != nil {
		return "", nonFatalUnlessForced(force, "update target lookup failed", err)
	}

	if target == "" || !isNewer(currentVersion, target) {
		log.Debug("already up to date", "current", currentVersion, "latest", latest, "target", target)
		return "", nil
	}

	_, _ = fmt.Fprintf(os.Stderr, "Updating golem from %s to %s...\n", currentVersion, target)

	if err := downloadRelease(target); err != nil {
		if force {
			// Same contract as the query failures above: an explicitly
			// requested update must not fall through to "Already up to date"
			// and a zero exit status. --latest-prerelease and --version
			// already reported a failed download this way.
			return "", fmt.Errorf(errFmtDownload, err)
		}
		// The background check stays non-fatal so it never breaks an unrelated
		// command, but it is still announced: an auto-update that quietly
		// stopped working is indistinguishable from one that never ran.
		_, _ = fmt.Fprintf(os.Stderr, "Auto-update failed: %v\n", err)
		return "", nil
	}

	regenerateCompletion()

	_, _ = fmt.Fprintf(os.Stderr, msgUpdateComplete)
	return target, ErrUpdateApplied
}

// updateCheckAllowed reports whether an update check should run at all. The
// config and throttle guards apply only to the automatic path.
func updateCheckAllowed(currentVersion string, force bool) bool {
	// --- guard: dev builds ---
	if currentVersion == "" || currentVersion == "dev" {
		log.Debug(msgSkipDevBuild)
		return false
	}

	// --- guard: auto-update disabled ---
	if !force && !config.AutoUpdate() {
		log.Debug("skipping update check: auto-update is disabled")
		return false
	}

	// --- guard: gh CLI not installed ---
	if _, err := lookPath("gh"); err != nil {
		log.Debug("skipping update check: gh CLI not found on PATH")
		return false
	}

	// --- guard: checked recently ---
	if !force {
		if last := config.LastUpdateCheck(); !last.IsZero() && time.Since(last) < checkInterval {
			log.Debug("skipping update check: last check was recent", "last", last)
			return false
		}
	}

	return true
}

// nonFatalUnlessForced turns a release-query failure into an error the caller
// reports for an explicit "gol update", and into a debug log for the
// automatic check, which must never interrupt an unrelated command.
func nonFatalUnlessForced(force bool, context string, err error) error {
	if force {
		return fmt.Errorf("%s: %w", context, err)
	}
	log.Debug(context, "err", err)
	return nil
}

// updateTarget picks the release an update may install.
//
// allowMajor only ever *relaxes* the choice, and it is deliberately not a
// shortcut to the global "Latest" pointer. That pointer is claimed by whichever
// non-prerelease was published most recently, so a 1.x patch shipped after 2.0.0
// takes it back — and a user who asked to cross the boundary would then be
// handed a 1.x patch instead. With allowMajor the whole release list is ranked
// and the newest release on any major line wins.
//
// Without allowMajor the running binary's own major line is searched whenever
// the global latest is on a different one. That fallback also covers the case
// where the global latest is *older*, which is what keeps patch and minor
// releases flowing: a 2.x machine must still receive 2.0.1 while GitHub's
// "Latest" release is a 1.x build, which is exactly the state a staged major
// rollout leaves the repository in. Returning the global latest there would
// report "already up to date" and strand the machine.
//
// It returns an empty tag when nothing installable was found.
func updateTarget(currentVersion, latest string, allowMajor bool) (string, error) {
	if allowMajor {
		return newestAnyMajorReleaseTag(latest)
	}

	currentMajor := parseSemver(currentVersion).major

	if currentMajor == parseSemver(latest).major {
		return latest, nil
	}

	if isNewer(currentVersion, latest) {
		// Only advertise a major line the user could actually move up to.
		_, _ = fmt.Fprintf(os.Stderr, msgMajorAvailable, latest, currentVersion)
	}

	return latestSameMajorReleaseTag(currentMajor)
}

// ForceUpdatePrerelease checks for the latest prerelease on GitHub that is
// newer than the latest stable release and downloads it. It is intended for
// the explicit "gol update --latest-prerelease" command.
//
// Unlike ForceUpdate, this does NOT compare against the current version. The
// user explicitly requested the latest pre-release, so we install it as long
// as it is newer than the latest stable release. It still refuses to cross a
// major boundary unless allowMajor is set, so opting into prereleases is not
// an accidental way to opt into the next major line.
func ForceUpdatePrerelease(currentVersion string, allowMajor bool) (string, error) {
	if currentVersion == "" || currentVersion == "dev" {
		log.Debug(msgSkipDevBuild)
		return "", nil
	}

	if _, err := lookPath("gh"); err != nil {
		return "", toolexec.Explain(toolexec.GH, err)
	}

	preTag, err := latestPreReleaseTag()
	if err != nil {
		return "", err
	}

	if !allowMajor && parseSemver(currentVersion).major != parseSemver(preTag).major {
		return "", fmt.Errorf(
			"latest prerelease %s is on a different major version than %s; re-run with --allow-major or --version %s to cross the boundary deliberately",
			preTag, currentVersion, preTag)
	}

	// Ensure the prerelease is newer than the latest stable release.
	stableTag, err := latestReleaseTag()
	if err != nil {
		return "", fmt.Errorf("could not determine latest stable release: %w", err)
	}
	if !isNewer(stableTag, preTag) {
		return "", fmt.Errorf("latest prerelease %s is not newer than latest stable release %s", preTag, stableTag)
	}

	_, _ = fmt.Fprintf(os.Stderr, "Updating golem from %s to prerelease %s...\n", currentVersion, preTag)

	if err := downloadRelease(preTag); err != nil {
		return "", fmt.Errorf(errFmtDownload, err)
	}

	regenerateCompletion()

	_, _ = fmt.Fprintf(os.Stderr, msgUpdateComplete)
	return preTag, ErrUpdateApplied
}

// ForceUpdateToVersion downloads a specific release version from GitHub.
// It fails if the release does not exist. It is intended for the explicit
// "gol update --version <tag>" command.
func ForceUpdateToVersion(currentVersion, targetTag string) (string, error) {
	if currentVersion == "" || currentVersion == "dev" {
		log.Debug(msgSkipDevBuild)
		return "", nil
	}

	if _, err := lookPath("gh"); err != nil {
		return "", toolexec.Explain(toolexec.GH, err)
	}

	if err := releaseExists(targetTag); err != nil {
		return "", err
	}

	_, _ = fmt.Fprintf(os.Stderr, "Updating golem from %s to %s...\n", currentVersion, targetTag)

	if err := downloadRelease(targetTag); err != nil {
		return "", fmt.Errorf(errFmtDownload, err)
	}

	regenerateCompletion()

	_, _ = fmt.Fprintf(os.Stderr, msgUpdateComplete)
	return targetTag, ErrUpdateApplied
}

// latestReleaseTag queries the GitHub API (via gh) for the latest release tag.
func latestReleaseTag() (string, error) {
	out, err := runCommand("gh", "api", reposPrefix+repo+"/releases/latest", "--jq", ".tag_name")
	if err != nil {
		return "", fmt.Errorf(errFmtGhAPI, err, out)
	}
	tag := strings.TrimSpace(string(out))
	if tag == "" {
		return "", fmt.Errorf("empty tag from gh api")
	}
	return tag, nil
}

// stableReleaseTags returns the release tags on the first page of the release
// list, newest-first as GitHub orders them.
//
// Drafts are excluded deliberately: a draft release is visible only to users
// with push access, so including them would install unpublished builds onto
// maintainers' machines and nobody else's. Prereleases are excluded because
// only --latest-prerelease opts into those.
func stableReleaseTags() ([]string, error) {
	out, err := runCommand("gh", "api",
		fmt.Sprintf("%s%s/releases?per_page=%d", reposPrefix, repo, releaseListPageSize),
		"--jq", `.[] | select(.draft | not) | select(.prerelease | not) | .tag_name`)
	if err != nil {
		return nil, fmt.Errorf(errFmtGhAPI, err, out)
	}

	var tags []string
	for _, line := range strings.Split(string(out), "\n") {
		if tag := strings.TrimSpace(line); tag != "" {
			tags = append(tags, tag)
		}
	}
	return tags, nil
}

// highestTag returns the greatest tag by semver precedence among those keep
// accepts, or an empty string when none matched. Ranking by version rather
// than by list position matters because a patch on an older line is published
// after — and so listed before — a newer release.
func highestTag(tags []string, keep func(string) bool) string {
	best := ""
	for _, tag := range tags {
		if !keep(tag) {
			continue
		}
		if best == "" || compareSemver(best, tag) < 0 {
			best = tag
		}
	}
	return best
}

// latestSameMajorReleaseTag returns the newest stable release tag whose major
// version equals major, or an empty tag when the scanned page holds none.
//
// GitHub has no "latest release on major line N" endpoint — /releases/latest is
// global — so the release list is scanned instead.
func latestSameMajorReleaseTag(major int) (string, error) {
	tags, err := stableReleaseTags()
	if err != nil {
		return "", err
	}
	return highestTag(tags, func(tag string) bool {
		return parseSemver(tag).major == major
	}), nil
}

// newestAnyMajorReleaseTag returns the newest stable release on any major line,
// which is what --allow-major asks for.
//
// It cannot just return the global "Latest" pointer: that pointer belongs to
// whichever non-prerelease was published most recently, so once a patch ships
// on an older line after a new major, the pointer names the older line again.
// The pointer is still used as the floor, so a release too new to appear on the
// scanned page is never ranked below one that does.
func newestAnyMajorReleaseTag(latest string) (string, error) {
	tags, err := stableReleaseTags()
	if err != nil {
		return "", err
	}

	best := highestTag(tags, func(string) bool { return true })
	if best == "" || compareSemver(best, latest) < 0 {
		return latest, nil
	}
	return best, nil
}

// latestPreReleaseTag queries the GitHub API for the most recent prerelease tag.
func latestPreReleaseTag() (string, error) {
	out, err := runCommand("gh", "api", reposPrefix+repo+"/releases", "--jq", `[.[] | select(.prerelease)] | .[0].tag_name`)
	if err != nil {
		return "", fmt.Errorf(errFmtGhAPI, err, out)
	}
	tag := strings.TrimSpace(string(out))
	if tag == "" || tag == "null" {
		return "", fmt.Errorf("no prerelease found")
	}
	return tag, nil
}

// releaseExists checks whether a release with the given tag exists on GitHub.
func releaseExists(tag string) error {
	out, err := runCommand("gh", "api", reposPrefix+repo+"/releases/tags/"+tag, "--jq", ".tag_name")
	if err != nil {
		return fmt.Errorf("no release found for tag %s on GitHub: %s", tag, strings.TrimSpace(string(out)))
	}
	result := strings.TrimSpace(string(out))
	if result == "" {
		return fmt.Errorf("no release found for tag %s on GitHub", tag)
	}
	return nil
}

// FetchReleaseBody retrieves the release notes body for a given tag from GitHub.
func FetchReleaseBody(tag string) (string, error) {
	out, err := runCommand("gh", "api", reposPrefix+repo+"/releases/tags/"+tag, "--jq", ".body")
	if err != nil {
		return "", fmt.Errorf("could not fetch release notes: %w: %s", err, out)
	}
	return strings.TrimSpace(string(out)), nil
}

// isNewer returns true when latest is strictly greater than current.
// Both values are semver strings, optionally with pre-release suffixes
// (e.g. "3.1.0", "4.2.0-alpha.5.h3b51683d").
func isNewer(current, latest string) bool {
	cur := strings.TrimSpace(current)
	lat := strings.TrimSpace(latest)
	if cur == "" || lat == "" {
		return false
	}
	return compareSemver(cur, lat) < 0
}

// semver holds a parsed semantic version.
type semver struct {
	major, minor, patch int
	pre                 string // empty for release versions
}

// compareSemver compares two semver strings following semver 2.0.0 precedence.
// Returns -1, 0, or +1.
func compareSemver(a, b string) int {
	pa := parseSemver(a)
	pb := parseSemver(b)

	if d := intCmp(pa.major, pb.major); d != 0 {
		return d
	}
	if d := intCmp(pa.minor, pb.minor); d != 0 {
		return d
	}
	if d := intCmp(pa.patch, pb.patch); d != 0 {
		return d
	}

	return comparePrerelease(pa.pre, pb.pre)
}

// parseSemver extracts major.minor.patch and an optional pre-release suffix
// from an "X.Y.Z" or "X.Y.Z-pre.release" string. A leading "v" is tolerated
// because the release action preserves that prefix when a tag carries one, and
// an unparsed prefix would silently report major 0 and hide the release.
func parseSemver(v string) semver {
	var s semver
	pre := ""
	if idx := strings.Index(v, "-"); idx != -1 {
		pre = v[idx+1:]
		v = v[:idx]
	}
	_, _ = fmt.Sscanf(strings.TrimPrefix(v, "v"), "%d.%d.%d", &s.major, &s.minor, &s.patch)
	s.pre = pre
	return s
}

// comparePrerelease compares two pre-release strings per semver 2.0.0 §11:
//   - A release (empty pre) has higher precedence than any pre-release.
//   - Dot-separated identifiers are compared left-to-right.
//   - Numeric identifiers are compared as integers.
//   - Alphanumeric identifiers are compared lexically.
//   - Numeric always has lower precedence than alphanumeric.
//   - A larger set of identifiers has higher precedence when all preceding
//     identifiers are equal.
func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	// Release (no pre-release) > any pre-release.
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}
	return comparePreIDs(strings.Split(a, "."), strings.Split(b, "."))
}

// comparePreIDs compares two slices of dot-separated pre-release identifiers.
func comparePreIDs(aa, bb []string) int {
	n := len(aa)
	if len(bb) < n {
		n = len(bb)
	}
	for i := 0; i < n; i++ {
		if d := compareOneID(aa[i], bb[i]); d != 0 {
			return d
		}
	}
	return intCmp(len(aa), len(bb))
}

// compareOneID compares a single pre-release identifier pair.
func compareOneID(a, b string) int {
	ai, aIsNum := numericID(a)
	bi, bIsNum := numericID(b)

	switch {
	case aIsNum && bIsNum:
		return intCmp(ai, bi)
	case aIsNum:
		return -1 // numeric < alphanumeric
	case bIsNum:
		return 1
	default:
		return stringCmp(a, b)
	}
}

// numericID returns (value, true) when id consists only of digits.
func numericID(id string) (int, bool) {
	n, err := strconv.Atoi(id)
	if err != nil {
		return 0, false
	}
	return n, true
}

// intCmp returns -1, 0, or 1 for two ints.
func intCmp(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// stringCmp returns -1, 0, or 1 for two strings.
func stringCmp(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// needsSudo returns true when the target directory requires elevated
// privileges for file operations (e.g. /usr/bin, /usr/local/bin).
func needsSudo(dir string) bool {
	return strings.HasPrefix(dir, "/usr/")
}

// downloadRelease downloads the platform-appropriate binary for the given
// tag and puts it in place of the currently running executable.
//
// The replacement is always staged first and moved into place as the last
// step, so the installed binary is either the old one or the new one and
// never absent. Nothing destructive happens until a complete replacement
// exists on disk.
func downloadRelease(tag string) error {
	execPath, err := resolveExecutable()
	if err != nil {
		return fmt.Errorf("could not determine executable path: %w", err)
	}
	targetDir := filepath.Dir(execPath)
	pattern := binaryPattern()

	if runtime.GOOS != osWindows && needsSudo(targetDir) {
		return downloadReleaseWithSudo(tag, execPath, targetDir, pattern)
	}

	return downloadReleaseInPlace(tag, targetDir, pattern)
}

// downloadReleaseInPlace performs a user-owned install and reports failures in
// terms of what the user still has.
func downloadReleaseInPlace(tag, targetDir, pattern string) error {
	dest := filepath.Join(targetDir, pattern)

	err := stageAndReplace(tag, targetDir, pattern, dest)
	if err == nil {
		return nil
	}

	// Every failure inside stageAndReplace happens before the rename, and the
	// rename itself either succeeds or leaves the existing directory entry
	// untouched. So this guarantee holds for all of them. It is worth stating:
	// the user's next move is to re-run the update, and they need to know they
	// still have a binary to re-run it with.
	return fmt.Errorf("%w. The existing binary at %s was left untouched and is still runnable", err, dest)
}

// stagingPrefix names the temporary directory that holds a downloaded binary
// before it is moved into place.
const stagingPrefix = ".golem-update-"

// stageAndReplace downloads the release into a staging directory alongside the
// destination and moves it over the destination with a single rename.
//
// The staging directory is deliberately created *inside the destination's own
// directory* rather than in $TMPDIR. rename(2) cannot move a file between
// filesystems -- it fails with EXDEV -- and /tmp is very often a separate
// mount, so staging there would make the final move fail on exactly the
// systems this is meant to protect. Do not "tidy" this into
// osMkdirTemp("", ...): the sibling location is the property that makes the
// replacement atomic.
//
// Using rename rather than unlink-then-write also removes the need to delete
// the running binary first. Overwriting a running executable in place fails on
// Linux with ETXTBSY because the kernel holds the inode, but renaming over it
// only replaces the directory entry, which is permitted while the old inode
// stays alive for the running process.
func stageAndReplace(tag, targetDir, pattern, dest string) error {
	stagingDir, err := osMkdirTemp(targetDir, stagingPrefix+"*")
	if err != nil {
		return fmt.Errorf("could not create a staging directory in %s: %w", targetDir, err)
	}
	// Cleanup failure is not actionable and must not mask the real outcome:
	// on success the update is already complete, and on failure the download
	// error is the one worth reporting.
	defer func() { _ = osRemoveAll(stagingDir) }()

	if err := runCommandPassthrough("gh", "release", "download", tag,
		"--repo", repo,
		"-p", pattern,
		"-D", stagingDir,
		"--clobber",
	); err != nil {
		return err
	}

	staged := filepath.Join(stagingDir, pattern)

	// Provenance is verified before chmod and before the rename, so a rejected
	// download is never executable and never visible at the install path.
	if err := verifyAsset(tag, staged); err != nil {
		return err
	}

	// gh release download does not preserve executable permissions. This runs
	// while the file is still staged so that the binary is already executable
	// at the instant it becomes visible at its final path -- there is no
	// window in which a present-but-unusable golem can be observed.
	if runtime.GOOS != osWindows {
		if err := chmodFile(staged, 0755); err != nil {
			return fmt.Errorf("could not set executable permission: %w", err)
		}
	}

	// The version probe needs the verified bytes executable, so it runs here,
	// still before anything is visible at the install path.
	if err := verifyVersion(tag, staged); err != nil {
		return err
	}

	if err := osRename(staged, dest); err != nil {
		return fmt.Errorf("could not move the downloaded binary into place at %s: %w", dest, err)
	}
	return nil
}

// downloadReleaseWithSudo downloads the binary to a temp directory (gh runs
// as the current user to preserve auth), then uses sudo to place it in a
// system directory. This avoids running gh as root.
//
// The ordering here was always safe -- the destination is only touched after
// the download has completed -- but the placement is done in two steps so that
// it is also atomic. `install` truncates or unlinks its destination and then
// copies, so a failure partway through (a full disk on /usr, an interrupted
// write) would leave a partial binary at the real path. Installing to a
// sibling temporary name and renaming means the destination only ever changes
// via rename(2), which cannot be observed half-done.
func downloadReleaseWithSudo(tag, execPath, targetDir, pattern string) error {
	tmpDir, err := osMkdirTemp("", "golem-update-*")
	if err != nil {
		return fmt.Errorf("could not create temp directory: %w", err)
	}
	defer func() { _ = osRemoveAll(tmpDir) }()

	// Download to temp (no sudo — preserves gh auth).
	if err := runCommandPassthrough("gh", "release", "download", tag,
		"--repo", repo,
		"-p", pattern,
		"-D", tmpDir,
	); err != nil {
		return err
	}

	user := os.Getenv("USER")
	if user == "" {
		user = "root"
	}

	src := filepath.Join(tmpDir, pattern)
	dst := filepath.Join(targetDir, pattern)

	// Verified as the current user, before anything runs under sudo, so a
	// rejected download never reaches the system directory at all.
	if err := verifyAsset(tag, src); err != nil {
		return fmt.Errorf("%w. The existing binary at %s was left untouched and is still runnable", err, dst)
	}

	// The staged copy is a sibling of the destination so the move below is a
	// same-filesystem rename. $TMPDIR is frequently a different mount, which
	// is why the binary is installed here first rather than renamed from src.
	staged := filepath.Join(targetDir, "."+pattern+".new")

	if err := runCommandPassthrough("sudo", "install", "-m", "755",
		"-o", user, "-g", user, src, staged,
	); err != nil {
		return fmt.Errorf("could not stage the new binary at %s: %w. The existing binary at %s was left untouched and is still runnable", staged, err, dst)
	}

	// The version probe runs the staged copy, not src: it is executable and on
	// the install directory's filesystem, whereas $TMPDIR is often noexec.
	if err := verifyVersion(tag, staged); err != nil {
		return fmt.Errorf("%w. The existing binary at %s was left untouched and is still runnable%s", err, dst, discardStaged(staged))
	}

	if err := runCommandPassthrough("sudo", "mv", "-f", staged, dst); err != nil {
		return fmt.Errorf("could not install binary to %s: %w. The existing binary is still runnable; a partial copy may remain at %s", dst, err, staged)
	}

	return nil
}

// discardStaged removes a staged copy that must not be installed. It returns
// a note for the error message when the copy could not be removed.
func discardStaged(staged string) string {
	if err := runCommandPassthrough("sudo", "rm", "-f", staged); err != nil {
		return fmt.Sprintf("; the rejected copy at %s could not be removed: %v", staged, err)
	}
	return ""
}

// binaryPattern returns the gh download pattern for the current platform.
func binaryPattern() string {
	if runtime.GOOS == osWindows {
		return "gol.exe"
	}
	return "gol"
}

// resolveExecutable returns the absolute, symlink-resolved path of the
// currently running binary.
func resolveExecutable() (string, error) {
	exe, err := osExecutable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}
