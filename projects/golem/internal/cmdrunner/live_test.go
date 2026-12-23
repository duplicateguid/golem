package cmdrunner

import (
	"errors"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/live"
)

type fakeHistory struct{ saved []live.Record }

func (*fakeHistory) Usual(string, []string) (time.Duration, bool) { return 0, false }
func (f *fakeHistory) Save(r live.Record)                         { f.saved = append(f.saved, r) }

func TestTimed(t *testing.T) {
	h := &fakeHistory{}
	UseHistory(h)
	t.Cleanup(func() { UseHistory(nil) })
	boom := errors.New("boom")

	if err := Timed("Deploy chart", live.KindChart, "api", func() error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if len(h.saved) != 1 || h.saved[0].Status != live.Failed || h.saved[0].Steps[0].Items[0].Name != "api" {
		t.Fatalf("saved = %+v", h.saved)
	}

	// Inside another run the time belongs to that run.
	h.saved = nil
	err := Live(false, nil, func() error {
		return live.Step("Install Helm charts", func() error {
			return Timed("Deploy chart", live.KindChart, "api", func() error { return nil })
		})
	})
	if err != nil || len(h.saved) != 1 || h.saved[0].Steps[0].Name != "Install Helm charts" {
		t.Errorf("err %v, saved = %+v", err, h.saved)
	}
}

func TestTimedWithoutHistory(t *testing.T) {
	called := false
	if err := Timed("s", live.KindChart, "c", func() error { called = true; return nil }); err != nil || !called {
		t.Errorf("err %v, called %v", err, called)
	}
}
