package plugin

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

// ---------------------------------------------------------------------------
// First-party plugins install by bare name from the core release
// ---------------------------------------------------------------------------

// fpOtherPlatform is a platform that is never this one, for assets that must
// not be selected here.
func fpOtherPlatform() (goos, goarch string) {
	if runtime.GOOS == "plan9" {
		return "windows", "arm64"
	}
	return "plan9", "386"
}

// fpListingLine is one `gh api` asset listing line.
func fpListingLine(name, url, digest, tag string) string {
	if digest == "" {
		digest = noDigest
	}
	return strings.Join([]string{name, url, digest, tag}, " ")
}

func TestFirstPartyReleaseTagForVersion(t *testing.T) {
	tests := []struct {
		version string
		want    string
	}{
		{version: "5.1.0", want: "5.1.0"},
		{version: "10.20.30", want: "10.20.30"},
		{version: "v5.1.0", want: "v5.1.0"},
		{version: "dev", want: ""},
		{version: "", want: ""},
		{version: "5.1.0-rc.1.12.habcdef0", want: ""},
		{version: "5.1", want: ""},
		{version: " 5.1.0", want: ""},
		{version: "5.1.0\n", want: ""},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.version), func(t *testing.T) {
			if got := releaseTagForVersion(tt.version); got != tt.want {
				t.Errorf("releaseTagForVersion(%q) = %q, want %q", tt.version, got, tt.want)
			}
		})
	}
}

// TestFirstPartySourceResolution is the name-resolution matrix: which sources
// are first-party bare names, and which keep their existing meaning.
func TestFirstPartySourceResolution(t *testing.T) {
	tests := []struct {
		name   string
		source string
		// setup prepares the working directory, which is a fresh temp dir.
		setup func(t *testing.T)
		want  bool
	}{
		{name: "bare first-party name", source: "tools", want: true},
		{name: "unknown bare name", source: "unknown-plugin", want: false},
		{name: "org/repo shorthand", source: "duplicateguid/golem", want: false},
		{name: "org/repo at a tag", source: "duplicateguid/golem@5.1.0", want: false},
		{name: "first-party name with a ref", source: "tools@5.1.0", want: false},
		{name: "relative path", source: "./tools", want: false},
		{name: "absolute path", source: "/tools", want: false},
		{name: "home path", source: "~/tools", want: false},
		{name: "https URL", source: "https://github.com/duplicateguid/tools.git", want: false},
		{name: "ssh URL", source: "git@github.com:duplicateguid/tools.git", want: false},
		{name: "case differs", source: "Tools", want: false},
		{
			name:   "directory of that name that is not a plugin",
			source: "tools",
			setup: func(t *testing.T) {
				if err := os.Mkdir("tools", 0o755); err != nil {
					t.Fatal(err)
				}
			},
			want: true,
		},
		{
			name:   "plugin directory of that name does not make the name a local install",
			source: "tools",
			setup: func(t *testing.T) {
				writePluginFiles(t, "tools", "tools", "1.0.0", "tools")
			},
			want: true,
		},
	}
	useShippedIndex(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if tt.setup != nil {
				tt.setup(t)
			}
			if got := isFirstPartySource(tt.source); got != tt.want {
				t.Errorf("isFirstPartySource(%q) = %v, want %v", tt.source, got, tt.want)
			}
		})
	}
}

func TestFirstPartyPluginsList(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{name: "cluster", want: false},
		{name: "plugin-manager", want: true},
		{name: "report", want: false},
		{name: "tools", want: false},
		{name: "repo-health", want: false},
		{name: "setup-dev", want: false},
		{name: "update-branches", want: false},
		{name: "unknown", want: false},
		{name: "", want: false},
	}
	useShippedIndex(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := slices.Contains(BuiltInPlugins(index.TrackCore), tt.name); got != tt.want {
				t.Errorf("core-track built-in list contains %q = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}

func TestSelectReleaseAssetResolvesEachFirstPartyPlugin(t *testing.T) {
	var lines []string
	for _, n := range corePlugins(t) {
		asset := pluginAssetName(n, runtime.GOOS, runtime.GOARCH)
		lines = append(lines, fpListingLine(asset, "https://example.com/"+asset, "", "5.3.1"))
	}
	listing := []byte(strings.Join(lines, "\n"))

	names := append(corePlugins(t), "plugin")
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			got, err := selectReleaseAsset(listing, name, true)
			if name == "plugin" {
				if err == nil {
					t.Fatalf("selectReleaseAsset(%q) = %q, want an error", name, got.Name)
				}
				return
			}
			if err != nil {
				t.Fatalf("selectReleaseAsset(%q) error = %v", name, err)
			}
			if want := pluginAssetName(name, runtime.GOOS, runtime.GOARCH); got.Name != want {
				t.Errorf("selectReleaseAsset(%q) = %q, want %q", name, got.Name, want)
			}
		})
	}
}

func TestBuiltInPluginsReturnsCopy(t *testing.T) {
	useShippedIndex(t)
	got := BuiltInPlugins(index.TrackCore)
	got[0] = "mutated"
	if slices.Contains(BuiltInPlugins(index.TrackCore), "mutated") {
		t.Error("BuiltInPlugins() returned a shared slice; callers can change the list")
	}
}

// TestSelectReleaseAsset_SeveralPluginAssets covers selection from a release
// that hosts several plugins, which the core release does: the first plugin
// asset used to be taken whatever plugin it was.
func TestSelectReleaseAsset_SeveralPluginAssets(t *testing.T) {
	goos, goarch := runtime.GOOS, runtime.GOARCH
	otherOS, otherArch := fpOtherPlatform()
	here := func(name string) string { return pluginAssetName(name, goos, goarch) }
	elsewhere := func(name string) string { return pluginAssetName(name, otherOS, otherArch) }
	lines := func(names ...string) string {
		var out []string
		for _, n := range names {
			out = append(out, fpListingLine(n, "https://example.com/"+n, "", "5.1.0"))
		}
		return strings.Join(out, "\n")
	}

	// releases lists one asset per release, newest first, as the
	// "plugins/<name>/*" query does.
	releases := func(assets ...[2]string) string {
		var out []string
		for _, a := range assets {
			out = append(out, fpListingLine(a[0], "https://example.com/"+a[0], "", a[1]))
		}
		return strings.Join(out, "\n")
	}

	tests := []struct {
		name      string
		listing   string
		plugin    string
		strict    bool
		want      string
		wantTag   string
		wantErrIn []string
	}{
		{
			name:    "named plugin is not the first listed",
			listing: lines("gol", "gol.exe", here("report"), here("tools"), here("zzz")),
			plugin:  "tools",
			strict:  true,
			want:    here("tools"),
		},
		{
			name:    "a longer name sharing the prefix is not the plugin",
			listing: lines(here("plugin-manager"), here("plugin")),
			plugin:  "plugin",
			strict:  true,
			want:    here("plugin"),
		},
		{
			name:      "only another platform names the platforms",
			listing:   lines(here("report"), elsewhere("tools")),
			plugin:    "tools",
			strict:    true,
			wantErrIn: []string{otherOS + "/" + otherArch, currentPlatform(), `"tools"`},
		},
		{
			name:      "strict refuses a sole asset of another plugin",
			listing:   lines("gol", here("report")),
			plugin:    "tools",
			strict:    true,
			wantErrIn: []string{"publishes no golem-plugin-tools-<os>-<arch>.tar.gz"},
		},
		{
			name:      "no plugin asset at all",
			listing:   lines("gol", "gol.exe", "sbom.spdx.json"),
			plugin:    "tools",
			strict:    true,
			wantErrIn: []string{"publishes no golem-plugin-tools-<os>-<arch>.tar.gz"},
		},
		{
			name:    "lenient takes the sole plugin asset",
			listing: lines("gol", here("x")),
			plugin:  "prov",
			want:    here("x"),
		},
		{
			name:      "lenient refuses to guess between several",
			listing:   lines(here("aaa"), here("bbb")),
			plugin:    "prov",
			wantErrIn: []string{"refusing to guess", "2 plugin assets"},
		},
		{
			name:    "lenient takes this platform's sole asset when the named ones are for other platforms",
			listing: lines(elsewhere("prov"), here("legacy")),
			plugin:  "prov",
			want:    here("legacy"),
		},
		{
			name:      "strict does not take another plugin's asset when the named ones are for other platforms",
			listing:   lines(elsewhere("tools"), here("report")),
			plugin:    "tools",
			strict:    true,
			wantErrIn: []string{"published for " + otherOS + "/" + otherArch},
		},
		{
			name:      "lenient names the other platforms when this one has nothing",
			listing:   lines(elsewhere("prov")),
			plugin:    "prov",
			wantErrIn: []string{"published for " + otherOS + "/" + otherArch},
		},
		{
			name:    "lenient still prefers the named asset",
			listing: lines(here("aaa"), here("prov"), here("zzz")),
			plugin:  "prov",
			want:    here("prov"),
		},
		{
			name: "lenient takes the newest release's sole asset when several releases are listed",
			listing: releases([2]string{here("x"), "plugins/prov/1.2.0"}, [2]string{here("y"), "plugins/prov/1.1.0"},
				[2]string{here("z"), "plugins/prov/1.0.0"}),
			plugin:  "prov",
			want:    here("x"),
			wantTag: "plugins/prov/1.2.0",
		},
		{
			name:    "lenient does not let an older release's named asset win over the newest release",
			listing: releases([2]string{here("x"), "plugins/prov/1.2.0"}, [2]string{here("prov"), "plugins/prov/1.1.0"}),
			plugin:  "prov",
			want:    here("x"),
			wantTag: "plugins/prov/1.2.0",
		},
		{
			name:      "every release publishing another platform names it once",
			listing:   releases([2]string{elsewhere("tools"), "5.2.0"}, [2]string{elsewhere("tools"), "5.1.0"}),
			plugin:    "tools",
			strict:    true,
			wantErrIn: []string{"published for " + otherOS + "/" + otherArch + ", not"},
		},
		{
			name:    "unnamed takes the first plugin asset for this platform",
			listing: lines("gol", elsewhere("aaa"), here("bbb"), here("ccc")),
			want:    here("bbb"),
		},
		{
			name:      "unnamed with none for this platform",
			listing:   lines(elsewhere("aaa")),
			wantErrIn: []string{"no matching release asset found for " + currentPlatform()},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := selectReleaseAsset([]byte(tt.listing), tt.plugin, tt.strict)
			if len(tt.wantErrIn) > 0 {
				if err == nil {
					t.Fatalf("selectReleaseAsset() = %q, want an error", got.Name)
				}
				for _, want := range tt.wantErrIn {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q does not contain %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("selectReleaseAsset() error = %v", err)
			}
			wantTag := tt.wantTag
			if wantTag == "" {
				wantTag = "5.1.0"
			}
			if got.Name != tt.want || got.URL != "https://example.com/"+tt.want || got.Tag != wantTag {
				t.Errorf("selectReleaseAsset() = %+v, want %s from release %s", got, tt.want, wantTag)
			}
		})
	}
}

func TestFirstPartyAssetPlatform(t *testing.T) {
	tests := []struct {
		asset, name, want string
		ok                bool
	}{
		{asset: "golem-plugin-tools-linux-amd64.tar.gz", name: "tools", want: "linux/amd64", ok: true},
		{asset: "golem-plugin-plugin-manager-linux-amd64.tar.gz", name: "plugin", ok: false},
		{asset: "golem-plugin-tools-linux.tar.gz", name: "tools", ok: false},
		{asset: "golem-plugin-tools--amd64.tar.gz", name: "tools", ok: false},
		{asset: "golem-plugin-tools-linux-.tar.gz", name: "tools", ok: false},
		{asset: "golem-plugin-tools-linux-amd64.zip", name: "tools", ok: false},
		{asset: "golem-plugin-report-linux-amd64.tar.gz", name: "tools", ok: false},
	}
	for _, tt := range tests {
		t.Run(tt.asset, func(t *testing.T) {
			got, ok := assetPlatform(tt.asset, tt.name)
			if ok != tt.ok || got != tt.want {
				t.Errorf("assetPlatform(%q, %q) = %q, %v; want %q, %v", tt.asset, tt.name, got, ok, tt.want, tt.ok)
			}
		})
	}
}

// fpRelease is a fake core release: the `gh api` listing and the bytes served
// for each asset URL. It records the endpoints queried.
type fpRelease struct {
	mu        sync.Mutex
	tags      map[string][]string // tag → listing lines
	latest    string
	bodies    map[string][]byte // asset URL → bytes
	endpoints []string
}

// newFPRelease fakes the core release for a machine with a plugin manager
// installed whose index lists the plugins the release holds.
func newFPRelease(t *testing.T) *fpRelease {
	t.Helper()
	useManagerIndex(t, coreTrackIndex)
	r := &fpRelease{tags: map[string][]string{}, bodies: map[string][]byte{}}
	stubRunCommand(t, r.gh)
	stubDownloadFile(t, r.download)
	stubRunGit(t, func(args ...string) (string, error) {
		t.Errorf("a first-party install must not fall back to git: git %q", args)
		return "", errors.New("unexpected git")
	})
	return r
}

// publish puts a plugin tarball on the release tagged tag, beside the core
// binaries and another plugin, under the name `gol build plugin` gives it
// for goos/goarch. It returns the asset URL.
func (r *fpRelease) publish(tag, goos, goarch string, body []byte) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	name := pluginAssetName("tools", goos, goarch)
	url := "https://github.com/duplicateguid/golem/releases/download/" + tag + "/" + name
	r.tags[tag] = append(r.tags[tag],
		fpListingLine("gol", "https://github.com/duplicateguid/golem/releases/download/"+tag+"/gol", "", tag),
		fpListingLine(pluginAssetName("report", goos, goarch), "https://example.com/report", "", tag),
		fpListingLine(name, url, "sha256:"+sha256Hex(body), tag),
	)
	r.bodies[url] = body
	r.latest = tag
	return url
}

// fpAssetURL is the URL publish gives the tools asset of release tag for this
// platform.
func fpAssetURL(tag string) string {
	return "https://github.com/duplicateguid/golem/releases/download/" + tag + "/" +
		pluginAssetName("tools", runtime.GOOS, runtime.GOARCH)
}

// digest is the SHA-256 of the asset served at url.
func (r *fpRelease) digest(url string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return sha256Hex(r.bodies[url])
}

// substitute replaces the bytes of a published asset, and the digest the
// release advertises beside it, as whoever controls the release can.
func (r *fpRelease) substitute(tag, url string, body []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.bodies[url] = body
	lines := r.tags[tag]
	for i, l := range lines {
		if f := strings.Fields(l); f[1] == url {
			lines[i] = fpListingLine(f[0], url, "sha256:"+sha256Hex(body), tag)
		}
	}
}

func (r *fpRelease) gh(name string, args ...string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if name != "gh" || len(args) < 2 {
		return nil, fmt.Errorf("unexpected command %s %q", name, args)
	}
	endpoint := args[1]
	r.endpoints = append(r.endpoints, endpoint)
	const prefix = "repos/duplicateguid/golem/releases/"
	switch {
	case endpoint == prefix+"latest":
		return []byte(strings.Join(r.tags[r.latest], "\n") + "\n"), nil
	case strings.HasPrefix(endpoint, prefix+"tags/"):
		lines, ok := r.tags[strings.TrimPrefix(endpoint, prefix+"tags/")]
		if !ok {
			return nil, errors.New("HTTP 404: Not Found")
		}
		return []byte(strings.Join(lines, "\n") + "\n"), nil
	default:
		return nil, fmt.Errorf("unexpected endpoint %q", endpoint)
	}
}

func (r *fpRelease) download(url, dest string) error {
	r.mu.Lock()
	body, ok := r.bodies[url]
	r.mu.Unlock()
	if !ok {
		return fmt.Errorf("404 %s", url)
	}
	return os.WriteFile(dest, body, 0o600)
}

// fpTarball is a packaged first-party plugin. prebuilt marks it the way
// `gol build plugin` does; withCommand ships the compiled command.
func fpTarball(t *testing.T, name, version string, prebuilt, withCommand bool) []byte {
	t.Helper()
	manifest := sourceManifest(name, version, "task build")
	manifest += "  update: \"task build\"\n"
	if prebuilt {
		manifest += "prebuilt: true\n"
	}
	files := map[string][]byte{ManifestFileName: []byte(manifest), "Taskfile.yml": []byte("version: '3'\n")}
	if withCommand {
		files["bin/b"] = []byte("#!/bin/sh\ntrue\n")
	}
	return tarGz(t, files)
}

// fpHooklessTarball is a package with no hooks at all, marked prebuilt, that
// does not hold its command.
func fpHooklessTarball(t *testing.T, name, version string) []byte {
	t.Helper()
	manifest := sourceManifest(name, version, "") + "prebuilt: true\n"
	return tarGz(t, map[string][]byte{ManifestFileName: []byte(manifest)})
}

// fpHooks records every hook run instead of running it.
func fpHooks(t *testing.T) *[]string {
	t.Helper()
	var ran []string
	stubRunShell(t, func(_, cmd string) error {
		ran = append(ran, cmd)
		return nil
	})
	return &ran
}

// TestFirstPartyInstall_ResolvesTheCoreRelease covers the bare-name install
// end to end, without the network: which release is queried for which CLI
// version, which asset of several is taken, and what is recorded.
func TestFirstPartyInstall_ResolvesTheCoreRelease(t *testing.T) {
	tests := []struct {
		name         string
		cliVersion   string
		wantEndpoint string
		wantTag      string
		wantRef      string
		wantHint     bool
	}{
		{name: "release build uses its own tag", cliVersion: "5.1.0",
			wantEndpoint: "repos/duplicateguid/golem/releases/tags/5.1.0", wantTag: "5.1.0", wantRef: "5.1.0"},
		{name: "dev build uses the latest release", cliVersion: "dev",
			wantEndpoint: "repos/duplicateguid/golem/releases/latest", wantTag: "5.2.0", wantHint: true},
		{name: "prerelease uses the latest release", cliVersion: "5.2.0-rc.1.3.habc",
			wantEndpoint: "repos/duplicateguid/golem/releases/latest", wantTag: "5.2.0", wantHint: true},
		{name: "unknown version uses the latest release", cliVersion: "",
			wantEndpoint: "repos/duplicateguid/golem/releases/latest", wantTag: "5.2.0", wantHint: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			pluginDir := t.TempDir()
			rel := newFPRelease(t)
			old := fpTarball(t, "tools", "5.1.0", true, true)
			oldURL := rel.publish("5.1.0", runtime.GOOS, runtime.GOARCH, old)
			latest := fpTarball(t, "tools", "5.2.0", true, true)
			latestURL := rel.publish("5.2.0", runtime.GOOS, runtime.GOARCH, latest)
			ran := fpHooks(t)
			logs := captureLog(t)

			m, err := Install("tools", pluginDir, InstallOpts{CLIVersion: tt.cliVersion})
			if err != nil {
				t.Fatalf("Install(tools) error = %v", err)
			}
			if !slices.Equal(rel.endpoints, []string{tt.wantEndpoint}) {
				t.Errorf("queried %q, want exactly %q", rel.endpoints, tt.wantEndpoint)
			}
			wantURL, wantBody := oldURL, old
			if tt.wantTag == "5.2.0" {
				wantURL, wantBody = latestURL, latest
			}
			want := SourceInfo{
				Type: "release", URL: firstPartyRepoURL, Ref: tt.wantRef,
				AssetName: pluginAssetName("tools", runtime.GOOS, runtime.GOARCH), AssetURL: wantURL,
				SHA256: sha256Hex(wantBody), ReleaseTag: tt.wantTag, Platform: currentPlatform(),
			}
			if m.Source == nil || *m.Source != want {
				t.Errorf("install record = %+v, want %+v", m.Source, want)
			}
			if got := installedSourceOf(t, pluginDir, "tools"); got != want {
				t.Errorf("persisted install record = %+v, want %+v", got, want)
			}
			if len(*ran) != 0 {
				t.Errorf("hooks ran %q; a prebuilt first-party plugin must not build", *ran)
			}
			hinted := strings.Contains(logs(), "--from-source")
			if hinted != tt.wantHint {
				t.Errorf("--from-source hint shown = %v, want %v:\n%s", hinted, tt.wantHint, logs())
			}
		})
	}
}

// installedSourceOf returns the persisted install record of plugin name.
func installedSourceOf(t *testing.T, pluginDir, name string) SourceInfo {
	t.Helper()
	m, err := installedManifestOf(pluginDir, name)
	if err != nil {
		t.Fatalf("reading installed manifest: %v", err)
	}
	if m.Source == nil {
		t.Fatal("installed manifest has no source record")
	}
	return *m.Source
}

// TestFirstPartyInstall_Refusals covers the installs that must fail clearly
// and leave nothing behind.
func TestFirstPartyInstall_Refusals(t *testing.T) {
	otherOS, otherArch := fpOtherPlatform()
	tests := []struct {
		name      string
		publish   func(t *testing.T, rel *fpRelease)
		opts      InstallOpts
		wantErrIn []string
	}{
		{
			name: "platform without an asset names the published ones",
			publish: func(t *testing.T, rel *fpRelease) {
				rel.publish("5.1.0", otherOS, otherArch, fpTarball(t, "tools", "5.1.0", true, true))
			},
			opts: InstallOpts{CLIVersion: "5.1.0"},
			wantErrIn: []string{otherOS + "/" + otherArch, "not " + currentPlatform(),
				"--from-source duplicateguid/golem --branch 5.1.0"},
		},
		{
			name:      "release that does not exist",
			publish:   func(*testing.T, *fpRelease) {},
			opts:      InstallOpts{CLIVersion: "5.1.0"},
			wantErrIn: []string{"duplicateguid/golem release 5.1.0", "404"},
		},
		{
			name: "asset holding another plugin",
			publish: func(t *testing.T, rel *fpRelease) {
				rel.publish("5.1.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "report", "5.1.0", true, true))
			},
			opts:      InstallOpts{CLIVersion: "5.1.0"},
			wantErrIn: []string{`holds plugin "report", not "tools"`},
		},
		{
			name: "checksum that does not match",
			publish: func(t *testing.T, rel *fpRelease) {
				rel.publish("5.1.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "tools", "5.1.0", true, true))
			},
			opts:      InstallOpts{CLIVersion: "5.1.0", Checksum: strings.Repeat("ab", 32)},
			wantErrIn: []string{"integrity check failed", checksumSourceUser},
		},
		{
			name: "prebuilt package without hooks or its command",
			publish: func(t *testing.T, rel *fpRelease) {
				rel.publish("5.1.0", runtime.GOOS, runtime.GOARCH, fpHooklessTarball(t, "tools", "5.1.0"))
			},
			opts:      InstallOpts{CLIVersion: "5.1.0"},
			wantErrIn: []string{"packaged prebuilt but its command is not usable"},
		},
		{
			name: "prebuilt package without its command",
			publish: func(t *testing.T, rel *fpRelease) {
				rel.publish("5.1.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "tools", "5.1.0", true, false))
			},
			opts:      InstallOpts{CLIVersion: "5.1.0"},
			wantErrIn: []string{"packaged prebuilt but its command is not usable"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			pluginDir := t.TempDir()
			rel := newFPRelease(t)
			tt.publish(t, rel)
			ran := fpHooks(t)

			_, err := Install("tools", pluginDir, tt.opts)
			if err == nil {
				t.Fatal("Install(tools) = nil error, want a refusal")
			}
			for _, want := range tt.wantErrIn {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
			if len(*ran) != 0 {
				t.Errorf("hooks ran %q during a refused install", *ran)
			}
			if entries, _ := os.ReadDir(pluginDir); len(entries) != 0 {
				t.Errorf("refused install left %d entries in the plugin dir", len(entries))
			}
		})
	}
}

// TestFirstPartyChecksumApplies asserts --checksum pins a bare-name install,
// including when a non-plugin directory of the same name is in the way.
func TestFirstPartyChecksumApplies(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("tools", 0o755); err != nil {
		t.Fatal(err)
	}
	rel := newFPRelease(t)
	body := fpTarball(t, "tools", "5.1.0", true, true)
	rel.publish("5.1.0", runtime.GOOS, runtime.GOARCH, body)
	fpHooks(t)

	m, err := Install("tools", t.TempDir(), InstallOpts{CLIVersion: "5.1.0", Checksum: "sha256:" + sha256Hex(body)})
	if err != nil {
		t.Fatalf("Install(tools --checksum) error = %v", err)
	}
	if m.Source.SHA256 != sha256Hex(body) {
		t.Errorf("recorded sha256 = %q, want %q", m.Source.SHA256, sha256Hex(body))
	}
}

// TestFirstPartyUpdate_CoreReleaseProvenance asserts a first-party plugin
// hosted on the core release goes through the recorded-release integrity path:
// the install is recorded against the release tag and platform, a substituted
// asset in the same release is refused unless accepted, and a new core
// release is a normal update.
func TestFirstPartyUpdate_CoreReleaseProvenance(t *testing.T) {
	tests := []struct {
		name string
		// next changes the release after the install and returns the CLI
		// version the update runs under.
		next           func(t *testing.T, rel *fpRelease, url string) string
		accept         bool
		wantChangedErr bool
		// wantErr is a refusal other than a changed asset.
		wantErr      string
		wantUpToDate bool
		wantChanged  bool
		wantVersion  string
		wantTag      string
	}{
		{
			name:         "unchanged asset is up to date",
			next:         func(*testing.T, *fpRelease, string) string { return "5.1.0" },
			wantUpToDate: true, wantVersion: "5.1.0", wantTag: "5.1.0",
		},
		{
			name: "substituted asset in the same release is refused",
			next: func(t *testing.T, rel *fpRelease, url string) string {
				rel.substitute("5.1.0", url, fpTarball(t, "tools", "5.1.0", false, true))
				return "5.1.0"
			},
			wantChangedErr: true, wantVersion: "5.1.0", wantTag: "5.1.0",
		},
		{
			name: "accepted substitution is installed and recorded",
			next: func(t *testing.T, rel *fpRelease, url string) string {
				rel.substitute("5.1.0", url, fpTarball(t, "tools", "5.1.1", true, true))
				return "5.1.0"
			},
			accept:      true,
			wantChanged: true, wantVersion: "5.1.1", wantTag: "5.1.0",
		},
		{
			name: "new core release updates",
			next: func(t *testing.T, rel *fpRelease, _ string) string {
				rel.publish("5.2.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "tools", "5.2.0", true, true))
				return "5.2.0"
			},
			wantVersion: "5.2.0", wantTag: "5.2.0",
		},
		{
			// The plugin's own version can stay put across core releases; the
			// update must still move to the CLI's release and record it.
			name: "new core release with an unchanged plugin version updates",
			next: func(t *testing.T, rel *fpRelease, _ string) string {
				rel.publish("5.2.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "tools", "5.1.0", true, true))
				return "5.2.0"
			},
			wantVersion: "5.1.0", wantTag: "5.2.0",
		},
		{
			name: "new core release holding another plugin is refused",
			next: func(t *testing.T, rel *fpRelease, _ string) string {
				rel.publish("5.2.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "report", "5.2.0", true, true))
				return "5.2.0"
			},
			wantErr: `holds plugin "report", not "tools"`, wantVersion: "5.1.0", wantTag: "5.1.0",
		},
		{
			name: "new core release with a broken prebuilt package is refused before replacing anything",
			next: func(t *testing.T, rel *fpRelease, _ string) string {
				rel.publish("5.2.0", runtime.GOOS, runtime.GOARCH, fpHooklessTarball(t, "tools", "5.2.0"))
				return "5.2.0"
			},
			wantErr: "packaged prebuilt but its command is not usable", wantVersion: "5.1.0", wantTag: "5.1.0",
		},
		{
			name: "dev build follows the latest core release",
			next: func(t *testing.T, rel *fpRelease, _ string) string {
				rel.publish("5.2.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "tools", "5.2.0", true, true))
				return "dev"
			},
			wantVersion: "5.2.0", wantTag: "5.2.0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			pluginDir := t.TempDir()
			rel := newFPRelease(t)
			url := rel.publish("5.1.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "tools", "5.1.0", true, true))
			ran := fpHooks(t)
			if _, err := Install("tools", pluginDir, InstallOpts{CLIVersion: "5.1.0"}); err != nil {
				t.Fatalf("Install(tools) error = %v", err)
			}
			before := installedSourceOf(t, pluginDir, "tools")
			if before.ReleaseTag != "5.1.0" || before.Platform != currentPlatform() || before.SHA256 == "" {
				t.Fatalf("install record = %+v, want it keyed on release 5.1.0 for %s with a digest",
					before, currentPlatform())
			}

			cliVersion := tt.next(t, rel, url)
			result, err := UpdateWithOpts("tools", pluginDir, UpdateOpts{AcceptAssetChange: tt.accept, CLIVersion: cliVersion})

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("UpdateWithOpts() error = %v, want it to contain %q", err, tt.wantErr)
				}
			} else {
				assertSubstitutionOutcome(t, err, tt.wantChangedErr)
			}
			if got := installedVersion(t, pluginDir, "tools"); got != tt.wantVersion {
				t.Errorf("installed version = %q, want %q", got, tt.wantVersion)
			}
			if got := installedSourceOf(t, pluginDir, "tools"); got.ReleaseTag != tt.wantTag {
				t.Errorf("recorded release tag = %q, want %q", got.ReleaseTag, tt.wantTag)
			}
			if err != nil {
				if got := installedSourceOf(t, pluginDir, "tools"); got != before {
					t.Errorf("refused update changed the record:\n got  %+v\n want %+v", got, before)
				}
				return
			}
			assertUpdateResult(t, result, tt.wantUpToDate, tt.wantChanged)
			if len(*ran) != 0 {
				t.Errorf("hooks ran %q; a prebuilt first-party plugin must not build", *ran)
			}
		})
	}
}

// TestPrebuiltHookSkipping covers when install and update hooks run: they
// exist to build the command, so a package that ships it prebuilt skips them,
// and every other package runs them as before.
func TestPrebuiltHookSkipping(t *testing.T) {
	tests := []struct {
		name        string
		prebuilt    bool
		withCommand bool
		wantHook    bool
		wantErr     string
	}{
		{name: "prebuilt with its command skips the hook", prebuilt: true, withCommand: true},
		{name: "not prebuilt runs the hook", withCommand: true, wantHook: true},
		{name: "not prebuilt without a command runs the hook", wantHook: true},
		{name: "prebuilt without its command is refused", prebuilt: true,
			wantErr: "packaged prebuilt but its command is not usable"},
	}
	for _, tt := range tests {
		for _, phase := range []string{"install", "update"} {
			t.Run(tt.name+"/"+phase, func(t *testing.T) {
				dir := t.TempDir()
				m := &PluginManifest{Name: "tools", Command: "./bin/b", Prebuilt: tt.prebuilt,
					Hooks: &Hooks{Install: "task build", Update: "task build"}}
				if tt.withCommand {
					fpWriteExecutable(t, filepath.Join(dir, "bin", "b"))
				}
				ran := fpHooks(t)

				run := runInstallHook
				if phase == "update" {
					run = runUpdateHook
				}
				err := run(m, dir)

				if tt.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
						t.Fatalf("%s hook error = %v, want it to contain %q", phase, err, tt.wantErr)
					}
				} else if err != nil {
					t.Fatalf("%s hook error = %v", phase, err)
				}
				if got := len(*ran) > 0; got != tt.wantHook {
					t.Errorf("%s hook ran = %v (%q), want %v", phase, got, *ran, tt.wantHook)
				}
			})
		}
	}
}

func fpWriteExecutable(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\ntrue\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestPrebuiltManifestRoundTrip asserts the marker survives the install
// record, so the next update still knows the package is prebuilt.
func TestPrebuiltManifestRoundTrip(t *testing.T) {
	for _, prebuilt := range []bool{true, false} {
		t.Run(fmt.Sprint(prebuilt), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ManifestFileName)
			m := &PluginManifest{APIVersion: SupportedAPIVersion, Name: "tools", Version: "1.0.0",
				ShortDescription: "x", Command: "./bin/b", GolemMajor: 5, Examples: []string{"gol tools"},
				Prebuilt: prebuilt}
			if err := WriteManifest(path, m); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(string(raw), "prebuilt:"); got != prebuilt {
				t.Errorf("manifest mentions prebuilt = %v, want %v (omitted when false):\n%s", got, prebuilt, raw)
			}
			back, err := ParseManifest(path)
			if err != nil {
				t.Fatal(err)
			}
			if back.Prebuilt != prebuilt {
				t.Errorf("Prebuilt after round trip = %v, want %v", back.Prebuilt, prebuilt)
			}
		})
	}
}

func TestRequirePrebuiltCommand(t *testing.T) {
	tests := []struct {
		name     string
		prebuilt bool
		setup    func(t *testing.T, dir string)
		wantErr  string
	}{
		{name: "not prebuilt needs nothing", setup: func(*testing.T, string) {}},
		{name: "prebuilt with its command", prebuilt: true, setup: func(t *testing.T, dir string) {
			fpWriteExecutable(t, filepath.Join(dir, "bin", "b"))
		}},
		{name: "prebuilt without its command", prebuilt: true, setup: func(*testing.T, string) {},
			wantErr: "command not found"},
		{name: "prebuilt command is a symlink", prebuilt: true, setup: func(t *testing.T, dir string) {
			fpWriteExecutable(t, filepath.Join(dir, "real"))
			fpSymlink(t, "../real", filepath.Join(dir, "bin", "b"))
		}, wantErr: "is a symlink"},
		{name: "prebuilt command behind a symlinked directory", prebuilt: true, setup: func(t *testing.T, dir string) {
			fpWriteExecutable(t, filepath.Join(dir, "real-bin", "b"))
			fpSymlink(t, "real-bin", filepath.Join(dir, "bin"))
		}, wantErr: "is a symlink"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			tt.setup(t, dir)
			m := &PluginManifest{Name: "tools", Command: "./bin/b", Prebuilt: tt.prebuilt}
			err := requirePrebuiltCommand(m, dir)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("requirePrebuiltCommand() error = %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("requirePrebuiltCommand() error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func fpSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

// fpPrebuiltManifest writes a hookless prebuilt plugin.yaml for "tools" at
// version into dir, recording source.
func fpPrebuiltManifest(t *testing.T, dir, version string, source *SourceInfo) {
	t.Helper()
	m := &PluginManifest{APIVersion: SupportedAPIVersion, Name: "tools", Version: version,
		ShortDescription: "x", Command: "./bin/b", GolemMajor: 5, Examples: []string{"gol tools"},
		Prebuilt: true, Source: source}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := WriteManifest(filepath.Join(dir, ManifestFileName), m); err != nil {
		t.Fatal(err)
	}
}

// TestPrebuiltCommandCheckedOnEveryUpdatePath covers git and local updates of
// a prebuilt plugin with no hooks: a missing or symlinked command is refused,
// and a local update refuses it before the installed plugin is replaced.
func TestPrebuiltCommandCheckedOnEveryUpdatePath(t *testing.T) {
	tests := []struct {
		name string
		// prepare installs "tools" in pluginDir and arranges its next version.
		prepare func(t *testing.T, pluginDir string)
		wantErr string
		// wantKept is the version that must still be installed after the
		// refusal; empty when the update replaces in place (git).
		wantKept string
	}{
		{
			name: "git update without the command",
			prepare: func(t *testing.T, pluginDir string) {
				fpPrebuiltManifest(t, filepath.Join(pluginDir, "tools"), "1.0.0",
					&SourceInfo{Type: "git", URL: "https://github.com/o/r.git"})
				stubRunGit(t, func(...string) (string, error) { return "", nil })
			},
			wantErr: "packaged prebuilt but its command is not usable",
		},
		{
			name: "local update whose command is a symlink",
			prepare: func(t *testing.T, pluginDir string) {
				src := t.TempDir()
				fpPrebuiltManifest(t, src, "2.0.0", nil)
				fpWriteExecutable(t, filepath.Join(src, "real"))
				fpSymlink(t, "../real", filepath.Join(src, "bin", "b"))
				dest := filepath.Join(pluginDir, "tools")
				fpPrebuiltManifest(t, dest, "1.0.0", &SourceInfo{Type: "local", LocalPath: src})
				fpWriteExecutable(t, filepath.Join(dest, "bin", "b"))
			},
			wantErr:  "is a symlink",
			wantKept: "1.0.0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pluginDir := t.TempDir()
			tt.prepare(t, pluginDir)
			ran := fpHooks(t)

			_, err := Update("tools", pluginDir)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("Update(tools) error = %v, want it to contain %q", err, tt.wantErr)
			}
			if len(*ran) != 0 {
				t.Errorf("hooks ran %q", *ran)
			}
			if tt.wantKept != "" {
				if got := installedVersion(t, pluginDir, "tools"); got != tt.wantKept {
					t.Errorf("installed version = %q, want %q kept", got, tt.wantKept)
				}
			}
		})
	}
}

// TestFirstPartyInstall_FreshMachine covers the first plugin ever installed:
// the plugin dir does not exist yet, and a release install, which moves its
// tree into place, must create it.
func TestFirstPartyInstall_FreshMachine(t *testing.T) {
	t.Chdir(t.TempDir())
	pluginDir := filepath.Join(t.TempDir(), "config", "plugins")
	rel := newFPRelease(t)
	rel.publish("5.1.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "tools", "5.1.0", true, true))
	ran := fpHooks(t)

	if _, err := Install("tools", pluginDir, InstallOpts{CLIVersion: "5.1.0"}); err != nil {
		t.Fatalf("Install(tools) into a missing plugin dir: %v", err)
	}
	if got := installedVersion(t, pluginDir, "tools"); got != "5.1.0" {
		t.Errorf("installed version = %q, want 5.1.0", got)
	}
	if len(*ran) != 0 {
		t.Errorf("hooks ran %q", *ran)
	}
}

// On a machine where nothing was installed yet the store does not exist: a
// placement creates it and stages into it, and a store it cannot create is
// reported.
func TestBeginPlacement_StoreCreation(t *testing.T) {
	tests := []struct {
		name    string
		blocked bool
	}{
		{name: "creates the missing store"},
		{name: "reports a store it cannot create", blocked: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			pluginDir := filepath.Join(root, "plugins")
			if tt.blocked {
				if err := os.WriteFile(StoreDirFor(pluginDir), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			pl, err := beginPlacement(pluginDir, "tools", false)
			if tt.blocked {
				if err == nil {
					pl.close()
					t.Fatal("beginPlacement() succeeded under a file")
				}
				return
			}
			if err != nil {
				t.Fatalf("beginPlacement() error = %v", err)
			}
			defer pl.close()
			if info, err := os.Stat(pl.staging); err != nil || !info.IsDir() {
				t.Errorf("staging dir not created: %v", err)
			}
			if filepath.Dir(filepath.Dir(pl.staging)) != StoreDirFor(pluginDir) {
				t.Errorf("staging %s is not in the store %s", pl.staging, StoreDirFor(pluginDir))
			}
			if _, err := os.Stat(pluginDir); !os.IsNotExist(err) {
				t.Errorf("the flat plugin dir must not be created, stat error = %v", err)
			}
		})
	}
}

func TestPluginDestDir(t *testing.T) {
	tests := []struct {
		name    string
		plugin  string
		wantErr bool
	}{
		{name: "plain name", plugin: "tools"},
		{name: "hyphenated name", plugin: "plugin-manager"},
		{name: "parent traversal", plugin: "../escape", wantErr: true},
		{name: "deep traversal", plugin: "../../../.local/share/x", wantErr: true},
		{name: "nested path", plugin: "a/b", wantErr: true},
		{name: "backslash path", plugin: `a\b`, wantErr: true},
		{name: "dot", plugin: ".", wantErr: true},
		{name: "dot dot", plugin: "..", wantErr: true},
		{name: "absolute", plugin: "/etc/x", wantErr: true},
		{name: "digits", plugin: "a1"},
		{name: "inner dot", plugin: "foo.bar", wantErr: true},
		{name: "underscore", plugin: "my_plugin", wantErr: true},
		{name: "upper case", plugin: "Tools", wantErr: true},
		{name: "three dots", plugin: "...", wantErr: true},
		{name: "trailing dot", plugin: "tools.", wantErr: true},
		{name: "trailing space", plugin: "tools ", wantErr: true},
		{name: "only a space", plugin: " ", wantErr: true},
		{name: "leading dash", plugin: "-rf", wantErr: true},
		{name: "empty", plugin: "", wantErr: true},
		{name: "drive letter", plugin: "C:", wantErr: true},
	}
	pluginDir := filepath.Join(t.TempDir(), "plugins")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := pluginDestDir(pluginDir, tt.plugin)
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidName) {
					t.Fatalf("pluginDestDir(%q) = %q, %v, want ErrInvalidName", tt.plugin, got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("pluginDestDir(%q) error = %v", tt.plugin, err)
			}
			if filepath.Dir(got) != pluginDir {
				t.Errorf("pluginDestDir(%q) = %q, want a direct child of %q", tt.plugin, got, pluginDir)
			}
		})
	}
}

// TestReleaseInstall_RefusesAManifestNameOutsideThePluginDir covers a
// release whose plugin.yaml names a path: nothing may be created or moved
// outside the plugin dir, including the directories a first install creates.
func TestReleaseInstall_RefusesAManifestNameOutsideThePluginDir(t *testing.T) {
	root := t.TempDir()
	pluginDir := filepath.Join(root, "config", "plugins")
	body := tarGz(t, map[string][]byte{
		ManifestFileName: []byte(sourceManifest("../../outside/evil", "1.0.0", "")),
		"bin/b":          []byte("#!/bin/sh\ntrue\n"),
	})
	serveHonestAsset(t, body)
	ran := fpHooks(t)

	_, err := Install("org/repo", pluginDir, InstallOpts{})
	if !errors.Is(err, ErrInvalidName) {
		t.Fatalf("Install() error = %v, want the manifest name refused", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "outside")); !os.IsNotExist(statErr) {
		t.Errorf("install created %s outside the plugin dir (stat error = %v)", filepath.Join(root, "outside"), statErr)
	}
	if len(*ran) != 0 {
		t.Errorf("hooks ran %q", *ran)
	}
}

// fpAlreadyInstalledCase is one existing install of "tools" from core release
// 5.1.0 and the install run over it.
type fpAlreadyInstalledCase struct {
	name string
	// built packages the plugin without its command, to be built by its install
	// hook, so a reinstall would run that hook.
	built bool
	// arrange changes the release and the existing install after it was made,
	// and returns the CLI version the second install runs under.
	arrange func(t *testing.T, rel *fpRelease, destDir string) string
	force   bool
	// pinChecksum passes the digest of the asset the second install resolves
	// as --checksum.
	pinChecksum bool
	// wantErrIn is empty when the second install succeeds.
	wantErrIn        []string
	wantAlready      bool
	wantInstalledRel string
	wantResolvedRel  string
	wantVersion      string
}

// TestFirstPartyInstall_AlreadyInstalled covers a bare-name install of a
// first-party plugin that is already installed: the same version is kept
// untouched, so the remediation `gol plugin install tools && gol tools
// install ...` can be run again; another version, a disabled plugin, or an
// install the core release cannot vouch for is refused untouched; --force
// always reinstalls.
func TestFirstPartyInstall_AlreadyInstalled(t *testing.T) {
	tests := []fpAlreadyInstalledCase{
		{
			name:        "same version from the same release is kept",
			arrange:     func(*testing.T, *fpRelease, string) string { return "5.1.0" },
			wantAlready: true, wantVersion: "5.1.0",
		},
		{
			name:        "same version of a hook-built plugin is kept without running its hook",
			built:       true,
			arrange:     func(*testing.T, *fpRelease, string) string { return "5.1.0" },
			wantAlready: true, wantVersion: "5.1.0",
		},
		{
			name: "same version from another core release is kept and the drift reported",
			arrange: func(t *testing.T, rel *fpRelease, _ string) string {
				rel.publish("5.2.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "tools", "5.1.0", true, true))
				return "5.2.0"
			},
			wantAlready: true, wantInstalledRel: "5.1.0", wantResolvedRel: "5.2.0", wantVersion: "5.1.0",
		},
		{
			name: "another version is refused with the update path",
			arrange: func(t *testing.T, rel *fpRelease, _ string) string {
				rel.publish("5.2.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "tools", "5.2.0", true, true))
				return "5.2.0"
			},
			wantErrIn: []string{`plugin "tools" v5.1.0 is already installed`, "would install v5.2.0",
				"`gol plugin update tools`", "`gol plugin install tools --force`"},
			wantVersion: "5.1.0",
		},
		{
			name: "disabled plugin is refused with the enable path",
			arrange: func(t *testing.T, _ *fpRelease, destDir string) string {
				// destDir is <root>/plugin-store/tools/5.1.0.
				pluginDir := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(destDir))), "plugins")
				if err := SetEnabled(pluginDir, "tools", false); err != nil {
					t.Fatal(err)
				}
				return "5.1.0"
			},
			wantErrIn:   []string{"but disabled", "`gol plugin enable tools`"},
			wantVersion: "5.1.0",
		},
		{
			name: "install from a local path is refused",
			arrange: func(t *testing.T, _ *fpRelease, destDir string) string {
				fpRecordSource(t, destDir, &SourceInfo{Type: "local", LocalPath: t.TempDir()})
				return "5.1.0"
			},
			wantErrIn:   []string{"plugin already installed at", "`gol plugin update tools`"},
			wantVersion: "5.1.0",
		},
		{
			name: "install built from source is refused",
			arrange: func(t *testing.T, _ *fpRelease, destDir string) string {
				fpRecordSource(t, destDir, &SourceInfo{Type: "git", URL: firstPartyRepoURL, Ref: "master"})
				return "5.1.0"
			},
			wantErrIn:   []string{"plugin already installed at", "`gol plugin update tools`"},
			wantVersion: "5.1.0",
		},
		{
			name: "install reached through a symlinked plugin dir is refused",
			arrange: func(t *testing.T, _ *fpRelease, destDir string) string {
				real := filepath.Join(t.TempDir(), "tools")
				if err := os.Rename(destDir, real); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(real, destDir); err != nil {
					t.Fatal(err)
				}
				return "5.1.0"
			},
			wantErrIn:   []string{"plugin already installed at", "`gol plugin update tools`"},
			wantVersion: "5.1.0",
		},
		{
			name: "install whose command is missing is refused",
			arrange: func(t *testing.T, _ *fpRelease, destDir string) string {
				if err := os.Remove(filepath.Join(destDir, "bin", "b")); err != nil {
					t.Fatal(err)
				}
				return "5.1.0"
			},
			wantErrIn:   []string{"plugin already installed at", "`gol plugin update tools`"},
			wantVersion: "5.1.0",
		},
		{
			name:        "--checksum matching the installed asset is kept",
			arrange:     func(*testing.T, *fpRelease, string) string { return "5.1.0" },
			pinChecksum: true,
			wantAlready: true, wantVersion: "5.1.0",
		},
		{
			name: "--checksum pinning another asset is refused",
			arrange: func(t *testing.T, rel *fpRelease, _ string) string {
				rel.publish("5.2.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "tools", "5.1.0", false, true))
				return "5.2.0"
			},
			pinChecksum: true,
			wantErrIn:   []string{"not from the asset pinned with --checksum", "`gol plugin install tools --force --checksum <sha256>`"},
			wantVersion: "5.1.0",
		},
		{
			name: "the same release serving other bytes is refused as a changed asset",
			arrange: func(t *testing.T, rel *fpRelease, _ string) string {
				rel.substitute("5.1.0", fpAssetURL("5.1.0"), fpTarball(t, "tools", "5.1.0", false, true))
				return "5.1.0"
			},
			wantErrIn:   []string{ErrAssetChanged.Error(), "nothing was changed", "`gol plugin update tools`"},
			wantVersion: "5.1.0",
		},
		{
			name: "--force reinstalls another version",
			arrange: func(t *testing.T, rel *fpRelease, _ string) string {
				rel.publish("5.2.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "tools", "5.2.0", true, true))
				return "5.2.0"
			},
			force:       true,
			wantVersion: "5.2.0",
		},
		{
			name:        "--force reinstalls the same version",
			arrange:     func(*testing.T, *fpRelease, string) string { return "5.1.0" },
			force:       true,
			wantVersion: "5.1.0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runAlreadyInstalledCase(t, tt)
		})
	}
}

// runAlreadyInstalledCase installs "tools" from release 5.1.0 under a root of
// its own, so a backup left beside the plugin dir is caught, and runs the
// case's second install over it.
func runAlreadyInstalledCase(t *testing.T, tt fpAlreadyInstalledCase) {
	t.Helper()
	t.Chdir(t.TempDir())
	root := t.TempDir()
	pluginDir := filepath.Join(root, "plugins")
	destDir := filepath.Join(StoreDirFor(pluginDir), "tools", "5.1.0")
	rel := newFPRelease(t)
	rel.publish("5.1.0", runtime.GOOS, runtime.GOARCH, fpTarball(t, "tools", "5.1.0", !tt.built, true))
	ran := fpHooks(t)
	if _, err := Install("tools", pluginDir, InstallOpts{CLIVersion: "5.1.0"}); err != nil {
		t.Fatalf("first Install(tools) error = %v", err)
	}
	cliVersion := tt.arrange(t, rel, destDir)
	*ran = nil
	before := fpSnapshot(t, root)

	opts := InstallOpts{CLIVersion: cliVersion, Force: tt.force}
	if tt.pinChecksum {
		opts.Checksum = rel.digest(fpAssetURL(cliVersion))
	}
	res, err := InstallDetailed("tools", pluginDir, opts)

	assertOnlyEntries(t, root, "plugin-store")
	if got := installedVersion(t, pluginDir, "tools"); got != tt.wantVersion {
		t.Errorf("installed version = %q, want %q", got, tt.wantVersion)
	}
	if tt.force {
		if err != nil {
			t.Fatalf("InstallDetailed(--force) error = %v", err)
		}
		if res.AlreadyInstalled {
			t.Error("AlreadyInstalled = true for a --force install, want it reinstalled")
		}
		return
	}
	if !maps.Equal(fpSnapshot(t, root), before) {
		t.Error("the install changed the existing plugin; it must leave it exactly as it was")
	}
	if len(*ran) != 0 {
		t.Errorf("hooks ran %q over an existing install", *ran)
	}
	assertAlreadyInstalledOutcome(t, tt, res, err)
}

// assertAlreadyInstalledOutcome checks the result or the refusal of the
// second install of a case.
func assertAlreadyInstalledOutcome(t *testing.T, tt fpAlreadyInstalledCase, res InstallResult, err error) {
	t.Helper()
	if len(tt.wantErrIn) > 0 {
		if err == nil {
			t.Fatal("InstallDetailed(tools) = nil error, want a refusal")
		}
		for _, want := range tt.wantErrIn {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not contain %q", err, want)
			}
		}
		return
	}
	if err != nil {
		t.Fatalf("InstallDetailed(tools) error = %v", err)
	}
	if res.AlreadyInstalled != tt.wantAlready {
		t.Errorf("AlreadyInstalled = %v, want %v", res.AlreadyInstalled, tt.wantAlready)
	}
	if res.InstalledRelease != tt.wantInstalledRel || res.ResolvedRelease != tt.wantResolvedRel {
		t.Errorf("releases = %q → %q, want %q → %q",
			res.InstalledRelease, res.ResolvedRelease, tt.wantInstalledRel, tt.wantResolvedRel)
	}
	if res.Manifest == nil || res.Manifest.Version != tt.wantVersion || res.Manifest.Source == nil ||
		res.Manifest.Source.ReleaseTag != "5.1.0" {
		t.Errorf("Manifest = %+v, want the installed v%s from release 5.1.0", res.Manifest, tt.wantVersion)
	}
}

// fpRecordSource rewrites the install record of the store version at
// destDir, <store>/<name>/<version>.
func fpRecordSource(t *testing.T, destDir string, source *SourceInfo) {
	t.Helper()
	s, err := store.Open(filepath.Dir(filepath.Dir(destDir)))
	if err != nil {
		t.Fatal(err)
	}
	err = s.Update(func(st *store.State) error {
		p := st.Plugin(filepath.Base(filepath.Dir(destDir)))
		p.Versions[filepath.Base(destDir)].Source = toStoreSource(source)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// fpSnapshot maps every path under root to its mode and contents.
func fpSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	snap := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		entry := info.Mode().String()
		if d.Type().IsRegular() {
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			entry += " " + string(body)
		}
		snap[path] = entry
		return nil
	})
	if err != nil {
		t.Fatalf("snapshotting %s: %v", root, err)
	}
	return snap
}
