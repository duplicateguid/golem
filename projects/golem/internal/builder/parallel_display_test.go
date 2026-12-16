package builder

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSyncBuffer(t *testing.T) {
	t.Run("write string and length", func(t *testing.T) {
		var sb syncBuffer

		if sb.Len() != 0 {
			t.Errorf("Len() = %d, want 0 for a fresh buffer", sb.Len())
		}
		n, err := sb.Write([]byte("hello "))
		if err != nil {
			t.Fatalf("Write() error = %v", err)
		}
		if n != 6 {
			t.Errorf("Write() = %d, want 6", n)
		}
		if _, err := sb.Write([]byte("world")); err != nil {
			t.Fatalf("Write() error = %v", err)
		}
		if got := sb.String(); got != "hello world" {
			t.Errorf("String() = %q, want %q", got, "hello world")
		}
		if sb.Len() != 11 {
			t.Errorf("Len() = %d, want 11", sb.Len())
		}
	})

	t.Run("concurrent writes are serialised", func(t *testing.T) {
		var sb syncBuffer
		var wg sync.WaitGroup
		const writers, perWriter = 8, 50

		for i := 0; i < writers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < perWriter; j++ {
					_, _ = sb.Write([]byte("x"))
				}
			}()
		}
		wg.Wait()

		if got := sb.Len(); got != writers*perWriter {
			t.Errorf("Len() = %d, want %d", got, writers*perWriter)
		}
		if got := len(sb.String()); got != writers*perWriter {
			t.Errorf("len(String()) = %d, want %d", got, writers*perWriter)
		}
	})
}

// TestProgressDisplay_RendersEveryStatus drives both renderers through every
// imageStatus so the full switch in each is exercised.
func TestProgressDisplay_RendersEveryStatus(t *testing.T) {
	tests := []struct {
		name     string
		status   imageStatus
		isTTY    bool
		wantText string
	}{
		{"tty pending", statusPending, true, "pending"},
		{"tty waiting", statusWaiting, true, "waiting for deps"},
		{"tty building", statusBuilding, true, "building..."},
		{"tty done", statusDone, true, "completed"},
		{"tty failed", statusFailed, true, "failed"},
		{"tty skipped", statusSkipped, true, "skipped (dependency failed)"},
		{"non-tty building", statusBuilding, false, "building..."},
		{"non-tty done", statusDone, false, "completed"},
		{"non-tty failed", statusFailed, false, "failed"},
		{"non-tty skipped", statusSkipped, false, "skipped (dependency failed)"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := captureStderr(t, func() {
				p := newProgressDisplay([]DockerImage{{Name: "img"}}, tt.isTTY)
				p.setStatus("img", tt.status, 7*time.Millisecond)
			})

			if !strings.Contains(out, tt.wantText) {
				t.Errorf("output = %q, want it to contain %q", out, tt.wantText)
			}
		})
	}
}

// TestProgressDisplay_NonTTYQuietStatuses confirms the pending and waiting
// states produce no output at all outside TTY mode.
func TestProgressDisplay_NonTTYQuietStatuses(t *testing.T) {
	for _, s := range []imageStatus{statusPending, statusWaiting} {
		out := captureStderr(t, func() {
			p := newProgressDisplay([]DockerImage{{Name: "img"}}, false)
			p.setStatus("img", s, 0)
		})
		if out != "" {
			t.Errorf("status %v produced output %q, want none", s, out)
		}
	}
}

// TestProgressDisplay_TickIsQuietWhenIdle verifies the animation tick does not
// emit escape codes while nothing is building.
func TestProgressDisplay_TickIsQuietWhenIdle(t *testing.T) {
	tests := []struct {
		name         string
		status       imageStatus
		wantRendered bool
	}{
		{"idle while pending", statusPending, false},
		{"idle while done", statusDone, false},
		{"renders while building", statusBuilding, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newProgressDisplay([]DockerImage{{Name: "img"}}, true)
			p.statuses[0] = tt.status

			out := captureStderr(t, func() { p.tick() })

			gotRendered := strings.Contains(out, "\033")
			if gotRendered != tt.wantRendered {
				t.Errorf("tick() rendered = %v, want %v (output %q)", gotRendered, tt.wantRendered, out)
			}
			if !tt.wantRendered && p.frame != 0 {
				t.Errorf("frame = %d, want it unchanged while idle", p.frame)
			}
		})
	}
}

// TestProgressDisplay_SetStatusIgnoresUnknownImage ensures a status update for
// an image the display does not track is a harmless no-op.
func TestProgressDisplay_SetStatusIgnoresUnknownImage(t *testing.T) {
	p := newProgressDisplay([]DockerImage{{Name: "img"}}, false)

	out := captureStderr(t, func() { p.setStatus("other", statusDone, time.Second) })

	if p.statuses[0] != statusPending {
		t.Errorf("tracked image status = %v, want it untouched", p.statuses[0])
	}
	if !strings.Contains(out, "other") {
		t.Logf("unknown image still rendered a line: %q", out)
	}
}

func TestHasBuildingLocked(t *testing.T) {
	tests := []struct {
		name     string
		statuses []imageStatus
		want     bool
	}{
		{"no images", nil, false},
		{"none building", []imageStatus{statusPending, statusDone, statusFailed}, false},
		{"one building", []imageStatus{statusDone, statusBuilding}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &progressDisplay{statuses: tt.statuses}
			if got := p.hasBuildingLocked(); got != tt.want {
				t.Errorf("hasBuildingLocked() = %v, want %v", got, tt.want)
			}
		})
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
