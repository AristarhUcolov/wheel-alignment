// Package align turns observed wheel geometry into the numbers that appear on
// an alignment printout: camber, toe, caster, SAI, included angle, thrust
// angle and setback — plus the comparison against the vehicle's factory spec.
//
// Everything in here is pure arithmetic on already-measured wheel axes. How
// those axes were obtained (cameras, lasers, a phone on a bracket, or typed in
// by hand from a bubble gauge) is deliberately somebody else's problem: see
// package vision and package measure.
package align

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"

	"github.com/AristarhUcolov/wheel-alignment/internal/geom"
)

// Angle is an angle in radians. Alignment work is done in three different
// units depending on who printed the spec sheet — decimal degrees (most
// modern), degrees and minutes (older European and Japanese), and millimetres
// of toe (Soviet/Russian, older European, and every ВАЗ manual ever). Keeping
// one canonical unit internally and converting only at the edges is what keeps
// those three from ever being mixed up.
type Angle float64

// Deg builds an Angle from decimal degrees.
func Deg(d float64) Angle { return Angle(geom.Rad(d)) }

// DegMinAngle builds an Angle from degrees and minutes. The sign of the whole
// value follows `deg`; for values between -1° and 0° pass deg as -0.0 or use
// a negative minutes value.
func DegMinAngle(deg, min float64) Angle {
	s := 1.0
	if deg < 0 || math.Signbit(deg) || min < 0 {
		s = -1
	}
	return Deg(s * (math.Abs(deg) + math.Abs(min)/60))
}

// Rad builds an Angle from radians.
func Rad(r float64) Angle { return Angle(r) }

func (a Angle) Rad() float64 { return float64(a) }
func (a Angle) Deg() float64 { return geom.Deg(float64(a)) }

// minutes is the angle to the nearest whole arcminute.
func (a Angle) minutes() int { return int(math.Round(a.Deg() * 60)) }

// wholeMinutes rounds the angle to the nearest minute and splits it into whole
// degrees and minutes. Rounding comes first, so that 59.7' carries into the
// degrees instead of being printed as 60', and an angle that rounds to nothing
// has no sign.
func (a Angle) wholeMinutes() (neg bool, deg, min int) {
	m := a.minutes()
	if m < 0 {
		return true, -m / 60, -m % 60
	}
	return false, m / 60, m % 60
}

// FormatDegMin renders as e.g. `−0°30′` or `+3°15′`, with the same signs the
// screens use, so that a hint and the reading next to it look alike.
func (a Angle) FormatDegMin() string {
	neg, d, m := a.wholeMinutes()
	sign := "+"
	if neg {
		sign = "−"
	}
	return fmt.Sprintf("%s%d°%02d′", sign, d, m)
}

// FormatDeg renders as decimal degrees with a sign, e.g. `-0.50°`.
func (a Angle) FormatDeg() string {
	d := a.Deg()
	if math.Abs(d) < 0.005 {
		d = 0
	}
	return fmt.Sprintf("%+.2f°", d)
}

// FormatMagnitude renders the size of an angle without a sign, e.g. `6°48′`.
// For phrases that already carry the direction — "увеличить на …" — a signed
// value reads as a contradiction.
func (a Angle) FormatMagnitude() string {
	_, d, m := a.wholeMinutes()
	return fmt.Sprintf("%d°%02d′", d, m)
}

// ToeMM converts a toe *angle* into the linear toe measurement used by most
// pre-1990s spec sheets: the difference between the rim's rear and front
// separation, measured across a rim of diameter refDiaMM.
//
//	toe_mm = D · tan(τ)
//
// The reference diameter matters enormously and is the single most common way
// a DIY alignment goes wrong: "3 mm" on a 13" ВАЗ rim is a different angle
// than "3 mm" on a 17" rim. Always carry the diameter with the number.
func (a Angle) ToeMM(refDiaMM float64) float64 {
	return refDiaMM * math.Tan(float64(a))
}

// ToeInch is ToeMM in inches, for spec sheets quoted in fractions of an inch.
func (a Angle) ToeInch(refDiaMM float64) float64 { return a.ToeMM(refDiaMM) / 25.4 }

// ToeAngleFromMM is the inverse of ToeMM.
func ToeAngleFromMM(mm, refDiaMM float64) Angle {
	if refDiaMM <= 0 {
		return 0
	}
	return Angle(math.Atan(mm / refDiaMM))
}

// Inches converts a rim size in inches to millimetres, for use as refDiaMM.
func Inches(in float64) float64 { return in * 25.4 }

// MarshalJSON writes an Angle as decimal degrees. The wire format and the
// on-disk spec files are in degrees because that is what a human editing them
// expects; radians never leave the Go layer.
func (a Angle) MarshalJSON() ([]byte, error) {
	return []byte(strconv.FormatFloat(round(a.Deg(), 4), 'f', -1, 64)), nil
}

// UnmarshalJSON reads decimal degrees.
func (a *Angle) UnmarshalJSON(b []byte) error {
	var d float64
	if err := json.Unmarshal(b, &d); err != nil {
		return fmt.Errorf("angle must be a number of degrees: %w", err)
	}
	*a = Deg(d)
	return nil
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

// Range is a factory tolerance: a nominal value with a permitted band.
type Range struct {
	Min     Angle `json:"min"`
	Nominal Angle `json:"nominal"`
	Max     Angle `json:"max"`
}

// NewRange builds a Range from a nominal value and a symmetric tolerance.
func NewRange(nominal, tol Angle) Range {
	return Range{Min: nominal - tol, Nominal: nominal, Max: nominal + tol}
}

// RangeMinMax builds a Range from limits, taking the midpoint as nominal.
func RangeMinMax(min, max Angle) Range {
	return Range{Min: min, Nominal: (min + max) / 2, Max: max}
}

// Contains reports whether the value is inside the band. Both sides are taken
// to the whole arcminute, the finest thing a manual prints or the screen shows
// and finer than anything here measures. Limits converted from millimetres
// fall between minutes: without this a toe of 0°10' was out of tolerance on a
// sheet that printed the tolerance as starting at 0°10'.
func (r Range) Contains(a Angle) bool {
	m := a.minutes()
	return m >= r.Min.minutes() && m <= r.Max.minutes()
}

// Deviation returns how far outside the band the value sits: zero when in
// spec, negative when below Min, positive when above Max.
func (r Range) Deviation(a Angle) Angle {
	switch {
	case r.Contains(a):
		return 0
	case a < r.Min:
		return a - r.Min
	default:
		return a - r.Max
	}
}

// Status grades a measurement against the band.
type Status string

const (
	StatusGood     Status = "good"     // comfortably inside the band
	StatusMarginal Status = "marginal" // inside, but within 15% of an edge
	StatusBad      Status = "bad"      // outside the band
	StatusNoSpec   Status = "no_spec"  // nothing to compare against
)

// Grade classifies a value against the range. The marginal band exists because
// a wheel sitting exactly on the tolerance edge will drift out of spec with
// the first pothole, and telling someone "you are technically fine" in that
// situation is not useful.
func (r Range) Grade(a Angle) Status {
	if r.Max <= r.Min {
		return StatusNoSpec
	}
	if !r.Contains(a) {
		return StatusBad
	}
	width := r.Max - r.Min
	margin := width * 0.15
	if a-r.Min < margin || r.Max-a < margin {
		return StatusMarginal
	}
	return StatusGood
}
