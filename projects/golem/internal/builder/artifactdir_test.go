package builder

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// mustGetwd returns the process working directory or fails the test.
func mustGetwd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd(): %v", err)
	}
	return wd
}

// assertDisposableTarget refuses to let a test hand a real path to code that
// removes directories. A failing-first run executes the *unfixed* destructive
// code, so every argument in a destructive table must resolve inside the
// system temp directory. Running this table against unfixed code once deleted
// the contents of a real home directory; this check is what makes that
// impossible rather than merely unlikely.
func assertDisposableTarget(t *testing.T, raw string) {
	t.Helper()
	abs, err := filepath.Abs(raw)
	if err != nil {
		t.Fatalf("cannot resolve %q: %v", raw, err)
	}
	resolved := resolveExistingSymlinks(abs)
	tempRoot := resolveExistingSymlinks(filepath.Clean(os.TempDir()))
	if !pathContains(tempRoot, resolved) {
		t.Fatalf("refusing to run a destructive case against %q (resolves to %q), which is not under %q",
			raw, resolved, tempRoot)
	}
	t.Logf("destructive case target: %q resolves to %q", raw, resolved)
}

// fakeHomeDir points os.UserHomeDir at a disposable directory for the duration
// of the test.
//
// No test may pass the real home directory to a function that removes things.
// The guard under test is the one that stops it, so a test asserting the guard
// runs the destructive code first when the guard is not yet in place — and the
// unfixed cleanArtifactBinaries removes $HOME's children one by one, which no
// clause of the original guard can refuse.
func fakeHomeDir(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got, err := os.UserHomeDir(); err != nil || got != home {
		t.Skipf("cannot redirect the home directory on this platform (got %q, %v)", got, err)
	}
	return home
}

// mustSymlink creates a symlink at linkPath pointing at target, skipping the
// test when the platform does not support symlinks.
func mustSymlink(t *testing.T, target, linkPath string) string {
	t.Helper()
	if err := os.Symlink(target, linkPath); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	return linkPath
}

// repositoryRootFixture creates a directory that looks like a git working tree
// root, which is what "--artifact-dir ." names when run from a checkout.
func repositoryRootFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	return root
}

// TestValidateCleanTargetDir covers the neighbourhood the original guard named
// but could never see. Each raw spelling is paired with its absolutised form,
// because absolutising before checking is precisely what made the original
// guard unreachable: filepath.Abs never returns "", "." or "..".
func TestValidateCleanTargetDir(t *testing.T) {
	tests := []struct {
		name string
		// path is built at run time so fixtures can be created first.
		path      func(t *testing.T) string
		wantErr   bool
		wantInErr string
	}{
		{
			name:      "empty string",
			path:      func(*testing.T) string { return "" },
			wantErr:   true,
			wantInErr: "path is empty",
		},
		{
			name:    "whitespace only",
			path:    func(*testing.T) string { return "   " },
			wantErr: true,
		},
		{
			name:    "dot",
			path:    func(*testing.T) string { return "." },
			wantErr: true,
		},
		{
			name:    "dot with trailing separator",
			path:    func(*testing.T) string { return "./" },
			wantErr: true,
		},
		{
			name:    "dot slash dot",
			path:    func(*testing.T) string { return "./." },
			wantErr: true,
		},
		{
			name:    "dotdot",
			path:    func(*testing.T) string { return ".." },
			wantErr: true,
		},
		{
			name:      "dotdot prefixed relative path",
			path:      func(*testing.T) string { return filepath.Join("..", "elsewhere") },
			wantErr:   true,
			wantInErr: "escapes the working directory",
		},
		{
			name:      "nested dotdot traversal",
			path:      func(*testing.T) string { return filepath.Join("..", "..", "etc") },
			wantErr:   true,
			wantInErr: "escapes the working directory",
		},
		{
			name:    "dotdot with trailing separator",
			path:    func(*testing.T) string { return ".." + string(os.PathSeparator) },
			wantErr: true,
		},
		{
			name:      "traversal hidden behind a clean prefix",
			path:      func(*testing.T) string { return filepath.Join("build", "..", "..", "etc") },
			wantErr:   true,
			wantInErr: "escapes the working directory",
		},
		{
			name:    "filesystem root",
			path:    func(*testing.T) string { return string(os.PathSeparator) },
			wantErr: true,
		},
		{
			name:    "home directory",
			path:    func(t *testing.T) string { return fakeHomeDir(t) },
			wantErr: true,
		},
		{
			name:    "home directory with trailing separator",
			path:    func(t *testing.T) string { return fakeHomeDir(t) + string(os.PathSeparator) },
			wantErr: true,
		},
		{
			// The clause the original guard could not reach: "." after
			// filepath.Abs is simply the working directory's absolute path.
			name:      "absolutised dot",
			path:      func(t *testing.T) string { return mustGetwd(t) },
			wantErr:   true,
			wantInErr: "current working directory",
		},
		{
			name:      "absolutised dotdot",
			path:      func(t *testing.T) string { return filepath.Dir(mustGetwd(t)) },
			wantErr:   true,
			wantInErr: "contains the current working directory",
		},
		{
			name:      "repository root",
			path:      func(t *testing.T) string { return repositoryRootFixture(t) },
			wantErr:   true,
			wantInErr: "repository root",
		},
		{
			name: "symlink to repository root",
			path: func(t *testing.T) string {
				return mustSymlink(t, repositoryRootFixture(t), filepath.Join(t.TempDir(), "link"))
			},
			wantErr:   true,
			wantInErr: "repository root",
		},
		{
			name: "symlink to home directory",
			path: func(t *testing.T) string {
				return mustSymlink(t, fakeHomeDir(t), filepath.Join(t.TempDir(), "home-link"))
			},
			wantErr: true,
		},
		{
			name: "symlink to filesystem root",
			path: func(t *testing.T) string {
				return mustSymlink(t, string(os.PathSeparator), filepath.Join(t.TempDir(), "root-link"))
			},
			wantErr: true,
		},
		{
			name: "existing regular file",
			path: func(t *testing.T) string {
				file := filepath.Join(t.TempDir(), "artifact.txt")
				if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
					t.Fatalf("setup: %v", err)
				}
				return file
			},
			wantErr:   true,
			wantInErr: "is not a directory",
		},
		{
			name:    "existing empty directory",
			path:    func(t *testing.T) string { return t.TempDir() },
			wantErr: false,
		},
		{
			name:    "absent nested directory",
			path:    func(t *testing.T) string { return filepath.Join(t.TempDir(), "out", "nested") },
			wantErr: false,
		},
		{
			name:    "directory with trailing separator",
			path:    func(t *testing.T) string { return t.TempDir() + string(os.PathSeparator) },
			wantErr: false,
		},
		{
			name:    "relative subpath",
			path:    func(*testing.T) string { return filepath.Join("artifacts", "projects", "app") },
			wantErr: false,
		},
		{
			name:    "relative subpath with interior dotdot",
			path:    func(*testing.T) string { return filepath.Join("artifacts", "..", "out") },
			wantErr: false,
		},
		{
			name:    "dotdot prefixed name is a normal directory",
			path:    func(t *testing.T) string { return filepath.Join(t.TempDir(), "..artifacts") },
			wantErr: false,
		},
		{
			name: "symlink to a disposable directory",
			path: func(t *testing.T) string {
				return mustSymlink(t, t.TempDir(), filepath.Join(t.TempDir(), "ok-link"))
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := tt.path(t)

			err := ValidateCleanTargetDir(path)

			if !tt.wantErr {
				if err != nil {
					t.Fatalf("ValidateCleanTargetDir(%q) error = %v, want nil", path, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateCleanTargetDir(%q) error = nil, want an error", path)
			}
			if !errors.Is(err, ErrUnsafeCleanTarget) {
				t.Errorf("ValidateCleanTargetDir(%q) error = %v, want it to wrap ErrUnsafeCleanTarget", path, err)
			}
			if tt.wantInErr != "" && !strings.Contains(err.Error(), tt.wantInErr) {
				t.Errorf("ValidateCleanTargetDir(%q) error = %v, want it to mention %q", path, err, tt.wantInErr)
			}
		})
	}
}

// TestValidateCleanTargetDir_RawDotIsReachable proves the "." clause is not
// dead: it is the raw value that reaches the check, and the reported path is
// the raw one rather than its absolutised form.
func TestValidateCleanTargetDir_RawDotIsReachable(t *testing.T) {
	err := ValidateCleanTargetDir(".")
	if err == nil {
		t.Fatal(`ValidateCleanTargetDir(".") error = nil, want a refusal`)
	}
	if !strings.Contains(err.Error(), `"."`) {
		t.Errorf(`ValidateCleanTargetDir(".") error = %v, want it to name the raw path`, err)
	}
}

func TestPathContainment(t *testing.T) {
	sep := string(filepath.Separator)
	tests := []struct {
		name           string
		parent, child  string
		wantContains   bool
		wantOrEquality bool
	}{
		{name: "child inside parent", parent: sep + "a", child: sep + "a" + sep + "b", wantContains: true, wantOrEquality: true},
		{name: "identical paths", parent: sep + "a", child: sep + "a", wantContains: false, wantOrEquality: true},
		{name: "sibling", parent: sep + "a", child: sep + "b", wantContains: false, wantOrEquality: false},
		{name: "prefix but not a path component", parent: sep + "a", child: sep + "ab", wantContains: false, wantOrEquality: false},
		{name: "parent inside child", parent: sep + "a" + sep + "b", child: sep + "a", wantContains: false, wantOrEquality: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pathContains(tt.parent, tt.child); got != tt.wantContains {
				t.Errorf("pathContains(%q, %q) = %v, want %v", tt.parent, tt.child, got, tt.wantContains)
			}
			if got := pathContainsOrEquals(tt.parent, tt.child); got != tt.wantOrEquality {
				t.Errorf("pathContainsOrEquals(%q, %q) = %v, want %v", tt.parent, tt.child, got, tt.wantOrEquality)
			}
		})
	}
}

func TestOwnedArtifactNames(t *testing.T) {
	sep := string(filepath.Separator)
	tests := []struct {
		name               string
		incoming, recorded []string
		want               []string
	}{
		{name: "nothing", want: []string{}},
		{name: "incoming only", incoming: []string{"app"}, want: []string{"app"}},
		{name: "recorded only", recorded: []string{"app.exe"}, want: []string{"app.exe"}},
		{
			name:     "union without duplicates",
			incoming: []string{"app", "test-results"},
			recorded: []string{"app", "app.exe"},
			want:     []string{"app", "test-results", "app.exe"},
		},
		{
			name:     "escaping names are dropped",
			recorded: []string{"..", ".", "", "sub" + sep + "app", ".." + sep + ".."},
			want:     []string{},
		},
		{
			name:     "the manifest never owns itself",
			recorded: []string{artifactManifestName, "app"},
			want:     []string{"app"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ownedArtifactNames(tt.incoming, tt.recorded)
			if len(got) != len(tt.want) {
				t.Fatalf("ownedArtifactNames() = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("ownedArtifactNames() = %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestArtifactManifestRoundTrip(t *testing.T) {
	dir := t.TempDir()

	if got := readArtifactManifest(dir); got != nil {
		t.Errorf("readArtifactManifest() on a fresh dir = %v, want nil", got)
	}

	if err := writeArtifactManifest(dir, []string{"b", "a", artifactManifestName}); err != nil {
		t.Fatalf("writeArtifactManifest() error = %v", err)
	}

	got := readArtifactManifest(dir)
	sort.Strings(got)
	want := []string{"a", "b"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("readArtifactManifest() = %v, want %v", got, want)
	}

	var decoded artifactManifest
	data, err := os.ReadFile(filepath.Join(dir, artifactManifestName))
	if err != nil {
		t.Fatalf("reading manifest: %v", err)
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("manifest is not valid JSON: %v", err)
	}
	if decoded.Version != artifactManifestVersion {
		t.Errorf("manifest version = %d, want %d", decoded.Version, artifactManifestVersion)
	}
}

func TestReadArtifactManifest_Malformed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, artifactManifestName), []byte("{not json"), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if got := readArtifactManifest(dir); got != nil {
		t.Errorf("readArtifactManifest() = %v, want nil for a malformed manifest", got)
	}
}

// TestCleanOwnedArtifacts covers the whole point of the ownership rule: golem
// removes what it recorded and what it is about to write, and nothing else.
func TestCleanOwnedArtifacts(t *testing.T) {
	tests := []struct {
		name        string
		existing    []string
		recorded    []string
		incoming    []string
		wantRemoved []string
		wantKept    []string
	}{
		{
			name:        "recorded stale entry is removed",
			existing:    []string{"app", "app.exe"},
			recorded:    []string{"app", "app.exe"},
			incoming:    []string{"app"},
			wantRemoved: []string{"app", "app.exe"},
		},
		{
			name:     "unrecorded user content is preserved",
			existing: []string{"important.txt", "notes"},
			incoming: []string{"app"},
			wantKept: []string{"important.txt", "notes"},
		},
		{
			name:        "mixed ownership removes only the owned entries",
			existing:    []string{"app.exe", "important.txt"},
			recorded:    []string{"app", "app.exe"},
			incoming:    []string{"app"},
			wantRemoved: []string{"app.exe"},
			wantKept:    []string{"important.txt"},
		},
		{
			name:     "test-results recorded by a previous build is replaced",
			existing: []string{dirTestResults},
			recorded: []string{dirTestResults},
			incoming: []string{dirTestResults},
			// Removed here because the current build writes it again.
			wantRemoved: []string{dirTestResults},
		},
		{
			name:     "a recorded name that escapes the directory is ignored",
			existing: []string{"important.txt"},
			recorded: []string{".."},
			incoming: nil,
			wantKept: []string{"important.txt"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range tt.existing {
				if err := os.MkdirAll(filepath.Join(dir, name), 0755); err != nil {
					t.Fatalf("setup: %v", err)
				}
			}
			if tt.recorded != nil {
				if err := writeArtifactManifest(dir, tt.recorded); err != nil {
					t.Fatalf("setup: %v", err)
				}
			}

			if err := cleanOwnedArtifacts(dir, tt.incoming, ""); err != nil {
				t.Fatalf("cleanOwnedArtifacts() error = %v", err)
			}

			for _, name := range tt.wantRemoved {
				if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
					t.Errorf("%q survived, want it removed", name)
				}
			}
			for _, name := range tt.wantKept {
				if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
					t.Errorf("%q was removed, want it preserved: %v", name, err)
				}
			}
		})
	}
}

// TestCleanOwnedArtifacts_ProtectsBuildDir covers the case where the build
// directory itself lives inside the artifact directory: it must survive even if
// a previous manifest names it.
func TestCleanOwnedArtifacts_ProtectsBuildDir(t *testing.T) {
	dir := t.TempDir()
	buildDir := filepath.Join(dir, "artifacts")
	if err := os.MkdirAll(buildDir, 0755); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := writeArtifactManifest(dir, []string{"artifacts"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	if err := cleanOwnedArtifacts(dir, nil, buildDir); err != nil {
		t.Fatalf("cleanOwnedArtifacts() error = %v", err)
	}

	if _, err := os.Stat(buildDir); err != nil {
		t.Errorf("the protected build directory was removed: %v", err)
	}
}

func TestDirEntryNames_SkipsManifest(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "app"), []byte("x"), 0600); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if err := writeArtifactManifest(dir, []string{"app"}); err != nil {
		t.Fatalf("setup: %v", err)
	}

	names, err := dirEntryNames(dir)
	if err != nil {
		t.Fatalf("dirEntryNames() error = %v", err)
	}
	if len(names) != 1 || names[0] != "app" {
		t.Errorf("dirEntryNames() = %v, want [app]", names)
	}
}

func TestTruncateNames(t *testing.T) {
	many := make([]string, maxReportedUnownedEntries+5)
	for i := range many {
		many[i] = "entry"
	}
	got := truncateNames(many)
	if len(got) != maxReportedUnownedEntries+1 {
		t.Fatalf("truncateNames() length = %d, want %d", len(got), maxReportedUnownedEntries+1)
	}
	if got[len(got)-1] != "..." {
		t.Errorf("truncateNames() last element = %q, want an ellipsis", got[len(got)-1])
	}
	few := []string{"a", "b"}
	if len(truncateNames(few)) != 2 {
		t.Errorf("truncateNames() shortened a list that fits")
	}
}
