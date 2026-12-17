package main

import (
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Every name, repo and path below comes from a document, and so possibly from
// a remote repo. None of them may be read by gol as a flag: names follow
// "--", repos and paths are joined to their flag with "=", and each is
// checked before it is used.

const (
	flagRepo         = "--repo"
	flagForce        = "--force"
	flagDir          = "--dir"
	flagAllowHookSHA = "--allow-hook-sha256"
	flagRemember     = "--remember"
	flagPlugin       = "--plugin"
)

var (
	errNoName  = errors.New("no plugin name")
	errBadName = errors.New("not a plugin name")
	errBadRepo = errors.New("not a repo of the form owner/name")
	errBadDir  = errors.New("the workspace is not an absolute path")
	// errBadRetry also covers a hook with characters that do not show, which
	// gol writes spelled out: its hash is not the one in the retry.
	errBadRetry = errors.New("gol did not offer a retry for exactly this plugin and hook; " +
		"run the install or update from the command line instead")
	errUnknownVerb = errors.New("not an action the screen runs")

	// repoPattern is owner/name as GitHub allows it, never starting with "-".
	repoPattern = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.-]*/[A-Za-z0-9_.][A-Za-z0-9_.-]*$`)
	// namePattern is a plugin name as the core accepts it (spec §4.9 ruling 5).
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

// target is one thing an action applies to: a plugin (with the repo that
// offers it, for an install) or, for sync, a workspace.
type target struct {
	name, repo string
	from, to   string
	how        string // how it will be installed, for the preview
	notes      []string
	warning    string   // shown last in the preview, as a warning
	covered    []string // the plugins a hooks allow was shown to cover
	ifStale    bool     // refresh only what is stale
}

// buildActionArgs are the arguments, without --json, of action on t.
//
// An install from the Available tab passes --repo: a row is one repo's offer,
// so the preview names that repo and the install must take the plugin from
// it. By name alone, a plugin two user repos offer fails with
// ambiguous-plugin, and a shadowed offer would install another repo's plugin
// (spec §1.5, §11.4). An install of a missing required plugin has no repo and
// goes through the index.
func buildActionArgs(action string, t target) ([]string, error) {
	if repoAction(action) {
		return buildRepoArgs(action, t)
	}
	if action == verbSync {
		if !filepath.IsAbs(t.name) {
			return nil, errBadDir
		}
		return []string{cmdPlugin, verbSync, flagDir + "=" + t.name}, nil
	}
	if t.name == "" || strings.HasPrefix(t.name, "-") {
		return nil, errNoName
	}
	var flags []string
	verb := action
	switch action {
	case verbInstall:
		if t.repo != "" {
			if !repoPattern.MatchString(t.repo) {
				return nil, errBadRepo
			}
			flags = []string{flagRepo + "=" + t.repo}
		}
	case verbReinstall:
		verb, flags = verbInstall, []string{flagForce}
	case verbRemove:
		flags = []string{flagYes}
	case verbUpdate, verbEnable, verbDisable, verbRollback:
	default:
		return nil, errUnknownVerb
	}
	args := append([]string{cmdPlugin, verb}, flags...)
	return append(args, argsEnd, t.name), nil
}

// retryArgs checks the retry vector of a consent against the job that met it
// and returns the arguments to run, without --json, and with --remember only
// when always is set.
//
// It must be `plugin install|update`, the verb the job ran, with only the
// job's own flags, --allow-hook-sha256, --remember and --json; at least one
// hash, each of a hook on the screen; the job's --repo, when it had one, which
// must be the consent's repo; and exactly one name, the consent's plugin.
// Anything else is refused, so that allowing a hook can only ever rerun the
// change the user saw, for the plugin and hook text on the screen. A bare
// --allow-hooks is refused too: it allows whatever is downloaded (spec §5.9
// ruling 2).
func retryArgs(c Consent, j job, always bool) ([]string, error) {
	r, verb := c.Retry, coreVerb(j.action)
	if len(r) < 3 || r[0] != cmdPlugin || r[1] != verb ||
		!namePattern.MatchString(c.Plugin) || !repoPattern.MatchString(c.Repo) {
		return nil, errBadRetry
	}
	own := ownFlags(j.args)
	flags, names, err := splitRetry(r[2:], own)
	if err != nil || !slices.Equal(names, []string{c.Plugin}) ||
		!allowsShownHooks(flags, c.hashes) || !keepsRepo(own, flags, c.Repo) {
		return nil, errBadRetry
	}
	if always {
		flags = append(flags, flagRemember)
	}
	args := append([]string{cmdPlugin, verb}, flags...)
	return append(args, argsEnd, c.Plugin), nil
}

// ownFlags are the flags a job ran with, but for those an earlier answer
// added.
func ownFlags(args []string) []string {
	var flags []string
	for _, arg := range args {
		if arg == argsEnd {
			break
		}
		if strings.HasPrefix(arg, "-") && arg != flagRemember && !strings.HasPrefix(arg, flagAllowHookSHA+"=") {
			flags = append(flags, arg)
		}
	}
	return flags
}

// keepsRepo holds when a --repo the job ran with is of the consent's repo and
// is in the retry.
func keepsRepo(own, flags []string, repo string) bool {
	for _, f := range own {
		value, ok := strings.CutPrefix(f, flagRepo+"=")
		if ok && (!strings.EqualFold(value, repo) || !slices.Contains(flags, f)) {
			return false
		}
	}
	return true
}

// allowsShownHooks holds when the retry allows at least one hook, and only
// hooks whose text, as the screen shows it, hashes to an allowed value.
func allowsShownHooks(flags, shown []string) bool {
	allowed := 0
	for _, f := range flags {
		hash, ok := strings.CutPrefix(f, flagAllowHookSHA+"=")
		if !ok {
			continue
		}
		if !slices.Contains(shown, strings.ToLower(hash)) {
			return false
		}
		allowed++
	}
	return allowed > 0
}

// splitRetry separates the flags of a retry, each joined to its value and
// without --json and --remember, from its names. A flag that is neither a hash
// nor one of own is refused.
func splitRetry(args, own []string) (flags, names []string, err error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == argsEnd:
			return flags, append(names, args[i+1:]...), nil
		case !strings.HasPrefix(arg, "-"):
			names = append(names, arg)
		case arg == flagJSON || arg == flagRemember:
		default:
			flag, used, err := joinFlag(args[i:])
			if err != nil || !strings.HasPrefix(flag, flagAllowHookSHA+"=") && !slices.Contains(own, flag) {
				return nil, nil, errBadRetry
			}
			flags = append(flags, flag)
			i += used - 1
		}
	}
	return flags, names, nil
}

// joinFlag reads the flag at the start of args, joined to its value when it
// takes one; used is how many arguments it took.
func joinFlag(args []string) (flag string, used int, err error) {
	name, value, joined := strings.Cut(args[0], "=")
	if name != flagAllowHookSHA && name != flagRepo {
		return args[0], 1, nil
	}
	used = 1
	if !joined {
		if len(args) < 2 {
			return "", 0, errBadRetry
		}
		value, used = args[1], 2
	}
	if value == "" || strings.HasPrefix(value, "-") {
		return "", 0, errBadRetry
	}
	return name + "=" + value, used, nil
}
