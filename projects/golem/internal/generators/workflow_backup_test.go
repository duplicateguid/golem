package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------- BackupWorkflows tests ----------

func TestBackupWorkflowsMovesDirectory(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	mkdirs(t, wfDir)
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yml"), []byte("name: CI"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "build.yaml"), []byte("name: Build"), 0644); err != nil {
		t.Fatal(err)
	}

	backed, err := BackupWorkflows(dir)
	if err != nil {
		t.Fatalf("BackupWorkflows failed: %v", err)
	}
	if !backed {
		t.Error("Expected backup to be performed")
	}

	backupDir := filepath.Join(dir, ".github", "workflows.old")
	if !DirExists(backupDir) {
		t.Error("Expected .github/workflows.old/ to exist")
	}
	if DirExists(wfDir) {
		t.Error("Expected .github/workflows/ to be removed after backup")
	}
	assertFileExists(t, filepath.Join(backupDir, "ci.yml"))
	assertFileExists(t, filepath.Join(backupDir, "build.yaml"))
}

func TestBackupWorkflowsNoopWithoutDirectory(t *testing.T) {
	dir := t.TempDir()

	backed, err := BackupWorkflows(dir)
	if err != nil {
		t.Fatalf("BackupWorkflows failed: %v", err)
	}
	if backed {
		t.Error("Expected no backup when workflows directory does not exist")
	}
}

func TestBackupWorkflowsNoopWithEmptyDirectory(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	mkdirs(t, wfDir)

	backed, err := BackupWorkflows(dir)
	if err != nil {
		t.Fatalf("BackupWorkflows failed: %v", err)
	}
	if backed {
		t.Error("Expected no backup when workflows directory has no workflow files")
	}
}

func TestBackupWorkflowsErrorsWhenBackupExists(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	backupDir := filepath.Join(dir, ".github", "workflows.old")
	mkdirs(t, wfDir, backupDir)
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yml"), []byte("name: CI"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := BackupWorkflows(dir)
	if err == nil {
		t.Fatal("Expected error when backup directory already exists")
	}
	if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("Expected error about existing backup dir, got: %v", err)
	}
}

func TestBackupWorkflowsRenameError(t *testing.T) {
	tempDir := t.TempDir()
	ghDir := filepath.Join(tempDir, ".github")
	wfDir := filepath.Join(ghDir, "workflows")
	mkdirs(t, wfDir)
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte("name: ci"), 0644); err != nil {
		t.Fatal(err)
	}

	// A regular file at the backup path is not a directory, so the existence
	// guard lets it through and rename(2) of a directory onto it fails with
	// ENOTDIR for every uid, unlike a read-only .github, which root ignores.
	if err := os.WriteFile(filepath.Join(ghDir, "workflows.old"), []byte("not a directory"), 0644); err != nil {
		t.Fatal(err)
	}

	backed, err := BackupWorkflows(tempDir)
	if err == nil {
		t.Fatal("expected an error when the workflows directory cannot be renamed")
	}
	if backed {
		t.Error("BackupWorkflows reported a backup despite failing")
	}
	assertContains(t, err.Error(), "renaming")
}

func TestBackupWorkflowsAlreadyBackedUp(t *testing.T) {
	tempDir := t.TempDir()
	wfDir := filepath.Join(tempDir, ".github", "workflows")
	backupDir := filepath.Join(tempDir, ".github", "workflows.old")
	mkdirs(t, wfDir, backupDir)
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte("name: ci"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := BackupWorkflows(tempDir)
	if err == nil {
		t.Error("expected error when backup directory already exists")
	}
	assertContains(t, err.Error(), "already exists")
}

func TestBackupWorkflowsCreatesBackupDir(t *testing.T) {
	tempDir := t.TempDir()
	wfDir := filepath.Join(tempDir, ".github", "workflows")
	mkdirs(t, wfDir)
	if err := os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte("name: ci"), 0644); err != nil {
		t.Fatal(err)
	}

	backed, err := BackupWorkflows(tempDir)
	if err != nil {
		t.Fatalf("BackupWorkflows failed: %v", err)
	}
	if !backed {
		t.Error("expected backup to succeed")
	}
	backupDir := filepath.Join(tempDir, ".github", "workflows.old")
	assertFileExists(t, filepath.Join(backupDir, "ci.yaml"))
}

// ── BackupWorkflows additional tests ──────────────────────────────────────
func TestBackupWorkflowsIgnoresNonWorkflowFiles(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	mkdirs(t, wfDir)
	// Only non-workflow files (no .yml/.yaml)
	if err := os.WriteFile(filepath.Join(wfDir, "README.md"), []byte("readme"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wfDir, "notes.txt"), []byte("notes"), 0644); err != nil {
		t.Fatal(err)
	}

	backed, err := BackupWorkflows(dir)
	if err != nil {
		t.Fatalf("BackupWorkflows failed: %v", err)
	}
	if backed {
		t.Error("should not backup when no workflow files exist (only non-yaml files)")
	}
}

// ---------- ListWorkflowEntries tests ----------

func TestListWorkflowEntries(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	os.MkdirAll(wfDir, 0755)

	os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte(GolemKeepLine+"\nname: ci\n"), 0644)
	os.WriteFile(filepath.Join(wfDir, "custom.yml"), []byte("name: custom\n"), 0644)
	os.WriteFile(filepath.Join(wfDir, "build.yaml"), []byte("name: build\n"), 0644)

	entries := ListWorkflowEntries(dir)
	if len(entries) != 3 {
		t.Fatalf("Expected 3 entries, got %d", len(entries))
	}

	// Entries are sorted alphabetically.
	expected := []struct {
		name   string
		marker bool
	}{
		{"build.yaml", false},
		{"ci.yaml", true},
		{"custom.yml", false},
	}
	for i, e := range expected {
		if entries[i].Name != e.name {
			t.Errorf("Entry %d: expected name %q, got %q", i, e.name, entries[i].Name)
		}
		if entries[i].HasMarker != e.marker {
			t.Errorf("Entry %d (%s): expected HasMarker=%v, got %v", i, e.name, e.marker, entries[i].HasMarker)
		}
	}
}

func TestListWorkflowEntries_EmptyDir(t *testing.T) {
	dir := t.TempDir()
	entries := ListWorkflowEntries(dir)
	if len(entries) != 0 {
		t.Errorf("Expected 0 entries for missing dir, got %d", len(entries))
	}
}

// ---------- BackupUnmarkedWorkflows tests ----------

func TestBackupUnmarkedWorkflows_PreservesMarked(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	os.MkdirAll(wfDir, 0755)

	os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte(GolemKeepLine+"\nname: ci\n"), 0644)
	os.WriteFile(filepath.Join(wfDir, "build.yaml"), []byte("name: build\n"), 0644)

	count, err := BackupUnmarkedWorkflows(dir)
	if err != nil {
		t.Fatalf("BackupUnmarkedWorkflows error: %v", err)
	}
	if count != 1 {
		t.Errorf("Expected 1 file backed up, got %d", count)
	}

	// ci.yaml should still be in workflows/
	if !FileExists(filepath.Join(wfDir, "ci.yaml")) {
		t.Error("ci.yaml (marked) should be preserved")
	}

	// build.yaml should be in workflows.old/
	backupDir := filepath.Join(dir, ".github", "workflows.old")
	if !FileExists(filepath.Join(backupDir, "build.yaml")) {
		t.Error("build.yaml should be in workflows.old/")
	}
	if FileExists(filepath.Join(wfDir, "build.yaml")) {
		t.Error("build.yaml should not be in workflows/ anymore")
	}
}

func TestBackupUnmarkedWorkflows_AllMarked(t *testing.T) {
	dir := t.TempDir()
	wfDir := filepath.Join(dir, ".github", "workflows")
	os.MkdirAll(wfDir, 0755)

	os.WriteFile(filepath.Join(wfDir, "ci.yaml"), []byte(GolemKeepLine+"\nname: ci\n"), 0644)

	count, err := BackupUnmarkedWorkflows(dir)
	if err != nil {
		t.Fatalf("BackupUnmarkedWorkflows error: %v", err)
	}
	if count != 0 {
		t.Errorf("Expected 0 files backed up, got %d", count)
	}

	// No backup dir should be created.
	backupDir := filepath.Join(dir, ".github", "workflows.old")
	if DirExists(backupDir) {
		t.Error("No backup directory should be created when all files are marked")
	}
}

func TestBackupUnmarkedWorkflows_EmptyDir(t *testing.T) {
	dir := t.TempDir()
	count, err := BackupUnmarkedWorkflows(dir)
	if err != nil {
		t.Fatalf("BackupUnmarkedWorkflows error: %v", err)
	}
	if count != 0 {
		t.Errorf("Expected 0, got %d", count)
	}
}
