package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestValidateReportType(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"bug", ReportTypeBug, false},
		{"feature", ReportTypeFeature, false},
		{"question", ReportTypeQuestion, false},
		{"invalid", "other", true},
		{"empty", "", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateReportType(tc.input)
			if (err != nil) != tc.wantErr {
				t.Errorf("validateReportType(%q) error = %v, wantErr %v", tc.input, err, tc.wantErr)
			}
		})
	}
}

func TestValidateTitle(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
		errMsg  string
	}{
		{"valid title", "this is a valid title", false, ""},
		{"exactly 10 chars", "0123456789", false, ""},
		{"too short", "short", true, "at least 10"},
		{"blank", "", true, "must not be blank"},
		{"whitespace only", "          ", true, "must not be blank"},
		{"short after trim", "   hi   ", true, "at least 10"},
		{"valid after trim", "   this is valid   ", false, ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateTitle(tc.input)
			if (err != nil) != tc.wantErr {
				t.Errorf("validateTitle(%q) error = %v, wantErr %v", tc.input, err, tc.wantErr)
			}
			if err != nil && tc.errMsg != "" && !strings.Contains(err.Error(), tc.errMsg) {
				t.Errorf("validateTitle(%q) error = %q, want it to contain %q", tc.input, err, tc.errMsg)
			}
		})
	}
}

func TestBannerForType(t *testing.T) {
	tests := []struct {
		name       string
		reportType string
		wantEmoji  string
		wantLabel  string
	}{
		{"bug", ReportTypeBug, "🐛", "Bug Report"},
		{"feature", ReportTypeFeature, "✨", "Feature Request"},
		{"question", ReportTypeQuestion, "❓", "Question"},
		{"unknown falls back to bug", "other", "🐛", "Bug Report"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := bannerForType(tc.reportType)
			if !strings.Contains(got, tc.wantEmoji) {
				t.Errorf("bannerForType(%q) missing emoji %q, got %q", tc.reportType, tc.wantEmoji, got)
			}
			if !strings.Contains(got, tc.wantLabel) {
				t.Errorf("bannerForType(%q) missing label %q, got %q", tc.reportType, tc.wantLabel, got)
			}
		})
	}
}

func TestRunDiagnosticsOnly(t *testing.T) {
	diag := Diagnostics{
		GolemVersion: "1.0.0",
		OS:           "linux",
		Arch:         "amd64",
	}

	err := runDiagnosticsOnly(diag)
	if err != nil {
		t.Fatalf("runDiagnosticsOnly() error = %v", err)
	}
}

func TestPrintDryRun(t *testing.T) {
	err := printDryRun("bug: test title", "body text", []string{"bug"})
	if err != nil {
		t.Fatalf("printDryRun() error = %v", err)
	}
}

func TestRunNonInteractive_DryRun(t *testing.T) {
	origTitle := flagTitle
	origBody := flagBody
	origType := flagType
	origDry := flagDryRun
	origRepo := flagRepo
	t.Cleanup(func() {
		flagTitle = origTitle
		flagBody = origBody
		flagType = origType
		flagDryRun = origDry
		flagRepo = origRepo
	})

	flagTitle = "a valid test title"
	flagBody = "some body"
	flagType = ReportTypeBug
	flagDryRun = true
	flagRepo = "test/repo"

	diag := Diagnostics{GolemVersion: "1.0.0", OS: "linux", Arch: "amd64"}
	err := runNonInteractive(diag)
	if err != nil {
		t.Fatalf("runNonInteractive() with dry-run error = %v", err)
	}
}

func TestRunNonInteractive_FileIssue(t *testing.T) {
	origTitle := flagTitle
	origBody := flagBody
	origType := flagType
	origDry := flagDryRun
	origRepo := flagRepo
	origNoDedupe := flagNoDedupe
	origGh := ghCommandFn
	origLook := execLookPathFn
	t.Cleanup(func() {
		flagTitle = origTitle
		flagBody = origBody
		flagType = origType
		flagDryRun = origDry
		flagRepo = origRepo
		flagNoDedupe = origNoDedupe
		ghCommandFn = origGh
		execLookPathFn = origLook
	})

	flagTitle = "a valid test title"
	flagBody = "some body"
	flagType = ReportTypeFeature
	flagDryRun = false
	flagRepo = "test/repo"
	flagNoDedupe = true

	execLookPathFn = func(_ string) (string, error) { return "/usr/bin/gh", nil }
	ghCommandFn = func(_ ...string) (string, error) {
		return "https://github.com/test/repo/issues/1\n", nil
	}

	diag := Diagnostics{GolemVersion: "1.0.0", OS: "linux", Arch: "amd64"}
	err := runNonInteractive(diag)
	if err != nil {
		t.Fatalf("runNonInteractive() error = %v", err)
	}
}

func TestFileWithDedupe_NoDedupe(t *testing.T) {
	origNoDedupe := flagNoDedupe
	origGh := ghCommandFn
	origLook := execLookPathFn
	t.Cleanup(func() {
		flagNoDedupe = origNoDedupe
		ghCommandFn = origGh
		execLookPathFn = origLook
	})

	flagNoDedupe = true
	execLookPathFn = func(_ string) (string, error) { return "/usr/bin/gh", nil }
	ghCommandFn = func(_ ...string) (string, error) {
		return "https://github.com/test/repo/issues/1\n", nil
	}

	err := fileWithDedupe("test/repo", "bug: title", "body", []string{"bug"}, false)
	if err != nil {
		t.Fatalf("fileWithDedupe() with --no-dedupe error = %v", err)
	}
}

func TestFileWithDedupe_DuplicateFound_NonInteractive(t *testing.T) {
	origNoDedupe := flagNoDedupe
	origGh := ghCommandFn
	t.Cleanup(func() {
		flagNoDedupe = origNoDedupe
		ghCommandFn = origGh
	})

	flagNoDedupe = false
	ghCommandFn = func(args ...string) (string, error) {
		// Simulate duplicate found
		return `[{"url":"https://github.com/test/repo/issues/42"}]`, nil
	}

	err := fileWithDedupe("test/repo", "bug: title", "body", []string{"bug"}, false)
	if err != nil {
		t.Fatalf("fileWithDedupe() duplicate non-interactive error = %v", err)
	}
}

func TestFileWithDedupe_NoDuplicateFound(t *testing.T) {
	origNoDedupe := flagNoDedupe
	origGh := ghCommandFn
	origLook := execLookPathFn
	t.Cleanup(func() {
		flagNoDedupe = origNoDedupe
		ghCommandFn = origGh
		execLookPathFn = origLook
	})

	flagNoDedupe = false
	callCount := 0
	execLookPathFn = func(_ string) (string, error) { return "/usr/bin/gh", nil }
	ghCommandFn = func(args ...string) (string, error) {
		callCount++
		if callCount == 1 {
			// First call: duplicate check returns empty
			return `[]`, nil
		}
		// Second call: file issue
		return "https://github.com/test/repo/issues/99\n", nil
	}

	err := fileWithDedupe("test/repo", "bug: title", "body", []string{"bug"}, false)
	if err != nil {
		t.Fatalf("fileWithDedupe() no duplicate error = %v", err)
	}
}

func TestFileWithDedupe_DuplicateCheckError(t *testing.T) {
	origNoDedupe := flagNoDedupe
	origGh := ghCommandFn
	origLook := execLookPathFn
	t.Cleanup(func() {
		flagNoDedupe = origNoDedupe
		ghCommandFn = origGh
		execLookPathFn = origLook
	})

	flagNoDedupe = false
	callCount := 0
	execLookPathFn = func(_ string) (string, error) { return "/usr/bin/gh", nil }
	ghCommandFn = func(args ...string) (string, error) {
		callCount++
		if callCount == 1 {
			// First call: duplicate check fails
			return "auth required", fmt.Errorf("exit status 1")
		}
		// Should still proceed to file issue
		return "https://github.com/test/repo/issues/99\n", nil
	}

	err := fileWithDedupe("test/repo", "bug: title", "body", []string{"bug"}, false)
	if err != nil {
		t.Fatalf("fileWithDedupe() with check error should still proceed, got %v", err)
	}
}

func TestFileIssueAndPrint_Success(t *testing.T) {
	origGh := ghCommandFn
	origLook := execLookPathFn
	t.Cleanup(func() {
		ghCommandFn = origGh
		execLookPathFn = origLook
	})

	execLookPathFn = func(_ string) (string, error) { return "/usr/bin/gh", nil }
	ghCommandFn = func(_ ...string) (string, error) {
		return "https://github.com/test/repo/issues/1\n", nil
	}

	err := fileIssueAndPrint("test/repo", "bug: title", "body", []string{"bug"})
	if err != nil {
		t.Fatalf("fileIssueAndPrint() error = %v", err)
	}
}

func TestFileIssueAndPrint_Error(t *testing.T) {
	origGh := ghCommandFn
	origLook := execLookPathFn
	t.Cleanup(func() {
		ghCommandFn = origGh
		execLookPathFn = origLook
	})

	execLookPathFn = func(_ string) (string, error) { return "/usr/bin/gh", nil }
	ghCommandFn = func(_ ...string) (string, error) {
		return "auth required", fmt.Errorf("exit status 1")
	}

	err := fileIssueAndPrint("test/repo", "bug: title", "body", []string{"bug"})
	if err == nil {
		t.Fatal("fileIssueAndPrint() error = nil, want error")
	}
	if !strings.Contains(err.Error(), "filing issue") {
		t.Errorf("error = %q, want it to contain %q", err, "filing issue")
	}
}

func TestFileIssue_Error(t *testing.T) {
	origGh := ghCommandFn
	origLook := execLookPathFn
	t.Cleanup(func() {
		ghCommandFn = origGh
		execLookPathFn = origLook
	})

	execLookPathFn = func(_ string) (string, error) { return "/usr/bin/gh", nil }
	ghCommandFn = func(_ ...string) (string, error) {
		return "failed", fmt.Errorf("exit status 1")
	}

	_, err := FileIssue("test/repo", "title", "body", []string{"bug"})
	if err == nil {
		t.Fatal("FileIssue() error = nil, want error")
	}
	if !strings.Contains(err.Error(), "gh issue create") {
		t.Errorf("error = %q, want it to contain %q", err, "gh issue create")
	}
}

func TestFileWithDedupe_DuplicateFound_Interactive_Proceed(t *testing.T) {
	origNoDedupe := flagNoDedupe
	origGh := ghCommandFn
	origLook := execLookPathFn
	origInput := huhFormInput
	t.Cleanup(func() {
		flagNoDedupe = origNoDedupe
		ghCommandFn = origGh
		execLookPathFn = origLook
		huhFormInput = origInput
	})

	flagNoDedupe = false
	callCount := 0
	execLookPathFn = func(_ string) (string, error) { return "/usr/bin/gh", nil }
	ghCommandFn = func(args ...string) (string, error) {
		callCount++
		if callCount == 1 {
			return `[{"url":"https://github.com/test/repo/issues/42"}]`, nil
		}
		return "https://github.com/test/repo/issues/99\n", nil
	}

	// Provide "y" for the askProceedAnyway prompt
	huhFormInput = strings.NewReader("y\n")

	err := fileWithDedupe("test/repo", "bug: title", "body", []string{"bug"}, true)
	if err != nil {
		t.Fatalf("fileWithDedupe() interactive proceed error = %v", err)
	}
	if callCount != 3 {
		t.Errorf("expected 3 gh calls (check + create + add-project), got %d", callCount)
	}
}

func TestFileWithDedupe_DuplicateFound_Interactive_Cancel(t *testing.T) {
	origNoDedupe := flagNoDedupe
	origGh := ghCommandFn
	origInput := huhFormInput
	t.Cleanup(func() {
		flagNoDedupe = origNoDedupe
		ghCommandFn = origGh
		huhFormInput = origInput
	})

	flagNoDedupe = false
	ghCommandFn = func(args ...string) (string, error) {
		return `[{"url":"https://github.com/test/repo/issues/42"}]`, nil
	}

	huhFormInput = strings.NewReader("n\n")

	err := fileWithDedupe("test/repo", "bug: title", "body", []string{"bug"}, true)
	if err != nil {
		t.Fatalf("fileWithDedupe() interactive cancel error = %v", err)
	}
}

func TestRun_DiagnosticsOnly(t *testing.T) {
	origDiag := flagDiagnosticsOnly
	origTitle := flagTitle
	t.Cleanup(func() {
		flagDiagnosticsOnly = origDiag
		flagTitle = origTitle
	})

	flagDiagnosticsOnly = true
	flagTitle = ""

	origRun := runCommandFn
	origEnv := envLookupFn
	t.Cleanup(func() {
		runCommandFn = origRun
		envLookupFn = origEnv
	})
	envLookupFn = func(_ string) string { return "" }
	runCommandFn = func(_ string, _ ...string) (string, error) {
		return "stub", nil
	}

	err := run()
	if err != nil {
		t.Fatalf("run() diagnostics-only error = %v", err)
	}
}

func TestRun_NonInteractive_InvalidType(t *testing.T) {
	origTitle := flagTitle
	origType := flagType
	origDiag := flagDiagnosticsOnly
	t.Cleanup(func() {
		flagTitle = origTitle
		flagType = origType
		flagDiagnosticsOnly = origDiag
	})

	flagDiagnosticsOnly = false
	flagTitle = "a valid title here"
	flagType = "invalid-type"

	origRun := runCommandFn
	origEnv := envLookupFn
	t.Cleanup(func() {
		runCommandFn = origRun
		envLookupFn = origEnv
	})
	envLookupFn = func(_ string) string { return "" }
	runCommandFn = func(_ string, _ ...string) (string, error) { return "stub", nil }

	err := run()
	if err == nil {
		t.Fatal("run() with invalid type should return error")
	}
	if !strings.Contains(err.Error(), "invalid --type") {
		t.Errorf("error = %q, want it to contain %q", err, "invalid --type")
	}
}

func TestRun_NonInteractive_InvalidTitle(t *testing.T) {
	origTitle := flagTitle
	origType := flagType
	origDiag := flagDiagnosticsOnly
	t.Cleanup(func() {
		flagTitle = origTitle
		flagType = origType
		flagDiagnosticsOnly = origDiag
	})

	flagDiagnosticsOnly = false
	flagTitle = "short"
	flagType = ReportTypeBug

	origRun := runCommandFn
	origEnv := envLookupFn
	t.Cleanup(func() {
		runCommandFn = origRun
		envLookupFn = origEnv
	})
	envLookupFn = func(_ string) string { return "" }
	runCommandFn = func(_ string, _ ...string) (string, error) { return "stub", nil }

	err := run()
	if err == nil {
		t.Fatal("run() with short title should return error")
	}
	if !strings.Contains(err.Error(), "at least 10") {
		t.Errorf("error = %q, want it to contain %q", err, "at least 10")
	}
}

func TestRun_NonInteractive_DryRun(t *testing.T) {
	origTitle := flagTitle
	origType := flagType
	origBody := flagBody
	origDry := flagDryRun
	origDiag := flagDiagnosticsOnly
	origRepo := flagRepo
	t.Cleanup(func() {
		flagTitle = origTitle
		flagType = origType
		flagBody = origBody
		flagDryRun = origDry
		flagDiagnosticsOnly = origDiag
		flagRepo = origRepo
	})

	flagDiagnosticsOnly = false
	flagTitle = "a valid test title"
	flagType = ReportTypeBug
	flagBody = "test body"
	flagDryRun = true
	flagRepo = "test/repo"

	origRun := runCommandFn
	origEnv := envLookupFn
	t.Cleanup(func() {
		runCommandFn = origRun
		envLookupFn = origEnv
	})
	envLookupFn = func(_ string) string { return "" }
	runCommandFn = func(_ string, _ ...string) (string, error) { return "stub", nil }

	err := run()
	if err != nil {
		t.Fatalf("run() dry-run error = %v", err)
	}
}

func TestCheckDuplicate_ParseError(t *testing.T) {
	origGh := ghCommandFn
	t.Cleanup(func() { ghCommandFn = origGh })

	ghCommandFn = func(_ ...string) (string, error) {
		return "not-valid-json", nil
	}

	_, _, err := CheckDuplicate("test/repo", "title")
	if err == nil {
		t.Fatal("CheckDuplicate() error = nil, want parse error")
	}
	if !strings.Contains(err.Error(), "parsing gh output") {
		t.Errorf("error = %q, want it to contain %q", err, "parsing gh output")
	}
}

func TestRenderIssuePreview_NoDescription(t *testing.T) {
	out := RenderIssuePreview(ReportTypeFeature, "add dark mode", "", "test/repo")
	if strings.Contains(out, "Description:") {
		t.Error("RenderIssuePreview() with empty description should not show Description label")
	}
	if !strings.Contains(out, "feat: add dark mode") {
		t.Error("RenderIssuePreview() missing title")
	}
}

func TestBuildIssueBody_UnknownGit(t *testing.T) {
	diag := Diagnostics{
		GolemVersion: "1.0.0",
		OS:           "linux",
		Arch:         "amd64",
		GitBranch:    "unknown",
		GitCommit:    "unknown",
		GitDirty:     "unknown",
	}

	body := BuildIssueBody("desc", diag)
	if !strings.Contains(body, "| Git | unknown |") {
		t.Errorf("BuildIssueBody with unknown git should show 'unknown', got:\n%s", body)
	}
	if strings.Contains(body, "(unknown, unknown)") {
		t.Error("BuildIssueBody should not show '(unknown, unknown)' for unknown git")
	}
}

func TestRunInteractive_Confirmed(t *testing.T) {
	origForm := runInteractiveFormFn
	origNoDedupe := flagNoDedupe
	origRepo := flagRepo
	origGh := ghCommandFn
	origLook := execLookPathFn
	t.Cleanup(func() {
		runInteractiveFormFn = origForm
		flagNoDedupe = origNoDedupe
		flagRepo = origRepo
		ghCommandFn = origGh
		execLookPathFn = origLook
	})

	runInteractiveFormFn = func(_ Diagnostics, _ string) (*ReportInput, bool, error) {
		return &ReportInput{
			ReportType:  ReportTypeBug,
			Title:       "crash on start",
			Description: "it crashes",
		}, true, nil
	}
	flagNoDedupe = true
	flagRepo = "test/repo"
	execLookPathFn = func(_ string) (string, error) { return "/usr/bin/gh", nil }
	ghCommandFn = func(_ ...string) (string, error) {
		return "https://github.com/test/repo/issues/1\n", nil
	}

	diag := Diagnostics{GolemVersion: "1.0.0"}
	err := runInteractive(diag)
	if err != nil {
		t.Fatalf("runInteractive() error = %v", err)
	}
}

func TestRunInteractive_Cancelled(t *testing.T) {
	origForm := runInteractiveFormFn
	t.Cleanup(func() { runInteractiveFormFn = origForm })

	runInteractiveFormFn = func(_ Diagnostics, _ string) (*ReportInput, bool, error) {
		return nil, false, nil
	}

	diag := Diagnostics{GolemVersion: "1.0.0"}
	err := runInteractive(diag)
	if err != nil {
		t.Fatalf("runInteractive() cancelled error = %v", err)
	}
}

func TestRunInteractive_FormError(t *testing.T) {
	origForm := runInteractiveFormFn
	t.Cleanup(func() { runInteractiveFormFn = origForm })

	runInteractiveFormFn = func(_ Diagnostics, _ string) (*ReportInput, bool, error) {
		return nil, false, fmt.Errorf("user aborted")
	}

	diag := Diagnostics{GolemVersion: "1.0.0"}
	err := runInteractive(diag)
	if err == nil {
		t.Fatal("runInteractive() error = nil, want error")
	}
	if !strings.Contains(err.Error(), "form error") {
		t.Errorf("error = %q, want it to contain %q", err, "form error")
	}
}

func TestRun_Interactive(t *testing.T) {
	origForm := runInteractiveFormFn
	origTitle := flagTitle
	origDiag := flagDiagnosticsOnly
	origNoDedupe := flagNoDedupe
	origRepo := flagRepo
	origGh := ghCommandFn
	origLook := execLookPathFn
	origRun := runCommandFn
	origEnv := envLookupFn
	t.Cleanup(func() {
		runInteractiveFormFn = origForm
		flagTitle = origTitle
		flagDiagnosticsOnly = origDiag
		flagNoDedupe = origNoDedupe
		flagRepo = origRepo
		ghCommandFn = origGh
		execLookPathFn = origLook
		runCommandFn = origRun
		envLookupFn = origEnv
	})

	flagTitle = ""
	flagDiagnosticsOnly = false
	flagNoDedupe = true
	flagRepo = "test/repo"

	envLookupFn = func(_ string) string { return "" }
	runCommandFn = func(_ string, _ ...string) (string, error) { return "stub", nil }
	execLookPathFn = func(_ string) (string, error) { return "/usr/bin/gh", nil }
	ghCommandFn = func(_ ...string) (string, error) {
		return "https://github.com/test/repo/issues/1\n", nil
	}
	runInteractiveFormFn = func(_ Diagnostics, _ string) (*ReportInput, bool, error) {
		return &ReportInput{
			ReportType:  ReportTypeFeature,
			Title:       "add dark mode",
			Description: "please",
		}, true, nil
	}

	err := run()
	if err != nil {
		t.Fatalf("run() interactive error = %v", err)
	}
}
