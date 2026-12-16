package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestResolveGolemBin pins the GOLEM_BIN validation contract.
//
// Every rejection path matters, and each is required to be *distinguishable*:
// each one is a state in which the pre-hardening integration and e2e suites
// would have reported success while testing nothing, or would have produced a
// confusing per-case exec error instead of one message naming the real problem.
// Asserting merely that "some error" came back would let any two of these
// collapse into one without a test noticing.
//
// Failure for the missing-path case is injected via ENOTDIR path-nesting (a path
// traversing a regular file) as well as plain absence, because a failed
// container bind-mount leaves the parent as a regular file and produces ENOTDIR
// rather than ENOENT.
func TestResolveGolemBin(t *testing.T) {
	t.Parallel()
	base := t.TempDir()

	exePath := filepath.Join(base, "golem-exe")
	if err := os.WriteFile(exePath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write executable fixture: %v", err)
	}
	plainPath := filepath.Join(base, "golem-plain")
	if err := os.WriteFile(plainPath, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatalf("write non-executable fixture: %v", err)
	}

	tests := []struct {
		name    string
		value   string
		present bool
		wantErr bool
		wantMsg string
	}{
		{
			name:    "regular executable file is accepted",
			value:   exePath,
			present: true,
		},
		{
			name:    "unset is rejected and names the variable",
			present: false,
			wantErr: true,
			wantMsg: "GOLEM_BIN is not set",
		},
		{
			// Distinct from unset: something was configured and evaluated to
			// nothing, which has a different fix from never configuring it.
			name:    "set but empty is rejected distinctly from unset",
			value:   "",
			present: true,
			wantErr: true,
			wantMsg: "GOLEM_BIN is set but empty",
		},
		{
			name:    "missing path is rejected and named",
			value:   filepath.Join(base, "does-not-exist"),
			present: true,
			wantErr: true,
			wantMsg: "does-not-exist",
		},
		{
			name:    "directory is rejected",
			value:   base,
			present: true,
			wantErr: true,
			wantMsg: "is a directory",
		},
		{
			name:    "non-executable file is rejected",
			value:   plainPath,
			present: true,
			wantErr: true,
			wantMsg: "is not executable",
		},
		{
			// A failed container bind-mount leaves the parent as a plain file,
			// so the nested lookup fails with ENOTDIR rather than ENOENT.
			name:    "path nested under a regular file is rejected",
			value:   filepath.Join(exePath, "nested", "gol"),
			present: true,
			wantErr: true,
			wantMsg: "does not exist or is not readable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ResolveGolemBin(tt.value, tt.present)
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("ResolveGolemBin(%q, %v) = %v, want nil", tt.value, tt.present, err)
				}
				if !filepath.IsAbs(got) {
					t.Errorf("ResolveGolemBin(%q, %v) = %q, want an absolute path", tt.value, tt.present, got)
				}
				return
			}
			if err == nil {
				t.Fatalf("ResolveGolemBin(%q, %v) = nil, want an error", tt.value, tt.present)
			}
			if !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("ResolveGolemBin(%q, %v) error = %q, want it to contain %q",
					tt.value, tt.present, err, tt.wantMsg)
			}
			if got != "" {
				t.Errorf("ResolveGolemBin(%q, %v) returned %q alongside an error, want \"\"",
					tt.value, tt.present, got)
			}
		})
	}
}

// TestResolveGolemBinDistinguishesUnsetFromEmpty locks in the property the
// table above could satisfy by accident: the two "not configured" states must
// not share a message. A single implementation reading os.Getenv cannot tell
// them apart, so this is the assertion that keeps the LookupEnv seam in place.
func TestResolveGolemBinDistinguishesUnsetFromEmpty(t *testing.T) {
	t.Parallel()

	_, unsetErr := ResolveGolemBin("", false)
	if unsetErr == nil {
		t.Fatal("ResolveGolemBin(\"\", false) = nil, want an error")
	}
	_, emptyErr := ResolveGolemBin("", true)
	if emptyErr == nil {
		t.Fatal("ResolveGolemBin(\"\", true) = nil, want an error")
	}
	if unsetErr.Error() == emptyErr.Error() {
		t.Errorf("unset and set-but-empty produced the same message %q; they have different fixes "+
			"and must be diagnosed separately", unsetErr)
	}
}

// TestUsageHintIsActionable checks that the remediation names the suite, the
// variable and the -count=1 flag.
//
// -count=1 is asserted because its absence is invisible: without it a rebuilt
// binary can be served a cached pass describing the previous binary, since the
// cache keys on the GOLEM_BIN value and never on the bytes at that path. A hint
// that omits it would be actionable and wrong.
func TestUsageHintIsActionable(t *testing.T) {
	t.Parallel()

	for _, suite := range []string{"integration", "e2e", "golden"} {
		t.Run(suite, func(t *testing.T) {
			t.Parallel()
			hint := UsageHint(suite)
			for _, want := range []string{
				"to run the " + suite + " suite",
				"-tags " + suite,
				"./tests/" + suite + "/...",
				EnvGolemBin + "=",
				"-count=1",
			} {
				if !strings.Contains(hint, want) {
					t.Errorf("UsageHint(%q) = %q, want it to contain %q", suite, hint, want)
				}
			}
		})
	}
}

// TestCheckExecutableAcceptsExecutableOnlyBit guards the mask itself. A check
// written as Perm()&0o100 would pass every test above — the fixtures are 0o755
// — while rejecting a binary that is group- or other-executable only, which is
// what a restrictive umask in CI can produce.
func TestCheckExecutableAcceptsExecutableOnlyBit(t *testing.T) {
	t.Parallel()
	base := t.TempDir()

	modes := map[string]os.FileMode{
		"owner-executable only": 0o700,
		"group-executable only": 0o050,
		"other-executable only": 0o005,
	}
	for name, mode := range modes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(base, strings.ReplaceAll(name, " ", "-"))
			if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o600); err != nil {
				t.Fatalf("write fixture: %v", err)
			}
			// Chmod rather than a WriteFile mode: WriteFile is subject to the
			// process umask, which would silently strip the group/other bits
			// this case exists to exercise and leave the test passing for the
			// wrong reason.
			if err := os.Chmod(path, mode); err != nil {
				t.Fatalf("chmod fixture: %v", err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("stat fixture: %v", err)
			}
			if info.Mode().Perm() != mode {
				t.Fatalf("fixture mode = %s, want %s; the case under test was not set up",
					info.Mode().Perm(), mode)
			}
			if err := CheckExecutable(path); err != nil {
				t.Errorf("CheckExecutable(mode %s) = %v, want nil", mode, err)
			}
		})
	}
}
