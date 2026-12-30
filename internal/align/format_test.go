package align_test

import (
	"testing"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
)

// Whole minutes are what a person reads, so the rounding to them has to carry
// into the degrees — "0°60′" is not an angle anybody has seen on a printout —
// and a value that rounds to nothing has no sign.
func TestDegMinRoundsWhole(t *testing.T) {
	for _, c := range []struct {
		deg  float64
		want string
		size string
	}{
		{0.995, "+1°00′", "1°00′"},
		{-0.995, "−1°00′", "1°00′"},
		{0.9999, "+1°00′", "1°00′"},
		{1.9917, "+2°00′", "2°00′"},
		{0.99, "+0°59′", "0°59′"},
		{-0.5, "−0°30′", "0°30′"},
		{-0.004, "+0°00′", "0°00′"},
		{0, "+0°00′", "0°00′"},
	} {
		a := align.Deg(c.deg)
		if got := a.FormatDegMin(); got != c.want {
			t.Errorf("FormatDegMin(%v) = %q, want %q", c.deg, got, c.want)
		}
		if got := a.FormatMagnitude(); got != c.size {
			t.Errorf("FormatMagnitude(%v) = %q, want %q", c.deg, got, c.size)
		}
	}
	if got := align.Deg(-0.001).FormatDeg(); got != "+0.00°" {
		t.Errorf("FormatDeg(-0.001) = %q, want +0.00°", got)
	}
}

// The verdict has to agree with the figures printed beside it. A tolerance of
// 1…2 mm per wheel on a 13" rim is 10.4'…20.8', printed 0°10'…0°21': a wheel
// at 0°10' reads as standing on the edge, and must not be called out of it.
func TestVerdictAgreesWithPrintedMinutes(t *testing.T) {
	rim := align.Inches(13)
	r := align.RangeMinMax(align.ToeAngleFromMM(1, rim), align.ToeAngleFromMM(2, rim))
	for _, c := range []struct {
		min  float64
		want align.Status
	}{
		{9, align.StatusBad},
		{9.4, align.StatusBad},
		{9.6, align.StatusMarginal},
		{10, align.StatusMarginal},
		{15, align.StatusGood},
		{21, align.StatusMarginal},
		{21.4, align.StatusMarginal},
		{22, align.StatusBad},
	} {
		a := align.Deg(c.min / 60)
		if got := r.Grade(a); got != c.want {
			t.Errorf("%.1f' (printed %s) against %s … %s = %s, want %s",
				c.min, a.FormatDegMin(), r.Min.FormatDegMin(), r.Max.FormatDegMin(), got, c.want)
		}
		if dev := r.Deviation(a); (dev == 0) != (c.want != align.StatusBad) {
			t.Errorf("%.1f': deviation %v does not match the verdict %s", c.min, dev.Deg(), c.want)
		}
	}
	// The same on the other side of zero.
	n := align.RangeMinMax(-r.Max, -r.Min)
	for _, m := range []float64{9, 10, 15, 21, 22} {
		if a, b := r.Grade(align.Deg(m/60)), n.Grade(align.Deg(-m/60)); a != b {
			t.Errorf("%v' is %s, but -%v' in the mirrored band is %s", m, a, m, b)
		}
	}
}
