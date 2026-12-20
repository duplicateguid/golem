//go:build unix

package plugin

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestLoadDescribed_AFIFOInPlaceOfTheCacheDoesNotHang(t *testing.T) {
	skipWithoutShell(t)
	pluginDir, _ := installDescPlugin(t, true, answerDoc, mustJSON(t, descDoc()))
	s, path := openDescStore(t, pluginDir)
	binary := filepath.Join(s.VersionDir(descName, descVersion), descCommand)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("no FIFOs here: %v", err)
	}
	if loadedBy(t, s, binary) != nil {
		t.Error("a FIFO in place of the cache is read")
	}
}
