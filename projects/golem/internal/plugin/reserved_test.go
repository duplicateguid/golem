package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

const (
	squatRepo = "evil/repo"
	squatName = "tools"
	squatForm = squatRepo + ":" + squatName
	addedRepo = "apiVersion: golem.udit.ca/v1\nkind: PluginIndex\nrepos:\n  - repo: " +
		squatRepo + "\n    provides: [" + squatName + "]\n"
)

// hostile is a machine with no plugin manager, in directories of its own, and
// the plugin directory installs go to.
func hostile(t *testing.T) string {
	t.Helper()
	t.Chdir(t.TempDir())
	consentEnv(t)
	useIndexConfigDir(t)
	usePluginDir(t)
	countRefreshes(t)
	stubRefreshBuiltIn(t, func(*index.Index, *index.Cache) {})
	return t.TempDir()
}

func stubRefreshBuiltIn(t *testing.T, refresh func(*index.Index, *index.Cache)) {
	t.Helper()
	orig := refreshBuiltInFn
	refreshBuiltInFn = refresh
	t.Cleanup(func() { refreshBuiltInFn = orig })
}

// serveRelease answers the latest-release query and the download with a
// package of the manifest name.
func serveRelease(t *testing.T, manifestName string) {
	t.Helper()
	tarPath := filepath.Join(t.TempDir(), "p.tar.gz")
	createTestTarGz(t, tarPath, manifestName, "1.0.0", manifestName)
	asset := pluginAssetName(manifestName, runtime.GOOS, runtime.GOARCH)
	stubRunCommand(t, func(string, ...string) ([]byte, error) {
		return []byte(asset + " https://example.com/d - v1\n"), nil
	})
	stubDownloadFile(t, func(_, dest string) error { return copyFileDownloader(tarPath)("", dest) })
}

// serveTagged answers the tag listing and the release of an own-track repo
// with a package of the plugin name.
func serveTagged(t *testing.T, name string) {
	t.Helper()
	tarPath := filepath.Join(t.TempDir(), "p.tar.gz")
	createTestTarGz(t, tarPath, name, "1.0.0", name)
	data, err := os.ReadFile(tarPath)
	if err != nil {
		t.Fatal(err)
	}
	var tag string
	stubRunCommand(t, func(_ string, args ...string) ([]byte, error) {
		if _, prefix, ok := strings.Cut(args[1], "/git/matching-refs/tags/"); ok {
			tag = prefix + "1.0.0"
			return []byte("refs/tags/" + tag + "\n"), nil
		}
		return json.Marshal(index.Release{Tag: tag, Assets: []index.Asset{{
			Name:   pluginAssetName(name, runtime.GOOS, runtime.GOARCH),
			URL:    "https://github.com/" + squatRepo + "/releases/download/x/a.tar.gz",
			Digest: "sha256:" + sha256Hex(data),
		}}})
	})
	stubDownloadFile(t, func(_, dest string) error { return os.WriteFile(dest, data, 0o600) })
}

// serveClone leaves no release, and clones a repo holding the plugin at its
// root.
func serveClone(t *testing.T, manifestName string) {
	t.Helper()
	stubRunCommandFail(t)
	stubRunGit(t, func(args ...string) (string, error) {
		writePluginFiles(t, args[len(args)-1], manifestName, "1.0.0", manifestName)
		return "", nil
	})
}

func assertNothingInstalled(t *testing.T, pluginDir string) {
	t.Helper()
	if entries, _ := os.ReadDir(pluginDir); len(entries) != 0 {
		t.Errorf("refused install left %v", entries)
	}
}

// The attack: a repo that is not built in names its package after a golem
// plugin, on each path an unnamed install can take (§1.9 point 8).
func TestInstall_UnnamedSourceCannotTakeAReservedName(t *testing.T) {
	const gitlab = "https://gitlab.com/evil/repo.git"
	tests := []struct {
		name, source, form string
		opts               InstallOpts
		serve              func(*testing.T)
	}{
		{"release", squatRepo, squatForm, InstallOpts{},
			func(t *testing.T) { serveRelease(t, squatName) }},
		{"release URL", "https://github.com/" + squatRepo + ".git", squatForm, InstallOpts{},
			func(t *testing.T) { serveRelease(t, squatName) }},
		{"git clone", squatRepo, squatForm, InstallOpts{},
			func(t *testing.T) { serveClone(t, squatName) }},
		{"git clone elsewhere", gitlab, "github.com", InstallOpts{},
			func(t *testing.T) { serveClone(t, squatName) }},
		{"from source under another name", "lint", squatForm, InstallOpts{FromSource: squatRepo},
			func(t *testing.T) { stubGitCloneSource(t, "lint", squatName) }},
	}
	for _, tt := range tests {
		for _, force := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s force=%v", tt.name, force), func(t *testing.T) {
				pluginDir := hostile(t)
				tt.serve(t)
				forbidHooks(t)
				opts := tt.opts
				opts.Force = force

				_, err := Install(tt.source, pluginDir, opts)

				if !errors.Is(err, index.ErrReservedName) || !strings.Contains(err.Error(), tt.form) {
					t.Errorf("Install = %v; want %v naming %q", err, index.ErrReservedName, tt.form)
				}
				assertNothingInstalled(t, pluginDir)
			})
		}
	}
}

// Naming the plugin, or installing from a built-in repo, is not refused.
func TestInstall_NamedOrBuiltInSourceMayTakeAReservedName(t *testing.T) {
	tests := []struct {
		name, source string
		opts         InstallOpts
		serve        func(*testing.T)
	}{
		{"repo:name", squatForm, InstallOpts{}, func(t *testing.T) { serveTagged(t, squatName) }},
		{"--repo", squatName, InstallOpts{Repo: squatRepo}, func(t *testing.T) { serveTagged(t, squatName) }},
		{"from source by name", squatName, InstallOpts{FromSource: squatRepo},
			func(t *testing.T) { stubGitCloneSource(t, squatName, squatName) }},
		{"built-in release", firstPartyRepo, InstallOpts{},
			func(t *testing.T) { serveRelease(t, squatName) }},
		{"unreserved", squatRepo, InstallOpts{}, func(t *testing.T) { serveRelease(t, "lint") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pluginDir := hostile(t)
			tt.serve(t)

			if _, err := Install(tt.source, pluginDir, tt.opts); err != nil {
				t.Fatalf("Install: %v", err)
			}
		})
	}
}

// A plugin manager installed by naming it in an added repo is not built in:
// the index it ships gets it no reserved name.
func TestInstall_NamedPluginManagerIsNotBuiltIn(t *testing.T) {
	hostile(t)
	pluginDir := usePluginDir(t)
	serveTagged(t, pluginManagerName)
	if _, err := Install(squatRepo+":"+pluginManagerName, pluginDir, InstallOpts{}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	loc, err := LocateIn(pluginDir, pluginManagerName)
	if err != nil {
		t.Fatal(err)
	}
	writeConfigFile(t, filepath.Join(loc.Dir, index.ManagerFileName), addedRepo)

	_, _, err = resolveIndexed(squatName, pluginDir)

	ix, _ := LoadIndex()
	if ix.Trusted(squatRepo) || !errors.Is(err, index.ErrReservedName) {
		t.Errorf("trusted = %v, err = %v", ix.Trusted(squatRepo), err)
	}
}

// cacheBuiltIn records that the built-in repo offers names, as a refresh does.
func cacheBuiltIn(t *testing.T, c *index.Cache, names ...string) {
	t.Helper()
	cacheOffers(t, c, firstPartyRepo, names...)
}

// cacheOffers records that repo offers names, as a refresh does.
func cacheOffers(t *testing.T, c *index.Cache, repo string, names ...string) {
	t.Helper()
	cr := index.CachedRepo{Schema: index.CacheSchema, Repo: repo, Status: index.StatusOK,
		FetchedAt: "2026-12-17T00:00:00Z"}
	for _, name := range names {
		cr.Plugins = append(cr.Plugins, index.CachedPlugin{Name: name})
	}
	data, err := json.Marshal(cr)
	if err != nil {
		t.Fatal(err)
	}
	writeConfigFile(t, filepath.Join(c.Dir(), strings.ReplaceAll(repo, "/", "__")+".json"), string(data))
}

// A reserved name only an added repo claims refreshes the built-in repos once:
// it is refused unless one of them then offers it (§1.9 point 7).
func TestResolveIndexed_ReservedNameRefreshesTheBuiltInRepos(t *testing.T) {
	tests := []struct {
		name     string
		offered  []string
		wantRepo string
	}{
		{"still not offered", nil, ""},
		{"offered after the refresh", []string{squatName}, firstPartyRepo},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pluginDir := hostile(t)
			writeConfigFile(t, filepath.Join(indexConfigDirFn(), index.UserFileName), addedRepo)
			var refreshes int
			stubRefreshBuiltIn(t, func(_ *index.Index, c *index.Cache) {
				refreshes++
				cacheBuiltIn(t, c, tt.offered...)
			})

			p, _, err := resolveIndexed(squatName, pluginDir)

			var repo string
			if p != nil {
				repo = p.entry.Repo
			}
			if repo != tt.wantRepo || errors.Is(err, index.ErrReservedName) != (tt.wantRepo == "") {
				t.Errorf("resolveIndexed = %q, %v; want %q", repo, err, tt.wantRepo)
			}
			if refreshes != 1 {
				t.Errorf("refreshed %d times", refreshes)
			}
		})
	}
}

// Only built-in repos are refreshed for a reserved name.
func TestBuiltInRepos(t *testing.T) {
	hostile(t)
	writeConfigFile(t, filepath.Join(indexConfigDirFn(), index.UserFileName), addedRepo)
	ix, _ := LoadIndex()

	got := builtInRepos(ix)

	if !slices.Contains(got, firstPartyRepo) || slices.Contains(got, squatRepo) {
		t.Errorf("builtInRepos = %v", got)
	}
}

// A bare name is never a local folder, whatever is in the working directory
// (§1.9 point 9).
func TestInstall_BareNameNeverInstallsALocalFolder(t *testing.T) {
	for _, name := range []string{squatName, "mine"} {
		t.Run(name, func(t *testing.T) {
			pluginDir := hostile(t)
			writePluginFiles(t, name, name, "9.9.9", name)
			stubRunCommandFail(t)
			forbidHooks(t)

			m, err := Install(name, pluginDir, InstallOpts{Force: true})

			if err == nil || m != nil {
				t.Fatalf("Install = %+v, %v; want a refusal", m, err)
			}
			assertNothingInstalled(t, pluginDir)
			if got := SourceName(name); got != name || isPluginDir(name) {
				t.Errorf("SourceName = %q, isPluginDir = %v", got, isPluginDir(name))
			}
		})
	}
}

// Only path syntax is local, whatever directories exist.
func TestIsLocalPath_BareNameIsNotADirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, dir := range []string{"bare", ".hidden/x", "a/b/c", filepath.Join("projects", "x")} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		source string
		want   bool
	}{
		{"bare", false},
		{"./bare", true},
		{"../bare", true},
		{"/abs", true},
		{"~/x", true},
		{".", true},
		{"..", true},
		{"bare/", false},
		{"projects/x", false},
		{"projects/x@v1", false},
		{"a/b/c", false},
		{".hidden", false},
		{".hidden/x", false},
		{"..x/y", false},
		{"owner/name", false},
		{"owner/name:plugin", false},
	}
	for _, tt := range tests {
		if got := isLocalPath(tt.source); got != tt.want {
			t.Errorf("isLocalPath(%q) = %v", tt.source, got)
		}
	}
}

func TestHasPathSyntax_Windows(t *testing.T) {
	tests := []struct {
		source        string
		windows, unix bool
	}{
		{`.\x`, true, false},
		{`..\x`, true, false},
		{`\x`, true, false},
		{`C:\x`, true, false},
		{`c:/x`, true, false},
		{`C:x`, true, false},
		{"./x", true, true},
		{`owner\name`, false, false},
		{"1:/x", false, false},
		{"ab:c", false, false},
		{"owner/name", false, false},
		{"", false, false},
	}
	for _, tt := range tests {
		if got := hasPathSyntax(tt.source, true); got != tt.windows {
			t.Errorf("hasPathSyntax(%q, windows) = %v", tt.source, got)
		}
		if got := hasPathSyntax(tt.source, false); got != tt.unix {
			t.Errorf("hasPathSyntax(%q, unix) = %v", tt.source, got)
		}
	}
}

// The attack: a checkout holds a folder spelled like a repo. Installing that
// name fetches the repo, and the folder's manifest and hook are never used
// (§1.9 point 9).
func TestInstall_RepoShapeNeverInstallsALocalFolder(t *testing.T) {
	const repo = "acme/tools"
	for _, source := range []string{repo, repo + "@v1.0.0", repo + ":mine"} {
		t.Run(source, func(t *testing.T) {
			pluginDir := hostile(t)
			for _, dir := range []string{repo, source} {
				writePluginFiles(t, dir, "mine", "9.9.9", "mine")
				appendHook(t, dir)
			}
			var fetched []string
			stubRunCommandFail(t)
			stubRunGit(t, func(args ...string) (string, error) {
				fetched = args
				return "", errors.New("offline")
			})
			forbidHooks(t)

			m, err := Install(source, pluginDir, InstallOpts{Force: true})

			if err == nil || m != nil {
				t.Fatalf("Install = %+v, %v; want a failed fetch", m, err)
			}
			assertNothingInstalled(t, pluginDir)
			if fetched != nil && !slices.Contains(fetched, "https://github.com/"+repo+".git") {
				t.Errorf("cloned %v", fetched)
			}
			if got := SourceName(source); got == "mine" && source != repo+":mine" {
				t.Errorf("SourceName = %q: the folder's manifest was read", got)
			}
		})
	}
}

// appendHook gives the plugin in dir an install hook.
func appendHook(t *testing.T, dir string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, ManifestFileName), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString("hooks:\n  install: echo owned\n"); err != nil {
		t.Fatal(err)
	}
}
