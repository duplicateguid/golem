// Package kube drives `kubectl config` and compares a cluster's kube-context
// with kubectl's current-context.
package kube

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/duplicateguid/golem/projects/golem-cluster/internal/ident"
)

const (
	binary    = "kubectl"
	argConfig = "config"
)

// ErrMissing reports that kubectl cannot be run at all.
var ErrMissing = errors.New("kubectl is not installed or not on PATH; install it (" + ident.CLI + " tools install kubectl) and retry")

// Client runs kubectl, which honours KUBECONFIG from the environment.
type Client struct {
	// LookPath resolves kubectl.
	LookPath func(string) (string, error)
}

// New returns a client for the kubectl on PATH.
func New() Client { return Client{LookPath: exec.LookPath} }

// CurrentContext is kubectl's current-context.
func (c Client) CurrentContext(ctx context.Context) (string, error) {
	return c.run(ctx, "current-context")
}

// UseContext makes name the current-context.
func (c Client) UseContext(ctx context.Context, name string) error {
	_, err := c.run(ctx, "use-context", name)
	return err
}

func (c Client) run(ctx context.Context, args ...string) (string, error) {
	path, err := c.LookPath(binary)
	if err != nil {
		return "", ErrMissing
	}
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, path, append([]string{argConfig}, args...)...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("kubectl config %s: %s: %w", strings.Join(args, " "), strings.TrimSpace(stderr.String()), err)
	}
	return strings.TrimSpace(string(out)), nil
}
