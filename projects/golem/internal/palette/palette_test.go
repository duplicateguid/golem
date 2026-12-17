package palette

import (
	"image/color"
	"math"
	"testing"
)

// minContrast is WCAG 2.x's floor for text.
const minContrast = 4.5

func channel(v uint32) float64 {
	c := float64(v) / 0xffff
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func contrast(a, b color.Color) float64 {
	lum := func(c color.Color) float64 {
		r, g, bl, _ := c.RGBA()
		return 0.2126*channel(r) + 0.7152*channel(g) + 0.0722*channel(bl)
	}
	hi, lo := math.Max(lum(a), lum(b)), math.Min(lum(a), lum(b))
	return (hi + 0.05) / (lo + 0.05)
}

func TestEveryRoleHasAValue(t *testing.T) {
	for r := Brand; r <= Tint; r++ {
		if v := Roles[r]; v.Dark == "" || v.Light == "" {
			t.Errorf("role %d has no value", r)
		}
	}
}

// Text in any role must be readable on the surface and on the selection tint,
// and pill text on a pill of the role.
func TestContrast(t *testing.T) {
	for _, isDark := range []bool{true, false} {
		for r := Brand; r < Surface; r++ {
			checkReadable(t, r, isDark)
		}
	}
}

func checkReadable(t *testing.T, r Role, isDark bool) {
	t.Helper()
	for _, bg := range []Role{Surface, Tint} {
		if got := contrast(r.Color(isDark), bg.Color(isDark)); got < minContrast {
			t.Errorf("role %d on %d (dark=%v): contrast %.2f", r, bg, isDark, got)
		}
	}
	if got := contrast(PillText(isDark), r.Color(isDark)); r < Text && got < minContrast {
		t.Errorf("pill text on role %d (dark=%v): contrast %.2f", r, isDark, got)
	}
}
