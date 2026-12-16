package chartprofile

import (
	"strings"
	"testing"
)

// mergeFixture is one override layer written to disk for a merge test.
type mergeFixture struct {
	profile string
	content string
}

// seedLayers writes the given layers for testChart under a fresh temp root and
// resolves them, returning the root and the ordered resolved files.
func seedLayers(t *testing.T, layers []mergeFixture) (string, []File) {
	t.Helper()
	root := t.TempDir()
	profile := DefaultProfile
	for _, l := range layers {
		writeOverride(t, root, testCluster, l.profile, testChart, l.content)
		if l.profile != DefaultProfile {
			profile = l.profile
		}
	}
	files, err := Resolve(root, testCluster, profile, testChart)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	return root, files
}

func TestMergeAndRenderValues(t *testing.T) {
	tests := []struct {
		name   string
		layers []mergeFixture
		want   string
	}{
		{
			name:   "no layers renders empty",
			layers: nil,
			want:   "",
		},
		{
			name:   "single layer round-trips",
			layers: []mergeFixture{{profile: DefaultProfile, content: "replicas: 2\nname: pki\n"}},
			want:   "name: pki\nreplicas: 2\n",
		},
		{
			name: "scalar in the profile layer wins",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "pkiMode: adcs\n"},
				{profile: testProfile, content: "pkiMode: selfsigned\n"},
			},
			want: "pkiMode: selfsigned\n",
		},
		{
			name: "disjoint keys are unioned",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "a: 1\n"},
				{profile: testProfile, content: "b: 2\n"},
			},
			want: "a: 1\nb: 2\n",
		},
		{
			name: "nested maps deep-merge",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "adcsIssuer:\n  url: https://ca\n  template: WebServer\n"},
				{profile: testProfile, content: "adcsIssuer:\n  template: Custom\n"},
			},
			want: "adcsIssuer:\n  template: Custom\n  url: https://ca\n",
		},
		{
			name: "lists are replaced not appended",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "hosts:\n  - a\n  - b\n  - c\n"},
				{profile: testProfile, content: "hosts:\n  - z\n"},
			},
			want: "hosts:\n  - z\n",
		},
		{
			name: "explicit null is preserved as a visible deletion",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "pkiMode: adcs\nadcsIssuer:\n  url: https://ca\n"},
				{profile: testProfile, content: "pkiMode: selfsigned\nadcsIssuer: null\n"},
			},
			want: "adcsIssuer: null\npkiMode: selfsigned\n",
		},
		{
			name: "map replaces a scalar",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "issuer: plain\n"},
				{profile: testProfile, content: "issuer:\n  kind: ClusterIssuer\n"},
			},
			want: "issuer:\n  kind: ClusterIssuer\n",
		},
		{
			name: "scalar replaces a map",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "issuer:\n  kind: ClusterIssuer\n"},
				{profile: testProfile, content: "issuer: plain\n"},
			},
			want: "issuer: plain\n",
		},
		{
			name: "comment-only layer contributes nothing",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "a: 1\n"},
				{profile: testProfile, content: "# nothing to override yet\n"},
			},
			want: "a: 1\n",
		},
		{
			name: "empty layer contributes nothing",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "a: 1\n"},
				{profile: testProfile, content: ""},
			},
			want: "a: 1\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, files := seedLayers(t, tt.layers)

			merged, err := Merge(root, files)
			if err != nil {
				t.Fatalf("Merge() error = %v", err)
			}
			got, err := RenderValues(merged)
			if err != nil {
				t.Fatalf("RenderValues() error = %v", err)
			}
			if got != tt.want {
				t.Errorf("merged values =\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}

// TestMerge_LayerOrderIsTheContract fails if the layers are ever applied in the
// reverse order: the profile layer must win over the default layer for every
// kind of value, and reversing the sequence flips every assertion below.
func TestMerge_LayerOrderIsTheContract(t *testing.T) {
	root, files := seedLayers(t, []mergeFixture{
		{profile: DefaultProfile, content: "winner: default\nnested:\n  who: default\nlist:\n  - default\n"},
		{profile: testProfile, content: "winner: profile\nnested:\n  who: profile\nlist:\n  - profile\n"},
	})

	if len(files) != 2 || files[0].Layer != LayerDefault || files[1].Layer != LayerProfile {
		t.Fatalf("Resolve() must return default then profile, got %+v", files)
	}

	merged, err := Merge(root, files)
	if err != nil {
		t.Fatalf("Merge() error = %v", err)
	}
	got, err := RenderValues(merged)
	if err != nil {
		t.Fatalf("RenderValues() error = %v", err)
	}

	const want = "list:\n  - profile\nnested:\n  who: profile\nwinner: profile\n"
	if got != want {
		t.Errorf("merged values =\n%q\nwant\n%q\n(the profile layer must be applied after the default layer)", got, want)
	}

	// Reversing the sequence must produce the opposite result — proof the
	// assertion above is sensitive to order rather than to content alone.
	reversed, err := Merge(root, []File{files[1], files[0]})
	if err != nil {
		t.Fatalf("Merge(reversed) error = %v", err)
	}
	if reversed["winner"] != "default" {
		t.Errorf("reversed merge winner = %v, want \"default\"; the merge is not order-sensitive", reversed["winner"])
	}
}

func TestMerge_Errors(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantSub string
	}{
		{name: "malformed yaml", content: "a: [1, 2\n", wantSub: "parsing override file"},
		{name: "sequence at document root", content: "- a\n- b\n", wantSub: "must contain a YAML mapping"},
		{name: "scalar at document root", content: "just-a-string\n", wantSub: "must contain a YAML mapping"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, files := seedLayers(t, []mergeFixture{{profile: DefaultProfile, content: tt.content}})

			got, err := Merge(root, files)
			if err == nil {
				t.Fatalf("Merge() error = nil, want error containing %q (got %+v)", tt.wantSub, got)
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("Merge() error = %q, want it to contain %q", err.Error(), tt.wantSub)
			}
		})
	}
}

func TestMerge_MissingFileIsAnError(t *testing.T) {
	root := t.TempDir()
	files := []File{{
		Layer:   LayerDefault,
		Profile: DefaultProfile,
		Path:    slashPath(RootDir, testCluster, DefaultProfile, FileName(testChart)),
	}}

	got, err := Merge(root, files)
	if err == nil {
		t.Fatalf("Merge() error = nil, want a read error (got %+v)", got)
	}
	if !strings.Contains(err.Error(), "reading override file") {
		t.Errorf("Merge() error = %q, want it to mention the unreadable file", err.Error())
	}
}

// TestMerge_DoesNotWrite asserts merging is read-only.
func TestMerge_DoesNotWrite(t *testing.T) {
	root, files := seedLayers(t, []mergeFixture{
		{profile: DefaultProfile, content: "a: 1\n"},
		{profile: testProfile, content: "a: 2\n"},
	})

	before := snapshotTree(t, root)
	if _, err := Merge(root, files); err != nil {
		t.Fatalf("Merge() error = %v", err)
	}
	if after := snapshotTree(t, root); after != before {
		t.Errorf("Merge() modified the tree:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}
