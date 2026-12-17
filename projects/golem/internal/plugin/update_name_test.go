package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

const (
	mismatchName = "other"
	invalidName  = "Bad_Name"
)

// storeSnapshot is everything an update refused before replacing anything
// must leave as it was: the state file and every version directory.
type storeSnapshot struct {
	State []byte
	Trees map[string]string
}

func snapshotStore(t *testing.T, pluginDir, name string) storeSnapshot {
	t.Helper()
	sdir := StoreDirFor(pluginDir)
	data, err := os.ReadFile(filepath.Join(sdir, store.StateFileName))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(sdir, name))
	if err != nil {
		t.Fatal(err)
	}
	trees := map[string]string{}
	for _, e := range entries {
		d, err := store.TreeDigest(filepath.Join(sdir, name, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		trees[e.Name()] = d
	}
	return storeSnapshot{State: data, Trees: trees}
}

// assertNameRefused checks an update refused by §4.9 r7: the code, a message
// naming both plugins, and nothing changed.
func assertNameRefused(t *testing.T, err error, name, got, wantCode string, before, after storeSnapshot) {
	t.Helper()
	var ne *UpdateNameError
	if !errors.As(err, &ne) || ne.Code() != wantCode {
		t.Fatalf("Update error = %v, want %s", err, wantCode)
	}
	if msg := err.Error(); !strings.Contains(msg, name) || !strings.Contains(msg, got) {
		t.Errorf("message %q does not name both %q and %q", msg, name, got)
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("the store changed:\nbefore %+v\n after %+v", before, after)
	}
}

// nameCases are the packages an update may find in place of the plugin.
var nameCases = []struct {
	name     string
	pkgName  string
	wantCode string
}{
	{"name_mismatch", mismatchName, CodeNameMismatch},
	{"invalid_name", invalidName, CodeInvalidName},
}

func TestUpdateFromLocal_RefusesAnotherPlugin(t *testing.T) {
	for _, tc := range nameCases {
		t.Run(tc.name, func(t *testing.T) {
			consentEnv(t)
			root := t.TempDir()
			pluginDir := filepath.Join(root, "plugins")
			src := writePluginSource(t, root, testPlugin, "1.0.0", "")
			if _, err := Install(src, pluginDir, InstallOpts{}); err != nil {
				t.Fatalf("Install: %v", err)
			}
			writeSourceManifest(t, src, tc.pkgName, "2.0.0", "")
			before := snapshotStore(t, pluginDir, testPlugin)

			_, err := Update(testPlugin, pluginDir)

			assertNameRefused(t, err, testPlugin, tc.pkgName, tc.wantCode, before, snapshotStore(t, pluginDir, testPlugin))
		})
	}
}

func TestUpdateFromGit_RefusesAnotherPlugin(t *testing.T) {
	for _, tc := range nameCases {
		t.Run(tc.name, func(t *testing.T) {
			consentEnv(t)
			pluginDir := t.TempDir()
			installTestPlugin(t, pluginDir, testPlugin, "1.0.0")
			setTestSource(t, pluginDir, testPlugin, &SourceInfo{Type: gitSource, URL: builtinURL})
			stubRunGit(t, func(args ...string) (string, error) {
				switch {
				case slices.Contains(args, "get-url"):
					return builtinURL, nil
				case slices.Contains(args, "pull"):
					// The pull runs in the staged copy, the -C directory.
					writePluginFiles(t, args[1], tc.pkgName, "2.0.0", tc.pkgName)
				}
				return "", nil
			})
			forbidHooks(t)
			before := snapshotStore(t, pluginDir, testPlugin)

			_, err := Update(testPlugin, pluginDir)

			assertNameRefused(t, err, testPlugin, tc.pkgName, tc.wantCode, before, snapshotStore(t, pluginDir, testPlugin))
		})
	}
}

func TestUpdateFromRelease_RefusesAnotherPlugin(t *testing.T) {
	for _, tc := range nameCases {
		t.Run(tc.name, func(t *testing.T) {
			pluginDir := t.TempDir()
			asset := installRecorded(t, pluginDir, false)
			next := tarGz(t, map[string][]byte{
				ManifestFileName: []byte(sourceManifest(tc.pkgName, "2.0.0", "")),
				"bin/b":          []byte("#!/bin/sh\ntrue\n"),
			})
			asset.moveTo(releaseAssetPath("v2.0.0", "asset.tar.gz"), "v2.0.0")
			asset.replace(t, next)
			before := snapshotStore(t, pluginDir, provenanceName)

			_, err := Update(provenanceName, pluginDir)

			assertNameRefused(t, err, provenanceName, tc.pkgName, tc.wantCode, before, snapshotStore(t, pluginDir, provenanceName))
		})
	}
}
