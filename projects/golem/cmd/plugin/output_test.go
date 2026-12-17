package plugin

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdutil"
	pluginpkg "github.com/duplicateguid/golem/projects/golem/internal/plugin"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
)

var errTest = errors.New("boom")

// exitCodeOf is the code err exits gol with, as cmd/root.go maps it.
func exitCodeOf(err error) int {
	var exit *cmdutil.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit):
		return exit.Code
	default:
		return cmdutil.ExitFailure
	}
}

func TestErrorCode(t *testing.T) {
	wrapped := func(err error) error { return fmt.Errorf("context: %w", err) }
	tests := []struct {
		name string
		err  error
		want string
		exit int
	}{
		{name: "coded", err: wrapped(withCode(codeInvalidRepo, errTest)), want: codeInvalidRepo, exit: 1},
		{name: "required", err: pluginpkg.RefuseRequired(semverPlugin, "removed"), want: "required-plugin", exit: 1},
		{name: "asset", err: wrapped(pluginpkg.ErrAssetChanged), want: codeAssetChanged, exit: cmdutil.ExitIntegrity},
		{name: "checksum", err: wrapped(pluginpkg.ErrChecksumMismatch), want: codeChecksumMismatch,
			exit: cmdutil.ExitIntegrity},
		{name: "download", err: wrapped(pluginpkg.ErrDownloadFailed), want: codeDownloadFailed, exit: 1},
		{name: "platform", err: wrapped(pluginpkg.ErrIncompatiblePlatform), want: codeIncompatiblePlatform, exit: 1},
		{name: "not installed", err: wrapped(pluginpkg.ErrNotInstalled), want: codeNotInstalled, exit: 1},
		{name: "unknown", err: wrapped(index.ErrUnknownPlugin), want: "unknown-plugin", exit: 1},
		{name: "ambiguous", err: wrapped(index.ErrAmbiguousPlugin), want: "ambiguous-plugin", exit: 1},
		{name: "other", err: errTest, want: codeInternal, exit: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.err == nil {
				t.Fatal("no error to classify")
			}
			if got := errorCode(tt.err); got != tt.want {
				t.Errorf("errorCode() = %q, want %q", got, tt.want)
			}
			if got := exitCodeOf(exitAs(exitCodeFor(tt.err), tt.err)); got != tt.exit {
				t.Errorf("exit code = %d, want %d", got, tt.exit)
			}
		})
	}
	if exitCodeFor(nil) != 0 || exitAs(cmdutil.ExitPartial, nil) != nil {
		t.Error("no failure must exit 0")
	}
}

func TestMissingPluginError(t *testing.T) {
	e := newTestEnv(t)
	e.install(t, notesPlugin, manifestText(notesPlugin, "0.2.0", ""))
	if missingPluginError(notesPlugin, nil) != nil {
		t.Error("nil must stay nil")
	}
	if got := errorCode(missingPluginError(notesPlugin, errTest)); got != codeInternal {
		t.Errorf("installed plugin: code = %q", got)
	}
	err := missingPluginError(lintPlugin, errTest)
	if errorCode(err) != codeNotInstalled || !errors.Is(err, errTest) || err.Error() != errTest.Error() {
		t.Errorf("missing plugin: %v (%q)", err, errorCode(err))
	}
}

func TestCleanText(t *testing.T) {
	tests := []struct{ name, in, text, line string }{
		{name: "plain", in: "a b", text: "a b", line: "a b"},
		{name: "escape", in: "a\x1b[31mb\x07", text: "a[31mb", line: "a[31mb"},
		{name: "carriage return", in: "a\rb", text: "ab", line: "ab"},
		{name: "newline", in: "a\nb", text: "a\nb", line: "a b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cleanText(tt.in); got != tt.text {
				t.Errorf("cleanText() = %q, want %q", got, tt.text)
			}
			if got := cleanLine(tt.in); got != tt.line {
				t.Errorf("cleanLine() = %q, want %q", got, tt.line)
			}
		})
	}
}

func TestPrintable(t *testing.T) {
	if printable(nil) != nil {
		t.Error("nil must stay nil")
	}
	if got := printable(errTest); got != errTest {
		t.Errorf("a clean error was wrapped: %v", got)
	}
	dirty := fmt.Errorf("bad\x1b]0; %w", errTest)
	got := printable(dirty)
	if strings.ContainsRune(got.Error(), 0x1b) || !errors.Is(got, errTest) {
		t.Errorf("printable() = %q", got)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errTest }

func TestWriteFailures(t *testing.T) {
	if err := writeJSON(&bytes.Buffer{}, func() {}); err == nil {
		t.Error("marshaling a function succeeded")
	}
	other := errors.New("other")
	if err := emit(brokenWriter{}, failureDoc{}, other); !errors.Is(err, other) || !errors.Is(err, errTest) {
		t.Errorf("emit() = %v, want both errors", err)
	}
	var out bytes.Buffer
	if err := fail(&out, false, errTest); err != errTest || out.Len() != 0 {
		t.Errorf("fail() in text = %v, wrote %q", err, out.String())
	}
	if err := fail(&out, true, nil); err != nil || out.Len() != 0 {
		t.Errorf("fail() without error = %v, wrote %q", err, out.String())
	}
}
