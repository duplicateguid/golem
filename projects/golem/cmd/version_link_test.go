package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Build the actual CLI: Go silently ignores -X for nonexistent symbols, so
// checking the builder's flag strings alone cannot prevent this regression.
func TestVersionLinkContract(t *testing.T) {
	const (
		module = "github.com/duplicateguid/golem/projects/golem/cmd."
		commit = "bb0701916c8eff3b4b8f0c188da5ce47dd805965"
		date   = "2026-09-17T12:00:00Z"
	)
	tests := []struct {
		name, version, flags, wantCommit string
	}{
		{"stable canonical", "5.0.0", "-X " + module + "GitCommit=" + commit[:8], commit[:8]},
		{"prerelease full hash", "5.0.0-rc1.42.hbb07019", "-X " + module + "GitCommit=" + commit, commit},
		{"stable legacy", "5.0.0", "-X " + module + "Commit=" + commit[:8], commit[:8]},
		{"canonical precedence", "5.0.0", "-X " + module + "GitCommit=" + commit[:8] + " -X " + module + "Commit=4718eed2", commit[:8]},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			binary := filepath.Join(dir, "gol")
			if runtime.GOOS == "windows" {
				binary += ".exe"
			}
			flags := "-X " + module + "Version=" + tt.version + " -X " + module + "BuildDate=" + date + " " + tt.flags
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			build := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-ldflags", flags, "-o", binary, ".")
			build.Dir = ".."
			// The unit suite also runs in a cross-compiling, read-only build
			// container. This fixture must target its runner, not ambient GOOS.
			build.Env = append(os.Environ(), "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH,
				"CGO_ENABLED=0", "GOTMPDIR="+dir)
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("build linked CLI: %v\n%s", err, out)
			}

			if out := linkedVersionOutput(t, binary, dir, "version"); out != tt.version+"\n" {
				t.Errorf("plain version = %q, want %q", out, tt.version+"\n")
			}
			out := linkedVersionOutput(t, binary, dir, "version", "--json")
			var metadata map[string]string
			if err := json.Unmarshal([]byte(out), &metadata); err != nil {
				t.Fatalf("linked version JSON: %v\n%s", err, out)
			}
			for key, want := range map[string]string{"version": tt.version, "commit": tt.wantCommit, "build_date": date} {
				if metadata[key] != want {
					t.Errorf("linked %s = %q, want %q", key, metadata[key], want)
				}
			}
			fangVersion := linkedVersionOutput(t, binary, dir, "--version")
			// Fang abbreviates its human-readable commit to seven characters;
			// JSON retains the builder's eight-character (or full) metadata.
			wantFang := fmt.Sprintf("gol version %s (%s)\n", tt.version, tt.wantCommit[:7])
			if fangVersion != wantFang {
				t.Errorf("fang version = %q, want %q", fangVersion, wantFang)
			}
		})
	}
}

func linkedVersionOutput(t *testing.T, binary, dir string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, args...)
	command.Dir = dir
	command.Env = append(os.Environ(), "HOME="+dir, "GOLEM_CONFIG_DIR="+filepath.Join(dir, "config"),
		"GOLEM_SKIP_PREFLIGHT=1", "NO_COLOR=1")
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		t.Fatalf("linked CLI %v: %v\nstdout: %s\nstderr: %s", args, err, out, &stderr)
	}
	return string(out)
}
