//go:build integration && linux

package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The golem-runner image exports XDG_CONFIG_HOME=/opt/config, so Golem's
// default config dir in the image is /opt/config/golem. smoke.sh check
// 8 proves it against the image's own golem: as root that dir is selected and
// writable; as a non-root user Golem falls back to ~/.config/golem.
//
// These cases drive the check against the golem under test, with the image's
// /opt/config replaced by a temp dir and root simulated by stubbing
// current_uid. owner_mode is stubbed because a test cannot create a
// root-owned directory.

const (
	smokeConfigDirPassed = "failures=0\n"
	smokeRootOwnerMode   = "0 755"
)

// configDirCase is one run of check_default_config_dir.
type configDirCase struct {
	name string
	// root simulates uid 0; otherwise the test's own uid is reported.
	root bool
	// xdgIsFile makes the stand-in /opt/config a regular file, so creating
	// <xdg>/golem fails with ENOTDIR for every uid, as root-owned 0755 does
	// to a non-root user.
	xdgIsFile bool
	// preexisting creates <xdg>/golem before the check runs.
	preexisting bool
	// xdgOverride replaces XDG_CONFIG_HOME, to simulate an image that lost it.
	xdgOverride string
	// ownerMode is what the stubbed owner_mode reports for the parent.
	ownerMode string
	// stub replaces the real golem with this script body.
	stub string
	// want and wantFailure are substrings of the output; wantFailure empty
	// means the check must pass.
	want        string
	wantFailure string
}

func TestRunnerSmokeDefaultConfigDir(t *testing.T) {
	cases := []configDirCase{
		{
			name: "root selects the image config dir",
			root: true,
			want: "root: golem selected",
		},
		{
			name:      "non-root falls back to ~/.config/golem",
			xdgIsFile: true,
			want:      "golem fell back to ~/.config/golem",
		},
		{
			name:        "non-root that could create the image dir is a failure",
			wantFailure: "did not fall back to ~/.config/golem",
		},
		{
			name:        "a baked image config dir is a failure as root",
			root:        true,
			preexisting: true,
			wantFailure: "exists in the image",
		},
		{
			name:        "a baked image config dir is a failure as non-root",
			preexisting: true,
			wantFailure: "exists in the image",
		},
		{
			name:        "image without XDG_CONFIG_HOME",
			xdgOverride: "/somewhere/else",
			wantFailure: "XDG_CONFIG_HOME is '/somewhere/else'",
		},
		{
			name:        "world-writable parent",
			root:        true,
			ownerMode:   "0 777",
			wantFailure: "is '0 777' (uid mode)",
		},
		{
			name:        "golem errors",
			root:        true,
			stub:        `echo "cannot create config directory"; exit 1`,
			wantFailure: "golem failed with its default config dir",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := runConfigDirCheck(t, tc)
			if tc.wantFailure == "" {
				requireConfigDirPassed(t, out, tc.want)
				return
			}
			if strings.Contains(out, smokeConfigDirPassed) || !strings.Contains(out, tc.wantFailure) {
				t.Fatalf("want a failure containing %q:\n%s", tc.wantFailure, out)
			}
		})
	}
}

func requireConfigDirPassed(t *testing.T, out, want string) {
	t.Helper()
	if !strings.Contains(out, smokeConfigDirPassed) {
		t.Fatalf("check failed:\n%s", out)
	}
	if !strings.Contains(out, want) {
		t.Fatalf("output lacks %q:\n%s", want, out)
	}
}

// runConfigDirCheck sources smoke.sh and runs check_default_config_dir as
// described by tc, then asserts the check left no config dir behind.
func runConfigDirCheck(t *testing.T, tc configDirCase) string {
	t.Helper()
	dir := t.TempDir()
	xdg := filepath.Join(dir, "opt-config")
	prepareStandInXDG(t, xdg, tc)
	bin := configDirGolemBin(t, dir, tc.stub)

	envXDG := xdg
	if tc.xdgOverride != "" {
		envXDG = tc.xdgOverride
	}
	ownerMode := tc.ownerMode
	if ownerMode == "" {
		ownerMode = smokeRootOwnerMode
	}
	driver := `source "$SMOKE_SCRIPT"
IMAGE_XDG_CONFIG_HOME="$SMOKE_IMAGE_XDG"
owner_mode() { echo "$SMOKE_OWNER_MODE"; }
if [ "$SMOKE_ROOT" = true ]; then current_uid() { echo 0; }; else current_uid() { echo 65532; }; fi
check_default_config_dir
echo "failures=$failures"
`
	cmd := exec.Command("bash", "-c", driver)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"SMOKE_SCRIPT="+smokeScriptPath(t),
		"SMOKE_IMAGE_XDG="+xdg,
		"SMOKE_OWNER_MODE="+ownerMode,
		"SMOKE_ROOT="+boolWord(tc.root),
		"XDG_CONFIG_HOME="+envXDG,
		"GOLEM_CONFIG_DIR="+filepath.Join(dir, "must-be-ignored"),
		"TMPDIR="+dir,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("driving smoke.sh: %v\n%s", err, out)
	}
	requireNoConfigDirLeft(t, xdg, dir, tc.preexisting)
	return string(out)
}

// prepareStandInXDG creates the stand-in /opt/config as tc describes.
func prepareStandInXDG(t *testing.T, xdg string, tc configDirCase) {
	t.Helper()
	if tc.xdgIsFile {
		if err := os.WriteFile(xdg, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := os.Mkdir(xdg, 0o755); err != nil {
		t.Fatal(err)
	}
	if tc.preexisting {
		if err := os.Mkdir(filepath.Join(xdg, "golem"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// configDirGolemBin returns a PATH dir holding the golem under test, or a
// stub with the given body.
func configDirGolemBin(t *testing.T, dir, stub string) string {
	t.Helper()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(bin, "gol")
	if stub == "" {
		if err := os.Symlink(golemBin, target); err != nil {
			t.Fatal(err)
		}
		return bin
	}
	if err := os.WriteFile(target, []byte("#!/bin/sh\n"+stub+"\n"), 0o755); err != nil { //nolint:gosec // test stub must be executable
		t.Fatal(err)
	}
	return bin
}

// requireNoConfigDirLeft fails if the check left the image config dir, the
// GOLEM_CONFIG_DIR it must ignore, or a throwaway HOME behind.
func requireNoConfigDirLeft(t *testing.T, xdg, dir string, preexisting bool) {
	t.Helper()
	paths := []string{filepath.Join(dir, "must-be-ignored")}
	if !preexisting {
		paths = append(paths, filepath.Join(xdg, "golem"))
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("check left %s behind", p)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "tmp.") {
			t.Errorf("check left throwaway HOME %s behind", e.Name())
		}
	}
}

// Check 6 runs `gol --version`, which seeds a config dir. Run against the
// default dir it baked the build user's ~/.config/golem/config.yaml into the
// image, so every call it makes must be isolated.
func TestRunnerSmokeGolemCheckIsIsolated(t *testing.T) {
	run := runSmokeFunc(t, "check_offline_and_golem")
	calls := strings.Split(strings.TrimSpace(run.calls), "\n")
	if len(calls) == 0 || calls[0] == "" {
		t.Fatalf("check 6 never called golem:\n%s", run.out)
	}
	for _, call := range calls {
		if !strings.HasPrefix(call, "isolated|") {
			t.Errorf("check 6 called golem against the default config dir: %q", call)
		}
	}
}
