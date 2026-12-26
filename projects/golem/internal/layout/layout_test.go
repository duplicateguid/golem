package layout

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeRepoFile(t *testing.T, root, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoad(t *testing.T) {
	tests := []struct {
		name, content string
		want          Dirs
	}{
		{"empty file", "", Default()},
		{"comment only", "# nothing yet\n", Default()},
		{"no overrides", "dirs: {}\n", Default()},
		{"one override keeps the other defaults", "dirs:\n  images: docker\n",
			Dirs{Projects: "projects", Images: "docker", HelmCharts: "helm-charts"}},
		{"all overrides, nested and with stray slashes", "dirs:\n  projects: ./apps/\n  images: docker\n  helm-charts: deploy/charts\n",
			Dirs{Projects: "apps", Images: "docker", HelmCharts: "deploy/charts"}},
		{"defaults can swap", "dirs:\n  projects: images\n  images: projects\n",
			Dirs{Projects: "images", Images: "projects", HelmCharts: "helm-charts"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeRepoFile(t, root, FileName, tt.content)
			got, err := Load(root)
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if got != tt.want || For(root) != tt.want {
				t.Errorf("Load() = %+v, For() = %+v, want %+v", got, For(root), tt.want)
			}
		})
	}
}

func TestLoadWithoutFile(t *testing.T) {
	root := t.TempDir()
	// The plugin directory is not a layout file.
	if err := os.Mkdir(filepath.Join(root, ".golem"), 0o750); err != nil {
		t.Fatal(err)
	}
	got, err := Load(root)
	if err != nil || got != Default() {
		t.Errorf("Load() = %+v, %v, want the defaults", got, err)
	}
}

func TestLoadRejects(t *testing.T) {
	tests := []struct{ name, content, want string }{
		{"unknown directory", "dirs:\n  charts: x\n", "charts"},
		{"unknown top-level key", "directories: {}\n", "directories"},
		{"not a mapping", "- a\n", "cannot unmarshal"},
		{"absolute", "dirs:\n  images: /srv/images\n", "dirs.images"},
		{"parent", "dirs:\n  images: ../images\n", "dirs.images"},
		{"parent inside", "dirs:\n  images: a/../../b\n", "dirs.images"},
		{"root", "dirs:\n  projects: .\n", "dirs.projects"},
		{"root with slash", "dirs:\n  projects: ./.\n", "dirs.projects"},
		{"space", "dirs:\n  images: my images\n", "dirs.images"},
		{"shell text", "dirs:\n  images: a;b\n", "dirs.images"},
		{"newline", "dirs:\n  images: \"a\\nb\"\n", "dirs.images"},
		{"flag-like", "dirs:\n  images: -rf\n", "dirs.images"},
		{"build output", "dirs:\n  projects: artifacts/projects\n", "reserved"},
		{"git directory", "dirs:\n  projects: .git\n", "reserved"},
		{"same directory twice", "dirs:\n  projects: src\n  images: src\n", "overlap"},
		{"nested directories", "dirs:\n  projects: src\n  images: src/images\n", "overlap"},
		{"taken by a default", "dirs:\n  helm-charts: images\n", "overlap"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeRepoFile(t, root, FileName, tt.content)
			_, err := Load(root)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), FileName) {
				t.Errorf("Load() error = %v, want ErrInvalid naming %s and %q", err, FileName, tt.want)
			}
			if got := For(root); got != Default() {
				t.Errorf("For() = %+v, want the defaults", got)
			}
		})
	}
}

func TestLoadRejectsMisnamedFile(t *testing.T) {
	for _, name := range misnamedFiles {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeRepoFile(t, root, name, "dirs:\n  images: docker\n")
			if _, err := Load(root); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), FileName) {
				t.Errorf("Load() error = %v, want it to name %s", err, FileName)
			}
		})
	}
}

func TestLoadUnreadable(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, FileName), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); !errors.Is(err, ErrInvalid) {
		t.Errorf("Load() error = %v, want ErrInvalid", err)
	}
}

func TestCheckRequiresOverriddenDirectories(t *testing.T) {
	root := t.TempDir()
	if _, err := Check(root); err != nil {
		t.Fatalf("Check() with no layout file: %v", err)
	}
	writeRepoFile(t, root, FileName, "dirs:\n  helm-charts: deploy/charts\n")
	if _, err := Check(root); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "deploy/charts") {
		t.Fatalf("Check() error = %v, want it to name the missing directory", err)
	}
	if err := os.MkdirAll(filepath.Join(root, "deploy", "charts"), 0o750); err != nil {
		t.Fatal(err)
	}
	got, err := Check(root)
	if err != nil || got.HelmCharts != "deploy/charts" {
		t.Errorf("Check() = %+v, %v", got, err)
	}
	writeRepoFile(t, root, FileName, "dirs: 1\n")
	if _, err := Check(root); !errors.Is(err, ErrInvalid) {
		t.Errorf("Check() error = %v, want ErrInvalid", err)
	}
}

func TestScanExcludes(t *testing.T) {
	tests := []struct {
		name, content string
		want          []string
	}{
		{"empty file", "", nil},
		{"directories only", "dirs:\n  images: docker\n", nil},
		{"empty list", "scan:\n  exclude: []\n", nil},
		{"paths with stray slashes", "scan:\n  exclude: [./testdata/old/, legacy.lock]\n", []string{"testdata/old", "legacy.lock"}},
		{"names a pattern would misread", "scan:\n  exclude: ['app/[id]', 'a {b}, c', ..cache]\n", []string{"app/[id]", "a {b}, c", "..cache"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeRepoFile(t, root, FileName, tt.content)
			got, err := ScanExcludes(root)
			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("ScanExcludes() = %q, %v, want %q", got, err, tt.want)
			}
		})
	}
	if got, err := ScanExcludes(t.TempDir()); err != nil || got != nil {
		t.Errorf("ScanExcludes() without a file = %q, %v, want none", got, err)
	}
}

func TestScanExcludesRejects(t *testing.T) {
	tests := []struct{ name, entry string }{
		{"empty", `""`},
		{"root", `.`},
		{"root with slash", `./`},
		{"absolute", `/srv/repo`},
		{"parent", `..`},
		{"below parent", `../other`},
		{"parent inside", `a/../../b`},
		{"not clean", `a//b`},
		{"windows drive", `"C:/repo"`},
		{"windows separator", `'a\b'`},
		{"wildcard", `"vendor/*"`},
		{"single character wildcard", `"v?"`},
		{"newline", `"a\nb"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeRepoFile(t, root, FileName, "scan:\n  exclude:\n    - ok\n    - "+tt.entry+"\n")
			got, err := ScanExcludes(root)
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "scan.exclude[1]") || got != nil {
				t.Errorf("ScanExcludes() = %q, %v, want ErrInvalid naming scan.exclude[1]", got, err)
			}
			if _, err := Load(root); !errors.Is(err, ErrInvalid) {
				t.Errorf("Load() error = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestStatsCIOptions(t *testing.T) {
	defaults := StatsCI{Detail: StatsFull, Card: StatsSummary}
	ci := func(lines ...string) string {
		return "stats:\n  ci:\n    " + strings.Join(lines, "\n    ") + "\n"
	}
	tests := []struct {
		name, content string
		want          StatsCI
	}{
		{"empty file", "", defaults},
		{"other sections only", "dirs:\n  images: docker\n", defaults},
		{"stats without a value", "stats:\n", defaults},
		{"ci without a value", "stats:\n  ci:\n", defaults},
		{"empty ci mapping", "stats:\n  ci: {}\n", defaults},
		{"keys without a value", ci("detail:", "card:"), defaults},
		{"empty strings", ci(`detail: ""`, `card: ''`), defaults},
		{"detail summary", ci("detail: summary"), StatsCI{Detail: StatsSummary, Card: StatsSummary}},
		{"detail full", ci("detail: full"), defaults},
		{"card summary", ci("card: summary"), defaults},
		{"card full", ci("card: full"), StatsCI{Detail: StatsFull, Card: StatsFull}},
		{"both swapped", ci("detail: summary", "card: full"), StatsCI{Detail: StatsSummary, Card: StatsFull}},
		{"empty detail beside a card", ci("detail:", "card: full"), StatsCI{Detail: StatsFull, Card: StatsFull}},
		{"empty card beside a detail", ci("detail: summary", "card:"), StatsCI{Detail: StatsSummary, Card: StatsSummary}},
		{
			"beside other sections",
			"dirs:\n  images: docker\nscan:\n  exclude: [old]\n" + ci("card: full # every section"),
			StatsCI{Detail: StatsFull, Card: StatsFull},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeRepoFile(t, root, FileName, tt.content)
			got, err := StatsCIOptions(root)
			if err != nil || got != tt.want {
				t.Errorf("StatsCIOptions() = %+v, %v, want %+v", got, err, tt.want)
			}
		})
	}
	t.Run("no file", func(t *testing.T) {
		if got, err := StatsCIOptions(t.TempDir()); err != nil || got != defaults {
			t.Errorf("StatsCIOptions() = %+v, %v, want %+v", got, err, defaults)
		}
	})
}

func TestStatsCIOptionsRejects(t *testing.T) {
	const detailKey, cardKey = "stats.ci.detail", "stats.ci.card"
	allowed := func(key string) []string { return []string{key, `"summary"`, `"full"`} }
	ci := func(lines ...string) string {
		return "stats:\n  ci:\n    " + strings.Join(lines, "\n    ") + "\n"
	}
	notAMapping := []string{"cannot unmarshal"}
	type rejection struct {
		name, content string
		want          []string
	}
	tests := []rejection{
		{"list", ci("detail: [full]"), notAMapping},
		{"unknown key under stats", "stats:\n  local: {}\n", []string{"local"}},
		{"unknown key under ci", ci("details: full"), []string{"details"}},
		{"stats not a mapping", "stats: full\n", notAMapping},
		{"bad detail beside a good card", ci("detail: all", "card: full"), allowed(detailKey)},
		{"bad card beside a good detail", ci("detail: full", "card: all"), allowed(cardKey)},
	}
	for _, key := range []struct{ name, full string }{{"detail", detailKey}, {"card", cardKey}} {
		for _, value := range []string{"everything", "Full", `" full"`, "true", "1"} {
			tests = append(tests, rejection{key.name + " " + value, ci(key.name + ": " + value), allowed(key.full)})
		}
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writeRepoFile(t, root, FileName, tt.content)
			got, err := StatsCIOptions(root)
			if !errors.Is(err, ErrInvalid) || got != (StatsCI{}) {
				t.Fatalf("StatsCIOptions() = %+v, %v, want no options and ErrInvalid", got, err)
			}
			for _, want := range append(tt.want, FileName) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("StatsCIOptions() error = %v, want it to name %s", err, want)
				}
			}
			// A mistake in the file stops every command, not only the reader.
			if _, err := Check(root); !errors.Is(err, ErrInvalid) {
				t.Errorf("Check() error = %v, want ErrInvalid", err)
			}
		})
	}
}
