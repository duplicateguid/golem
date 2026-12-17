package descriptor

import (
	"reflect"
	"strings"
	"testing"
)

const golemRange = ">=1.0.0 <2.0.0"

func rootRepo() *Repo {
	return &Repo{APIVersion: apiVersion, Kind: kind, Plugins: []Plugin{
		{Name: clusterName, Path: clusterPath, ShortDescription: clusterDescription},
		{Name: "tools", Path: "projects/golem-tools"},
		{Name: "report", Path: "projects/golem-report", Version: "stale", Platforms: []string{"plan9/386"}},
	}}
}

func fragment(name, version string, platforms ...string) *Repo {
	return &Repo{Plugins: []Plugin{{
		Name: name, Path: "elsewhere", Version: version, GolemVersion: golemRange, Platforms: platforms,
	}}}
}

func TestMerge(t *testing.T) {
	root := rootRepo()
	first := fragment("report", "2.0.0", "linux/arm64", "linux/amd64")

	got, err := Merge(root,
		first,
		fragment(clusterName, "1.3.0", "linux/amd64"),
		fragment("report", "2.0.0", "linux/amd64", "darwin/amd64"),
	)

	if err != nil {
		t.Fatalf("Merge() error = %v", err)
	}
	want := &Repo{APIVersion: apiVersion, Kind: kind, Plugins: []Plugin{
		{
			Name: clusterName, Path: clusterPath, ShortDescription: clusterDescription,
			Version: "1.3.0", GolemVersion: golemRange, Platforms: []string{"linux/amd64"},
		},
		{
			Name: "report", Path: "projects/golem-report",
			Version: "2.0.0", GolemVersion: golemRange,
			Platforms: []string{"darwin/amd64", "linux/amd64", "linux/arm64"},
		},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Merge() = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(root, rootRepo()) {
		t.Errorf("Merge() changed the root: %+v", root)
	}
	if want := []string{"linux/arm64", "linux/amd64"}; !reflect.DeepEqual(first.Plugins[0].Platforms, want) {
		t.Errorf("Merge() changed a fragment: %v", first.Plugins[0].Platforms)
	}
}

func TestMergeWithoutFragmentsDropsEverything(t *testing.T) {
	got, err := Merge(rootRepo())
	if err != nil {
		t.Fatalf("Merge() error = %v", err)
	}
	if len(got.Plugins) != 0 {
		t.Errorf("Merge() kept %+v", got.Plugins)
	}
}

func TestMergeRefuses(t *testing.T) {
	otherRange := fragment(clusterName, "1.0.0")
	otherRange.Plugins[0].GolemVersion = ">=2.0.0"
	cases := map[string]struct {
		root      *Repo
		fragments []*Repo
		want      string
	}{
		"no root":  {nil, nil, "no root descriptor"},
		"unlisted": {rootRepo(), []*Repo{fragment("other", "1.0.0")}, "does not list it"},
		"no version": {
			rootRepo(), []*Repo{fragment(clusterName, "")}, "has no version"},
		"two versions": {
			rootRepo(), []*Repo{fragment(clusterName, "1.0.0"), fragment(clusterName, "1.0.1")},
			"two versions, 1.0.0 and 1.0.1"},
		"two ranges": {
			rootRepo(), []*Repo{fragment(clusterName, "1.0.0"), otherRange}, "two golemVersion ranges"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := Merge(tc.root, tc.fragments...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Merge() = %+v, %v; want an error containing %q", got, err, tc.want)
			}
		})
	}
}
