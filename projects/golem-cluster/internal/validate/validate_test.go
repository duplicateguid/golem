package validate

import (
	"slices"
	"strings"
	"testing"
)

func TestClusterName(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{in: "staging", want: true},
		{in: "a", want: true},
		{in: "prod-2", want: true},
		{in: "", want: false},
		{in: "-lead", want: false},
		{in: "trail-", want: false},
		{in: "has/slash", want: false},
		{in: "has.dot", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := ClusterName(tt.in) == nil; got != tt.want {
				t.Errorf("ClusterName(%q) valid = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestRegistry(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr string
	}{
		{name: "host", in: "registry.example.com"},
		{name: "host and port", in: "registry.example.com:5000"},
		{name: "ipv4", in: "192.0.2.1:5000"},
		{name: "bracketed ipv6 with port", in: "[2001:db8::1]:5000"},
		{name: "bracketed ipv6", in: "[2001:db8::1]"},
		{name: "empty", in: "  ", wantErr: "cannot be empty"},
		{name: "path traversal", in: "../../etc", wantErr: "not a valid hostname"},
		{name: "bad port", in: "registry.example.com:99999", wantErr: "port"},
		{name: "non-numeric port", in: "registry.example.com:http", wantErr: "port"},
		{name: "unbracketed ipv6", in: "2001:db8::1", wantErr: "bracket"},
		{name: "bracketed hostname", in: "[registry.example.com]:5000", wantErr: "not an IP literal"},
		{name: "bracketed hostname no port", in: "[registry.example.com]", wantErr: "not an IP literal"},
		{name: "label too long", in: strings.Repeat("a", 64) + ".example.com", wantErr: "not a valid hostname"},
		{name: "name too long", in: strings.Repeat("a.", 127) + "com", wantErr: "not a valid hostname"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Registry(tt.in)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("Registry(%q) error = %v", tt.in, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Registry(%q) error = %v, want it to contain %q", tt.in, err, tt.wantErr)
			}
		})
	}
}

func TestRegistries(t *testing.T) {
	const reg = "registry.example.com"
	tests := []struct {
		name    string
		in      []string
		want    []string
		wantErr bool
	}{
		{name: "none"},
		{name: "trimmed and deduplicated", in: []string{reg, " " + reg, "", "other:5000"}, want: []string{reg, "other:5000"}},
		{name: "invalid", in: []string{reg, "bad/path"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Registries(tt.in)
			if (err != nil) != tt.wantErr || !slices.Equal(got, tt.want) {
				t.Errorf("Registries(%v) = %v, %v", tt.in, got, err)
			}
		})
	}
}
