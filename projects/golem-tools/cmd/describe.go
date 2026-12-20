package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// The self-description protocol: `gol` runs `<plugin> __golem-describe` and
// reads one JSON document from stdout. The handler runs before any other
// argument handling, so it never reaches a command's action.
const (
	// DescribeArg is the only argument of the describe call.
	DescribeArg = "__golem-describe"

	exitOK     = 0
	exitFailed = 1

	describeProtocol    = "golem.udit.ca/describe/v1"
	describeMaxDepth    = 3
	describeMaxName     = 64
	describeMaxText     = 200
	describeUnlimited   = -1
	describeHelp        = "help"
	describeManifestVer = "version"
	describeManifestNam = "name"

	typeBool        = "bool"
	typeString      = "string"
	typeInt         = "int"
	typeFloat       = "float"
	typeDuration    = "duration"
	typeStringSlice = "stringSlice"

	msgNoManifestField = "plugin.yaml has no top-level %q"
	msgNoVersionField  = "version.yaml has no number under %q"

	describeVersionShort = "v"
)

var (
	versionKeys = []string{"major", "minor", "patch"}

	describeNameRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	describeShortRe = regexp.MustCompile(`^[A-Za-z0-9]$`)
)

type describeDoc struct {
	Protocol string            `json:"protocol"`
	Name     string            `json:"name"`
	Version  string            `json:"version"`
	Commands []describeCommand `json:"commands"`
}

type describeCommand struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Default     bool              `json:"default"`
	Args        *describeArgs     `json:"args,omitempty"`
	Flags       []describeFlag    `json:"flags"`
	Commands    []describeCommand `json:"commands"`
}

type describeArgs struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

type describeFlag struct {
	Name        string `json:"name"`
	Shorthand   string `json:"shorthand,omitempty"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Default     string `json:"default"`
}

// Describe answers the describe call when args is exactly it. handled reports
// whether it was; code is the process exit status in that case. manifest is
// the plugin's own plugin.yaml, which gives the name. The version is the one
// of version.yaml: that is what the build stamps into plugin.yaml after it
// has compiled this binary, so the embedded plugin.yaml may still hold the
// version before it.
func Describe(args []string, manifest, versionYAML []byte, stdout, stderr io.Writer) (code int, handled bool) {
	if len(args) == 0 || args[0] != DescribeArg {
		return 0, false
	}
	if err := writeDescribe(stdout, manifest, versionYAML); err != nil {
		_, _ = fmt.Fprintf(stderr, "Error: %v\n", err)
		return exitFailed, true
	}
	return exitOK, true
}

func writeDescribe(w io.Writer, manifest, versionYAML []byte) error {
	doc, err := buildDescribe(manifest, versionYAML)
	if err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(doc)
}

func buildDescribe(manifest, versionYAML []byte) (describeDoc, error) {
	name, err := manifestField(manifest, describeManifestNam)
	if err != nil {
		return describeDoc{}, err
	}
	version, err := versionFromYAML(versionYAML)
	if err != nil {
		return describeDoc{}, err
	}
	return describeDoc{
		Protocol: describeProtocol,
		Name:     name,
		Version:  version,
		Commands: describeChildren(newRootCmd(&app{}), 1),
	}, nil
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

// describeChildren describes the available subcommands of parent, which sit
// at the given level, down to describeMaxDepth levels.
func describeChildren(parent *cobra.Command, level int) []describeCommand {
	out := []describeCommand{}
	if level > describeMaxDepth {
		return out
	}
	seen := map[string]bool{}
	for _, c := range parent.Commands() {
		name := c.Name()
		if !c.IsAvailableCommand() || !validName(name) || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, describeOne(c, level))
	}
	return out
}

func describeOne(c *cobra.Command, level int) describeCommand {
	desc := sanitizeLine(c.Short, describeMaxText)
	if desc == "" {
		desc = c.Name()
	}
	return describeCommand{
		Name:        c.Name(),
		Description: desc,
		Args:        argsFromUse(c.Use),
		Flags:       describeFlags(c.NonInheritedFlags()),
		Commands:    describeChildren(c, level+1),
	}
}

func validName(name string) bool {
	return len(name) <= describeMaxName && describeNameRe.MatchString(name)
}

// argsFromUse reads the positional-argument bounds off a Use line:
// <required>, [optional] and a trailing "..." for no upper limit.
func argsFromUse(use string) *describeArgs {
	a := &describeArgs{}
	fields := strings.Fields(use)
	if len(fields) > 0 {
		fields = fields[1:]
	}
	for _, f := range fields {
		unlimited := strings.Contains(f, "...")
		switch {
		case strings.HasPrefix(f, "<"):
			a.Min++
			a.Max++
		case strings.HasPrefix(f, "["):
			a.Max++
		default:
			continue
		}
		if unlimited {
			a.Max = describeUnlimited
			break
		}
	}
	return a
}

func describeFlags(set *pflag.FlagSet) []describeFlag {
	out := []describeFlag{}
	seen := map[string]bool{}
	shorts := map[string]bool{}
	set.VisitAll(func(f *pflag.Flag) {
		if f.Hidden || reservedFlag(f.Name) || !validName(f.Name) || seen[f.Name] {
			return
		}
		seen[f.Name] = true
		short := shorthandOf(f, shorts)
		out = append(out, describeFlag{
			Name:        f.Name,
			Shorthand:   short,
			Type:        flagType(f.Value.Type()),
			Description: sanitizeLine(f.Usage, describeMaxText),
			Default:     sanitizeLine(f.DefValue, describeMaxText),
		})
	})
	return out
}

// reservedFlag reports the flags every command has already, which golem
// refuses to take from a plugin: they are left out, not the whole document.
func reservedFlag(name string) bool {
	return name == describeHelp || name == describeManifestVer
}

// shorthandOf is the flag's shorthand when it is a valid, unused one.
func shorthandOf(f *pflag.Flag, used map[string]bool) string {
	s := f.Shorthand
	if !describeShortRe.MatchString(s) || s == "h" || s == describeVersionShort || used[s] {
		return ""
	}
	used[s] = true
	return s
}

// flagType maps a pflag type to the protocol's types.
func flagType(t string) string {
	switch t {
	case typeBool, typeString, typeDuration, typeStringSlice:
		return t
	case "stringArray":
		return typeStringSlice
	case "float32", "float64":
		return typeFloat
	}
	if strings.HasPrefix(t, "int") || strings.HasPrefix(t, "uint") {
		return typeInt
	}
	return typeString
}

// sanitizeLine makes s one printable line of at most limit characters:
// control and other unprintable characters become spaces.
func sanitizeLine(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > limit {
		s = strings.TrimSpace(string([]rune(s)[:limit]))
	}
	return s
}
