package ui

import (
	"strings"
	"testing"
)

type uiStylerCase struct {
	name     string
	env      map[string]string
	terminal bool
	color    bool
}

func TestStyler(t *testing.T) {
	cases := []uiStylerCase{
		{name: "terminal", terminal: true, color: true},
		{name: "NO_COLOR", env: map[string]string{"NO_COLOR": "1"}, terminal: true},
		{name: "dumb terminal", env: map[string]string{"TERM": "dumb"}, terminal: true},
		{name: "pipe"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runUiStylerCase(t, tc) })
	}
}

func runUiStylerCase(t *testing.T, tc uiStylerCase) {
	t.Helper()
	s := NewStyler(func(k string) string { return tc.env[k] }, tc.terminal)
	if s.Color() != tc.color {
		t.Fatalf("Color = %v, want %v", s.Color(), tc.color)
	}
	for _, render := range []func(string) string{s.Title, s.Bold, s.OK, s.Warn, s.Err, s.Muted, s.Info} {
		out := render("hello")
		if !strings.Contains(out, "hello") {
			t.Fatalf("rendered %q lost its text", out)
		}
		if !tc.color && out != "hello" {
			t.Fatalf("plain mode rendered %q", out)
		}
	}
	if s.FormTheme().Theme(true) == nil {
		t.Fatal("FormTheme returned no styles")
	}
}
