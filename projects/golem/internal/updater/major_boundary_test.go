package updater

import (
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// releaseAPI routes the two release queries the updater makes so a test can
// describe the GitHub side of a major rollout: what /releases/latest returns
// (the global "Latest" release) and what the release list holds.
type releaseAPI struct {
	latest     string
	latestErr  error
	stableTags []string
	listErr    error

	listCalled bool
	listJQ     string
}

func (r *releaseAPI) stub(t *testing.T) {
	t.Helper()
	stubRunCommand(t, func(_ string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "/releases/latest"):
			if r.latestErr != nil {
				return []byte("rate limited"), r.latestErr
			}
			return []byte(r.latest + "\n"), nil
		case strings.Contains(joined, "/releases?per_page="):
			r.listCalled = true
			for i, a := range args {
				if a == "--jq" && i+1 < len(args) {
					r.listJQ = args[i+1]
				}
			}
			if r.listErr != nil {
				return []byte("rate limited"), r.listErr
			}
			return []byte(strings.Join(r.stableTags, "\n") + "\n"), nil
		default:
			t.Errorf("unexpected gh invocation: %s", joined)
			return nil, fmt.Errorf("unexpected invocation")
		}
	})
}

// captureStderr collects everything written to os.Stderr while fn runs.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	orig := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stderr = w

	done := make(chan string, 1)
	go func() {
		out, _ := io.ReadAll(r)
		done <- string(out)
	}()

	fn()

	os.Stderr = orig
	if err := w.Close(); err != nil {
		t.Fatalf("close pipe writer: %v", err)
	}
	captured := <-done
	if err := r.Close(); err != nil {
		t.Fatalf("close pipe reader: %v", err)
	}
	return captured
}

// allowUpdatesToSucceed neutralises every filesystem and subprocess effect of a
// download so a test observes only which release was selected.
func allowUpdatesToSucceed(t *testing.T) {
	t.Helper()
	stubLookPath(t, func(file string) (string, error) { return "/usr/bin/" + file, nil })
	noopReplace(t)
	noopChmodFile(t)
	stubRunCommandPassthrough(t, func(string, ...string) error { return nil })
	attestEverything(t)
}

// TestAutomaticUpdateNeverCrossesMajorBoundary pins the rollout guarantee: a
// running CLI is never carried onto the next major line by the background
// check, no matter what GitHub publishes as its "Latest" release, while
// releases on its own major line still install normally.
func TestAutomaticUpdateNeverCrossesMajorBoundary(t *testing.T) {
	tests := []struct {
		name       string
		current    string
		api        releaseAPI
		wantTag    string
		wantNotice bool
		wantList   bool
	}{
		{
			name:    "same major line installs normally",
			current: "4.38.4",
			api:     releaseAPI{latest: "4.39.0"},
			wantTag: "4.39.0",
		},
		{
			name:       "new major is announced but never installed",
			current:    "4.38.4",
			api:        releaseAPI{latest: "5.0.0", stableTags: []string{"5.0.0", "4.38.4", "4.38.3"}},
			wantTag:    "",
			wantNotice: true,
			wantList:   true,
		},
		{
			name:       "new major falls back to the newest release on the current major",
			current:    "4.38.4",
			api:        releaseAPI{latest: "5.0.0", stableTags: []string{"5.0.0", "4.39.0", "4.38.4"}},
			wantTag:    "4.39.0",
			wantNotice: true,
			wantList:   true,
		},
		{
			// A staged major rollout leaves "Latest" on the old line, so a v5
			// machine has to find its own updates or it receives none at all.
			name:     "older global latest still delivers same-major fixes",
			current:  "5.0.0",
			api:      releaseAPI{latest: "4.38.4", stableTags: []string{"5.0.1", "4.38.4", "5.0.0"}},
			wantTag:  "5.0.1",
			wantList: true,
		},
		{
			name:     "older global latest with nothing newer on the current major",
			current:  "5.0.1",
			api:      releaseAPI{latest: "4.38.4", stableTags: []string{"5.0.1", "4.38.4"}},
			wantTag:  "",
			wantList: true,
		},
		{
			name:     "no release at all on the current major",
			current:  "5.0.0",
			api:      releaseAPI{latest: "4.38.4", stableTags: []string{"4.38.4", "4.38.3"}},
			wantTag:  "",
			wantList: true,
		},
		{
			name:     "same-major lookup failure leaves the binary alone",
			current:  "4.38.4",
			api:      releaseAPI{latest: "5.0.0", listErr: fmt.Errorf("exit status 1")},
			wantTag:  "",
			wantList: true,

			wantNotice: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetConfig(t)
			viper.Set("auto-update", true)
			api := tt.api
			api.stub(t)
			allowUpdatesToSucceed(t)

			var (
				tag string
				err error
			)
			stderr := captureStderr(t, func() { tag, err = CheckAndUpdate(tt.current) })

			if tag != tt.wantTag {
				t.Errorf("CheckAndUpdate(%q) tag = %q, want %q", tt.current, tag, tt.wantTag)
			}
			if tt.wantTag == "" && err != nil {
				t.Errorf("CheckAndUpdate(%q) err = %v, want nil when nothing is installed", tt.current, err)
			}
			if tt.wantTag != "" && err != ErrUpdateApplied {
				t.Errorf("CheckAndUpdate(%q) err = %v, want ErrUpdateApplied", tt.current, err)
			}
			if strings.Contains(stderr, "to 5.0.0...") {
				t.Errorf("CheckAndUpdate(%q) reported installing 5.0.0 automatically: %q", tt.current, stderr)
			}
			if got := strings.Contains(stderr, "new major version"); got != tt.wantNotice {
				t.Errorf("major-version notice present = %v, want %v (stderr %q)", got, tt.wantNotice, stderr)
			}
			if api.listCalled != tt.wantList {
				t.Errorf("same-major release lookup called = %v, want %v", api.listCalled, tt.wantList)
			}
		})
	}
}

// TestDownloadFailureReachesTheCaller pins the asymmetry between the two
// paths. An explicitly requested update that could not install the binary must
// report it, or the command falls through to "Already up to date" and a zero
// exit status while the old binary is still in place. The background check
// stays non-fatal so it never breaks an unrelated command, but it still says
// so on stderr.
func TestDownloadFailureReachesTheCaller(t *testing.T) {
	tests := []struct {
		name        string
		force       bool
		wantErr     bool
		wantErrPart string
		wantStderr  string
	}{
		{
			name:        "explicit update reports a failed download",
			force:       true,
			wantErr:     true,
			wantErrPart: "download failed",
		},
		{
			name:       "background check announces it but stays non-fatal",
			force:      false,
			wantErr:    false,
			wantStderr: "Auto-update failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetConfig(t)
			viper.Set("auto-update", true)
			api := releaseAPI{latest: "5.1.0"}
			api.stub(t)
			stubLookPath(t, func(file string) (string, error) { return "/usr/bin/" + file, nil })
			noopReplace(t)
			noopChmodFile(t)
			stubRunCommandPassthrough(t, func(string, ...string) error {
				return fmt.Errorf("permission denied")
			})

			var (
				tag string
				err error
			)
			stderr := captureStderr(t, func() {
				if tt.force {
					tag, err = ForceUpdate("5.0.0", false)
					return
				}
				tag, err = CheckAndUpdate("5.0.0")
			})

			if tag != "" {
				t.Errorf("tag = %q, want empty when nothing was installed", tag)
			}
			if tt.wantErr {
				if err == nil {
					t.Fatal("err = nil, so the command reports success and exits 0 after failing to install")
				}
				if !strings.Contains(err.Error(), tt.wantErrPart) {
					t.Errorf("err = %q, want it to mention %q", err, tt.wantErrPart)
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v, want nil so a background failure never blocks the command", err)
			}
			if !strings.Contains(stderr, tt.wantStderr) {
				t.Errorf("stderr = %q, want it to mention %q", stderr, tt.wantStderr)
			}
		})
	}
}

// TestForceUpdateMajorBoundary covers the explicit command: it stops at the
// same boundary as the background check, and --allow-major is what moves it.
func TestForceUpdateMajorBoundary(t *testing.T) {
	tests := []struct {
		name       string
		current    string
		allowMajor bool
		api        releaseAPI
		wantTag    string
	}{
		{
			name:       "capped by default",
			current:    "4.38.4",
			allowMajor: false,
			api:        releaseAPI{latest: "5.0.0", stableTags: []string{"5.0.0", "4.39.0", "4.38.4"}},
			wantTag:    "4.39.0",
		},
		{
			name:       "allow-major crosses the boundary",
			current:    "4.38.4",
			allowMajor: true,
			api:        releaseAPI{latest: "5.0.0", stableTags: []string{"5.0.0", "4.39.0", "4.38.4"}},
			wantTag:    "5.0.0",
		},
		{
			// --allow-major must only ever relax the choice. During a staged
			// rollout "Latest" is still 4.x, so returning it here would report
			// "already up to date" and strand a 5.x machine on 5.0.0 — the more
			// permissive flag delivering strictly fewer updates.
			name:       "allow-major still delivers same-major fixes when latest is older",
			current:    "5.0.0",
			allowMajor: true,
			api:        releaseAPI{latest: "4.38.4", stableTags: []string{"5.0.1", "4.38.4", "5.0.0"}},
			wantTag:    "5.0.1",
		},
		{
			// --allow-major must not simply trust the global "Latest" pointer.
			// That pointer belongs to whichever non-prerelease shipped most
			// recently, so a 4.x patch published after 5.0.0 takes it back --
			// and a user who explicitly asked to cross the boundary would be
			// handed 4.39.1 without 5.0.0 ever being mentioned.
			name:       "allow-major crosses even when latest points back at the old line",
			current:    "4.38.4",
			allowMajor: true,
			api:        releaseAPI{latest: "4.39.1", stableTags: []string{"4.39.1", "5.0.0", "4.39.0"}},
			wantTag:    "5.0.0",
		},
		{
			// The global pointer is the floor: a release too new to appear on
			// the scanned page must not be ranked below one that does.
			name:       "allow-major keeps the global latest when the scan finds nothing newer",
			current:    "4.38.4",
			allowMajor: true,
			api:        releaseAPI{latest: "4.39.0", stableTags: []string{"4.38.4", "4.38.3"}},
			wantTag:    "4.39.0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetConfig(t)
			api := tt.api
			api.stub(t)
			allowUpdatesToSucceed(t)

			var tag string
			_ = captureStderr(t, func() { tag, _ = ForceUpdate(tt.current, tt.allowMajor) })

			if tag != tt.wantTag {
				t.Errorf("ForceUpdate(%q, allowMajor=%v) tag = %q, want %q", tt.current, tt.allowMajor, tag, tt.wantTag)
			}
		})
	}
}

// TestUpdateQueryFailureIsNotReportedAsUpToDate keeps a failed release query
// from reaching the user as "Already up to date": an explicitly requested
// update must report that it could not check, while the background check stays
// silent so it never interrupts an unrelated command.
func TestUpdateQueryFailureIsNotReportedAsUpToDate(t *testing.T) {
	queryFailure := fmt.Errorf("exit status 1")

	tests := []struct {
		name    string
		api     releaseAPI
		wantErr string
	}{
		{
			name:    "latest release query fails",
			api:     releaseAPI{latestErr: queryFailure},
			wantErr: "update check failed",
		},
		{
			name:    "same-major lookup fails",
			api:     releaseAPI{latest: "5.0.0", listErr: queryFailure},
			wantErr: "update target lookup failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Run("explicit update reports it", func(t *testing.T) {
				resetConfig(t)
				api := tt.api
				api.stub(t)
				allowUpdatesToSucceed(t)

				var err error
				_ = captureStderr(t, func() { _, err = ForceUpdate("4.38.4", false) })

				if err == nil {
					t.Fatal("gol update returned success, so the caller prints \"Already up to date\" after checking nothing")
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %q, want it to mention %q", err, tt.wantErr)
				}
			})

			t.Run("automatic check stays silent", func(t *testing.T) {
				resetConfig(t)
				viper.Set("auto-update", true)
				api := tt.api
				api.stub(t)
				allowUpdatesToSucceed(t)

				var err error
				_ = captureStderr(t, func() { _, err = CheckAndUpdate("4.38.4") })

				if err != nil {
					t.Errorf("CheckAndUpdate err = %v, want nil so a failed check never blocks the command", err)
				}
			})
		})
	}
}

// TestLatestSameMajorReleaseTag_SelectsHighestOnLine proves the lookup orders
// by version rather than trusting the API's position, and that it asks GitHub
// to exclude drafts and prereleases. Drafts matter: they are visible only to
// users with push access, so including them would install unpublished builds
// onto maintainers' machines and nobody else's.
func TestLatestSameMajorReleaseTag_SelectsHighestOnLine(t *testing.T) {
	tests := []struct {
		name  string
		tags  []string
		major int
		want  string
	}{
		{
			name:  "highest wins over list position",
			tags:  []string{"4.38.4", "5.0.1", "5.0.10", "5.0.2"},
			major: 5,
			want:  "5.0.10",
		},
		{
			name:  "other major lines are ignored",
			tags:  []string{"5.0.1", "4.39.0", "3.9.9"},
			major: 4,
			want:  "4.39.0",
		},
		{
			name:  "no release on the line",
			tags:  []string{"4.38.4", "3.9.9"},
			major: 6,
			want:  "",
		},
		{
			name:  "unparseable tags are skipped",
			tags:  []string{"not-a-version", "", "5.0.1"},
			major: 5,
			want:  "5.0.1",
		},
		{
			name:  "v-prefixed tags stay on their own major line",
			tags:  []string{"v5.0.1", "v4.39.0"},
			major: 5,
			want:  "v5.0.1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := releaseAPI{stableTags: tt.tags}
			api.stub(t)

			got, err := latestSameMajorReleaseTag(tt.major)
			if err != nil {
				t.Fatalf("latestSameMajorReleaseTag(%d) err = %v", tt.major, err)
			}
			if got != tt.want {
				t.Errorf("latestSameMajorReleaseTag(%d) = %q, want %q", tt.major, got, tt.want)
			}
			for _, want := range []string{"select(.draft | not)", "select(.prerelease | not)"} {
				if !strings.Contains(api.listJQ, want) {
					t.Errorf("release query %q does not filter with %q", api.listJQ, want)
				}
			}
		})
	}
}

func TestLatestSameMajorReleaseTag_PropagatesQueryFailure(t *testing.T) {
	api := releaseAPI{listErr: fmt.Errorf("exit status 1")}
	api.stub(t)

	if _, err := latestSameMajorReleaseTag(5); err == nil {
		t.Fatal("latestSameMajorReleaseTag should report a failed query rather than reporting no release")
	}
}

// TestForceUpdatePrereleaseMajorBoundary keeps --latest-prerelease from
// becoming a side door onto the next major line.
func TestForceUpdatePrereleaseMajorBoundary(t *testing.T) {
	tests := []struct {
		name        string
		allowMajor  bool
		wantTag     string
		wantErrPart string
	}{
		{name: "cross-major prerelease is refused", allowMajor: false, wantErrPart: "different major version"},
		{name: "allow-major installs it", allowMajor: true, wantTag: "5.1.0-alpha.1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetConfig(t)
			allowUpdatesToSucceed(t)
			stubRunCommand(t, func(_ string, args ...string) ([]byte, error) {
				joined := strings.Join(args, " ")
				if strings.Contains(joined, "select(.prerelease)") {
					return []byte("5.1.0-alpha.1\n"), nil
				}
				return []byte("4.38.4\n"), nil
			})

			var (
				tag string
				err error
			)
			_ = captureStderr(t, func() { tag, err = ForceUpdatePrerelease("4.38.4", tt.allowMajor) })

			if tt.wantErrPart != "" {
				if err == nil {
					t.Fatalf("ForceUpdatePrerelease(allowMajor=%v) err = nil, want a refusal", tt.allowMajor)
				}
				if !strings.Contains(err.Error(), tt.wantErrPart) {
					t.Errorf("err = %q, want it to mention %q", err, tt.wantErrPart)
				}
				if tag != "" {
					t.Errorf("tag = %q, want no install on refusal", tag)
				}
				return
			}
			if err != ErrUpdateApplied {
				t.Fatalf("ForceUpdatePrerelease(allowMajor=true) err = %v, want ErrUpdateApplied", err)
			}
			if tag != tt.wantTag {
				t.Errorf("tag = %q, want %q", tag, tt.wantTag)
			}
		})
	}
}
