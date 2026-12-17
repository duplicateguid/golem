package install

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/sys"
	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

// installPinnedAqua is the aqua the test manifest pins.
const installPinnedAqua = "v2.60.1"

// installFake plays aqua, the aqua installer and gh.
type installFake struct {
	mu    sync.Mutex
	calls []sys.Command

	// root is where the installer puts aqua (root/bin/aqua).
	root string
	// versions maps an aqua binary to what its `-v` prints.
	versions map[string]string

	installerMake    bool   // the installer creates the aqua binary
	installerVersion string // what the bootstrapped aqua reports; "" is the pin
	installerErr     error  // the installer fails
	blockBash        bool   // the installer hangs until cancelled
	installErr       error  // `aqua install` fails
	ghToken          string
	ghErr            error
}

func (f *installFake) Run(ctx context.Context, c sys.Command) error {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
	switch {
	case c.Name == "bash":
		return f.installer(ctx)
	case filepath.Base(c.Name) == "gh":
		if f.ghErr != nil {
			return f.ghErr
		}
		_, _ = io.WriteString(c.Stdout, f.ghToken+"\n")
		return nil
	case filepath.Base(c.Name) == aquaCommand:
		return f.aqua(c)
	default:
		return errors.New("unexpected command " + c.Name)
	}
}

func (f *installFake) installer(ctx context.Context) error {
	if f.blockBash {
		<-ctx.Done()
		return ctx.Err()
	}
	if f.installerErr != nil {
		return f.installerErr
	}
	if f.installerMake {
		bin := filepath.Join(f.root, "bin", aquaCommand)
		installWriteExec(nil, bin)
		v := f.installerVersion
		if v == "" {
			v = strings.TrimPrefix(installPinnedAqua, "v")
		}
		f.setVersion(bin, "aqua version "+v+" (abcdef)")
	}
	return nil
}

func (f *installFake) setVersion(bin, out string) {
	if f.versions == nil {
		f.versions = map[string]string{}
	}
	f.versions[bin] = out
}

func (f *installFake) aqua(c sys.Command) error {
	if slices.Equal(c.Args, []string{"-v"}) {
		out, ok := f.versions[c.Name]
		if !ok {
			return errors.New("exit status 1")
		}
		_, _ = io.WriteString(c.Stdout, out)
		return nil
	}
	return f.installErr
}

// installs returns every `aqua install` call.
func (f *installFake) installs() []sys.Command {
	var out []sys.Command
	for _, c := range f.calls {
		if filepath.Base(c.Name) == aquaCommand && slices.Contains(c.Args, "install") {
			out = append(out, c)
		}
	}
	return out
}

func (f *installFake) ran(name string) bool {
	return slices.ContainsFunc(f.calls, func(c sys.Command) bool { return c.Name == name })
}

func installWriteExec(t *testing.T, path string) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil && t != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil && t != nil {
		t.Fatal(err)
	}
}

// installEnvValue is the EFFECTIVE value of key: the last assignment wins.
func installEnvValue(env []string, key string) string {
	v := ""
	for _, kv := range env {
		if k, val, ok := strings.Cut(kv, "="); ok && k == key {
			v = val
		}
	}
	return v
}

func installTestEnv(vars map[string]string, path map[string]string) sys.Env {
	return sys.Env{
		Getenv: func(k string) string { return vars[k] },
		Environ: func() []string {
			out := make([]string, 0, len(vars))
			for k, v := range vars {
				out = append(out, k+"="+v)
			}
			slices.Sort(out)
			return out
		},
		LookPath: func(b string) (string, error) {
			if p, ok := path[b]; ok {
				return p, nil
			}
			return "", exec.ErrNotFound
		},
		HomeDir: func() (string, error) { return vars["HOME"], nil },
	}
}

// installRequireErr fails unless err is nil when want is "", and otherwise
// contains want.
func installRequireErr(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want containing %q", err, want)
	}
}

// installFakeDigest is the sha256 of installOKGet's body.
var installFakeDigest = func() string {
	sum := sha256.Sum256([]byte("#!/bin/bash\n"))
	return hex.EncodeToString(sum[:])
}()

func installOKGet(context.Context, string) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Body: io.NopCloser(strings.NewReader("#!/bin/bash\n"))}, nil
}

func installManifest(t *testing.T) manifest.Manifest {
	t.Helper()
	m, err := manifest.Parse([]byte("registries:\n  - type: standard\n    ref: v4.320.0\npackages:\n"+
		"  - name: cli/cli@v2.65.0\n    tags: [required]\n"+
		"  - name: privtool@v1.2.0\n    registry: golem\n    tags: [required, private]\n"+
		"  - name: mikefarah/yq@v4.40.0\n    tags: [required]\n"+
		"  - name: docker/cli@v27.5.1\n    tags: [required]\n"+
		"  - name: stub\n    registry: golem\n    tags: [required]\n"), installPinnedAqua)
	if err != nil {
		t.Fatal(err)
	}
	m.AquaMinVersion = "v2.47.0"
	return m
}

func TestResolvePlan(t *testing.T) {
	m := installManifest(t)
	cases := []struct {
		name    string
		sel     Selection
		want    []string
		wantErr string
	}{
		{name: "no names plans every installable tool, skipping docker and gated stubs", want: []string{"gh", "privtool", "yq"}},
		{name: "names in manifest order, deduplicated", sel: Selection{Names: []string{"yq", "gh", "cli/cli"}}, want: []string{"gh", "yq"}},
		{name: "docker is check-only", sel: Selection{Names: []string{"docker"}}, wantErr: `docker is check-only: golem never installs it`},
		{name: "unknown and gated names", sel: Selection{Names: []string{"nope", "stub"}}, wantErr: `unknown tool "nope"; stub has no installable release yet (installable tools: gh, privtool, yq)`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := ResolvePlan(m, tc.sel)
			if tc.wantErr != "" {
				installRequireErr(t, err, tc.wantErr)
				return
			}
			if err != nil || !slices.Equal(p.Binaries(), tc.want) {
				t.Fatalf("plan = %v, %v; want %v", p.Binaries(), err, tc.want)
			}
		})
	}
}

func TestAquaEnvEffectiveValues(t *testing.T) {
	inherited := []string{"PATH=/usr/bin", "AQUA_ROOT_DIR=/elsewhere", "AQUA_GLOBAL_CONFIG=/old/aqua.yaml",
		"AQUA_POLICY_CONFIG=/old/policy.yaml", "AQUA_GITHUB_TOKEN=explicit", "AQUA_VERSION=v1.0.0", "GOOS=windows"}
	cases := []struct {
		name string
		env  []string
		want map[string]string
	}{
		{name: "aqua, derived token", env: AquaEnv(inherited, "/r", "/c/aqua.yaml:/x.yaml", "/c/aqua-policy.yaml", "derived"), want: map[string]string{
			"AQUA_ROOT_DIR": "/r", "AQUA_GLOBAL_CONFIG": "/c/aqua.yaml:/x.yaml", "AQUA_POLICY_CONFIG": "/c/aqua-policy.yaml",
			"AQUA_GITHUB_TOKEN": "derived", "PATH": "/usr/bin", "GOOS": "windows"}},
		{name: "aqua, explicit token carries through", env: AquaEnv(inherited, "/r", "/c", "/p", ""), want: map[string]string{"AQUA_GITHUB_TOKEN": "explicit"}},
		{name: "installer pins the version and the root", env: InstallerEnv(inherited, "/r", "v2.60.1", "tok"), want: map[string]string{
			"AQUA_ROOT_DIR": "/r", "AQUA_VERSION": "v2.60.1", "AQUA_GITHUB_TOKEN": "tok"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for k, want := range tc.want {
				if got := installEnvValue(tc.env, k); got != want {
					t.Errorf("effective %s = %q, want %q", k, got, want)
				}
			}
		})
	}
	if &inherited[0] == &AquaEnv(inherited, "", "", "", "")[0] {
		t.Error("AquaEnv must not alias the inherited slice")
	}
}

func TestInstallArgs(t *testing.T) {
	if got := InstallArgs("/c/aqua.yaml"); !slices.Equal(got, []string{"-c", "/c/aqua.yaml", "install"}) {
		t.Errorf("InstallArgs = %v", got)
	}
}

func TestDerivedToken(t *testing.T) {
	cases := []struct {
		name      string
		vars      map[string]string
		ghOnPath  bool
		ghErr     error
		want      string
		wantGhRun bool
	}{
		{name: "AQUA_GITHUB_TOKEN set wins", vars: map[string]string{"AQUA_GITHUB_TOKEN": "x"}, ghOnPath: true},
		{name: "GITHUB_TOKEN set wins", vars: map[string]string{"GITHUB_TOKEN": "x"}, ghOnPath: true},
		{name: "gh on PATH", ghOnPath: true, want: "gho_abc", wantGhRun: true},
		{name: "gh unauthenticated", ghOnPath: true, ghErr: errors.New("exit 1"), wantGhRun: true},
		{name: "no gh at all"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &installFake{ghToken: "gho_abc", ghErr: tc.ghErr}
			path := map[string]string{}
			if tc.ghOnPath {
				path["gh"] = "/usr/bin/gh"
			}
			env := installTestEnv(tc.vars, path)
			if got := DerivedToken(context.Background(), fake, env); got != tc.want {
				t.Errorf("token = %q, want %q", got, tc.want)
			}
			if ran := len(fake.calls) > 0; ran != tc.wantGhRun {
				t.Errorf("gh ran = %v, want %v", ran, tc.wantGhRun)
			}
			if HasToken(env, tc.want) != (tc.want != "" || len(tc.vars) > 0) {
				t.Errorf("HasToken disagrees")
			}
		})
	}
}

func TestDefaultHTTPGet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "script") }))
	defer srv.Close()
	resp, err := DefaultHTTPGet(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if b, _ := io.ReadAll(resp.Body); string(b) != "script" {
		t.Fatalf("body = %q", b)
	}
	if _, err := DefaultHTTPGet(context.Background(), "://bad"); err == nil {
		t.Fatal("a malformed URL must fail")
	}
}

func TestStepString(t *testing.T) {
	for _, s := range Steps {
		if strings.HasPrefix(s.String(), "step(") {
			t.Errorf("step %d has no label", s)
		}
	}
	if Step(99).String() != "step(99)" {
		t.Error("unknown step label")
	}
}
