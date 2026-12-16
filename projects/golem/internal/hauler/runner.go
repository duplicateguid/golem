// Package hauler wraps the Hauler CLI subprocess for creating OCI artifact
// bundles for air-gapped deployments.
package hauler

import (
	"os"
	"os/exec"

	"github.com/duplicateguid/golem/projects/golem/internal/taskrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
)

const (
	subcmdStore  = "store"
	flagStoreDir = "--store"
)

// Runner wraps hauler CLI subprocess calls.
type Runner struct {
	StoreDir string
	// IgnoreErrors passes --ignore-errors to hauler so that missing images
	// or charts are warned about instead of causing a hard failure.
	IgnoreErrors bool
	// runCmdFn receives the fully-configured exec.Cmd and executes it.
	// Tests replace this to capture args without shelling out.
	runCmdFn func(cmd *exec.Cmd) error
}

// NewRunner creates a Runner with the given store directory.
func NewRunner(storeDir string) *Runner {
	r := &Runner{StoreDir: storeDir}
	r.runCmdFn = defaultExecCmd
	return r
}

// defaultExecCmd is the real exec.Cmd runner used in production.
func defaultExecCmd(cmd *exec.Cmd) error {
	taskrunner.PrintVerboseCommand(cmd)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return toolexec.Explain(toolexec.Hauler, cmd.Run())
}

// newCmd builds an exec.Cmd for hauler with the given args.
// Global flags (like --ignore-errors) are prepended before sub-command args.
func (r *Runner) newCmd(args ...string) *exec.Cmd {
	if r.IgnoreErrors {
		args = append([]string{"--ignore-errors"}, args...)
	}
	return exec.Command("hauler", args...)
}

// AddImage adds a container image reference to the hauler store.
// Runs: hauler store add image <ref> --store <storeDir>
func (r *Runner) AddImage(ref string) error {
	return r.runCmdFn(r.newCmd(subcmdStore, "add", "image", ref, flagStoreDir, r.StoreDir))
}

// AddChart adds a Helm chart to the hauler store.
// Runs: hauler store add chart <name> --repo <repo> --version <version> --store <storeDir>
func (r *Runner) AddChart(name, repo, version string) error {
	return r.runCmdFn(r.newCmd(subcmdStore, "add", "chart", name,
		"--repo", repo, "--version", version, flagStoreDir, r.StoreDir))
}

// AddFile adds a file to the hauler store.
// Runs: hauler store add file <path> --store <storeDir>
func (r *Runner) AddFile(path string) error {
	return r.runCmdFn(r.newCmd(subcmdStore, "add", "file", path, flagStoreDir, r.StoreDir))
}

// SyncManifest syncs content from a manifest file into the hauler store.
// Runs: hauler store sync -f <manifest> --store <storeDir>
func (r *Runner) SyncManifest(manifest string) error {
	return r.runCmdFn(r.newCmd(subcmdStore, "sync", "-f", manifest, flagStoreDir, r.StoreDir))
}

// Save saves the hauler store to a bundle archive.
// Runs: hauler store save --filename <dest> --store <storeDir>
func (r *Runner) Save(dest string) error {
	return r.runCmdFn(r.newCmd(subcmdStore, "save", "--filename", dest, flagStoreDir, r.StoreDir))
}
