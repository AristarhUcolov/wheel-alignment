// Package phone turns a smartphone into a wireless camber and caster sensor.
//
// The phone opens a page served by this program over the local network, reads
// its accelerometer and gyroscope through the browser, and sends averaged
// batches back. Everything that matters — calibration, the camber maths, the
// guided caster sweep — happens here, in Go, where it is tested; the page on the
// phone only collects numbers and shows what it is told.
//
// # How a phone measures camber
//
// The phone is held against a straight bar laid across the rim flanges, screen
// facing outboard, upright. The rim plane is then the phone's back plane, so
// the phone's z axis (out of the screen) is the wheel's outboard spin axis, and
// the accelerometer, at rest, reports the reaction to gravity — a vector
// pointing straight up. Camber tips the spin axis below horizontal by exactly
// the camber angle, so the up-vector's z component is −sin γ:
//
//	γ = atan2(−u_z, √(u_x² + u_y²))
//
// The in-plane part enters only through its length, so it does not matter how
// the phone is rotated within the rim plane.
//
// # Why calibration is not optional
//
// A phone accelerometer's zero offset is typically 10–30 mg, and on the z axis
// that is 0.6–1.7° of camber — more than the whole factory tolerance. Two short
// procedures remove it:
//
//   - Flat: the phone lies screen up, then screen down. The true z reading
//     changes sign and the offset does not, so their mean is the offset. Tilt
//     of the table does not matter — it enters only as cos(tilt), second order.
//     The same step detects platforms that report gravity rather than its
//     reaction (Safari on iOS), by the sign of the screen-up reading.
//
//   - Mount: on the bar, upright, then upside down at the same spot. The camera
//     bump and the case tip the phone against the bar by some angle δ; turning
//     the phone over reverses it while camber stays put, so the half-difference
//     is δ. It also absorbs the accelerometer's cross-axis sensitivity from the
//     y axis into z, which reverses with the phone for the same reason and
//     would otherwise be worth another half degree.
//
// The same readings give two more things for nothing. Gravity in the plane of
// the screen reverses with the phone on the bar and the sensor's offset there
// does not; and how much the sensor shows for the whole of gravity, along the
// screen and out of it, is how true its scale is. An offset of 0.3 m/s² along
// the screen makes every tilt 3% too large: nothing much for camber, a fifth of
// a degree for a caster of six.
//
// # What the browser does to it
//
// Chrome and every browser made from it round acceleration to 0.1 m/s², which
// is a step of 0.6° of tilt, as the W3C specification now asks; Firefox and
// Safari pass on what the sensor gives. No averaging takes the rounding out: a
// phone lying still shows the same rounded number a hundred times over. The
// page notices it and says so: see Device.coarse.
package phone

import (
	"math"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
)

// G is standard gravity, m/s².
const G = 9.80665

// Sample is one batch from the phone: sensor readings averaged over DT seconds.
type Sample struct {
	// I numbers the batches of one page from one up: a batch that never came
	// leaves a hole, and one sent again after a broken connection is known
	// for what it is. Zero from a page that does not number them.
	I int `json:"i,omitempty"`
	// Lost says the page itself missed something just before this batch: the
	// screen was off, or the browser gave no events for a while.
	Lost bool `json:"lost,omitempty"`

	DT float64 `json:"dt"`
	N  int     `json:"n"`
	// Mean accelerationIncludingGravity, m/s², in the device frame
	// (x right, y up the screen, z out of the screen).
	AX float64 `json:"ax"`
	AY float64 `json:"ay"`
	AZ float64 `json:"az"`
	// Mean rotation rate, deg/s, about device x, y and z (alpha, beta and
	// gamma of a devicemotion event, in this order; those of deviceorientation
	// are other angles). HasGyro is false on phones without a gyroscope.
	GX      float64 `json:"gx"`
	GY      float64 `json:"gy"`
	GZ      float64 `json:"gz"`
	HasGyro bool    `json:"gyro"`
}

// Calibration is what the two procedures establish for one phone.
type Calibration struct {
	// Sign is +1 when the phone reports the reaction to gravity (Android:
	// +9.8 on z lying screen up) and −1 when it reports gravity itself.
	Sign  float64 `json:"sign"`
	BiasZ float64 `json:"bias_z"` // m/s², in the Sign-corrected frame
	Flat  bool    `json:"flat"`

	Mount   float64 `json:"mount"` // degrees, for the phone upright
	Mounted bool    `json:"mounted"`

	// BiasX and BiasY are the zero offset in the plane of the screen, along the
	// way the phone stood on the bar, m/s² in the Sign-corrected frame. GainZ
	// and GainXY are what the sensor shows for one unit of acceleration, out of
	// the screen and in its plane. 0 — not known, as in the calibrations of
	// earlier versions — counts as 1.
	BiasX  float64 `json:"bias_x,omitempty"`
	BiasY  float64 `json:"bias_y,omitempty"`
	GainZ  float64 `json:"gain_z,omitempty"`
	GainXY float64 `json:"gain_xy,omitempty"`

	At time.Time `json:"at"`
}

// Ready reports whether the phone can be trusted for camber.
func (c Calibration) Ready() bool { return c.Flat && c.Mounted }

// known is a scale, or 1 while it has not been measured.
func known(scale float64) float64 {
	if scale > 0 {
		return scale
	}
	return 1
}

// up returns the reaction vector with the sensor's sign, offsets and scale put
// right.
func (c Calibration) up(s Sample) (x, y, z float64) {
	sign := c.Sign
	if sign == 0 {
		sign = 1
	}
	return (sign*s.AX - c.BiasX) / known(c.GainXY), (sign*s.AY - c.BiasY) / known(c.GainXY), (sign*s.AZ - c.BiasZ) / known(c.GainZ)
}

// tilt is the measured angle of the phone's z axis below horizontal, in
// degrees, before the mount correction; roll is the phone's rotation within the
// rim plane (0 upright, ±180 upside down).
func (c Calibration) tilt(s Sample) (tilt, roll float64) {
	x, y, z := c.up(s)
	return deg(math.Atan2(-z, math.Hypot(x, y))), deg(math.Atan2(x, y))
}

// maxLean is how far the phone may lean, in degrees, and still be a phone held
// against a wheel. No road wheel leans half as much.
const maxLean = 30.0

// stands tells how the phone is held: +1 upright, −1 upside down, 0 neither —
// turned more than about 30° away from both, or leaning too far. A phone lying
// on the table is neither. What is left of gravity in its plane is the
// sensor's own offset, and a roll made of that says "upright" to one phone in
// six: always the same one, every time it is put down.
func (c Calibration) stands(s Sample) int {
	t, roll := c.tilt(s)
	switch cr := math.Cos(rad(roll)); {
	case math.Abs(t) > maxLean:
		return 0
	case cr >= 0.85:
		return 1
	case cr <= -0.85:
		return -1
	}
	return 0
}

// Camber converts a sample into camber, degrees. ok is false when the phone is
// held too far from upright or upside down: the mount offset was measured in
// those two positions, and in between it is not known.
func (c Calibration) Camber(s Sample) (camber float64, ok bool) {
	t, roll := c.tilt(s)
	if c.stands(s) == 0 {
		return t, false
	}
	return t - c.Mount*math.Cos(rad(roll)), true
}

// Errors from the calibration procedures, phrased for the phone's screen.
var (
	ErrNotFlat    = i18n.Err("телефон лежит не ровно: положите его на ровный стол")
	ErrNotFlipped = i18n.Err("похоже, телефон не перевернули: второе положение должно быть экраном вниз")
	ErrBadGravity = i18n.Err("акселерометр показывает неправдоподобную силу тяжести — телефон двигался или датчик неисправен")
	ErrNotUpright = i18n.Err("держите телефон вертикально, как в первый раз")
	ErrBadMount   = i18n.Err("разница больше 5° — телефон прижат к планке неровно; прижмите плотнее и повторите")
)

// SolveFlat computes Sign, BiasZ and GainZ from the screen-up and screen-down
// means.
func SolveFlat(up, down Sample) (sign, bias, gain float64, err error) {
	lean := math.Inf(1) // gravity across the screen: how far off level the table is
	for _, s := range []Sample{up, down} {
		across := math.Hypot(s.AX, s.AY)
		if across > maxFlatTilt {
			return 0, 0, 0, ErrNotFlat
		}
		lean = math.Min(lean, across)
	}
	sign = 1
	if up.AZ < 0 {
		sign = -1
	}
	zu, zd := sign*up.AZ, sign*down.AZ
	if zd > 0 {
		return 0, 0, 0, ErrNotFlipped
	}
	gain = (zu - zd) / 2 / math.Sqrt(G*G-lean*lean)
	if !plausibleGain(gain) {
		return 0, 0, 0, ErrBadGravity
	}
	return sign, (zu + zd) / 2, gain, nil
}

// plausibleGain reports whether a sensor can be out by this much: gravity shown
// 7% too large or too small is a phone that moved, or a broken one.
func plausibleGain(g float64) bool { return g >= 0.93 && g <= 1.07 }

// SolveMount completes the calibration from the upright and upside-down means
// taken at the same spot on the bar. It also returns the camber at that spot,
// which both readings agree on once the offset is removed.
func (c Calibration) SolveMount(upright, flipped Sample) (done Calibration, camber float64, err error) {
	if c.stands(upright) != 1 || c.stands(flipped) != -1 {
		return c, 0, ErrNotUpright
	}
	// The sensor in the plane of the screen, afresh. Gravity points opposite
	// ways in the two readings, so the point half way between them is the
	// offset — exactly so along the line that joins them, which is the vertical
	// and the only direction that counts: across it the point also holds
	// whatever the hand turned the phone by other than half a turn.
	c.BiasX, c.BiasY, c.GainXY = 0, 0, 0
	x1, y1, z1 := c.up(upright)
	x2, y2, z2 := c.up(flipped)
	span := math.Hypot(x1-x2, y1-y2)
	ux, uy := (x1-x2)/span, (y1-y2)/span
	off := (x1+x2)/2*ux + (y1+y2)/2*uy
	skew := math.Atan2(x1, y1) - math.Atan2(-x2, -y2)
	gain := span / 2 / (math.Sqrt(G*G-(z1*z1+z2*z2)/2) * math.Cos(skew/2))
	if !plausibleGain(gain) {
		return c, 0, ErrBadGravity
	}
	c.BiasX, c.BiasY, c.GainXY = off*ux, off*uy, gain

	t1, _ := c.tilt(upright)
	t2, _ := c.tilt(flipped)
	c.Mount = (t1 - t2) / 2
	if math.Abs(c.Mount) > 5 {
		return c, 0, ErrBadMount
	}
	c.Mounted = true
	return c, (t1 + t2) / 2, nil
}

func deg(r float64) float64 { return r * 180 / math.Pi }
func rad(d float64) float64 { return d * math.Pi / 180 }
