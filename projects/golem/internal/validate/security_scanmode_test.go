package validate

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/charmbracelet/log"
)

// ---------------------------------------------------------------------------
// Regression coverage for scan-mode resolution.
//
// ScanAndRecord discarded the error from discoverSBOMs, so a missing,
// unreadable, or otherwise non-listable SBOM directory produced len(sboms)==0
// and fell through to a filesystem scan — the one thing the SBOM interop
// contract forbids, because grype's `dir:` mode catalogues with its own
// embedded syft rather than the pinned one. The run stayed green.
//
// These tests therefore assert on two things the old code could not
// distinguish: WHICH cataloguer ran, and WHY.
// ---------------------------------------------------------------------------

// scanRecorder records which of the two cataloguers grype was actually driven
// with. Asserting merely that ScanAndRecord returned an error cannot tell a
// propagated ReadDir failure from any other fault, and asserting that it
// returned nil cannot tell an SBOM scan from the forbidden fallback.
type scanRecorder struct {
	mu       sync.Mutex
	sbomArgs [][]string
	fsArgs   [][]string
}

func (r *scanRecorder) recordSBOM(args []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sbomArgs = append(r.sbomArgs, args)
}

func (r *scanRecorder) RunCmd(_ string, cmd *exec.Cmd) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if cmd == nil {
		return nil
	}
	r.fsArgs = append(r.fsArgs, cmd.Args)
	return emitFakeSARIF(cmd.Args)
}

// mode reports which cataloguer ran: scanModeSBOM, scanModeFilesystem, or
// nothing at all. The third case is what a hard error must produce — a
// fallback that "fails safe" by scanning something else is precisely the
// defect.
func (r *scanRecorder) mode(t *testing.T) (scanMode, bool) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()

	switch {
	case len(r.sbomArgs) > 0 && len(r.fsArgs) > 0:
		t.Fatalf("both cataloguers ran: %d sbom scan(s) and %d filesystem scan(s)", len(r.sbomArgs), len(r.fsArgs))
		return scanModeSBOM, false
	case len(r.sbomArgs) > 0:
		return scanModeSBOM, true
	case len(r.fsArgs) > 0:
		return scanModeFilesystem, true
	}
	return scanModeSBOM, false
}

// installScanRecorder replaces both grype seams so no real binary is invoked
// and every invocation is attributable to a mode.
func installScanRecorder(t *testing.T) *scanRecorder {
	t.Helper()

	rec := &scanRecorder{}

	origRunner := Runner
	origCapture := RunGrypeCapture
	Runner = rec
	RunGrypeCapture = func(args ...string) (string, string, error) {
		rec.recordSBOM(args)
		return "", "", emitFakeSARIF(args)
	}
	t.Cleanup(func() {
		Runner = origRunner
		RunGrypeCapture = origCapture
	})

	return rec
}

// captureLogs redirects the package logger for the duration of the test and
// returns an accessor for what was written. One requirement of this is a logging
// requirement, so it is only testable by reading the log.
func captureLogs(t *testing.T) func() string {
	t.Helper()

	var mu sync.Mutex
	buf := &bytes.Buffer{}

	origLevel := log.GetLevel()
	log.SetLevel(log.InfoLevel)
	log.SetOutput(&syncWriter{mu: &mu, buf: buf})

	t.Cleanup(func() {
		log.SetOutput(os.Stderr)
		log.SetLevel(origLevel)
	})

	return func() string {
		mu.Lock()
		defer mu.Unlock()
		return buf.String()
	}
}

// syncWriter serialises writes because scanSBOMs fans out across goroutines.
type syncWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

// sbomDirState describes how the SBOM directory is set up for a case. The
// four states are exactly the four the old code collapsed into one.
type sbomDirState int

const (
	// dirWithSBOMs: readable, holds SBOMs.
	dirWithSBOMs sbomDirState = iota
	// dirEmpty: readable, holds nothing. A legitimate state.
	dirEmpty
	// dirAbsent: does not exist. Also legitimate — nothing has produced
	// SBOMs there yet.
	dirAbsent
	// dirIsRegularFile: something is in the way. os.ReadDir fails with
	// ENOTDIR, which is NOT fs.ErrNotExist.
	//
	// This case stands in for the whole "exists but cannot be listed"
	// family, and it is used in preference to a chmod-based permission
	// test because it depends on the inode type rather than on permission
	// bits. A chmod test passes as an unprivileged user and silently
	// INVERTS under root — asserting the opposite of what it means —
	// because root ignores mode bits. CI launches its container with
	// --user $(id -u):$(id -g), i.e. the runner's uid, which is an
	// uncontrolled input. ENOTDIR is uid-independent and cannot invert.
	dirIsRegularFile
)

// setupSBOMDir materialises state at dir and returns nothing; all writes are
// beneath the caller's t.TempDir().
func setupSBOMDir(t *testing.T, dir string, state sbomDirState) {
	t.Helper()

	switch state {
	case dirWithSBOMs:
		writeSBOM(t, dir, "app-one-sbom.spdx.json")
		writeSBOM(t, dir, "app-two-sbom.spdx.json")
	case dirEmpty:
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	case dirAbsent:
		// Deliberately nothing.
	case dirIsRegularFile:
		if err := os.MkdirAll(filepath.Dir(dir), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dir, []byte("not a directory"), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestScanSecurity_SelectsCataloguerAndSaysWhy is the core regression test.
//
// Every case asserts three things the pre-fix code could not distinguish:
// which cataloguer ran, whether an error was returned AND what caused it, and
// whether the log names the cause that actually applied.
func TestScanSecurity_SelectsCataloguerAndSaysWhy(t *testing.T) {
	tests := []struct {
		name string
		// state of the SBOM directory on disk.
		state sbomDirState
		// wantMode is the cataloguer expected to run.
		wantMode scanMode
		// wantScanRan is false when NOTHING may be scanned — the case
		// that the old code got wrong by falling back.
		wantScanRan bool
		// wantErrIs are sentinels the returned error must match.
		wantErrIs []error
		// wantErrIsNot are sentinels it must NOT match, so a
		// propagated ReadDir failure is distinguishable from a
		// not-exist that was correctly treated as benign.
		wantErrIsNot []error
		// wantLog are substrings the log must contain.
		wantLog []string
		// wantNotLog are substrings that must be absent, pinning that
		// a fallback never claims a cause that did not apply.
		wantNotLog []string
	}{
		{
			name:        "SBOMs present: scans the SBOMs, honouring the interop contract",
			state:       dirWithSBOMs,
			wantMode:    scanModeSBOM,
			wantScanRan: true,
			wantLog:     []string{"scan mode: sbom", "2 SBOM(s)"},
			wantNotLog:  []string{"scan mode: filesystem"},
		},
		{
			name:        "empty directory: legitimate fallback, reported as empty",
			state:       dirEmpty,
			wantMode:    scanModeFilesystem,
			wantScanRan: true,
			wantLog: []string{
				"scan mode: filesystem",
				"readable but contains no SBOMs",
				"embedded syft",
			},
			wantNotLog: []string{"does not exist"},
		},
		{
			name:        "absent directory: legitimate fallback, reported as absent",
			state:       dirAbsent,
			wantMode:    scanModeFilesystem,
			wantScanRan: true,
			wantLog: []string{
				"scan mode: filesystem",
				"does not exist",
				"embedded syft",
			},
			wantNotLog: []string{"readable but contains no SBOMs"},
		},
		{
			name:         "unlistable directory: hard error, and nothing is scanned",
			state:        dirIsRegularFile,
			wantScanRan:  false,
			wantErrIs:    []error{ErrSBOMDirUnreadable, syscall.ENOTDIR},
			wantErrIsNot: []error{fs.ErrNotExist},
			wantNotLog:   []string{"scan mode:"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := installScanRecorder(t)
			logs := captureLogs(t)

			repoRoot := t.TempDir()
			sbomDir := filepath.Join(repoRoot, "artifacts", "sboms")
			setupSBOMDir(t, sbomDir, tt.state)

			err := ScanAndRecord(repoRoot, "artifacts/sboms", nil)

			assertErrorCauses(t, err, tt.wantErrIs, tt.wantErrIsNot)

			gotMode, ran := rec.mode(t)
			if ran != tt.wantScanRan {
				t.Fatalf("a scan ran = %v, want %v (mode %s)", ran, tt.wantScanRan, gotMode)
			}
			if ran && gotMode != tt.wantMode {
				t.Errorf("cataloguer = %s, want %s", gotMode, tt.wantMode)
			}

			assertLogContains(t, logs(), tt.wantLog, tt.wantNotLog)
		})
	}
}

// assertErrorCauses checks an error against sentinels rather than merely
// against nil.
func assertErrorCauses(t *testing.T, err error, is, isNot []error) {
	t.Helper()

	if len(is) == 0 {
		if err != nil {
			t.Fatalf("ScanAndRecord() error = %v, want nil", err)
		}
		return
	}

	if err == nil {
		t.Fatalf("ScanAndRecord() error = nil, want %v", is[0])
	}
	for _, target := range is {
		if !errors.Is(err, target) {
			t.Errorf("error %v does not wrap %v", err, target)
		}
	}
	for _, target := range isNot {
		if errors.Is(err, target) {
			t.Errorf("error %v unexpectedly wraps %v", err, target)
		}
	}
}

// assertLogContains pins what the operator can and cannot read afterwards.
func assertLogContains(t *testing.T, out string, want, notWant []string) {
	t.Helper()

	for _, s := range want {
		if !strings.Contains(out, s) {
			t.Errorf("log does not contain %q\n--- log ---\n%s", s, out)
		}
	}
	for _, s := range notWant {
		if strings.Contains(out, s) {
			t.Errorf("log unexpectedly contains %q\n--- log ---\n%s", s, out)
		}
	}
}

// TestResolveScanMode_Classification exercises the classifier directly, so the
// mode/reason pair is pinned independently of the scan machinery.
func TestResolveScanMode_Classification(t *testing.T) {
	tests := []struct {
		name       string
		state      sbomDirState
		wantMode   scanMode
		wantReason fallbackReason
		wantCount  int
		wantErr    bool
	}{
		{
			name:       "readable with SBOMs",
			state:      dirWithSBOMs,
			wantMode:   scanModeSBOM,
			wantReason: fallbackNone,
			wantCount:  2,
		},
		{
			name:       "readable and empty",
			state:      dirEmpty,
			wantMode:   scanModeFilesystem,
			wantReason: fallbackEmpty,
		},
		{
			name:       "absent",
			state:      dirAbsent,
			wantMode:   scanModeFilesystem,
			wantReason: fallbackAbsent,
		},
		{
			name:    "unlistable",
			state:   dirIsRegularFile,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "sboms")
			setupSBOMDir(t, dir, tt.state)

			sboms, mode, reason, err := resolveScanMode(dir)

			if tt.wantErr {
				if err == nil {
					t.Fatal("resolveScanMode() error = nil, want ErrSBOMDirUnreadable")
				}
				if !errors.Is(err, ErrSBOMDirUnreadable) {
					t.Errorf("error %v does not wrap ErrSBOMDirUnreadable", err)
				}
				if !strings.Contains(err.Error(), dir) {
					t.Errorf("error %v does not name the offending path %q", err, dir)
				}
				return
			}

			if err != nil {
				t.Fatalf("resolveScanMode() error = %v, want nil", err)
			}
			if mode != tt.wantMode {
				t.Errorf("mode = %s, want %s", mode, tt.wantMode)
			}
			if reason != tt.wantReason {
				t.Errorf("reason = %q, want %q", reason, tt.wantReason)
			}
			if len(sboms) != tt.wantCount {
				t.Errorf("discovered %d SBOM(s), want %d", len(sboms), tt.wantCount)
			}
		})
	}
}

// TestResolveScanMode_PermissionDeniedIsNotAFallback covers the permission
// case that is named explicitly.
//
// It is guarded by an empirical probe rather than by a uid check. Running as
// root, or with CAP_DAC_OVERRIDE, mode bits are not enforced and the read
// succeeds — at which point the test is not measuring what it claims to. The
// probe detects that directly and skips, so the case can never assert the
// opposite of its meaning. It is therefore genuinely uncovered in a privileged
// environment, and reports itself as skipped rather than as passed.
func TestResolveScanMode_PermissionDeniedIsNotAFallback(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sboms")
	if err := os.Mkdir(dir, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0755) })

	if _, err := os.ReadDir(dir); err == nil {
		t.Skip("filesystem permissions are not enforced for this user; the permission case cannot be observed here")
	}

	_, _, _, err := resolveScanMode(dir)
	if err == nil {
		t.Fatal("resolveScanMode() error = nil; a permission error must not be read as an empty directory")
	}
	if !errors.Is(err, ErrSBOMDirUnreadable) {
		t.Errorf("error %v does not wrap ErrSBOMDirUnreadable", err)
	}
	if errors.Is(err, fs.ErrNotExist) {
		t.Errorf("error %v wraps fs.ErrNotExist; permission denied must not be classed as absent", err)
	}
}

// TestScanModeString and TestFallbackReasonString pin the log vocabulary,
// including the defensive branch for a value outside the enum.
func TestScanModeString(t *testing.T) {
	tests := []struct {
		mode scanMode
		want string
	}{
		{scanModeSBOM, "sbom"},
		{scanModeFilesystem, "filesystem"},
		{scanMode(99), "unknown(99)"},
	}

	for _, tt := range tests {
		if got := tt.mode.String(); got != tt.want {
			t.Errorf("scanMode(%d).String() = %q, want %q", int(tt.mode), got, tt.want)
		}
	}
}

func TestFallbackReasonString(t *testing.T) {
	tests := []struct {
		reason fallbackReason
		want   string
	}{
		{fallbackNone, "none"},
		{fallbackAbsent, "directory does not exist"},
		{fallbackEmpty, "directory is readable but contains no SBOMs"},
		{fallbackReason(99), "unknown(99)"},
	}

	for _, tt := range tests {
		if got := tt.reason.String(); got != tt.want {
			t.Errorf("fallbackReason(%d).String() = %q, want %q", int(tt.reason), got, tt.want)
		}
	}
}
