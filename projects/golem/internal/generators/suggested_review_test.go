package generators

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDecisionString(t *testing.T) {
	cases := []struct {
		d    Decision
		want string
	}{
		{DecisionPending, "pending"},
		{DecisionAccept, "accept"},
		{DecisionDecline, "decline"},
		{Decision(99), "unknown"},
	}
	for _, tc := range cases {
		if got := tc.d.String(); got != tc.want {
			t.Errorf("Decision(%d).String() = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestCollectSuggested(t *testing.T) {
	report := &DriftReport{Files: []FileDrift{
		{Path: "a.yaml", State: DriftModified, Expected: []byte("new"), Actual: []byte("old")},
		{Path: "b.yaml", State: DriftUpToDate, Expected: []byte("x"), Actual: []byte("x")},
		{Path: "c.yaml", State: DriftMissing, Expected: []byte("gen")},
		{Path: "d.yaml", State: DriftOwned, Expected: []byte("y")},
		{Path: "e.yaml", State: DriftModified, Expected: []byte("z2"), Actual: []byte("z1")},
	}}

	cases := []struct {
		name      string
		classify  SuggestedClassifier
		wantPaths []string
	}{
		{
			name:      "all suggested keeps only drifted files",
			classify:  SuggestedAll,
			wantPaths: []string{"a.yaml", "c.yaml", "e.yaml"},
		},
		{
			name: "classifier can filter out mandatory drift",
			classify: func(fd FileDrift) (bool, string) {
				return fd.Path != "e.yaml", ""
			},
			wantPaths: []string{"a.yaml", "c.yaml"},
		},
		{
			name:      "nothing suggested yields empty",
			classify:  func(FileDrift) (bool, string) { return false, "" },
			wantPaths: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CollectSuggested(report, tc.classify)
			var gotPaths []string
			for _, c := range got {
				gotPaths = append(gotPaths, c.Path)
			}
			if strings.Join(gotPaths, ",") != strings.Join(tc.wantPaths, ",") {
				t.Fatalf("paths = %v, want %v", gotPaths, tc.wantPaths)
			}
		})
	}
}

func TestCollectSuggestedNilReport(t *testing.T) {
	if got := CollectSuggested(nil, SuggestedAll); got != nil {
		t.Fatalf("CollectSuggested(nil) = %v, want nil", got)
	}
}

func TestCollectSuggestedCarriesReason(t *testing.T) {
	report := &DriftReport{Files: []FileDrift{
		{Path: "a.yaml", State: DriftModified, Expected: []byte("b"), Actual: []byte("a")},
	}}
	got := CollectSuggested(report, func(FileDrift) (bool, string) { return true, "perf improvement" })
	if len(got) != 1 || got[0].Reason != "perf improvement" {
		t.Fatalf("reason not carried: %+v", got)
	}
}

func TestApplyDecisions(t *testing.T) {
	cases := []struct {
		name        string
		decision    Decision
		wantWritten bool
	}{
		{"accept writes file", DecisionAccept, true},
		{"decline leaves file", DecisionDecline, false},
		{"pending leaves file", DecisionPending, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			change := SuggestedChange{
				Path:     "config.yaml",
				State:    DriftMissing,
				Expected: []byte("generated: true\n"),
			}
			res, err := ApplyDecisions(root, []SuggestedChange{change}, []Decision{tc.decision})
			if err != nil {
				t.Fatalf("ApplyDecisions: %v", err)
			}
			path := filepath.Join(root, "config.yaml")
			_, statErr := os.Stat(path)
			exists := statErr == nil
			if exists != tc.wantWritten {
				t.Fatalf("file exists = %v, want %v", exists, tc.wantWritten)
			}
			if tc.wantWritten && len(res.Applied) != 1 {
				t.Fatalf("Applied = %v, want one path", res.Applied)
			}
			if !tc.wantWritten && len(res.Declined) != 1 {
				t.Fatalf("Declined = %v, want one path", res.Declined)
			}
		})
	}
}

func TestApplyDecisionsMismatchedCounts(t *testing.T) {
	root := t.TempDir()
	changes := []SuggestedChange{{Path: "a", State: DriftMissing, Expected: []byte("x")}}
	_, err := ApplyDecisions(root, changes, nil)
	if err == nil {
		t.Fatal("expected error for mismatched decision count")
	}
}

func TestApplyAcceptedModifiedWholeFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "ci.yaml")
	if err := os.WriteFile(path, []byte("old content\n"), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	change := SuggestedChange{
		Path:     "ci.yaml",
		State:    DriftModified,
		Expected: []byte("new content\n"),
		Actual:   []byte("old content\n"),
	}
	if _, err := ApplyDecisions(root, []SuggestedChange{change}, []Decision{DecisionAccept}); err != nil {
		t.Fatalf("ApplyDecisions: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != "new content\n" {
		t.Fatalf("content = %q, want %q", got, "new content\n")
	}
}

func TestApplyAcceptedPreservesUserContentAroundSections(t *testing.T) {
	root := t.TempDir()
	// The on-disk file has user-owned text before and after a managed section
	// whose body has drifted. Accepting must rewrite only the section body.
	actual := "# user header preserved\n" +
		"# golem:generated build v1.0.0\n" +
		"old-step\n" +
		"# golem:generated-end build\n" +
		"# user footer preserved\n"
	expected := "# regenerated header (ignored around section)\n" +
		"# golem:generated build v2.0.0\n" +
		"new-step\n" +
		"# golem:generated-end build\n"
	path := filepath.Join(root, "taskfile.yml")
	if err := os.WriteFile(path, []byte(actual), 0o644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	change := SuggestedChange{
		Path:     "taskfile.yml",
		State:    DriftModified,
		Expected: []byte(expected),
		Actual:   []byte(actual),
	}
	if _, err := ApplyDecisions(root, []SuggestedChange{change}, []Decision{DecisionAccept}); err != nil {
		t.Fatalf("ApplyDecisions: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	gotStr := string(got)
	if !strings.Contains(gotStr, "# user header preserved") {
		t.Errorf("user header not preserved:\n%s", gotStr)
	}
	if !strings.Contains(gotStr, "# user footer preserved") {
		t.Errorf("user footer not preserved:\n%s", gotStr)
	}
	if !strings.Contains(gotStr, "new-step") {
		t.Errorf("section body not updated:\n%s", gotStr)
	}
	if strings.Contains(gotStr, "old-step") {
		t.Errorf("old section body still present:\n%s", gotStr)
	}
	if !strings.Contains(gotStr, "golem:generated build v2.0.0") {
		t.Errorf("section version not stamped:\n%s", gotStr)
	}
}

func TestReviewAndApplySuggestedNoChanges(t *testing.T) {
	res, err := ReviewAndApplySuggested(t.TempDir(), nil, ReviewOptions{})
	if err != nil {
		t.Fatalf("ReviewAndApplySuggested: %v", err)
	}
	if len(res.Applied) != 0 || res.Interactive || res.Aborted {
		t.Fatalf("unexpected result for no changes: %+v", res)
	}
}

func TestReviewAndApplySuggestedAssumeYes(t *testing.T) {
	root := t.TempDir()
	changes := []SuggestedChange{
		{Path: "a.yaml", State: DriftMissing, Expected: []byte("a\n")},
		{Path: "b.yaml", State: DriftMissing, Expected: []byte("b\n")},
	}
	res, err := ReviewAndApplySuggested(root, changes, ReviewOptions{AssumeYes: true})
	if err != nil {
		t.Fatalf("ReviewAndApplySuggested: %v", err)
	}
	if len(res.Applied) != 2 {
		t.Fatalf("Applied = %v, want 2", res.Applied)
	}
	for _, p := range []string{"a.yaml", "b.yaml"} {
		if _, err := os.Stat(filepath.Join(root, p)); err != nil {
			t.Errorf("expected %s written: %v", p, err)
		}
	}
}

func TestReviewAndApplySuggestedNonTTYNagsAndWritesNothing(t *testing.T) {
	root := t.TempDir()
	var buf bytes.Buffer
	changes := []SuggestedChange{
		{Path: "a.yaml", State: DriftMissing, Expected: []byte("a\n"), Reason: "new best practice"},
	}
	res, err := ReviewAndApplySuggested(root, changes, ReviewOptions{IsTTY: false, Out: &buf})
	if err != nil {
		t.Fatalf("ReviewAndApplySuggested: %v", err)
	}
	// Stateless re-nag: nothing applied, everything declined.
	if len(res.Applied) != 0 {
		t.Fatalf("Applied = %v, want none (stateless)", res.Applied)
	}
	if len(res.Declined) != 1 {
		t.Fatalf("Declined = %v, want one", res.Declined)
	}
	if _, err := os.Stat(filepath.Join(root, "a.yaml")); !os.IsNotExist(err) {
		t.Fatalf("file must not be written in non-TTY mode")
	}
	out := buf.String()
	if !strings.Contains(out, "a.yaml") || !strings.Contains(out, "new best practice") {
		t.Fatalf("nag output missing details: %q", out)
	}
}

func TestReviewAndApplySuggestedInteractive(t *testing.T) {
	root := t.TempDir()
	changes := []SuggestedChange{
		{Path: "a.yaml", State: DriftMissing, Expected: []byte("a\n")},
		{Path: "b.yaml", State: DriftMissing, Expected: []byte("b\n")},
	}
	// Inject a fake runner: accept the first, decline the second.
	orig := reviewRunner
	t.Cleanup(func() { reviewRunner = orig })
	reviewRunner = func([]SuggestedChange) ([]Decision, bool, error) {
		return []Decision{DecisionAccept, DecisionDecline}, false, nil
	}
	res, err := ReviewAndApplySuggested(root, changes, ReviewOptions{IsTTY: true})
	if err != nil {
		t.Fatalf("ReviewAndApplySuggested: %v", err)
	}
	if !res.Interactive {
		t.Error("expected Interactive=true")
	}
	if len(res.Applied) != 1 || res.Applied[0] != "a.yaml" {
		t.Fatalf("Applied = %v, want [a.yaml]", res.Applied)
	}
	if _, err := os.Stat(filepath.Join(root, "b.yaml")); !os.IsNotExist(err) {
		t.Fatal("declined file b.yaml must not be written")
	}
}

func TestReviewAndApplySuggestedAbortWritesNothing(t *testing.T) {
	root := t.TempDir()
	changes := []SuggestedChange{{Path: "a.yaml", State: DriftMissing, Expected: []byte("a\n")}}
	orig := reviewRunner
	t.Cleanup(func() { reviewRunner = orig })
	reviewRunner = func([]SuggestedChange) ([]Decision, bool, error) {
		return nil, true, nil // aborted
	}
	res, err := ReviewAndApplySuggested(root, changes, ReviewOptions{IsTTY: true})
	if err != nil {
		t.Fatalf("ReviewAndApplySuggested: %v", err)
	}
	if !res.Aborted || len(res.Applied) != 0 {
		t.Fatalf("expected aborted no-op, got %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "a.yaml")); !os.IsNotExist(err) {
		t.Fatal("abort must not write files")
	}
}

func TestNagSuggested(t *testing.T) {
	var buf bytes.Buffer
	changes := []SuggestedChange{
		{Path: "a.yaml", State: DriftModified, Reason: "faster"},
		{Path: "b.yaml", State: DriftMissing},
	}
	NagSuggested(&buf, changes)
	out := buf.String()
	for _, want := range []string{"2 suggested", "a.yaml", "modified", "faster", "b.yaml", "missing"} {
		if !strings.Contains(out, want) {
			t.Errorf("nag output missing %q:\n%s", want, out)
		}
	}
}

func TestReconcileAcceptedContentFallsBackWhenSectionAbsent(t *testing.T) {
	// Expected carries a managed section the on-disk file lacks entirely, so it
	// cannot be reconciled in place; the merge result is the base instead.
	expected := "# golem:generated build v2.0.0\nstep\n# golem:generated-end build\n"
	c := SuggestedChange{
		Path:     "taskfile.yml",
		State:    DriftModified,
		Expected: []byte(expected),
		Actual:   []byte("unrelated on-disk content\n"),
	}
	got, unreconciled := reconcileAcceptedContent(c, false)
	if len(unreconciled) != 0 {
		t.Fatalf("unexpected unreconciled sections: %v", unreconciled)
	}
	if string(got) != expected {
		t.Fatalf("fallback content = %q, want whole expected %q", got, expected)
	}
}

func TestPlanAcceptedUnknownStateErrors(t *testing.T) {
	_, err := planAccepted(t.TempDir(), SuggestedChange{Path: "x", State: DriftState(99)}, false)
	if err == nil {
		t.Fatal("expected error for unknown drift state")
	}
}

func TestPlanDecisionsUnknownDecisionErrors(t *testing.T) {
	_, _, err := planDecisions(t.TempDir(), []SuggestedChange{{Path: "x"}}, []Decision{Decision(99)}, false)
	if err == nil {
		t.Fatal("expected error for unknown decision")
	}
}

func TestReasonSuffix(t *testing.T) {
	if got := reasonSuffix(""); got != "" {
		t.Errorf("reasonSuffix(\"\") = %q, want empty", got)
	}
	if got := reasonSuffix("why"); got != " — why" {
		t.Errorf("reasonSuffix = %q", got)
	}
}
