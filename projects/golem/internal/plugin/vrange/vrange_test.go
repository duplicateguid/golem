package vrange

import (
	"errors"
	"testing"
)

func TestRangeContains(t *testing.T) {
	cases := []struct {
		rng  string
		in   []string
		out  []string
		text string
	}{
		{rng: "^1.2.3", in: []string{"1.2.3", "1.9.0", "v1.2.4"}, out: []string{"1.2.2", "2.0.0", "2.0.0-rc.1"}},
		{rng: "^0.2.3", in: []string{"0.2.3", "0.2.9"}, out: []string{"0.3.0", "0.2.2"}},
		{rng: "^0.0.3", in: []string{"0.0.3"}, out: []string{"0.0.4", "0.0.2"}},
		{rng: "^1", in: []string{"1.0.0", "1.9.9"}, out: []string{"2.0.0", "0.9.9"}},
		{rng: "^0", in: []string{"0.0.1", "0.9.0"}, out: []string{"1.0.0"}},
		{rng: "^0.2", in: []string{"0.2.0", "0.2.5"}, out: []string{"0.3.0"}},
		{rng: "~1.2", in: []string{"1.2.0", "1.2.9"}, out: []string{"1.3.0", "1.1.9"}},
		{rng: "~1.2.3", in: []string{"1.2.3", "1.2.9"}, out: []string{"1.3.0", "1.2.2"}},
		{rng: "~1", in: []string{"1.0.0", "1.5.0"}, out: []string{"2.0.0"}},
		{rng: ">=0.4.0 <0.5.0", in: []string{"0.4.0", "0.4.9"}, out: []string{"0.5.0", "0.3.9"}, text: ">=0.4.0 <0.5.0"},
		{rng: "  >=0.4.0    <0.5.0 ", in: []string{"0.4.1"}, text: ">=0.4.0 <0.5.0"},
		{rng: ">1.0.0", in: []string{"1.0.1"}, out: []string{"1.0.0"}},
		{rng: "<=1.0.0", in: []string{"1.0.0", "0.1.0"}, out: []string{"1.0.1"}},
		{rng: "=1.0.0", in: []string{"1.0.0"}, out: []string{"1.0.1"}},
		{rng: "1.0.0", in: []string{"1.0.0", "1.0.0+build.1"}, out: []string{"1.0.1"}},
		{rng: "1.x", in: []string{"1.0.0", "1.9.0"}, out: []string{"2.0.0"}},
		{rng: "1.2.X", in: []string{"1.2.0", "1.2.7"}, out: []string{"1.3.0"}},
		{rng: "1.2.*", in: []string{"1.2.7"}, out: []string{"1.3.0"}},
		{rng: "*", in: []string{"0.0.1", "9.9.9"}},
		{rng: "^1.0.0 || ^3.0.0", in: []string{"1.5.0", "3.1.0"}, out: []string{"2.0.0"}},
		{rng: ">=1.0.0-alpha", in: []string{"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-beta", "1.0.0"}, out: []string{"0.9.0"}},
		{rng: "<1.0.0-alpha.beta", in: []string{"1.0.0-alpha.1", "1.0.0-alpha"}, out: []string{"1.0.0-beta"}},
		{rng: ">1.0.0-alpha.2", in: []string{"1.0.0-alpha.10", "1.0.0-alpha.a"}, out: []string{"1.0.0-alpha.1"}},
	}
	for _, tc := range cases {
		t.Run(tc.rng, func(t *testing.T) {
			r, err := Parse(tc.rng)
			if err != nil {
				t.Fatal(err)
			}
			assertMembers(t, r, tc.in, tc.out)
			if tc.text != "" && r.String() != tc.text {
				t.Errorf("String() = %q, want %q", r.String(), tc.text)
			}
		})
	}
}

func TestParseRangeRefuses(t *testing.T) {
	for _, s := range []string{"", "   ", "abc", "^", "^x", "~1.2.3.4", "1.2.3.4", "01.2.3", "1.2", ">=1.2", "||",
		"^1.0.0 ||", "1.x.x.x", "a.x", "1.2.3-", "1.2.3-01", "1.2.3-a..b", "1.2-rc.1", "1.2.3-a_b", "^1.2.3-"} {
		t.Run(s, func(t *testing.T) {
			if _, err := Parse(s); !errors.Is(err, ErrInvalidRange) {
				t.Errorf("Parse(%q) = %v, want ErrInvalidRange", s, err)
			}
		})
	}
}

func TestContainsRefusesAVersionThatIsNot(t *testing.T) {
	r, err := Parse("^1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"", "1.0", "x", "1.0.0-"} {
		if _, err := r.Contains(v); !errors.Is(err, ErrInvalidVersion) {
			t.Errorf("Contains(%q) = %v, want ErrInvalidVersion", v, err)
		}
	}
}

func TestFromMajor(t *testing.T) {
	r := FromMajor(1)
	if r.String() != ">=1.0.0-0 <2.0.0-0" {
		t.Errorf("FromMajor(1) = %q", r)
	}
	for v, want := range map[string]bool{"1.0.0": true, "1.9.0-rc.1": true, "2.0.0": false, "0.9.9": false} {
		if got, _ := r.Contains(v); got != want {
			t.Errorf("FromMajor(1) contains %s = %v, want %v", v, got, want)
		}
	}
	if got, _ := FromMajor(-3).Contains("0.1.0"); !got {
		t.Error("a negative major is read as 0")
	}
}

func TestRangeDisplay(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"major floor", ">=1.0.0-0 <2.0.0-0", ">=1.0.0 <2.0.0"},
		{"caret", "^1.2.3", "^1.2.3"},
		{"upper bound only", ">=1.2.3 <2.0.0-0", ">=1.2.3 <2.0.0"},
		{"or sets", ">=1.0.0-0 <2.0.0-0 || >=3.0.0-0", ">=1.0.0 <2.0.0 || >=3.0.0"},
		{"real prerelease", ">=1.0.0-rc.1", ">=1.0.0-rc.1"},
		{"prerelease starting with zero", ">=1.0.0-0.3", ">=1.0.0-0.3"},
		{"prerelease -01", ">=1.0.0-0a", ">=1.0.0-0a"},
		{"no floor", ">=1.4.0 <2.0.0", ">=1.4.0 <2.0.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := Parse(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if got := r.Display(); got != tt.want {
				t.Errorf("Display() = %q, want %q", got, tt.want)
			}
		})
	}
	if got := FromMajor(1).Display(); got != ">=1.0.0 <2.0.0" {
		t.Errorf("FromMajor(1).Display() = %q", got)
	}
}

func TestIntersect(t *testing.T) {
	cases := []struct {
		a, b  string
		empty bool
		in    []string
		out   []string
	}{
		{a: "^1.0.0", b: "~1.2", in: []string{"1.2.5"}, out: []string{"1.3.0", "1.1.0"}},
		{a: "^1.0.0", b: "^2.0.0", empty: true},
		{a: ">=1.0.0", b: "<=1.0.0", in: []string{"1.0.0"}},
		{a: ">1.0.0", b: "<1.0.0", empty: true},
		{a: ">1.0.0", b: "<=1.0.0", empty: true},
		{a: "*", b: "^1.0.0", in: []string{"1.4.0"}, out: []string{"2.0.0"}},
		{a: "^1.0.0 || ^3.0.0", b: "^3.1.0", in: []string{"3.2.0"}, out: []string{"1.5.0"}},
		{a: "=1.0.0", b: "=1.0.1", empty: true},
	}
	for _, tc := range cases {
		t.Run(tc.a+" & "+tc.b, func(t *testing.T) {
			a, errA := Parse(tc.a)
			b, errB := Parse(tc.b)
			if errA != nil || errB != nil {
				t.Fatal(errA, errB)
			}
			r, ok := Intersect(a, b)
			if ok == tc.empty {
				t.Fatalf("Intersect ok = %v, want %v (%s)", ok, !tc.empty, r)
			}
			assertMembers(t, r, tc.in, tc.out)
		})
	}
}

// assertMembers checks that r holds every version of in and none of out.
func assertMembers(t *testing.T, r Range, in, out []string) {
	t.Helper()
	for _, v := range in {
		if ok, err := r.Contains(v); err != nil || !ok {
			t.Errorf("%s should contain %s (err %v)", r, v, err)
		}
	}
	for _, v := range out {
		if ok, err := r.Contains(v); err != nil || ok {
			t.Errorf("%s should not contain %s (err %v)", r, v, err)
		}
	}
}

func TestCheckVersionAndCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
		err  bool
	}{
		{a: "1.0.0", b: "1.0.0", want: 0},
		{a: "v1.2.0", b: "1.10.0", want: -1},
		{a: "2.0.0", b: "2.0.0-rc.1", want: 1},
		{a: "1.0.0+b.1", b: "1.0.0", want: 0},
		{a: "1.0", b: "1.0.0", err: true},
		{a: "1.0.0", b: "x", err: true},
	}
	for _, tc := range cases {
		t.Run(tc.a+" vs "+tc.b, func(t *testing.T) {
			got, err := Compare(tc.a, tc.b)
			if (err != nil) != tc.err {
				t.Fatalf("Compare err = %v, want error %v", err, tc.err)
			}
			if err == nil && sign(got) != tc.want {
				t.Errorf("Compare = %d, want sign %d", got, tc.want)
			}
			if wantErr := tc.err && CheckVersion(tc.a) == nil && CheckVersion(tc.b) == nil; wantErr {
				t.Error("CheckVersion accepted both versions of a failing comparison")
			}
		})
	}
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	default:
		return 0
	}
}

func TestIsZero(t *testing.T) {
	if !(Range{}).IsZero() {
		t.Error("the zero Range is not zero")
	}
	if FromMajor(1).IsZero() {
		t.Error("FromMajor(1) is zero")
	}
}

func TestIntersectText(t *testing.T) {
	a, _ := Parse("*")
	b, _ := Parse("*")
	r, ok := Intersect(a, b)
	if !ok || r.String() != "*" {
		t.Errorf("* & * = %q, %v", r, ok)
	}
}
