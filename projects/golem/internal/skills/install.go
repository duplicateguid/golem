// Package skills registers the orion-skills plugin marketplace with the
// Copilot CLI, and retires the Copilot instructions machinery that earlier
// versions of golem installed into the user's home directory.
package skills

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/toolexec"
)

const (
	// defaultCopilotDir is the default Copilot config directory relative to HOME.
	defaultCopilotDir = ".copilot"

	// marketplaceRepo is the GitHub owner/repo for the orion-skills plugin marketplace.
	marketplaceRepo = "duplicateguid/orion-skills"
	// marketplacePluginName is the name of the plugin in the marketplace.
	marketplacePluginName = "orion"
	// marketplacesSubdir is the local directory under ~/.copilot where marketplace clones live.
	marketplacesSubdir = "marketplaces"
)

// homeDir is a package-level variable for testability.
var homeDir = os.UserHomeDir

// copilotDir returns the path to ~/.copilot.
func copilotDir() (string, error) {
	home, err := homeDir()
	if err != nil {
		return "", fmt.Errorf("could not determine home directory: %w", err)
	}
	return filepath.Join(home, defaultCopilotDir), nil
}

// execCommand is a package-level variable for testability.
var execCommand = runCommandOutput

// lookPathFn is a package-level variable for testability.
var lookPathFn = exec.LookPath

// runCommandOutput runs a command and returns combined stdout/stderr.
func runCommandOutput(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// RegisterMarketplace registers the orion-skills plugin marketplace with
// the Copilot CLI. It clones (or updates) the marketplace repo locally via
// `gh repo clone` (which handles private-repo auth), then registers the
// local clone with the Copilot CLI.
// Returns informational messages for the caller to display.
func RegisterMarketplace() ([]string, error) {
	cloneDir, err := marketplaceCloneDir()
	if err != nil {
		return nil, err
	}

	// Clone or update the marketplace repo via gh (handles private repo auth).
	ghBin, err := lookPathFn("gh")
	if err != nil {
		return manualMarketplaceInstructions(toolexec.Explain(toolexec.GH, err)), nil
	}

	msgs, err := cloneOrUpdateMarketplace(ghBin, cloneDir)
	if err != nil {
		return nil, err
	}

	// Register the local clone with the Copilot CLI.
	copilotBin, err := lookPathFn("copilot")
	if err != nil {
		msgs = append(msgs, "Copilot CLI not found — register the marketplace manually:")
		msgs = append(msgs, fmt.Sprintf("  copilot plugin marketplace add %s", cloneDir))
		msgs = append(msgs, installHint())
		return msgs, nil
	}

	out, err := execCommand(copilotBin, "plugin", "marketplace", "add", cloneDir)
	if err != nil {
		if strings.Contains(out, "already") {
			msgs = append(msgs, fmt.Sprintf("Marketplace %q is already registered", marketplaceName()))
		} else {
			return nil, fmt.Errorf("registering marketplace: %s: %w", out, err)
		}
	} else {
		msgs = append(msgs, fmt.Sprintf("Registered plugin marketplace: %s", marketplaceName()))
	}

	msgs = append(msgs, installHint())
	return msgs, nil
}

// marketplaceCloneDir returns the local path for the marketplace clone.
func marketplaceCloneDir() (string, error) {
	cDir, err := copilotDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cDir, marketplacesSubdir, marketplaceName()), nil
}

// cloneOrUpdateMarketplace ensures the marketplace repo is available locally.
// If the directory exists, it pulls the latest changes; otherwise it clones.
func cloneOrUpdateMarketplace(ghBin, cloneDir string) ([]string, error) {
	var msgs []string

	if _, err := os.Stat(filepath.Join(cloneDir, ".git")); err == nil {
		// Already cloned — pull latest.
		_, err := execCommand("git", "-C", cloneDir, "pull", "--ff-only", "--quiet")
		if err != nil {
			msgs = append(msgs, "Could not update marketplace repo, using existing clone")
		} else {
			msgs = append(msgs, "Updated marketplace repo")
		}
	} else if _, err := os.Stat(cloneDir); err == nil {
		// Directory exists without .git — remove and re-clone.
		if err := os.RemoveAll(cloneDir); err != nil {
			return nil, fmt.Errorf("removing corrupted marketplace directory: %w", err)
		}
		if err := os.MkdirAll(filepath.Dir(cloneDir), 0755); err != nil {
			return nil, fmt.Errorf("creating marketplace directory: %w", err)
		}
		_, err := execCommand(ghBin, "repo", "clone", marketplaceRepo, cloneDir, "--", "--depth", "1")
		if err != nil {
			return nil, fmt.Errorf("cloning marketplace repo: %w", err)
		}
		msgs = append(msgs, fmt.Sprintf("Re-cloned marketplace repo to %s (removed stale directory)", cloneDir))
	} else {
		// Fresh clone via gh (handles private org auth).
		if err := os.MkdirAll(filepath.Dir(cloneDir), 0755); err != nil {
			return nil, fmt.Errorf("creating marketplace directory: %w", err)
		}
		_, err := execCommand(ghBin, "repo", "clone", marketplaceRepo, cloneDir, "--", "--depth", "1")
		if err != nil {
			return nil, fmt.Errorf("cloning marketplace repo: %w", err)
		}
		msgs = append(msgs, fmt.Sprintf("Cloned marketplace repo to %s", cloneDir))
	}
	return msgs, nil
}

// installHint returns a one-line install command for the marketplace plugin.
func installHint() string {
	return fmt.Sprintf("Install skills with: copilot plugin install %s@%s",
		marketplacePluginName, marketplaceName())
}

// marketplaceName returns the marketplace name (last path segment of the repo).
func marketplaceName() string {
	parts := strings.Split(marketplaceRepo, "/")
	return parts[len(parts)-1]
}

// manualMarketplaceInstructions returns lines for users without the gh CLI.
func manualMarketplaceInstructions(cause error) []string {
	return []string{
		cause.Error() + "; then run:",
		fmt.Sprintf("  gh repo clone %s ~/.copilot/%s/%s -- --depth 1",
			marketplaceRepo, marketplacesSubdir, marketplaceName()),
		fmt.Sprintf("  copilot plugin marketplace add ~/.copilot/%s/%s",
			marketplacesSubdir, marketplaceName()),
		installHint(),
	}
}
