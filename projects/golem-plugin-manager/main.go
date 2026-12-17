package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"
)

const (
	exitOK     = 0
	exitFailed = 1

	flagPlain = "--plain"
	flagTab   = "--tab"

	fmtError = "Error: %v\n"

	textUsage = `Usage: gol plugin-manager [--plain] [--tab installed|available|updates|repos]

Opens the plugin screen. When stdout is not a terminal, TERM is "dumb" or
--plain is given, prints the plugins and repos as plain tables instead.
--tab prints only that section, as plain text.
`
)

var errBadTab = errors.New("--tab takes installed, available, updates or repos")

// options are the flags of the plugin manager.
type options struct {
	plain, help bool
	tabs        []tabID // the sections of --tab, none without it
}

// parseOptions reads the plugin manager's flags. Golem hands a plugin its
// whole command line, its own global flags included, so what is not a flag of
// the plugin manager is left alone.
func parseOptions(args []string) (options, error) {
	var o options
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		switch name {
		case flagPlain:
			o.plain = true
		case "-h", "--help":
			o.help = true
		case flagTab:
			if !joined && i+1 < len(args) {
				i++
				value = args[i]
			}
			tab, ok := tabNamed(value)
			if !ok {
				return o, errBadTab
			}
			o.tabs = []tabID{tab}
		}
	}
	return o, nil
}

// tabNamed is the tab called name, in lower case.
func tabNamed(name string) (tabID, bool) {
	for id, known := range tabNames {
		if name == strings.ToLower(known) {
			return tabID(id), true
		}
	}
	return 0, false
}

// host is what the plugin manager runs in.
type host struct {
	out, errOut io.Writer
	lookup      func(string) (string, bool)
	terminal    bool // stdout is a terminal
	screen      func() error
}

// plainWanted reports whether to print instead of opening the screen.
func (h host) plainWanted(o options) bool {
	termName, _ := h.lookup("TERM")
	return o.plain || len(o.tabs) > 0 || !h.terminal || termName == "dumb"
}

// run is the plugin manager; it returns the exit code.
func run(args []string, h host) int {
	o, err := parseOptions(args)
	switch {
	case err != nil:
		_, _ = fmt.Fprintf(h.errOut, fmtError, err)
		return exitFailed
	case o.help:
		_, _ = io.WriteString(h.out, textUsage)
		return exitOK
	case h.plainWanted(o):
		tabs := o.tabs
		if len(tabs) == 0 {
			tabs = []tabID{tabInstalled, tabUpdates, tabAvailable, tabRepos}
		}
		return printPlain(h.out, h.errOut, tabs)
	}
	if err := h.screen(); err != nil {
		_, _ = fmt.Fprintf(h.errOut, fmtError, err)
		return exitFailed
	}
	return exitOK
}

// runScreen runs the interactive screen until the user quits.
func runScreen(opts ...tea.ProgramOption) error {
	final, err := tea.NewProgram(newModel(), opts...).Run()
	if err != nil {
		return err
	}
	if m, ok := final.(model); ok {
		return m.err
	}
	return nil
}

func main() {
	os.Exit(run(os.Args[1:], host{
		out: os.Stdout, errOut: os.Stderr, lookup: os.LookupEnv,
		terminal: term.IsTerminal(os.Stdout.Fd()),
		screen:   func() error { return runScreen() },
	}))
}
