package live

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func usually(d map[string]time.Duration) func(string, []string) (time.Duration, bool) {
	return func(step string, _ []string) (time.Duration, bool) {
		v, ok := d[step]
		return v, ok
	}
}

func TestBarLineTimeLeft(t *testing.T) {
	tests := []struct {
		name  string
		usual map[string]time.Duration
		after time.Duration
		want  []string
		not   string
	}{
		{"all steps known", map[string]time.Duration{"a": 10 * time.Second, "b": 30 * time.Second}, 4 * time.Second, []string{"10%", "4s", "about 37s left"}, " of "},
		{"one step unknown", map[string]time.Duration{"a": 10 * time.Second}, 4 * time.Second, []string{"0 of 2"}, "left"},
		{"a step takes longer than usual", map[string]time.Duration{"a": 2 * time.Second, "b": 30 * time.Second}, 4 * time.Second, []string{"0 of 2"}, "left"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, c := start(t, Options{Title: "gol build", Visible: true, Usual: usually(tt.usual)})
			Plan(StepPlan{Name: "a"}, StepPlan{Name: "b"})
			err := Step("a", func() error {
				c.advance(tt.after)
				got := ansi.Strip(tr.barLine(newTheme(true), 100, c.at))
				for _, want := range tt.want {
					if !strings.Contains(got, want) {
						t.Errorf("bar %q lacks %q", got, want)
					}
				}
				if strings.Contains(got, tt.not) {
					t.Errorf("bar %q must not have %q", got, tt.not)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFinishedReceivesTheTimes(t *testing.T) {
	var got []Record
	opts := Options{Finished: func(r Record) { got = append(got, r) }}
	boom := errors.New("boom")
	err := Run(opts, func() error {
		Plan(StepPlan{Name: "a"}, StepPlan{Name: "never"})
		return Step("a", func() error {
			_ = Do(ItemPlan{Kind: KindImage, Name: "ok"}, func() error { return nil })
			return Do(ItemPlan{Kind: KindImage, Name: "bad"}, func() error { return boom })
		})
	})
	if !errors.Is(err, boom) || len(got) != 1 {
		t.Fatalf("err %v, records %+v", err, got)
	}
	r := got[0]
	if r.Status != Failed || len(r.Steps) != 1 || len(r.Steps[0].Items) != 2 {
		t.Fatalf("record = %+v", r)
	}
	if items := r.Steps[0].Items; items[0].Status != Done || items[1].Status != Failed || items[1].Kind != KindImage {
		t.Errorf("items = %+v", items)
	}

	got = nil
	if err := Run(opts, func() error { return nil }); err != nil || len(got) != 0 {
		t.Errorf("a run without steps must not be recorded: %+v, %v", got, err)
	}
}

func TestRecordOfAStoppedRun(t *testing.T) {
	var got Record
	err := Run(Options{Finished: func(r Record) { got = r }}, func() error {
		return Step("a", func() error {
			active.Load().interrupt()
			return ErrInterrupted
		})
	})
	if !errors.Is(err, ErrInterrupted) || got.Status != Skipped || got.Steps[0].Status != Skipped {
		t.Errorf("a stopped run did not fail: %+v, %v", got, err)
	}
}
