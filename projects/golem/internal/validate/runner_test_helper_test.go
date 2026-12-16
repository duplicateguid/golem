package validate

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// fakeSARIF is a minimal report of the shape grype writes: one run, no results.
const fakeSARIF = `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"grype","version":"0.0.0-test"}},"results":[]}]}`

// emitFakeSARIF writes fakeSARIF to the path named by a grype `-o sarif=<path>`
// argument, as the real grype would. Stubbed scans must do this: the scan
// stamps provenance into the report afterwards, and a missing report
// is correctly a failure.
func emitFakeSARIF(args []string) error {
	for _, a := range args {
		if p, ok := strings.CutPrefix(a, "sarif="); ok {
			if err := os.WriteFile(p, []byte(fakeSARIF), 0644); err != nil {
				return err
			}
		}
	}
	return nil
}

// fakeRunner implements taskrunner.CommandRunner for tests.
type fakeRunner struct {
	mu       sync.Mutex
	Err      error
	Commands []string
	Args     [][]string // args recorded per invocation
}

func (f *fakeRunner) RunCmd(label string, cmd *exec.Cmd) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Commands = append(f.Commands, label)
	if cmd != nil {
		f.Args = append(f.Args, cmd.Args)
	}
	if f.Err != nil || cmd == nil {
		return f.Err
	}
	return emitFakeSARIF(cmd.Args)
}

// installFakeRunner replaces the package-level Runner with a fakeRunner
// and returns the fake and a cleanup function that restores the original.
func installFakeRunner(err error) (*fakeRunner, func()) {
	orig := Runner
	fake := &fakeRunner{Err: err}
	Runner = fake
	return fake, func() { Runner = orig }
}

// installFakeGrypeCapture replaces RunGrypeCapture with a fake that
// returns the given stdout/stderr/error, and returns a cleanup function.
func installFakeGrypeCapture(stdout, stderr string, err error) func() {
	orig := RunGrypeCapture
	RunGrypeCapture = func(args ...string) (string, string, error) {
		if err == nil {
			if e := emitFakeSARIF(args); e != nil {
				return stdout, stderr, e
			}
		}
		return stdout, stderr, err
	}
	return func() { RunGrypeCapture = orig }
}

// init neutralises the grype DB warm-up for the whole test binary so most
// unit tests never shell out to a real grype binary. Tests that exercise the
// default implementation install a stubbed execCommand (see fakeExecCommand).
func init() {
	grypeDBUpdate = func() error { return nil }
}

// installFakeExec replaces execCommand with a stub that re-executes the test
// binary as a fake subprocess (see TestHelperProcess). The fake's exit code
// and stderr are driven by the HELPER_* env vars, allowing grype invocations
// to be exercised without a real grype binary. Returns a cleanup function.
func installFakeExec(exitCode int, stderr string) func() {
	orig := execCommand
	execCommand = func(name string, args ...string) *exec.Cmd {
		cs := append([]string{"-test.run=TestHelperProcess", "--", name}, args...)
		cmd := exec.Command(os.Args[0], cs...)
		cmd.Env = append(os.Environ(),
			"GO_WANT_HELPER_PROCESS=1",
			fmt.Sprintf("HELPER_EXIT=%d", exitCode),
			"HELPER_STDERR="+stderr,
		)
		return cmd
	}
	return func() { execCommand = orig }
}
