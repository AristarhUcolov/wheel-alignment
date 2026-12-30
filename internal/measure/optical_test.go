package measure_test

import (
	"errors"
	"math"
	"testing"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/geom"
	"github.com/AristarhUcolov/wheel-alignment/internal/measure"
	"github.com/AristarhUcolov/wheel-alignment/internal/simulate"
	"github.com/AristarhUcolov/wheel-alignment/internal/vision"
)

// seenFrom is the car as a camera places it: in the frame of a floor board that
// lies at any angle to the car, with spin axes that point either way.
func seenFrom(veh simulate.Vehicle, turn float64, ps ...align.Position) map[align.Position]vision.RegisteredWheel {
	r, t := geom.Rodrigues(geom.V(0, 0, 1), geom.Rad(turn)), geom.V(700, -1300, 0)
	out := map[align.Position]vision.RegisteredWheel{}
	for i, p := range ps {
		w := veh.Wheels[p]
		axis := r.MulVec(w.SpinAxis(p))
		if i%2 == 1 {
			axis = axis.Neg()
		}
		out[p] = vision.RegisteredWheel{Axis: axis, Center: r.MulVec(w.Center).Add(t), Used: 5}
	}
	return out
}

// TestOneAxleByCamera: two wheels are enough for camber and total toe, however
// the floor board lies and even when one hub stands further back; a toe for
// each of them is not to be had, and is not given.
func TestOneAxleByCamera(t *testing.T) {
	veh := simulate.Nominal()
	fl := veh.Wheels[align.FL]
	fl.Center.X -= 18 // set back
	veh.Wheels[align.FL] = fl

	for _, front := range []bool{true, false} {
		l, r := align.RL, align.RR
		if front {
			l, r = align.FL, align.FR
		}
		for _, turn := range []float64{0, 37, 90, 180, -140} {
			res, err := measure.OpticalSession{Wheels: seenFrom(veh, turn, l, r), RimDiameterMM: align.Inches(16)}.Axle(front)
			if err != nil {
				t.Fatal(err)
			}
			mine, other := res.Rear, res.Front
			if front {
				mine, other = other, mine
			}
			want := (veh.Wheels[l].Toe + veh.Wheels[r].Toe).Deg()
			if mine.NoTotalToe || math.Abs(mine.TotalToe.Deg()-want) > 1e-6 {
				t.Errorf("front %v, board at %v°: total toe %.4f° (missing: %v), want %.4f°", front, turn, mine.TotalToe.Deg(), mine.NoTotalToe, want)
			}
			if !other.NoTotalToe || !res.NoThrust || len(res.Wheels) != 2 {
				t.Errorf("front %v: the result speaks of what was not measured: %+v", front, res)
			}
			for _, p := range []align.Position{l, r} {
				w := res.Wheels[p.String()]
				if d := w.Camber.Deg() - veh.Wheels[p].Camber.Deg(); math.Abs(d) > 1e-6 {
					t.Errorf("%s, board at %v°: camber off by %.4f°", p, turn, d)
				}
				if !w.NoToe {
					t.Errorf("%s: was given a toe of its own", p)
				}
			}
		}
	}

	_, err := measure.OpticalSession{Wheels: seenFrom(veh, 0, align.FL)}.Axle(true)
	if !errors.Is(err, align.ErrMissingWheel) {
		t.Errorf("one wheel of the axle: %v", err)
	}
	same := seenFrom(veh, 0, align.FL, align.FR)
	same[align.FR] = same[align.FL]
	if _, err := (measure.OpticalSession{Wheels: same}).Axle(true); err == nil {
		t.Error("the same wheel twice was taken for an axle")
	}
}
