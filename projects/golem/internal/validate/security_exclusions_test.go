package validate

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/log"
	"github.com/spf13/viper"

	"udit.ca/golem/internal/layout"
	"udit.ca/golem/internal/scanpaths"
)

const ignoredExclusionsWarning = "grype ignores path exclusions"

// excludeValues returns the value of every --exclude flag in args.
func excludeValues(args []string) []string {
	var values []string
	for i, a := range args {
		if a == "--exclude" && i+1 < len(args) {
			values = append(values, args[i+1])
		}
	}
	return values
}

// TestScanSecurity_FilesystemScanExcludesStalePaths asserts that grype gets
// the resolved exclusions, and that the report claims them only when grype
// honours them.
func TestScanSecurity_FilesystemScanExcludesStalePaths(t *testing.T) {
	const sarifGlob = "./artifacts/sarif/**"
	tests := []struct {
		name     string
		root     string
		dirs     []string
		wantArgs []string
		want     scanExclusions
		wantWarn bool
	}{
		{
			name:     "only the report folder the scan itself creates",
			root:     "repo",
			dirs:     []string{"src"},
			wantArgs: []string{sarifGlob},
			want:     scanExclusions{Applied: true, Count: 1},
		},
		{
			name:     "git data and reports of earlier builds",
			root:     "repo",
			dirs:     []string{".git", "artifacts/logs", "artifacts/projects/app/test-results", "src"},
			wantArgs: []string{"./.git/**", "./artifacts/logs/**", "./artifacts/projects/app/test-results/**", sarifGlob},
			want:     scanExclusions{Applied: true, Count: 4},
		},
		{
			name:     "root whose name makes grype ignore the exclusions",
			root:     "re[p]o",
			dirs:     []string{"artifacts/logs"},
			wantArgs: []string{"./artifacts/logs/**", sarifGlob},
			want:     scanExclusions{},
			wantWarn: true,
		},
		{
			name:     "root with a lone closing bracket and brace, which grype accepts",
			root:     "re]p}o",
			dirs:     []string{"artifacts/logs"},
			wantArgs: []string{"./artifacts/logs/**", sarifGlob},
			want:     scanExclusions{Applied: true, Count: 2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := installScanRecorder(t)
			logs := captureLogs(t)
			root := filepath.Join(t.TempDir(), tt.root)
			for _, d := range tt.dirs {
				if err := os.MkdirAll(filepath.Join(root, d), 0755); err != nil {
					t.Fatal(err)
				}
			}

			if err := ScanFilesystem(root); err != nil {
				t.Fatalf("ScanFilesystem() error = %v", err)
			}

			if len(rec.fsArgs) != 1 {
				t.Fatalf("got %d filesystem scans, want 1", len(rec.fsArgs))
			}
			if got := excludeValues(rec.fsArgs[0]); !slices.Equal(got, tt.wantArgs) {
				t.Errorf("--exclude values = %q, want %q", got, tt.wantArgs)
			}
			prov := readProvenance(t, filepath.Join(sarifDirFor(root), "filesystem.sarif"))
			if len(prov) != 1 || prov[0].Exclusions == nil {
				t.Fatalf("provenance = %+v, want one record with exclusions", prov)
			}
			if got := *prov[0].Exclusions; got != tt.want {
				t.Errorf("recorded exclusions = %+v, want %+v", got, tt.want)
			}
			if got := strings.Contains(logs(), ignoredExclusionsWarning); got != tt.wantWarn {
				t.Errorf("warned = %t, want %t; log:\n%s", got, tt.wantWarn, logs())
			}
		})
	}
}

func TestExclusionsFor_NothingToExclude(t *testing.T) {
	logs := captureLogs(t)
	root := filepath.Join(t.TempDir(), "re[p]o")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	if got := exclusionsFor(root, []scanpaths.Path{}); got != (scanExclusions{}) {
		t.Errorf("exclusionsFor() = %+v, want none applied", got)
	}
	if out := logs(); out != "" {
		t.Errorf("unexpected log output: %s", out)
	}
}

func TestExclusionsFor_LogsEachSkippedPath(t *testing.T) {
	logs := captureLogs(t)
	log.SetLevel(log.DebugLevel)

	exclusionsFor(t.TempDir(), []scanpaths.Path{{Rel: "trees/old", IsDir: true}})

	for _, want := range []string{"Filesystem scan skips 1 path(s)", "path=trees/old"} {
		if !strings.Contains(logs(), want) {
			t.Errorf("log misses %q:\n%s", want, logs())
		}
	}
}

func TestScanSecurity_CountsUserAddedExclusions(t *testing.T) {
	tests := []struct {
		name, root string
		// repository is the content of the layout file.
		repository string
		want       scanExclusions
		wantLog    bool
	}{
		{"added entry", "repo", "", scanExclusions{Applied: true, Count: 3, UserAdded: 1}, true},
		{"entry the repository lists too", "repo", "scan:\n  exclude: [vendor]\n", scanExclusions{Applied: true, Count: 3}, false},
		{"exclusions grype ignores", "re[p]o", "", scanExclusions{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			installScanRecorder(t)
			logs := captureLogs(t)
			viper.Set(layout.ScanExcludeKey, []string{".git", "artifacts/sarif", "vendor", "absent"})
			t.Cleanup(viper.Reset)
			root := filepath.Join(t.TempDir(), tt.root)
			for _, d := range []string{".git", "vendor"} {
				if err := os.MkdirAll(filepath.Join(root, d), 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(root, layout.FileName), []byte(tt.repository), 0644); err != nil {
				t.Fatal(err)
			}

			if err := ScanFilesystem(root); err != nil {
				t.Fatalf("ScanFilesystem() error = %v", err)
			}

			prov := readProvenance(t, filepath.Join(sarifDirFor(root), "filesystem.sarif"))
			if len(prov) != 1 || prov[0].Exclusions == nil {
				t.Fatalf("provenance = %+v, want one record with exclusions", prov)
			}
			if got := *prov[0].Exclusions; got != tt.want {
				t.Errorf("recorded exclusions = %+v, want %+v", got, tt.want)
			}
			if got := strings.Contains(logs(), "path=vendor"); got != tt.wantLog {
				t.Errorf("logged = %t, want %t; log:\n%s", got, tt.wantLog, logs())
			}
		})
	}
}
