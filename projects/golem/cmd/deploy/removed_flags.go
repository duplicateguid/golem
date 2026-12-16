package deploy

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

// removedFlags maps a removed deploy flag to the guidance that replaces
// it.
//
// A removed flag is not the same thing as a flag that never existed. Cobra
// cannot tell them apart — it reports both as "unknown flag" — so anyone
// upgrading a working pipeline is told their command is malformed rather than
// that the mechanism moved. The whole point of removing --overrides instead of
// deprecating it is to force the move to named profiles, and that only works if
// the removal names its own replacement at the moment it bites.
var removedFlags = map[string]string{
	"overrides": "use --profile <name> instead: override files now live in " +
		"chart-overrides/<cluster>/default/<chart>-overrides.yaml and " +
		"chart-overrides/<cluster>/<profile>/<chart>-overrides.yaml, applied in " +
		"that order as helm -f arguments",
}

// unknownFlagPrefix is the prefix pflag uses when it rejects a long flag it does
// not recognise.
const unknownFlagPrefix = "unknown flag: --"

// removedFlagError rewrites a flag-parse failure that names a removed flag
// into an error that points at its replacement. Every other parse error is
// returned untouched.
//
// Installed on the deploy command, which cobra consults for the whole deploy
// sub-tree via Command.FlagErrorFunc's parent walk.
func removedFlagError(_ *cobra.Command, err error) error {
	name, ok := removedFlagName(err)
	if !ok {
		return err
	}
	guidance, removed := removedFlags[name]
	if !removed {
		return err
	}
	// The message deliberately does not start with the flag name: the error
	// renderer sentence-cases the first character, which would print
	// "--Overrides" and name a flag that never existed.
	return fmt.Errorf("the --%s flag has been removed — %s", name, guidance)
}

// removedFlagName extracts the long flag name from a pflag unknown-flag error,
// reporting false for any other error.
func removedFlagName(err error) (string, bool) {
	if err == nil {
		return "", false
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, unknownFlagPrefix) {
		return "", false
	}
	name := strings.TrimPrefix(msg, unknownFlagPrefix)
	// pflag reports "--name" for both "--name" and "--name=value".
	if name == "" {
		return "", false
	}
	return name, true
}

// removedFlagNames lists the removed flags in a stable order, for tests and
// documentation.
func removedFlagNames() []string {
	names := make([]string, 0, len(removedFlags))
	for name := range removedFlags {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
