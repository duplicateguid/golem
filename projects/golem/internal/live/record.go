package live

import "time"

// Record is what a finished run took.
type Record struct {
	Started time.Time
	Took    time.Duration
	// Status is [Done], [Failed], or [Skipped] when Ctrl+C stopped the run.
	Status Status
	// Steps are the steps that ran.
	Steps []StepRecord
}

// StepRecord is one step of a [Record].
type StepRecord struct {
	Name   string
	Start  time.Duration
	Took   time.Duration
	Status Status
	Items  []ItemRecord
}

// ItemRecord is one item of a [StepRecord].
type ItemRecord struct {
	Kind, Name string
	Start      time.Duration
	Took       time.Duration
	Status     Status
}

// record returns what ran, or false when no step was started. Work that never
// started is left out.
func (t *tracker) record() (Record, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := Record{Started: t.started, Took: t.ended.Sub(t.started), Status: Done}
	for _, s := range t.steps {
		if s.start.IsZero() {
			continue
		}
		step := StepRecord{Name: s.name, Start: s.start.Sub(t.started), Took: s.elapsed(t.ended), Status: t.outcome(&s.node)}
		for _, it := range s.items {
			if it.start.IsZero() {
				continue
			}
			step.Items = append(step.Items, ItemRecord{
				Kind: it.plan.Kind, Name: it.name,
				Start: it.start.Sub(t.started), Took: it.elapsed(t.ended), Status: t.outcome(&it.node),
			})
		}
		r.Steps = append(r.Steps, step)
	}
	return r, len(r.Steps) > 0
}

// outcome is the status of n. What Ctrl+C cut short did not fail.
func (t *tracker) outcome(n *node) Status {
	if t.stopping && n.status == Failed {
		return Skipped
	}
	return n.status
}

// recordRun hands the finished run to [Options.Finished].
func (t *tracker) recordRun(err error) {
	if t.opts.Finished == nil {
		return
	}
	r, ok := t.record()
	if !ok {
		return
	}
	if err != nil {
		r.Status = Failed
	}
	t.mu.Lock()
	stopped := t.stopping
	t.mu.Unlock()
	if stopped {
		r.Status = Skipped
	}
	t.opts.Finished(r)
}

// remaining estimates how long the rest of the run takes, from how long its
// steps usually do. It returns false when a step has no estimate, or when one
// already takes longer than usual and nothing is known about the rest of it.
func (t *tracker) remaining(now time.Time) (time.Duration, bool) {
	if t.opts.Usual == nil || len(t.steps) == 0 {
		return 0, false
	}
	var total time.Duration
	for _, s := range t.steps {
		if s.status != Waiting && s.status != Running {
			continue
		}
		items := make([]string, len(s.items))
		for i, it := range s.items {
			items[i] = it.name
		}
		usual, ok := t.opts.Usual(s.name, items)
		if !ok {
			return 0, false
		}
		left := usual - s.elapsed(now)
		if left < 0 {
			return 0, false
		}
		total += left
	}
	return total, true
}
