package install

import (
	"path/filepath"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/globalcfg"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/profile"
)

// ShellSetup is the one-time shell change a user must make by hand for their
// shell to find aqua's tools. Golem never writes shell files: it prints these
// lines and names the file they belong in.
type ShellSetup struct {
	// File is the startup file of the shell in $SHELL; "" when the shell is
	// not bash, zsh or fish (Lines are then POSIX).
	File string
	// Lines are the lines to add, in order; empty when nothing is missing.
	Lines []string
}

// Needed reports whether the user has anything to add.
func (s ShellSetup) Needed() bool { return len(s.Lines) > 0 }

// ShellInput is what [PlanShellSetup] checks.
type ShellInput struct {
	// Home and Shell ($SHELL) pick the startup file and its syntax.
	Home, Shell string
	// PathEnv is the current PATH.
	PathEnv string
	// BinDir is aqua's bin dir, which must be on PATH.
	BinDir string
	// Paths are the resolved global config and policy; each not taken from
	// the environment needs an export.
	Paths globalcfg.Paths
	// GlobalConflict and PolicyConflict mean aqua's settings file names a
	// different file and a note already tells the user which export to
	// keep, so no conflicting export line is offered here.
	GlobalConflict, PolicyConflict bool
}

// PlanShellSetup returns the lines missing from the current environment:
// aqua's bin dir on PATH, AQUA_GLOBAL_CONFIG naming the global config, and
// AQUA_POLICY_CONFIG naming the policy (aqua reads neither file otherwise).
func PlanShellSetup(in ShellInput) ShellSetup {
	sh, known := profile.ShellFromEnv(in.Shell)
	fish := known && sh == profile.Fish
	var s ShellSetup
	if known && in.Home != "" {
		s.File = sh.ProfilePath(in.Home)
	}
	if !pathContains(in.PathEnv, in.BinDir) {
		s.Lines = append(s.Lines, profile.PathLine(fish, in.BinDir))
	}
	if !in.Paths.GlobalFromEnv && !in.GlobalConflict {
		s.Lines = append(s.Lines, profile.ExportLine(fish, envAquaGlobalConfig, in.Paths.GlobalConfig))
	}
	if !in.Paths.PolicyFromEnv && !in.PolicyConflict {
		s.Lines = append(s.Lines, profile.ExportLine(fish, envAquaPolicyConfig, in.Paths.Policy))
	}
	return s
}

// pathContains reports whether dir is an entry of the PATH list pathEnv.
func pathContains(pathEnv, dir string) bool {
	for _, e := range filepath.SplitList(pathEnv) {
		if e != "" && filepath.Clean(e) == filepath.Clean(dir) {
			return true
		}
	}
	return false
}
