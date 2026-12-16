package eject

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/mattn/go-isatty"
)

// confirmOverwrite prompts on stderr before a destructive --force re-seed,
// listing the tasks whose current content will be lost. It fails closed
// (returns false) when stdin is not a terminal; callers pass --yes for
// non-interactive use. It is a package variable so tests can stub it.
var confirmOverwrite = func(tasks []string) bool {
	if !isTerminal() {
		return false
	}
	_, _ = fmt.Fprintln(os.Stderr, "The following task(s) will be overwritten and their current content lost:")
	for _, t := range tasks {
		_, _ = fmt.Fprintf(os.Stderr, "  - %s\n", t)
	}
	_, _ = fmt.Fprint(os.Stderr, "Proceed? [y/N]: ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	switch strings.TrimSpace(strings.ToLower(line)) {
	case "y", "yes":
		return true
	default:
		return false
	}
}

// isTerminal reports whether stdin is attached to an interactive terminal.
var isTerminal = func() bool {
	return isatty.IsTerminal(os.Stdin.Fd()) || isatty.IsCygwinTerminal(os.Stdin.Fd())
}
