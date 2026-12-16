package semver

import "testing"

func TestCompare(t *testing.T) {
	cases := []struct {
		a, b    string
		want    int
		wantErr bool
	}{
		{a: "v1.2.3", b: "1.2.3", want: 0},
		{a: "jq-1.7.1", b: "1.7", want: 1},
		{a: "1.7", b: "1.7.0", want: 0},
		{a: "1.10.0", b: "1.9.9", want: 1},
		{a: "2.0.0-rc.1", b: "2.0.0", want: -1},
		{a: "2.0.0-rc.2", b: "2.0.0-rc.10", want: -1},
		{a: "2.0.0-alpha", b: "2.0.0-1", want: 1},
		{a: "2.0.0-rc", b: "2.0.0-rc.1", want: -1},
		{a: "1.2.3+build.5", b: "1.2.3", want: 0},
		{a: "1", b: "1.0.0", wantErr: true},
		{a: "1.02.0", b: "1.0.0", wantErr: true},
		{a: "1.0.0", b: "latest", wantErr: true},
		{a: "1.0.0-", b: "1.0.0", wantErr: true},
		{a: "1.2.3-01", b: "1.0.0", wantErr: true},
		{a: "1.2.3-a..b", b: "1.0.0", wantErr: true},
		{a: "1.2.3-é", b: "1.0.0", wantErr: true},
		{a: "1.2.3-0.rc-1", b: "1.2.3", want: -1},
	}
	for _, tc := range cases {
		t.Run(tc.a+"_vs_"+tc.b, func(t *testing.T) {
			got, err := Compare(tc.a, tc.b)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Compare err = %v, wantErr %v", err, tc.wantErr)
			}
			if !tc.wantErr && got != tc.want {
				t.Fatalf("Compare(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestInRange(t *testing.T) {
	cases := []struct {
		v, minimum, below string
		want              bool
		wantErr           bool
	}{
		{v: "v1.0.0", minimum: "1.0.0", below: "2.0.0", want: true},
		{v: "1.9.9", minimum: "1.0.0", below: "2.0.0", want: true},
		{v: "0.9.0", minimum: "1.0.0", below: "2.0.0", want: false},
		{v: "2.0.0", minimum: "1.0.0", below: "2.0.0", want: false},
		{v: "2.0.0-rc.1", minimum: "1.0.0", below: "2.0.0", want: false},
		{v: "1.5.0-rc.1", minimum: "1.0.0", below: "2.0.0", want: true},
		{v: "jq-1.7.1", minimum: "1.7.1", below: "2.0.0", want: true},
		{v: "x", minimum: "1.0.0", below: "2.0.0", wantErr: true},
		{v: "1.0.0", minimum: "x", below: "2.0.0", wantErr: true},
		{v: "1.0.0", minimum: "1.0.0", below: "x", wantErr: true},
		{v: "29.0.0", minimum: "27.4.1", below: "", want: true},
		{v: "27.4.1", minimum: "27.4.1", below: " ", want: true},
		{v: "27.4.0", minimum: "27.4.1", below: "", want: false},
		{v: "x", minimum: "1.0.0", below: "", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.v+"_in_"+tc.minimum+"_"+tc.below, func(t *testing.T) {
			got, err := InRange(tc.v, tc.minimum, tc.below)
			if (err != nil) != tc.wantErr {
				t.Fatalf("InRange err = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Fatalf("InRange(%q, %q, %q) = %v, want %v", tc.v, tc.minimum, tc.below, got, tc.want)
			}
		})
	}
}
