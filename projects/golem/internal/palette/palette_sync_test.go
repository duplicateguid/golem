package palette

import (
	"bytes"
	"os"
	"testing"
)

const pluginManagerCopy = "../../../golem-plugin-manager/palette_gen.go"

func TestPluginManagerCopyIsCurrent(t *testing.T) {
	got, err := os.ReadFile(pluginManagerCopy)
	if err != nil {
		t.Fatalf("reading the plugin manager's copy: %v", err)
	}
	if !bytes.Equal(got, Generate()) {
		t.Errorf("%s differs from palette.go; run `go -C projects/golem run ./internal/palette/gen`",
			pluginManagerCopy)
	}
}
