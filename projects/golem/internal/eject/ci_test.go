package eject

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const fatCIContent = "# golem:keep — golem will not overwrite this file\nname: ci (golem)\njobs:\n  set_version: {}\n"

func writeCI(t *testing.T, root, body string) {
	t.Helper()
	dir := filepath.Join(root, ".github", "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ci.yaml"), []byte(body), 0o644); err != nil {
		t.Fatalf("write ci.yaml: %v", err)
	}
}

func readCI(t *testing.T, root string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yaml"))
	if err != nil {
		t.Fatalf("read ci.yaml: %v", err)
	}
	return string(b)
}

func TestEjectCI(t *testing.T) {
	confirmYes := func() (bool, error) { return true, nil }
	confirmNo := func() (bool, error) { return false, nil }

	tests := []struct {
		name      string
		existing  string // "" means no ci.yaml on disk
		assumeYes bool
		confirm   func() (bool, error)
		// expected result flags
		wantWrote     bool
		wantCreated   bool
		wantUnchanged bool
		wantAborted   bool
		// expected on-disk content after the call
		wantContent string
	}{
		{
			name:        "absent file is created",
			existing:    "",
			wantWrote:   true,
			wantCreated: true,
			wantContent: fatCIContent,
		},
		{
			name:          "identical file is an idempotent no-op",
			existing:      fatCIContent,
			wantUnchanged: true,
			wantContent:   fatCIContent,
		},
		{
			name:        "differing file overwritten with --yes",
			existing:    "name: thin\n",
			assumeYes:   true,
			wantWrote:   true,
			wantContent: fatCIContent,
		},
		{
			name:        "differing file overwritten when confirmed",
			existing:    "name: thin\n",
			confirm:     confirmYes,
			wantWrote:   true,
			wantContent: fatCIContent,
		},
		{
			name:        "differing file preserved when declined",
			existing:    "name: thin\n",
			confirm:     confirmNo,
			wantAborted: true,
			wantContent: "name: thin\n",
		},
		{
			name:        "differing file preserved with nil confirm (fails closed)",
			existing:    "name: thin\n",
			confirm:     nil,
			wantAborted: true,
			wantContent: "name: thin\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			if tt.existing != "" {
				writeCI(t, root, tt.existing)
			}
			res, err := EjectCI(CIOptions{
				RepoRoot:  root,
				Content:   []byte(fatCIContent),
				AssumeYes: tt.assumeYes,
				Confirm:   tt.confirm,
			})
			if err != nil {
				t.Fatalf("EjectCI returned error: %v", err)
			}
			if res.Wrote != tt.wantWrote || res.Created != tt.wantCreated ||
				res.Unchanged != tt.wantUnchanged || res.Aborted != tt.wantAborted {
				t.Errorf("result = %+v; want Wrote=%t Created=%t Unchanged=%t Aborted=%t",
					res, tt.wantWrote, tt.wantCreated, tt.wantUnchanged, tt.wantAborted)
			}
			if got := readCI(t, root); got != tt.wantContent {
				t.Errorf("on-disk content = %q, want %q", got, tt.wantContent)
			}
			if res.Path != ciWorkflowPath {
				t.Errorf("Path = %q, want %q", res.Path, ciWorkflowPath)
			}
		})
	}
}

func TestEjectCIValidation(t *testing.T) {
	tests := []struct {
		name string
		opts CIOptions
	}{
		{"empty repo root", CIOptions{Content: []byte("x")}},
		{"empty content", CIOptions{RepoRoot: t.TempDir()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := EjectCI(tt.opts); err == nil {
				t.Fatal("expected an error, got nil")
			}
		})
	}
}

func TestRenderCIResult(t *testing.T) {
	tests := []struct {
		name string
		res  *CIResult
		want string
	}{
		{"created", &CIResult{Path: ciWorkflowPath, Wrote: true, Created: true}, "Wrote the full inline"},
		{"expanded", &CIResult{Path: ciWorkflowPath, Wrote: true}, "Expanded the full inline"},
		{"unchanged", &CIResult{Path: ciWorkflowPath, Unchanged: true}, "already holds the full inline"},
		{"aborted", &CIResult{Path: ciWorkflowPath, Aborted: true}, "Aborted"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RenderCIResult(tt.res)
			if got == "" {
				t.Fatal("RenderCIResult returned empty string")
			}
			if !strings.Contains(got, tt.want) {
				t.Errorf("RenderCIResult = %q, want it to contain %q", got, tt.want)
			}
		})
	}
}
