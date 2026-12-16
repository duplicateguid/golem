package kube

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/ident"
)

// State classifies how a cluster's kube-context relates to the current-context.
type State int

const (
	// Aligned means the current-context is the cluster's kube-context.
	Aligned State = iota
	// Drifted means the current-context is a different context.
	Drifted
	// Unknown means the current-context could not be determined.
	Unknown
	// NotApplicable means the cluster has no kube-context to compare.
	NotApplicable
)

const unknownName = "unknown"

// String returns the stable name used in --json output.
func (s State) String() string {
	switch s {
	case Aligned:
		return "aligned"
	case Drifted:
		return "drifted"
	case Unknown:
		return unknownName
	case NotApplicable:
		return "not-applicable"
	default:
		return unknownName
	}
}

// Alignment is the comparison of one cluster with the current-context.
type Alignment struct {
	Cluster         string
	ExpectedContext string
	CurrentContext  string
	State           State
	// Remedy is set only when State is Drifted.
	Remedy string
	// Cause is set only when State is Unknown.
	Cause error
}

// ContextReader reads kubectl's current-context.
type ContextReader interface {
	CurrentContext(ctx context.Context) (string, error)
}

var errNoCurrentContext = errors.New("no current-context is set")

// Check compares cluster's configured kube-context with the current-context.
func Check(ctx context.Context, r ContextReader, cluster, expected string) Alignment {
	a := Alignment{Cluster: cluster, ExpectedContext: expected}
	if expected == "" {
		a.State = NotApplicable
		return a
	}
	current, err := r.CurrentContext(ctx)
	if err == nil && current == "" {
		err = errNoCurrentContext
	}
	if err != nil {
		a.State, a.Cause = Unknown, err
		return a
	}
	a.CurrentContext = current
	if current == expected {
		a.State = Aligned
		return a
	}
	a.State = Drifted
	a.Remedy = fmt.Sprintf("run: %s switch %s (or: kubectl config use-context %s)",
		ident.Command, Arg(cluster), Arg(expected))
	return a
}

// shellSafe matches values that need no quoting in a POSIX shell word.
var shellSafe = regexp.MustCompile(`^[A-Za-z0-9@._:/=+-]+$`)

// Arg renders s as a command argument to copy: quoted when needed, and preceded
// by `--` when it could be read as a flag.
func Arg(s string) string {
	quoted := s
	if !shellSafe.MatchString(s) {
		quoted = "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	if strings.HasPrefix(s, "-") {
		return "-- " + quoted
	}
	return quoted
}
