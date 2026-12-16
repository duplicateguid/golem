// Package ident holds the host CLI's names, so a product rename touches one
// place.
package ident

const (
	// CLI is the host command's name.
	CLI = "gol"
	// Plugin is this plugin's name, and so the subcommand it adds to CLI.
	Plugin = "cluster"
	// Command is how the user invokes this plugin.
	Command = CLI + " " + Plugin
	// EnvConfigDir names the config directory the host hands to plugins.
	EnvConfigDir = "GOLEM_CONFIG_DIR"
)
