package generators

import (
	"strings"
	"testing"
)

func TestSeverityString(t *testing.T) {
	tests := []struct {
		name string
		sev  Severity
		want string
	}{
		{name: "mandatory", sev: SeverityMandatory, want: "mandatory"},
		{name: "suggested", sev: SeveritySuggested, want: "suggested"},
		{name: "unknown", sev: Severity(99), want: "unknown"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.sev.String(); got != tt.want {
				t.Errorf("Severity(%d).String() = %q, want %q", tt.sev, got, tt.want)
			}
		})
	}
}

func TestParseSeverity(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    Severity
		wantErr bool
	}{
		{name: "mandatory", in: "mandatory", want: SeverityMandatory},
		{name: "suggested", in: "suggested", want: SeveritySuggested},
		{name: "mixed case", in: "  Mandatory ", want: SeverityMandatory},
		{name: "invalid falls back to suggested", in: "critical", want: SeveritySuggested, wantErr: true},
		{name: "empty falls back to suggested", in: "", want: SeveritySuggested, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseSeverity(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseSeverity(%q) err = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("ParseSeverity(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

// validManifest is a well-formed manifest exercising both severities, section
// and kind matching, and version gating.
const validManifest = `
schema: 1
default_severity: suggested
changes:
  - id: pin-checkout-sha
    severity: mandatory
    since: 5.1.0
    reason: "Security: pin actions/checkout to a commit SHA"
    sections:
      - set-version
    kinds:
      - workflow
  - id: add-timeout-minutes
    severity: suggested
    since: 5.2.0
    reason: "Best practice: add timeout-minutes"
    sections:
      - ci.yaml
  - id: ignore-build-output
    severity: mandatory
    since: 5.0.0
    reason: "Compliance: never commit build output"
    kinds:
      - gitignore
`

func TestClassify(t *testing.T) {
	m, err := LoadSeverityManifest([]byte(validManifest))
	if err != nil {
		t.Fatalf("LoadSeverityManifest returned error: %v", err)
	}

	tests := []struct {
		name        string
		section     string
		fromVersion string
		want        Severity
	}{
		{name: "known mandatory, older file", section: "set-version", fromVersion: "5.0.0", want: SeverityMandatory},
		{name: "known suggested, older file", section: "ci.yaml", fromVersion: "5.1.0", want: SeveritySuggested},
		{name: "unknown section falls back to default", section: "nonexistent", fromVersion: "5.0.0", want: SeveritySuggested},
		{name: "change already applied (file at Since) falls back to default", section: "set-version", fromVersion: "5.1.0", want: SeveritySuggested},
		{name: "change already applied (file newer than Since)", section: "ci.yaml", fromVersion: "5.9.0", want: SeveritySuggested},
		{name: "empty fromVersion treats all as pending", section: "set-version", fromVersion: "", want: SeverityMandatory},
		{name: "unparseable fromVersion treats all as pending", section: "ci.yaml", fromVersion: "not-a-version", want: SeveritySuggested},
		{name: "pre-release suffix stripped, still pending", section: "set-version", fromVersion: "5.0.0-alpha.3", want: SeverityMandatory},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := m.Classify(tt.section, tt.fromVersion); got != tt.want {
				t.Errorf("Classify(%q, %q) = %v, want %v", tt.section, tt.fromVersion, got, tt.want)
			}
		})
	}
}

func TestClassifyKind(t *testing.T) {
	m, err := LoadSeverityManifest([]byte(validManifest))
	if err != nil {
		t.Fatalf("LoadSeverityManifest returned error: %v", err)
	}

	tests := []struct {
		name        string
		kind        string
		fromVersion string
		want        Severity
	}{
		{name: "known mandatory kind", kind: "gitignore", fromVersion: "4.9.0", want: SeverityMandatory},
		{name: "workflow kind mandatory via pin-checkout", kind: "workflow", fromVersion: "5.0.0", want: SeverityMandatory},
		{name: "unknown kind falls back to default", kind: "taskfile", fromVersion: "5.0.0", want: SeveritySuggested},
		{name: "gitignore already applied falls back to default", kind: "gitignore", fromVersion: "5.0.0", want: SeveritySuggested},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := m.ClassifyKind(tt.kind, tt.fromVersion); got != tt.want {
				t.Errorf("ClassifyKind(%q, %q) = %v, want %v", tt.kind, tt.fromVersion, got, tt.want)
			}
		})
	}
}

func TestLoadSeverityManifestMalformed(t *testing.T) {
	tests := []struct {
		name       string
		data       string
		wantErrSub string
	}{
		{
			name:       "invalid yaml",
			data:       "schema: 1\n  bad: [unclosed",
			wantErrSub: "parse",
		},
		{
			name:       "unsupported schema",
			data:       "schema: 2\ndefault_severity: suggested\n",
			wantErrSub: "unsupported schema",
		},
		{
			name:       "invalid default severity",
			data:       "schema: 1\ndefault_severity: bogus\n",
			wantErrSub: "default_severity",
		},
		{
			name:       "invalid change severity",
			data:       "schema: 1\ndefault_severity: suggested\nchanges:\n  - id: x\n    severity: nope\n    sections: [a]\n",
			wantErrSub: "invalid severity",
		},
		{
			name:       "empty change id",
			data:       "schema: 1\ndefault_severity: suggested\nchanges:\n  - id: \"\"\n    severity: mandatory\n    sections: [a]\n",
			wantErrSub: "empty id",
		},
		{
			name:       "duplicate change id",
			data:       "schema: 1\ndefault_severity: suggested\nchanges:\n  - id: dup\n    severity: mandatory\n    sections: [a]\n  - id: dup\n    severity: suggested\n    sections: [b]\n",
			wantErrSub: "duplicate change id",
		},
		{
			name:       "change targets nothing",
			data:       "schema: 1\ndefault_severity: suggested\nchanges:\n  - id: x\n    severity: mandatory\n",
			wantErrSub: "at least one section or kind",
		},
		{
			name:       "unknown field",
			data:       "schema: 1\ndefault_severity: suggested\nbogus_field: true\n",
			wantErrSub: "parse",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := LoadSeverityManifest([]byte(tt.data))
			if err == nil {
				t.Fatalf("LoadSeverityManifest(%q) = %+v, want error", tt.name, m)
			}
			if !strings.Contains(err.Error(), tt.wantErrSub) {
				t.Errorf("error = %q, want substring %q", err.Error(), tt.wantErrSub)
			}
		})
	}
}

func TestDefaultSeverityManifest(t *testing.T) {
	m, err := DefaultSeverityManifest()
	if err != nil {
		t.Fatalf("DefaultSeverityManifest returned error: %v", err)
	}
	if m == nil {
		t.Fatal("DefaultSeverityManifest returned nil manifest")
	}
	if m.Schema != severityManifestSchema {
		t.Errorf("embedded manifest schema = %d, want %d", m.Schema, severityManifestSchema)
	}
	if m.DefaultSeverity != SeveritySuggested {
		t.Errorf("embedded default severity = %v, want %v", m.DefaultSeverity, SeveritySuggested)
	}
	if len(m.Changes) == 0 {
		t.Fatal("embedded manifest has no changes")
	}
	// A second call returns the same cached pointer.
	m2, err := DefaultSeverityManifest()
	if err != nil {
		t.Fatalf("second DefaultSeverityManifest returned error: %v", err)
	}
	if m2 != m {
		t.Error("DefaultSeverityManifest did not return the cached manifest")
	}
}

func TestParseSemver(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		wantOK bool
		want   semver
	}{
		{name: "plain", in: "5.1.2", wantOK: true, want: semver{5, 1, 2}},
		{name: "v prefix", in: "v5.1.2", wantOK: true, want: semver{5, 1, 2}},
		{name: "pre-release", in: "5.1.2-alpha.1", wantOK: true, want: semver{5, 1, 2}},
		{name: "build metadata", in: "5.1.2+build.9", wantOK: true, want: semver{5, 1, 2}},
		{name: "too few parts", in: "5.1", wantOK: false},
		{name: "non-numeric", in: "5.x.2", wantOK: false},
		{name: "empty", in: "", wantOK: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseSemver(tt.in)
			if ok != tt.wantOK {
				t.Fatalf("parseSemver(%q) ok = %v, want %v", tt.in, ok, tt.wantOK)
			}
			if ok && got != tt.want {
				t.Errorf("parseSemver(%q) = %+v, want %+v", tt.in, got, tt.want)
			}
		})
	}
}
