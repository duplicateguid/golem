package plugin

import (
	"encoding/json"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
)

// describingSyncFixture is the sync fixture with a package that opted in to
// describe, and a describe call that answers for it and counts.
func describingSyncFixture(t *testing.T) (f syncFixture, calls *int) {
	t.Helper()
	f = newSyncFixture(t)
	f.tarball = tarGz(t, map[string][]byte{
		ManifestFileName: []byte(sourceManifest(syncName, syncVersion, "") + "prebuilt: true\ndescribe: true\n"),
		"bin/b":          []byte("#!/bin/sh\ntrue\n"),
	})
	f.downloads = stubSyncDownload(t, f.tarball)
	f.relock(t, f.entry())

	doc, err := json.Marshal(DescribeDoc{
		Protocol: DescribeProtocol, Name: syncName, Version: syncVersion,
		Commands: []DescribedCommand{{Name: "run", Description: "Run it", Default: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	orig := describeRunFn
	describeRunFn = func(string, string, []string) ([]byte, error) {
		n++
		return doc, nil
	}
	t.Cleanup(func() { describeRunFn = orig })
	return f, &n
}

func syncDescribeStatus(t *testing.T, pluginDir string) string {
	t.Helper()
	p := testState(t, pluginDir).Plugin(syncName)
	if p == nil || p.Versions[syncVersion] == nil {
		t.Fatalf("%s %s is not in the store", syncName, syncVersion)
	}
	return p.Versions[syncVersion].Describe
}

// TestSync_DescribesOnlyWhatTheUserHas: a plugin sync takes in from a repo the
// user has is described once; one only the workspace's declaration names is
// never run to describe it (§9.9).
func TestSync_DescribesOnlyWhatTheUserHas(t *testing.T) {
	skipWithoutShell(t)
	tests := []struct {
		name       string
		inIndex    bool
		wantCalls  int
		wantStatus string
	}{
		{"a repo in the user's index", true, 1, store.DescribeOK},
		{"a repo only the workspace names", false, 0, store.DescribeStatic},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := useIndexConfigDir(t)
			f, calls := describingSyncFixture(t)
			if tt.inIndex {
				if _, err := index.AddUserRepo(dir, syncRepo); err != nil {
					t.Fatal(err)
				}
			}
			res, err := f.sync(t)
			if err != nil || res.Failed() {
				t.Fatalf("sync = %+v, %v", res, err)
			}
			if *calls != tt.wantCalls {
				t.Errorf("describe ran %d times, want %d", *calls, tt.wantCalls)
			}
			if got := syncDescribeStatus(t, f.pluginDir); got != tt.wantStatus {
				t.Errorf("describe status = %q, want %q", got, tt.wantStatus)
			}

			// A second run finds the version described, or not for the workspace's
			// alone, and runs nothing more.
			before := *calls
			if _, err := f.sync(t); err != nil {
				t.Fatal(err)
			}
			if *calls != before {
				t.Errorf("a second sync ran describe again (%d -> %d)", before, *calls)
			}
		})
	}
}
