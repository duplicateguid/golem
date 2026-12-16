package chartprofile

import (
	"reflect"
	"testing"
)

// TestCancelledNulls covers the acceptance cases: a null in one layer is
// reported only when a later layer sets that key, or something beneath it, to
// a non-null value.
func TestCancelledNulls(t *testing.T) {
	defaultFile := slashPath(RootDir, testCluster, DefaultProfile, FileName(testChart))
	profileFile := slashPath(RootDir, testCluster, testProfile, FileName(testChart))

	tests := []struct {
		name   string
		layers []mergeFixture
		want   []CancelledNull
	}{
		{
			name: "null then untouched: the deletion happens",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "adcsIssuer: null\n"},
				{profile: testProfile, content: "pkiMode: selfsigned\n"},
			},
		},
		{
			name: "null then the same key set to a scalar: replaced, nothing restored",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "adcsIssuer: null\n"},
				{profile: testProfile, content: "adcsIssuer: enabled\n"},
			},
			want: []CancelledNull{{Path: "adcsIssuer", NullFile: defaultFile, OverrideFile: profileFile}},
		},
		{
			name: "null then the same key set to a list: replaced, nothing restored",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "adcsIssuer: null\n"},
				{profile: testProfile, content: "adcsIssuer:\n  - a\n"},
			},
			want: []CancelledNull{{Path: "adcsIssuer", NullFile: defaultFile, OverrideFile: profileFile}},
		},
		{
			name: "null then a descendant set",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "adcsIssuer: null\n"},
				{profile: testProfile, content: "adcsIssuer:\n  url: https://profile-ca\n"},
			},
			want: []CancelledNull{{Path: "adcsIssuer", NullFile: defaultFile, OverrideFile: profileFile, RestoresDefaults: true}},
		},
		{
			name: "null then a map holding only nulls still replaces it",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "adcsIssuer: null\n"},
				{profile: testProfile, content: "adcsIssuer:\n  url: null\n"},
			},
			want: []CancelledNull{{Path: "adcsIssuer", NullFile: defaultFile, OverrideFile: profileFile, RestoresDefaults: true}},
		},
		{
			name: "nested null then a deeper descendant set",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "adcsIssuer:\n  adcs: null\n"},
				{profile: testProfile, content: "adcsIssuer:\n  adcs:\n    url: https://ca\n"},
			},
			want: []CancelledNull{{Path: "adcsIssuer.adcs", NullFile: defaultFile, OverrideFile: profileFile, RestoresDefaults: true}},
		},
		{
			name: "null then only an ancestor's sibling set: the deletion survives the merge",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "adcsIssuer:\n  adcs: null\n"},
				{profile: testProfile, content: "adcsIssuer:\n  url: https://ca\n"},
			},
		},
		{
			name: "null then the ancestor replaced by a scalar: nothing is restored beneath it",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "adcsIssuer:\n  adcs: null\n"},
				{profile: testProfile, content: "adcsIssuer: disabled\n"},
			},
		},
		{
			name: "null then nulled again",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "adcsIssuer: null\n"},
				{profile: testProfile, content: "adcsIssuer: null\n"},
			},
		},
		{
			name: "null in the profile with the default untouched",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "pkiMode: adcs\nadcsIssuer:\n  url: https://ca\n"},
				{profile: testProfile, content: "adcsIssuer: null\n"},
			},
		},
		{
			name: "several cancelled nulls report in key order",
			layers: []mergeFixture{
				{profile: DefaultProfile, content: "zeta: null\nalpha: null\n"},
				{profile: testProfile, content: "alpha:\n  x: 1\nzeta:\n  y: 2\n"},
			},
			want: []CancelledNull{
				{Path: "alpha", NullFile: defaultFile, OverrideFile: profileFile, RestoresDefaults: true},
				{Path: "zeta", NullFile: defaultFile, OverrideFile: profileFile, RestoresDefaults: true},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, files := seedLayers(t, tt.layers)
			got, err := CancelledNulls(root, files)
			if err != nil {
				t.Fatalf("CancelledNulls() error = %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("CancelledNulls() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestCancelledNullsSurfacesUnreadableLayers asserts a layer that cannot be
// parsed is an error, not an empty report.
func TestCancelledNullsSurfacesUnreadableLayers(t *testing.T) {
	root, files := seedLayers(t, []mergeFixture{{profile: DefaultProfile, content: "- not\n- a mapping\n"}})
	if _, err := CancelledNulls(root, files); err == nil {
		t.Fatal("CancelledNulls() error = nil, want the non-mapping layer rejected")
	}
}

// TestCancellingLayerLastTouchDecides covers more than two layers: only the
// last layer to touch the path decides whether the deletion survives.
func TestCancellingLayerLastTouchDecides(t *testing.T) {
	null := map[string]any{"k": nil}
	set := map[string]any{"k": map[string]any{"x": 1}}
	other := map[string]any{"other": 1}

	tests := []struct {
		name   string
		layers []map[string]any
		want   int
	}{
		{name: "set then nulled again", layers: []map[string]any{null, set, null}, want: -1},
		{name: "nulled again then set", layers: []map[string]any{null, null, set}, want: 2},
		{name: "set then untouched", layers: []map[string]any{null, set, other}, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cancellingLayer(tt.layers, 0, []string{"k"}); got != tt.want {
				t.Errorf("cancellingLayer() = %d, want %d", got, tt.want)
			}
		})
	}
}
