package plugin

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
)

// failingGh puts a gh on PATH whose every call fails, saying why with a
// control character in the reason.
func failingGh(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf 'gh: HTTP 500 \\033[31mboom\\n' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatalf("writing gh stand-in: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// The forms an update is run in: one plugin or all, as text or a document.
var updateForms = [][]string{{provPlugin}, nil, {provPlugin, "--json"}, {"--json"}}

func TestUpdate_FetchFailureFails(t *testing.T) {
	for _, args := range updateForms {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			newTestEnv(t)
			installProv(t, newReleaseServer(t))
			failingGh(t)

			stdout, stderr, err := runPlugin(t, "", append([]string{"update"}, args...)...)

			assertExit(t, err, cmdutil.ExitFailure)
			said := stdout + stderr
			if err != nil {
				said += err.Error()
			}
			assertContains(t, said, "HTTP 500 [31mboom")
			if strings.ContainsRune(said, '\x1b') {
				t.Errorf("output holds a control character: %q", said)
			}
			if strings.Contains(said, "skipped") {
				t.Errorf("a failed fetch reads as a skip: %q", said)
			}
			if strings.Contains(strings.Join(args, " "), "--json") {
				res := decode[actionDoc](t, stdout).Results[0]
				if res.Status != resultFailed || res.Error == nil || res.Error.Code != codeDownloadFailed {
					t.Errorf("result = %+v, want failed with %s", res, codeDownloadFailed)
				}
			}
		})
	}
}

// recordingGh puts a gh on PATH that records each endpoint it is asked for.
// body is the shell script deciding the answer from the endpoint, "$2".
func recordingGh(t *testing.T, body string) (endpoints func() string) {
	t.Helper()
	dir := t.TempDir()
	seen := filepath.Join(dir, "seen")
	script := "#!/bin/sh\necho \"$2\" >> '" + seen + "'\n" + body
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatalf("writing gh stand-in: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		data, err := os.ReadFile(seen)
		if err != nil {
			t.Fatalf("reading the endpoints: %v", err)
		}
		return string(data)
	}
}

// An update of an indexed plugin that cannot fetch its release has failed.
func TestUpdate_IndexedFetchFailureFails(t *testing.T) {
	const (
		notFound  = "echo 'gh: HTTP 404: Not Found' >&2; exit 1\n"
		serverErr = "echo 'gh: HTTP 500' >&2; exit 1\n"
		semverTag = "projects/golem-semver/v1.0.0"
	)
	tests := []struct {
		name, plugin, repo, tag, gh, endpoint string
	}{
		{name: "core release tag missing", plugin: clusterPlugin, repo: coreRepo, tag: "1.4.0",
			gh: notFound, endpoint: "repos/" + coreRepo + "/releases/tags/" + testGol},
		{name: "own tag listing", plugin: semverPlugin, repo: pluginsRepo, tag: semverTag,
			gh: serverErr, endpoint: "repos/" + pluginsRepo + "/git/matching-refs/"},
		{name: "own release", plugin: semverPlugin, repo: pluginsRepo, tag: semverTag,
			gh: "case \"$2\" in */matching-refs/*) echo refs/tags/projects/golem-semver/v1.1.0;; *) " +
				serverErr + ";; esac\n",
			endpoint: "repos/" + pluginsRepo + "/releases/tags/"},
	}
	for _, tt := range tests {
		for _, extra := range [][]string{nil, {"--json"}} {
			t.Run(tt.name+" "+strings.Join(extra, " "), func(t *testing.T) {
				e := newTestEnv(t)
				e.install(t, tt.plugin, manifestText(tt.plugin, "1.0.0", releaseSourceText(tt.repo, tt.tag)))
				endpoints := recordingGh(t, tt.gh)
				before := treeOf(t, config.PluginDir())

				stdout, _, err := runPlugin(t, "", append([]string{"update", tt.plugin}, extra...)...)

				assertExit(t, err, cmdutil.ExitFailure)
				assertContains(t, endpoints(), tt.endpoint)
				if !errors.Is(err, pluginpkg.ErrDownloadFailed) {
					t.Errorf("error = %v, want ErrDownloadFailed", err)
				}
				if len(extra) > 0 {
					res := decode[actionDoc](t, stdout).Results[0]
					if res.Status != resultFailed || res.Error == nil || res.Error.Code != codeDownloadFailed {
						t.Errorf("result = %+v, want failed with %s", res, codeDownloadFailed)
					}
				}
				if !maps.Equal(before, treeOf(t, config.PluginDir())) {
					t.Error("the plugin changed")
				}
			})
		}
	}
}

func TestUpdate_NoMatchingReleaseIsAPlainSkip(t *testing.T) {
	for _, args := range updateForms {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			newTestEnv(t)
			installProv(t, newReleaseServer(t))
			recordingGh(t, "exit 0\n")

			stdout, stderr, err := runPlugin(t, "", append([]string{"update"}, args...)...)

			if err != nil {
				t.Fatalf("update: %v", err)
			}
			assertContains(t, stdout, "no matching release")
			if strings.Contains(stdout+stderr, codeNoAsset) {
				t.Errorf("output names %s: %s%s", codeNoAsset, stdout, stderr)
			}
		})
	}
}

func TestUpdate_NoAssetIsSkippedWithAWarning(t *testing.T) {
	for _, args := range updateForms {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			newTestEnv(t)
			r := newReleaseServer(t)
			installProv(t, r)
			r.publish(t, "plugins/prov/1.1.0", "golem-plugin-prov-plan9-mips.tar.gz", "1.1.0", "")

			stdout, stderr, err := runPlugin(t, "", append([]string{"update"}, args...)...)

			if err != nil {
				t.Fatalf("update: %v", err)
			}
			assertContains(t, stdout, codeNoAsset)
			assertContains(t, stderr, "warning: "+provPlugin+": ", "plan9/mips")
			if strings.Contains(strings.Join(args, " "), "--json") {
				doc := decode[actionDoc](t, stdout)
				res := doc.Results[0]
				if res.Status != resultSkipped || res.Error == nil || res.Error.Code != codeNoAsset || doc.Error != nil {
					t.Errorf("document = %+v, result = %+v, want a no-asset skip", doc, res)
				}
			}
		})
	}
}
