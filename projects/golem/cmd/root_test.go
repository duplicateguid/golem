package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
	"github.com/duplicateguid/golem/projects/golem/internal/preflight"
	"github.com/duplicateguid/golem/projects/golem/internal/sudoutil"
	"github.com/duplicateguid/golem/projects/golem/internal/updater"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func TestNoSudoFlagValueSetsUseSudo(t *testing.T) {
	tests := []struct {
		name        string
		initial     bool
		value       string
		wantUseSudo bool
	}{
		{name: "true disables sudo", initial: true, value: "true", wantUseSudo: false},
		{name: "false enables sudo", initial: false, value: "false", wantUseSudo: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			t.Cleanup(config.ResetInvocationOverrides)
			viper.Set("use-sudo", tt.initial)

			value := &noSudoFlagValue{}
			if err := value.Set(tt.value); err != nil {
				t.Fatalf("Set() unexpected error: %v", err)
			}
			if got := config.UseSudo(); got != tt.wantUseSudo {
				t.Fatalf("UseSudo() = %v, want %v", got, tt.wantUseSudo)
			}
			// The flag belongs to the invocation, not to the config file, so
			// it must not have become part of viper's serialized settings.
			if _, ok := viper.AllSettings()["use-sudo"]; ok && viper.GetBool("use-sudo") != tt.initial {
				t.Fatalf("--no-sudo leaked into viper settings: %v", viper.AllSettings()["use-sudo"])
			}
		})
	}
}

func TestRootCmd_Exists(t *testing.T) {
	if rootCmd == nil {
		t.Error("rootCmd should be defined")
	}
}

func TestRootCmd_Use(t *testing.T) {
	if rootCmd.Use != "gol" {
		t.Errorf("expected Use 'gol', got %q", rootCmd.Use)
	}
}

func TestRootCmd_HasShortDescription(t *testing.T) {
	if rootCmd.Short == "" {
		t.Error("rootCmd should have a Short description")
	}
}

func TestRootCmd_HasLongDescription(t *testing.T) {
	if rootCmd.Long == "" {
		t.Error("rootCmd should have a Long description")
	}
}

func TestRootCmd_VerboseFlag(t *testing.T) {
	flag := rootCmd.PersistentFlags().Lookup("verbose")
	if flag == nil {
		t.Fatal("expected --verbose persistent flag")
	}
	if flag.Shorthand != "v" {
		t.Errorf("expected shorthand 'v', got %q", flag.Shorthand)
	}
	if flag.DefValue != "false" {
		t.Errorf("expected default 'false', got %q", flag.DefValue)
	}
}

func TestRootCmd_PrereleaseNameFlag(t *testing.T) {
	flag := rootCmd.PersistentFlags().Lookup("prerelease-name")
	if flag == nil {
		t.Fatal("expected --prerelease-name persistent flag")
	}
	if flag.DefValue != "" {
		t.Errorf("expected empty default, got %q", flag.DefValue)
	}
}

func TestRootCmd_ConfigFlag(t *testing.T) {
	flag := rootCmd.PersistentFlags().Lookup("config")
	if flag == nil {
		t.Fatal("expected --config persistent flag")
	}
	if flag.DefValue != "" {
		t.Errorf("expected empty default, got %q", flag.DefValue)
	}
}

func TestConfigDirFromArgs(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"absent", []string{"config", "edit"}, ""},
		{"separate value", []string{"--config", "/tmp/golem"}, "/tmp/golem"},
		{"equals form", []string{"--config=/tmp/golem"}, "/tmp/golem"},
		{"after subcommand", []string{"config", "edit", "--config", "/tmp/x"}, "/tmp/x"},
		{"value is trimmed", []string{"--config", "  /tmp/x  "}, "/tmp/x"},
		{"missing value", []string{"config", "--config"}, ""},
		{"empty equals value", []string{"--config="}, ""},
		{"stops at double dash", []string{"plugin", "--", "--config", "/tmp/x"}, ""},
		{"not confused by similar flag", []string{"--config-file", "/tmp/x"}, ""},
		// pflag gives --config to --cluster as its value, so nothing here names a
		// config directory. The pre-scan has to consult the resolved command's
		// flags to see that.
		{"subcommand flag consumes the token", []string{"deploy", "--cluster", "--config", "/tmp/x"}, ""},
		// Inherited persistent flags still have to resolve once the scan has
		// switched to the subcommand's own flag set.
		{"inherited flag still consumes the token", []string{"deploy", "--prerelease-name", "--config", "/tmp/x"}, ""},
		{"still found after a subcommand boolean flag", []string{"deploy", "--run-helm-tests", "--config", "/tmp/x"}, "/tmp/x"},
		// Completion scripts invoke the binary as `golem __complete <original
		// args...>`. Cobra has not registered that command yet at scan time,
		// so without skipping the token the scan would treat it as a plugin
		// and stop, and completions would be computed against the default
		// config instead of the one the user typed.
		{"completion request", []string{"__complete", "config", "edit", "--config", "/tmp/x", ""}, "/tmp/x"},
		{"completion request without descriptions", []string{"__completeNoDesc", "--config=/tmp/x", "config", ""}, "/tmp/x"},
		{"completion request over a passthrough command", []string{"__complete", "someplugin", "--config", "/tmp/x"}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := configDirFromArgs(tt.args); got != tt.want {
				t.Errorf("configDirFromArgs(%q) = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
}

func TestVerbose(t *testing.T) {
	tests := []struct {
		name string
		val  bool
		want bool
	}{
		{"default false", false, false},
		{"when set true", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			swapFunc(t, &verbose, tt.val)
			if got := Verbose(); got != tt.want {
				t.Errorf("Verbose() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRootCmd_HasPersistentPreRun(t *testing.T) {
	if rootCmd.PersistentPreRunE == nil {
		t.Error("rootCmd should have PersistentPreRunE set")
	}
}

func TestRootCmd_RegistersSkipPreflightFlag(t *testing.T) {
	if rootCmd.PersistentFlags().Lookup("skip-preflight") == nil {
		t.Error("expected --skip-preflight persistent flag to be registered")
	}
}

func TestRootCmd_TraverseRunHooksEnabled(t *testing.T) {
	if !cobra.EnableTraverseRunHooks {
		t.Error("EnableTraverseRunHooks must be true so the root preflight runs for commands with their own PersistentPreRun")
	}
}

func TestRootCmd_ExecuteHelp(t *testing.T) {
	buf := new(bytes.Buffer)
	rootCmd.SetOut(buf)
	rootCmd.SetErr(buf)
	rootCmd.SetArgs([]string{"--help"})
	defer func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
		rootCmd.SetArgs(nil)
	}()

	err := rootCmd.Execute()
	if err != nil {
		t.Fatalf("Execute --help should not error: %v", err)
	}
	out := buf.String()
	if len(out) == 0 {
		t.Error("expected help output, got empty")
	}
}

func TestSkipUpdateCommands_Contains(t *testing.T) {
	expected := []string{"version", "help", "completion", "update"}
	for _, name := range expected {
		if !skipUpdateCommands[name] {
			t.Errorf("expected %q in skipUpdateCommands", name)
		}
	}
}

func TestSkipUpdateCommands_ExcludesBuildDeploy(t *testing.T) {
	shouldNotSkip := []string{"build", "deploy", "publish", "validate"}
	for _, name := range shouldNotSkip {
		if skipUpdateCommands[name] {
			t.Errorf("expected %q NOT in skipUpdateCommands", name)
		}
	}
}

func TestRootCmd_SubcommandRegistration(t *testing.T) {
	subcommands := make(map[string]bool)
	for _, sub := range rootCmd.Commands() {
		subcommands[sub.Name()] = true
	}
	expectedSubs := []string{"version", "update", "completion", "plugin"}
	for _, name := range expectedSubs {
		if !subcommands[name] {
			t.Errorf("expected subcommand %q to be registered on rootCmd", name)
		}
	}
}

// ---------- runAutoUpdate tests ----------

func TestRunAutoUpdate_SkippedCommands(t *testing.T) {
	for name := range skipUpdateCommands {
		t.Run(name, func(t *testing.T) {
			called := false
			swapFunc(t, &checkAndUpdateFn, func(string) (string, error) {
				called = true
				return "", nil
			})
			cmd := &cobra.Command{Use: name}
			runAutoUpdate(cmd)
			if called {
				t.Errorf("checkAndUpdateFn should not be called for %q", name)
			}
		})
	}
}

func TestRunAutoUpdate(t *testing.T) {
	tests := []struct {
		name          string
		checkTag      string
		checkErr      error
		execErr       error
		reexecErr     error
		wantStderr    string
		notWantStderr string
	}{
		{
			name:       "no update available",
			checkTag:   "",
			checkErr:   nil,
			wantStderr: "",
		},
		{
			name:       "generic error logged",
			checkTag:   "",
			checkErr:   errors.New("network timeout"),
			wantStderr: "",
		},
		{
			name:       "update applied and reexec succeeds",
			checkTag:   "v1.2.3",
			checkErr:   updater.ErrUpdateApplied,
			execErr:    nil,
			reexecErr:  nil,
			wantStderr: "",
		},
		{
			name:          "update applied but os.Executable fails",
			checkTag:      "v1.2.3",
			checkErr:      updater.ErrUpdateApplied,
			execErr:       errors.New("bad exe"),
			wantStderr:    "could not determine executable path",
			notWantStderr: "could not re-exec",
		},
		{
			name:       "update applied but reexec fails",
			checkTag:   "v1.2.3",
			checkErr:   updater.ErrUpdateApplied,
			execErr:    nil,
			reexecErr:  errors.New("reexec boom"),
			wantStderr: "could not re-exec after update",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			swapFunc(t, &checkAndUpdateFn, func(string) (string, error) {
				return tt.checkTag, tt.checkErr
			})
			swapFunc(t, &fetchReleaseBodyFn, func(string) (string, error) {
				return "", nil
			})
			swapFunc(t, &osExecutableFn, func() (string, error) {
				return "/fake/bin", tt.execErr
			})
			swapFunc(t, &reexecFn, func(string) error {
				return tt.reexecErr
			})

			cmd := &cobra.Command{Use: "build"}
			out := captureStderr(t, func() { runAutoUpdate(cmd) })

			if tt.wantStderr != "" && !strings.Contains(out, tt.wantStderr) {
				t.Errorf("stderr = %q, want substring %q", out, tt.wantStderr)
			}
			if tt.notWantStderr != "" && strings.Contains(out, tt.notWantStderr) {
				t.Errorf("stderr = %q, should not contain %q", out, tt.notWantStderr)
			}
		})
	}
}

func TestRunAutoUpdate_PrintsReleaseNotesOnUpdate(t *testing.T) {
	swapFunc(t, &checkAndUpdateFn, func(string) (string, error) {
		return "v2.0.0", updater.ErrUpdateApplied
	})
	swapFunc(t, &fetchReleaseBodyFn, func(tag string) (string, error) {
		return fmt.Sprintf("notes for %s", tag), nil
	})
	swapFunc(t, &osExecutableFn, func() (string, error) { return "/fake", nil })
	swapFunc(t, &reexecFn, func(string) error { return nil })

	cmd := &cobra.Command{Use: "build"}
	out := captureStderr(t, func() { runAutoUpdate(cmd) })

	if !strings.Contains(out, "notes for v2.0.0") {
		t.Errorf("expected release notes in stderr, got %q", out)
	}
}

// ---------- PersistentPreRunE tests ----------

// preRunTestSeams neutralizes the root pre-run's external effects: auto-update,
// the cache-gated preflight and drift detection all
// become deterministic no-ops so the hook can be exercised without touching the
// network, the process PATH or the filesystem.
func preRunTestSeams(t *testing.T) {
	t.Helper()
	swapFunc(t, &checkAndUpdateFn, func(string) (string, error) { return "", nil })
	swapFunc(t, &preflightRunFn, func(preflight.Options) error { return nil })
	swapFunc(t, &getwdForDriftFn, func() (string, error) { return t.TempDir(), nil })
}

func TestPersistentPreRunE_SetsDebugOnVerbose(t *testing.T) {
	preRunTestSeams(t)
	swapFunc(t, &verbose, true)

	cmd := &cobra.Command{Use: "build"}
	if err := rootCmd.PersistentPreRunE(cmd, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPersistentPreRunE_NonVerboseDoesNotError(t *testing.T) {
	preRunTestSeams(t)
	swapFunc(t, &verbose, false)

	cmd := &cobra.Command{Use: "build"}
	if err := rootCmd.PersistentPreRunE(cmd, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// The root pre-run must surface a preflight hard-gate error so cobra aborts the
// command with a non-zero exit.
func TestPersistentPreRunE_PropagatesPreflightError(t *testing.T) {
	preRunTestSeams(t)
	swapFunc(t, &verbose, false)
	sentinel := errors.New("mandatory tools missing")
	swapFunc(t, &preflightRunFn, func(preflight.Options) error { return sentinel })

	cmd := &cobra.Command{Use: "build"}
	err := rootCmd.PersistentPreRunE(cmd, nil)
	if !errors.Is(err, sentinel) {
		t.Fatalf("error = %v, want %v", err, sentinel)
	}
}

// Auto-update must run before the preflight: a newer binary re-execs and the
// updated process then runs its own preflight.
func TestPersistentPreRunE_AutoUpdateRunsBeforePreflight(t *testing.T) {
	preRunTestSeams(t)
	swapFunc(t, &verbose, false)

	var order []string
	swapFunc(t, &checkAndUpdateFn, func(string) (string, error) {
		order = append(order, "update")
		return "", nil
	})
	swapFunc(t, &preflightRunFn, func(preflight.Options) error {
		order = append(order, "preflight")
		return nil
	})

	cmd := &cobra.Command{Use: "build"}
	if err := rootCmd.PersistentPreRunE(cmd, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(order) != 2 || order[0] != "update" || order[1] != "preflight" {
		t.Errorf("order = %v, want [update preflight]", order)
	}
}

// ---------- Execute tests ----------

func TestExecute_Help(t *testing.T) {
	// Execute with --help should succeed without calling os.Exit.
	rootCmd.SetArgs([]string{"--help"})
	t.Cleanup(func() { rootCmd.SetArgs(nil) })

	// Stub osExitFn to prevent actual exit.
	swapFunc(t, &osExitFn, func(code int) {
		t.Fatalf("os.Exit(%d) should not be called for --help", code)
	})

	// Capture stdout to suppress help output.
	_ = captureStdout(t, func() {
		Execute()
	})
}

// TestConfigDirFromArgs_StopsAtPassthroughCommands verifies that the pre-scan
// never claims a flag that belongs to a command owning its own arguments.
// Plugin commands are not registered when the scan runs and forward their
// arguments verbatim, so `gol <plugin> --config plugin.yaml` must not
// redirect Golem's config directory (which would also break discovery of the
// very plugin being invoked).
func TestConfigDirFromArgs_StopsAtPassthroughCommands(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "global flag before any command", args: []string{"--config", "/tmp/cfg", "version"}, want: "/tmp/cfg"},
		{name: "global flag with equals", args: []string{"--config=/tmp/cfg"}, want: "/tmp/cfg"},
		{name: "flag after a built-in command", args: []string{"config", "edit", "--config", "/tmp/cfg"}, want: "/tmp/cfg"},
		{name: "a relocated command owns its flags", args: []string{"cluster", "add", "--config", "/tmp/cfg"}, want: ""},
		{name: "unknown command owns its flags", args: []string{"myplugin", "--config", "plugin.yaml"}, want: ""},
		{name: "unknown command with equals form", args: []string{"myplugin", "--config=plugin.yaml"}, want: ""},
		{name: "unknown subcommand of a plugin", args: []string{"myplugin", "run", "--config", "plugin.yaml"}, want: ""},
		{name: "explicit terminator", args: []string{"--", "--config", "/tmp/cfg"}, want: ""},
		{name: "other global flags do not stop the scan", args: []string{"-v", "--config", "/tmp/cfg"}, want: "/tmp/cfg"},
		{name: "no config flag", args: []string{"config", "edit"}, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := configDirFromArgs(tt.args); got != tt.want {
				t.Errorf("configDirFromArgs(%v) = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
}

// TestConfigDirFromArgs_SkipsGlobalFlagValues verifies the pre-scan does not
// mistake the value of another global flag for a command name. Stopping early
// there would silently initialise configuration from the default directory
// even though --config appears later on the same command line.
func TestConfigDirFromArgs_SkipsGlobalFlagValues(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "value of a preceding string flag is not a command",
			args: []string{"--prerelease-name", "alpha", "--config", "/tmp/cfg", "version"},
			want: "/tmp/cfg",
		},
		{
			name: "combined form needs no skipping",
			args: []string{"--prerelease-name=alpha", "--config", "/tmp/cfg", "version"},
			want: "/tmp/cfg",
		},
		{
			name: "boolean flag consumes nothing",
			args: []string{"--verbose", "--config", "/tmp/cfg", "version"},
			want: "/tmp/cfg",
		},
		{
			name: "shorthand boolean consumes nothing",
			args: []string{"-v", "--config", "/tmp/cfg", "version"},
			want: "/tmp/cfg",
		},
		{
			name: "a plugin still shields its own --config",
			args: []string{"--prerelease-name", "alpha", "someplugin", "--config", "plugin.yaml"},
			want: "",
		},
		{
			name: "a repeated flag keeps the last value, as Cobra does",
			args: []string{"--config", "/a", "--config", "/b", "config", "edit"},
			want: "/b",
		},
		{
			name: "the last value wins across both flag forms",
			args: []string{"--config=/a", "--config", "/b", "version"},
			want: "/b",
		},
		{
			name: "a value before a plugin is still ours",
			args: []string{"--config", "/a", "someplugin", "--config", "plugin.yaml"},
			want: "/a",
		},
		{
			name: "scanning stops at the argument terminator",
			args: []string{"--config", "/a", "--", "--config", "/b"},
			want: "/a",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := configDirFromArgs(tc.args); got != tc.want {
				t.Errorf("configDirFromArgs(%v) = %q, want %q", tc.args, got, tc.want)
			}
		})
	}
}

// TestVerboseInArgs covers the pre-scan that raises the log level before
// InitConfig runs. Without it, the debug line naming the chosen config
// directory is emitted before Cobra has parsed --verbose, so `gol -v` never
// shows it — despite the docs pointing users at -v for exactly that.
func TestVerboseInArgs(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{"no args", nil, false},
		{"long form", []string{"--verbose", "version"}, true},
		{"short form", []string{"-v", "version"}, true},
		{"explicit true", []string{"--verbose=true", "version"}, true},
		{"explicit false", []string{"--verbose=false", "version"}, false},
		{"shorthand cluster", []string{"-yv", "init"}, true},
		{"after another global flag", []string{"--prerelease-name", "alpha", "-v", "version"}, true},
		{"not a flag value", []string{"--prerelease-name", "v", "version"}, false},
		{"after the terminator", []string{"--", "-v"}, false},
		{"belongs to a plugin", []string{"someplugin", "-v"}, false},
		{"absent", []string{"config", "edit"}, false},
		{"shorthand explicit false", []string{"-v=false", "version"}, false},
		{"shorthand explicit true", []string{"-v=true", "version"}, true},
		{"shorthand cluster with an explicit false", []string{"-yv=false", "init"}, false},
		{"value binds to the last shorthand only", []string{"-vc=false", "version"}, true},
		{"last occurrence wins, off", []string{"-v", "--verbose=false", "version"}, false},
		{"last occurrence wins, on", []string{"--verbose=false", "-v", "version"}, true},
		{"pflag truthy spellings", []string{"--verbose=1", "version"}, true},
		{"pflag falsy spellings", []string{"--verbose=0", "version"}, false},
		// A shorthand that takes a value swallows the rest of the token, so the
		// "v" in "dev" is part of the value and says nothing about verbosity.
		{"attached shorthand value is not scanned", []string{"deploy", "chart", "-ndev"}, false},
		{"separate shorthand value is not scanned", []string{"deploy", "chart", "-n", "verbose"}, false},
		{"verbose still found after a shorthand value", []string{"deploy", "chart", "-n", "dev", "-v"}, true},
		{"attached value does not hide a preceding -v", []string{"deploy", "chart", "-vndev"}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := verboseInArgs(tt.args); got != tt.want {
				t.Errorf("verboseInArgs(%v) = %v, want %v", tt.args, got, tt.want)
			}
		})
	}
}

func TestNonInteractiveRequested(t *testing.T) {
	tests := []struct {
		name string
		set  bool
		args []string
		want bool
	}{
		{name: "command without the flag", want: false},
		{name: "flag present but unset", set: true, want: false},
		{name: "flag set", set: true, args: []string{"--non-interactive"}, want: true},
		{name: "flag explicitly false", set: true, args: []string{"--non-interactive=false"}, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var nonInteractive bool
			cmd := &cobra.Command{Use: "probe", RunE: func(*cobra.Command, []string) error { return nil }}
			if tt.set {
				cmd.Flags().BoolVar(&nonInteractive, "non-interactive", false, "")
			}
			if err := cmd.ParseFlags(tt.args); err != nil {
				t.Fatalf("ParseFlags: %v", err)
			}
			if got := nonInteractiveRequested(cmd); got != tt.want {
				t.Errorf("nonInteractiveRequested() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestPersistentPreRun_DisablesSudoPromptsBeforeTheAutoUpdater pins the
// ordering: the updater's system install escalates through sudoutil, so a
// --non-interactive command would hang there if never-prompt were only set
// once the command's own RunE started.
func TestPersistentPreRun_DisablesSudoPromptsBeforeTheAutoUpdater(t *testing.T) {
	preRunTestSeams(t)
	swapFunc(t, &verbose, false)
	sudoutil.SetNeverPrompt(false)
	t.Cleanup(func() { sudoutil.SetNeverPrompt(false) })

	promptingDisabled := false
	swapFunc(t, &checkAndUpdateFn, func(string) (string, error) {
		promptingDisabled = sudoutil.NeverPrompt()
		return "", nil
	})

	var nonInteractive bool
	cmd := &cobra.Command{Use: "probe"}
	cmd.Flags().BoolVar(&nonInteractive, "non-interactive", false, "")
	if err := cmd.ParseFlags([]string{"--non-interactive"}); err != nil {
		t.Fatalf("ParseFlags: %v", err)
	}

	if err := rootCmd.PersistentPreRunE(cmd, nil); err != nil {
		t.Fatalf("PersistentPreRunE: %v", err)
	}

	if !promptingDisabled {
		t.Error("sudo prompting was still permitted when the auto-updater ran")
	}
}

// TestScanFlags covers the pre-scan itself. Both --config and --verbose are
// read from its result, so a disagreement about which tokens are flags, which
// are values and where scanning stops would affect them both — which is exactly
// how a shorthand-cluster bug once reached only the verbose reader.
func TestScanFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []flagOccurrence
	}{
		{
			name: "long flag with a separate value",
			args: []string{"--config", "/tmp/x"},
			want: []flagOccurrence{{name: "config", value: "/tmp/x", hasValue: true}},
		},
		{
			name: "long flag with an attached value",
			args: []string{"--config=/tmp/x"},
			want: []flagOccurrence{{name: "config", value: "/tmp/x", hasValue: true}},
		},
		{
			name: "a boolean does not consume the next token",
			args: []string{"--verbose", "version"},
			want: []flagOccurrence{{name: "verbose"}},
		},
		{
			name: "shorthands resolve to their long names",
			args: []string{"-v", "version"},
			want: []flagOccurrence{{name: "verbose"}},
		},
		{
			name: "a shorthand cluster names every flag in it",
			args: []string{"-yv", "init"},
			want: []flagOccurrence{{name: "y"}, {name: "verbose"}},
		},
		{
			name: "a value binds to the shorthand it follows",
			args: []string{"-yv=false", "init"},
			want: []flagOccurrence{{name: "y"}, {name: "verbose", value: "false", hasValue: true}},
		},
		{
			name: "a value-taking shorthand swallows the rest of the token",
			args: []string{"deploy", "chart", "-ndev"},
			want: []flagOccurrence{{name: "namespace", value: "dev", hasValue: true}},
		},
		{
			name: "a value-taking shorthand takes the next token when nothing is attached",
			args: []string{"deploy", "chart", "-n", "dev"},
			want: []flagOccurrence{{name: "namespace", value: "dev", hasValue: true}},
		},
		{
			name: "flags before the value-taking shorthand are still named",
			args: []string{"deploy", "chart", "-vndev"},
			want: []flagOccurrence{{name: "verbose"}, {name: "namespace", value: "dev", hasValue: true}},
		},
		{
			name: "scanning stops at the terminator",
			args: []string{"--verbose", "--", "--config", "/tmp/x"},
			want: []flagOccurrence{{name: "verbose"}},
		},
		{
			name: "scanning stops at a command that owns its arguments",
			args: []string{"someplugin", "--config", "/tmp/x"},
			want: nil,
		},
		{
			name: "a subcommand flag consumes the token pflag would give it",
			args: []string{"deploy", "--cluster", "--config", "/tmp/x"},
			want: []flagOccurrence{{name: "cluster", value: "--config", hasValue: true}},
		},
		{
			name: "a trailing flag with no value left has none",
			args: []string{"config", "--config"},
			want: []flagOccurrence{{name: "config"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := scanFlags(tt.args)
			if len(got) != len(tt.want) {
				t.Fatalf("scanFlags(%v) = %+v, want %+v", tt.args, got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("scanFlags(%v)[%d] = %+v, want %+v", tt.args, i, got[i], tt.want[i])
				}
			}
		})
	}
}
