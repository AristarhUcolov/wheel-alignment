package align

import (
	"math"
	"strconv"

	"github.com/AristarhUcolov/wheel-alignment/internal/geom"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
)

// WheelResult holds the angles for a single wheel, all in the vehicle frame.
type WheelResult struct {
	Pos      Position `json:"pos"`
	PosName  string   `json:"pos_name"`
	Position string   `json:"position_ru"`

	// Camber: positive when the top of the wheel leans OUTBOARD.
	Camber Angle `json:"camber"`

	// NoCamber and NoToe mark an angle nobody measured on this wheel: the
	// zero in its field is then not a reading, and nothing may present it as
	// one. They are the exception — a job on one axle, a tape across the
	// tyres — so a complete measurement does not mention them.
	NoCamber bool `json:"no_camber,omitempty"`
	NoToe    bool `json:"no_toe,omitempty"`

	// ToeGeometric is individual toe relative to the geometric centreline.
	// ToeThrust is individual toe relative to the rear axle's thrust line —
	// the number that belongs on a front-axle spec sheet, because it is what
	// determines whether the steering wheel ends up straight.
	//
	// Both are positive for TOE-IN (front of the wheel turned toward the
	// vehicle centreline).
	ToeGeometric Angle `json:"toe_geometric"`
	ToeThrust    Angle `json:"toe_thrust"`

	// ToeMM is ToeThrust expressed as a linear measurement across the rim,
	// whose diameter is RimDiameterMM. Both are left out while the size of the
	// rim is not known: a usual one put in its place would be a wrong number
	// that looks like a right one.
	ToeMM         float64 `json:"toe_mm,omitempty"`
	RimDiameterMM float64 `json:"rim_diameter_mm,omitempty"`

	// Caster: positive when the top of the steering axis leans REARWARD.
	// Nil on wheels where no steering sweep was performed.
	Caster *Angle `json:"caster,omitempty"`

	// SAI (steering axis inclination; ГОСТ: поперечный наклон оси поворота):
	// positive when the top of the steering axis leans INBOARD.
	SAI *Angle `json:"sai,omitempty"`

	// IncludedAngle is SAI + Camber. It is the number that survives a bent
	// strut or spindle: SAI and camber can each read wrong while their sum
	// stays right, which says the fault is in how the part is mounted rather
	// than in the part. A side-to-side difference in included angle means
	// something is bent, and no adjustment will fix it.
	IncludedAngle *Angle `json:"included_angle,omitempty"`

	ScrubRadiusMM *float64 `json:"scrub_radius_mm,omitempty"`
	TrailMM       *float64 `json:"trail_mm,omitempty"`

	Quality Quality `json:"quality"`
}

// AxleResult holds per-axle summaries.
type AxleResult struct {
	// TotalToe is the sum of the two individual toes. It is independent of
	// which longitudinal reference is used, which makes it the number to trust
	// when the rear axle geometry is itself in doubt.
	TotalToe   Angle   `json:"total_toe"`
	TotalToeMM float64 `json:"total_toe_mm,omitempty"`

	// NoTotalToe and NoCrossCamber: not measured, like WheelResult.NoToe.
	NoTotalToe    bool `json:"no_total_toe,omitempty"`
	NoCrossCamber bool `json:"no_cross_camber,omitempty"`

	// CrossCamber and CrossCaster are left minus right. These drive pulling far
	// more directly than the absolute values: a car with both cambers at −1.5°
	// tracks straight, a car at −0.2°/−1.3° pulls hard.
	CrossCamber Angle  `json:"cross_camber"`
	CrossCaster *Angle `json:"cross_caster,omitempty"`

	// Setback: positive when the RIGHT wheel sits rearward of the left.
	SetbackMM    float64 `json:"setback_mm"`
	SetbackAngle Angle   `json:"setback_angle"`

	TrackMM float64 `json:"track_mm"`
}

// Geometry carries the dimensional measurements that come out of a 3D
// measurement. In manual (tape-and-string) mode most of it is unavailable and
// the zero value is used; nothing in the angle maths depends on it.
type Geometry struct {
	WheelbaseLeftMM  float64
	WheelbaseRightMM float64
	TrackFrontMM     float64
	TrackRearMM      float64
	FrontSetbackMM   float64
	RearSetbackMM    float64
	AxleOffsetMM     float64
	RoadPlaneRMSMM   float64
	Known            bool

	// FrontTotalToe and RearTotalToe are an axle's total toe taken straight
	// across the car — a tape or a toe bar on the tyres — for an axle whose
	// wheels were not measured one by one.
	FrontTotalToe *Angle
	RearTotalToe  *Angle

	// RimDiameterMM is for the millimetres of such an axle; where wheels were
	// measured, theirs is used. 0 when it is not known.
	RimDiameterMM float64
}

// Result is a complete alignment measurement.
type Result struct {
	Wheels map[string]WheelResult `json:"wheels"`

	Front AxleResult `json:"front"`
	Rear  AxleResult `json:"rear"`

	// ThrustAngle: positive when the rear axle steers the car to the RIGHT of
	// the geometric centreline. Non-zero thrust makes a car crab down the road
	// and makes a "perfectly aligned" front end still pull.
	//
	// NoThrust marks it unknown: the toe of both rear wheels is needed for
	// it. Front toe is then relative to the car's own centreline.
	ThrustAngle Angle `json:"thrust_angle"`
	NoThrust    bool  `json:"no_thrust,omitempty"`

	HasDimensions    bool    `json:"has_dimensions"`
	WheelbaseLeftMM  float64 `json:"wheelbase_left_mm"`
	WheelbaseRightMM float64 `json:"wheelbase_right_mm"`
	// WheelbaseDiffMM and TrackDiffMM are the frame-damage indicators. On an
	// old car these are often the most valuable output of the whole procedure:
	// they say whether alignment is even achievable.
	WheelbaseDiffMM float64 `json:"wheelbase_diff_mm"`
	TrackDiffMM     float64 `json:"track_diff_mm"`
	AxleOffsetMM    float64 `json:"axle_offset_mm"`

	Reference ReferenceInfo `json:"reference"`
	Warnings  []string      `json:"warnings,omitempty"`
}

// ReferenceInfo is the serialisable part of the reference frame.
type ReferenceInfo struct {
	Mode           string   `json:"mode"`
	RoadPlaneRMSMM float64  `json:"road_plane_rms_mm"`
	Warnings       []string `json:"warnings,omitempty"`
}

// RawWheel is one wheel reduced to bare angles, whatever the sensor was. This
// is the seam between measurement and reporting: a camera rig, a laser jig, a
// phone inclinometer and a length of string all converge here.
type RawWheel struct {
	Camber       Angle
	ToeGeometric Angle // toe-in positive, relative to the geometric centreline

	// NoCamber and NoToe: this angle was not measured on this wheel.
	NoCamber bool
	NoToe    bool

	Caster *Angle
	SAI    *Angle

	RimDiameterMM float64
	ScrubRadiusMM *float64
	TrailMM       *float64

	Quality Quality
}

// Assemble turns per-wheel angles into a report: thrust line, thrust-referenced
// front toe, totals, cross values and warnings.
//
// Not everything has to be there. A person who replaced a tie rod measures the
// front axle; a beam axle at the back has nothing to adjust. A wheel left out
// of raw, or an angle marked as not measured, is left out of the result, and
// so is everything that would have been worked out from it.
func Assemble(raw map[Position]RawWheel, g Geometry, mode string) Result {
	res := Result{Wheels: make(map[string]WheelResult, 4)}
	res.Reference.Mode = mode

	// The thrust line bisects the rear wheels' rolling directions. Positive
	// thrust points right, so it is (left toe − right toe)/2: a rear left wheel
	// toed in and a rear right wheel toed out both aim the axle to the right.
	var thrust Angle
	if hasToe(raw, RL) && hasToe(raw, RR) {
		thrust = (raw[RL].ToeGeometric - raw[RR].ToeGeometric) / 2
	} else {
		res.NoThrust = true
	}
	res.ThrustAngle = thrust

	for _, p := range AllPositions {
		r, ok := raw[p]
		if !ok {
			continue
		}
		wr := WheelResult{
			Pos:           p,
			PosName:       p.String(),
			Position:      p.Label(),
			NoCamber:      r.NoCamber,
			NoToe:         r.NoToe,
			RimDiameterMM: r.RimDiameterMM,
			Caster:        r.Caster,
			SAI:           r.SAI,
			ScrubRadiusMM: r.ScrubRadiusMM,
			TrailMM:       r.TrailMM,
			Quality:       r.Quality,
		}
		if !r.NoCamber {
			wr.Camber = r.Camber
		}

		// Front toe is re-referenced to the thrust line; rear toe defines that
		// line and stays on the geometric centreline. Re-referencing shifts the
		// two front wheels in opposite directions and leaves total toe
		// untouched — exactly the intent.
		if !r.NoToe {
			wr.ToeGeometric, wr.ToeThrust = r.ToeGeometric, r.ToeGeometric
			if p.IsFront() {
				wr.ToeThrust -= Angle(p.SideSign()) * thrust
			}
			wr.ToeMM = wr.ToeThrust.ToeMM(wr.RimDiameterMM)
		}

		if r.SAI != nil && !r.NoCamber {
			ia := *r.SAI + r.Camber
			wr.IncludedAngle = &ia
		}
		res.Wheels[p.String()] = wr
	}

	res.Front = axleSummary(res.Wheels, FL, FR, g.FrontTotalToe, g.RimDiameterMM, g.TrackFrontMM, g.FrontSetbackMM)
	res.Rear = axleSummary(res.Wheels, RL, RR, g.RearTotalToe, g.RimDiameterMM, g.TrackRearMM, g.RearSetbackMM)

	if g.Known {
		res.HasDimensions = true
		res.WheelbaseLeftMM = g.WheelbaseLeftMM
		res.WheelbaseRightMM = g.WheelbaseRightMM
		res.WheelbaseDiffMM = g.WheelbaseLeftMM - g.WheelbaseRightMM
		res.TrackDiffMM = g.TrackFrontMM - g.TrackRearMM
		res.AxleOffsetMM = g.AxleOffsetMM
		res.Reference.RoadPlaneRMSMM = g.RoadPlaneRMSMM
	}

	res.Warnings = structuralWarnings(res)
	return res
}

// Compute derives every reported angle from a four-wheel 3D measurement.
//
// The observations may be in any frame; BuildReference establishes the vehicle
// frame and everything after that works exclusively in it.
func Compute(ws WheelSet, opt FrameOptions) (Result, error) {
	ref, err := BuildReference(ws, opt)
	if err != nil {
		return Result{}, err
	}
	v := ws.Transform(ref.Pose)

	raw := make(map[Position]RawWheel, 4)
	for _, p := range AllPositions {
		w := v[p]
		r := RawWheel{
			Camber:        Camber(w.SpinAxis),
			ToeGeometric:  Toe(w.SpinAxis, p),
			RimDiameterMM: w.RimDiameterMM,
			Quality:       w.Quality,
		}
		if w.SteeringAxis != nil {
			k := w.SteeringAxis.Unit()
			if k.Z < 0 {
				k = k.Neg()
			}
			c, s := Caster(k), SAIAngle(k, p)
			r.Caster, r.SAI = &c, &s

			if w.SteeringAxisPoint != nil {
				if scrub, trail, ok := steeringGroundGeometry(k, *w.SteeringAxisPoint, w, p, r.Camber); ok {
					r.ScrubRadiusMM, r.TrailMM = &scrub, &trail
				}
			}
		}
		raw[p] = r
	}

	frontMid := v[FL].Center.Add(v[FR].Center).Scale(0.5)
	rearMid := v[RL].Center.Add(v[RR].Center).Scale(0.5)
	g := Geometry{
		Known:            true,
		WheelbaseLeftMM:  ref.WheelbaseLeftMM,
		WheelbaseRightMM: ref.WheelbaseRightMM,
		TrackFrontMM:     ref.TrackFrontMM,
		TrackRearMM:      ref.TrackRearMM,
		FrontSetbackMM:   v[FL].Center.X - v[FR].Center.X,
		RearSetbackMM:    v[RL].Center.X - v[RR].Center.X,
		AxleOffsetMM:     rearMid.Y - frontMid.Y,
		RoadPlaneRMSMM:   ref.RoadPlaneRMSMM,
	}

	mode := "road_plane"
	if opt.Mode == RefGravity {
		mode = "gravity"
	}
	res := Assemble(raw, g, mode)
	res.Reference.Warnings = ref.Warnings
	res.Warnings = append(ref.Warnings, res.Warnings...)
	return res, nil
}

func hasToe(raw map[Position]RawWheel, p Position) bool {
	r, ok := raw[p]
	return ok && !r.NoToe
}

// axleSummary forms an axle's totals and cross values. across is the total toe
// measured straight across the axle, if it was; the two wheels measured one by
// one say more, so they come first.
func axleSummary(wr map[string]WheelResult, l, r Position, across *Angle, rimMM, trackMM, setbackMM float64) AxleResult {
	left, okL := wr[l.String()]
	right, okR := wr[r.String()]
	out := AxleResult{TrackMM: trackMM, SetbackMM: setbackMM}

	for _, w := range []WheelResult{right, left} {
		if w.RimDiameterMM > 0 {
			rimMM = w.RimDiameterMM
		}
	}
	switch {
	case okL && okR && !left.NoToe && !right.NoToe:
		out.TotalToe = left.ToeThrust + right.ToeThrust
	case across != nil:
		out.TotalToe = *across
	default:
		out.NoTotalToe = true
	}
	out.TotalToeMM = out.TotalToe.ToeMM(rimMM)

	if okL && okR && !left.NoCamber && !right.NoCamber {
		out.CrossCamber = left.Camber - right.Camber
	} else {
		out.NoCrossCamber = true
	}
	if left.Caster != nil && right.Caster != nil {
		cc := *left.Caster - *right.Caster
		out.CrossCaster = &cc
	}
	if trackMM > 1 {
		out.SetbackAngle = Angle(math.Atan2(setbackMM, trackMM))
	}
	return out
}

// Camber returns the camber angle for an OUTBOARD-pointing unit spin axis.
//
// Derivation: a wheel standing vertical has a horizontal spin axis. Leaning the
// top of the wheel outboard by γ rotates the wheel plane, and hence its normal
// — the spin axis — so the axis dips below horizontal by γ. That gives
// a_z = −sin γ on both sides once the axis points outboard, which is precisely
// why the outboard convention is enforced at measurement time: it makes the
// left and right formulas identical instead of mirrored.
func Camber(outboardAxis geom.Vec3) Angle {
	a := outboardAxis.Unit()
	return Angle(-math.Asin(clamp1(a.Z)))
}

// Toe returns individual toe for an OUTBOARD-pointing unit spin axis, positive
// for toe-in. Only the horizontal projection of the axis enters, so camber
// cannot leak into the toe reading.
func Toe(outboardAxis geom.Vec3, p Position) Angle {
	a := outboardAxis.Unit()
	return Angle(math.Atan2(a.X, p.SideSign()*a.Y))
}

// Caster returns the caster angle from an UPWARD-pointing unit steering axis:
// its tilt in side view, positive when the top leans rearward.
func Caster(upSteeringAxis geom.Vec3) Angle {
	k := upSteeringAxis.Unit()
	return Angle(math.Atan2(-k.X, k.Z))
}

// SAIAngle returns steering axis inclination from an UPWARD-pointing unit
// steering axis: its tilt in front view, positive when the top leans inboard.
func SAIAngle(upSteeringAxis geom.Vec3, p Position) Angle {
	k := upSteeringAxis.Unit()
	return Angle(math.Atan2(-p.SideSign()*k.Y, k.Z))
}

// steeringGroundGeometry intersects the steering axis with the road plane and
// reports scrub radius and mechanical trail.
//
// Scrub radius is positive when the axis meets the ground INBOARD of the tyre's
// contact patch (the "positive scrub" of most older cars). Trail is positive
// when the axis meets the ground AHEAD of the contact patch, which is what
// makes the steering self-centre.
func steeringGroundGeometry(k, axisPoint geom.Vec3, w WheelObs, p Position, cam Angle) (scrub, trail float64, ok bool) {
	if math.Abs(k.Z) < 0.1 {
		return 0, 0, false // axis nearly horizontal: nonsense input
	}
	ground := axisPoint.Add(k.Scale(-axisPoint.Z / k.Z))

	r := w.RollingRadiusMM
	if r <= 0 {
		r = w.Center.Z // wheel centre height above the road plane
	}
	// The contact patch shifts outboard by r·sin(camber) — small, but the same
	// order as the scrub radius itself on a modern car.
	contactY := w.Center.Y + p.SideSign()*r*math.Sin(cam.Rad())

	return p.SideSign() * (contactY - ground.Y), ground.X - w.Center.X, true
}

func clamp1(v float64) float64 { return math.Max(-1, math.Min(1, v)) }

// structuralWarnings flags geometry that no amount of adjustment will fix.
func structuralWarnings(r Result) []string {
	var out []string
	if r.HasDimensions {
		if math.Abs(r.WheelbaseDiffMM) > 10 {
			out = append(out, i18n.F("Колёсная база слева и справа отличается на %s — вероятна деформация кузова или рычагов. "+
				"Регулировка углов сама по себе увод не устранит.", fmtMM(r.WheelbaseDiffMM)))
		}
		if math.Abs(r.Front.SetbackMM) > 12 {
			out = append(out, i18n.F("Сдвиг передних колёс (setback) %s — проверьте геометрию подрамника и лонжеронов.",
				fmtMM(r.Front.SetbackMM)))
		}
	}
	if r.NoThrust && (hasToeResult(r, FL) || hasToeResult(r, FR)) {
		out = append(out, i18n.T("Схождение задних колёс не измерено, поэтому угол тяги неизвестен, а схождение каждого "+
			"переднего колеса отсчитано от оси симметрии машины. Если после регулировки руль на прямой стоит криво — "+
			"измерьте заднюю ось."))
	}
	if math.Abs(r.ThrustAngle.Deg()) > 0.5 {
		out = append(out, i18n.F("Большой угол тяги (%s): автомобиль будет ехать «боком», а руль не встанет ровно, "+
			"пока не отрегулирована задняя ось.", r.ThrustAngle.FormatDegMin()))
	}
	for _, p := range [2]Position{FL, FR} {
		w := r.Wheels[p.String()]
		o := r.Wheels[p.Opposite().String()]
		if w.IncludedAngle == nil || o.IncludedAngle == nil {
			continue
		}
		if math.Abs((*w.IncludedAngle - *o.IncludedAngle).Deg()) > 1.0 {
			out = append(out, i18n.T("Включённый угол (SAI + развал) слева и справа отличается более чем на 1° — "+
				"это признак погнутой стойки, поворотного кулака или рычага, а не ошибки регулировки."))
			break
		}
	}
	return out
}

func hasToeResult(r Result, p Position) bool {
	w, ok := r.Wheels[p.String()]
	return ok && !w.NoToe
}

func fmtMM(v float64) string {
	return i18n.F("%s мм", strconv.FormatFloat(math.Abs(v), 'f', 1, 64))
}
