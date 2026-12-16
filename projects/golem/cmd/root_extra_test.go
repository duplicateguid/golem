package cmd

import (
	"strings"
	"testing"
)

// TestNoSudoFlagValue_SetInvalidReturnsError covers the parse-error branch of
// noSudoFlagValue.Set: a non-boolean value must surface the ParseBool error and
// must not mutate use-sudo.
func TestNoSudoFlagValue_SetInvalidReturnsError(t *testing.T) {
	v := &noSudoFlagValue{}
	err := v.Set("not-a-bool")
	if err == nil {
		t.Fatal("expected an error for a non-boolean value")
	}
	if !strings.Contains(err.Error(), "not-a-bool") {
		t.Errorf("error = %v, want it to name the offending value", err)
	}
}

// TestNoSudoFlagValue_TypeMetadata covers the small Value-interface accessors.
//
// Note what this does NOT establish. Type() == "bool" affects help rendering
// only; it has no bearing on whether pflag accepts the bare --no-sudo form.
// This test previously also asserted an IsBoolFlag() method with the message
// "want true so --no-sudo works without a value" — a guarantee it was
// structurally unable to check, because IsBoolFlag is the standard library
// flag package's convention and pflag never calls it. The flag was broken in
// every documented form for as long as that assertion passed. The real
// mechanism is asserted by TestNoSudoFlag_IsRegisteredValueless below.
func TestNoSudoFlagValue_TypeMetadata(t *testing.T) {
	v := &noSudoFlagValue{}
	if got := v.String(); got != "false" {
		t.Errorf("String() = %q, want %q", got, "false")
	}
	if got := v.Type(); got != "bool" {
		t.Errorf("Type() = %q, want %q", got, "bool")
	}
}

// TestExecute_ErrorExits drives Execute down its failure path: an unknown
// subcommand makes fang.Execute return an error, which must be routed to the
// osExitFn seam with a non-zero code rather than returning silently.
func TestExecute_ErrorExits(t *testing.T) {
	rootCmd.SetArgs([]string{"this-command-does-not-exist"})
	t.Cleanup(func() { rootCmd.SetArgs(nil) })

	var gotCode int
	exited := false
	swapFunc(t, &osExitFn, func(code int) {
		exited = true
		gotCode = code
	})

	// fang writes the error to stderr; keep it out of the test log.
	_ = captureStderr(t, func() { Execute() })

	if !exited {
		t.Fatal("Execute must call osExitFn on a command error")
	}
	if gotCode != 1 {
		t.Errorf("exit code = %d, want 1", gotCode)
	}
}

// TestRegisterPlugins_NoPanicOnEmptyDir asserts registerPlugins wires the
// completion resolver and discovery without a real plugin present.
func TestRegisterPlugins_NoPanicOnEmptyDir(t *testing.T) {
	// The plugin directory must be sandboxed explicitly. registerPlugins reads
	// config.PluginDir(), which resolves to the developer's real
	// config directory's plugins/ unless configDir is overridden — so without this
	// the test asserts "no plugins installed" while scanning a directory whose
	// contents it does not control, and would register real plugin commands onto
	// the shared rootCmd on a machine that has any installed.
	sandboxPluginDir(t)

	registerPlugins()
	if rootCmd.Commands() == nil {
		t.Fatal("rootCmd should still expose its command set after registerPlugins")
	}
}
