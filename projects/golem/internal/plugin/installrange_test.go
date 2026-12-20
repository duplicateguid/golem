package plugin

import (
	"errors"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
)

func TestEveryRequirementRangeParses(t *testing.T) {
	for _, req := range mandatoryRequirements {
		if _, err := vrange.Parse(req.Range); err != nil {
			t.Errorf("%s: Range %q does not parse: %v", req.Name, req.Range, err)
		}
	}
}

func mustRange(t *testing.T, s string) vrange.Range {
	t.Helper()
	r, err := vrange.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestInstallRange(t *testing.T) {
	cases := []struct {
		name        string
		plugin      string
		want        string
		constrained bool
		in, out     string
		prerelease  bool
		err         error
	}{
		{name: "a range naming a prerelease takes prereleases", plugin: "cluster", want: ">=1.5.0-rc.1", constrained: true,
			in: "1.5.0-rc.2", out: "1.4.0", prerelease: true},
		{name: "a prerelease only in an upper bound is not named", plugin: "cluster", want: "<1.6.0-0", constrained: true, in: "1.5.0"},
		{name: "free plugin, nothing asked", plugin: "cluster"},
		{name: "free plugin, range asked", plugin: "cluster", want: "~1.2", constrained: true, in: "1.2.5", out: "1.3.0"},
		{name: "required plugin, nothing asked", plugin: ownName, constrained: true, in: "1.9.0", out: "2.0.0"},
		{name: "required plugin, narrower range", plugin: ownName, want: ">=1.4.0", constrained: true, in: "1.4.0", out: "2.1.0"},
		{name: "required plugin, outside range", plugin: ownName, want: "^2", constrained: true, err: ErrNoRelease},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, constrained, err := installRange(tc.plugin, optRange(t, tc.want))
			if !errors.Is(err, tc.err) {
				t.Fatalf("installRange err = %v, want %v", err, tc.err)
			}
			if err != nil {
				return
			}
			if constrained != tc.constrained {
				t.Fatalf("constrained = %v, want %v", constrained, tc.constrained)
			}
			assertAccepts(t, inRange(r, constrained), tc.in, tc.out, tc.prerelease)
		})
	}
}

// optRange is the range s, zero for "".
func optRange(t *testing.T, s string) vrange.Range {
	t.Helper()
	if s == "" {
		return vrange.Range{}
	}
	return mustRange(t, s)
}

// assertAccepts checks accepts takes in, refuses out (either may be "") and
// takes a prerelease only when the range names one (§1.4).
func assertAccepts(t *testing.T, accepts func(string) bool, in, out string, prerelease bool) {
	t.Helper()
	if in != "" && !accepts(in) {
		t.Errorf("should accept %s", in)
	}
	if out != "" && accepts(out) {
		t.Errorf("should refuse %s", out)
	}
	if accepts("1.5.0-rc.1") != prerelease {
		t.Errorf("a prerelease is accepted = %v, want %v", !prerelease, prerelease)
	}
}

func TestSplitRange(t *testing.T) {
	cases := []struct {
		source, name, rng string
		wantErr           bool
	}{
		{source: "semver", name: "semver"},
		{source: "semver@^1.2", name: "semver", rng: "^1.2"},
		{source: "semver@1.x || 2.x", name: "semver", rng: "1.x || 2.x"},
		{source: "org/repo@v1.0.0", name: "org/repo@v1.0.0"},
		{source: `.\x@1`, name: `.\x@1`},
		{source: "semver@not-a-range", wantErr: true},
		{source: "@^1", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.source, func(t *testing.T) {
			name, r, err := splitRange(tc.source)
			if (err != nil) != tc.wantErr {
				t.Fatalf("splitRange(%q) err = %v, want error %v", tc.source, err, tc.wantErr)
			}
			if err != nil {
				return
			}
			if name != tc.name {
				t.Errorf("name = %q, want %q", name, tc.name)
			}
			if r.String() != optRange(t, tc.rng).String() || r.IsZero() != (tc.rng == "") {
				t.Errorf("range = %s, want %q", r, tc.rng)
			}
		})
	}
}

func TestRequireCoreInRange(t *testing.T) {
	cases := []struct {
		name, version, want string
		ok                  bool
	}{
		{name: "no range", version: "1.4.0", ok: true},
		{name: "plugin version in range", version: "1.4.0", want: "^1.2", ok: true},
		{name: "plugin version outside", version: "1.4.0", want: "^2"},
		{name: "unparsable version", version: "soon", want: "^1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var want vrange.Range
			if tc.want != "" {
				want = mustRange(t, tc.want)
			}
			err := requireCoreInRange("tools", tc.version, "dev", want)
			if tc.ok != (err == nil) {
				t.Fatalf("err = %v, want ok %v", err, tc.ok)
			}
			if err != nil && !errors.Is(err, ErrNoRelease) {
				t.Errorf("err = %v, want ErrNoRelease", err)
			}
		})
	}
}

// TestOwnRepoInstall_InRange installs `semver@range` at the newest release
// the range holds, and refuses a range no release or source satisfies.
func TestOwnRepoInstall_InRange(t *testing.T) {
	cases := []struct {
		name, source, wantVersion string
		opts                      InstallOpts
		wantErr                   error
		wantErrText               string
	}{
		{name: "the newest in the range", source: ownName + "@~1.0", wantVersion: "1.0.1"},
		{name: "no release in the range", source: ownName + "@^1.5", wantErr: ErrNoRelease},
		{name: "outside the requirement", source: ownName + "@^2", wantErr: ErrNoRelease},
		{name: "not a known plugin", source: "nosuchplugin@^1", wantErr: index.ErrUnknownPlugin},
		{name: "from source refused", source: ownName + "@^1", opts: InstallOpts{FromSource: "main"},
			wantErrText: "--from-source builds a ref"},
		{name: "bad range", source: ownName + "@^^1", wantErrText: "installing semver@^^1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			useIndexConfigDir(t)
			pluginDir := t.TempDir()
			rel := newOwnRelease(t)
			rel.publish(t, "1.1.0", ownAsset())
			rel.publish(t, "1.0.0", ownAsset())
			rel.publish(t, "1.0.1", ownAsset())

			res, err := InstallDetailed(tc.source, pluginDir, tc.opts)
			switch {
			case tc.wantErr != nil:
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("InstallDetailed(%s) err = %v, want %v", tc.source, err, tc.wantErr)
				}
			case tc.wantErrText != "":
				if err == nil || !strings.Contains(err.Error(), tc.wantErrText) {
					t.Fatalf("InstallDetailed(%s) err = %v, want %q", tc.source, err, tc.wantErrText)
				}
			case err != nil:
				t.Fatalf("InstallDetailed(%s) err = %v", tc.source, err)
			case res.Manifest.Version != tc.wantVersion:
				t.Errorf("installed v%s, want v%s", res.Manifest.Version, tc.wantVersion)
			}
		})
	}
}

// TestOwnRepoInstall_NamedPrerelease installs a prerelease only for a range
// that names one (§1.4).
func TestOwnRepoInstall_NamedPrerelease(t *testing.T) {
	const rc = "1.1.0-rc.1"
	cases := []struct{ source, wantVersion string }{
		{source: ownName + "@>=1.1.0-rc.1", wantVersion: rc},
		{source: ownName + "@^1", wantVersion: "1.0.1"},
		{source: ownName, wantVersion: "1.0.1"},
	}
	for _, tc := range cases {
		t.Run(tc.source, func(t *testing.T) {
			t.Chdir(t.TempDir())
			useIndexConfigDir(t)
			rel := newOwnRelease(t)
			// Every release serves the last published bytes: publish the
			// one the install must take last.
			if tc.wantVersion == rc {
				rel.publish(t, "1.0.1", ownAsset())
			}
			rel.publishAs(t, ownTagPrefix+rc, rc, ownAsset(), index.Release{Prerelease: true})
			if tc.wantVersion != rc {
				rel.publish(t, "1.0.1", ownAsset())
			}

			res, err := InstallDetailed(tc.source, t.TempDir(), InstallOpts{})
			if err != nil || res.Manifest.Version != tc.wantVersion {
				t.Fatalf("InstallDetailed(%s) = %v, %v; want v%s", tc.source, res.Manifest, err, tc.wantVersion)
			}
		})
	}
}

func TestRangeLabel(t *testing.T) {
	cases := map[string]string{"^1.0.0": "1.x", "^2": "2.x", "^1.2": "^1.2", "^0.0": "^0.0", ">=1.0.0 <1.5.0": ">=1.0.0 <1.5.0"}
	for in, want := range cases {
		if got := rangeLabel(mustRange(t, in), true); got != want {
			t.Errorf("rangeLabel(%q) = %q, want %q", in, got, want)
		}
	}
	if got := rangeLabel(vrange.Range{}, false); got != "stable" {
		t.Errorf("unconstrained label = %q", got)
	}
}
