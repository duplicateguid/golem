package cmdutil

import (
	"strings"
	"testing"
)

func TestValidateNamespace(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		wantErr   bool
	}{
		{name: "empty means kube-context", namespace: ""},
		{name: "simple", namespace: "my-ns"},
		{name: "digits", namespace: "ns1"},
		{name: "single character", namespace: "a"},
		{name: "max length", namespace: strings.Repeat("a", maxNamespaceLength)},
		{name: "too long", namespace: strings.Repeat("a", maxNamespaceLength+1), wantErr: true},
		{name: "shell command separator", namespace: "bad; touch pwned", wantErr: true},
		{name: "command substitution", namespace: "$(id)", wantErr: true},
		{name: "space", namespace: "my ns", wantErr: true},
		{name: "uppercase", namespace: "MyNs", wantErr: true},
		{name: "leading hyphen", namespace: "-ns", wantErr: true},
		{name: "trailing hyphen", namespace: "ns-", wantErr: true},
		{name: "dot", namespace: "my.ns", wantErr: true},
		{name: "flag injection", namespace: "--kube-context=other", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateNamespace(tt.namespace)
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("ValidateNamespace(%q) error = %v", tt.namespace, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateNamespace(%q) = nil, want an error", tt.namespace)
			}
			if !strings.Contains(err.Error(), "invalid --namespace") {
				t.Errorf("error %q should name the flag", err)
			}
		})
	}
}
