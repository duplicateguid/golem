package updater

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// testCompletion is a minimal stand-in for cobra's bash V2 completion output.
const testCompletion = completionHeader + " gol -*- shell-script -*-\n__gol_debug() { :; }\n"

// nagOutput mimics the styled preflight nag that leaked into the completion
// file.
const nagOutput = "\x1b[38;2;224;175;104m⚠  workspace is outdated. Run `gol update workspace` to migrate.\x1b[0m\n"

func TestIsValidCompletion(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		want bool
	}{
		{"cobra header", []byte(testCompletion), true},
		{"empty", nil, false},
		{"ansi nag", []byte(nagOutput), false},
		{"nag before header", []byte(nagOutput + testCompletion), false},
		{"header then nag", []byte(testCompletion + nagOutput), false},
		{"other comment", []byte("# completion\n"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isValidCompletion(tt.in); got != tt.want {
				t.Errorf("isValidCompletion(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestRegenerateCompletion_OutputValidation(t *testing.T) {
	const existing = "# previous good completion\n"
	tests := []struct {
		name string
		out  string
		want string
	}{
		{"valid stdout written verbatim", testCompletion, testCompletion},
		{"nag output leaves file untouched", nagOutput, existing},
		{"empty output leaves file untouched", "", existing},
		{"header followed by nag leaves file untouched", testCompletion + nagOutput, existing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resetConfig(t)
			dest := filepath.Join(t.TempDir(), "gol.bash")
			if err := os.WriteFile(dest, []byte(existing), 0644); err != nil {
				t.Fatal(err)
			}
			viper.Set("completion-file", dest)
			stubRunCompletionCommand(t, []byte(tt.out), nil)

			regenerateCompletion()

			data, err := os.ReadFile(dest)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tt.want {
				t.Errorf("content = %q, want %q", data, tt.want)
			}
			if bytes.ContainsAny(data, "\x1b`") {
				t.Errorf("completion file contains ANSI escape or backtick: %q", data)
			}
		})
	}
}

func TestWriteFileAtomic(t *testing.T) {
	tests := []struct {
		name    string
		sub     string // dest directory relative to temp dir
		mkdir   bool
		wantErr bool
	}{
		{"success", "", true, false},
		{"missing directory", "missing", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, tt.sub)
			if tt.mkdir {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			dest := filepath.Join(dir, "gol.bash")

			err := writeFileAtomic(dest, []byte("data"), 0o644)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr {
				assertWrittenWithPerm(t, dest, []byte("data"), 0o644)
			}
			assertNoTempFiles(t, root, dir)
		})
	}
}

func assertWrittenWithPerm(t *testing.T, dest string, want []byte, perm os.FileMode) {
	t.Helper()
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("content = %q, err = %v", got, err)
	}
	if fi, serr := os.Stat(dest); serr != nil || fi.Mode().Perm() != perm {
		t.Errorf("perm = %v, err = %v", fi, serr)
	}
}

type fakeTempFile struct {
	failAt string
	closed int
}

func (f *fakeTempFile) step(name string) error {
	if f.failAt == name {
		return errors.New(name + " failed")
	}
	return nil
}

func (f *fakeTempFile) Write(p []byte) (int, error) { return len(p), f.step("write") }
func (f *fakeTempFile) Sync() error                 { return f.step("sync") }
func (f *fakeTempFile) Chmod(os.FileMode) error     { return f.step("chmod") }
func (f *fakeTempFile) Close() error                { f.closed++; return f.step("close") }

func TestFinishTempFile(t *testing.T) {
	tests := []struct {
		name    string
		failAt  string
		wantErr bool
	}{
		{"success", "", false},
		{"write error", "write", true},
		{"sync error", "sync", true},
		{"chmod error", "chmod", true},
		{"close error", "close", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeTempFile{failAt: tt.failAt}
			err := finishTempFile(f, []byte("data"), 0o644)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if f.closed != 1 {
				t.Errorf("Close called %d times, want 1", f.closed)
			}
		})
	}
}

func TestWriteFileAtomic_RenameFailureCleansUp(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "gol.bash")
	// A non-empty directory at dest makes the rename fail.
	if err := os.MkdirAll(filepath.Join(dest, "child"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(dest, []byte("data"), 0o644); err == nil {
		t.Fatal("expected rename error")
	}
	assertNoTempFiles(t, dir)
}

func assertNoTempFiles(t *testing.T, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		matches, err := filepath.Glob(filepath.Join(d, ".gol.completion-*"))
		if err != nil {
			t.Fatal(err)
		}
		if len(matches) != 0 {
			t.Errorf("leftover temp files in %s: %v", d, matches)
		}
	}
}

func TestDefaultRunCompletionCommand_StdoutOnlyFromTempDir(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("requires /bin/sh")
	}
	out, err := defaultRunCompletionCommand("sh", "-c", "echo out; echo err >&2; pwd")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 2 || lines[0] != "out" {
		t.Fatalf("expected stdout lines [out <pwd>], got %q", out)
	}
	if strings.Contains(string(out), "err") {
		t.Errorf("stderr leaked into stdout: %q", out)
	}
	gotDir, err := filepath.EvalSymlinks(lines[1])
	if err != nil {
		t.Fatal(err)
	}
	wantDir, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if gotDir != wantDir {
		t.Errorf("cwd = %q, want %q", gotDir, wantDir)
	}
}

func TestDefaultRunCompletionCommand_Error(t *testing.T) {
	if _, err := os.Stat("/bin/sh"); err != nil {
		t.Skip("requires /bin/sh")
	}
	if _, err := defaultRunCompletionCommand("sh", "-c", "exit 3"); err == nil {
		t.Error("expected error for non-zero exit")
	}
}

func TestWriteFileAtomic_FinishError(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "gol.completion")
	if err := os.WriteFile(dest, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	orig := finishTempFileFn
	t.Cleanup(func() { finishTempFileFn = orig })
	want := errors.New("finish failed")
	finishTempFileFn = func(f tempFile, _ []byte, _ os.FileMode) error {
		_ = f.Close()
		return want
	}

	if err := writeFileAtomic(dest, []byte("new"), 0644); !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
	assertNoTempFiles(t, dir)
	if got, _ := os.ReadFile(dest); string(got) != "old" {
		t.Errorf("dest = %q, want unchanged", got)
	}
}

func TestWriteFileAtomic_Symlinks(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(t *testing.T, dir, other string) (dest, target string)
		wantLink   bool
		wantTarget bool
	}{
		{"regular file", func(t *testing.T, dir, _ string) (string, string) {
			d := filepath.Join(dir, "c")
			mustWrite(t, d, "old")
			return d, d
		}, false, true},
		{"absent", func(_ *testing.T, dir, _ string) (string, string) {
			d := filepath.Join(dir, "c")
			return d, d
		}, false, true},
		{"symlink to file elsewhere", func(t *testing.T, dir, other string) (string, string) {
			tgt := filepath.Join(other, "real")
			mustWrite(t, tgt, "old")
			d := filepath.Join(dir, "c")
			if err := os.Symlink(tgt, d); err != nil {
				t.Fatal(err)
			}
			return d, tgt
		}, true, true},
		{"dangling absolute symlink", func(t *testing.T, dir, other string) (string, string) {
			tgt := filepath.Join(other, "missing")
			d := filepath.Join(dir, "c")
			if err := os.Symlink(tgt, d); err != nil {
				t.Fatal(err)
			}
			return d, tgt
		}, true, true},
		{"dangling relative symlink", func(t *testing.T, dir, _ string) (string, string) {
			d := filepath.Join(dir, "c")
			if err := os.Symlink("missing", d); err != nil {
				t.Fatal(err)
			}
			return d, filepath.Join(dir, "missing")
		}, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, other := t.TempDir(), t.TempDir()
			dest, target := tt.setup(t, dir, other)
			if err := writeFileAtomic(dest, []byte("new"), 0644); err != nil {
				t.Fatal(err)
			}
			fi, err := os.Lstat(dest)
			if err != nil {
				t.Fatal(err)
			}
			if isLink := fi.Mode()&os.ModeSymlink != 0; isLink != tt.wantLink {
				t.Errorf("dest is symlink = %v, want %v", isLink, tt.wantLink)
			}
			if got, _ := os.ReadFile(target); string(got) != "new" {
				t.Errorf("target content = %q", got)
			}
			assertNoTempFiles(t, dir, other)
		})
	}
}

func TestResolveDest_Error(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "f"), "x")
	if _, err := resolveDest(filepath.Join(dir, "f", "child")); err == nil {
		t.Fatal("expected error for non-directory parent")
	}
	if err := writeFileAtomic(filepath.Join(dir, "f", "child"), []byte("x"), 0644); err == nil {
		t.Fatal("expected error")
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestWriteFileAtomic_DanglingChain(t *testing.T) {
	tests := []struct {
		name     string
		absolute bool
	}{
		{"relative targets", false},
		{"absolute targets", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, other := t.TempDir(), t.TempDir()
			dest := filepath.Join(dir, "completion-file")
			relay := filepath.Join(dir, "relay")
			actual := filepath.Join(other, "actual.bash")
			toRelay, toActual := "relay", actual
			if tt.absolute {
				toRelay = relay
			} else if rel, err := filepath.Rel(dir, actual); err == nil {
				toActual = rel
			}
			if err := os.Symlink(toRelay, dest); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(toActual, relay); err != nil {
				t.Fatal(err)
			}
			if err := writeFileAtomic(dest, []byte("new"), 0644); err != nil {
				t.Fatal(err)
			}
			for _, l := range []string{dest, relay} {
				fi, err := os.Lstat(l)
				if err != nil {
					t.Fatal(err)
				}
				if fi.Mode()&os.ModeSymlink == 0 {
					t.Errorf("%s is no longer a symlink", l)
				}
			}
			if got, _ := os.ReadFile(actual); string(got) != "new" {
				t.Errorf("actual content = %q", got)
			}
			assertNoTempFiles(t, dir, other)
		})
	}
}

// TestWriteFileAtomic_DanglingDotDotUnderSymlinkedDir guards against resolving
// ".." in a relative link target lexically: the kernel applies it to the real
// directory, so a lexical join would write to (and clobber) the wrong file.
func TestWriteFileAtomic_DanglingDotDotUnderSymlinkedDir(t *testing.T) {
	tests := []struct {
		name   string
		target string // completion link target, relative to the real golem dir
		want   string // intended file, relative to root
		decoy  string // lexically-joined file, relative to root
	}{
		{"dotdot from symlinked parent dir", "../actual.bash", "dotfiles/actual.bash", "actual.bash"},
		{"dotdot after symlinked target component", "sub/../actual.bash", "elsewhere/actual.bash", "dotfiles/golem/actual.bash"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			realDir := filepath.Join(root, "dotfiles", "golem")
			for _, d := range []string{realDir, filepath.Join(root, "elsewhere", "deep")} {
				if err := os.MkdirAll(d, 0755); err != nil {
					t.Fatal(err)
				}
			}
			links := [][2]string{
				{realDir, filepath.Join(root, ".golem")},
				{filepath.Join(root, "elsewhere", "deep"), filepath.Join(realDir, "sub")},
				{tt.target, filepath.Join(realDir, "gol.completion")},
			}
			for _, l := range links {
				if err := os.Symlink(l[0], l[1]); err != nil {
					t.Fatal(err)
				}
			}
			decoy := filepath.Join(root, tt.decoy)
			mustWrite(t, decoy, "decoy")
			dest := filepath.Join(root, ".golem", "gol.completion")

			if err := writeFileAtomic(dest, []byte("new"), 0644); err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(filepath.Join(root, tt.want)); string(got) != "new" {
				t.Errorf("intended target content = %q, want %q", got, "new")
			}
			if got, _ := os.ReadFile(decoy); string(got) != "decoy" {
				t.Errorf("decoy content = %q, want it untouched", got)
			}
			if got, _ := os.ReadFile(dest); string(got) != "new" {
				t.Errorf("completion via link = %q, want %q", got, "new")
			}
			for _, l := range links {
				if fi, err := os.Lstat(l[1]); err != nil || fi.Mode()&os.ModeSymlink == 0 {
					t.Errorf("%s is no longer a symlink (err=%v)", l[1], err)
				}
			}
		})
	}
}

func TestWriteFileAtomic_SymlinkLoops(t *testing.T) {
	tests := []struct {
		name  string
		links int
		dangl bool
	}{
		{"two-link loop", 2, false},
		{"over-long dangling chain", maxSymlinkHops + 5, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			name := func(i int) string { return filepath.Join(dir, "l"+strconv.Itoa(i)) }
			for i := 0; i < tt.links; i++ {
				next := name((i + 1) % tt.links)
				if tt.dangl && i == tt.links-1 {
					next = name(tt.links)
				}
				if err := os.Symlink(next, name(i)); err != nil {
					t.Fatal(err)
				}
			}
			if err := writeFileAtomic(name(0), []byte("new"), 0644); err == nil {
				t.Fatal("expected error")
			}
			assertNoTempFiles(t, dir)
		})
	}
}

func TestFollowDanglingChain_Hops(t *testing.T) {
	dir := t.TempDir()
	loop := filepath.Join(dir, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	if _, err := followDanglingChain(loop); err == nil {
		t.Fatal("expected hop-limit error")
	}
}
