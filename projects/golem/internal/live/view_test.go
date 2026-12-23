package live

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func plainFrame(tr *tracker, w, h int) []string {
	return strings.Split(ansi.Strip(tr.frame(newTheme(true), w, h, 0)), "\n")
}

func TestFrame(t *testing.T) {
	tr, c := start(t, Options{Title: "gol build", Visible: true})
	Plan(StepPlan{Name: "Validate"}, StepPlan{Name: "Images", Items: []ItemPlan{
		{Kind: KindImage, Name: "base"}, {Kind: KindImage, Name: "web"}, {Kind: KindImage, Name: "api", After: "base"},
	}})
	_ = Step("Validate", func() error { c.advance(1500 * time.Millisecond); return nil })
	_ = Step("Images", func() error {
		SetItem("base", Running, nil)
		SetItem("web", Running, nil)
		w := CommandOutput("docker build web:1")
		_, _ = io.WriteString(w, "#7 [build 3/4] RUN pnpm build\n")
		c.advance(65 * time.Second)

		got := strings.Join(plainFrame(tr, 80, 30), "\n")
		want := ` gol build  ━━━━━━━━━━━━━━━─────────────────────────  1 of 4 · 1:06

  ✓ Validate  1.5s
  ⠋ Images    1:05 · 0 of 3 images
    ├─ ⠋ base  1:05
    ├─ ⠋ web   1:05  stage 3 of 4
    ╰─ ○ api   after base

  │ web  #7 [build 3/4] RUN pnpm build
  │
  │
  ctrl+c to stop`
		if got != want {
			t.Errorf("frame:\n%s\nwant:\n%s", got, want)
		}

		// A build that turns out to be larger must not move the bar back.
		before := strings.Count(plainFrame(tr, 80, 30)[0], "━")
		Items(ItemPlan{Kind: KindImage, Name: "late"})
		if after := strings.Count(plainFrame(tr, 80, 30)[0], "━"); after < before {
			t.Errorf("the bar went back from %d to %d", before, after)
		}
		return nil
	})
}

func TestFrame_Fits(t *testing.T) {
	tr, _ := start(t, Options{Title: "gol build --with a --very=long command line that goes on", Visible: true})
	var steps []StepPlan
	for s := range 6 {
		p := StepPlan{Name: fmt.Sprintf("Step %d", s)}
		for i := range 40 {
			p.Items = append(p.Items, ItemPlan{Kind: KindImage, Name: fmt.Sprintf("image-%d-%d-%s", s, i, strings.Repeat("n", i))})
		}
		steps = append(steps, p)
	}
	Plan(steps...)
	_ = Step("Step 4", func() error {
		for _, it := range steps[4].Items[:12] {
			SetItem(it.Name, Running, nil)
		}
		w := CommandOutput("")
		_, _ = io.WriteString(w, strings.Repeat("wide ", 1000)+"\n")
		for _, h := range []int{4, 8, 14, 24, 60} {
			for _, width := range []int{20, 40, 80, 200} {
				lines := plainFrame(tr, width, h)
				if len(lines) > max(h, 5) {
					t.Errorf("%dx%d: %d lines", width, h, len(lines))
				}
				for _, l := range lines {
					if ansi.StringWidth(l) >= width {
						t.Errorf("%dx%d: line of %d columns: %q", width, h, ansi.StringWidth(l), l)
					}
				}
				if h >= 14 && !strings.Contains(strings.Join(lines, "\n"), "Step 4") {
					t.Errorf("%dx%d: the running step is not shown", width, h)
				}
			}
		}
		return nil
	})
}

func TestStage(t *testing.T) {
	tests := []struct {
		name   string
		lines  []string
		at, of int
	}{
		{"none", []string{"#1 [internal] load metadata"}, 0, 0},
		{"buildkit", []string{"#5 [2/4] RUN a", "#6 [3/4] RUN b", "#5 [2/4] CACHED"}, 3, 4},
		{"several stages add up", []string{"#5 [build 2/4] RUN a", "#6 [stage-1 1/3] COPY b"}, 3, 7},
		{"legacy builder", []string{"Step 2/5 : RUN a"}, 2, 5},
		{"nonsense", []string{"#5 [9/4] RUN a", "#5 [1/0] RUN a"}, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var n node
			for _, l := range tt.lines {
				n.add(l)
			}
			if at, of := n.stage(); at != tt.at || of != tt.of {
				t.Errorf("stage() = %d of %d, want %d of %d", at, of, tt.at, tt.of)
			}
		})
	}
}

func TestCleanLine(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"colours", "\x1b[31mred\x1b[0m", "red"},
		{"cursor movement", "\x1b[2A\x1b[2Kup", "up"},
		{"redrawn line", "10%\r50%\r100%\r", "100%"},
		{"tab", "a\tb", "a    b"},
		{"bell and backspace", "a\a\bb", "ab"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cleanLine(tt.in); got != tt.want {
				t.Errorf("cleanLine(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestChart(t *testing.T) {
	tr, c := start(t, Options{Title: "gol build"})
	Plan(StepPlan{Name: "Images"}, StepPlan{Name: "Never"})
	_ = Step("Images", func() error {
		_ = Do(ItemPlan{Name: "base"}, func() error { c.advance(30 * time.Second); return nil })
		return Do(ItemPlan{Name: "web"}, func() error { c.advance(10 * time.Second); return errors.New("x") })
	})
	tr.close()
	want := `
  Images    ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━ 40.0s
    base    ▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆▆ 30.0s
    web                                   ▆▆▆▆▆▆▆▆▆▆ 10.0s
            0s        10s       20s       30s       40s
`
	if got := ansi.Strip(tr.chart(newTheme(true), 40+8+14)); got != want {
		t.Errorf("chart:\n%s\nwant:\n%s", got, want)
	}
	if got := tr.chart(newTheme(true), 30); got != "" {
		t.Errorf("chart on a narrow terminal = %q, want none", got)
	}
}

func TestAxis(t *testing.T) {
	for _, total := range []time.Duration{time.Millisecond, 3 * time.Second, 20 * time.Minute, 5 * time.Hour, 90 * time.Hour} {
		line := axis(total, 60)
		if !strings.HasPrefix(line, "0s") || ansi.StringWidth(line) > 70 {
			t.Errorf("axis(%s) = %q", total, line)
		}
		if strings.Contains(strings.TrimSpace(line), "0s1") {
			t.Errorf("axis(%s) has times that touch: %q", total, line)
		}
	}
}

func TestFormatDuration(t *testing.T) {
	tests := map[time.Duration]string{
		0: "0.0s", 1240 * time.Millisecond: "1.2s", 59990 * time.Millisecond: "59.9s",
		65 * time.Second: "1:05", 20 * time.Minute: "20:00", 3723 * time.Second: "1:02:03",
	}
	for d, want := range tests {
		if got := formatDuration(d); got != want {
			t.Errorf("formatDuration(%s) = %q, want %q", d, got, want)
		}
	}
}
