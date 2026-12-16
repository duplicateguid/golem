package builder

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/log"
)

// removeImage is the pre-push cleanup behind PushOptions.PrePushRemove. These
// tests drive its branches directly through the removeImageOutputFn seam; the
// end-to-end behaviour through `gol publish images` is covered by
// TestPublishPrePushRemoveOutput in tests/integration.
//
// The property under test is a discrimination, not a suppression: `docker rmi
// -f` exits 0 both when it removed a tag and when there was nothing to remove,
// writing "Error response from daemon: No such image: ..." to stderr in the
// second case. A publish that printed that verbatim reported six errors on a
// completely successful run. Silencing it must not also silence a real
// daemon fault, which is why the failure case below is not optional.

// captureLog redirects the global logger into a buffer at debug level and
// restores it afterwards. The level is forced because the production callers of
// removeImage run at ErrorLevel (publish) — asserting against the ambient level
// would make these tests depend on which command ran last.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()

	var mu sync.Mutex
	buf := &bytes.Buffer{}
	origLevel := log.GetLevel()

	log.SetOutput(&lockedWriter{mu: &mu, buf: buf})
	log.SetLevel(log.DebugLevel)
	t.Cleanup(func() {
		log.SetOutput(os.Stderr)
		log.SetLevel(origLevel)
	})
	return buf
}

// lockedWriter serialises writes so the logger cannot race the test's reads.
type lockedWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

// captureRemoveImageCalls stubs the docker seam used by removeImage and returns
// a pointer to the recorded invocations, joined as "rmi -f <tag>". Docker
// reports success, which is what it really does both when a tag was removed and
// when there was nothing to remove.
func captureRemoveImageCalls(t *testing.T) *[]string {
	t.Helper()
	captureLog(t)

	var mu sync.Mutex
	calls := &[]string{}
	orig := removeImageOutputFn
	removeImageOutputFn = func(args ...string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		*calls = append(*calls, strings.Join(args, " "))
		return nil, nil
	}
	t.Cleanup(func() { removeImageOutputFn = orig })
	return calls
}

// TestRemoveImageOutput covers the neighbourhood of the reported bug: a tag
// that does not exist, a tag that does, and a genuine fault.
//
// The exit code is the only discriminator available, so each case is defined by
// it. wantLevel is asserted rather than merely "some output", because the level
// is what decides whether the user ever sees the line: publish runs at
// ErrorLevel, so a fault reported at warn would be dropped.
func TestRemoveImageOutput(t *testing.T) {
	const (
		noSuchImage = "Error response from daemon: No such image: example.com/svc-a:1.2.3"
		untagged    = "Untagged: example.com/svc-a:1.2.3"
		daemonDown  = "Cannot connect to the Docker daemon at unix:///var/run/docker.sock"
	)

	tests := []struct {
		name        string
		output      string
		err         error
		wantLevel   string
		wantDetails bool
	}{
		{
			// The reported case. docker exits 0, so this is a healthy no-op.
			name:        "missing tag is reported at debug only",
			output:      noSuchImage,
			err:         nil,
			wantLevel:   "DEBU",
			wantDetails: true,
		},
		{
			name:        "removed tag is reported at debug only",
			output:      untagged,
			err:         nil,
			wantLevel:   "DEBU",
			wantDetails: true,
		},
		{
			name:      "silent success logs no outcome line",
			output:    "",
			err:       nil,
			wantLevel: "",
		},
		{
			// The control. A fix that silenced this would trade six false
			// errors for one hidden real one.
			name:        "daemon failure is reported at error level with docker's own text",
			output:      daemonDown,
			err:         &exec.ExitError{},
			wantLevel:   "ERRO",
			wantDetails: true,
		},
		{
			name:      "failure with no output still reports the error",
			output:    "",
			err:       errors.New("exec: \"docker\": executable file not found in $PATH"),
			wantLevel: "ERRO",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf := captureLog(t)

			var gotArgs []string
			orig := removeImageOutputFn
			removeImageOutputFn = func(args ...string) ([]byte, error) {
				gotArgs = args
				return []byte(tt.output), tt.err
			}
			t.Cleanup(func() { removeImageOutputFn = orig })

			removeImage("example.com/svc-a:1.2.3")

			wantArgs := []string{"rmi", "-f", "example.com/svc-a:1.2.3"}
			if strings.Join(gotArgs, " ") != strings.Join(wantArgs, " ") {
				t.Errorf("docker args = %v, want %v", gotArgs, wantArgs)
			}

			logged := buf.String()
			assertOutcomeLevel(t, logged, tt.wantLevel)
			if tt.wantDetails && !strings.Contains(logged, tt.output) {
				t.Errorf("log = %q, want it to carry docker's own text %q", logged, tt.output)
			}
		})
	}
}

// assertOutcomeLevel checks the level of the outcome line, ignoring the
// unconditional "Removing local image tag" debug line that precedes it.
//
// An empty wantLevel means no outcome line at all, which is asserted rather
// than assumed: it is the difference between "reported quietly" and "not
// reported", and only the first is acceptable for a real fault.
func assertOutcomeLevel(t *testing.T, logged, wantLevel string) {
	t.Helper()

	const preamble = "Removing local image tag"
	var outcome []string
	for _, line := range strings.Split(strings.TrimSpace(logged), "\n") {
		if line != "" && !strings.Contains(line, preamble) {
			outcome = append(outcome, line)
		}
	}

	if wantLevel == "" {
		if len(outcome) != 0 {
			t.Errorf("want no outcome line, got %q", outcome)
		}
		return
	}
	if len(outcome) == 0 {
		t.Fatalf("want an outcome line at %s, got none; full log %q", wantLevel, logged)
	}
	for _, line := range outcome {
		if !strings.Contains(line, wantLevel) {
			t.Errorf("outcome line %q, want it logged at %s", line, wantLevel)
		}
	}
}

// TestRemoveImageNeverStreamsToTheUser pins the mechanism rather than the
// message: removeImage must go through the capturing seam and must not reach
// the shared streaming runner.
//
// Runner.RunCmd hands the subprocess the process's own stdout/stderr in any
// non-TTY context, which is how docker's stderr reached the user in the first
// place. A future refactor that "simplifies" removeImage back onto the shared
// runner would restore the defect exactly, and every message assertion above would
// still pass, because the messages are not what changed.
func TestRemoveImageNeverStreamsToTheUser(t *testing.T) {
	captureLog(t)

	orig := removeImageOutputFn
	called := false
	removeImageOutputFn = func(_ ...string) ([]byte, error) {
		called = true
		return []byte("Error response from daemon: No such image: x"), nil
	}
	t.Cleanup(func() { removeImageOutputFn = orig })

	origRunner := Runner
	Runner = runnerThatFailsTheTest{t: t}
	t.Cleanup(func() { Runner = origRunner })

	removeImage("example.com/svc-a:1.2.3")

	if !called {
		t.Error("removeImage did not use the capturing seam")
	}
}

// runnerThatFailsTheTest fails if the shared streaming runner is used at all.
type runnerThatFailsTheTest struct{ t *testing.T }

func (r runnerThatFailsTheTest) RunCmd(label string, _ *exec.Cmd) error {
	r.t.Errorf("removeImage used the streaming Runner (label %q); docker's stderr would reach "+
		"the user verbatim and a successful publish would print 'Error response from daemon' again", label)
	return nil
}
