// Command golem-cluster is the Golem plugin behind `gol cluster`.
package main

import (
	_ "embed"
	"os"

	"github.com/duplicateguid/golem/projects/golem-cluster/cmd"
)

// versionYAML is the plugin's own version.yaml, not the repository's.
//
//go:embed version.yaml
var versionYAML []byte

func main() {
	os.Exit(cmd.Execute(cmd.ParseVersionYAML(versionYAML)))
}
