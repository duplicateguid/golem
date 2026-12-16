package cmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"charm.land/huh/v2"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/config"
	"github.com/duplicateguid/golem/projects/golem-cluster/internal/ident"
)

const (
	stagingName    = "staging"
	prodName       = "prod"
	otherCtx       = "other"
	cmdAdd         = "add"
	cmdDelete      = "delete"
	cmdShow        = "show"
	cmdStatus      = "status"
	cmdSwitch      = "switch"
	caseNoContext  = "no kube context"
	errParseYAML   = "parse yaml"
	errNotDefined  = "not defined"
	errNoActive    = "no active cluster"
	errNoContext   = "no kube-context"
	stagingCtx     = "staging-ctx"
	testReg        = "registry.example.com"
	brokenConfig   = "a: ["
	errNotAMapping = "expected a mapping"
	baseConfig     = `# keep me
active-cluster: staging
clusters:
  staging:
    kube-context: staging-ctx
    registries:
      - registry.example.com
  prod:
    kube-context: prod-ctx
    s3:
      bucket: data
      region: eu-west-1
      access-key: AKIAEXAMPLE
      secret-key: s3cr3t
  bare:
    registries: []
`
)

type fakeKube struct {
	current    string
	currentErr error
	useErr     error
	used       []string
	onUse      func()
}

func (f *fakeKube) CurrentContext(context.Context) (string, error) { return f.current, f.currentErr }

func (f *fakeKube) UseContext(_ context.Context, name string) error {
	if f.onUse != nil {
		f.onUse()
	}
	f.used = append(f.used, name)
	return f.useErr
}

type fixture struct {
	app  *app
	kube *fakeKube
	path string
	env  map[string]string
}

// newFixture is a non-interactive app over a temp config directory holding
// content; "" leaves the directory without a config file.
func newFixture(t *testing.T, content string) *fixture {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, config.FileName)
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fx := &fixture{kube: &fakeKube{current: stagingCtx}, path: path, env: map[string]string{ident.EnvConfigDir: dir}}
	fx.app = &app{
		getenv:    func(k string) string { return fx.env[k] },
		kube:      fx.kube,
		stdinTTY:  func() bool { return false },
		stdoutTTY: func() bool { return false },
		runForm:   func(context.Context, *huh.Form) error { return errors.New("unexpected prompt") },
	}
	return fx
}

// interactive makes the fixture prompt, answering with lines one at a time so
// a form's scanner cannot read ahead into the next form's input.
func (fx *fixture) interactive(t *testing.T, lines ...string) {
	t.Helper()
	pr, pw := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = pw.Close() }()
		for _, line := range lines {
			if _, err := pw.Write([]byte(line + "\n")); err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = pr.Close()
		<-done
	})
	fx.app.stdinTTY = func() bool { return true }
	fx.app.stdoutTTY = func() bool { return true }
	fx.env["NO_COLOR"] = "1"
	fx.app.runForm = func(ctx context.Context, f *huh.Form) error {
		return f.WithAccessible(true).WithInput(pr).WithOutput(io.Discard).RunWithContext(ctx)
	}
}

func (fx *fixture) run(args ...string) (string, string, error) {
	root := newRootCmd(fx.app)
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), errOut.String(), err
}

func (fx *fixture) config(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(fx.path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
