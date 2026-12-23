package stats

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/duplicateguid/golem/projects/golem/internal/live"
)

// formatSample is what this version writes. The stats plugin in golem-plugins
// tests its reader against a copy, so a change here has to stay readable for it:
// new fields are fine, anything else needs a new [Schema].
const formatSample = "testdata/runs-v1.jsonl"

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func TestSaveWritesTheDocumentedFormat(t *testing.T) {
	want, err := os.ReadFile(formatSample)
	if err != nil {
		t.Fatal(err)
	}
	at := func(hour, minute, second int) time.Time {
		return time.Date(2026, 1, 2, hour, minute, second, 0, time.UTC)
	}
	item := func(kind, name string, start, took int, s live.Status) live.ItemRecord {
		return live.ItemRecord{Kind: kind, Name: name, Start: ms(start), Took: ms(took), Status: s}
	}
	runs := []struct {
		command string
		record  live.Record
	}{
		{"build", live.Record{Started: at(3, 4, 5), Took: ms(61200), Status: live.Done, Steps: []live.StepRecord{
			{Name: "Build projects", Start: ms(10), Took: ms(34800), Status: live.Done, Items: []live.ItemRecord{
				item(live.KindProject, "api", 10, 34790, live.Done),
			}},
			{Name: "Build container images", Start: ms(34810), Took: ms(26390), Status: live.Done, Items: []live.ItemRecord{
				item(live.KindImage, "base", 34810, 8500, live.Done), item(live.KindImage, "web", 43310, 17890, live.Done),
			}},
		}}},
		{"deploy", live.Record{Started: at(4, 0, 0), Took: ms(12000), Status: live.Failed, Steps: []live.StepRecord{
			{Name: "Validate Helm charts", Took: ms(2000), Status: live.Done},
			{Name: "Install Helm charts", Start: ms(2000), Took: ms(10000), Status: live.Failed},
		}}},
		{"test chart", live.Record{Started: at(5, 0, 0), Took: ms(3500), Status: live.Skipped, Steps: []live.StepRecord{
			{Name: "Test chart", Took: ms(3500), Status: live.Skipped, Items: []live.ItemRecord{
				item(live.KindChart, "orders", 0, 3500, live.Skipped),
			}},
		}}},
	}
	dir := t.TempDir()
	for _, r := range runs {
		h := NewHistory(dir, t.TempDir(), r.command, "1.5.0")
		h.repo = func() string { return "github.com/acme/shop" }
		h.commit = func() string { return "5078047" }
		h.Save(r.record)
	}
	got, err := os.ReadFile(filepath.Join(dir, "github.com_acme_shop.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("the format changed; see the comment on formatSample.\ngot:\n%s\nwant:\n%s", got, want)
	}
}
