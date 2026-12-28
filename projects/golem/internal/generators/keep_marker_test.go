package generators

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ---------- HasKeepMarker tests ----------

func TestHasKeepMarker_Present(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yaml")
	_ = os.WriteFile(path, []byte(GolemKeepLine+"\nname: ci\n"), 0644)

	if !HasKeepMarker(path) {
		t.Error("Expected HasKeepMarker to return true")
	}
}

func TestHasKeepMarker_Absent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yaml")
	os.WriteFile(path, []byte("name: ci\non:\n  push:\n"), 0644)

	if HasKeepMarker(path) {
		t.Error("Expected HasKeepMarker to return false")
	}
}

func TestHasKeepMarker_NotFirstLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yaml")
	os.WriteFile(path, []byte("# some comment\n# another\n# golem:keep\nname: ci\n"), 0644)

	if !HasKeepMarker(path) {
		t.Error("Expected HasKeepMarker to detect marker within first 5 lines")
	}
}

func TestHasKeepMarker_BeyondFirstFiveLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yaml")
	os.WriteFile(path, []byte("line1\nline2\nline3\nline4\nline5\n# golem:keep\n"), 0644)

	if HasKeepMarker(path) {
		t.Error("Expected HasKeepMarker to return false when marker is on line 6")
	}
}

func TestHasKeepMarker_EmptyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yaml")
	os.WriteFile(path, []byte(""), 0644)

	if HasKeepMarker(path) {
		t.Error("Expected HasKeepMarker to return false for empty file")
	}
}

func TestHasKeepMarker_MissingFile(t *testing.T) {
	if HasKeepMarker("/nonexistent/path/ci.yaml") {
		t.Error("Expected HasKeepMarker to return false for missing file")
	}
}

func TestHasKeepMarker_YmlExtension(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yml")
	_ = os.WriteFile(path, []byte(GolemKeepLine+"\nname: ci\n"), 0644)

	if !HasKeepMarker(path) {
		t.Error("Expected HasKeepMarker to work with .yml extension")
	}
}

// ---------- AddKeepMarker tests ----------

func TestAddKeepMarker_AddsToUnmarkedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yaml")
	os.WriteFile(path, []byte("name: ci\non:\n  push:\n"), 0644)

	added, err := AddKeepMarker(path)
	if err != nil {
		t.Fatalf("AddKeepMarker error: %v", err)
	}
	if !added {
		t.Error("Expected AddKeepMarker to return true")
	}

	data, _ := os.ReadFile(path)
	if !strings.HasPrefix(string(data), GolemKeepLine) {
		t.Errorf("Expected file to start with marker, got: %s", string(data[:60]))
	}
	if !strings.Contains(string(data), "name: ci") {
		t.Error("Expected original content to be preserved")
	}
}

func TestAddKeepMarker_SkipsAlreadyMarked(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ci.yaml")
	content := GolemKeepLine + "\nname: ci\n"
	os.WriteFile(path, []byte(content), 0644)

	added, err := AddKeepMarker(path)
	if err != nil {
		t.Fatalf("AddKeepMarker error: %v", err)
	}
	if added {
		t.Error("Expected AddKeepMarker to return false for already-marked file")
	}

	data, _ := os.ReadFile(path)
	if string(data) != content {
		t.Error("File content should not have changed")
	}
}

// ---------- WriteFileSkipKept tests ----------

func TestWriteFileSkipKept_WritesNewFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "new.yaml")
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	err := WriteFileSkipKept(path, "name: test\n")
	if err != nil {
		t.Fatalf("WriteFileSkipKept error: %v", err)
	}
	if !FileExists(path) {
		t.Error("Expected file to be created")
	}
}

func TestWriteFileSkipKept_SkipsMarkedFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kept.yaml")
	originalContent := GolemKeepLine + "\nname: original\n"
	os.WriteFile(path, []byte(originalContent), 0644)
	AutoOverwrite = true
	defer func() { AutoOverwrite = false }()

	err := WriteFileSkipKept(path, "name: replacement\n")
	if err != nil {
		t.Fatalf("WriteFileSkipKept error: %v", err)
	}

	data, _ := os.ReadFile(path)
	if string(data) != originalContent {
		t.Error("Expected marked file to be preserved")
	}
}
