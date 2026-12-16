package preflight

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/preflight/toolreq"
)

// tools_scope_test.go covers operation scoping on the real [toolreq]
// table: a command is checked only for the tools its own work can invoke, an
// unscoped command is checked against everything, and an out-of-scope tool
// being absent is never reported.

// rangeTestBinaries projects requirements onto their binary names.
func rangeTestBinaries(reqs []toolreq.Requirement) []string {
	out := make([]string, 0, len(reqs))
	for _, r := range reqs {
		out = append(out, r.Binary)
	}
	return out
}

// rangeTestRecordLookups swaps the LookPath seam for one that records which
// binaries were checked and resolves only present.
func rangeTestRecordLookups(t *testing.T, present ...string) *[]string {
	t.Helper()
	var mu sync.Mutex
	looked := []string{}
	resolve := presentSet(present...)
	swapVar(t, &toolLookPathFn, func(bin string) (string, error) {
		mu.Lock()
		looked = append(looked, bin)
		mu.Unlock()
		return resolve(bin)
	})
	return &looked
}

// TestToolCheck_ChecksExactlyTheScopedRequirements asserts the check looks up
// precisely the binaries [toolreq.For] selects for its operations, in table
// order — no more (which once blocked CI) and no fewer (an under-check).
func TestToolCheck_ChecksExactlyTheScopedRequirements(t *testing.T) {
	tests := []struct {
		name string
		ops  []toolreq.Operation
		want []string
	}{
		{
			name: "empty operations check every requirement",
			ops:  nil,
			want: []string{"task", "syft", "grype", "mintaka"},
		},
		{name: "build narrows to the build toolchain", ops: []toolreq.Operation{toolreq.OpBuild},
			want: []string{"task"}},
		{name: "version scopes down to mintaka alone", ops: []toolreq.Operation{toolreq.OpVersion},
			want: []string{"mintaka"}},
		{name: "sbom scopes down to syft alone", ops: []toolreq.Operation{toolreq.OpSBOM}, want: []string{"syft"}},
		{name: "a union of operations is checked in table order",
			ops:  []toolreq.Operation{toolreq.OpVersion, toolreq.OpScan, toolreq.OpSBOM},
			want: []string{"syft", "grype", "mintaka"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			looked := rangeTestRecordLookups(t)
			if got := rangeTestBinaries(requirementsFn(tc.ops)); !slices.Equal(got, tc.want) {
				t.Fatalf("requirementsFn(%v) = %v, want %v", tc.ops, got, tc.want)
			}

			_ = ToolCheck{Operations: tc.ops, Stderr: &strings.Builder{}}.Check()

			got := slices.Clone(*looked)
			slices.Sort(got)
			want := slices.Clone(tc.want)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("checked %v, want exactly %v", got, want)
			}
		})
	}
}

// TestToolCheck_PassesItsOperationsToTheRequirementsSeam asserts the check
// consults the seam with its own Operations, unmodified.
func TestToolCheck_PassesItsOperationsToTheRequirementsSeam(t *testing.T) {
	var got []toolreq.Operation
	called := 0
	swapVar(t, &requirementsFn, func(ops []toolreq.Operation) []toolreq.Requirement {
		called++
		got = ops
		return nil
	})
	ops := []toolreq.Operation{toolreq.OpDeploy, toolreq.OpPublish}
	if err := (ToolCheck{Operations: ops}).Check(); err != nil {
		t.Fatalf("Check() with no requirements = %v, want nil", err)
	}
	if called != 1 || !slices.Equal(got, ops) {
		t.Errorf("requirementsFn called %d times with %v, want once with %v", called, got, ops)
	}
}

// TestToolCheck_ScopesEnforcementToOperations is the CI half: a scoped command
// fails only on the tools its own operations need, and never names an
// out-of-scope tool — the property that unblocks a runner image which
// legitimately lacks it.
func TestToolCheck_ScopesEnforcementToOperations(t *testing.T) {
	tests := []struct {
		name        string
		ops         []toolreq.Operation
		present     []string
		wantErr     bool
		wantNamed   []string
		wantUnnamed []string
	}{
		{
			// The CI blocker in miniature: a runner that has the build
			// toolchain but not the scan and version tools must build fine.
			name:    "build passes when only build tools are present",
			ops:     []toolreq.Operation{toolreq.OpBuild},
			present: []string{"task"},
		},
		{
			name:        "scan fails on the tools it genuinely needs",
			ops:         []toolreq.Operation{toolreq.OpScan},
			present:     []string{"task"},
			wantErr:     true,
			wantNamed:   []string{"grype"},
			wantUnnamed: []string{"mintaka", "syft", "task"},
		},
		{
			name:        "version scopes down to mintaka alone",
			ops:         []toolreq.Operation{toolreq.OpVersion},
			present:     []string{"task"},
			wantErr:     true,
			wantNamed:   []string{"mintaka"},
			wantUnnamed: []string{"task", "syft", "grype"},
		},
		{
			// The conservative fallback: an unscoped check is the whole table.
			name:      "empty operations enforce every requirement",
			ops:       nil,
			present:   []string{"task"},
			wantErr:   true,
			wantNamed: []string{"syft", "grype", "mintaka"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rangeTestRecordLookups(t, tc.present...)
			swapVar(t, &toolVersionFn, rangeTestAtMinimum(toolreq.All()))

			var stderr strings.Builder
			err := ToolCheck{CI: true, Operations: tc.ops, Stderr: &stderr}.Check()
			if !tc.wantErr {
				rangeTestAssertSilentPass(t, err, stderr.String())
				return
			}
			if !errors.Is(err, ErrMandatoryToolsMissing) {
				t.Fatalf("Check() = %v, want ErrMandatoryToolsMissing", err)
			}
			rangeTestAssertNames(t, err.Error(), tc.wantNamed, tc.wantUnnamed)
		})
	}
}

// rangeTestAssertSilentPass asserts a check passed without a word.
func rangeTestAssertSilentPass(t *testing.T, err error, stderr string) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if stderr != "" {
		t.Errorf("an all-present scope must be silent, got %q", stderr)
	}
}

// rangeTestAssertNames asserts each "• <bin> (" bullet is present or absent.
func rangeTestAssertNames(t *testing.T, msg string, named, unnamed []string) {
	t.Helper()
	for _, bin := range named {
		if !strings.Contains(msg, "• "+bin+" (") {
			t.Errorf("error should name %q, got: %s", bin, msg)
		}
	}
	for _, bin := range unnamed {
		if strings.Contains(msg, "• "+bin+" (") {
			t.Errorf("error should not name out-of-scope tool %q, got: %s", bin, msg)
		}
	}
}

// TestToolCheck_OutOfScopeAbsenceIsNotReportedLocally is the local half: an
// out-of-scope tool being absent produces no warning at all, so the stamp is
// earned and the hot path stays quiet.
func TestToolCheck_OutOfScopeAbsenceIsNotReportedLocally(t *testing.T) {
	rangeTestRecordLookups(t, "mintaka")
	swapVar(t, &toolVersionFn, rangeTestAtMinimum(toolreq.All()))

	var stderr strings.Builder
	err := ToolCheck{Operations: []toolreq.Operation{toolreq.OpVersion}, Stderr: &stderr}.Check()
	rangeTestAssertSilentPass(t, err, stderr.String())
}
