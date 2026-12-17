// Command gen writes the plugin manager's copy of the palette. Run it from the
// core module's directory.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/duplicateguid/golem/projects/golem/internal/palette"
)

const defaultOut = "../golem-plugin-manager/palette_gen.go"

var exitFn = os.Exit

func main() {
	out := flag.String("out", defaultOut, "file to write")
	flag.Parse()
	if err := run(*out); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		exitFn(1)
	}
}

func run(out string) error {
	if err := os.WriteFile(out, palette.Generate(), 0o644); err != nil {
		return fmt.Errorf("writing the palette copy: %w", err)
	}
	return nil
}
