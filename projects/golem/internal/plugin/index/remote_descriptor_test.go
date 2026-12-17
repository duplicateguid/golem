package index

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestDescriptorReadsPassTheOutputLimit records the context of both
// descriptor reads, the release asset and the committed root file.
func TestDescriptorReadsPassTheOutputLimit(t *testing.T) {
	f := installFake(t, map[string]fakeResp{
		fmt.Sprintf(releasesList, coreRepo): {out: lines(rel("v1.5.0", false,
			"golem-plugin-cluster-linux-amd64.tar.gz", descriptorAsset))},
		fmt.Sprintf(descFetch, coreRepo, "v1.5.0"): {},
		fmt.Sprintf(rootFetch, coreRepo):           {err: fmt.Errorf("%w: HTTP 404", errNotFound)},
	})
	limits := map[string]int{}
	runGHFn = func(ctx context.Context, args ...string) ([]byte, error) {
		limit, _ := ctx.Value(outputLimitKey{}).(int)
		limits[args[0]] = limit
		return f.run(ctx, args...)
	}
	CLIVersion = "v1.5.0"
	if _, res := refreshOneRepo(t, coreRepo); res.Err != nil {
		t.Fatal(res.Err)
	}
	if limits["release"] != maxDescriptorBytes {
		t.Errorf("release descriptor read limit = %d, want %d", limits["release"], maxDescriptorBytes)
	}
	// "api" is both the release listing (no limit) and the root file; the
	// root file is read last.
	if limits["api"] != maxDescriptorBytes {
		t.Errorf("root descriptor read limit = %d, want %d", limits["api"], maxDescriptorBytes)
	}
}

func TestRemoteDescriptorParsing(t *testing.T) {
	tests := []struct {
		name    string
		doc     string
		wantErr string
	}{
		{name: "unknown keys are tolerated",
			doc: descHeader + "  - {name: cluster, path: projects/golem-cluster, futureKey: x}\nnewTopLevel: 1\n"},
		{name: "unknown apiVersion is an error naming it",
			doc: "apiVersion: golem.udit.ca/v9\nkind: PluginRepo\nplugins: []\n", wantErr: "golem.udit.ca/v9"},
		{name: "wrong kind is an error",
			doc: "apiVersion: golem.udit.ca/v1\nkind: Other\nplugins: []\n", wantErr: "Other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, err := parseDescriptor([]byte(tt.doc), "a release")
			if tt.wantErr == "" {
				if err != nil || d == nil || d.Plugins[0].Name != "cluster" {
					t.Fatalf("parseDescriptor = %+v, %v", d, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("parseDescriptor error = %v, want one naming %q", err, tt.wantErr)
			}
		})
	}
}

// TestRefreshAcceptsANewerDescriptor: a release descriptor with keys this gol
// does not know still describes the repo.
func TestRefreshAcceptsANewerDescriptor(t *testing.T) {
	installFake(t, map[string]fakeResp{
		fmt.Sprintf(releasesList, coreRepo): {out: lines(rel("v1.5.0", false,
			"golem-plugin-cluster-linux-amd64.tar.gz", descriptorAsset))},
		fmt.Sprintf(descFetch, coreRepo, "v1.5.0"): {out: descHeader +
			"  - {name: cluster, path: projects/golem-cluster, version: 1.3.0, signedBy: someone}\n"},
	})
	CLIVersion = "v1.5.0"
	c, res := refreshOneRepo(t, coreRepo)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	cr, _ := c.Repo(coreRepo)
	if !cr.Described || cr.Plugins[0].Releases[0].Version != "1.3.0" || cr.GolVersion != "v1.5.0" {
		t.Fatalf("entry = %+v", cr)
	}
	if cr.Stale(testNow(t).Add(time.Hour)) {
		t.Fatal("a fresh entry fetched by the running gol is stale")
	}
}
