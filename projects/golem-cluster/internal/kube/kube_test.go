package kube

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeClient runs script as kubectl.
func fakeClient(t *testing.T, script string) Client {
	t.Helper()
	path := filepath.Join(t.TempDir(), binary)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return Client{LookPath: func(string) (string, error) { return path, nil }}
}

func TestClient(t *testing.T) {
	ctx := context.Background()
	record := filepath.Join(t.TempDir(), "args")
	c := fakeClient(t, `echo "$@" >>'`+record+`'; echo " my-ctx "`)

	got, err := c.CurrentContext(ctx)
	if err != nil || got != "my-ctx" {
		t.Fatalf("CurrentContext() = %q, %v", got, err)
	}
	if err := c.UseContext(ctx, "other"); err != nil {
		t.Fatalf("UseContext() error = %v", err)
	}
	args, err := os.ReadFile(record)
	if err != nil || string(args) != "config current-context\nconfig use-context other\n" {
		t.Errorf("kubectl arguments = %q, %v", args, err)
	}
}

func TestClientFailures(t *testing.T) {
	tests := []struct {
		name   string
		client func(t *testing.T) Client
		want   []string
		is     error
	}{
		{
			name: "missing",
			client: func(*testing.T) Client {
				return Client{LookPath: func(string) (string, error) { return "", errors.New("not found") }}
			},
			want: []string{"kubectl is not installed", "gol tools install kubectl"},
			is:   ErrMissing,
		},
		{
			name:   "kubectl fails",
			client: func(t *testing.T) Client { return fakeClient(t, "echo 'no context exists' >&2; exit 1") },
			want:   []string{"kubectl config use-context x", "no context exists"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.client(t).UseContext(context.Background(), "x")
			assertErrorContains(t, err, tt.want)
			if tt.is != nil && !errors.Is(err, tt.is) {
				t.Errorf("error %v is not %v", err, tt.is)
			}
		})
	}
}

func assertErrorContains(t *testing.T, err error, want []string) {
	t.Helper()
	if err == nil {
		t.Fatal("error = nil")
	}
	for _, w := range want {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("error %q does not contain %q", err, w)
		}
	}
}

func TestNewUsesPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if _, err := New().CurrentContext(context.Background()); !errors.Is(err, ErrMissing) {
		t.Errorf("error = %v", err)
	}
}

type reader struct {
	current string
	err     error
}

func (r reader) CurrentContext(context.Context) (string, error) { return r.current, r.err }

func TestCheck(t *testing.T) {
	tests := []struct {
		name     string
		expected string
		reader   reader
		want     State
		remedy   string
		cause    bool
	}{
		{name: "aligned", expected: "c", reader: reader{current: "c"}, want: Aligned},
		{name: "drifted", expected: "c d", reader: reader{current: "e"}, want: Drifted,
			remedy: "run: gol cluster switch prod (or: kubectl config use-context 'c d')"},
		{name: "no expected context", reader: reader{err: errors.New("unused")}, want: NotApplicable},
		{name: "read error", expected: "c", reader: reader{err: ErrMissing}, want: Unknown, cause: true},
		{name: "empty current", expected: "c", want: Unknown, cause: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := Check(context.Background(), tt.reader, "prod", tt.expected)
			if a.State != tt.want || a.Remedy != tt.remedy || (a.Cause != nil) != tt.cause {
				t.Errorf("Check() = %+v", a)
			}
		})
	}
}

func TestStateString(t *testing.T) {
	tests := map[State]string{
		Aligned: "aligned", Drifted: "drifted", Unknown: "unknown",
		NotApplicable: "not-applicable", State(99): "unknown",
	}
	for state, want := range tests {
		if got := state.String(); got != want {
			t.Errorf("State(%d) = %q, want %q", state, got, want)
		}
	}
}

func TestArg(t *testing.T) {
	tests := map[string]string{
		"prod":          "prod",
		"a@b.c:d/e=f+g": "a@b.c:d/e=f+g",
		"has space":     "'has space'",
		"it's":          `'it'\''s'`,
		"-x":            "-- -x",
		"-x y":          "-- '-x y'",
	}
	for in, want := range tests {
		if got := Arg(in); got != want {
			t.Errorf("Arg(%q) = %q, want %q", in, got, want)
		}
	}
}
