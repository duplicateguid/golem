package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// The self-description protocol: `gol` runs `<plugin> __golem-describe` and
// reads one JSON document from stdout. This plugin has no subcommands, so the
// document is its identity and an empty command list.
const (
	describeArg      = "__golem-describe"
	describeProtocol = "golem.udit.ca/describe/v1"

	manifestName = "name"

	msgNoManifestField = "plugin.yaml has no top-level %q"
	msgNoVersionField  = "version.yaml has no number under %q"
)

var versionKeys = []string{"major", "minor", "patch"}

// manifestYAML is the plugin's plugin.yaml, which the describe call reports
// the name from.
//
//go:embed plugin.yaml
var manifestYAML []byte

// versionYAML is the plugin's version.yaml, which the describe call reports
// the version from: the build stamps plugin.yaml after the binary is
// compiled, so the embedded plugin.yaml may still hold the version before it.
//
//go:embed version.yaml
var versionYAML []byte

// init answers the describe call before main parses anything, so it never
// reaches the plugin screen or the plain tables.
func init() {
	if code, handled := describeMain(os.Args[1:], manifestYAML, versionYAML, os.Stdout, os.Stderr); handled {
		os.Exit(code)
	}
}

type describeDoc struct {
	Protocol string   `json:"protocol"`
	Name     string   `json:"name"`
	Version  string   `json:"version"`
	Commands []string `json:"commands"`
}

// describeMain answers the describe call when args begins with it. handled
// reports whether it did; code is the process exit status in that case.
func describeMain(args []string, manifest, versionYAML []byte, stdout, stderr io.Writer) (code int, handled bool) {
	if len(args) == 0 || args[0] != describeArg {
		return 0, false
	}
	if err := writeDescribe(stdout, manifest, versionYAML); err != nil {
		_, _ = fmt.Fprintf(stderr, "Error: %v\n", err)
		return exitFailed, true
	}
	return exitOK, true
}

func writeDescribe(w io.Writer, manifest, versionYAML []byte) error {
	name, err := manifestField(manifest, manifestName)
	if err != nil {
		return err
	}
	version, err := versionFromYAML(versionYAML)
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(describeDoc{
		Protocol: describeProtocol,
		Name:     name,
		Version:  version,
		Commands: []string{},
	})
}

// manifestField reads a top-level scalar of plugin.yaml.
func manifestField(manifest []byte, key string) (string, error) {
	if value, ok := topLevelScalar(manifest, key); ok {
		return value, nil
	}
	return "", fmt.Errorf(msgNoManifestField, key)
}

// versionFromYAML renders a version.yaml (major, minor and patch numbers) as
// "X.Y.Z".
func versionFromYAML(raw []byte) (string, error) {
	parts := make([]string, 0, len(versionKeys))
	for _, key := range versionKeys {
		value, ok := topLevelScalar(raw, key)
		if n, err := strconv.Atoi(value); !ok || err != nil || n < 0 {
			return "", fmt.Errorf(msgNoVersionField, key)
		}
		parts = append(parts, value)
	}
	return strings.Join(parts, "."), nil
}

// topLevelScalar reads the scalar of a top-level key of a YAML file.
func topLevelScalar(raw []byte, key string) (string, bool) {
	prefix := key + ":"
	for _, line := range strings.Split(string(raw), "\n") {
		rest, ok := strings.CutPrefix(line, prefix)
		if !ok {
			continue
		}
		if value := scalar(rest); value != "" {
			return value, true
		}
	}
	return "", false
}

// scalar trims a YAML scalar: a trailing comment and one pair of quotes.
func scalar(raw string) string {
	if i := strings.Index(raw, " #"); i >= 0 {
		raw = raw[:i]
	}
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && (raw[0] == '"' || raw[0] == '\'') && raw[len(raw)-1] == raw[0] {
		raw = raw[1 : len(raw)-1]
	}
	return raw
}
