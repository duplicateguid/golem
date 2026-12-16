package builder

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
)

const (
	testPodmanVersion = "podman version 6.2.1\n"
	// testPodmanAsDockerVersion is Podman run through a `docker` symlink.
	testPodmanAsDockerVersion = "docker version 6.2.1\n"
	testDockerVersion         = "Docker version 29.7.2, build abc1234\n"
	testVersionQuery          = "--version"
	testInfoQuery             = "info --format {{.Host.Security.Rootless}}"
)

// engineAnswer is what a stubbed engine query returns.
type engineAnswer struct {
	out string
	err error
}

// stubEngine answers engine queries from answers, forgets any earlier
// detection, and returns the queries asked.
func stubEngine(t *testing.T, answers map[string]engineAnswer) *[]string {
	t.Helper()
	asked := &[]string{}
	t.Cleanup(StubEngineQuery(func(args ...string) (string, error) {
		query := strings.Join(args, " ")
		*asked = append(*asked, query)
		return answers[query].out, answers[query].err
	}))
	return asked
}

func TestDockerUserFlagByEngine(t *testing.T) {
	failed := errors.New("exit status 1")
	plain := []string{"-u", "1000:1000"}
	keepID := []string{"-u", "1000:1000", usernsKeepID}

	tests := []struct {
		name        string
		version     engineAnswer
		info        engineAnswer
		want        []string
		wantQueries []string
	}{
		{
			name:    "rootless podman keeps the user's id",
			version: engineAnswer{out: testPodmanVersion}, info: engineAnswer{out: "true\n"},
			want: keepID, wantQueries: []string{testVersionQuery, testInfoQuery},
		},
		{
			name:    "rootless podman installed as a docker symlink keeps the user's id",
			version: engineAnswer{out: testPodmanAsDockerVersion}, info: engineAnswer{out: "true\n"},
			want: keepID, wantQueries: []string{testVersionQuery, testInfoQuery},
		},
		{
			name:    "rootful podman is unchanged",
			version: engineAnswer{out: testPodmanVersion}, info: engineAnswer{out: "false\n"},
			want: plain, wantQueries: []string{testVersionQuery, testInfoQuery},
		},
		{
			name:    "docker is unchanged and its daemon is not queried",
			version: engineAnswer{out: testDockerVersion},
			want:    plain, wantQueries: []string{testVersionQuery},
		},
		{
			name:    "failed version query is unchanged",
			version: engineAnswer{out: testPodmanVersion, err: failed},
			want:    plain, wantQueries: []string{testVersionQuery},
		},
		{
			name:    "failed info query is unchanged",
			version: engineAnswer{out: testPodmanVersion}, info: engineAnswer{out: "true\n", err: failed},
			want: plain, wantQueries: []string{testVersionQuery, testInfoQuery},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer stubGuard(&getUID, func() int { return 1000 })()
			defer stubGuard(&getGID, func() int { return 1000 })()
			asked := stubEngine(t, map[string]engineAnswer{testVersionQuery: tt.version, testInfoQuery: tt.info})

			for range 2 {
				if got := DockerUserFlag(); !slices.Equal(got, tt.want) {
					t.Errorf("DockerUserFlag() = %v, want %v", got, tt.want)
				}
			}
			if !slices.Equal(*asked, tt.wantQueries) {
				t.Errorf("queries = %q, want %q once per process", *asked, tt.wantQueries)
			}
		})
	}
}

func TestDockerUserFlagWithoutUIDAsksNoEngine(t *testing.T) {
	defer stubGuard(&getUID, func() int { return -1 })()
	defer stubGuard(&getGID, func() int { return -1 })()
	asked := stubEngine(t, nil)

	if got := DockerUserFlag(); got != nil {
		t.Errorf("DockerUserFlag() = %v, want nil", got)
	}
	if len(*asked) != 0 {
		t.Errorf("queries = %q, want none", *asked)
	}
}

func TestQueryEngine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake docker is a shell script")
	}
	// Resolved before PATH is replaced, so the hanging script really hangs.
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		script  string
		want    string
		wantErr bool
		hangs   bool
	}{
		{name: "returns stdout only", script: `echo "$1"; echo noise >&2`, want: "--version\n"},
		{name: "reports a failure", script: "exit 1", wantErr: true},
		{name: "reports a missing docker", wantErr: true},
		// The trailing command keeps sleep a child of the script, as podman
		// is of a docker wrapper.
		{name: "gives up on a hanging engine", script: sleep + " 3; :", wantErr: true, hangs: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.script != "" {
				fake := filepath.Join(dir, toolexec.Docker)
				if err := os.WriteFile(fake, []byte("#!/bin/sh\n"+tt.script+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", dir)
			if tt.hangs {
				defer stubGuard(&engineProbeTimeout, 100*time.Millisecond)()
			}

			start := time.Now()
			got, err := realEngineOutput(testVersionQuery)
			if (err != nil) != tt.wantErr {
				t.Fatalf("queryEngine() error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("queryEngine() = %q, want %q", got, tt.want)
			}
			elapsed := time.Since(start)
			if tt.hangs && elapsed < engineProbeTimeout {
				t.Errorf("queryEngine() took %v, want it to wait out the timeout", elapsed)
			}
			if elapsed >= 3*time.Second {
				t.Errorf("queryEngine() took %v, want it bounded", elapsed)
			}
		})
	}
}
