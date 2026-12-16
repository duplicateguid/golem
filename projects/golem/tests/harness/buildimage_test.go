package harness

import (
	"os"
	"strings"
	"testing"
)

// TestBuildImageGate pins the fail-closed contract: the e2e suite proceeds as soon as
// one build image is present, fails closed when none is (so a run that asserted
// nothing cannot masquerade as a passing one), and honours an explicit opt-in
// for an intentionally empty local run.
//
// Each state is required to be distinguishable, in the spirit of the GOLEM_BIN
// contract next door: "all present", "one present", "none present" and "none
// present but opted in" are four different situations, and collapsing any two
// would let the vacuous-pass defect back in unnoticed.
func TestBuildImageGate(t *testing.T) {
	t.Parallel()

	present := BuildImage{Label: "python", Ref: "reg/python:1", MissingReason: ""}
	absentPy := BuildImage{Label: "python", Ref: "reg/python:1", MissingReason: "not present locally"}
	absentPnpm := BuildImage{Label: "pnpm", Ref: "reg/pnpm:1", MissingReason: "not present locally"}

	tests := []struct {
		name         string
		images       []BuildImage
		allowNoImage bool
		wantErr      bool
		wantMsg      []string
	}{
		{
			name:    "at least one image present proceeds",
			images:  []BuildImage{present, absentPnpm},
			wantErr: false,
		},
		{
			name:    "all images present proceeds",
			images:  []BuildImage{present, {Label: "pnpm", Ref: "reg/pnpm:1"}},
			wantErr: false,
		},
		{
			name:    "no image present fails closed and names each image",
			images:  []BuildImage{absentPy, absentPnpm},
			wantErr: true,
			wantMsg: []string{
				"refusing to report success",
				`python image "reg/python:1"`,
				`pnpm image "reg/pnpm:1"`,
				EnvAllowNoImage,
			},
		},
		{
			name:         "no image present but opted in proceeds",
			images:       []BuildImage{absentPy, absentPnpm},
			allowNoImage: true,
			wantErr:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := BuildImageGate(tt.images, tt.allowNoImage)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("BuildImageGate(%v, %v) = nil, want error", tt.images, tt.allowNoImage)
				}
				for _, want := range tt.wantMsg {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error = %q, want it to contain %q", err.Error(), want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("BuildImageGate(%v, %v) = %v, want nil", tt.images, tt.allowNoImage, err)
			}
		})
	}
}

// TestAllowNoImage pins which environment values count as opting in. Only an
// explicit truthy value may re-open the permissive path; an empty, "0" or
// "false" value must keep the fail-closed default so a stray export cannot
// silently disable the guard.
func TestAllowNoImage(t *testing.T) {
	tests := []struct {
		value string
		set   bool
		want  bool
	}{
		{set: false, want: false},
		{value: "", set: true, want: false},
		{value: "0", set: true, want: false},
		{value: "false", set: true, want: false},
		{value: "no", set: true, want: false},
		{value: "1", set: true, want: true},
		{value: "true", set: true, want: true},
		{value: "TRUE", set: true, want: true},
		{value: "yes", set: true, want: true},
		{value: " on ", set: true, want: true},
	}

	for _, tt := range tests {
		name := "unset"
		if tt.set {
			name = "value=" + tt.value
		}
		t.Run(name, func(t *testing.T) {
			if tt.set {
				t.Setenv(EnvAllowNoImage, tt.value)
			} else {
				// t.Setenv cannot unset, so clear it directly; the test does not
				// run in parallel, and the process env is restored by the go test
				// harness between packages.
				_ = os.Unsetenv(EnvAllowNoImage)
			}
			if got := AllowNoImage(); got != tt.want {
				t.Errorf("AllowNoImage() with %q(set=%v) = %v, want %v", tt.value, tt.set, got, tt.want)
			}
		})
	}
}
