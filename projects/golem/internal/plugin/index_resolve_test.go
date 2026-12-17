package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

// TestLoadIndexReportsEachLayerErrorOnce: a broken user layer is one stderr
// line however often the index is loaded, and the seed still resolves.
func TestLoadIndexReportsEachLayerErrorOnce(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, index.UserFileName), []byte("not: [valid"), 0o600); err != nil {
		t.Fatal(err)
	}
	origDir, origErr := indexConfigDirFn, indexStderr
	var stderr strings.Builder
	indexConfigDirFn, indexStderr = func() string { return dir }, &stderr
	reportedLayerErrors = sync.Map{}
	t.Cleanup(func() {
		indexConfigDirFn, indexStderr = origDir, origErr
		reportedLayerErrors = sync.Map{}
	})

	for range 3 {
		ix, _ := LoadIndex()
		if _, ok := ix.Repo(firstPartyRepo); !ok {
			t.Fatalf("the seed is lost when a layer fails")
		}
	}
	out := stderr.String()
	if n := strings.Count(out, "\n"); n != 1 || !strings.HasPrefix(out, "warning: ") || !strings.Contains(out, index.UserFileName) {
		t.Errorf("stderr = %q, want one warning naming %s", out, index.UserFileName)
	}
}

func TestBuiltInPlugins(t *testing.T) {
	core := BuiltInPlugins(index.TrackCore)
	if len(core) != 7 {
		t.Errorf("core-track plugins = %q, want seven", core)
	}
	if own := BuiltInPlugins(index.TrackOwn); len(own) != 1 || own[0] != ownName {
		t.Errorf("own-track plugins = %q, want semver", own)
	}
}

func TestSafeAssetName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"golem-plugin-tools_linux_amd64.tar.gz", true},
		{"", false},
		{"../x.tar.gz", false},
		{"a/b.tar.gz", false},
		{`a\b.tar.gz`, false},
		{"/abs.tar.gz", false},
		{"-flag.tar.gz", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := safeAssetName(tt.name); got != tt.want {
				t.Errorf("safeAssetName(%q) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
	listing := []byte(fpListingLine("../evil.tar.gz", "https://example.com/e", "", "v1") + "\n" +
		fpListingLine("ok.tar.gz", "https://example.com/o", "", "v1"))
	assets := parseReleaseListing(listing)
	if len(assets) != 1 || assets[0].Name != "ok.tar.gz" {
		t.Errorf("parseReleaseListing kept %+v, want ok.tar.gz alone", assets)
	}
}

func TestRequiredLocalHint(t *testing.T) {
	if got := requiredLocalHint("tools"); got != "" {
		t.Errorf("requiredLocalHint(tools) = %q, want none", got)
	}
	got := requiredLocalHint(ownName)
	for _, part := range []string{"semver is required by gol", "gol plugin install semver --force",
		"<golem-plugins checkout>/projects/golem-semver --force"} {
		if !strings.Contains(got, part) {
			t.Errorf("requiredLocalHint(semver) = %q, want %q", got, part)
		}
	}
}
