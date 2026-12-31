package live

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestLocate(t *testing.T) {
	tests := []struct {
		name      string
		output    string
		file      string
		line, col int
		message   string
	}{
		{"go build", "# app\n./main.go:7:2: undefined: foo\n./main.go:9:2: undefined: bar", "./main.go", 7, 2, "undefined: foo"},
		{"go vet", "# app\nvet: ./main.go:7:2: undefined: foo", "./main.go", 7, 2, "undefined: foo"},
		{"go test", "--- FAIL: TestA (0.00s)\n    a_test.go:12: got 1, want 2\nFAIL", "a_test.go", 12, 0, "got 1, want 2"},
		{"tsc", "src/App.tsx(4,9): error TS2322: Type 'string'", "src/App.tsx", 4, 9, "TS2322: Type 'string'"},
		{"tsc pretty", "src/App.tsx:4:9 - error TS2322: Type 'string'", "src/App.tsx", 4, 9, "TS2322: Type 'string'"},
		{"maven", "[INFO] x\n[ERROR] /app/src/A.java:[14,7] cannot find symbol", "/app/src/A.java", 14, 7, "cannot find symbol"},
		{"javac", "src/A.java:14: error: ';' expected", "src/A.java", 14, 0, "';' expected"},
		{"dotnet", "/src/P.cs(3,5): warning CS1: w\n/src/P.cs(4,5): error CS0103: no name [/src/P.csproj]", "/src/P.cs", 4, 5, "CS0103: no name [/src/P.csproj]"},
		{"pytest", "    def test_a():\n>       assert 1 == 2\nE       assert 1 == 2\n\ntests/test_a.py:5: AssertionError", "tests/test_a.py", 5, 0, "assert 1 == 2"},
		{"python", "Traceback (most recent call last):\n  File \"a.py\", line 1, in <module>\n  File \"b.py\", line 9, in f\nValueError: bad", "b.py", 9, 0, "ValueError: bad"},
		{"helm", "Error: execution error at x\nError: template: app/templates/d.yaml:14:7: executing \"d\" at <.x>: nil pointer", "app/templates/d.yaml", 14, 7, "executing \"d\" at <.x>: nil pointer"},
		{"dockerfile", "ERROR: failed to solve: nope\nDockerfile:5\n----", "Dockerfile", 5, 0, "ERROR: failed to solve: nope"},
		{"blood", "[check] rejected type_mismatch: expected `u64`, found `str` (app.main) at main.blood:4:18 (expr 1)\n --> main.blood:4:18\n  |\n4 |     let x: u64 = \"no\"\n[load] rejected unbound_name: foo (main.blood) at main.blood:9:1\n --> main.blood:9:1", "main.blood", 4, 18, "type_mismatch: expected `u64`, found `str` (app.main)"},
		{"blood in a member", "refused app.f: [check] rejected untyped_literal: no type (app.f) at app/main.blood:6:12 (expr 2)\n --> app/main.blood:6:12", "app/main.blood", 6, 12, "untyped_literal: no type (app.f)"},
		{"blood without a heading", "something is wrong\n --> lib.blood:2:1", "lib.blood", 2, 1, "something is wrong"},
		{"blood with nothing above", " --> lib.blood:2:1\n[x] rejected other: thing", "lib.blood", 2, 1, ""},
		{"blood lint", "ok: check\nmain.blood:4:5: warning lint[unused_local] (app.main): local binding `unused` is never read | fix: remove it\nmain.blood:5:5: warning lint[unused_local] (app.main): other", "main.blood", 4, 5, "lint[unused_local] (app.main): local binding `unused` is never read | fix: remove it"},
		{"warnings do not count", "a.go:1:1: warning: old\na.go:2:1: undefined: x", "a.go", 2, 1, "undefined: x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, ok := locate(strings.Split(tt.output, "\n"))
			if !ok {
				t.Fatal("no place found")
			}
			if f.file != tt.file || f.line != tt.line || f.col != tt.col || f.message != tt.message {
				t.Errorf("got %s:%d:%d %q, want %s:%d:%d %q", f.file, f.line, f.col, f.message, tt.file, tt.line, tt.col, tt.message)
			}
		})
	}
}

func TestLastError(t *testing.T) {
	tests := []struct{ name, output, want string }{
		{"the error line", "ok\nError: no space left\nbye", "Error: no space left"},
		{"exit codes say nothing", "npm ERR! missing script: build\nERROR: process did not complete successfully: exit code: 1", "npm ERR! missing script: build"},
		{"the end of the output", "one\ntwo\n\nthree\nfour", "two\nthree\nfour"},
		{"nothing", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := lastError(strings.Split(tt.output, "\n")); got != tt.want {
				t.Errorf("lastError() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDescribe(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	src := filepath.Join(dir, "images", "web", "src", "app.ts")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("one\ntwo\nthree\nfour\nfive\nsix\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name     string
		err      error
		output   string
		wantFile string
		want     []string
		notWant  []string
	}{
		{
			name: "a path in the build container", err: exitError(t),
			output:   "#12 3.4 /app/src/app.ts(4,2): error TS1: wrong",
			wantFile: filepath.Join("images", "web", "src", "app.ts"),
			want:     []string{"▸ 4 │ four", "2 │ two", "6 │ six", "│  ^", "TS1: wrong"},
			notWant:  []string{"one"},
		},
		{
			name: "a file that is not here", err: exitError(t),
			output: "lib/gone.ts(4,2): error TS1: wrong", wantFile: "lib/gone.ts",
			want: []string{"TS1: wrong"}, notWant: []string{"▸"},
		},
		{
			name: "a message of gol is shown whole", err: errors.New("no such chart\n\nrun gol build charts first"),
			output: "a.go:1:1: unrelated", want: []string{"no such chart", "run gol build charts first"}, notWant: []string{"unrelated"},
		},
		{
			name: "a huge line is cut", err: exitError(t), output: strings.Repeat("x", 100_000), want: []string{"xxx", "…"},
		},
		{
			name: "no output", err: exitError(t), want: []string{"exit status 1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, _ := start(t, Options{Title: "gol build"})
			_ = Step("Images", func() error {
				return Do(ItemPlan{Name: "web", Dir: filepath.Join(dir, "images", "web")}, func() error {
					w := CommandOutput("")
					_, _ = w.Write([]byte(tt.output))
					_ = w.Close()
					return tt.err
				})
			})
			f := tr.describe(tr.failedNodes()[0])
			if f.file != tt.wantFile {
				t.Errorf("file = %q, want %q", f.file, tt.wantFile)
			}
			card := ansi.Strip(f.card(newTheme(true), 80))
			for _, want := range tt.want {
				if !strings.Contains(card, want) {
					t.Errorf("card lacks %q:\n%s", want, card)
				}
			}
			for _, not := range tt.notWant {
				if strings.Contains(card, not) {
					t.Errorf("card has %q:\n%s", not, card)
				}
			}
			lines := strings.Split(strings.TrimSpace(card), "\n")
			if len(lines) > maxMessage+10 {
				t.Errorf("card has %d lines", len(lines))
			}
			for _, l := range lines {
				if ansi.StringWidth(l) != ansi.StringWidth(lines[0]) {
					t.Errorf("the box is not straight:\n%s", card)
					break
				}
			}
		})
	}
}
