package install

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/sys"
)

func TestAquaRoot(t *testing.T) {
	cases := []struct {
		name    string
		vars    map[string]string
		want    string
		wantErr bool
	}{
		{name: "AQUA_ROOT_DIR wins", vars: map[string]string{"AQUA_ROOT_DIR": "/a/root/", "XDG_DATA_HOME": "/x", "HOME": "/h"}, want: "/a/root"},
		{name: "XDG_DATA_HOME", vars: map[string]string{"XDG_DATA_HOME": "/x", "HOME": "/h"}, want: "/x/aquaproj-aqua"},
		{name: "relative XDG_DATA_HOME is ignored per the spec", vars: map[string]string{"XDG_DATA_HOME": "rel", "HOME": "/h"}, want: "/h/.local/share/aquaproj-aqua"},
		{name: "home default", vars: map[string]string{"HOME": "/h"}, want: "/h/.local/share/aquaproj-aqua"},
		{name: "nothing", vars: map[string]string{}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := AquaRoot(installTestEnv(tc.vars, nil))
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("AquaRoot = %q, %v; want %q (error %v)", got, err, tc.want, tc.wantErr)
			}
		})
	}
	if got := (AquaTool{Root: "/r"}).BinDir(); got != "/r/bin" {
		t.Errorf("BinDir = %q", got)
	}
}

type aquaEnsureCase struct {
	name string
	// onPath is the `-v` output of an aqua on PATH; "" = none.
	onPath string
	// inRoot is the `-v` output of an aqua in the standard root; "" = none.
	inRoot      string
	fake        *installFake
	get         HTTPGetter
	timeout     time.Duration
	digest      string
	wantBinary  string // "path" or "root"
	wantVersion string
	wantBoot    bool
	wantErr     string
	wantBash    bool
}

func TestAquaEnsure(t *testing.T) {
	notFound := func(context.Context, string) (*http.Response, error) {
		return &http.Response{StatusCode: 404, Status: "404 Not Found", Body: io.NopCloser(strings.NewReader(""))}, nil
	}
	cases := []aquaEnsureCase{
		{name: "aqua on PATH at the minimum is used as it is", onPath: "aqua version 2.47.0", wantBinary: "path", wantVersion: "2.47.0"},
		{name: "aqua on PATH wins over the root", onPath: "aqua version 2.66.1", inRoot: "aqua version 2.10.0", wantBinary: "path", wantVersion: "2.66.1"},
		{name: "aqua in the standard root", inRoot: "aqua version 2.50.0 (abc)", wantBinary: "root", wantVersion: "2.50.0"},
		{name: "aqua below the minimum is never replaced", onPath: "aqua version 2.46.9", wantVersion: "2.46.9", wantErr: "update it yourself: aqua update-aqua"},
		{name: "aqua printing no version", onPath: "garbage", wantErr: "printed no version"},
		{name: "absent: bootstrap into the root", fake: &installFake{installerMake: true}, wantBinary: "root", wantVersion: "2.60.1", wantBoot: true, wantBash: true},
		{name: "download fails", get: func(context.Context, string) (*http.Response, error) { return nil, errors.New("offline") }, wantBoot: true, wantErr: "offline"},
		{name: "download 404", get: notFound, wantBoot: true, wantErr: "404"},
		{name: "installer fails", fake: &installFake{installerErr: errors.New("exit 2")}, wantBoot: true, wantBash: true, wantErr: "run aqua-installer: exit 2"},
		{name: "installer leaves no aqua", wantBoot: true, wantBash: true, wantErr: "is missing"},
		{name: "installer digest mismatch", fake: &installFake{installerMake: true}, digest: "00", wantBoot: true, wantErr: "digest mismatch"},
		{name: "installer ignores AQUA_VERSION", fake: &installFake{installerMake: true, installerVersion: "2.50.0"}, wantBoot: true, wantBash: true, wantErr: "does not report v2.60.1"},
		{name: "timeout", fake: &installFake{blockBash: true}, timeout: 20 * time.Millisecond, wantBoot: true, wantBash: true, wantErr: "timed out"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runAquaEnsureCase(t, tc) })
	}
}

func runAquaEnsureCase(t *testing.T, tc aquaEnsureCase) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "aquaproj-aqua")
	work := t.TempDir()
	fake := tc.fake
	if fake == nil {
		fake = &installFake{}
	}
	fake.root = root
	path := map[string]string{}
	bins := map[string]string{"path": filepath.Join(t.TempDir(), "bin", aquaCommand), "root": filepath.Join(root, "bin", aquaCommand)}
	if tc.onPath != "" {
		installWriteExec(t, bins["path"])
		fake.setVersion(bins["path"], tc.onPath)
		path[aquaCommand] = bins["path"]
	}
	if tc.inRoot != "" {
		installWriteExec(t, bins["root"])
		fake.setVersion(bins["root"], tc.inRoot)
	}
	get, digest := tc.get, tc.digest
	if get == nil {
		get = installOKGet
	}
	if digest == "" {
		digest = installFakeDigest
	}
	a := Aqua{Version: installPinnedAqua, MinVersion: "v2.47.0", Run: fake, HTTPGet: get, Output: io.Discard, WorkDir: work,
		Env: installTestEnv(map[string]string{"AQUA_ROOT_DIR": root, "PATH": "/usr/bin"}, path), Timeout: tc.timeout, InstallerSHA256: digest}
	got, err := a.Ensure(context.Background(), "tok")
	installRequireErr(t, err, tc.wantErr)
	if got.Version != tc.wantVersion || got.Bootstrapped != tc.wantBoot || got.Root != root {
		t.Errorf("aqua = %+v, want version %q bootstrapped %v root %s", got, tc.wantVersion, tc.wantBoot, root)
	}
	if tc.wantBinary != "" && got.Binary != bins[tc.wantBinary] {
		t.Errorf("binary = %q, want %q", got.Binary, bins[tc.wantBinary])
	}
	installCheckInstaller(t, fake, tc.wantBash, root)
	if leftovers, _ := filepath.Glob(filepath.Join(work, "aqua-installer-*")); len(leftovers) > 0 {
		t.Errorf("installer script left behind: %v", leftovers)
	}
}

func installCheckInstaller(t *testing.T, fake *installFake, want bool, root string) {
	t.Helper()
	bash := slices.IndexFunc(fake.calls, func(c sys.Command) bool { return c.Name == "bash" })
	if (bash >= 0) != want {
		t.Fatalf("installer ran = %v, want %v", bash >= 0, want)
	}
	if bash < 0 {
		return
	}
	env := fake.calls[bash].Env
	if installEnvValue(env, "AQUA_VERSION") != installPinnedAqua || installEnvValue(env, "AQUA_ROOT_DIR") != root {
		t.Errorf("installer AQUA_VERSION = %q, AQUA_ROOT_DIR = %q", installEnvValue(env, "AQUA_VERSION"), installEnvValue(env, "AQUA_ROOT_DIR"))
	}
}

func TestAquaEnsureWithoutRoot(t *testing.T) {
	a := Aqua{Env: installTestEnv(map[string]string{}, nil)}
	if _, err := a.Ensure(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "aqua's root") {
		t.Fatalf("err = %v", err)
	}
}

// failingBody fails mid-download.
type failingBody struct{}

func (failingBody) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

func TestDownloadInstaller(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	installWriteFile(t, file, "not a dir\n")
	broken := func(context.Context, string) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(failingBody{})}, nil
	}
	cases := []struct {
		name, work, digest, wantErr string
		get                         HTTPGetter
	}{
		{name: "verified download", work: t.TempDir(), digest: installFakeDigest, get: installOKGet},
		{name: "the work dir cannot be created", work: filepath.Join(file, "sub"), digest: installFakeDigest, get: installOKGet, wantErr: "create "},
		{name: "the body fails mid-download", work: t.TempDir(), digest: installFakeDigest, get: broken, wantErr: "connection reset"},
		{name: "the pinned digest applies by default", work: t.TempDir(), get: installOKGet, wantErr: "want " + AquaInstallerSHA256},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := Aqua{HTTPGet: tc.get, WorkDir: tc.work, InstallerSHA256: tc.digest}
			got, err := a.downloadInstaller(context.Background())
			installRequireErr(t, err, tc.wantErr)
			if tc.wantErr == "" {
				if _, err := os.Stat(got); err != nil || filepath.Dir(got) != tc.work {
					t.Errorf("installer = %q, want a file in %s", got, tc.work)
				}
				return
			}
			if leftovers, _ := filepath.Glob(filepath.Join(tc.work, "aqua-installer-*")); len(leftovers) > 0 {
				t.Errorf("installer script left behind: %v", leftovers)
			}
		})
	}
}
