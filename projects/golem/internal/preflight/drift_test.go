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
		counts      DriftCounts
		wantEmpty   bool
		wantSubstrs []string
	}{
		{name: "none is empty", action: DriftActionNone, counts: DriftCounts{Modified: 3}, wantEmpty: true},
		{
			name: "nag mentions remediation and plural", action: DriftActionNag, counts: DriftCounts{Modified: 3},
			wantSubstrs: []string{DriftRemediationCmd, "3 golem-managed files have", "⚠"},
		},
		{
			name: "warn mentions CI and remediation", action: DriftActionWarn, counts: DriftCounts{Modified: 2},
			wantSubstrs: []string{DriftRemediationCmd, "CI", "2 golem-managed files have"},
		},
		{
			name: "fail mentions flag and singular", action: DriftActionFail, counts: DriftCounts{Modified: 1},
			wantSubstrs: []string{DriftRemediationCmd, "--fail-on-drift", "1 golem-managed file has", "✗"},
		},
		{name: "unknown is empty", action: DriftAction(99), counts: DriftCounts{Modified: 1}, wantEmpty: true},
		{name: "zero counts is empty", action: DriftActionNag, counts: DriftCounts{}, wantEmpty: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DriftMessage(tt.action, tt.counts)
			if tt.wantEmpty {
				if got != "" {
					t.Fatalf("DriftMessage(%v,%+v) = %q, want empty", tt.action, tt.counts, got)
				}
				return
			}
			for _, sub := range tt.wantSubstrs {
				if !strings.Contains(got, sub) {
					t.Fatalf("DriftMessage(%v,%+v) = %q, want substring %q", tt.action, tt.counts, got, sub)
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
