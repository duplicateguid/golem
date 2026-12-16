package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"
)

func main() {
	m := newModel()
	p := tea.NewProgram(m)
	finalModel, err := p.Run()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	if fm, ok := finalModel.(model); ok && fm.err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Error: %v\n", fm.err)
		os.Exit(1)
	}
}
