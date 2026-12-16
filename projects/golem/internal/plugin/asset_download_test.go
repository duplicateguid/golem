package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Release assets are downloaded through gh, so a non-public
// repository's assets arrive with the user's gh authentication rather than as
// GitHub's sign-in page.

// gitHubSignInPage is the shape of what an unauthenticated GET of a
// non-public repository's browser_download_url answers with: HTTP 200 and an
// HTML page.
const gitHubSignInPage = "\n\n<!DOCTYPE html>\n<html lang=\"en\">\n<head><title>Sign in to GitHub</title></head>\n<body></body></html>\n"

// ghCall is one recorded runCommandFn invocation.
type ghCall struct {
	name string
	args []string
}

// recordGh stubs runCommandFn: `gh release download` writes payload to its
// --output file (or fails with dlErr) and every other gh call answers with
// listing. It returns the recorded calls.
func recordGh(t *testing.T, listing string, payload []byte, dlErr error) *[]ghCall {
	t.Helper()
	calls := &[]ghCall{}
	stubRunCommand(t, func(name string, args ...string) ([]byte, error) {
		*calls = append(*calls, ghCall{name: name, args: append([]string(nil), args...)})
		if name != "gh" {
			return nil, errors.New("unexpected command " + name)
		}
		if len(args) < 2 || args[0] != "release" || args[1] != "download" {
			return []byte(listing + "\n"), nil
		}
		if dlErr != nil {
			return []byte("HTTP 404: Not Found"), dlErr
		}
		return nil, os.WriteFile(flagValue(args, "--output"), payload, 0o600)
	})
	return calls
}

func TestDownloadReleaseAsset(t *testing.T) {
	const name = "golem-plugin-tools-linux-amd64.tar.gz"
	tests := []struct {
		name        string
		asset       releaseAsset
		dlErr       error
		wantArgs    []string // nil: gh must not be run
		wantErrPart []string
	}{
		{
			name:  "downloads with gh from the asset's repository and release",
			asset: releaseAsset{Name: name, Tag: "5.1.0", Repo: "duplicateguid/golem", URL: "https://github.com/x"},
			wantArgs: []string{"release", "download", "--repo=duplicateguid/golem",
				"--pattern=" + name, "--output=<dest>", "--", "5.1.0"},
		},
		{
			name:  "plugin tag with slashes is passed through",
			asset: releaseAsset{Name: name, Tag: "plugins/tools/v0.1.0", Repo: "org/repo"},
			wantArgs: []string{"release", "download", "--repo=org/repo",
				"--pattern=" + name, "--output=<dest>", "--", "plugins/tools/v0.1.0"},
		},
		{
			name:  "gh failure is reported with its output",
			asset: releaseAsset{Name: name, Tag: "5.1.0", Repo: "org/repo"},
			dlErr: errors.New("exit status 1"),
			wantArgs: []string{"release", "download", "--repo=org/repo",
				"--pattern=" + name, "--output=<dest>", "--", "5.1.0"},
			wantErrPart: []string{"gh release download", "exit status 1", "HTTP 404"},
		},
		{
			name:  "a tag that looks like a flag stays positional",
			asset: releaseAsset{Name: name, Tag: "--clobber", Repo: "org/repo"},
			wantArgs: []string{"release", "download", "--repo=org/repo",
				"--pattern=" + name, "--output=<dest>", "--", "--clobber"},
		},
		{
			name:        "no repository is refused",
			asset:       releaseAsset{Name: name, Tag: "5.1.0"},
			wantErrPart: []string{"no repository or release tag"},
		},
		{
			name:        "no tag is refused",
			asset:       releaseAsset{Name: name, Repo: "org/repo"},
			wantErrPart: []string{"no repository or release tag"},
		},
		{
			name:        "glob characters in the name are refused",
			asset:       releaseAsset{Name: "golem-plugin-*.tar.gz", Tag: "5.1.0", Repo: "org/repo"},
			wantErrPart: []string{"glob characters"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), tc.asset.Name)
			calls := recordGh(t, "", []byte("payload"), tc.dlErr)

			err := downloadReleaseAsset(tc.asset, dest)

			assertErrParts(t, err, tc.wantErrPart)
			if tc.wantArgs == nil {
				if len(*calls) != 0 {
					t.Errorf("gh was run for a refused asset: %+v", *calls)
				}
				return
			}
			want := ghCall{name: "gh", args: replaceArg(tc.wantArgs, "--output=<dest>", "--output="+dest)}
			if len(*calls) != 1 || !reflect.DeepEqual((*calls)[0], want) {
				t.Errorf("calls = %+v, want exactly %+v", *calls, want)
			}
		})
	}
}

func TestRefuseHTMLPayload(t *testing.T) {
	tests := []struct {
		name        string
		payload     []byte // nil: no file is written
		repo        string
		isDir       bool
		wantErrPart []string
	}{
		{
			name:        "GitHub sign-in page names gh auth and the repository",
			payload:     []byte(gitHubSignInPage),
			repo:        "duplicateguid/golem",
			wantErrPart: []string{"received an HTML page", "is gh authenticated for duplicateguid/golem", "gh auth status", "refusing"},
		},
		{
			name:        "bare html element without a repository",
			payload:     []byte("<html><body>hi</body></html>"),
			wantErrPart: []string{"received an HTML page", "the release's repository"},
		},
		{name: "gzip archive passes", payload: []byte{0x1f, 0x8b, 0x08, 0x00}},
		{name: "other bytes are left to the integrity check", payload: []byte("not a tarball")},
		{name: "empty file is left to the integrity check", payload: []byte{}},
		{name: "missing file", wantErrPart: []string{"reading downloaded release asset"}},
		{name: "unreadable path", isDir: true, wantErrPart: []string{"reading downloaded release asset"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "asset.tar.gz")
			if tc.payload != nil {
				if err := os.WriteFile(path, tc.payload, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.isDir {
				if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			err := refuseHTMLPayload(path, releaseAsset{Name: "asset.tar.gz", Repo: tc.repo})
			assertErrParts(t, err, tc.wantErrPart)
		})
	}
}

// TestInstallFromRelease_DownloadsWithGh drives a whole install through the
// real downloader: the listing and the download both go through gh, and a
// sign-in page in place of the asset is diagnosed, not installed.
func TestInstallFromRelease_DownloadsWithGh(t *testing.T) {
	good := pluginTarGz(t, "ghdl", "1.0.0", "")
	tests := []struct {
		name        string
		payload     []byte
		digest      string
		wantErrPart []string
	}{
		{name: "authenticated download installs", payload: good, digest: "sha256:" + sha256Hex(good)},
		{
			name:        "sign-in page with the real digest is diagnosed",
			payload:     []byte(gitHubSignInPage),
			digest:      "sha256:" + sha256Hex(good),
			wantErrPart: []string{"received an HTML page", "is gh authenticated for org/repo"},
		},
		{
			name:        "sign-in page without a digest is still refused",
			payload:     []byte(gitHubSignInPage),
			digest:      noDigest,
			wantErrPart: []string{"received an HTML page"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pluginDir := t.TempDir()
			listing := strings.Join([]string{releaseAssetName(), "https://github.com/org/repo/releases/download/v1.0.0/x",
				tc.digest, "v1.0.0"}, " ")
			calls := recordGh(t, listing, tc.payload, nil)

			_, err := Install("org/repo", pluginDir, InstallOpts{})

			assertErrParts(t, err, tc.wantErrPart)
			assertGhDownloaded(t, *calls, "org/repo", "v1.0.0")
			_, statErr := os.Stat(filepath.Join(pluginDir, "ghdl"))
			if installed := statErr == nil; installed != (len(tc.wantErrPart) == 0) {
				t.Errorf("plugin installed = %v, want %v", installed, len(tc.wantErrPart) == 0)
			}
		})
	}
}

// assertGhDownloaded asserts the asset was fetched with `gh release download`
// from repo's release tag.
func assertGhDownloaded(t *testing.T, calls []ghCall, repo, tag string) {
	t.Helper()
	for _, c := range calls {
		if len(c.args) > 2 && c.args[0] == "release" && c.args[1] == "download" {
			if c.args[len(c.args)-1] != tag || flagValue(c.args, "--repo") != repo {
				t.Errorf("gh %q, want release %s of %s", c.args, tag, repo)
			}
			return
		}
	}
	t.Errorf("the asset was not downloaded with gh release download; calls: %+v", calls)
}

// assertErrParts asserts err is nil when parts is empty, and otherwise holds
// every part.
func assertErrParts(t *testing.T, err error, parts []string) {
	t.Helper()
	if len(parts) == 0 {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return
	}
	if err == nil {
		t.Fatalf("error = nil, want one containing %q", parts)
	}
	for _, p := range parts {
		if !strings.Contains(err.Error(), p) {
			t.Errorf("error %q does not contain %q", err, p)
		}
	}
}

// replaceArg returns args with every from replaced by to.
func replaceArg(args []string, from, to string) []string {
	out := append([]string(nil), args...)
	for i, a := range out {
		if a == from {
			out[i] = to
		}
	}
	return out
}
