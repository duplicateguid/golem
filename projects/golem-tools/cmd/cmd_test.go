package cmd

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"charm.land/fang/v2"
	"charm.land/huh/v2"

	"github.com/duplicateguid/golem/projects/golem-tools/internal/doctor"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/globalcfg"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/install"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/sys"
	"github.com/duplicateguid/golem/projects/golem-tools/internal/ui"
	"github.com/duplicateguid/golem/projects/golem-tools/manifest"
)

const cmdFakeGolem = "/fake/golem"

// cmdInstallerDigest is the sha256 of the fake installer body "#!/bin/bash\n".
var cmdInstallerDigest = func() string {
	sum := sha256.Sum256([]byte("#!/bin/bash\n"))
	return hex.EncodeToString(sum[:])
}()

// cmdFake plays golem, aqua, the aqua installer and gh.
type cmdFake struct {
	mu       sync.Mutex
	home     string
	coreJSON string
	coreErr  error
	// aquaVersion is what every aqua reports; "" is the manifest pin.
	aquaVersion string
	calls       []sys.Command
}

func (f *cmdFake) Run(_ context.Context, c sys.Command) error {
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
	switch {
	case c.Name == cmdFakeGolem:
		_, _ = io.WriteString(c.Stdout, f.coreJSON)
		return f.coreErr
	case c.Name == "bash":
		cmdWriteExec(filepath.Join(installerEnvValue(c.Env, "AQUA_ROOT_DIR"), "bin", "aqua"))
		return nil
	case filepath.Base(c.Name) == "gh":
		_, _ = io.WriteString(c.Stdout, "gho_token\n")
		return nil
	case filepath.Base(c.Name) == "aqua":
		if slices.Equal(c.Args, []string{"-v"}) {
			return f.writeAquaVersion(c.Stdout)
		}
		return nil
	default:
		return fmt.Errorf("unexpected command %s", c.Name)
	}
}

// writeAquaVersion reports the aqua version the embedded manifest pins, so
// the fake can never drift from aqua-version.txt.
func (f *cmdFake) writeAquaVersion(w io.Writer) error {
	v := f.aquaVersion
	if v == "" {
		m, err := manifest.Load()
		if err != nil {
			return err
		}
		v = strings.TrimPrefix(m.AquaVersion, "v")
	}
	_, _ = fmt.Fprintf(w, "aqua version %s (abc)", v)
	return nil
}

// aquaInstalls counts the `aqua -c <config> install` runs.
func (f *cmdFake) aquaInstalls() []sys.Command {
	var out []sys.Command
	for _, c := range f.calls {
		if filepath.Base(c.Name) == "aqua" && slices.Contains(c.Args, "install") {
			out = append(out, c)
		}
	}
	return out
}

// installerEnvValue is the effective value of key: the last assignment wins.
func installerEnvValue(env []string, key string) string {
	v := ""
	for _, kv := range env {
		if k, val, ok := strings.Cut(kv, "="); ok && k == key {
			v = val
		}
	}
	return v
}

func cmdWriteExec(path string) {
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755)
}

// cmdGlobalConfig is the global config the harness resolves.
func (h *cmdHarness) globalConfig() string {
	return filepath.Join(h.home, ".config", "aquaproj-aqua", "aqua.yaml")
}

// configuredBinaries lists, sorted, the manifest binaries the global config
// holds.
func (h *cmdHarness) configuredBinaries(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(h.globalConfig())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Load()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		ref, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "- name: ")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(ref, "@")
		if p, found := m.Lookup(name); found {
			out = append(out, p.Binary)
		}
	}
	slices.Sort(out)
	return out
}

type cmdTool struct {
	Binary  string `json:"binary"`
	Path    string `json:"path"`
	Found   string `json:"found"`
	Range   string `json:"range"`
	Min     string `json:"min"`
	Below   string `json:"below"`
	Verdict string `json:"verdict"`
}

// cmdCoreTool is core's entry for a tool with a verdict: in range at 0.0.1,
// missing, or out of range below a 1.0.0 minimum.
func cmdCoreTool(binary, verdict string) cmdTool {
	t := cmdTool{Binary: binary, Path: "/usr/bin/" + binary, Found: "0.0.1", Range: ">=0.0.1", Min: "0.0.1", Verdict: verdict}
	switch verdict {
	case "missing":
		t.Path, t.Found = "", ""
	case "out-of-range":
		t.Range, t.Min = ">=1.0.0", "1.0.0"
	}
	return t
}

// cmdAllMissing makes core report every tool it checks missing.
func cmdAllMissing(t *testing.T) map[string]string {
	t.Helper()
	m, err := manifest.Load()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, p := range m.InTier(manifest.TierRequired) {
		out[p.Binary] = "missing"
	}
	return out
}

// cmdCoreJSON renders a core report: every required tool of the manifest in
// range, except those overridden. An optional tool is in the report only when
// verdicts names it, standing for an older core that still checks it.
func cmdCoreJSON(t *testing.T, verdicts map[string]string) string {
	t.Helper()
	m, err := manifest.Load()
	if err != nil {
		t.Fatal(err)
	}
	var tools []cmdTool
	for _, p := range m.Packages {
		v, named := verdicts[p.Binary]
		if !named && p.Tier != manifest.TierRequired {
			continue
		}
		if v == "" {
			v = "in-range"
		}
		tools = append(tools, cmdCoreTool(p.Binary, v))
	}
	b, err := json.Marshal(map[string]any{"schemaVersion": 1, "cliVersion": "5.1.0", "platform": "linux/amd64", "tools": tools})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type cmdHarness struct {
	app      *app
	fake     *cmdFake
	stdout   *bytes.Buffer
	stderr   *bytes.Buffer
	vars     map[string]string
	home     string
	forms    int
	formErr  error
	progress []install.Plan
	// onPath are the binaries a PATH lookup finds.
	onPath []string
}

func newCmdHarness(t *testing.T, tty bool) *cmdHarness {
	t.Helper()
	h := &cmdHarness{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, home: t.TempDir()}
	h.fake = &cmdFake{home: h.home, coreJSON: cmdCoreJSON(t, nil)}
	h.vars = map[string]string{"HOME": h.home, "PATH": "/usr/bin", "SHELL": "/bin/bash", "GOLEM_BIN": cmdFakeGolem,
		"NO_COLOR": "1"}
	env := sys.Env{
		Getenv: func(k string) string { return h.vars[k] },
		Environ: func() []string {
			var out []string
			for k, v := range h.vars {
				out = append(out, k+"="+v)
			}
			return out
		},
		LookPath: func(name string) (string, error) {
			if slices.Contains(h.onPath, name) {
				return "/opt/bin/" + name, nil
			}
			return "", exec.ErrNotFound
		},
		HomeDir: func() (string, error) { return h.home, nil },
	}
	h.app = &app{
		env: env, run: h.fake,
		httpGet: func(context.Context, string) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader("#!/bin/bash\n"))}, nil
		},
		installerSHA256: cmdInstallerDigest,
		stdout:          h.stdout, stderr: h.stderr,
		stdinTTY: func() bool { return tty }, stdoutTTY: func() bool { return tty },
		runForm: func(context.Context, *huh.Form) error {
			h.forms++
			return h.formErr
		},
		runProgress: func(ctx context.Context, e *install.Engine, p install.Plan, _ ui.Styler) (install.Result, error) {
			h.progress = append(h.progress, p)
			e.Reporter = cmdNopReporter{}
			return e.Install(ctx, p)
		},
	}
	return h
}

type cmdNopReporter struct{}

func (cmdNopReporter) Start(install.Step)                   {}
func (cmdNopReporter) Finish(install.Step, install.Outcome) {}

func (h *cmdHarness) exec(args ...string) error {
	root := newRootCmd(h.app)
	root.SetArgs(args)
	root.SetOut(h.stdout)
	root.SetErr(h.stderr)
	return root.ExecuteContext(context.Background())
}

func TestListJSON(t *testing.T) {
	h := newCmdHarness(t, false)
	h.fake.coreJSON = cmdCoreJSON(t, map[string]string{"mintaka": "out-of-range", "syft": "missing"})
	h.onPath = []string{"gh"}
	if err := h.exec("list", "--json"); err != nil {
		t.Fatalf("list --json: %v", err)
	}
	var doc listDoc
	if err := json.Unmarshal(h.stdout.Bytes(), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, h.stdout)
	}
	m, _ := manifest.Load()
	if doc.SchemaVersion != 1 || !doc.Core.Available || doc.Core.CLIVersion != "5.1.0" || len(doc.Tools) != len(m.Packages) {
		t.Fatalf("doc = %+v", doc)
	}
	byBin := map[string]listTool{}
	for _, tool := range doc.Tools {
		byBin[tool.Binary] = tool
	}
	cases := []struct {
		bin, tier, verdict, status string
		needs, gated, private      bool
		installable                bool
	}{
		{bin: "mintaka", tier: "required", verdict: "out-of-range", status: "below minimum", needs: true, private: true, installable: true},
		{bin: "syft", tier: "required", verdict: "missing", status: "missing", needs: true, installable: true},
		{bin: "grype", tier: "required", verdict: "in-range", status: "ok", installable: true},
		{bin: "gh", tier: "optional", verdict: "unknown", status: "on PATH (unmanaged)", installable: true},
		{bin: "jq", tier: "optional", verdict: "unknown", status: "not installed", needs: true, installable: true},
		{bin: "docker", tier: "optional", verdict: "unknown", status: "not installed"},
	}
	for _, tc := range cases {
		got := byBin[tc.bin]
		if got.Tier != tc.tier || got.Verdict != tc.verdict || got.Status != tc.status || got.NeedsInstall != tc.needs || got.Gated != tc.gated || got.Private != tc.private || got.Installable != tc.installable {
			t.Errorf("%s = %+v, want %+v", tc.bin, got, tc)
		}
	}
}

func TestListTextWithoutCore(t *testing.T) {
	h := newCmdHarness(t, false)
	h.fake.coreJSON, h.fake.coreErr = "", errors.New("exit status 127")
	if err := h.exec("list"); err != nil {
		t.Fatalf("list: %v", err)
	}
	if !strings.HasPrefix(h.stdout.String(), "TOOL") || !strings.Contains(h.stdout.String(), "mintaka") {
		t.Errorf("stdout:\n%s", h.stdout)
	}
	if !strings.Contains(h.stderr.String(), "core's tool report is unavailable") {
		t.Errorf("stderr:\n%s", h.stderr)
	}
	h.stdout.Reset()
	if err := h.exec("list", "--json"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.stdout.String(), `"error": "`+"`gol preflight --json` failed (is gol out of date?): exit status 127") {
		t.Errorf("list --json lacks the core error:\n%s", h.stdout)
	}
}

func TestBareToolsNeverBlocks(t *testing.T) {
	cases := []struct {
		name string
		tty  bool
		ci   string
	}{
		{name: "no terminal"},
		{name: "terminal in CI", tty: true, ci: "true"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newCmdHarness(t, tc.tty)
			h.vars["CI"] = tc.ci
			if err := h.exec(); err != nil {
				t.Fatalf("gol tools: %v", err)
			}
			if h.forms != 0 {
				t.Fatal("the wizard must not run")
			}
			out := h.stdout.String()
			if !strings.Contains(out, "TOOL") || !strings.Contains(out, "Install with: gol tools install ") || strings.Contains(out, "--required") || strings.Contains(out, "TIER") {
				t.Errorf("stdout lacks the list and the hint:\n%s", out)
			}
		})
	}
}

// cmdOptionalTools lists the binaries the manifest tags optional.
func cmdOptionalTools(t *testing.T) []string {
	t.Helper()
	m, err := manifest.Load()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range m.InTier(manifest.TierOptional) {
		out = append(out, p.Binary)
	}
	return out
}

type cmdWizardCase struct {
	name         string
	accessible   bool
	formErr      error
	verdicts     map[string]string
	wantProgress bool
	wantAdded    []string
	wantStderr   string
	// absent are the optional tools that are not on PATH.
	absent []string
}

func TestWizard(t *testing.T) {
	cases := []cmdWizardCase{
		{name: "installs the preselected tools", verdicts: map[string]string{"mintaka": "out-of-range", "syft": "missing"},
			wantProgress: true, wantAdded: []string{"mintaka", "syft"}, wantStderr: "aqua installed every package in"},
		{name: "accessible mode streams plain lines", accessible: true, verdicts: map[string]string{"syft": "missing"},
			wantAdded: []string{"syft"}, wantStderr: "✓ Update the aqua global config"},
		{name: "nothing preselected", wantStderr: "Nothing installed."},
		{name: "an absent optional tool is preselected", absent: []string{"helm"}, wantProgress: true,
			wantAdded: []string{"helm"}, wantStderr: "aqua installed every package in"},
		{name: "aborted", formErr: huh.ErrUserAborted, verdicts: map[string]string{"syft": "missing"}, wantStderr: "Cancelled."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runCmdWizardCase(t, tc) })
	}
}

func runCmdWizardCase(t *testing.T, tc cmdWizardCase) {
	t.Helper()
	h := newCmdHarness(t, true)
	h.fake.coreJSON = cmdCoreJSON(t, tc.verdicts)
	h.formErr = tc.formErr
	h.onPath = slices.DeleteFunc(cmdOptionalTools(t), func(b string) bool { return slices.Contains(tc.absent, b) })
	if tc.accessible {
		h.vars["ACCESSIBLE"] = "1"
	}
	if err := h.exec(); err != nil {
		t.Fatalf("wizard: %v\n%s", err, h.stderr)
	}
	if h.forms != 1 {
		t.Fatalf("forms run = %d, want 1", h.forms)
	}
	if (len(h.progress) > 0) != tc.wantProgress {
		t.Errorf("progress view used = %v, want %v", len(h.progress) > 0, tc.wantProgress)
	}
	if got := h.configuredBinaries(t); !slices.Equal(got, tc.wantAdded) {
		t.Errorf("global config holds %v, want %v", got, tc.wantAdded)
	}
	if !strings.Contains(h.stderr.String(), tc.wantStderr) {
		t.Errorf("stderr lacks %q:\n%s", tc.wantStderr, h.stderr)
	}
	if tc.wantProgress {
		logs, _ := filepath.Glob(filepath.Join(h.home, ".local", "state", "golem", "tools-logs", "install-*.log"))
		if len(logs) != 1 {
			t.Errorf("install logs = %v, want one under the state dir", logs)
		}
	}
}

type cmdInstallCase struct {
	name       string
	args       []string
	tty        bool
	formErr    error
	ci         string
	verdicts   map[string]string
	wantErr    string
	wantAdded  []string
	wantForms  int
	wantStderr []string
	// onPath are the tools a PATH lookup finds.
	onPath []string
}

// cmdEveryInstallable is every installable tool, sorted: all but docker.
var cmdEveryInstallable = []string{"gh", "grype", "hauler", "helm", "jq", "kubectl", "mintaka", "syft", "task", "yq"}

func TestInstallCommand(t *testing.T) {
	cases := []cmdInstallCase{
		{name: "named tools, non-interactive", args: []string{"install", "gh", "jq"}, wantAdded: []string{"gh", "jq"},
			wantStderr: []string{"added     cli/cli: not found on PATH", "Installed aqua 2.", "aqua installed every package in", "  aqua policy ",
				"One-time setup", "/.bashrc", "export AQUA_GLOBAL_CONFIG=", "export AQUA_POLICY_CONFIG=", "export PATH="}},
		{name: "a tool in range on PATH is not added", args: []string{"install", "grype", "syft"}, verdicts: map[string]string{"syft": "missing"},
			wantAdded: []string{"syft"}, wantStderr: []string{"untouched anchore/grype: found 0.0.1 on PATH >= 0.0.1"}},
		{name: "a tool below the minimum everywhere is added", args: []string{"install", "grype"}, verdicts: map[string]string{"grype": "out-of-range"},
			wantAdded: []string{"grype"}, wantStderr: []string{"every copy on PATH (0.0.1) is below minimum 1.0.0"}},
		{name: "an optional tool on PATH is not added", args: []string{"install", "gh", "jq"}, onPath: []string{"gh"},
			wantAdded: []string{"jq"}, wantStderr: []string{"untouched cli/cli"}},
		{name: "no tool named installs every installable tool but docker", args: []string{"install"}, wantAdded: cmdEveryInstallable},
		{name: "deprecated --required still installs every installable tool", args: []string{"install", "gh", "--required"}, wantAdded: cmdEveryInstallable},
		{name: "deprecated --all still installs every installable tool", args: []string{"install", "--all"}, wantAdded: cmdEveryInstallable},
		{name: "a typo is still an error beside --required", args: []string{"install", "nope", "--required"}, wantErr: `unknown tool "nope"`},
		{name: "--recommended alone has nothing to install", args: []string{"install", "--recommended"},
			wantStderr: []string{"there are no recommended tools any more"}},
		{name: "--recommended beside a name installs the name", args: []string{"install", "gh", "--recommended"}, wantAdded: []string{"gh"}},
		{name: "docker beside an installable tool installs the tool and points at the docs", args: []string{"install", "docker", "gh"},
			wantAdded: []string{"gh"}, wantStderr: []string{"docker is only checked, never installed", "https://docs.docker.com/engine/install/"}},
		{name: "docker with deprecated --required still installs everything else", args: []string{"install", "docker", "gh", "--required"},
			wantAdded: cmdEveryInstallable, wantStderr: []string{"docker is only checked, never installed"}},
		{name: "docker alone installs nothing", args: []string{"install", "docker"}, wantStderr: []string{"docker is only checked, never installed"}},
		{name: "docker and --recommended install nothing", args: []string{"install", "docker", "--recommended"}, wantStderr: []string{"https://docs.docker.com/engine/install/"}},
		{name: "terminal asks first", args: []string{"install", "gh"}, tty: true, wantForms: 1, wantAdded: []string{"gh"}},
		{name: "--yes skips the question", args: []string{"install", "gh", "--yes"}, tty: true, wantAdded: []string{"gh"}},
		{name: "declined", args: []string{"install", "gh"}, tty: true, formErr: huh.ErrUserAborted, wantForms: 1, wantStderr: []string{"Cancelled."}},
		{name: "CI never asks", args: []string{"install", "gh"}, tty: true, ci: "true", wantAdded: []string{"gh"}, wantStderr: []string{"One-time setup"}},
		{name: "unknown tool", args: []string{"install", "nope"}, wantErr: `unknown tool "nope"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runCmdInstallCase(t, tc) })
	}
}

func runCmdInstallCase(t *testing.T, tc cmdInstallCase) {
	t.Helper()
	h := newCmdHarness(t, tc.tty)
	h.formErr = tc.formErr
	h.vars["CI"] = tc.ci
	verdicts := tc.verdicts
	if verdicts == nil {
		verdicts = cmdAllMissing(t)
	}
	h.fake.coreJSON = cmdCoreJSON(t, verdicts)
	h.onPath = tc.onPath
	err := h.exec(tc.args...)
	if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
		t.Fatalf("err = %v, want %q\n%s", err, tc.wantErr, h.stderr)
	}
	if h.forms != tc.wantForms {
		t.Errorf("forms = %d, want %d", h.forms, tc.wantForms)
	}
	if got := h.configuredBinaries(t); !slices.Equal(got, tc.wantAdded) {
		t.Errorf("global config holds %v, want %v", got, tc.wantAdded)
	}
	cmdCheckAquaInstall(t, h, len(tc.wantAdded) > 0)
	for _, w := range tc.wantStderr {
		if !strings.Contains(h.stderr.String(), w) {
			t.Errorf("stderr lacks %q:\n%s", w, h.stderr)
		}
	}
	cmdCheckNoShellFiles(t, h.home)
}

// cmdCheckAquaInstall checks the single `aqua -c <global config> install`.
func cmdCheckAquaInstall(t *testing.T, h *cmdHarness, want bool) {
	t.Helper()
	installs := h.fake.aquaInstalls()
	if !want {
		if len(installs) > 0 {
			t.Errorf("aqua install ran %d times, want none", len(installs))
		}
		return
	}
	if len(installs) != 1 || !slices.Equal(installs[0].Args, []string{"-c", h.globalConfig(), "install"}) {
		t.Fatalf("aqua install calls = %v, want one with -c %s", installs, h.globalConfig())
	}
	if got := installerEnvValue(installs[0].Env, "AQUA_GLOBAL_CONFIG"); got != h.globalConfig() {
		t.Errorf("effective AQUA_GLOBAL_CONFIG = %q", got)
	}
}

// cmdCheckNoShellFiles fails if anything wrote a shell startup file.
func cmdCheckNoShellFiles(t *testing.T, home string) {
	t.Helper()
	for _, f := range []string{".bashrc", ".zshrc", ".profile", ".bash_profile", filepath.Join(".config", "fish", "config.fish")} {
		if _, err := os.Stat(filepath.Join(home, f)); err == nil {
			t.Errorf("%s was written; golem must never write shell files", f)
		}
	}
}

func TestInstallShellAlreadySetUp(t *testing.T) {
	h := newCmdHarness(t, false)
	h.fake.coreJSON = cmdCoreJSON(t, cmdAllMissing(t))
	cfg := h.globalConfig()
	h.vars["AQUA_GLOBAL_CONFIG"] = cfg
	h.vars["AQUA_POLICY_CONFIG"] = filepath.Join(filepath.Dir(cfg), "aqua-policy.yaml")
	h.vars["PATH"] = filepath.Join(h.home, ".local", "share", "aquaproj-aqua", "bin") + ":/usr/bin"
	if err := h.exec("install", "gh"); err != nil {
		t.Fatalf("install: %v\n%s", err, h.stderr)
	}
	if strings.Contains(h.stderr.String(), "One-time setup") {
		t.Errorf("nothing is missing from the shell, yet lines were printed:\n%s", h.stderr)
	}
}

func TestInstallFailures(t *testing.T) {
	cases := []struct {
		name    string
		prepare func(h *cmdHarness)
		want    []string
	}{
		{name: "aqua download fails", prepare: func(h *cmdHarness) {
			h.app.httpGet = func(context.Context, string) (*http.Response, error) { return nil, errors.New("offline") }
		}, want: []string{"✗ Install failed", "offline"}},
		{name: "existing aqua below the minimum", prepare: func(h *cmdHarness) {
			h.fake.aquaVersion = "2.10.0"
			h.app.env.LookPath = func(b string) (string, error) {
				if b == "aqua" {
					return "/usr/bin/aqua", nil
				}
				return "", exec.ErrNotFound
			}
		}, want: []string{"✗ Install failed", "aqua update-aqua"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newCmdHarness(t, false)
			tc.prepare(h)
			if err := h.exec("install", "gh"); err == nil {
				t.Fatal("want an error")
			}
			h.requireStderr(t, tc.want...)
			if _, err := os.Stat(h.globalConfig()); err == nil {
				t.Error("a failed aqua check must not write the global config")
			}
		})
	}
}

func (h *cmdHarness) requireStderr(t *testing.T, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(h.stderr.String(), w) {
			t.Errorf("stderr lacks %q:\n%s", w, h.stderr)
		}
	}
}

func TestInstallWithoutCore(t *testing.T) {
	h := newCmdHarness(t, false)
	h.fake.coreJSON, h.fake.coreErr = "", errors.New("exit status 127")
	if err := h.exec("install", "gh"); err != nil {
		t.Fatalf("install: %v\n%s", err, h.stderr)
	}
	for _, w := range []string{"note: core's tool report is unavailable", "tools already on PATH were left alone"} {
		if !strings.Contains(h.stderr.String(), w) {
			t.Errorf("stderr lacks %q:\n%s", w, h.stderr)
		}
	}
	if got := h.configuredBinaries(t); !slices.Equal(got, []string{"gh"}) {
		t.Errorf("gh is not on PATH, so it must be added: %v", got)
	}
}

func TestPrintConfigReportFiles(t *testing.T) {
	h := newCmdHarness(t, false)
	h.app.printFileResult(h.stderr, globalcfg.FileResult{Target: "/c/aqua.yaml", Wrote: true, Backup: "/c/aqua.yaml.bak"})
	h.app.printFileResult(h.stderr, globalcfg.FileResult{Target: "/c/untouched.yaml"})
	if out := h.stderr.String(); !strings.Contains(out, "wrote /c/aqua.yaml (backup: /c/aqua.yaml.bak)") || strings.Contains(out, "untouched") {
		t.Errorf("stderr:\n%s", out)
	}
	h.stderr.Reset()
	h.app.printShellSetup(h.stderr, install.ShellSetup{Lines: []string{"export X=1"}})
	if !strings.Contains(h.stderr.String(), "your shell's startup file") {
		t.Errorf("an unknown shell must still be told where the lines go:\n%s", h.stderr)
	}
}

type cmdDoctorCase struct {
	name     string
	verdicts map[string]string
	setup    func(t *testing.T, h *cmdHarness)
	wantErr  bool
	want     []string
}

func TestDoctor(t *testing.T) {
	cases := []cmdDoctorCase{
		{name: "fresh machine: nothing set up yet, only warnings", want: []string{
			"golem core 5.1.0", "! aqua was not found", "! the aqua global config", "! your shell does not yet find aqua's tools",
			"export AQUA_GLOBAL_CONFIG=", "export AQUA_POLICY_CONFIG="}},
		{name: "missing tool", verdicts: map[string]string{"syft": "missing"}, wantErr: true, want: []string{"✗ syft is missing", "→ gol tools install syft"}},
		{name: "an older core's docker below the minimum points at the docs", verdicts: map[string]string{"docker": "out-of-range"}, wantErr: true,
			want: []string{"✗ docker", "below core's minimum", "→ " + manifest.ExternalInstallHint}},
		{name: "aqua older than the minimum", setup: func(t *testing.T, h *cmdHarness) {
			cmdWriteExec(h.aquaBin())
			h.fake.aquaVersion = "2.10.0"
		}, wantErr: true, want: []string{"✗ aqua 2.10.0", "→ aqua update-aqua"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runCmdDoctorCase(t, tc) })
	}
}

func runCmdDoctorCase(t *testing.T, tc cmdDoctorCase) {
	t.Helper()
	h := newCmdHarness(t, false)
	h.fake.coreJSON = cmdCoreJSON(t, tc.verdicts)
	if tc.setup != nil {
		tc.setup(t, h)
	}
	err := h.exec("doctor")
	if (err != nil) != tc.wantErr || (err != nil && !errors.Is(err, errSilent)) {
		t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
	}
	for _, w := range tc.want {
		if !strings.Contains(h.stdout.String(), w) {
			t.Errorf("stdout lacks %q:\n%s", w, h.stdout)
		}
	}
}

func (h *cmdHarness) aquaBin() string {
	return filepath.Join(h.home, ".local", "share", "aquaproj-aqua", "bin", "aqua")
}

// cmdSeedHealthyAqua is a machine whose aqua, global config, registry, policy
// and shell environment are all in place.
func cmdSeedHealthyAqua(t *testing.T, h *cmdHarness) {
	t.Helper()
	cmdWriteExec(h.aquaBin())
	cfgDir := filepath.Join(h.home, ".config", "aquaproj-aqua")
	for name, body := range map[string]string{"aqua.yaml": "packages: []\n", "golem-registry.yaml": "packages: []\n", "aqua-policy.yaml": "packages: []\n"} {
		if err := os.MkdirAll(cfgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cfgDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h.vars["PATH"] = filepath.Dir(h.aquaBin()) + ":/usr/bin"
	h.vars["AQUA_GLOBAL_CONFIG"] = filepath.Join(cfgDir, "aqua.yaml")
	h.vars["AQUA_POLICY_CONFIG"] = filepath.Join(cfgDir, "aqua-policy.yaml")
}

func TestDoctorHealthyAndReadOnly(t *testing.T) {
	h := newCmdHarness(t, false)
	cmdSeedHealthyAqua(t, h)
	before := cmdTree(t, h.home)
	if err := h.exec("doctor"); err != nil {
		t.Fatalf("doctor: %v\n%s", err, h.stdout)
	}
	if !strings.Contains(h.stdout.String(), "Everything looks good") {
		t.Errorf("stdout:\n%s", h.stdout)
	}
	if after := cmdTree(t, h.home); !slices.Equal(before, after) {
		t.Errorf("doctor wrote to disk:\nbefore %v\nafter  %v", before, after)
	}
}

// cmdTree lists every path under root with its size.
func cmdTree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		out = append(out, fmt.Sprintf("%s %d", p, info.Size()))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSeverityMark(t *testing.T) {
	h := newCmdHarness(t, false)
	for sev, want := range map[doctor.Severity]string{doctor.Problem: "✗", doctor.Warning: "!", doctor.Info: "i", doctor.Severity(9): "?"} {
		if got := h.app.severityMark(sev); got != want {
			t.Errorf("severityMark(%v) = %q, want %q", sev, got, want)
		}
	}
}

func TestParseVersionYAML(t *testing.T) {
	cases := map[string]string{
		"major: 0\nminor: 1\npatch: 0\n":  "0.1.0",
		"major: 2\nminor: 10\npatch: 3\n": "2.10.3",
		"major: 1\nminor: 2\n":            "dev",
		"major: [":                        "dev",
	}
	for in, want := range cases {
		if got := ParseVersionYAML([]byte(in)); got != want {
			t.Errorf("ParseVersionYAML(%q) = %q, want %q", in, got, want)
		}
	}
	raw, err := os.ReadFile("../version.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if got := ParseVersionYAML(raw); got == "dev" {
		t.Errorf("the plugin's own version.yaml does not parse: %q", raw)
	}
}

func TestErrorHandler(t *testing.T) {
	var b bytes.Buffer
	errorHandler(&b, fang.Styles{}, errSilent)
	if b.Len() != 0 {
		t.Errorf("errSilent printed %q", b.String())
	}
	errorHandler(&b, fang.Styles{}, errors.New("boom"))
	if !strings.Contains(strings.ToLower(b.String()), "boom") {
		t.Errorf("a real error must print, got %q", b.String())
	}
	if ignoreAbort(huh.ErrUserAborted) != nil || ignoreAbort(errors.New("x")) == nil {
		t.Error("ignoreAbort")
	}
}

func TestNewAppAndExecute(t *testing.T) {
	a := newApp()
	if a.env.Getenv == nil || a.run == nil || a.runForm == nil || a.runProgress == nil || a.httpGet == nil {
		t.Fatal("newApp left a dependency nil")
	}
	_ = a.interactive()
	orig, origOut, origErr := os.Args, os.Stdout, os.Stderr
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = devNull, devNull
	t.Cleanup(func() {
		os.Args, os.Stdout, os.Stderr = orig, origOut, origErr
		_ = devNull.Close()
	})
	os.Args = []string{"golem-tools", "--help"}
	if code := Execute("0.1.0"); code != 0 {
		t.Fatalf("--help exit = %d", code)
	}
	os.Args = []string{"golem-tools", "no-such-command"}
	if code := Execute("0.1.0"); code != 1 {
		t.Fatalf("unknown command exit = %d", code)
	}
}

func TestInstallFlagSurface(t *testing.T) {
	h := newCmdHarness(t, false)
	fl := newInstallCmd(h.app).Flags()
	cases := []struct {
		flag       string
		wantExists bool
		wantHidden bool
	}{
		{flag: "all", wantExists: true, wantHidden: true},
		{flag: "required", wantExists: true, wantHidden: true},
		{flag: "recommended", wantExists: true, wantHidden: true},
		{flag: "yes", wantExists: true},
	}
	for _, tc := range cases {
		t.Run(tc.flag, func(t *testing.T) {
			f := fl.Lookup(tc.flag)
			if (f != nil) != tc.wantExists {
				t.Fatalf("flag --%s exists = %v, want %v", tc.flag, f != nil, tc.wantExists)
			}
			if f != nil && (f.Hidden != tc.wantHidden || (tc.wantHidden && f.Deprecated == "")) {
				t.Errorf("--%s hidden = %v deprecated = %q, want hidden=%v", tc.flag, f.Hidden, f.Deprecated, tc.wantHidden)
			}
		})
	}
}

func TestNewEngine(t *testing.T) {
	m, err := manifest.Load()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		noHome  bool
		wantErr bool
	}{
		{name: "a workstation"},
		{name: "no state dir without a home", noHome: true, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newCmdHarness(t, false)
			if tc.noHome {
				h.app.env.HomeDir = func() (string, error) { return "", errors.New("no home") }
			}
			e, err := h.app.newEngine(m, nil, io.Discard, cmdNopReporter{})
			if tc.wantErr {
				if err == nil {
					t.Fatal("want a state dir error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			o := e.Options
			if o.Home != h.home || o.Shell != "/bin/bash" ||
				o.StateDir != filepath.Join(h.home, ".local", "state", "golem") || e.Observed.Available {
				t.Errorf("engine options = %+v, observed %+v", o, e.Observed)
			}
		})
	}
}

// TestInstallNeverEditsShellFiles: the setup lines are printed, and a shell
// file the user already has is left byte for byte.
func TestInstallNeverEditsShellFiles(t *testing.T) {
	h := newCmdHarness(t, false)
	rc := filepath.Join(h.home, ".bashrc")
	const own = "alias ll='ls -l'\n"
	if err := os.WriteFile(rc, []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := h.exec("install", "gh"); err != nil {
		t.Fatalf("install: %v\n%s", err, h.stderr)
	}
	got, err := os.ReadFile(rc)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != own {
		t.Errorf("shell file edited:\n%s", got)
	}
	if !strings.Contains(h.stderr.String(), "golem does not edit shell files") {
		t.Errorf("stderr lacks the manual setup:\n%s", h.stderr)
	}
}
