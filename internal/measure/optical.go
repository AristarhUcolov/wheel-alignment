package measure

import (
	"errors"
	"fmt"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/geom"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/vision"
)

// OpticalSession is an optical measurement: every wheel already registered into
// the one reference frame the floor board defines.
//
// This is where the optical path finally reaches the same place the string path
// reaches — an align.WheelSet — after which the reporting, the comparison
// against the vehicle's spec and the adjustment advice are shared, because they
// were never allowed to depend on how the angles were obtained.
type OpticalSession struct {
	Wheels map[align.Position]vision.RegisteredWheel

	// RimDiameterMM is the reference diameter for toe quoted in millimetres,
	// 0 when it is not known.
	RimDiameterMM float64
}

// Result assembles the four registered wheels into a complete alignment.
//
// Two facts make the reference frame directly usable as the vehicle's vertical
// reference. The floor board lies flat on the ground, so the frame's +Z is the
// road normal — a better vertical than fitting a plane through four wheel
// centres, because it is measured against the surface the tyres actually stand
// on rather than inferred. And a wheel centre's height in that frame is its
// loaded rolling radius, so that too is measured rather than assumed.
func (s OpticalSession) Result() (align.Result, error) {
	if err := s.check(align.AllPositions[:]); err != nil {
		return align.Result{}, err
	}

	// Which way is outboard is a fact about the vehicle, not about any one
	// wheel, so it is settled only now that all four centres are known: outboard
	// is away from the centroid of the four. The vector from the centroid to a
	// wheel is dominated by its longitudinal part, but the spin axis is very
	// nearly perpendicular to that (toe is under a degree), so the sign is
	// decided by the lateral part by a wide margin.
	var centroid geom.Vec3
	for _, p := range align.AllPositions {
		centroid = centroid.Add(s.Wheels[p].Center)
	}
	centroid = centroid.Scale(0.25)

	obs := make([]align.WheelObs, 0, 4)
	var warnings []string
	for _, p := range align.AllPositions {
		w := s.Wheels[p]
		obs = append(obs, align.WheelObs{
			Pos:      p,
			SpinAxis: outboard(w, centroid),
			Center:   w.Center,
			// Height above the floor board's plane is the loaded radius.
			RollingRadiusMM: w.Center.Z,
			RimDiameterMM:   s.RimDiameterMM,
			Quality:         quality(w),
		})
		warnings = append(warnings, heightWarning(p, w)...)
	}

	ws, err := align.NewWheelSet(obs...)
	if err != nil {
		return align.Result{}, err
	}

	// Up is the floor board's own normal, which in the reference frame is +Z,
	// so gravity points along −Z.
	res, err := align.Compute(ws, align.FrameOptions{
		Mode:    align.RefGravity,
		Gravity: geom.V(0, 0, -1),
	})
	if err != nil {
		return align.Result{}, err
	}
	res.Reference.Mode = opticalMode
	res.Warnings = append(warnings, res.Warnings...)
	return res, nil
}

const opticalMode = "optical_floor_reference"

// Axle assembles one axle on its own: a trailer, or a job on the front wheels
// alone. Camber is measured against the floor and total toe between the two
// wheels, so neither needs the rest of the car. What two wheels cannot say is
// which way the car points — one hub set back a few millimetres turns the line
// across the axle — so a toe for each wheel would be made up, and none is given.
func (s OpticalSession) Axle(front bool) (align.Result, error) {
	l, r := align.RL, align.RR
	if front {
		l, r = align.FL, align.FR
	}
	pair := []align.Position{l, r}
	if err := s.check(pair); err != nil {
		return align.Result{}, err
	}

	// Any forward direction gives the same sum, so take the one square to the
	// line between the wheel centres: on the road plane, right to left is +Y.
	up := geom.V(0, 0, 1)
	across := s.Wheels[l].Center.Sub(s.Wheels[r].Center)
	across.Z = 0
	if across.Len() < 1 {
		return align.Result{}, errors.New(i18n.T("Левое и правое колесо оказались в одном месте — проверьте, что у каждого своя мишень."))
	}
	y := across.Unit()
	x := y.Cross(up)
	mid := s.Wheels[l].Center.Add(s.Wheels[r].Center).Scale(0.5)

	raw := map[align.Position]align.RawWheel{}
	var total align.Angle
	var warnings []string
	for _, p := range pair {
		w := s.Wheels[p]
		a := outboard(w, mid)
		inCar := geom.V(a.Dot(x), a.Dot(y), a.Z)
		total += align.Toe(inCar, p)
		raw[p] = align.RawWheel{Camber: align.Camber(inCar), NoToe: true, RimDiameterMM: s.RimDiameterMM, Quality: quality(w)}
		warnings = append(warnings, heightWarning(p, w)...)
	}
	g := align.Geometry{RimDiameterMM: s.RimDiameterMM}
	if front {
		g.FrontTotalToe, g.TrackFrontMM = &total, across.Len()
	} else {
		g.RearTotalToe, g.TrackRearMM = &total, across.Len()
	}
	res := align.Assemble(raw, g, opticalMode)
	res.Warnings = append(warnings, res.Warnings...)
	return res, nil
}

// check reports a wheel that is missing or whose axis was not found.
func (s OpticalSession) check(ps []align.Position) error {
	for _, p := range ps {
		w, ok := s.Wheels[p]
		if !ok {
			return fmt.Errorf("%w: %s (%s)", align.ErrMissingWheel, p, p.Label())
		}
		if w.Axis.Len() < 0.5 {
			return errors.New(i18n.F("%s: ось вращения не восстановлена", p.Label()))
		}
	}
	return nil
}

// outboard is a wheel's spin axis pointing away from the middle of the car.
func outboard(w vision.RegisteredWheel, middle geom.Vec3) geom.Vec3 {
	axis := w.Axis.Unit()
	if axis.Dot(w.Center.Sub(middle)) < 0 {
		axis = axis.Neg()
	}
	return axis
}

func quality(w vision.RegisteredWheel) align.Quality {
	q := align.Quality{
		RunoutCompensated: true,
		RunoutMagnitude:   align.Deg(w.RunoutDeg),
		Frames:            w.Used,
		Warnings:          w.Warnings,
	}
	for _, f := range w.Frames {
		if f.OK && f.RMSPx > q.PoseRMSPx {
			q.PoseRMSPx = f.RMSPx
		}
	}
	return q
}

// heightWarning says when a wheel centre stands at a height no wheel has: under
// load a small trailer's is at about 200 mm, that of a cross-country lorry on
// 14.00R20 tyres at nearly 600.
func heightWarning(p align.Position, w vision.RegisteredWheel) []string {
	if w.Center.Z >= 100 && w.Center.Z <= 650 {
		return nil
	}
	return []string{i18n.F(
		"%s: центр колеса на высоте %.0f мм над плоскостью напольной мишени — это не похоже на радиус качения. "+
			"Убедитесь, что напольная мишень лежит на полу лицом вверх и не приподнята.",
		p.Label(), w.Center.Z)}
}
