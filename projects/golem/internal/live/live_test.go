package live

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// clock is a time that only moves when told to.
type clock struct{ at time.Time }

func (c *clock) now() time.Time          { return c.at }
func (c *clock) advance(d time.Duration) { c.at = c.at.Add(d) }

// start makes a run with a fixed clock active, without a program drawing it.
func start(t *testing.T, opts Options) (*tracker, *clock) {
	t.Helper()
	c := &clock{at: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	tr := newTracker(opts)
	tr.now, tr.started = c.now, c.at
	active.Store(tr)
	t.Cleanup(func() { active.Store(nil) })
	return tr, c
}

// capture returns what fn prints to os.Stdout.
func capture(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = orig }()
	out := make(chan string)
	go func() {
		data, _ := io.ReadAll(r)
		out <- ansi.Strip(string(data))
	}()
	fn()
	_ = w.Close()
	return <-out
}

func exitError(t *testing.T) error {
	t.Helper()
	err := exec.Command("sh", "-c", "exit 1").Run()
	if err == nil {
		t.Fatal("want an exit error")
	}
	return fmt.Errorf("build exited with error: %w", err)
}

func TestWithoutARun(t *testing.T) {
	calls := 0
	fn := func() error { calls++; return nil }
	Plan(StepPlan{Name: "a"})
	Items(ItemPlan{Name: "b"})
	SetItem("b", Done, nil)
	w := CommandOutput("x")
	if _, err := w.Write([]byte("line\n")); err != nil {
		t.Error(err)
	}
	if err := errors.Join(w.Close(), Step("a", fn), Do(ItemPlan{Name: "b"}, fn)); err != nil {
		t.Error(err)
	}
	if calls != 2 {
		t.Errorf("calls = %d, want every function called once", calls)
	}
	if Visible() || Killed() != nil || Context().Err() != nil {
		t.Error("without a run nothing is visible, killed or cancelled")
	}
}

func TestRun_Invisible(t *testing.T) {
	want := errors.New("boom")
	var err error
	out := capture(t, func() {
		err = Run(Options{Title: "gol build", LogPath: "x.log"}, func() error {
			return Step("Build", func() error {
				fmt.Println("plain output")
				return want
			})
		})
	})
	if err != want {
		t.Errorf("Run() error = %v, want it untouched", err)
	}
	if out != "plain output\n" {
		t.Errorf("output = %q, want only what the work printed", out)
	}
}

func TestRun_Visible(t *testing.T) {
	failure := exitError(t)
	ownError := errors.New("not a golem repository")
	tests := []struct {
		name         string
		opts         Options
		fn           func() error
		wantErr      error
		wantReported bool
		want         []string
		notWant      []string
	}{
		{
			name: "success",
			opts: Options{Title: "gol build", Success: func() string { return "Built 1.2.3" }},
			fn: func() error {
				return Step("Build images", func() error {
					fmt.Println("swallowed")
					fmt.Fprintln(os.Stderr, "WARN something is off")
					return Do(ItemPlan{Kind: KindImage, Name: "api"}, func() error { return nil })
				})
			},
			want:    []string{"✓ Build images", "1 image", "✓ Built 1.2.3 in", "! WARN something is off"},
			notWant: []string{"swallowed"},
		},
		{
			name: "failure of an item",
			opts: Options{Title: "gol build", LogPath: "logs/build-failure.log"},
			fn: func() error {
				return Step("Build images", func() error {
					return Do(ItemPlan{Kind: KindImage, Name: "web", Retry: "gol build images web"}, func() error {
						w := CommandOutput("docker build web:1.0.0")
						_, _ = io.WriteString(w, "#9 1.2 src/a.ts(4,9): error TS2322: bad type")
						_ = w.Close()
						return failure
					})
				})
			},
			wantErr: failure, wantReported: true,
			want: []string{"✗ web", "web failed", "src/a.ts:4:9", "TS2322: bad type", "Retry  gol build images web", "Log    logs/build-failure.log"},
		},
		{
			name: "without a log the output is printed",
			opts: Options{Title: "go test"},
			fn: func() error {
				return Step("go test", func() error {
					w := CommandOutput("go test")
					_, _ = io.WriteString(w, "all of it\n")
					return failure
				})
			},
			wantErr: failure,
			want:    []string{"Full output: go test", "all of it"},
		},
		{
			name:    "an error before any step is left to the caller",
			opts:    Options{Title: "gol build", LogPath: "x.log"},
			fn:      func() error { return ownError },
			wantErr: ownError,
			notWant: []string{"failed", "Retry"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Cleanup(Headless())
			tt.opts.Visible = true
			stdout := os.Stdout
			var err error
			out := capture(t, func() { err = Run(tt.opts, tt.fn) })

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Run() error = %v, want %v", err, tt.wantErr)
			}
			var reported *ReportedError
			if errors.As(err, &reported) != tt.wantReported {
				t.Errorf("reported = %v, want %v", !tt.wantReported, tt.wantReported)
			}
			for _, want := range tt.want {
				if !strings.Contains(out, want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
			for _, not := range tt.notWant {
				if strings.Contains(out, not) {
					t.Errorf("output has %q:\n%s", not, out)
				}
			}
			if Visible() || os.Stdout != stdout {
				t.Error("the terminal was not given back")
			}
		})
	}
}

func TestRun_Interrupted(t *testing.T) {
	tests := []struct {
		name  string
		times int
		fn    func() error
	}{
		{"once, and the work stops", 1, func() error {
			<-Context().Done()
			return errors.New("signal: interrupt")
		}},
		{"twice, and the work does not", 2, func() error {
			<-Killed()
			select {}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Cleanup(Headless())
			second := false
			var err error
			out := capture(t, func() {
				err = Run(Options{Title: "gol build", Visible: true, LogPath: "x.log"}, func() error {
					for range tt.times {
						active.Load().interrupt()
					}
					err := Step("one", func() error { return nil })
					if !errors.Is(err, ErrInterrupted) {
						t.Errorf("a step after ctrl+c returned %v, want ErrInterrupted", err)
					}
					if err := tt.fn(); err != nil {
						return err
					}
					second = true
					return nil
				})
			})
			var reported *ReportedError
			if !errors.Is(err, ErrInterrupted) || !errors.As(err, &reported) {
				t.Errorf("Run() error = %v, want a reported ErrInterrupted", err)
			}
			if !strings.Contains(out, "Stopped after") || second {
				t.Errorf("output = %q, want it to say the work stopped", out)
			}
		})
	}
}

func TestStep_Nested(t *testing.T) {
	tr, _ := start(t, Options{})
	if err := Step("outer", func() error {
		return Run(Options{Visible: true}, func() error {
			return Step("inner", func() error { return nil })
		})
	}); err != nil {
		t.Fatal(err)
	}
	if len(tr.steps) != 1 || tr.steps[0].name != "outer" || tr.steps[0].status != Done {
		t.Errorf("steps = %+v, want only the outer one", tr.steps)
	}
}

func TestCommandOutput_Owner(t *testing.T) {
	tests := []struct {
		name    string
		running []ItemPlan
		label   string
		want    string
	}{
		{"no items", nil, "docker build api:1", "step"},
		{"the only running item", []ItemPlan{{Name: "api"}}, "go test", "api"},
		{"named by the label", []ItemPlan{{Name: "api"}, {Name: "web"}}, "docker build web:1", "web"},
		{"named with a registry", []ItemPlan{{Name: "api"}, {Name: "web"}}, "docker push r.io/web:1", "web"},
		{"named by an alias", []ItemPlan{{Name: "api"}, {Name: "web", Aliases: []string{"ui"}}}, "docker push r.io/ui:1", "web"},
		{"the longest name wins", []ItemPlan{{Name: "go"}, {Name: "tools/go"}}, "docker build tools/go:1", "tools/go"},
		{"part of a name does not count", []ItemPlan{{Name: "api"}, {Name: "web"}}, "docker build my-api:1", "step"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr, _ := start(t, Options{})
			_ = Step("step", func() error {
				Items(tt.running...)
				for _, it := range tt.running {
					SetItem(it.Name, Running, nil)
				}
				w := CommandOutput(tt.label)
				_, _ = io.WriteString(w, "x\n")
				return w.Close()
			})
			for _, n := range tr.leaves() {
				if (len(n.lines) == 1) != (n.name == tt.want) {
					t.Errorf("%s has %d lines, want the line at %s", n.name, len(n.lines), tt.want)
				}
			}
		})
	}
}
