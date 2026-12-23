package builder

import (
	"strings"
	"testing"
	"time"
)

// TestProgressDisplay_RendersEveryStatus drives the lines through every
// imageStatus that has one.
func TestProgressDisplay_RendersEveryStatus(t *testing.T) {
	tests := []struct {
		name     string
		status   imageStatus
		wantText string
	}{
		{"building", statusBuilding, "building..."},
		{"done", statusDone, "completed"},
		{"failed", statusFailed, "failed"},
		{"skipped", statusSkipped, "skipped (dependency failed)"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := captureStderr(t, func() {
				p := &progressDisplay{labels: buildLabels}
				p.setStatus("img", tt.status, 7*time.Millisecond, nil)
			})

			if !strings.Contains(out, tt.wantText) {
				t.Errorf("output = %q, want it to contain %q", out, tt.wantText)
			}
		})
	}
}

// TestProgressDisplay_QuietStatuses confirms the pending and waiting
// states produce no output at all.
func TestProgressDisplay_QuietStatuses(t *testing.T) {
	for _, s := range []imageStatus{statusPending, statusWaiting} {
		out := captureStderr(t, func() {
			p := &progressDisplay{labels: buildLabels}
			p.setStatus("img", s, 0, nil)
		})
		if out != "" {
			t.Errorf("status %v produced output %q, want none", s, out)
		}
	}
}

// TestWaitForDeps_SkipsSelfAndUnknownDeps covers the two "continue" guards in
// waitForDeps: a self-referencing dependency and one that is not a container
// image in this build set.
func TestWaitForDeps_SkipsSelfAndUnknownDeps(t *testing.T) {
	tests := []struct {
		name       string
		dependsOn  []string
		imageNames map[string]bool
		done       map[string]chan struct{}
		want       bool
	}{
		{
			name:       "self reference is skipped",
			dependsOn:  []string{"img"},
			imageNames: map[string]bool{"img": true},
			done:       map[string]chan struct{}{},
			want:       true,
		},
		{
			name:       "project dependency is skipped",
			dependsOn:  []string{"some-binary"},
			imageNames: map[string]bool{"img": true},
			done:       map[string]chan struct{}{},
			want:       true,
		},
		{
			name:       "image without a done channel is skipped",
			dependsOn:  []string{"other"},
			imageNames: map[string]bool{"img": true, "other": true},
			done:       map[string]chan struct{}{},
			want:       true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &buildState{
				done:       tt.done,
				imageNames: tt.imageNames,
				imgErr:     map[string]error{},
				skipped:    map[string]bool{},
			}

			got := s.waitForDeps(DockerImage{Name: "img", DependsOn: tt.dependsOn})
			if got != tt.want {
				t.Errorf("waitForDeps() = %v, want %v", got, tt.want)
			}
		})
	}
}
