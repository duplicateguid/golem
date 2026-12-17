package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/palette"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name    string
		out     func(dir string) string
		wantErr bool
	}{
		{name: "writes the copy", out: func(dir string) string { return filepath.Join(dir, "palette_gen.go") }},
		{name: "missing directory", out: func(dir string) string { return filepath.Join(dir, "no", "p.go") }, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := tc.out(t.TempDir())
			err := run(out)
			if (err != nil) != tc.wantErr {
				t.Fatalf("run() error = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			got, err := os.ReadFile(out)
			if err != nil || !bytes.Equal(got, palette.Generate()) {
				t.Errorf("written copy differs from the generator: %v", err)
			}
		})
	}
}

func TestMainExitsOnFailure(t *testing.T) {
	oldArgs, oldFlags, oldExit := os.Args, flag.CommandLine, exitFn
	t.Cleanup(func() { os.Args, flag.CommandLine, exitFn = oldArgs, oldFlags, oldExit })
	code := 0
	exitFn = func(c int) { code = c }
	os.Args = []string{"gen", "-out", filepath.Join(t.TempDir(), "no", "p.go")}
	flag.CommandLine = flag.NewFlagSet("gen", flag.ContinueOnError)

	main()

	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
}
