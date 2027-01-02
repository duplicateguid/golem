package preflight

import (
	"strings"
	"testing"
)

func TestDecideDriftAction(t *testing.T) {
	tests := []struct {
		name        string
		hasDrift    bool
		isCI        bool
		failOnDrift bool
		want        DriftAction
	}{
		{name: "no drift local", hasDrift: false, isCI: false, failOnDrift: false, want: DriftActionNone},
		{name: "no drift CI", hasDrift: false, isCI: true, failOnDrift: false, want: DriftActionNone},
		{name: "no drift even with gate", hasDrift: false, isCI: true, failOnDrift: true, want: DriftActionNone},
		{name: "drift local nags", hasDrift: true, isCI: false, failOnDrift: false, want: DriftActionNag},
		{name: "drift CI warns", hasDrift: true, isCI: true, failOnDrift: false, want: DriftActionWarn},
		{name: "drift local gate fails", hasDrift: true, isCI: false, failOnDrift: true, want: DriftActionFail},
		{name: "drift CI gate fails", hasDrift: true, isCI: true, failOnDrift: true, want: DriftActionFail},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DecideDriftAction(tt.hasDrift, tt.isCI, tt.failOnDrift)
			if got != tt.want {
				t.Fatalf("DecideDriftAction(%v,%v,%v) = %v, want %v",
					tt.hasDrift, tt.isCI, tt.failOnDrift, got, tt.want)
			}
		})
	}
}

func TestDriftActionString(t *testing.T) {
	tests := []struct {
		action DriftAction
		want   string
	}{
		{DriftActionNone, "none"},
		{DriftActionNag, "nag"},
		{DriftActionWarn, "warn"},
		{DriftActionFail, "fail"},
		{DriftAction(99), "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := tt.action.String(); got != tt.want {
				t.Fatalf("DriftAction(%d).String() = %q, want %q", tt.action, got, tt.want)
			}
		})
	}
}

func TestDriftActionIsFatal(t *testing.T) {
	tests := []struct {
		action DriftAction
		want   bool
	}{
		{DriftActionNone, false},
		{DriftActionNag, false},
		{DriftActionWarn, false},
		{DriftActionFail, true},
	}
	for _, tt := range tests {
		t.Run(tt.action.String(), func(t *testing.T) {
			if got := tt.action.IsFatal(); got != tt.want {
				t.Fatalf("%v.IsFatal() = %v, want %v", tt.action, got, tt.want)
			}
		})
	}
}

func TestDriftMessage(t *testing.T) {
	tests := []struct {
		name        string
		action      DriftAction
		count       int
		wantEmpty   bool
		wantSubstrs []string
		wantAbsent  []string
	}{
		{name: "none is empty", action: DriftActionNone, count: 3, wantEmpty: true},
		{
			name: "nag mentions remediation and plural", action: DriftActionNag, count: 3,
			wantSubstrs: []string{DriftRemediationCmd, "3 golem-managed files have", "⚠"},
			wantAbsent:  []string{"gol generate", "not been generated"},
		},
		{
			name: "warn mentions CI and remediation", action: DriftActionWarn, count: 2,
			wantSubstrs: []string{DriftRemediationCmd, "CI", "2 golem-managed files have"},
		},
		{
			name: "fail mentions flag and singular", action: DriftActionFail, count: 1,
			wantSubstrs: []string{DriftRemediationCmd, "--fail-on-drift", "1 golem-managed file has", "✗"},
		},
		{name: "unknown is empty", action: DriftAction(99), count: 1, wantEmpty: true},
		{name: "zero count is empty", action: DriftActionNag, count: 0, wantEmpty: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DriftMessage(tt.action, tt.count)
			if tt.wantEmpty {
				if got != "" {
					t.Fatalf("DriftMessage(%v,%d) = %q, want empty", tt.action, tt.count, got)
				}
				return
			}
			for _, sub := range tt.wantSubstrs {
				if !strings.Contains(got, sub) {
					t.Fatalf("DriftMessage(%v,%d) = %q, want substring %q", tt.action, tt.count, got, sub)
				}
			}
			for _, sub := range tt.wantAbsent {
				if strings.Contains(got, sub) {
					t.Fatalf("DriftMessage(%v,%d) = %q, want no %q", tt.action, tt.count, got, sub)
				}
			}
		})
	}
}

func TestDriftRemediationCmdPointsAtUpdateWorkspace(t *testing.T) {
	if DriftRemediationCmd != "gol update workspace" {
		t.Fatalf("DriftRemediationCmd = %q, want %q (not bare `gol update`)",
			DriftRemediationCmd, "gol update workspace")
	}
}
