package install

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/semver"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/sys"
)

// AquaInstallerURL is aqua-installer v3.1.2, addressed by commit rather than
// by the movable tag; it is the commit the workflows' aqua-installer action is
// pinned to. aqua-installer verifies aqua's checksum and cosign signature
// itself.
const AquaInstallerURL = "https://raw.githubusercontent.com/aquaproj/aqua-installer/5e54e5cee8a95ee2ce7c04cb993da6dfad13e59c/aqua-installer"

// AquaInstallerSHA256 is the digest of the script at [AquaInstallerURL]. The
// script is refused unless it matches, so a replaced installer never runs.
const AquaInstallerSHA256 = "9a5afb16da7191fbbc0c0240a67e79eecb0f765697ace74c70421377c99f0423"

// BootstrapTimeout bounds the aqua download and install, so an offline
// machine fails fast instead of hanging.
const BootstrapTimeout = 120 * time.Second

// aquaManualInstallURL is offered when the bootstrap fails.
const aquaManualInstallURL = "https://aquaproj.github.io/docs/install"

// aquaCommand is aqua's executable name.
const aquaCommand = "aqua"

// Environment variables aqua and aqua-installer read.
const (
	envAquaRootDir      = "AQUA_ROOT_DIR"
	envAquaPolicyConfig = "AQUA_POLICY_CONFIG"
	envAquaGlobalConfig = "AQUA_GLOBAL_CONFIG"
	envAquaVersion      = "AQUA_VERSION"
	envAquaGitHubToken  = "AQUA_GITHUB_TOKEN"
	envGitHubToken      = "GITHUB_TOKEN"
	envXDGDataHome      = "XDG_DATA_HOME"
)

// HTTPGetter fetches a URL. A seam so tests never touch the network.
type HTTPGetter func(ctx context.Context, url string) (*http.Response, error)

// DefaultHTTPGet is the real [HTTPGetter].
func DefaultHTTPGet(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(req)
}

// AquaTool is the user's aqua, found or bootstrapped.
type AquaTool struct {
	// Binary is the aqua executable.
	Binary string
	// Root is AQUA_ROOT_DIR, aqua's package store.
	Root string
	// Version is what `aqua -v` reported, "X.Y.Z".
	Version string
	// Bootstrapped reports that this run installed aqua.
	Bootstrapped bool
}

// BinDir is the directory of aqua's command shims, which must be on PATH.
func (a AquaTool) BinDir() string { return filepath.Join(a.Root, "bin") }

// AquaRoot is aqua's standard root: $AQUA_ROOT_DIR, else
// ${XDG_DATA_HOME:-~/.local/share}/aquaproj-aqua, exactly as aqua and
// aqua-installer resolve it.
func AquaRoot(env sys.Env) (string, error) {
	if v := strings.TrimSpace(env.Getenv(envAquaRootDir)); v != "" {
		return filepath.Clean(v), nil
	}
	if v := env.Getenv(envXDGDataHome); v != "" && filepath.IsAbs(v) {
		return filepath.Join(v, "aquaproj-aqua"), nil
	}
	home, err := env.HomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf("resolve aqua's root: no AQUA_ROOT_DIR, XDG_DATA_HOME or home directory: %w", err)
	}
	return filepath.Join(home, ".local", "share", "aquaproj-aqua"), nil
}

// Aqua finds the user's aqua, or installs it when there is none. An existing
// aqua is never upgraded or replaced; it must only meet MinVersion.
type Aqua struct {
	// Version is the aqua release bootstrapped when none is found, "vX.Y.Z".
	Version string
	// MinVersion is the oldest existing aqua accepted, "vX.Y.Z".
	MinVersion string
	Run        sys.Runner
	Env        sys.Env
	HTTPGet    HTTPGetter
	// Output receives the installer's output.
	Output io.Writer
	// WorkDir receives the downloaded installer script while it runs.
	WorkDir string
	// Timeout bounds the bootstrap; zero means [BootstrapTimeout].
	Timeout time.Duration
	// InstallerSHA256 overrides [AquaInstallerSHA256] (tests).
	InstallerSHA256 string
}

// Find returns the user's aqua: aqua on PATH, else the one in aqua's standard
// root. Found is false when there is neither.
func (a Aqua) Find(root string) (binary string, found bool) {
	if p, err := a.Env.LookPath(aquaCommand); err == nil {
		return p, true
	}
	p := filepath.Join(root, "bin", aquaCommand)
	return p, isExecutableFile(p)
}

// Ensure returns a usable aqua: the user's own when it meets MinVersion, else
// an error telling them to update it; a freshly bootstrapped one when there is
// none.
func (a Aqua) Ensure(ctx context.Context, token string) (AquaTool, error) {
	root, err := AquaRoot(a.Env)
	if err != nil {
		return AquaTool{}, err
	}
	if bin, ok := a.Find(root); ok {
		return a.checkExisting(ctx, AquaTool{Binary: bin, Root: root})
	}
	return a.bootstrapInto(ctx, root, token)
}

// versionPattern finds the first dotted version in `aqua -v` output.
var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+`)

// ReadVersion runs `<binary> -v` and returns the version it reports.
func (a Aqua) ReadVersion(ctx context.Context, binary string) (string, error) {
	var out bytes.Buffer
	if err := a.Run.Run(ctx, sys.Command{Name: binary, Args: []string{"-v"}, Stdout: &out}); err != nil {
		return "", fmt.Errorf("run %s -v: %w", binary, err)
	}
	v := versionPattern.FindString(out.String())
	if v == "" {
		return "", fmt.Errorf("%s -v printed no version: %q", binary, strings.TrimSpace(out.String()))
	}
	return v, nil
}

func (a Aqua) checkExisting(ctx context.Context, tool AquaTool) (AquaTool, error) {
	v, err := a.ReadVersion(ctx, tool.Binary)
	if err != nil {
		return tool, fmt.Errorf("%w; if your aqua is broken, reinstall it: %s", err, aquaManualInstallURL)
	}
	tool.Version = v
	cmp, err := semver.Compare(v, a.MinVersion)
	if err != nil {
		return tool, fmt.Errorf("compare aqua %s with %s: %w", v, a.MinVersion, err)
	}
	if cmp < 0 {
		return tool, fmt.Errorf("aqua %s at %s is older than %s, the oldest gol tools supports; golem never replaces your aqua, so update it yourself: aqua update-aqua (then re-run gol tools install)",
			v, tool.Binary, a.MinVersion)
	}
	return tool, nil
}

// bootstrapInto installs the pinned aqua into root with aqua-installer.
func (a Aqua) bootstrapInto(ctx context.Context, root, token string) (AquaTool, error) {
	timeout := a.Timeout
	if timeout <= 0 {
		timeout = BootstrapTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tool, err := a.bootstrap(ctx, root, token)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return tool, fmt.Errorf("aqua install timed out after %s (offline or slow network?); install aqua manually: %s", timeout, aquaManualInstallURL)
	}
	if err != nil {
		return tool, fmt.Errorf("install aqua %s into %s: %w; install aqua manually: %s", a.Version, root, err, aquaManualInstallURL)
	}
	return tool, nil
}

func (a Aqua) bootstrap(ctx context.Context, root, token string) (AquaTool, error) {
	tool := AquaTool{Binary: filepath.Join(root, "bin", aquaCommand), Root: root, Bootstrapped: true}
	script, err := a.downloadInstaller(ctx)
	if err != nil {
		return tool, err
	}
	defer func() { _ = os.Remove(script) }()
	if err := a.Run.Run(ctx, sys.Command{
		Name:   "bash",
		Args:   []string{script},
		Env:    InstallerEnv(a.Env.Environ(), root, a.Version, token),
		Stdout: a.Output,
		Stderr: a.Output,
	}); err != nil {
		return tool, fmt.Errorf("run aqua-installer: %w", err)
	}
	if !isExecutableFile(tool.Binary) {
		return tool, fmt.Errorf("aqua-installer finished but %s is missing", tool.Binary)
	}
	v, err := a.ReadVersion(ctx, tool.Binary)
	if err != nil || v != semver.Normalize(a.Version) {
		return tool, fmt.Errorf("aqua-installer finished but %s does not report %s", tool.Binary, a.Version)
	}
	tool.Version = v
	return tool, nil
}

// InstallerEnv is the aqua-installer environment. AQUA_VERSION is
// load-bearing: without it the installer resolves "latest" through an
// unauthenticated GitHub API call that rate-limits shared egress IPs.
func InstallerEnv(inherited []string, root, version, token string) []string {
	env := append(append([]string(nil), inherited...),
		envAquaRootDir+"="+root,
		envAquaVersion+"="+version,
	)
	return withToken(env, token)
}

// AquaEnv is the environment of `aqua install`: the inherited one, then the
// root, the global config list and the policy list, then a gh-derived token
// when none is set. Additions come last so they are the effective values (the
// last assignment wins), whatever the caller's environment holds.
func AquaEnv(inherited []string, root, globalConfig, policyConfig, token string) []string {
	env := append(append([]string(nil), inherited...),
		envAquaRootDir+"="+root,
		envAquaGlobalConfig+"="+globalConfig,
		envAquaPolicyConfig+"="+policyConfig,
	)
	return withToken(env, token)
}

func withToken(env []string, token string) []string {
	if token == "" {
		return env
	}
	return append(env, envAquaGitHubToken+"="+token)
}

// InstallArgs is `aqua -c <config> install`: everything the config lists.
func InstallArgs(config string) []string { return []string{"-c", config, "install"} }

// DerivedToken returns a GitHub token for aqua from `gh auth token`, but only
// when neither AQUA_GITHUB_TOKEN nor GITHUB_TOKEN is set: an explicit token
// always wins and carries through the inherited environment. It returns ""
// when gh is not on PATH or unauthenticated; absence is not fatal, only
// private packages need it. The token is never logged.
func DerivedToken(ctx context.Context, run sys.Runner, env sys.Env) string {
	if env.Getenv(envAquaGitHubToken) != "" || env.Getenv(envGitHubToken) != "" {
		return ""
	}
	gh, err := env.LookPath("gh")
	if err != nil {
		return ""
	}
	var out bytes.Buffer
	if run.Run(ctx, sys.Command{Name: gh, Args: []string{"auth", "token"}, Stdout: &out}) != nil {
		return ""
	}
	return strings.TrimSpace(out.String())
}

// HasToken reports whether aqua will see a GitHub token.
func HasToken(env sys.Env, derived string) bool {
	return derived != "" || env.Getenv(envAquaGitHubToken) != "" || env.Getenv(envGitHubToken) != ""
}

func (a Aqua) downloadInstaller(ctx context.Context) (string, error) {
	get := a.HTTPGet
	if get == nil {
		get = DefaultHTTPGet
	}
	resp, err := get(ctx, AquaInstallerURL)
	if err != nil {
		return "", fmt.Errorf("download aqua-installer: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download aqua-installer: unexpected status %s", resp.Status)
	}
	if err := os.MkdirAll(a.WorkDir, 0o755); err != nil {
		return "", fmt.Errorf("create %s: %w", a.WorkDir, err)
	}
	f, err := os.CreateTemp(a.WorkDir, "aqua-installer-*.sh")
	if err != nil {
		return "", fmt.Errorf("create installer temp file: %w", err)
	}
	digest := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(f, digest), resp.Body)
	if err := errors.Join(copyErr, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("write aqua-installer: %w", err)
	}
	want := a.InstallerSHA256
	if want == "" {
		want = AquaInstallerSHA256
	}
	if got := hex.EncodeToString(digest.Sum(nil)); got != want {
		_ = os.Remove(f.Name())
		return "", fmt.Errorf("aqua-installer digest mismatch: got sha256 %s, want %s; refusing to run it", got, want)
	}
	return f.Name(), nil
}

// isExecutableFile reports whether path is a regular file with an execute
// bit, the same predicate core applies to a tool on PATH.
func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}
