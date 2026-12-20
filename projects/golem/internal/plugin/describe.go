package plugin

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/charmbracelet/log"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/index"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/store"
	"github.com/duplicateguid/golem/projects/golem/internal/plugin/vrange"
)

// A plugin whose manifest says `describe: true` is asked for its commands
// once, after an explicit install or update places a version (§9.2), and the
// answer is cached beside that version. The answer feeds help and completion
// only: flag parsing stays with the plugin. The plugin is untrusted input:
// its answer is bounded in size and time, every name in it is checked, and a
// plugin that hangs, crashes or prints garbage falls back to its manifest.

const (
	// DescribeArg is the argument a plugin is asked to describe itself with.
	DescribeArg = "__golem-describe"
	// DescribeProtocol is the protocol a describe document must name.
	DescribeProtocol = "golem.udit.ca/describe/v1"
	// EnvDescribe is set to 1 in the environment of a describe call.
	EnvDescribe = "GOLEM_DESCRIBE"

	describeMaxBytes   = 1 << 20
	describeCacheMax   = 2 * describeMaxBytes // the largest cache file written or read
	describeStderrMax  = 4 << 10
	describeMaxDepth   = 3
	describeMaxNodes   = 500
	describeMaxFlags   = 100
	describeMaxValues  = 100
	describeMaxName    = 64
	describeMaxText    = 200
	describeCacheSchem = 1

	completionNone    = "none"
	completionFiles   = "files"
	completionDirs    = "dirs"
	completionStatic  = "static"
	completionDynamic = "dynamic"

	errFmtDescribe = "%w: %w"

	// DescribeStatusOK and DescribeStatusFailed are the describe statuses
	// `gol plugin list` shows beside static (§4.7).
	DescribeStatusOK     = store.DescribeOK
	DescribeStatusFailed = store.DescribeFailed
)

// describeTimeout bounds a describe call, and describeWaitDelay how long its
// output pipes may outlive a killed process; variables for tests.
var (
	describeTimeout   = 5 * time.Second
	describeWaitDelay = time.Second
)

// ErrDescribe is a describe call that did not produce a usable document.
var ErrDescribe = errors.New("plugin did not describe itself")

// describedNameRe is the form of a described command or flag name: it can
// be neither a path nor a flag.
var describedNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// reservedFlagNames are the flags Cobra defines on every command.
var reservedFlagNames = map[string]bool{"help": true, "version": true}

// reservedShorthands are the shorthands of those flags.
var reservedShorthands = map[string]bool{"h": true, "v": true}

var describedFlagTypes = map[string]bool{
	"bool": true, "string": true, "int": true, "float": true, "duration": true, "stringSlice": true,
}

var completionKinds = map[string]bool{
	completionNone: true, completionFiles: true, completionDirs: true, completionStatic: true, completionDynamic: true,
}

// DescribeDoc is a plugin's description of its commands (§9.2).
type DescribeDoc struct {
	Protocol     string             `json:"protocol"`
	Name         string             `json:"name"`
	Version      string             `json:"version"`
	GolemVersion string             `json:"golemVersion,omitempty"`
	Commands     []DescribedCommand `json:"commands"`
}

// DescribedCommand is one command of a describe document.
type DescribedCommand struct {
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Default     bool               `json:"default"`
	Args        *DescribedArgs     `json:"args,omitempty"`
	Flags       []DescribedFlag    `json:"flags"`
	Commands    []DescribedCommand `json:"commands"`
}

// DescribedArgs are a command's positional arguments.
type DescribedArgs struct {
	Min        int         `json:"min"`
	Max        int         `json:"max"`
	Completion *Completion `json:"completion,omitempty"`
}

// DescribedFlag is one flag of a described command.
type DescribedFlag struct {
	Name        string      `json:"name"`
	Shorthand   string      `json:"shorthand,omitempty"`
	Type        string      `json:"type"`
	Description string      `json:"description"`
	Default     string      `json:"default"`
	Completion  *Completion `json:"completion,omitempty"`
}

// Completion says how an argument or flag value completes.
type Completion struct {
	Kind   string   `json:"kind"`
	Values []string `json:"values,omitempty"`
}

// describeCache is the file kept beside a version (§7.1): the document, and
// the version and binary it came from, so that it is never trusted for
// another.
type describeCache struct {
	Schema   int          `json:"schema"`
	Version  string       `json:"version"`
	SHA256   string       `json:"sha256"`
	Size     int64        `json:"size"`
	ModTime  int64        `json:"modTime"`
	Document *DescribeDoc `json:"document"`
}

// describeRunFn runs a describe call; a variable for tests.
var describeRunFn = runDescribe

// runDescribe runs binary with DescribeArg and returns what it printed, at
// most describeMaxBytes. It fails on a non-zero exit, a timeout or more
// output than that.
func runDescribe(binary, dir string, env []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), describeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, DescribeArg)
	cmd.Dir = dir
	cmd.Env = env
	cmd.WaitDelay = describeWaitDelay
	stdout := &cappedBuffer{limit: describeMaxBytes}
	stderr := &cappedBuffer{limit: describeStderrMax}
	cmd.Stdout, cmd.Stderr = stdout, stderr // stdin stays nil: the null device
	err := cmd.Run()
	if text := strings.TrimSpace(stderr.String()); text != "" {
		log.Debug("describe stderr", "binary", binary, "stderr", text)
	}
	switch {
	case ctx.Err() != nil:
		return nil, fmt.Errorf("no answer within %s", describeTimeout)
	case err != nil:
		return nil, err
	case stdout.overflow:
		return nil, fmt.Errorf("output over %d bytes", describeMaxBytes)
	}
	return stdout.Bytes(), nil
}

// cappedBuffer keeps the first limit bytes written to it and drops the rest,
// so a plugin cannot make golem hold more than that. It holds its buffer in a
// field: an embedded bytes.Buffer would lend it ReadFrom, which io.Copy
// prefers to Write, and the cap would be skipped.
type cappedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	room := b.limit - b.buf.Len()
	if len(p) > room {
		b.overflow = true
		if room > 0 {
			_, _ = b.buf.Write(p[:room])
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

// Bytes is what was kept.
func (b *cappedBuffer) Bytes() []byte { return b.buf.Bytes() }

// String is what was kept, as text.
func (b *cappedBuffer) String() string { return b.buf.String() }

// describeEnv is the plugin environment of a describe call.
func describeEnv(p *DiscoveredPlugin) []string {
	env := buildEnvVars(p, ExecutionEnv{GolemVersion: index.CLIVersion, ConfigDir: config.ConfigDir()})
	return append(append(os.Environ(), env...), EnvDescribe+"=1")
}

// Describe asks p for its commands and checks the answer.
func Describe(p *DiscoveredPlugin) (*DescribeDoc, error) {
	out, err := describeRunFn(p.BinaryPath, p.Dir, describeEnv(p))
	if err != nil {
		return nil, fmt.Errorf(errFmtDescribe, ErrDescribe, err)
	}
	doc, err := parseDescribe(out, p.Manifest)
	if err != nil {
		return nil, fmt.Errorf(errFmtDescribe, ErrDescribe, err)
	}
	return doc, nil
}

// parseDescribe reads a describe document and checks it against m.
func parseDescribe(out []byte, m *PluginManifest) (*DescribeDoc, error) {
	var doc DescribeDoc
	dec := json.NewDecoder(bytes.NewReader(out))
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("output is not a describe document: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("output continues after the describe document")
	}
	if err := checkDocHeader(&doc, m); err != nil {
		return nil, err
	}
	nodes := 0
	if err := checkCommands(doc.Commands, 1, &nodes); err != nil {
		return nil, err
	}
	return &doc, nil
}

func checkDocHeader(doc *DescribeDoc, m *PluginManifest) error {
	switch {
	case doc.Protocol != DescribeProtocol:
		return fmt.Errorf("protocol %q, want %q", clip(doc.Protocol), DescribeProtocol)
	case doc.Name != m.Name:
		return fmt.Errorf("it names itself %q, but its manifest says %q", clip(doc.Name), m.Name)
	case doc.Version != m.Version:
		return fmt.Errorf("it says version %q, but its manifest says %q", clip(doc.Version), m.Version)
	}
	if doc.GolemVersion != "" {
		if _, err := vrange.Parse(doc.GolemVersion); err != nil {
			return fmt.Errorf("golemVersion: %w", err)
		}
	}
	return nil
}

// checkCommands checks one level of commands, at depth, and below it; nodes
// counts the commands seen so far.
func checkCommands(cmds []DescribedCommand, depth int, nodes *int) error {
	if len(cmds) > 0 && depth > describeMaxDepth {
		return fmt.Errorf("commands nest deeper than %d", describeMaxDepth)
	}
	seen := map[string]bool{}
	defaults := 0
	for i := range cmds {
		c := &cmds[i]
		*nodes++
		if *nodes > describeMaxNodes {
			return fmt.Errorf("more than %d commands", describeMaxNodes)
		}
		if err := checkCommand(c, seen); err != nil {
			return err
		}
		if c.Default {
			defaults++
		}
		if err := checkCommands(c.Commands, depth+1, nodes); err != nil {
			return fmt.Errorf("%s: %w", c.Name, err)
		}
	}
	if defaults > 1 {
		return errors.New("more than one default command")
	}
	return nil
}

func checkCommand(c *DescribedCommand, seen map[string]bool) error {
	if err := checkName("command", c.Name); err != nil {
		return err
	}
	if seen[c.Name] {
		return fmt.Errorf("command %q is described twice", c.Name)
	}
	seen[c.Name] = true
	c.Description = cleanText(c.Description)
	if err := checkArgs(c.Args); err != nil {
		return fmt.Errorf("%s: %w", c.Name, err)
	}
	if err := checkFlags(c.Flags); err != nil {
		return fmt.Errorf("%s: %w", c.Name, err)
	}
	return nil
}

func checkName(what, name string) error {
	if len(name) > describeMaxName || !describedNameRe.MatchString(name) {
		return fmt.Errorf("%s name %q is not lower-case letters, digits and '-'", what, clip(name))
	}
	return nil
}

func checkArgs(a *DescribedArgs) error {
	if a == nil {
		return nil
	}
	if a.Min < 0 || (a.Max != -1 && a.Max < a.Min) {
		return fmt.Errorf("args min %d, max %d", a.Min, a.Max)
	}
	return checkCompletion(a.Completion)
}

func checkFlags(flags []DescribedFlag) error {
	if len(flags) > describeMaxFlags {
		return fmt.Errorf("more than %d flags", describeMaxFlags)
	}
	names, shorts := map[string]bool{}, map[string]bool{}
	for i := range flags {
		f := &flags[i]
		if err := checkFlag(f); err != nil {
			return err
		}
		if names[f.Name] || (f.Shorthand != "" && shorts[f.Shorthand]) {
			return fmt.Errorf("flag %q is described twice", f.Name)
		}
		names[f.Name], shorts[f.Shorthand] = true, f.Shorthand != ""
	}
	return nil
}

func checkFlag(f *DescribedFlag) error {
	if err := checkName("flag", f.Name); err != nil {
		return err
	}
	if reservedFlagNames[f.Name] {
		return fmt.Errorf("flag %q is golem's own", f.Name)
	}
	if !validShorthand(f.Shorthand) {
		return fmt.Errorf("flag %q: shorthand %q is not one letter or digit of its own", f.Name, clip(f.Shorthand))
	}
	if !describedFlagTypes[f.Type] {
		return fmt.Errorf("flag %q: type %q", f.Name, clip(f.Type))
	}
	f.Description, f.Default = cleanText(f.Description), cleanText(f.Default)
	return checkCompletion(f.Completion)
}

func validShorthand(s string) bool {
	if s == "" {
		return true
	}
	if len(s) != 1 || reservedShorthands[s] {
		return false
	}
	c := s[0]
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func checkCompletion(c *Completion) error {
	if c == nil {
		return nil
	}
	if !completionKinds[c.Kind] {
		return fmt.Errorf("completion kind %q", clip(c.Kind))
	}
	if c.Kind != completionStatic {
		c.Values = nil
		return nil
	}
	if len(c.Values) > describeMaxValues {
		return fmt.Errorf("more than %d completion values", describeMaxValues)
	}
	for _, v := range c.Values {
		if !validCompletionValue(v) {
			return fmt.Errorf("completion value %q is empty, flag-like, path-like or not printable", clip(v))
		}
	}
	return nil
}

// validCompletionValue refuses a value the shell could take for a flag or a
// path, or that would break the completion protocol.
func validCompletionValue(v string) bool {
	if v == "" || len(v) > describeMaxText || strings.HasPrefix(v, "-") || strings.ContainsAny(v, `/\`) {
		return false
	}
	for _, r := range v {
		if !unicode.IsPrint(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

// cleanText is s with what is not printable dropped, on one line and at most
// describeMaxText runes: a description cannot move the cursor or recolour a
// terminal.
func cleanText(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n == describeMaxText {
			break
		}
		if unicode.IsPrint(r) {
			b.WriteRune(r)
			n++
		}
	}
	return b.String()
}

// clip is s cleaned for an error message.
func clip(s string) string { return cleanText(s) }

// fileFingerprint is the sha256 of path, with its size and modification time.
func fileFingerprint(path string) (sum string, info os.FileInfo, err error) {
	info, err = os.Stat(path)
	if err != nil {
		return "", nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", nil, err
	}
	return hex.EncodeToString(h.Sum(nil)), info, nil
}

// encodeDescribeCache is the cache file of doc, described by binary.
func encodeDescribeCache(doc *DescribeDoc, binary string) ([]byte, error) {
	sum, info, err := fileFingerprint(binary)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // `<`, `>` and `&` stay one byte each
	err = enc.Encode(describeCache{
		Schema: describeCacheSchem, Version: doc.Version, SHA256: sum,
		Size: info.Size(), ModTime: info.ModTime().UnixNano(), Document: doc,
	})
	if err != nil {
		return nil, err
	}
	if buf.Len() > describeCacheMax {
		return nil, fmt.Errorf("the describe cache would be %d bytes, over %d", buf.Len(), describeCacheMax)
	}
	return buf.Bytes(), nil
}

// LoadDescribed reads the describe cache of version of name, for the binary
// that runs. It returns nil when there is none, or when it was written for
// another version or other bytes (§9.5). The binary is hashed again only when
// its size or modification time changed.
func LoadDescribed(s *store.Store, name, version, binary string, m *PluginManifest) *DescribeDoc {
	path, err := s.DescribePath(name, version)
	if err != nil {
		return nil
	}
	data, err := readCapped(path, describeCacheMax)
	if err != nil {
		return nil
	}
	var c describeCache
	if json.Unmarshal(data, &c) != nil || c.Schema != describeCacheSchem || c.Version != version || c.Document == nil {
		return nil
	}
	if !sameBinary(c, binary) {
		return nil
	}
	if checkDocHeader(c.Document, m) != nil {
		return nil
	}
	nodes := 0
	if checkCommands(c.Document.Commands, 1, &nodes) != nil {
		return nil
	}
	return c.Document
}

// sameBinary reports whether binary is the file the cache c was written for.
func sameBinary(c describeCache, binary string) bool {
	info, err := os.Stat(binary)
	if err != nil {
		return false
	}
	if info.Size() == c.Size && info.ModTime().UnixNano() == c.ModTime {
		return true
	}
	sum, _, err := fileFingerprint(binary)
	return err == nil && sum == c.SHA256
}

// readCapped reads the regular file at path, refusing a file over limit
// bytes, a link, a FIFO or a device. The file is not followed and its open
// does not block, so a plugin's directory cannot hang start-up or lend it
// another file's bytes.
func readCapped(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0) //nolint:gosec // a path the store built, checked above and again below
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if opened, statErr := f.Stat(); statErr != nil || !os.SameFile(info, opened) {
		return nil, fmt.Errorf("%s changed while it was opened", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is over %d bytes", path, limit)
	}
	return data, nil
}

// describeWarn receives the warning of a failed describe; a variable for
// tests.
var describeWarn = func(msg string) { log.Warn(msg) }

// describePlaced asks the version of name an explicit install or update just
// placed to describe itself, after the store's lock is released, and records
// the outcome (§9.2). It never fails the install, and it never runs a plugin
// the user did not add: one `gol plugin sync` took in runs only in its
// workspace (§8.9), so it keeps its manifest.
func describePlaced(pluginDir, name, version string) {
	s, err := store.Open(StoreDirFor(pluginDir))
	if err != nil {
		return
	}
	st, err := s.State()
	p := st.Plugin(name)
	if err != nil || p == nil || !p.Enabled || p.WorkspaceOnly || p.Versions[version] == nil {
		return
	}
	dp, err := discoverVersion(s.VersionDir(name, version), name, p, version)
	if err != nil || !dp.Manifest.Describe {
		return
	}
	status, data := describeOutcome(dp)
	if err := s.SetDescribe(name, version, status, data); err != nil {
		log.Debug("recording describe status", "plugin", name, "version", version, "error", err)
	}
}

// describeOutcome runs the describe call of dp and returns the status to
// record, with the cache to write for an answer.
func describeOutcome(dp *DiscoveredPlugin) (string, []byte) {
	doc, err := Describe(dp)
	if err == nil {
		data, encErr := encodeDescribeCache(doc, dp.BinaryPath)
		if encErr == nil {
			return store.DescribeOK, data
		}
		err = encErr
	}
	describeWarn(fmt.Sprintf("%s %s did not describe itself (%v); using its manifest",
		dp.Manifest.Name, dp.Manifest.Version, err))
	return store.DescribeFailed, nil
}
