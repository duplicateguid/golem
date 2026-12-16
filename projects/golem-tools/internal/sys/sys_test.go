package sys

import (
	"bytes"
	"context"
	"os"
	"testing"
)

func TestIsCI(t *testing.T) {
	cases := map[string]bool{"": false, "0": false, "false": false, "No": false, " off ": false, "true": true, "1": true, "yes": true}
	for v, want := range cases {
		e := Env{Getenv: func(string) string { return v }}
		if got := e.IsCI(); got != want {
			t.Errorf("IsCI(CI=%q) = %v, want %v", v, got, want)
		}
	}
}

func TestExecRunnerAndOSEnv(t *testing.T) {
	env := OSEnv()
	if env.Getenv == nil || env.Environ == nil || env.LookPath == nil || env.HomeDir == nil {
		t.Fatal("OSEnv left a function nil")
	}
	// The test binary itself is the one executable guaranteed to exist.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	err = ExecRunner{}.Run(context.Background(), Command{Name: self, Args: []string{"-test.run=^$"}, Stdout: &out, Stderr: &out})
	if err != nil {
		t.Fatalf("ExecRunner: %v\n%s", err, out.String())
	}
	if IsTerminal(os.Stdin) && IsTerminal(os.Stdout) {
		t.Log("running on a terminal")
	}
}
