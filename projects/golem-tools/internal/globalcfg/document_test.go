package globalcfg

import (
	"errors"
	"strings"
	"testing"
)

func TestParseDocument(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", "{}\n"},
		{"comment only kept", "# just a note\n", "# just a note\n{}\n"},
		{"null top", "~\n", "{}\n"},
		{"unknown keys and order kept", "z: 1\nregistries: []\na: {b: c}\n", "z: 1\nregistries: []\na: {b: c}\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d, err := ParseDocument([]byte(tc.in))
			if err != nil {
				t.Fatal(err)
			}
			if got := mustBytes(t, d); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseDocumentErrors(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr error
		errText string
	}{
		{"list top", "- a\n", ErrNotMapping, "mapping"},
		{"invalid", "a: [\n", nil, "parse yaml"},
		{"second document", "a: 1\n---\nb: 2\n", ErrMultiDocument, "multiple"},
		{"invalid second document", "a: 1\n---\nb: [\n", nil, "parse yaml"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseDocument([]byte(tc.in))
			if err == nil || !strings.Contains(err.Error(), tc.errText) {
				t.Fatalf("err = %v, want containing %q", err, tc.errText)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Errorf("err = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

// TestRoundTripStable re-encodes realistic, comment-heavy files: the first
// render is a fixed point and every comment survives.
func TestRoundTripStable(t *testing.T) {
	for _, name := range []string{fixture, "../../../manifest/aqua.yaml", "../../../manifest/aqua-policy.yaml"} {
		t.Run(name, func(t *testing.T) {
			in := readTestdata(t, name)
			first := mustBytes(t, mustParse(t, string(in)))
			if second := mustBytes(t, mustParse(t, first)); second != first {
				t.Fatalf("second render differs:\n%s", second)
			}
			for _, line := range strings.Split(string(in), "\n") {
				if _, comment, ok := strings.Cut(line, "#"); ok && strings.TrimSpace(comment) != "" && !strings.Contains(first, strings.TrimSpace(comment)) {
					t.Errorf("comment lost: %q", line)
				}
			}
		})
	}
}
