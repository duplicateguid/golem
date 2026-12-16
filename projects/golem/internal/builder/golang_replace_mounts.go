package builder

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/charmbracelet/log"
)

// stripLineComment removes a trailing "// ..." comment from a go.mod line.
func stripLineComment(line string) string {
	if i := strings.Index(line, "//"); i >= 0 {
		return line[:i]
	}
	return line
}

// localReplacePath extracts a local filesystem replacement path from a single
// go.mod line. It returns the right-hand side of a `replace ... => <path>`
// directive when that path is a relative filesystem path (begins with "./" or
// "../"); otherwise it returns "". Module-version replacements (e.g.
// `=> example.com/other v1.2.3`) and absolute paths are intentionally ignored:
// only relative siblings can be mapped portably into the build container.
func localReplacePath(line string) string {
	_, after, ok := strings.Cut(line, "=>")
	if !ok {
		return ""
	}
	fields := strings.Fields(after)
	if len(fields) == 0 {
		return ""
	}
	p := fields[0]
	if strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") {
		return p
	}
	return ""
}

// parseLocalReplaceTargets reads go.mod and returns the relative filesystem
// paths of all local `replace` directives (single-line and block forms).
// Comments are stripped first; in a well-formed go.mod the "=>" token only
// appears in replace directives, so no explicit block tracking is required.
func parseLocalReplaceTargets(goModPath string) ([]string, error) {
	f, err := os.Open(goModPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	var targets []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if p := localReplacePath(stripLineComment(scanner.Text())); p != "" {
			targets = append(targets, p)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return targets, nil
}

// localReplaceMountArgs returns Docker "--mount" arguments that bind-mount the
// targets of local `replace` directives into the build container, read-only.
//
// A relative replace path is resolved relative to the go.mod directory, which
// is "/app" inside the container, so `replace => ../sibling` resolves to
// "/sibling". Mounting the host sibling there lets the existing container
// entrypoint (which builds from /app) resolve sibling in-repo modules without
// any change to the entrypoint or extra flags.
//
// Replaces that resolve inside the project mount (e.g. "./internal/x") are
// skipped (already covered by the /app mount), as are targets that don't exist
// on the host. Replaces that resolve outside the git repository root are also
// skipped so untrusted go.mod files cannot mount arbitrary host directories.
// Failures are non-fatal: a warning is logged and the build proceeds, mirroring
// goCacheMountArgs. If the git root cannot be determined, no local replace
// mounts are emitted.
//
// go.mod is parsed before the git root is resolved: most modules declare no
// local replace, and in that case the `git rev-parse` subprocess the root
// lookup costs on every Go build and test container is skipped entirely.
func localReplaceMountArgs(absDir string) []string {
	goModPath := filepath.Join(absDir, goModFilename)
	targets, err := parseLocalReplaceTargets(goModPath)
	if err != nil {
		log.Warnf("parsing local replace directives in %s: %v", goModPath, err)
		return nil
	}
	if len(targets) == 0 {
		return nil
	}

	root, ok := repoRootForDirFn(absDir)
	if !ok {
		log.Warnf("cannot determine git repo root for %s; skipping local replace mounts", absDir)
		return nil
	}

	var args []string
	seen := make(map[string]bool)
	for _, rel := range targets {
		mountArg, ok := localReplaceMountArg(absDir, root, rel, seen)
		if !ok {
			continue
		}
		args = append(args, flagMount, mountArg)
	}
	return args
}

func gitRepoRootForDir(absDir string) (string, bool) {
	cmd := exec.Command("git", "-C", absDir, "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	if err != nil {
		return "", false
	}
	root := strings.TrimSpace(string(out))
	if root == "" {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false
	}
	return filepath.Clean(resolved), true
}

func localReplaceMountArg(absDir, root, rel string, seen map[string]bool) (string, bool) {
	dst := path.Clean(path.Join("/app", filepath.ToSlash(rel)))
	if dst == "/app" || strings.HasPrefix(dst, "/app/") || seen[dst] {
		return "", false
	}
	host := filepath.Join(absDir, rel)
	if _, statErr := os.Stat(host); statErr != nil {
		log.Warnf("local replace target %q not found at %s; mount skipped", rel, host)
		return "", false
	}
	hostPath := filepath.Clean(host)
	hostResolved, ok := resolvedExistingPath(hostPath, rel)
	if !ok {
		return "", false
	}
	if !isWithinRoot(root, hostResolved) {
		log.Warnf("local replace target %q resolves to %s, which is outside the repo root %s; mount skipped", rel, hostResolved, root)
		return "", false
	}
	seen[dst] = true
	log.Infof("Mounting local replace target %s at %s (read-only)", hostPath, dst)
	return fmt.Sprintf(fmtBindMountRO, filepath.ToSlash(hostPath), dst), true
}

func resolvedExistingPath(hostPath, rel string) (string, bool) {
	hostAbs, err := filepath.Abs(hostPath)
	if err != nil {
		log.Warnf("resolving local replace target %q at %s: %v; mount skipped", rel, hostPath, err)
		return "", false
	}
	hostResolved, err := filepath.EvalSymlinks(hostAbs)
	if err != nil {
		log.Warnf("resolving local replace target %q at %s: %v; mount skipped", rel, hostAbs, err)
		return "", false
	}
	return filepath.Clean(hostResolved), true
}

func isWithinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || filepath.IsAbs(rel) {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}
