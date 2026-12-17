package plugin

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
)

// These tests drive `gol plugin update` through the cobra command against
// a stand-in `gh` on PATH and a local asset server, so the refusal is proven at
// the layer a user reaches — including the update-all path, which calls the
// library without the accept option, and the flag's wiring into it. Nothing
// here reaches the network or a real `gh`.

const (
	provPlugin = "prov"
	provTag    = "plugins/prov/1.0.0"
)

// releaseServer serves plugin release assets from a local server and answers
// the `gh api` asset listing with whatever it currently publishes. Its gh
// stand-in answers `gh release download` with the published asset's bytes.
type releaseServer struct {
	mu      sync.Mutex
	body    []byte
	root    string
	listing string
	asset   string
}

func newReleaseServer(t *testing.T) *releaseServer {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell-script stand-in for gh")
	}
	r := &releaseServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		_, _ = w.Write(r.body)
	}))
	t.Cleanup(srv.Close)
	r.root = srv.URL

	binDir := t.TempDir()
	r.listing = filepath.Join(binDir, "listing")
	r.asset = filepath.Join(binDir, "asset")
	gh := "#!/bin/sh\n" +
		"if [ \"$1 $2\" = 'release download' ]; then\n" +
		"  for a in \"$@\"; do case \"$a\" in --output=*) out=\"${a#--output=}\";; esac; done\n" +
		"  exec cp '" + r.asset + "' \"$out\"\n" +
		"fi\n" +
		"cat '" + r.listing + "'\n"
	if err := os.WriteFile(filepath.Join(binDir, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatalf("writing gh stand-in: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return r
}

// publish serves a release of provPlugin at version, differing in bytes by
// extra, under assetName in release tag, with its own digest beside it — as
// someone able to replace a release asset can.
func (r *releaseServer) publish(t *testing.T, tag, assetName, version, extra string) (url, sha string) {
	t.Helper()
	body := provTarball(t, version, extra)
	sum := sha256.Sum256(body)
	sha = hex.EncodeToString(sum[:])
	url = r.root + "/releases/download/" + tag + "/" + assetName

	r.mu.Lock()
	r.body = body
	r.mu.Unlock()
	line := strings.Join([]string{assetName, url, "sha256:" + sha, tag}, " ") + "\n"
	if err := os.WriteFile(r.listing, []byte(line), 0o644); err != nil {
		t.Fatalf("writing asset listing: %v", err)
	}
	if err := os.WriteFile(r.asset, body, 0o644); err != nil {
		t.Fatalf("writing published asset: %v", err)
	}
	return url, sha
}

// platformAsset is a release asset name fetchReleaseAsset selects on this
// platform.
func platformAsset(stem string) string {
	return "golem-plugin-" + stem + "-" + runtime.GOOS + "-" + runtime.GOARCH + ".tar.gz"
}

// provTarball builds a release tarball for provPlugin.
func provTarball(t *testing.T, version, extra string) []byte {
	t.Helper()
	files := map[string]string{
		"plugin.yaml": "apiVersion: golem.udit.ca/v2\nname: " + provPlugin + "\nversion: " + version +
			"\nshortDescription: provenance probe\ngolemMajor: 1\nexamples: [\"gol prov\"]\ncommand: ./bin/b\n",
		"bin/b": "#!/bin/sh\ntrue\n",
	}
	if extra != "" {
		files["extra"] = extra
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range []string{"plugin.yaml", "bin/b", "extra"} {
		content, ok := files[name]
		if !ok {
			continue
		}
		hdr := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("writing tar header: %v", err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatalf("writing tar body: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("closing tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("closing gzip: %v", err)
	}
	return buf.Bytes()
}

// installProv installs provPlugin 1.0.0 from the release server into a fresh
// config dir and returns the plugin dir.
func installProv(t *testing.T, r *releaseServer) string {
	t.Helper()
	t.Cleanup(config.OverrideConfigDir(t.TempDir()))
	r.publish(t, provTag, platformAsset("prov"), "1.0.0", "")
	if err := os.MkdirAll(config.PluginDir(), 0o755); err != nil {
		t.Fatalf("creating plugin dir: %v", err)
	}
	if _, err := pluginpkg.Install("org/repo", config.PluginDir(), pluginpkg.InstallOpts{}); err != nil {
		t.Fatalf("installing the release fixture: %v", err)
	}
	return config.PluginDir()
}

// recordedSource reads the installed install record of provPlugin.
func recordedSource(t *testing.T, pluginDir string) pluginpkg.SourceInfo {
	t.Helper()
	m, err := pluginpkg.ParseManifest(filepath.Join(installedDirOf(pluginDir, provPlugin), "plugin.yaml"))
	if err != nil {
		t.Fatalf("reading installed manifest: %v", err)
	}
	if m.Source == nil {
		t.Fatal("installed manifest has no source record")
	}
	return *m.Source
}

// runUpdateCmd executes `plugin update args...` and returns its outcome.
func runUpdateCmd(args ...string) (stdout, stderr string, err error) {
	cmd := newUpdateCmd(func() string { return "" })
	cmd.SetArgs(args)
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

// TestUpdateCmd_RefusesChangedAsset proves each refusal of a changed release
// asset at the command layer, and that --accept-asset-change reaches the
// library for a named plugin.
func TestUpdateCmd_RefusesChangedAsset(t *testing.T) {
	tests := []struct {
		name string
		args []string
		// assetName, version and extra shape the release served at update
		// time, always in provTag.
		assetName, version, extra string

		wantErr    string
		wantStderr string
		wantStdout string
		// wantAccepted means the served asset must now be recorded;
		// otherwise the original record must be untouched.
		wantAccepted bool
	}{
		{
			name:       "update all refuses a substituted asset",
			assetName:  platformAsset("prov"),
			version:    "1.0.0",
			extra:      "payload",
			wantErr:    "one or more plugins failed to update",
			wantStderr: "✗ prov: release asset changed since it was installed",
		},
		{
			name:       "update all refuses an asset renamed within its release",
			assetName:  platformAsset("aaa"),
			version:    "1.0.1",
			extra:      "payload",
			wantErr:    "one or more plugins failed to update",
			wantStderr: "✗ prov: release asset changed since it was installed",
		},
		{
			name:      "named update refuses a substituted asset",
			args:      []string{provPlugin},
			assetName: platformAsset("prov"),
			version:   "1.0.0",
			extra:     "payload",
			wantErr:   "--accept-asset-change",
		},
		{
			name:         "named update accepts the change with the flag",
			args:         []string{provPlugin, "--accept-asset-change"},
			assetName:    platformAsset("aaa"),
			version:      "1.0.0",
			extra:        "rebuilt",
			wantStdout:   "✓ prov: installed v1.0.0 → v1.0.0 from a changed release asset",
			wantAccepted: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newReleaseServer(t)
			pluginDir := installProv(t, r)
			before := recordedSource(t, pluginDir)
			url, sha := r.publish(t, provTag, tt.assetName, tt.version, tt.extra)

			stdout, stderr, err := runUpdateCmd(tt.args...)

			assertCmdErr(t, err, tt.wantErr)
			if !strings.Contains(stderr, tt.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr, tt.wantStderr)
			}
			if !strings.Contains(stdout, tt.wantStdout) {
				t.Errorf("stdout = %q, want it to contain %q", stdout, tt.wantStdout)
			}
			got := recordedSource(t, pluginDir)
			if !tt.wantAccepted {
				if got != before {
					t.Errorf("record changed by a refused update:\n got  %+v\n want %+v", got, before)
				}
				assertNoExtraFile(t, pluginDir)
				return
			}
			if got.AssetURL != url || got.SHA256 != sha || got.ReleaseTag != provTag {
				t.Errorf("record = %+v, want the accepted asset %s (sha256 %s) in %s", got, url, sha, provTag)
			}
		})
	}
}

// TestUpdateCmd_AcceptIsOneShot proves accepting one change does not accept
// the next: the accepted asset becomes the record, and a later change to it is
// refused again unless it is accepted again.
func TestUpdateCmd_AcceptIsOneShot(t *testing.T) {
	r := newReleaseServer(t)
	pluginDir := installProv(t, r)

	r.publish(t, provTag, platformAsset("prov"), "1.0.0", "rebuilt")
	if _, _, err := runUpdateCmd(provPlugin, "--accept-asset-change"); err != nil {
		t.Fatalf("accepting the first change: %v", err)
	}
	accepted := recordedSource(t, pluginDir)

	r.publish(t, provTag, platformAsset("prov"), "1.0.0", "rebuilt again")
	_, _, err := runUpdateCmd(provPlugin)

	if !errors.Is(err, pluginpkg.ErrAssetChanged) {
		t.Fatalf("second, unaccepted change: error = %v, want ErrAssetChanged", err)
	}
	if got := recordedSource(t, pluginDir); got != accepted {
		t.Errorf("record = %+v, want the accepted one %+v kept", got, accepted)
	}
}

func assertCmdErr(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("Execute() error = %v, want success", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Execute() error = %v, want it to contain %q", err, want)
	}
}

// assertNoExtraFile asserts nothing from a refused release was extracted into
// the installed plugin.
func assertNoExtraFile(t *testing.T, pluginDir string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(pluginDir, provPlugin, "extra")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused release was extracted into the plugin (stat err = %v)", err)
	}
}
