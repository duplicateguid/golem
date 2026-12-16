package profile

import "testing"

func TestQuote(t *testing.T) {
	cases := []struct {
		in, posix, fish string
	}{
		{in: "/plain/path", posix: "/plain/path", fish: "/plain/path"},
		{in: "/with space", posix: "'/with space'", fish: "'/with space'"},
		{in: "/it's", posix: `'/it'\''s'`, fish: `'/it\'s'`},
		{in: `/back\slash`, posix: `'/back\slash'`, fish: `'/back\\slash'`},
	}
	for _, tc := range cases {
		if got := Quote(false, tc.in); got != tc.posix {
			t.Errorf("posix %q = %q, want %q", tc.in, got, tc.posix)
		}
		if got := Quote(true, tc.in); got != tc.fish {
			t.Errorf("fish %q = %q, want %q", tc.in, got, tc.fish)
		}
	}
}

func TestShellFromEnv(t *testing.T) {
	cases := map[string]struct {
		want Shell
		ok   bool
	}{
		"/bin/bash": {Bash, true}, "/usr/bin/zsh": {Zsh, true}, "/usr/local/bin/fish": {Fish, true}, "/bin/tcsh": {0, false}, "": {0, false},
	}
	for in, tc := range cases {
		got, ok := ShellFromEnv(in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("ShellFromEnv(%q) = %v, %v", in, got, ok)
		}
	}
}

func TestShellFiles(t *testing.T) {
	cases := []struct {
		shell   Shell
		name    string
		primary string
	}{
		{Bash, "bash", "/h/.bashrc"},
		{Zsh, "zsh", "/h/.zshrc"},
		{Fish, "fish", "/h/.config/fish/config.fish"},
		{Shell(9), "shell(9)", ""},
	}
	for _, tc := range cases {
		if got := tc.shell.String(); got != tc.name {
			t.Errorf("String = %q, want %q", got, tc.name)
		}
		if got := tc.shell.ProfilePath("/h"); got != tc.primary {
			t.Errorf("%s ProfilePath = %q, want %q", tc.name, got, tc.primary)
		}
	}
}

func TestLines(t *testing.T) {
	cases := []struct {
		fish       bool
		path, expo string
	}{
		{false, `export PATH='/a b':"$PATH"`, "export NAME='/a b'"},
		{true, "set -gx PATH '/a b' $PATH", "set -gx NAME '/a b'"},
	}
	for _, tc := range cases {
		if got := PathLine(tc.fish, "/a b"); got != tc.path {
			t.Errorf("PathLine = %q, want %q", got, tc.path)
		}
		if got := ExportLine(tc.fish, "NAME", "/a b"); got != tc.expo {
			t.Errorf("ExportLine = %q, want %q", got, tc.expo)
		}
	}
}
