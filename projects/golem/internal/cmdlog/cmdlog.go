package cmdlog

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/log"
	"github.com/spf13/cobra"
)

// Session captures command output for a single build/deploy invocation.
type Session struct {
	commandName string // "build" or "deploy"
	fullCommand string // e.g. "gol build go golem"
	startTime   time.Time
	buf         bytes.Buffer
	mu          sync.Mutex
}

// activeSession is the currently active logging session.
var activeSession *Session

// Version is set by the cmd package so that error reports include the Golem version.
var Version string

// lockedWriter is an io.Writer protected by a mutex from the parent Session.
type lockedWriter struct {
	s *Session
}

func (lw *lockedWriter) Write(p []byte) (int, error) {
	lw.s.mu.Lock()
	defer lw.s.mu.Unlock()
	return lw.s.buf.Write(p)
}

// Writer returns a thread-safe io.Writer that appends to the session buffer.
func (s *Session) Writer() io.Writer {
	return &lockedWriter{s: s}
}

// FailureLog is the file the active session is written to when its command
// fails, or "" without a session.
func FailureLog() string {
	if activeSession == nil {
		return ""
	}
	return activeSession.logFile("failure")
}

func (s *Session) logFile(status string) string {
	return fmt.Sprintf("logs/%s-%s.log", s.commandName, status)
}

// RouteLogger sends the output of charmbracelet/log to os.Stderr and the active
// session. The logger keeps the writer it is given, so call this again after
// os.Stderr was replaced.
func RouteLogger() {
	if activeSession == nil {
		log.SetOutput(os.Stderr)
		return
	}
	log.SetOutput(io.MultiWriter(os.Stderr, activeSession.Writer()))
}

// logs returns the session buffer content as a string (thread-safe).
func (s *Session) logs() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// Println writes to os.Stdout and, if a session is active, also to the session buffer.
// Signature matches fmt.Println.
func Println(a ...interface{}) {
	s := fmt.Sprintln(a...)
	fmt.Print(s) // fmt.Sprintln already adds newline
	if activeSession != nil {
		activeSession.mu.Lock()
		activeSession.buf.WriteString(s)
		activeSession.mu.Unlock()
	}
}

// Printf writes to os.Stdout and, if a session is active, also to the session buffer.
// Signature matches fmt.Printf.
func Printf(format string, a ...interface{}) {
	s := fmt.Sprintf(format, a...)
	fmt.Print(s)
	if activeSession != nil {
		activeSession.mu.Lock()
		activeSession.buf.WriteString(s)
		activeSession.mu.Unlock()
	}
}

// Fprintln writes to the given writer and, if a session is active, also to the session buffer.
// Use for writing to os.Stderr while also capturing in the log.
func Fprintln(w io.Writer, a ...interface{}) {
	s := fmt.Sprintln(a...)
	_, _ = fmt.Fprint(w, s)
	if activeSession != nil {
		activeSession.mu.Lock()
		activeSession.buf.WriteString(s)
		activeSession.mu.Unlock()
	}
}

// WrapRunE wraps a cobra RunE function with command logging.
// commandName is "build" or "deploy".
// setSinks is called with the session's Writer to wire output sinks in
// taskrunner; it is called with nil on cleanup. May be nil if no
// sinks are needed.
func WrapRunE(commandName string, setSinks func(io.Writer), fn func(*cobra.Command, []string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		sess := &Session{
			commandName: commandName,
			fullCommand: reconstructCommand(),
			startTime:   time.Now(),
		}
		// A command can run another in-process; the outer one keeps logging after.
		outer := activeSession
		activeSession = sess
		// charmbracelet/log v0.4.x has no getter for the current writer,
		// so we default to os.Stderr (the library's own default).
		defer func() {
			activeSession = outer
			RouteLogger()
		}()

		if setSinks != nil {
			setSinks(sess.Writer())
			defer setSinks(nil)
		}

		// Capture charmbracelet/log output into the session buffer too.
		RouteLogger()

		cmd.SilenceUsage = true
		cmd.SilenceErrors = true

		err := fn(cmd, args)
		sess.finish(err)
		return err
	}
}

// finish writes the log file with header + captured output.
func (s *Session) finish(err error) {
	status := "success"
	statusUpper := "SUCCESS"
	if err != nil {
		status = "failure"
		statusUpper = "FAILURE"
	}

	if mkErr := os.MkdirAll("logs", 0o755); mkErr != nil {
		_, _ = fmt.Fprintf(os.Stderr, "cmdlog: failed to create logs directory: %v\n", mkErr)
		return
	}

	filename := s.logFile(status)

	title := "Golem Build Log"
	if s.commandName == "deploy" {
		title = "Golem Deploy Log"
	}

	var out bytes.Buffer
	_, _ = fmt.Fprintln(&out, "=====================================")
	_, _ = fmt.Fprintln(&out, title)
	_, _ = fmt.Fprintf(&out, "Command: %s\n", s.fullCommand)
	_, _ = fmt.Fprintf(&out, "Status:  %s\n", statusUpper)
	_, _ = fmt.Fprintf(&out, "Date:    %s\n", s.startTime.Format(time.RFC3339))
	_, _ = fmt.Fprintln(&out, "=====================================")
	_, _ = fmt.Fprintln(&out)

	s.mu.Lock()
	out.Write(s.buf.Bytes())
	s.mu.Unlock()

	if err != nil {
		_, _ = fmt.Fprintf(&out, "\nError: %v\n", err)
	}

	if writeErr := os.WriteFile(filename, out.Bytes(), 0o644); writeErr != nil {
		_, _ = fmt.Fprintf(os.Stderr, "cmdlog: failed to write log file %s: %v\n", filename, writeErr)
	}
}

// reconstructCommand rebuilds the full command string from os.Args.
func reconstructCommand() string {
	return strings.Join(os.Args, " ")
}
