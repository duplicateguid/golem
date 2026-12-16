package ejectcli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestFlags_Register(t *testing.T) {
	var f Flags
	cmd := &cobra.Command{Use: "validate"}
	f.Register(cmd)

	for _, name := range []string{"plan", "dry-run"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("flag --%s not registered", name)
		}
	}
	// The inline eject flags were removed.
	for _, name := range []string{"eject", "force", "yes"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Errorf("removed flag --%s is still registered", name)
		}
	}
}

func TestFlags_planRequested(t *testing.T) {
	tests := []struct {
		name string
		f    Flags
		want bool
	}{
		{"neither", Flags{}, false},
		{"plan", Flags{Plan: true}, true},
		{"dry-run alias", Flags{DryRun: true}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.f.planRequested(); got != tt.want {
				t.Errorf("planRequested() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHandle_NoFlags_NotHandled(t *testing.T) {
	var f Flags
	var out bytes.Buffer
	handled, err := f.Handle("validate", t.TempDir(), nil, &out)
	if handled {
		t.Error("Handle() handled = true, want false when no plan flag set")
	}
	if err != nil {
		t.Errorf("Handle() err = %v, want nil", err)
	}
	if out.Len() != 0 {
		t.Errorf("Handle() wrote output %q, want empty", out.String())
	}
}

func TestHandle_UnknownCommand(t *testing.T) {
	f := Flags{Plan: true}
	var out bytes.Buffer
	handled, err := f.Handle("frobnicate", t.TempDir(), nil, &out)
	if !handled {
		t.Error("Handle() handled = false, want true")
	}
	if err == nil {
		t.Error("Handle() err = nil, want error for unknown command")
	}
}

// TestHandle_Plan covers the surviving --plan / --dry-run preview: it labels
// each step built-in vs task (with the exact `task <name>` invocation for
// overrides), and executes nothing (no sibling taskfile is written).
func TestHandle_Plan(t *testing.T) {
	tests := []struct {
		name        string
		present     []string // task names the resolver reports as ejected (present)
		f           Flags
		wantContain []string
		wantAbsent  []string
	}{
		{
			name:        "no overrides labels every step built-in",
			present:     nil,
			f:           Flags{Plan: true},
			wantContain: []string{"Plan for: gol validate", "Validate charts", "built-in", "Security scans"},
			wantAbsent:  []string{"task       →"},
		},
		{
			name:        "override labels the step as task with its invocation",
			present:     []string{"validate-charts"},
			f:           Flags{Plan: true},
			wantContain: []string{"Validate charts", "task       → task validate-charts", "Security scans", "built-in"},
		},
		{
			name:        "dry-run alias renders the same preview",
			present:     nil,
			f:           Flags{DryRun: true},
			wantContain: []string{"Plan for: gol validate", "built-in"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withResolverTasks(t, tt.present...)
			dir := t.TempDir()
			var out bytes.Buffer

			handled, err := tt.f.Handle("validate", dir, nil, &out)
			if !handled || err != nil {
				t.Fatalf("Handle() = (%v, %v), want (true, nil)", handled, err)
			}
			got := out.String()
			for _, want := range tt.wantContain {
				if !strings.Contains(got, want) {
					t.Errorf("plan output missing %q in:\n%s", want, got)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(got, absent) {
					t.Errorf("plan output unexpectedly contains %q in:\n%s", absent, got)
				}
			}
			// A plan must not write any files.
			if _, statErr := os.Stat(filepath.Join(dir, "golem-validate-tasks.yaml")); statErr == nil {
				t.Error("plan wrote golem-validate-tasks.yaml; want no filesystem changes")
			}
		})
	}
}

// TestHandle_PlanScoped restricts the preview to a subset of steps.
func TestHandle_PlanScoped(t *testing.T) {
	withResolverTasks(t)
	dir := t.TempDir()
	var out bytes.Buffer

	f := Flags{Plan: true}
	handled, err := f.Handle("validate", dir, []string{"validate-security"}, &out)
	if !handled || err != nil {
		t.Fatalf("Handle() = (%v, %v), want (true, nil)", handled, err)
	}
	got := out.String()
	if !strings.Contains(got, "Security scans") {
		t.Errorf("scoped plan missing Security scans in:\n%s", got)
	}
	if strings.Contains(got, "Validate charts") {
		t.Errorf("scoped plan unexpectedly rendered Validate charts in:\n%s", got)
	}
	if !strings.Contains(got, "gol validate (validate-security)") {
		t.Errorf("scoped plan title missing scope in:\n%s", got)
	}
}
