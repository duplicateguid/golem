package cmd

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"

	"github.com/duplicateguid/golem/projects/golem/internal/config"
)

// mustUserHome resolves the home directory the way production code does, so a
// test can prove its t.Setenv("HOME", ...) redirection actually took before it
// runs anything that could touch a real home.
func mustUserHome(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("os.UserHomeDir() error: %v", err)
	}
	return home
}

// newDiscardWriter returns a writer for cobra output a test does not assert on.
func newDiscardWriter() io.Writer { return io.Discard }

// globalFlagSet builds a flag set carrying the same global flags the real root
// command registers, so a parse here exercises the same registration path
// without mutating the package-level rootCmd that other tests share.
//
// It deliberately mirrors root.go's init() rather than reaching into rootCmd:
// asserting against a copy that drifted would be worse than no test, so
// TestNoSudoFlag_IsRegisteredValueless below asserts the REAL rootCmd flag.
func globalFlagSet(t *testing.T) *pflag.FlagSet {
	t.Helper()
	fs := pflag.NewFlagSet("gol", pflag.ContinueOnError)
	var v bool
	var name string
	fs.BoolVarP(&v, "verbose", "v", false, "verbose")
	fs.StringVar(&name, "prerelease-name", "", "prerelease")
	fs.Var(&noSudoFlagValue{}, "no-sudo", "no sudo")
	fs.Lookup("no-sudo").NoOptDefVal = "true"
	return fs
}

// isolateSudoState gives each case a private viper key and a disposable HOME.
//
// The HOME redirection matters because these cases run against the UNFIXED
// code during the failing-first run, where --no-sudo swallows the following
// token. Every argument below is therefore a literal that names nothing on
// disk, and HOME points at a temp dir so no code path reached from a
// misparse can resolve a real home directory.
func isolateSudoState(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := mustUserHome(t); got != home {
		t.Fatalf("HOME redirection did not take: os.UserHomeDir() = %q, want %q", got, home)
	}
	viper.Set("use-sudo", true)
	t.Cleanup(func() { viper.Set("use-sudo", true) })
	config.ResetInvocationOverrides()
	t.Cleanup(config.ResetInvocationOverrides)
}

// TestNoSudoFlag_IsRegisteredValueless asserts the mechanism pflag actually
// consults. pflag decides whether a flag may be written without a value SOLELY
// by NoOptDefVal; Type() and the (now deleted) IsBoolFlag() have no say. An
// empty NoOptDefVal here means every documented form of --no-sudo is rejected,
// which is the state this asserts against on the real root command.
func TestNoSudoFlag_IsRegisteredValueless(t *testing.T) {
	flag := rootCmd.PersistentFlags().Lookup("no-sudo")
	if flag == nil {
		t.Fatal("--no-sudo is not registered on the root command's persistent flags")
	}
	if flag.NoOptDefVal != "true" {
		t.Errorf("NoOptDefVal = %q, want %q; pflag requires this for the bare --no-sudo form and consults nothing else",
			flag.NoOptDefVal, "true")
	}
}

// TestNoSudoFlag_DocumentedForms covers every form of --no-sudo the help text
// and the five documentation references imply, plus the undocumented ones.
//
// The `wantSudo` column is the point: it is not enough that parsing succeeds,
// the flag must actually flip use-sudo. A test asserting only "no parse error"
// would pass on a flag that parsed and did nothing.
func TestNoSudoFlag_DocumentedForms(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantErr  bool
		wantSudo bool // expected viper use-sudo after parsing
		wantRest []string
	}{
		{
			name:     "bare flag then a subcommand — the form docs/troubleshooting publishes",
			args:     []string{"--no-sudo", "config", "remote", "show"},
			wantSudo: false,
			wantRest: []string{"config", "remote", "show"},
		},
		{
			name:     "bare flag then a positional",
			args:     []string{"--no-sudo", "myapp"},
			wantSudo: false,
			wantRest: []string{"myapp"},
		},
		{
			name:     "bare flag as the final argument",
			args:     []string{"--no-sudo"},
			wantSudo: false,
			wantRest: nil,
		},
		{
			name:     "bare flag followed by another flag",
			args:     []string{"--no-sudo", "--verbose"},
			wantSudo: false,
			wantRest: nil,
		},
		{
			name:     "bare flag after a positional",
			args:     []string{"myapp", "--no-sudo"},
			wantSudo: false,
			wantRest: []string{"myapp"},
		},
		{
			name:     "explicit true — the only form that ever worked",
			args:     []string{"--no-sudo=true", "version"},
			wantSudo: false,
			wantRest: []string{"version"},
		},
		{
			name:     "explicit false leaves sudo enabled",
			args:     []string{"--no-sudo=false", "version"},
			wantSudo: true,
			wantRest: []string{"version"},
		},
		{
			// pflag never consumes a following token for a NoOptDefVal flag, so
			// the space-separated form parses the flag as true and leaves the
			// literal "true" as a positional. Recorded as observed behaviour,
			// not as an endorsement of the form.
			name:     "space-separated true is not a value, it is a positional",
			args:     []string{"--no-sudo", "true"},
			wantSudo: false,
			wantRest: []string{"true"},
		},
		{
			name:    "an explicit non-boolean value is still rejected",
			args:    []string{"--no-sudo=banana"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			isolateSudoState(t)
			fs := globalFlagSet(t)

			err := fs.Parse(tt.args)

			if tt.wantErr {
				if err == nil {
					t.Fatalf("Parse(%q) = nil, want an error", tt.args)
				}
				if !strings.Contains(err.Error(), "banana") {
					t.Errorf("error = %v, want it to name the rejected value", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse(%q) returned %v, want nil — this form is documented and must work", tt.args, err)
			}
			if got := config.UseSudo(); got != tt.wantSudo {
				t.Errorf("use-sudo = %v, want %v — the flag parsed but did not take effect", got, tt.wantSudo)
			}
			if got := fs.Args(); !equalStrings(got, tt.wantRest) {
				t.Errorf("remaining args = %q, want %q — the flag consumed a token it does not own", got, tt.wantRest)
			}
		})
	}
}

// TestNoSudoFlag_DoesNotSwallowSubcommandDuringLookup guards the other half of the flag's contract:
// cobra locates a subcommand by stripping flags from the command line,
// and it uses NoOptDefVal to decide whether a flag takes the next token. With
// NoOptDefVal unset, `gol --no-sudo config ...` loses "config" during
// command resolution as well as during parsing.
func TestNoSudoFlag_DoesNotSwallowSubcommandDuringLookup(t *testing.T) {
	isolateSudoState(t)

	root := &cobra.Command{Use: "gol", Run: func(*cobra.Command, []string) {}}
	root.PersistentFlags().AddFlagSet(globalFlagSet(t))

	var reached bool
	root.AddCommand(&cobra.Command{
		Use: "target",
		Run: func(*cobra.Command, []string) { reached = true },
	})

	root.SetArgs([]string{"--no-sudo", "target"})
	root.SetOut(newDiscardWriter())
	root.SetErr(newDiscardWriter())

	if err := root.Execute(); err != nil {
		t.Fatalf("Execute() = %v, want nil", err)
	}
	if !reached {
		t.Error("`--no-sudo target` did not reach the target command; the flag consumed the subcommand name")
	}
	if config.UseSudo() {
		t.Error("use-sudo is still true; --no-sudo did not take effect")
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
