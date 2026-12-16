package cmd

import (
	"fmt"
	"strings"
)

// relocatedToPlugin names the commands core no longer provides; the
// first-party plugin of the same name does.
var relocatedToPlugin = []string{"cluster"}

const relocatedHintFmt = "%w\n\nThe %s command is now a plugin. Install it with:\n  gol plugin install %s"

// withPluginHint tells the user how to get a relocated command back when err is
// Cobra's rejection of it. An installed plugin registers the command, so Cobra
// only rejects the name when there is none. Matching the rejection, rather than
// registering a stand-in command, keeps the name free for the plugin and runs
// no pre-run hook (auto-update, preflight) for a command that cannot run.
func withPluginHint(err error) error {
	for _, name := range relocatedToPlugin {
		if strings.HasPrefix(err.Error(), fmt.Sprintf("unknown command %q for %q", name, rootCmd.Name())) {
			return fmt.Errorf(relocatedHintFmt, err, name, name)
		}
	}
	return err
}
