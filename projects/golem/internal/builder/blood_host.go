package builder

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/log"
	"udit.ca/golem/internal/preflight"
)

const (
	bloodBinaryName    = "blood"
	bloodToolchainsDir = "toolchains"
	bloodDefaultDir    = "default"
	bloodVersionPrefix = "v"
	bloodHomeDir       = ".blood"
	golemCacheDir      = "golem"

	// Container paths of the host's Blood folders.
	bloodRootTarget    = "/tmp/.blood"
	bloodManagedTarget = "/opt/blood-host"
	bloodCheckTarget   = "/tmp/blood-check"
	bloodPkgsTarget    = "/tmp/blood-pkgs"

	// bloodNoHostHint is the way round a host whose folders cannot be found.
	bloodNoHostHint = `pass --blood-dir "" to mount nothing from the host`

	miseBinaryName = "mise"
	// miseTimeout bounds "mise which", which only reads configuration files.
	miseTimeout = 5 * time.Second
	// miseWaitDelay bounds the wait for output once mise is killed or has
	// exited: a process it started can keep the pipe open.
	miseWaitDelay = time.Second
	// miseStderrLines is how much of mise's messages an error repeats.
	miseStderrLines = 3

	bloodEnvPath     = "PATH"
	bloodEnvPkgCache = "BLOOD_PKG_CACHE"
	bloodEnvCacheDir = "BLOOD_CACHE_DIR"
	bloodEnvXDGCache = "XDG_CACHE_HOME"
)

// bloodVersionDirPattern matches the version folders Blood's installer writes,
// the only versions build.sh accepts in BLOOD_VERSION.
var bloodVersionDirPattern = regexp.MustCompile(`^` + bloodVersionPrefix + `[0-9]+\.[0-9]+\.[0-9]+$`)

// miseWhichBloodFn asks the mise program at the given path which Blood it runs
// in projectDir, and returns its output. Seam for tests.
var miseWhichBloodFn = func(mise, projectDir string) (string, error) {
	return miseWhichBlood(mise, projectDir, miseTimeout)
}

// BloodHostInput describes the host a local Blood build runs on.
type BloodHostInput struct {
	// GOOS and GOARCH name the host system.
	GOOS, GOARCH string
	// Getenv reads the host environment, including PATH.
	Getenv func(string) string
	// HomeDir is the user's home folder.
	HomeDir string
	// CacheDir is the user's cache folder (os.UserCacheDir).
	CacheDir string
	// ProjectDir is the absolute path of the project, where mise is asked for
	// its Blood: a project can choose its own version.
	ProjectDir string
	// BloodDir is the value of --blood-dir: nil when the flag is not given,
	// empty to mount nothing from the host.
	BloodDir *string
	// ChoosesRelease says that the caller picks the Blood release, with
	// --update-blood, BLOOD_VERSION or BLOOD_UPDATE=1. mise is then not asked:
	// unless Blood's installer made its install, that is mounted read-only as
	// one release, which the build cannot add to.
	ChoosesRelease bool
}

// BloodMount is a host folder bind-mounted into the Blood build container.
type BloodMount struct {
	Source   string
	Target   string
	ReadOnly bool
}

// BloodHost is what a Blood build takes from the host.
type BloodHost struct {
	// Dirs are host folders to create before the container starts.
	Dirs []string
	// Mounts are the bind mounts into the container.
	Mounts []BloodMount
	// Env holds "KEY=VALUE" entries for the container. Caller --env entries
	// must come after them.
	Env []string
}

// ResolveBloodHost finds the host's Blood install and package folder and
// returns what to mount into the build container. It looks for the install on
// PATH, then asks mise unless the caller chooses the release, then looks in
// ~/.blood. It returns nothing in CI and for an empty --blood-dir, and it changes
// nothing on the host.
func ResolveBloodHost(in BloodHostInput) (BloodHost, error) {
	if preflight.IsCI() || (in.BloodDir != nil && *in.BloodDir == "") {
		return BloodHost{}, nil
	}
	if in.HomeDir == "" || in.CacheDir == "" {
		return BloodHost{}, errors.New("blood build: cannot find the home and cache folders of this user; " +
			"set HOME, or " + bloodNoHostHint)
	}

	var host BloodHost
	if err := host.addInstall(in); err != nil {
		return BloodHost{}, err
	}

	checkDir, err := absPath(filepath.Join(in.CacheDir, golemCacheDir, "blood-check"))
	if err != nil {
		return BloodHost{}, err
	}
	host.addCreated(checkDir, bloodCheckTarget)

	pkgDir, err := absPath(bloodPkgDir(in))
	if err != nil {
		return BloodHost{}, err
	}
	host.addCreated(pkgDir, bloodPkgsTarget)
	host.Env = append(host.Env, bloodEnvPkgCache+"="+bloodPkgsTarget)
	return host, nil
}

// DockerArgs creates the folders in Dirs and returns the "--mount" and "-e"
// arguments for "docker run".
func (h BloodHost) DockerArgs() ([]string, error) {
	for _, dir := range h.Dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("creating Blood folder: %w", err)
		}
	}
	var args []string
	for _, m := range h.Mounts {
		format := fmtBindMountRW
		if m.ReadOnly {
			format = fmtBindMountRO
		}
		args = append(args, flagMount, fmt.Sprintf(format, filepath.ToSlash(m.Source), m.Target))
	}
	return append(args, DockerEnvArgs(h.Env)...), nil
}

// addCreated mounts a writable folder that golem creates when it is missing.
func (h *BloodHost) addCreated(dir, target string) {
	h.Dirs = append(h.Dirs, dir)
	h.Mounts = append(h.Mounts, BloodMount{Source: dir, Target: target})
}

// addInstall adds the mount of the Blood install: the first complete one, else
// the folder the build installs Blood into.
func (h *BloodHost) addInstall(in BloodHostInput) error {
	binary, err := findBloodBinary(in)
	if err != nil {
		return err
	}
	if binary != "" {
		h.Mounts = append(h.Mounts, bloodInstallMount(binary, in.HomeDir))
		return nil
	}

	fallback := filepath.Join(in.HomeDir, bloodHomeDir)
	if !isBloodNativeHost(in) {
		fallback = filepath.Join(in.CacheDir, golemCacheDir, bloodBinaryName)
	}
	dir, err := absPath(fallback)
	if err != nil {
		return err
	}
	if err := rejectHomeAsRoot(dir, in.HomeDir); err != nil {
		return err
	}
	h.addCreated(dir, bloodRootTarget)
	return nil
}

// rejectHomeAsRoot returns an error when dir, the folder the build installs
// Blood into, is a link to the home folder or a parent of it, which the build
// would get writable.
func rejectHomeAsRoot(dir, homeDir string) error {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || !holdsHome(resolved, homeDir) {
		// A folder that does not exist yet is created, not followed.
		return nil
	}
	return fmt.Errorf("blood build: %s leads to %s, which is or holds your home folder, so it is not mounted; "+
		"remove the link, or %s", dir, resolved, bloodNoHostHint)
}

// isBloodNativeHost reports whether the host's own Blood install can run in the
// x86-64 Linux build container.
func isBloodNativeHost(in BloodHostInput) bool {
	return in.GOOS == goosLinux && in.GOARCH == goarchAMD64
}

// findBloodBinary returns the resolved path of the install in --blood-dir when
// it is given, else of the first complete one, or "" when there is none.
func findBloodBinary(in BloodHostInput) (string, error) {
	if in.BloodDir != nil {
		return requestedBloodBinary(*in.BloodDir, in.HomeDir)
	}
	if !isBloodNativeHost(in) {
		return "", nil
	}
	if binary := bloodBinaryOnPath(in.Getenv(bloodEnvPath)); binary != "" {
		return binary, nil
	}
	if !in.ChoosesRelease {
		if binary := bloodBinaryFromMise(in); binary != "" {
			return binary, nil
		}
	}
	return bloodBinaryIn(filepath.Join(in.HomeDir, bloodHomeDir)), nil
}

// requestedBloodBinary returns the install in the --blood-dir folder. One
// without a complete install is an error: mounting another install, which the
// caller did not name, would let the build write to it.
func requestedBloodBinary(flagDir, homeDir string) (string, error) {
	dir, err := absPath(flagDir)
	if err != nil {
		return "", err
	}
	if binary := bloodBinaryIn(dir); binary != "" {
		return binary, rejectNonDefaultVersion(dir, binary, homeDir)
	}
	return "", fmt.Errorf("blood build: no complete Blood install in --blood-dir %s: it needs an executable "+
		"\"blood\" with std-store/sysroot.k2 beside it, there or in its \"default\" or \"bin\" folder; "+
		"name such a folder, leave the flag out, or %s", dir, bloodNoHostHint)
}

// rejectNonDefaultVersion returns an error when the binary that --blood-dir dir
// leads to is in a version folder of an installer's root other than its default.
// The build works with the whole root and would use the default, not the version
// the caller named.
func rejectNonDefaultVersion(dir, binary, homeDir string) error {
	versionDir := filepath.Dir(binary)
	root, defaultDir := bloodInstallerRoot(versionDir, homeDir)
	if root == "" || versionDir == defaultDir {
		return nil
	}
	name := filepath.Base(versionDir)
	return fmt.Errorf("blood build: --blood-dir %s leads to %s, which is not the default version of the Blood "+
		"install in %s (%s); to build with it, pass --blood-dir %s --env BLOOD_VERSION=%s",
		dir, name, root, filepath.Base(defaultDir), root, strings.TrimPrefix(name, bloodVersionPrefix))
}

// bloodBinaryIn looks for a complete install in dir, which may be the folder
// holding the binary or the root Blood's installer writes.
func bloodBinaryIn(dir string) string {
	for _, sub := range []string{"", bloodDefaultDir, "bin"} {
		if binary := completeBloodBinary(filepath.Join(dir, sub, bloodBinaryName)); binary != "" {
			return binary
		}
	}
	return ""
}

// bloodBinaryOnPath returns the first "blood" on PATH that leads to a complete
// install. Relative entries are ignored, so a project cannot supply its own.
func bloodBinaryOnPath(pathList string) string {
	for _, dir := range filepath.SplitList(pathList) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if binary := completeBloodBinary(filepath.Join(dir, bloodBinaryName)); binary != "" {
			return binary
		}
	}
	return ""
}

// bloodBinaryFromMise returns the complete install that mise uses in the project
// folder, or "" when there is no mise or its answer cannot be used. It finds the
// install when PATH has only mise's shims, which are links to mise itself.
//
// The project's own mise configuration takes part in the answer, and the answer
// decides which folder is mounted. What stops a cloned repository from choosing
// that folder is mise's trust check of configuration files, not golem.
func bloodBinaryFromMise(in BloodHostInput) string {
	mise := executableOnPath(in.Getenv(bloodEnvPath), miseBinaryName)
	if mise == "" {
		return ""
	}
	output, err := miseWhichBloodFn(mise, in.ProjectDir)
	if err != nil {
		log.Debugf("mise names no Blood for %s: %v", in.ProjectDir, err)
		return ""
	}
	binary := bloodBinaryFromMiseOutput(output, in.HomeDir)
	if binary == "" {
		log.Debugf("Ignoring the Blood that mise names, which is no complete install that can be mounted: %q", output)
	}
	return binary
}

// bloodBinaryFromMiseOutput returns the resolved path of the install that the
// output of "mise which" names. The output must be one line with an absolute
// path. An install whose files are directly in the home folder or a parent of it
// is refused, so that mise's answer never mounts the home folder.
func bloodBinaryFromMiseOutput(output, homeDir string) string {
	path := strings.TrimSuffix(output, "\n")
	if !filepath.IsAbs(path) {
		return ""
	}
	binary := completeBloodBinary(path)
	if binary == "" || !isMountablePath(binary) || holdsHome(filepath.Dir(binary), homeDir) {
		return ""
	}
	return binary
}

// isMountablePath reports whether path can be the source in a "--mount" value.
// Docker reads that as comma-separated fields, so a comma would add options.
func isMountablePath(path string) bool {
	return !strings.ContainsAny(path, `,"`) && !strings.ContainsFunc(path, unicode.IsControl)
}

// executableOnPath returns the first executable file called name on pathList.
// Like for Blood, relative entries are ignored.
func executableOnPath(pathList, name string) string {
	for _, dir := range filepath.SplitList(pathList) {
		if !filepath.IsAbs(dir) {
			continue
		}
		if path, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return path
		}
	}
	return ""
}

// miseWhichBlood runs "mise which blood" in projectDir and returns its output.
// It takes at most timeout and miseWaitDelay together.
func miseWhichBlood(mise, projectDir string, timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, mise, "which", bloodBinaryName)
	cmd.Dir = projectDir
	cmd.WaitDelay = miseWaitDelay
	output, err := cmd.Output()
	if err != nil {
		return "", miseError(ctx, err, timeout)
	}
	return string(output), nil
}

// miseError says why "mise which" failed: that it ran out of time, or else what
// it wrote to standard error.
func miseError(ctx context.Context, err error, timeout time.Duration) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("mise which %s did not answer within %s: %w", bloodBinaryName, timeout, ctx.Err())
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if message := firstLines(string(exit.Stderr), miseStderrLines); message != "" {
			return fmt.Errorf("running mise which %s: %w: %s", bloodBinaryName, err, message)
		}
	}
	return fmt.Errorf("running mise which %s: %w", bloodBinaryName, err)
}

// firstLines returns the first count lines of text, without the blank space
// around it.
func firstLines(text string, count int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.Join(lines[:min(count, len(lines))], "\n")
}

// completeBloodBinary resolves the symlinks of path and returns the result when
// it is an executable "blood" with std-store/sysroot.k2 beside it.
func completeBloodBinary(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || filepath.Base(resolved) != bloodBinaryName {
		return ""
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return ""
	}
	if !fileExists(filepath.Join(filepath.Dir(resolved), "std-store", "sysroot.k2")) {
		return ""
	}
	return resolved
}

// bloodInstallMount mounts the whole root, writable, for an install made by
// Blood's installer, and otherwise only the binary's folder, read-only.
func bloodInstallMount(binary, homeDir string) BloodMount {
	dir := filepath.Dir(binary)
	if root, _ := bloodInstallerRoot(dir, homeDir); root != "" {
		return BloodMount{Source: root, Target: bloodRootTarget}
	}
	return BloodMount{Source: dir, Target: bloodManagedTarget, ReadOnly: true}
}

// bloodInstallerRoot returns the root Blood's installer made and the version
// folder its "default" entry resolves to, when dir is one of its versions, else
// empty strings. dir must have its symlinks resolved. "default" must lead to a
// version in the same "toolchains" folder, and the root must not hold the home
// folder, which the build would get writable with it.
func bloodInstallerRoot(dir, homeDir string) (root, defaultDir string) {
	toolchains := filepath.Dir(dir)
	if filepath.Base(toolchains) != bloodToolchainsDir || !isBloodVersionDir(filepath.Base(dir)) {
		return "", ""
	}
	root = filepath.Dir(toolchains)
	if holdsHome(root, homeDir) {
		return "", ""
	}
	defaultDir, err := filepath.EvalSymlinks(filepath.Join(root, bloodDefaultDir))
	if err != nil || filepath.Dir(defaultDir) != toolchains || !isBloodVersionDir(filepath.Base(defaultDir)) {
		return "", ""
	}
	if info, err := os.Stat(defaultDir); err != nil || !info.IsDir() {
		return "", ""
	}
	return root, defaultDir
}

// holdsHome reports whether dir, with its symlinks resolved, is the home folder
// or a parent of it, which includes the file system root.
func holdsHome(dir, homeDir string) bool {
	home, err := absPath(homeDir)
	if err != nil {
		return true
	}
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	rel, err := filepath.Rel(dir, home)
	return err == nil && filepath.IsLocal(rel)
}

// isBloodVersionDir reports whether name is a "v<X.Y.Z>" folder, so that a
// folder such as "toolchains/vendor" does not get its grandparent mounted.
func isBloodVersionDir(name string) bool {
	return bloodVersionDirPattern.MatchString(name)
}

// bloodPkgDir returns the folder the host's Blood downloads packages to.
func bloodPkgDir(in BloodHostInput) string {
	if dir := in.Getenv(bloodEnvPkgCache); dir != "" {
		return dir
	}
	if dir := in.Getenv(bloodEnvCacheDir); dir != "" {
		return bloodPkgsUnder(dir)
	}
	base := in.Getenv(bloodEnvXDGCache)
	if base == "" {
		base = filepath.Join(in.HomeDir, ".cache")
	}
	return bloodPkgsUnder(filepath.Join(base, bloodBinaryName))
}

// bloodPkgsUnder returns the package folder inside a Blood cache folder.
func bloodPkgsUnder(cacheDir string) string {
	return filepath.Join(cacheDir, "v1", "pkgs")
}

// absPath makes path absolute, as a bind mount source must be.
func absPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", path, err)
	}
	return abs, nil
}
