package plugin

import (
	"errors"
	"testing"
)

func TestWithReason(t *testing.T) {
	failed := errors.New("exit status 1")
	tests := []struct {
		name string
		out  string
		err  error
		want string
	}{
		{name: "success", out: "gh: ignored"},
		{name: "no output", err: failed, want: "exit status 1"},
		{name: "body then reason", out: "{\"message\":\"x\"}\ngh: Not Found (HTTP 404)\n", err: failed,
			want: "exit status 1: gh: Not Found (HTTP 404)"},
		{name: "unlabelled", out: "\nerror connecting to api.github.com\ncheck your network\n", err: failed,
			want: "exit status 1: error connecting to api.github.com"},
		{name: "body only", out: "{}", err: failed, want: "exit status 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := withReason([]byte(tt.out), tt.err)
			if tt.err == nil {
				if got != nil {
					t.Fatalf("withReason = %v, want nil", got)
				}
				return
			}
			if !errors.Is(got, failed) || got.Error() != tt.want {
				t.Errorf("withReason = %q, want %q", got, tt.want)
			}
		})
	}
}
