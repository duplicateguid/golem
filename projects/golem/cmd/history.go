package cmd

import (
	"os"
	"strings"

	"github.com/duplicateguid/golem/projects/golem/internal/cmdrunner"
	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/stats"
)

// useHistory makes build, deploy and test save their times, unless the user
// turned that off or this is CI, whose machines are thrown away.
func useHistory(args []string) {
	if preflight.IsCI() || !config.SaveStats() {
		return
	}
	workDir, err := os.Getwd()
	if err != nil {
		return
	}
	h := stats.NewHistory(stats.Dir(), workDir, commandName(args), Version)
	h.Prepare = config.EnsureConfigDir
	cmdrunner.UseHistory(h)
}

// commandName is the command that args run, without flags and arguments, such
// as "build go".
func commandName(args []string) string {
	found, _, err := rootCmd.Find(args)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(found.CommandPath(), rootCmd.Name()+" ")
}
