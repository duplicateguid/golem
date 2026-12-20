package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

type branchInfo struct {
	name     string
	upstream string
	ahead    int
	behind   int
	// gone records that the upstream ref no longer exists on the remote —
	// the normal end of a merged pull request. It is tracked separately from
	// upstream because git does NOT clear the upstream field in that case:
	// branch.<name>.merge stays in the config, so %(upstream:short) still
	// resolves to a name. It is the ref that is missing, not the
	// configuration, which is why git reports it in the track field instead.
	gone bool
}

type updateStatus int

const (
	statusUpdated updateStatus = iota
	statusUpToDate
	statusSkipped
	statusNoUpstream
	statusGone
	statusError
)

var (
	colorReset  = "\033[0m"
	colorGreen  = "\033[32m"
	colorYellow = "\033[33m"
	colorGray   = "\033[90m"
)

func main() {
	if code, ok := describeMain(os.Args[1:], manifestYAML, versionYAML, os.Stdout, os.Stderr); ok {
		os.Exit(code)
	}
	remote := flag.String("remote", "origin", "Remote name to fetch from")
	prune := flag.Bool("prune", false, "Prune remote-tracking branches that no longer exist")
	dryRun := flag.Bool("dry-run", false, "Show what would be updated without making changes")
	flag.Parse()

	verbose := os.Getenv("GOLEM_VERBOSE") == "true"

	if !isTerminal() {
		colorReset = ""
		colorGreen = ""
		colorYellow = ""
		colorGray = ""
	}

	if err := run(*remote, *prune, *dryRun, verbose); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func isTerminal() bool {
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func run(remote string, prune, dryRun, verbose bool) error {
	if err := fetchRemote(remote, prune); err != nil {
		return err
	}

	currentBranch, err := getCurrentBranch()
	if err != nil {
		return fmt.Errorf("getting current branch: %w", err)
	}

	if verbose {
		_, _ = fmt.Fprintf(os.Stderr, "debug: current branch is %s\n", currentBranch)
	}

	branches, err := getBranches()
	if err != nil {
		return fmt.Errorf("listing branches: %w", err)
	}

	fmt.Println()

	counts := tallyResults(branches, currentBranch, dryRun)

	fmt.Printf("\nSummary: %d updated, %d up to date, %d skipped, %d gone, %d no upstream, %d errors\n",
		counts[statusUpdated], counts[statusUpToDate],
		counts[statusSkipped], counts[statusGone],
		counts[statusNoUpstream], counts[statusError])

	if counts[statusError] > 0 {
		return fmt.Errorf("%d branch(es) failed to update", counts[statusError])
	}

	return nil
}

func tallyResults(branches []branchInfo, currentBranch string, dryRun bool) map[updateStatus]int {
	counts := map[updateStatus]int{
		statusUpdated:    0,
		statusUpToDate:   0,
		statusSkipped:    0,
		statusNoUpstream: 0,
		statusGone:       0,
		statusError:      0,
	}

	for _, b := range branches {
		res := updateBranch(b, currentBranch, dryRun)
		counts[res]++
	}

	return counts
}

func fetchRemote(remote string, prune bool) error {
	fmt.Printf("Fetching from %s...\n", remote)

	args := []string{"fetch", remote}
	if prune {
		args = []string{"fetch", "--prune", remote}
	}

	cmd := exec.Command("git", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git fetch failed: %w", err)
	}

	return nil
}

func getCurrentBranch() (string, error) {
	output, err := runGitFn("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(output), nil
}

func getBranches() ([]branchInfo, error) {
	format := "%(refname:short)|%(upstream:short)|%(upstream:track)"
	output, err := runGitFn("for-each-ref", "--format="+format, "refs/heads/")
	if err != nil {
		return nil, err
	}

	var branches []branchInfo
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		if line == "" {
			continue
		}
		branches = append(branches, parseBranchLine(line))
	}

	return branches, nil
}

func parseBranchLine(line string) branchInfo {
	parts := strings.SplitN(line, "|", 3)
	b := branchInfo{name: parts[0]}

	if len(parts) > 1 {
		b.upstream = parts[1]
	}
	if len(parts) > 2 {
		b.ahead, b.behind, b.gone = parseTrackInfo(parts[2])
	}

	return b
}

var (
	aheadRe  = regexp.MustCompile(`ahead (\d+)`)
	behindRe = regexp.MustCompile(`behind (\d+)`)
	goneRe   = regexp.MustCompile(`\[gone\]`)
)

// parseTrackInfo reads git's %(upstream:track) field.
//
// git emits "[gone]" — and nothing else — when the upstream ref has been
// deleted. That matches neither the ahead nor the behind pattern, so before
// gone was returned here both counters fell through to 0 and the caller read
// "0 behind" as convergence: a branch whose remote had been deleted was
// reported as already up to date with a ref that no longer existed. A missing
// upstream is not a synchronised upstream, so it needs its own answer rather
// than the absence of the other two.
func parseTrackInfo(track string) (ahead, behind int, gone bool) {
	if m := aheadRe.FindStringSubmatch(track); len(m) > 1 {
		ahead, _ = strconv.Atoi(m[1])
	}
	if m := behindRe.FindStringSubmatch(track); len(m) > 1 {
		behind, _ = strconv.Atoi(m[1])
	}

	return ahead, behind, goneRe.MatchString(track)
}

func updateBranch(b branchInfo, currentBranch string, dryRun bool) updateStatus {
	if b.upstream == "" {
		printBranch(b.name, colorGray, "-", "no upstream tracking branch")
		return statusNoUpstream
	}

	// Must precede the behind == 0 test below. A gone upstream reports 0 ahead
	// and 0 behind, so that test would classify it as up to date.
	if b.gone {
		msg := fmt.Sprintf("upstream %s is gone (safe to delete)", b.upstream)
		printBranch(b.name, colorYellow, "-", msg)
		return statusGone
	}

	if b.ahead > 0 && b.behind > 0 {
		msg := fmt.Sprintf("diverged (%d ahead, %d behind) — skipped", b.ahead, b.behind)
		printBranch(b.name, colorYellow, "⚠", msg)
		return statusSkipped
	}

	if b.behind == 0 {
		printBranch(b.name, colorGray, "·", "already up to date")
		return statusUpToDate
	}

	return fastForwardBranch(b, currentBranch, dryRun)
}

func fastForwardBranch(b branchInfo, currentBranch string, dryRun bool) updateStatus {
	detail := fmt.Sprintf("%d behind → fast-forwarded", b.behind)

	if dryRun {
		printBranch(b.name, colorGreen, "✓", "would update ("+detail+")")
		return statusUpdated
	}

	var err error
	if b.name == currentBranch {
		_, err = runGitFn("pull", "--ff-only")
	} else {
		_, err = runGitFn("branch", "-f", b.name, b.upstream)
	}

	if err != nil {
		printBranch(b.name, colorYellow, "⚠", fmt.Sprintf("failed to update: %v", err))
		return statusError
	}

	printBranch(b.name, colorGreen, "✓", "updated ("+detail+")")
	return statusUpdated
}

func printBranch(name, color, symbol, message string) {
	fmt.Printf("  %-20s %s%s %s%s\n", name, color, symbol, message, colorReset)
}

var runGitFn = runGitImpl

func runGitImpl(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %s (%w)",
			strings.Join(args, " "), strings.TrimSpace(string(out)), err)
	}
	return string(out), nil
}
