package version

import "testing"

func TestProgramVersion(t *testing.T) {
	tests := []struct {
		name, tag, base, want string
	}{
		{"no prefix", "1.2.3", "1.2.3", "1.2.3"},
		{"v prefix", "v1.2.3", "1.2.3", "1.2.3"},
		{"path prefix", "projects/api/v1.2.3", "1.2.3", "1.2.3"},
		{"prerelease", "v1.2.3-beta.5.h3b51683d", "1.2.3", "1.2.3-beta.5.h3b51683d"},
		{"build metadata", "v1.2.3+rc.1", "1.2.3", "1.2.3+rc.1"},
		{"tag without the base", "nightly", "1.2.3", "nightly"},
		{"no base", "v1.2.3", "", "v1.2.3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := VersionResult{VersionTag: tt.tag, BaseVersion: tt.base}
			if got := r.ProgramVersion(); got != tt.want {
				t.Errorf("ProgramVersion() = %q, want %q", got, tt.want)
			}
		})
	}
}
