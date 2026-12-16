package plugin

import "testing"

func discoveredWithMajor(name string, golemMajor int) *DiscoveredPlugin {
	return &DiscoveredPlugin{Manifest: &PluginManifest{Name: name, GolemMajor: golemMajor}}
}

func TestGolemMajorMismatches(t *testing.T) {
	tests := []struct {
		name       string
		discovered []*DiscoveredPlugin
		cliMajor   int
		want       []GolemMajorMismatch
	}{
		{
			name:       "all match yields none",
			discovered: []*DiscoveredPlugin{discoveredWithMajor("a", 5), discoveredWithMajor("b", 5)},
			cliMajor:   5,
			want:       nil,
		},
		{
			name:       "mismatch reported preserving order",
			discovered: []*DiscoveredPlugin{discoveredWithMajor("a", 5), discoveredWithMajor("b", 4), discoveredWithMajor("c", 6)},
			cliMajor:   5,
			want: []GolemMajorMismatch{
				{Name: "b", PluginMajor: 4, CLIMajor: 5},
				{Name: "c", PluginMajor: 6, CLIMajor: 5},
			},
		},
		{
			name:       "zero cli major disables comparison",
			discovered: []*DiscoveredPlugin{discoveredWithMajor("a", 4)},
			cliMajor:   0,
			want:       nil,
		},
		{
			name: "nil manifest and non-positive major skipped",
			discovered: []*DiscoveredPlugin{
				nil,
				{Manifest: nil},
				discoveredWithMajor("zero", 0),
				discoveredWithMajor("mismatch", 4),
			},
			cliMajor: 5,
			want:     []GolemMajorMismatch{{Name: "mismatch", PluginMajor: 4, CLIMajor: 5}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := GolemMajorMismatches(tt.discovered, tt.cliMajor)
			if len(got) != len(tt.want) {
				t.Fatalf("GolemMajorMismatches() = %+v, want %+v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("mismatch[%d] = %+v, want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}
