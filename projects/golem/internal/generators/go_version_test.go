package generators

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeGoMod(t *testing.T, dir, content string) string {
	t.Helper()
	path := filepath.Join(dir, "go.mod")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("writing go.mod: %v", err)
	}
	return path
}

func TestBumpDocsGoVersion(t *testing.T) {
	const target = "go1.26.4"

	tests := []struct {
		name     string
		local    string
		localErr error
		initial  string
		wantGo   string // expected `go` directive line after the bump
		writeMod bool
	}{
		{
			name:     "local newer than target bumps to target",
			local:    "go1.27.0",
			initial:  "module docs\n\ngo 1.20\n",
			wantGo:   "go 1.26.4",
			writeMod: true,
		},
		{
			name:     "local equal to target bumps",
			local:    "go1.26.4",
			initial:  "module docs\n\ngo 1.20\n",
			wantGo:   "go 1.26.4",
			writeMod: true,
		},
		{
			name:     "local older than target is skipped",
			local:    "go1.25.0",
			initial:  "module docs\n\ngo 1.20\n",
			wantGo:   "go 1.20",
			writeMod: true,
		},
		{
			name:     "invalid local version is skipped",
			local:    "not-a-version",
			initial:  "module docs\n\ngo 1.20\n",
			wantGo:   "go 1.20",
			writeMod: true,
		},
		{
			name:     "go absent is skipped",
			localErr: &exec.Error{Name: "go", Err: exec.ErrNotFound},
			initial:  "module docs\n\ngo 1.20\n",
			wantGo:   "go 1.20",
			writeMod: true,
		},
		{
			name:     "go version command failure is skipped",
			localErr: errors.New("go env GOVERSION failed"),
			initial:  "module docs\n\ngo 1.20\n",
			wantGo:   "go 1.20",
			writeMod: true,
		},
		{
			name:     "already at target is a no-op",
			local:    "go1.26.4",
			initial:  "module docs\n\ngo 1.26.4\n",
			wantGo:   "go 1.26.4",
			writeMod: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origTarget := targetGoVersionFn
			targetGoVersionFn = func() string { return target }
			t.Cleanup(func() { targetGoVersionFn = origTarget })

			origLocal := localGoVersionFn
			localGoVersionFn = func() (string, error) {
				if tt.localErr != nil {
					return "", tt.localErr
				}
				return tt.local, nil
			}
			t.Cleanup(func() { localGoVersionFn = origLocal })

			docsDir := t.TempDir()
			var path string
			if tt.writeMod {
				path = writeGoMod(t, docsDir, tt.initial)
			}

			bumpDocsGoVersion(docsDir)

			if !tt.writeMod {
				return
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("reading go.mod: %v", err)
			}
			if !containsLine(string(got), tt.wantGo) {
				t.Errorf("go.mod = %q, want a %q directive line", string(got), tt.wantGo)
			}
		})
	}
}

func TestBumpDocsGoVersionNoGoModIsNoOp(t *testing.T) {
	origTarget := targetGoVersionFn
	targetGoVersionFn = func() string { return "go1.26.4" }
	t.Cleanup(func() { targetGoVersionFn = origTarget })

	origLocal := localGoVersionFn
	localGoVersionFn = func() (string, error) { return "go1.26.4", nil }
	t.Cleanup(func() { localGoVersionFn = origLocal })

	// No go.mod in the directory: must not panic or create one.
	docsDir := t.TempDir()
	bumpDocsGoVersion(docsDir)

	if FileExists(filepath.Join(docsDir, "go.mod")) {
		t.Error("bumpDocsGoVersion created a go.mod where none existed")
	}
}

func TestBumpDocsGoVersionRewriteErrorWarns(t *testing.T) {
	origTarget := targetGoVersionFn
	targetGoVersionFn = func() string { return "go1.26.4" }
	t.Cleanup(func() { targetGoVersionFn = origTarget })

	origLocal := localGoVersionFn
	localGoVersionFn = func() (string, error) { return "go1.26.4", nil }
	t.Cleanup(func() { localGoVersionFn = origLocal })

	// go.mod present but with no `go` directive: rewriteGoDirective returns an
	// error, which bumpDocsGoVersion must downgrade to a non-fatal warning and
	// leave the file untouched.
	docsDir := t.TempDir()
	const initial = "module docs\n"
	writeGoMod(t, docsDir, initial)
	bumpDocsGoVersion(docsDir)

	got, err := os.ReadFile(filepath.Join(docsDir, "go.mod"))
	if err != nil {
		t.Fatalf("reading go.mod: %v", err)
	}
	if string(got) != initial {
		t.Errorf("go.mod = %q, want it left unchanged as %q", string(got), initial)
	}
}

func TestLocalGoVersion(t *testing.T) {
	t.Run("returns version when go is available", func(t *testing.T) {
		if _, err := exec.LookPath("go"); err != nil {
			t.Skip("go toolchain not on PATH")
		}
		v, err := localGoVersion()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.HasPrefix(v, "go1.") {
			t.Errorf("localGoVersion() = %q, want a go1.x version", v)
		}
	})

	t.Run("returns error when go is not on PATH", func(t *testing.T) {
		origLook := execLookPathFn
		execLookPathFn = func(string) (string, error) {
			return "", &exec.Error{Name: "go", Err: exec.ErrNotFound}
		}
		t.Cleanup(func() { execLookPathFn = origLook })

		if _, err := localGoVersion(); err == nil {
			t.Fatal("expected error when go is absent, got nil")
		}
	})
}

func TestRewriteGoDirective(t *testing.T) {
	tests := []struct {
		name        string
		initial     string
		goVer       string
		wantChanged bool
		wantErr     bool
	}{
		{
			name:        "rewrites differing directive",
			initial:     "module docs\n\ngo 1.20\n\nrequire (\n\tgo 1.99 // not a directive\n)\n",
			goVer:       "1.26.4",
			wantChanged: true,
		},
		{
			name:        "no change when already current",
			initial:     "module docs\n\ngo 1.26.4\n",
			goVer:       "1.26.4",
			wantChanged: false,
		},
		{
			name:    "missing directive is an error",
			initial: "module docs\n",
			goVer:   "1.26.4",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeGoMod(t, t.TempDir(), tt.initial)
			changed, err := rewriteGoDirective(path, tt.goVer)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if changed != tt.wantChanged {
				t.Errorf("changed = %v, want %v", changed, tt.wantChanged)
			}
			if tt.wantChanged {
				got, _ := os.ReadFile(path)
				if !containsLine(string(got), "go "+tt.goVer) {
					t.Errorf("go.mod = %q, want directive go %s", string(got), tt.goVer)
				}
				// The indented require entry must be untouched.
				if !strings.Contains(string(got), "\tgo 1.99 // not a directive") {
					t.Error("indented require entry was incorrectly rewritten")
				}
			}
		})
	}
}

func TestRewriteGoDirectiveReadError(t *testing.T) {
	// A path whose parent does not exist makes ReadFile fail.
	missing := filepath.Join(t.TempDir(), "nope", "go.mod")
	if _, err := rewriteGoDirective(missing, "1.26.4"); err == nil {
		t.Fatal("expected error reading missing go.mod, got nil")
	}
}

func TestRewriteGoDirectiveWriteError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("write-permission errors are not enforced for root")
	}
	path := writeGoMod(t, t.TempDir(), "module docs\n\ngo 1.20\n")
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	// A differing directive forces a write, which must fail on the read-only file.
	if _, err := rewriteGoDirective(path, "1.26.4"); err == nil {
		t.Fatal("expected write error on read-only go.mod, got nil")
	}
}

func TestRenderGoModStampsTarget(t *testing.T) {
	origTarget := targetGoVersionFn
	targetGoVersionFn = func() string { return "go1.26.4" }
	t.Cleanup(func() { targetGoVersionFn = origTarget })

	got := renderGoMod()
	if !containsLine(got, "go 1.26.4") {
		t.Errorf("renderGoMod() = %q, want a go 1.26.4 directive", got)
	}
}

// containsLine is provided by the package (gitignore_generator.go).
