package phone

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/geom"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/live"
)

// put presses the phone on a wheel whose rim face stands at camber, after
// carrying it there for walk.
func (r *rig) put(p *simPhone, w align.Position, camber float64, walk time.Duration) PhoneState {
	f := p.onRim(spinAxis(w, camber, 0.1), true)
	for t := time.Duration(0); t < walk; t += 500 * time.Millisecond {
		r.shake(p, f)
	}
	return r.hold(p, f, 3500*time.Millisecond)
}

func (r *rig) camber(w align.Position) live.ParamLive {
	return r.hub.Frame().Params["camber_"+w.String()]
}

// TestTour: one phone goes round the car twice, half a wheel turn apart, with
// nobody pressing anything between the wheels. After the first lap every wheel
// carries its rim's runout; after the second the runout is gone.
func TestTour(t *testing.T) {
	r := newRig(t)
	p := typicalPhone(21, 1)
	r.cmd(phoneRequest{Wheel: "FL"})
	r.calibrate(p, spinAxis(align.FL, -0.8, 0.1))

	camber := map[align.Position]float64{align.FL: -0.8, align.FR: -0.35, align.RR: -1.3, align.RL: -1.6}
	runout := map[align.Position]float64{align.FL: 0.3, align.FR: -0.25, align.RR: 0.15, align.RL: 0.4}
	order := []align.Position{align.FL, align.FR, align.RR, align.RL}

	st := r.cmd(phoneRequest{Cmd: "tour"})
	for lap, sign := range []float64{1, -1} {
		if lap == 1 {
			if st.Tour == nil || !st.Tour.Second {
				t.Fatalf("no second lap offered after the first: %+v", st.Tour)
			}
			st = r.cmd(phoneRequest{Cmd: "tour_again"})
		}
		for i, w := range order {
			if st.Step != StepTour || st.Wheel != w.String() || st.Tour.At != i || st.Tour.Lap != lap+1 {
				t.Fatalf("lap %d, wheel %d: the phone is sent to %s (%s, %+v), want %s", lap+1, i+1, st.Wheel, st.Step, st.Tour, w)
			}
			// The page still names the wheel it knows; the walk is not its to steer.
			r.cmd(phoneRequest{Wheel: "FL"})
			st = r.put(p, w, camber[w]+sign*runout[w], 5*time.Second)
			if r.last.Error != "" {
				t.Fatalf("lap %d, %s: %s", lap+1, w, r.last.Error)
			}
			want := camber[w] + runout[w]
			if lap == 1 {
				want = camber[w]
			}
			if x := r.camber(w); !x.Held || math.Abs(x.Value-want) > 0.05 {
				t.Errorf("lap %d, %s: recorded %.3f° (held %v), want %.2f°", lap+1, w, x.Value, x.Held, want)
			}
		}
		if st.Step != StepLive || !st.Kept || !st.Tour.Ended {
			t.Fatalf("lap %d is over, but the phone is at %s, kept %v, %+v", lap+1, st.Step, st.Kept, st.Tour)
		}
	}
	if st.Tour.Second {
		t.Error("a third lap is offered")
	}

	// The phone is taken off the last wheel and put in a pocket: nothing it
	// feels there reaches the car.
	before := r.camber(align.RL).Value
	r.shake(p, flatUp())
	r.hold(p, p.onRim(spinAxis(align.RL, 6, 0), true), 5*time.Second)
	if x := r.camber(align.RL); x.Value != before || !x.Held {
		t.Errorf("a phone taken away changed the recorded camber from %.3f to %.3f", before, x.Value)
	}

	// Measuring on from there is live again, with the runout found on the walk.
	st = r.cmd(phoneRequest{Wheel: "RL", Cmd: "resume"})
	if st.Runout == nil || math.Abs(*st.Runout-runout[align.RL]) > 0.05 {
		t.Errorf("the runout found on the walk is not used: %v", st.Runout)
	}
	r.shake(p, p.onRim(spinAxis(align.RL, -0.5-runout[align.RL], 0), true))
	r.hold(p, p.onRim(spinAxis(align.RL, -0.5-runout[align.RL], 0), true), 5*time.Second)
	if x := r.camber(align.RL); x.Held || math.Abs(x.Value+0.5) > 0.05 {
		t.Errorf("live camber after the walk %.3f° (held %v), want −0.50°", x.Value, x.Held)
	}
}

// TestNoteFollowsTheLanguage: when the language is changed in the middle of the
// walk, what was recorded before is told in the new one too.
func TestNoteFollowsTheLanguage(t *testing.T) {
	defer i18n.Set(i18n.Current())
	i18n.Set(i18n.RU)
	r := newRig(t)
	p := typicalPhone(23, 1)
	r.cmd(phoneRequest{Wheel: "FL"})
	r.calibrate(p, spinAxis(align.FL, -0.8, 0.1))
	r.cmd(phoneRequest{Cmd: "tour"})
	if st := r.put(p, align.FL, -0.8, 5*time.Second); st.Tour == nil || !strings.HasPrefix(st.Tour.Note, "Записано: Переднее левое") {
		t.Fatalf("after the first wheel: %+v", st.Tour)
	}
	i18n.Set(i18n.EN)
	if st := r.cmd(phoneRequest{}); !strings.HasPrefix(st.Tour.Note, "Recorded: Front left") {
		t.Errorf("in English the note is %q", st.Tour.Note)
	}
}

// TestTourTakesNothingOnTheWay: a phone put down between two wheels, or still
// on the wheel it has just read, is not on the next wheel.
func TestTourTakesNothingOnTheWay(t *testing.T) {
	r := newRig(t)
	p := typicalPhone(22, -1)
	r.cmd(phoneRequest{Wheel: "FL"})
	r.calibrate(p, spinAxis(align.FL, 0, 0))
	r.cmd(phoneRequest{Cmd: "tour"})

	on := p.onRim(spinAxis(align.FL, -0.5, 0), true)
	r.hold(p, on, 3500*time.Millisecond)
	st := r.hold(p, on, 20*time.Second) // nobody took it off
	if st.Tour.At != 1 || r.camber(align.FR).Has {
		t.Fatalf("a phone left on the first wheel was read as the second: %+v", st.Tour)
	}
	r.shake(p, flatUp())
	st = r.hold(p, flatUp(), 10*time.Second) // put down on a box
	if st.Tour.At != 1 || r.camber(align.FR).Has {
		t.Fatalf("a phone lying on a box was read as a wheel: %+v", st.Tour)
	}
	if st.Error == "" {
		t.Error("the phone does not say what is wrong with lying flat")
	}
	r.shake(p, flatUp())
	if r.last, _ = r.l.handle(r.id, phoneRequest{Samples: []Sample{p.read(on, geom.Vec3{}, 0.1)}}); r.last.Error != "" {
		t.Errorf("the phone is moving again but still complains: %s", r.last.Error)
	}
	st = r.hold(p, p.onRim(spinAxis(align.FR, 20, 0), true), 10*time.Second) // leaning on the bumper
	if st.Tour.At != 1 {
		t.Fatal("a phone at 20° was read as a wheel")
	}
	if st = r.put(p, align.FR, -0.2, 1*time.Second); st.Tour.At != 2 {
		t.Fatalf("the second wheel was not read: %+v (%s)", st.Tour, st.Error)
	}
}

// TestTourWheelAgain: a reading that went wrong is taken again by pointing at
// its wheel, and the walk goes on to the wheels still to do.
func TestTourWheelAgain(t *testing.T) {
	r := newRig(t)
	p := typicalPhone(23, 1)
	r.cmd(phoneRequest{Wheel: "FL"})
	r.calibrate(p, spinAxis(align.FL, 0, 0))
	r.cmd(phoneRequest{Cmd: "tour"})
	r.put(p, align.FL, -3, 0) // not pressed home
	st := r.put(p, align.FR, -0.2, 5*time.Second)
	if st.Wheel != "RR" {
		t.Fatalf("after two wheels the phone is sent to %s", st.Wheel)
	}
	if st = r.cmd(phoneRequest{Cmd: "tour_to", Wheel: "FL"}); st.Wheel != "FL" || st.Tour.At != 1 {
		t.Fatalf("asked for FL again, got %s, %+v", st.Wheel, st.Tour)
	}
	st = r.put(p, align.FL, -0.6, 0) // the phone is there already
	if x := r.camber(align.FL); math.Abs(x.Value+0.6) > 0.05 {
		t.Errorf("FL taken again reads %.3f°, want −0.60°", x.Value)
	}
	if st.Wheel != "RR" || st.Tour.At != 2 {
		t.Errorf("after taking FL again the walk goes to %s, %+v; want RR", st.Wheel, st.Tour)
	}
}

// TestTourOfOneAxle: a job on the front axle alone sends the phone round two
// wheels.
func TestTourOfOneAxle(t *testing.T) {
	r := newRig(t)
	r.hub.Configure(live.Config{Scope: live.ScopeRear})
	p := typicalPhone(24, 1)
	r.cmd(phoneRequest{Wheel: "FL"})
	r.calibrate(p, spinAxis(align.FL, 0, 0))
	st := r.cmd(phoneRequest{Cmd: "tour"})
	if st.Tour.Of != 2 || st.Wheel != "RR" {
		t.Fatalf("a job on the rear axle: %+v, first wheel %s", st.Tour, st.Wheel)
	}
	r.put(p, align.RR, -1, 0)
	if st = r.put(p, align.RL, -1, 5*time.Second); !st.Tour.Ended {
		t.Errorf("two wheels done, the walk goes on: %+v", st.Tour)
	}
	for _, w := range st.Wheels {
		if w.InJob != strings.HasPrefix(w.Wheel, "R") {
			t.Errorf("%s in the job: %v", w.Wheel, w.InJob)
		}
	}
}

// TestOneFigureEverywhere: the big number on the phone, the tile of the same
// wheel above it and the big screen agree at every moment, also while the
// adjuster is being turned.
func TestOneFigureEverywhere(t *testing.T) {
	r := newRig(t)
	p := typicalPhone(27, 1)
	r.cmd(phoneRequest{Wheel: "FL"})
	r.calibrate(p, spinAxis(align.FL, 0, 0))
	r.shake(p, p.onRim(spinAxis(align.FL, -0.5, 0), true))
	compared := 0
	for i := 0; i < 40; i++ {
		c := -0.5 + 0.03*float64(min(i, 20)) // turned, then left alone
		st := r.hold(p, p.onRim(spinAxis(align.FL, c, 0), true), 200*time.Millisecond)
		desk := r.camber(align.FL)
		if st.Camber == nil || !desk.Has {
			continue
		}
		compared++
		for _, w := range st.Wheels {
			if w.Wheel == "FL" && (w.Camber == nil || *w.Camber != *st.Camber || w.Status != st.Status) {
				t.Fatalf("the phone shows %.4f° (%s), its wheel tile %v (%s)", *st.Camber, st.Status, w.Camber, w.Status)
			}
		}
		if math.Abs(*st.Camber-desk.Value) > 1e-4 {
			t.Fatalf("the phone shows %.4f°, the big screen %.4f°", *st.Camber, desk.Value)
		}
	}
	if compared < 30 {
		t.Errorf("only %d readings to compare", compared)
	}
}

// TestAdjustedWheelIsNotAveraged: a wheel worked on between the laps has a new
// camber; averaging it with the old one would record something the car never
// had.
func TestAdjustedWheelIsNotAveraged(t *testing.T) {
	r := newRig(t)
	r.hub.Configure(live.Config{Scope: live.ScopeFront})
	p := typicalPhone(25, 1)
	r.cmd(phoneRequest{Wheel: "FL"})
	r.calibrate(p, spinAxis(align.FL, 0, 0))
	r.cmd(phoneRequest{Cmd: "tour"})
	r.put(p, align.FL, -1, 0)
	r.put(p, align.FR, -1, 5*time.Second)

	r.cmd(phoneRequest{Wheel: "FL"})
	r.cmd(phoneRequest{Cmd: "resume"})
	r.put(p, align.FL, -0.4, 1*time.Second)
	r.cmd(phoneRequest{Cmd: "tour_again"})
	r.put(p, align.FL, -0.4, 0)
	st := r.put(p, align.FR, -1, 5*time.Second)
	if x := r.camber(align.FL); math.Abs(x.Value+0.4) > 0.05 {
		t.Errorf("the adjusted wheel is recorded at %.3f°, it stands at −0.40°", x.Value)
	}
	if strings.Contains(st.Prompt, "биение") {
		t.Errorf("claims the runout is out of every wheel: %q", st.Prompt)
	}
}

// TestKeepAndComeBack: "record" on one wheel, a look at another, and back —
// the record is shown, and nothing is measured over it until asked.
func TestKeepAndComeBack(t *testing.T) {
	r := newRig(t)
	p := typicalPhone(26, 1)
	r.cmd(phoneRequest{Wheel: "FL"})
	r.calibrate(p, spinAxis(align.FL, 0, 0))

	// Too early: the phone is moving. The refusal must stay long enough to be
	// read, though the page asks ten times a second.
	r.shake(p, p.onRim(spinAxis(align.FL, -0.7, 0), true))
	if _, err := r.l.handle(r.id, phoneRequest{Cmd: "keep"}); err == nil {
		t.Fatal("a moving reading was recorded")
	}
	if st := r.hold(p, p.onRim(spinAxis(align.FL, -0.7, 0), true), time.Second); st.Error == "" {
		t.Error("the refusal is gone within a second")
	}
	if st := r.hold(p, p.onRim(spinAxis(align.FL, -0.7, 0), true), 6*time.Second); st.Error != "" {
		t.Errorf("the refusal stays for good: %s", st.Error)
	}

	st := r.cmd(phoneRequest{Cmd: "keep"})
	if !st.Kept {
		t.Fatalf("not recorded: %+v", st)
	}
	r.hold(p, p.onRim(spinAxis(align.FL, 4, 0), true), 5*time.Second) // carried away
	if x := r.camber(align.FL); !x.Held || math.Abs(x.Value+0.7) > 0.05 {
		t.Errorf("recorded −0.70°, the screen shows %.3f° (held %v)", x.Value, x.Held)
	}

	if st = r.cmd(phoneRequest{Wheel: "RL"}); st.Kept {
		t.Error("a wheel with nothing on record comes up as recorded")
	}
	r.hold(p, p.onRim(spinAxis(align.RL, -1.5, 0), true), 5*time.Second)
	if st = r.cmd(phoneRequest{Wheel: "FL"}); !st.Kept {
		t.Error("coming back to a recorded wheel would measure over it at once")
	}
	r.hold(p, flatUp(), time.Second)
	r.hold(p, p.onRim(spinAxis(align.FL, 3, 0), true), 5*time.Second)
	if x := r.camber(align.FL); math.Abs(x.Value+0.7) > 0.05 {
		t.Errorf("looking at a recorded wheel changed it to %.3f°", x.Value)
	}
	r.cmd(phoneRequest{Cmd: "resume"})
	r.hold(p, p.onRim(spinAxis(align.FL, -0.2, 0), true), 5*time.Second)
	if x := r.camber(align.FL); x.Held || math.Abs(x.Value+0.2) > 0.05 {
		t.Errorf("measuring on: %.3f° (held %v), want −0.20° live", x.Value, x.Held)
	}
}

// TestTourNeedsCalibration: the walk is refused before the phone is ready, and
// a new car forgets it.
func TestTourNeedsCalibration(t *testing.T) {
	r := newRig(t)
	r.cmd(phoneRequest{Wheel: "FL"})
	if _, err := r.l.handle(r.id, phoneRequest{Cmd: "tour"}); err == nil {
		t.Error("an uncalibrated phone set off round the car")
	}
	p := typicalPhone(27, 1)
	r.calibrate(p, spinAxis(align.FL, 0, 0))
	r.cmd(phoneRequest{Cmd: "tour"})
	r.put(p, align.FL, -1, 0)
	r.l.NewCar()
	if st := r.cmd(phoneRequest{}); st.Step != StepLive || st.Tour != nil || st.Kept {
		t.Errorf("after a new car: %s, %+v, kept %v", st.Step, st.Tour, st.Kept)
	}
}
