//go:build integration && linux

package integration

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const bootstrapCompilerScript = "assert-bootstrap-compiler.sh"

// The guard has two modes because the build path has two distinct properties,
// and the first attempt collapsed them into one:
//
//	A. designated — the compiler is an explicitly named path, not a name
//	   resolved through PATH. Applies to every build task everywhere.
//	B. released — the compiler is a bare X.Y.Z. Applies only to a SELF-HOSTING
//	   build, where instrument and specimen are the same code.
//
// Wiring B to tasks that only need A is what turned five CI plugin jobs red:
// CI hands those jobs the golem built from the commit under test, on purpose,
// so "must be a release" rejected the correct compiler. That is the broken shape
// exactly — a control that verifies the property it names, but not the property
// we need — so the modes are separated and separately tested here.
const (
	modeDesignated = "--designated"
	modeReleased   = "--released"
)

// fakeGolem writes an executable stub that imitates a golem binary's version
// surface: it always answers the "version" subcommand and, with
// acceptsVersionFlag, "--version" too. Stubs live in t.TempDir(), so nothing is
// written outside it.
func fakeGolem(t *testing.T, versionOutput string, versionExitCode int, acceptsVersionFlag bool) string {
	t.Helper()

	flagBranch := `echo "Error: unknown flag: --version" >&2; exit 1`
	if acceptsVersionFlag {
		flagBranch = fmt.Sprintf("echo %q; exit 0", "gol version "+versionOutput)
	}

	stub := fmt.Sprintf(`#!/usr/bin/env bash
case "${1:-}" in
  version)   printf '%%s' %q; exit %d ;;
  --version) %s ;;
esac
echo "unexpected args: $*" >&2
exit 1
`, versionOutput, versionExitCode, flagBranch)

	path := filepath.Join(t.TempDir(), "gol")
	writeFile(t, path, stub)
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatalf("chmod stub: %v", err)
	}
	return path
}

func TestAssertBootstrapCompiler(t *testing.T) {
	script := guardScript(t, bootstrapCompilerScript)

	tests := []struct {
		name string
		mode string
		// version is what the stub prints for the "version" subcommand.
		version string
		// exitCode is the stub's exit code for the "version" subcommand.
		exitCode int
		// acceptsVersionFlag makes the stub answer "--version" too.
		acceptsVersionFlag bool
		wantFailure        bool
		wantOutput         string
	}{
		{
			name:       "released mode accepts the pinned release",
			mode:       modeReleased,
			version:    "4.36.2",
			wantOutput: "released version 4.36.2",
		},
		{
			// NOT a claim that 9.9.9 exists — the opposite. This case pins the
			// LIMIT of --released: it is a check on the SHAPE of a self-report,
			// so any well-formed string passes, including one no release ever
			// carried. A hand-built binary printing 9.9.9 is accepted here.
			//
			// That is intended: --released is not a provenance control, and
			// nothing else verifies provenance by content either (`task
			// bootstrap` compares no checksum). It rejects only a compiler
			// that reports itself as a prerelease.
			//
			// This case previously read `4.0.1` / "accepts a single digit
			// release", which asserted a version that was never released IS a
			// released version — 4.0.0 exists, 4.0.1 does not. That is the
			// phantom release an earlier fix was built around, and a fixture
			// stating it would have read to every later reader as evidence it
			// was real. Changed, not restored: the case now documents the
			// property it actually tests.
			name:       "released mode accepts any well-formed version, even one never released",
			mode:       modeReleased,
			version:    "9.9.9",
			wantOutput: "released version 9.9.9",
		},
		{
			// The case that broke five plugin jobs. In designated mode an
			// in-flight build is the CORRECT compiler, not a violation.
			name:               "designated mode accepts the build under test",
			mode:               modeDesignated,
			version:            "5.0.2-alpha.363.hfd61495",
			acceptsVersionFlag: true,
			wantOutput:         "designated compiler present, reports 5.0.2-alpha.363.hfd61495",
		},
		{
			name:       "designated mode accepts a release too",
			mode:       modeDesignated,
			version:    "4.36.2",
			wantOutput: "designated compiler present, reports 4.36.2",
		},
		{
			name:               "released mode rejects an alpha prerelease",
			mode:               modeReleased,
			version:            "5.0.1-alpha.361.h2b196f4e",
			acceptsVersionFlag: true,
			wantFailure:        true,
			wantOutput:         "BOOTSTRAP COMPILER IS NOT A RELEASE",
		},
		{
			name:        "released mode rejects a dev prerelease",
			mode:        modeReleased,
			version:     "4.37.1-dev.272.h64a6fef",
			wantFailure: true,
			wantOutput:  "BOOTSTRAP COMPILER IS NOT A RELEASE",
		},
		{
			name:        "released mode rejects a release with a commit suffix",
			mode:        modeReleased,
			version:     "4.36.2.h64a6fef",
			wantFailure: true,
			wantOutput:  "BOOTSTRAP COMPILER IS NOT A RELEASE",
		},
		{
			name:        "released mode rejects a four component version",
			mode:        modeReleased,
			version:     "4.36.2.1",
			wantFailure: true,
			wantOutput:  "BOOTSTRAP COMPILER IS NOT A RELEASE",
		},
		{
			// Both modes require the binary to identify itself: a compiler that
			// answers nothing cannot be shown to be the designated one either.
			name:        "designated mode rejects a silent binary",
			mode:        modeDesignated,
			version:     "",
			wantFailure: true,
			wantOutput:  "REPORTED NO VERSION",
		},
		{
			name:        "released mode rejects a silent binary",
			mode:        modeReleased,
			version:     "",
			wantFailure: true,
			wantOutput:  "REPORTED NO VERSION",
		},
		{
			name:        "designated mode rejects a binary whose version subcommand fails",
			mode:        modeDesignated,
			version:     "5.0.2-alpha.363.hfd61495",
			exitCode:    1,
			wantFailure: true,
			wantOutput:  `DID NOT ANSWER "version"`,
		},
		{
			name:        "released mode rejects a binary whose version subcommand fails",
			mode:        modeReleased,
			version:     "4.36.2",
			exitCode:    1,
			wantFailure: true,
			wantOutput:  `DID NOT ANSWER "version"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			binary := fakeGolem(t, tc.version, tc.exitCode, tc.acceptsVersionFlag)

			out, failed := runGuard(t, script, tc.mode, binary)

			if failed != tc.wantFailure {
				t.Fatalf("guard failure = %v, want %v\noutput:\n%s", failed, tc.wantFailure, out)
			}
			if !strings.Contains(out, tc.wantOutput) {
				t.Errorf("output does not contain %q\noutput:\n%s", tc.wantOutput, out)
			}
			if tc.wantFailure && !strings.Contains(out, "task bootstrap") {
				t.Errorf("failure message must name its recovery command; got:\n%s", out)
			}
		})
	}
}

// TestAssertBootstrapCompilerRequiresAnExplicitMode is the guard against the
// mistake this split exists to prevent. A default mode would mean a new call
// site silently inherits whichever property happened to be the default, which
// is how the released check ended up on tasks that only needed designation.
// Making the mode mandatory turns that mistake into an immediate usage error.
func TestAssertBootstrapCompilerRequiresAnExplicitMode(t *testing.T) {
	script := guardScript(t, bootstrapCompilerScript)
	binary := fakeGolem(t, "4.36.2", 0, false)

	tests := []struct {
		name string
		args []string
	}{
		{name: "no mode", args: []string{binary}},
		{name: "no arguments", args: nil},
		{name: "mode with no binary", args: []string{modeReleased}},
		{name: "both modes at once", args: []string{modeDesignated, modeReleased, binary}},
		{name: "unknown mode", args: []string{"--pinned", binary}},
		{name: "two binaries", args: []string{modeReleased, binary, binary}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, failed := runGuard(t, script, tc.args...)

			if !failed {
				t.Fatalf("guard passed with %s; the mode must be explicit\noutput:\n%s", tc.name, out)
			}
			if !strings.Contains(out, "usage:") {
				t.Errorf("output does not contain a usage message\noutput:\n%s", out)
			}
		})
	}
}

// TestAssertBootstrapCompilerRejectsVersionFlagOnlyBinaries pins the trap that
// matters: a check written against "--version" would accept the
// in-flight prerelease and reject the released binary it exists to require.
// The guard must judge a binary by what "version" reports, never by whether
// "--version" is understood.
func TestAssertBootstrapCompilerRejectsVersionFlagOnlyBinaries(t *testing.T) {
	script := guardScript(t, bootstrapCompilerScript)

	// A release that rejects --version, like an older golem.
	released := fakeGolem(t, "4.36.2", 0, false)
	if out, failed := runGuard(t, script, modeReleased, released); failed {
		t.Fatalf("guard rejected a released binary that does not accept --version:\n%s", out)
	}

	// A prerelease that accepts --version, like a newer golem.
	prerelease := fakeGolem(t, "5.0.1-alpha.360.h65364168", 0, true)
	out, failed := runGuard(t, script, modeReleased, prerelease)
	if !failed {
		t.Fatalf("guard accepted a prerelease bootstrap:\n%s", out)
	}
}

func TestAssertBootstrapCompilerFailsClosed(t *testing.T) {
	script := guardScript(t, bootstrapCompilerScript)

	nonExecutable := filepath.Join(t.TempDir(), "gol")
	writeFile(t, nonExecutable, "#!/usr/bin/env bash\necho 4.36.2\n")
	if err := os.Chmod(nonExecutable, 0o644); err != nil {
		t.Fatalf("chmod: %v", err)
	}

	tests := []struct {
		name       string
		mode       string
		path       string
		wantOutput string
	}{
		{
			name:       "designated mode, absent binary",
			mode:       modeDesignated,
			path:       filepath.Join(t.TempDir(), "does-not-exist"),
			wantOutput: "BOOTSTRAP COMPILER MISSING",
		},
		{
			name:       "released mode, absent binary",
			mode:       modeReleased,
			path:       filepath.Join(t.TempDir(), "does-not-exist"),
			wantOutput: "BOOTSTRAP COMPILER MISSING",
		},
		{
			name:       "designated mode, directory instead of binary",
			mode:       modeDesignated,
			path:       t.TempDir() + "/",
			wantOutput: "BOOTSTRAP COMPILER",
		},
		{
			name:       "designated mode, non-executable binary",
			mode:       modeDesignated,
			path:       nonExecutable,
			wantOutput: "BOOTSTRAP COMPILER MISSING",
		},
		{
			name:       "released mode, non-executable binary",
			mode:       modeReleased,
			path:       nonExecutable,
			wantOutput: "BOOTSTRAP COMPILER MISSING",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, failed := runGuard(t, script, tc.mode, tc.path)

			if !failed {
				t.Fatalf("guard passed on %s; it must fail closed\noutput:\n%s", tc.name, out)
			}
			if !strings.Contains(out, tc.wantOutput) {
				t.Errorf("output does not contain %q\noutput:\n%s", tc.wantOutput, out)
			}
		})
	}
}
