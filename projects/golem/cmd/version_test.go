package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestVersionCmd_Exists(t *testing.T) {
	if versionCmd == nil {
		t.Error("versionCmd should be defined")
	}
}

func TestVersionCmd_HasJSONFlag(t *testing.T) {
	flag := versionCmd.Flags().Lookup("json")
	if flag == nil {
		t.Error("versionCmd should have a --json flag")
	}
}

func TestVersionCmd_Use(t *testing.T) {
	if versionCmd.Use != "version" {
		t.Errorf("expected Use 'version', got %q", versionCmd.Use)
	}
}

func TestVersionCmd_Run(t *testing.T) {
	const fullCommit = "bb0701916c8eff3b4b8f0c188da5ce47dd805965"
	tests := []struct {
		name       string
		jsonFlag   bool
		version    string
		gitCommit  string
		legacy     string
		wantCommit string
	}{
		{"stable plain output", false, "5.0.0", fullCommit[:8], "unknown", fullCommit[:8]},
		{"prerelease plain output", false, "5.0.0-rc1.42.hbb07019", fullCommit[:8], "unknown", fullCommit[:8]},
		{"stable JSON", true, "5.0.0", fullCommit[:8], "unknown", fullCommit[:8]},
		{"prerelease JSON", true, "5.0.0-rc1.42.hbb07019", fullCommit[:8], "unknown", fullCommit[:8]},
		{"full commit JSON", true, "5.0.0", fullCommit, "unknown", fullCommit},
		{"legacy linker JSON", true, "5.0.0", "unknown", fullCommit[:8], fullCommit[:8]},
		{"canonical linker wins", true, "5.0.0", fullCommit[:8], "4718eed2", fullCommit[:8]},
		{"development defaults", true, "dev", "unknown", "unknown", "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			swapFunc(t, &cliVersionJSON, tt.jsonFlag)
			swapFunc(t, &Version, tt.version)
			swapFunc(t, &GitCommit, tt.gitCommit)
			swapFunc(t, &Commit, tt.legacy)
			swapFunc(t, &BuildDate, "2026-09-17T12:00:00Z")

			var out bytes.Buffer
			versionCmd.SetOut(&out)
			t.Cleanup(func() { versionCmd.SetOut(nil) })
			if err := versionCmd.RunE(versionCmd, nil); err != nil {
				t.Fatalf("version: %v", err)
			}

			if tt.jsonFlag {
				var result map[string]string
				if err := json.Unmarshal(out.Bytes(), &result); err != nil {
					t.Fatalf("expected valid JSON output: %v\noutput: %s", err, &out)
				}
				want := map[string]string{
					"version": tt.version, "commit": tt.wantCommit, "build_date": BuildDate,
					"go_version": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH,
				}
				if len(result) != len(want) {
					t.Errorf("JSON fields = %v, want %v", result, want)
				}
				for key, value := range want {
					if result[key] != value {
						t.Errorf("JSON %s = %q, want %q", key, result[key], value)
					}
				}
			} else if out.String() != tt.version+"\n" {
				t.Errorf("plain version = %q, want %q", out.String(), tt.version+"\n")
			}
		})
	}
}

func TestBuildCommit(t *testing.T) {
	tests := []struct {
		name, canonical, legacy, want string
	}{
		{"canonical", "bb070191", "unknown", "bb070191"},
		{"legacy", "unknown", "4718eed2", "4718eed2"},
		{"empty canonical", "", "4718eed2", "4718eed2"},
		{"canonical precedence", "bb070191", "4718eed2", "bb070191"},
		{"malformed canonical is not hidden", "bad-metadata", "4718eed2", "bad-metadata"},
		{"development", "unknown", "unknown", "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			swapFunc(t, &GitCommit, tt.canonical)
			swapFunc(t, &Commit, tt.legacy)
			if got := buildCommit(); got != tt.want {
				t.Errorf("buildCommit() = %q, want %q", got, tt.want)
			}
		})
	}
}

type versionErrorWriter struct{}

func (versionErrorWriter) Write([]byte) (int, error) {
	return 0, os.ErrClosed
}

func TestVersionCmd_WriteError(t *testing.T) {
	for _, tt := range []struct {
		name string
		json bool
	}{
		{"plain", false},
		{"JSON", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			swapFunc(t, &cliVersionJSON, tt.json)
			versionCmd.SetOut(versionErrorWriter{})
			t.Cleanup(func() { versionCmd.SetOut(nil) })
			err := versionCmd.RunE(versionCmd, nil)
			if !errors.Is(err, os.ErrClosed) {
				t.Fatalf("version error = %v, want closed output error", err)
			}
			if !strings.Contains(err.Error(), "writing CLI version") {
				t.Errorf("error lacks context: %v", err)
			}
		})
	}
}

// captureStdout redirects os.Stdout to a pipe and returns what fn writes.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origStdout := os.Stdout
	os.Stdout = w

	fn()

	_ = w.Close()
	os.Stdout = origStdout

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(r); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestVersionCmd_JSONFlagDefault(t *testing.T) {
	flag := versionCmd.Flags().Lookup("json")
	if flag == nil {
		t.Fatal("expected --json flag")
	}
	if flag.DefValue != "false" {
		t.Errorf("expected default 'false', got %q", flag.DefValue)
	}
}

func TestVersionCmd_HasShortDescription(t *testing.T) {
	if versionCmd.Short == "" {
		t.Error("versionCmd should have a Short description")
	}
}

func TestVersionCmd_BuildVariables(t *testing.T) {
	tests := []struct {
		name string
		val  string
	}{
		{"Version", Version},
		{"GitCommit", GitCommit},
		{"Commit", Commit},
		{"BuildDate", BuildDate},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.val == "" {
				t.Errorf("%s should not be empty", tt.name)
			}
		})
	}
}
