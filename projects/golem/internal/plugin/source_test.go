package plugin

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSplitSource(t *testing.T) {
	// A directory of that shape that holds a plugin does not make it a path.
	t.Chdir(t.TempDir())
	writeManifestOnly(t, filepath.Join("acme", "tools:lint"), "lint", "./run")

	tests := []struct {
		name     string
		source   string
		flag     string
		wantName string
		wantRepo string
		wantErr  string
	}{
		{name: "bare name", source: "lint", wantName: "lint"},
		{name: "repo flag", source: "lint", flag: "acme/tools", wantName: "lint", wantRepo: "acme/tools"},
		{name: "explicit", source: "acme/tools:notes", wantName: "notes", wantRepo: "acme/tools"},
		{name: "explicit with the same flag", source: "acme/tools:notes", flag: "Acme/Tools",
			wantName: "notes", wantRepo: "acme/tools"},
		{name: "conflicting flag", source: "acme/tools:notes", flag: "acme/other", wantErr: "--repo names"},
		{name: "not a plugin name", source: "acme/tools:..", wantErr: "not a plugin name"},
		{name: "invalid repo flag", source: "lint", flag: "nope", wantErr: "nope"},
		{name: "repo flag on a repo", source: "org/repo", flag: "acme/tools", wantErr: "applies to a plugin name"},
		{name: "URL", source: "https://github.com/a/b.git", wantName: "https://github.com/a/b.git"},
		{name: "a directory of that name", source: "acme/tools:lint", wantName: "lint", wantRepo: "acme/tools"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, repo, err := splitSource(tt.source, tt.flag)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || name != tt.wantName || repo != tt.wantRepo {
				t.Errorf("splitSource() = %q, %q, %v; want %q, %q", name, repo, err, tt.wantName, tt.wantRepo)
			}
		})
	}
}

func TestSourceName(t *testing.T) {
	dir := t.TempDir()
	writeSourceManifest(t, dir, "notes", "1.0.0", "")
	tests := []struct{ source, want string }{
		{source: dir, want: "notes"},
		{source: "acme/tools:lint", want: "lint"},
		{source: "org/repo", want: "org/repo"},
		{source: "acme/tools:..", want: "acme/tools:.."},
	}
	for _, tt := range tests {
		if got := SourceName(tt.source); got != tt.want {
			t.Errorf("SourceName(%q) = %q, want %q", tt.source, got, tt.want)
		}
	}
}

func TestSendHookOutput(t *testing.T) {
	var w strings.Builder
	restore := SendHookOutput(&w)
	if hookStdout != io.Writer(&w) {
		t.Error("hook output was not redirected")
	}
	if err := runShell(t.TempDir(), "echo from-the-hook"); err != nil {
		t.Fatalf("runShell: %v", err)
	}
	restore()
	if !strings.Contains(w.String(), "from-the-hook") {
		t.Errorf("redirected output = %q", w.String())
	}
	if hookStdout != io.Writer(os.Stdout) {
		t.Error("hook output was not restored")
	}
}

func TestSourceRepo(t *testing.T) {
	release := &SourceInfo{Type: sourceTypeRelease, URL: "https://github.com/acme/tools.git"}
	tests := []struct {
		name   string
		source *SourceInfo
		want   string
	}{
		{name: "none", source: nil},
		{name: "local", source: &SourceInfo{Type: "local"}},
		{name: "release", source: release, want: "acme/tools"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SourceRepo(tt.source); got != tt.want {
				t.Errorf("SourceRepo() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAsKind(t *testing.T) {
	if asKind(nil, ErrDownloadFailed) != nil {
		t.Error("nil must stay nil")
	}
	cause := errors.New("HTTP 500")
	err := asKind(cause, ErrDownloadFailed)
	if err.Error() != "HTTP 500" || !errors.Is(err, cause) || !errors.Is(err, ErrDownloadFailed) {
		t.Errorf("asKind() = %v", err)
	}
}

func TestInstallDetailed_SourceErrors(t *testing.T) {
	tests := []struct {
		name   string
		source string
		opts   InstallOpts
		want   string
	}{
		{name: "from source and repo", source: "lint", opts: InstallOpts{FromSource: "org/repo", Repo: "acme/tools"},
			want: "--from-source already names the repo"},
		{name: "bad repo", source: "lint", opts: InstallOpts{Repo: "nope"}, want: "nope"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := InstallDetailed(tt.source, t.TempDir(), tt.opts)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want %q", err, tt.want)
			}
		})
	}
}
