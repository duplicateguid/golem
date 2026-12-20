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

// manifestYAML is the plugin's plugin.yaml, which the describe call reports
// the name from. The version it reports is versionYAML's: the build stamps
// plugin.yaml after the binary is compiled.
//
//go:embed plugin.yaml
var manifestYAML []byte

func main() {
	if code, ok := cmd.Describe(os.Args[1:], manifestYAML, versionYAML, os.Stdout, os.Stderr); ok {
		os.Exit(code)
	}
	os.Exit(cmd.Execute(cmd.ParseVersionYAML(versionYAML)))
}
