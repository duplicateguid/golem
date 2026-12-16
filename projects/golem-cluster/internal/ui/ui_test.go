package ui

import (
	"strings"
	"testing"
)

func TestStyler(t *testing.T) {
	const text = "hello"
	tests := []struct {
		name     string
		env      map[string]string
		terminal bool
		color    bool
	}{
		{name: "terminal", terminal: true, color: true},
		{name: "pipe"},
		{name: "no color", terminal: true, env: map[string]string{"NO_COLOR": "1"}},
		{name: "dumb", terminal: true, env: map[string]string{"TERM": "dumb"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := NewStyler(func(k string) string { return tt.env[k] }, tt.terminal)
			for _, got := range []string{s.Title(text), s.OK(text), s.Warn(text), s.Muted(text)} {
				if !strings.Contains(got, text) || (got != text) != tt.color {
					t.Errorf("rendered %q, color %v", got, tt.color)
				}
			}
			if s.FormTheme().Theme(true) == nil {
				t.Error("FormTheme() is empty")
			}
		})
	}
}
