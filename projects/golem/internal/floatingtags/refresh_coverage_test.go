package floatingtags

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/duplicateguid/golem/projects/golem/internal/registry"
)

func TestCompileDefaultPattern(t *testing.T) {
	t.Parallel()
	re, err := CompileDefaultPattern()
	if err != nil {
		t.Fatalf("CompileDefaultPattern: %v", err)
	}
	if !re.MatchString("2-latest") || re.MatchString("2.0.13") {
		t.Errorf("compiled pattern does not match expected floating tags")
	}
}

func TestRefresh_CustomPattern(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	// Only "edge" should be treated as floating under this custom pattern.
	f.tags["alpha"] = []string{"2.0.13", "edge", "latest"}

	rep, err := Refresh(context.Background(), f, Options{
		TargetTag:  "2.0.13",
		TagPattern: regexp.MustCompile(`^edge$`),
	})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if rep.Refreshed != 1 || len(f.deleted) != 1 || f.deleted[0] != "alpha/edge" {
		t.Fatalf("expected only edge refreshed, got refreshed=%d deleted=%v", rep.Refreshed, f.deleted)
	}
}

func TestRefresh_ListTagsError(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.tagsErr["alpha"] = errors.New("boom")

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13", FailFast: true})
	if err == nil {
		t.Fatal("expected FailFast to return ListTags error")
	}
	if rep.Failed != 1 {
		t.Fatalf("expected 1 failed, got %+v", rep)
	}
}

func TestRefresh_DeleteError(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.tags["alpha"] = []string{"2.0.13", "latest"}
	f.deleteErr = errors.New("forbidden")

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13"})
	if err != nil {
		t.Fatalf("non-FailFast should collect, got fatal: %v", err)
	}
	if rep.Failed != 1 || rep.Refreshed != 0 {
		t.Fatalf("expected 1 failed 0 refreshed, got %+v", rep)
	}
	if len(rep.Results) != 1 || rep.Results[0].Err == nil {
		t.Fatalf("expected failed result carrying delete error, got %+v", rep.Results)
	}
}

func TestRefresh_PutRetryFails(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.tags["alpha"] = []string{"2.0.13", "latest"}
	f.putErr = errors.New("registry 503") // both attempts fail

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13"})
	if err != nil {
		t.Fatalf("non-FailFast should collect, got fatal: %v", err)
	}
	if rep.Failed != 1 {
		t.Fatalf("expected 1 failed, got %+v", rep)
	}
	if f.putCount != 2 {
		t.Errorf("expected exactly 2 PUT attempts (initial + retry), got %d", f.putCount)
	}
	if rep.Results[0].Err == nil || !strings.Contains(rep.Results[0].Err.Error(), "temporarily missing") {
		t.Errorf("expected re-PUT failure error, got %v", rep.Results[0].Err)
	}
}

func TestRefresh_CapturesOldDigest(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha"}
	f.manifests["alpha/2.0.13"] = target("sha256:target")
	f.manifests["alpha/latest"] = target("sha256:old") // current floating digest
	f.tags["alpha"] = []string{"2.0.13", "latest"}

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13", CaptureOldDigest: true})
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if len(rep.Results) != 1 {
		t.Fatalf("expected 1 result, got %+v", rep.Results)
	}
	if rep.Results[0].OldDigest != "sha256:old" {
		t.Errorf("expected captured old digest sha256:old, got %q", rep.Results[0].OldDigest)
	}
	if rep.Results[0].NewDigest != "sha256:target" {
		t.Errorf("expected new digest sha256:target, got %q", rep.Results[0].NewDigest)
	}
}

func TestRefresh_NonNotFoundTargetError_NoFailFast_Continues(t *testing.T) {
	t.Parallel()
	f := newFakeClient()
	f.catalog = []string{"alpha", "beta"}
	f.getErr["alpha/2.0.13"] = &registry.StatusError{Op: "get manifest alpha:2.0.13", StatusCode: http.StatusForbidden, Body: "denied"}
	f.manifests["beta/2.0.13"] = target("sha256:target")
	f.tags["beta"] = []string{"2.0.13", "latest"}

	rep, err := Refresh(context.Background(), f, Options{TargetTag: "2.0.13"})
	if err != nil {
		t.Fatalf("non-FailFast should not abort, got %v", err)
	}
	if rep.Failed != 1 {
		t.Errorf("expected alpha counted as failed, got %+v", rep)
	}
	if rep.Refreshed != 1 {
		t.Errorf("expected beta still refreshed, got %+v", rep)
	}
}

func contains(s, sub string) bool {
	return regexp.MustCompile(regexp.QuoteMeta(sub)).MatchString(s)
}
