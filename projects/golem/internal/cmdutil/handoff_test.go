package cmdutil

import (
	"os"
	"strings"
	"testing"
)

func TestExportHandoff(t *testing.T) {
	const key = "GOLEM_CMDUTIL_HANDOFF_TEST"
	tests := []struct {
		name      string
		value     string
		inherited string
		hadPrev   bool
	}{
		{name: "set without previous", value: "a"},
		{name: "empty value leaves it unset", value: ""},
		{name: "empty value clears inherited", value: "", inherited: "outer", hadPrev: true},
		{name: "value replaces inherited", value: "a", inherited: "outer", hadPrev: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(key, tt.inherited)
			if !tt.hadPrev {
				_ = os.Unsetenv(key)
			}

			cleanup := ExportHandoff(key, tt.value)
			got, set := os.LookupEnv(key)
			if set != (tt.value != "") || got != tt.value {
				t.Errorf("during: %s = %q (set=%v), want %q", key, got, set, tt.value)
			}

			cleanup()
			got, set = os.LookupEnv(key)
			if set != tt.hadPrev || got != tt.inherited {
				t.Errorf("after cleanup: %s = %q (set=%v), want %q (set=%v)", key, got, set, tt.inherited, tt.hadPrev)
			}
		})
	}
}

func TestCheckTestNamespaceHandoff(t *testing.T) {
	tests := []struct {
		name      string
		handoff   string
		namespace string
		wantErr   bool
	}{
		{name: "no parent handoff", namespace: "anything"},
		{name: "no parent handoff and no namespace"},
		{name: "forwarded namespace matches", handoff: "my-ns", namespace: "my-ns"},
		{name: "old task dropped the namespace", handoff: "my-ns", wantErr: true},
		{name: "task hardcodes another namespace", handoff: "my-ns", namespace: "other", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(TestNamespaceHandoffEnv, tt.handoff)
			err := CheckTestNamespaceHandoff("my-chart", tt.namespace)
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("CheckTestNamespaceHandoff() error = %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("CheckTestNamespaceHandoff() error = nil, want a refusal")
			}
			for _, want := range []string{"my-chart", tt.handoff, "{{.NAMESPACE_ARG}}"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not mention %q", err, want)
				}
			}
		})
	}
}
