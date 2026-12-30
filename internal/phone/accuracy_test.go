package phone

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/geom"
	"github.com/AristarhUcolov/wheel-alignment/internal/simulate"
)

// feed gives the phone one batch, changed the way the test wants it.
func (r *rig) feed(p *simPhone, f frame, change func(*Sample)) {
	r.now = r.now.Add(100 * time.Millisecond)
	s := p.read(f, geom.Vec3{}, 0.1)
	if change != nil {
		change(&s)
	}
	r.last, _ = r.l.handle(r.id, phoneRequest{Samples: []Sample{s}})
}

// TestEndOfAMovementIsNotMeasured: the phone is pressed to the bar and the
// first batch after that still has some of the movement in it — too little for
// the phone to count as moving. It must not get into the reading. Before the
// middle of the batches was taken instead of all of them, 0.2 m/s² in one batch
// out of thirty was 0.04° on every wheel of the walk, and at fifteen batches,
// where the bar says "steady", 0.08°.
func TestEndOfAMovementIsNotMeasured(t *testing.T) {
	const camber = 0.7
	for _, jolt := range []float64{-0.3, -0.2, -0.1, 0.1, 0.2, 0.3} {
		r := newRig(t)
		p := typicalPhone(101, 1)
		p.noise = 0.003
		on := p.onRim(spinAxis(align.FL, camber, 0.1), true)
		r.cmd(phoneRequest{Wheel: "FL"})
		r.calibrate(p, spinAxis(align.FL, camber, 0.1))

		// Live, at the moment the phone says it is steady.
		r.shake(p, on)
		r.feed(p, on, func(s *Sample) { s.AZ += jolt })
		for i := 0; i < 40 && !r.last.Stable; i++ {
			r.feed(p, on, nil)
		}
		if got := r.l.devices[r.id].camber; !r.last.Stable || math.Abs(got-camber) > 0.02 {
			t.Errorf("jolt %+.1f m/s²: steady %v at %.3f°, true %.2f°", jolt, r.last.Stable, got, camber)
		}

		// On the walk round the car, where the reading is kept.
		r.cmd(phoneRequest{Cmd: "tour"})
		r.shake(p, on)
		r.feed(p, on, func(s *Sample) { s.AZ += jolt })
		for i := 0; i < 60 && r.last.Tour.At == 0; i++ {
			r.feed(p, on, nil)
		}
		if got := r.camber(align.FL); !got.Held || math.Abs(got.Value-camber) > 0.02 {
			t.Errorf("jolt %+.1f m/s²: %.3f° put down (held %v), true %.2f°", jolt, got.Value, got.Held, camber)
		}
	}
}

// TestReadingStartsAfterTheTurn: the time a reading is averaged over begins when
// the wheel has stopped, not a moment earlier.
func TestReadingStartsAfterTheTurn(t *testing.T) {
	w := simulate.WheelSpec{Camber: align.Deg(-0.6), Toe: align.Deg(0.05), Caster: align.Deg(6), SAI: align.Deg(12)}
	r := newRig(t)
	p := typicalPhone(171, 1)
	r.cmd(phoneRequest{Wheel: "FL"})
	r.calibrate(p, w.SpinAxis(align.FL))
	f0, k := p.onRim(w.SpinAxis(align.FL), true), w.SteeringAxis(align.FL)
	r.cmd(phoneRequest{Cmd: "caster"})
	r.hold(p, f0, 3500*time.Millisecond)
	var f frame
	for i := 1; i <= 20; i++ {
		f = rotate(f0, geom.Rodrigues(k, rad(float64(i))))
		r.now = r.now.Add(100 * time.Millisecond)
		r.last, _ = r.l.handle(r.id, phoneRequest{Samples: []Sample{p.read(f, k.Scale(10), 0.1)}})
	}
	n := 0
	for ; r.last.Step == StepCasterOut && n < 40; n++ {
		r.feed(p, f, nil)
	}
	if held := time.Duration(n) * 100 * time.Millisecond; held < holdTime*9/10 || held > holdTime+200*time.Millisecond {
		t.Errorf("the reading was taken %v after the wheel had stopped, want about %v", held, holdTime)
	}
}

// TestEndOfATurnDoesNotPullTheCaster: each reading of a sweep is taken right
// after a turn, and with the last moments of the turn averaged in, every one of
// them is pulled the way the wheel came from. One sweep does not show it for the
// phone's noise; the mean of several does.
func TestEndOfATurnDoesNotPullTheCaster(t *testing.T) {
	w := simulate.WheelSpec{Camber: align.Deg(-0.6), Toe: align.Deg(0.05), Caster: align.Deg(6), SAI: align.Deg(12)}
	const sweeps = 8
	mean := 0.0
	for seed := int64(1); seed <= sweeps; seed++ {
		r := newRig(t)
		p := typicalPhone(seed, 1)
		r.cmd(phoneRequest{Wheel: "FL"})
		r.calibrate(p, w.SpinAxis(align.FL))
		mean += (r.sweep(p, align.FL, w, 19.5, -20.5) - 6) / sweeps
	}
	if math.Abs(mean) > 0.04 {
		t.Errorf("caster is out by %+.3f° on average, over %d sweeps: that is not noise", mean, sweeps)
	}
	t.Logf("mean error over %d sweeps %+.3f°", sweeps, mean)
}

// TestTailOfATurnIsNotTheGyroscopesOffset: the wheels are still creeping to
// straight ahead when the caster measurement is started. The gyroscope's own
// offset is taken there, and what is left of the turn must not go into it: half
// a degree a second for the eight seconds of the sweep is four degrees of steer.
func TestTailOfATurnIsNotTheGyroscopesOffset(t *testing.T) {
	w := simulate.WheelSpec{Camber: align.Deg(-0.4), Toe: align.Deg(0.05), Caster: align.Deg(6), SAI: align.Deg(12)}
	k := w.SteeringAxis(align.FL)
	for _, tail := range []struct {
		name string
		rate func(sec float64) float64
	}{
		{"dies away", func(s float64) float64 { return 6 * math.Exp(-s/0.4) }},
		{"creeps on for a second and a half", func(s float64) float64 { return map[bool]float64{true: 3}[s < 1.5] }},
	} {
		r := newRig(t)
		p := typicalPhone(111, 1)
		p.noise = 0.003
		r.cmd(phoneRequest{Wheel: "FL"})
		r.calibrate(p, w.SpinAxis(align.FL))
		f0 := p.onRim(w.SpinAxis(align.FL), true)
		r.cmd(phoneRequest{Cmd: "caster"})
		for i := 0; i < 80 && r.last.Step == StepCasterZero; i++ {
			omega := k.Scale(tail.rate(float64(i) / 10))
			r.now = r.now.Add(100 * time.Millisecond)
			r.last, _ = r.l.handle(r.id, phoneRequest{Samples: []Sample{p.read(f0, omega, 0.1)}})
		}
		if r.last.Step != StepCasterOut {
			t.Errorf("%s: the straight-ahead reading is never taken: %+v", tail.name, r.last)
			continue
		}
		b := r.l.devices[r.id].gbias
		if e := geom.V(b[0], b[1], b[2]).Sub(p.gyroBias).Len(); e > 0.05 {
			t.Errorf("%s: the gyroscope's offset is out by %.2f°/s: %.1f° of steering over the sweep", tail.name, e, 8*e)
		}
	}
}

// TestSensorInThePlaneOfTheScreen: an accelerometer out by 0.3 m/s² along the
// screen and by 1.5% in the scale of each axis reads a caster of 6° as 6.3° or
// 5.7° — unless the mount calibration, which turns the phone upside down anyway,
// has measured both. Turned back by hand, the phone is never at exactly half a
// turn from where it was, and that must not matter either.
func TestSensorInThePlaneOfTheScreen(t *testing.T) {
	w := simulate.WheelSpec{Camber: align.Deg(-0.6), Toe: align.Deg(0.05), Caster: align.Deg(6), SAI: align.Deg(12)}
	worst := 0.0
	for i, c := range []struct{ by, gy, gz, skew float64 }{
		{0.3, 1.015, 0.985, 0}, {-0.3, 0.985, 1.015, 0}, {0.3, 0.985, 0.99, 6}, {-0.25, 1.01, 1.015, -8}, {0, 1, 1, 12},
	} {
		for _, sign := range []float64{1, -1} {
			r := newRig(t)
			p := typicalPhone(int64(120+i), sign)
			p.noise = 0.003
			p.bias.X, p.bias.Y, p.gain = 0.2, c.by, geom.V(1.005, c.gy, c.gz)
			on := w.SpinAxis(align.FL)
			r.cmd(phoneRequest{Wheel: "FL"})
			r.cmd(phoneRequest{Cmd: "flat"})
			r.hold(p, flatUp(), 3500*time.Millisecond)
			r.turnOver(p)
			r.hold(p, flatDown(), 3500*time.Millisecond)
			r.hold(p, p.onRim(on, true), 3500*time.Millisecond)
			down := p.onRim(on, false)
			down = rotate(down, geom.Rodrigues(down.z, rad(c.skew)))
			r.shake(p, down)
			r.hold(p, down, 3500*time.Millisecond)
			if !r.last.Mounted || r.last.Step != StepLive {
				t.Fatalf("%+v: mount calibration did not complete: %+v", c, r.last)
			}
			got := r.sweep(p, align.FL, w, 19.6, -20.4)
			if e := math.Abs(got - 6); e > 0.07 {
				t.Errorf("offset %.2f, scales %.3f and %.3f, turned back %+.0f° off, sign %+.0f: caster %.3f°, true 6°", c.by, c.gy, c.gz, c.skew, sign, got)
			} else if e > worst {
				worst = e
			}
		}
	}
	t.Logf("worst caster error %.3f°", worst)
}

// TestRoundingBrowser: Chrome hands out acceleration in steps of 0.1 m/s². The
// phone goes on working, but whatever it measures is marked as rough — on the
// phone, on the live screen, in the report, and after a restart — and what is
// measured later by something exact is not.
func TestRoundingBrowser(t *testing.T) {
	yes, no := true, false
	w := simulate.WheelSpec{Camber: align.Deg(-0.6), Toe: align.Deg(0.05), Caster: align.Deg(5), SAI: align.Deg(12)}
	p := typicalPhone(131, 1)
	p.round, p.noise = 0.1, 0.004
	r := newRig(t)
	r.cmd(phoneRequest{Wheel: "FL", Coarse: &yes})
	r.calibrate(p, w.SpinAxis(align.FL))
	r.sweep(p, align.FL, w, 19.6, -20.4)
	st := r.hold(p, p.onRim(w.SpinAxis(align.FL), true), 5*time.Second)
	if !st.Rough || !r.l.Info().Devices[0].Rough {
		t.Error("neither the phone nor the list of phones is told that the readings are rough")
	}
	f := r.hub.Frame()
	for _, k := range []string{"camber_FL", "caster_FL"} {
		if x := f.Params[k]; !x.Has || !x.Rough {
			t.Errorf("%s: %+v, want a reading marked rough", k, x)
		}
	}
	if e := math.Abs(f.Params["camber_FL"].Value + 0.6); e > 0.9 {
		t.Errorf("camber off by %.2f°: worse than rounding can make it", e)
	} else {
		t.Logf("camber off by %.2f°, caster by %.2f°", e, math.Abs(f.Params["caster_FL"].Value-5))
	}
	res, err := r.hub.Result()
	if err != nil || len(res.Warnings) == 0 || !strings.Contains(strings.Join(res.Warnings, " "), "грубо") {
		t.Errorf("the report does not say the readings are rough: %v %v", res.Warnings, err)
	}
	r.cmd(phoneRequest{Cmd: "keep"})
	kept := r.hub.Kept()
	if len(kept) != 1 || !kept[0].RoughCamber || !kept[0].RoughCaster {
		t.Errorf("the mark is not kept for a restart: %+v", kept)
	}
	h2 := newRig(t).hub
	h2.RestoreKept(kept)
	if f := h2.Frame(); !f.Params["camber_FL"].Rough || !f.Params["caster_FL"].Rough {
		t.Error("the mark is lost in a restart")
	}

	// A check on such a phone proves nothing.
	r.runCheck(p, w.SpinAxis(align.FL))
	if inf := r.l.Info().Devices[0]; inf.Check != "" {
		t.Errorf("the list says the accuracy is %q, checked with a rounded sensor", inf.Check)
	}

	// The same page in another browser: for the program, another phone.
	p.round, r.id = 0, "testphone2"
	r.cmd(phoneRequest{Wheel: "FL", Coarse: &no})
	r.calibrate(p, w.SpinAxis(align.FL))
	r.hold(p, p.onRim(w.SpinAxis(align.FL), true), 5*time.Second)
	if x := r.camber(align.FL); x.Rough || math.Abs(x.Value+0.6) > 0.03 {
		t.Errorf("an exact reading: %.3f° (true −0.60°), rough %v", x.Value, x.Rough)
	}
}

// TestBrokenConnectionDuringTheSweep: batches lost while the wheel is being
// steered are steering nobody saw. The sweep is given up with the reason; a
// batch sent twice, and batches that come late but all together, change nothing.
func TestBrokenConnectionDuringTheSweep(t *testing.T) {
	w := simulate.WheelSpec{Camber: align.Deg(-0.4), Toe: align.Deg(0.05), Caster: align.Deg(6), SAI: align.Deg(12)}
	run := func(name string, deliver func(i int, s Sample) [][]Sample) (*rig, float64) {
		r := newRig(t)
		p := typicalPhone(141, 1)
		p.noise = 0.003
		r.cmd(phoneRequest{Wheel: "FL"})
		r.calibrate(p, w.SpinAxis(align.FL))
		f0, k := p.onRim(w.SpinAxis(align.FL), true), w.SteeringAxis(align.FL)
		r.cmd(phoneRequest{Cmd: "caster"})
		n := 0
		step := func(f frame, omega geom.Vec3) {
			n++
			r.now = r.now.Add(100 * time.Millisecond)
			s := p.read(f, omega, 0.1)
			s.I = n
			for _, body := range deliver(n, s) {
				r.last, _ = r.l.handle(r.id, phoneRequest{Run: "a", Samples: body})
			}
		}
		at := func(deg float64) frame { return rotate(f0, geom.Rodrigues(k, rad(deg))) }
		steer := func(from, to, secs float64) {
			for i := 1; i <= int(secs*10); i++ {
				step(at(from+(to-from)*float64(i)/(secs*10)), k.Scale((to-from)/secs))
			}
			for i := 0; i < 25; i++ {
				step(at(to), geom.Vec3{})
			}
		}
		for i := 0; i < 35; i++ {
			step(f0, geom.Vec3{})
		}
		steer(0, 19.6, 2)
		steer(19.6, -20.4, 4)
		steer(-20.4, 0, 2)
		return r, r.hub.Frame().Params["caster_FL"].Value
	}

	_, clean := run("clean", func(_ int, s Sample) [][]Sample { return [][]Sample{{s}} })
	if math.Abs(clean-6) > 0.07 {
		t.Fatalf("nothing lost: caster %.3f°, true 6°", clean)
	}
	// The answer to every fifth request is lost on the way: the page sends the
	// batch again, together with the next one.
	var again []Sample
	_, twice := run("sent twice", func(i int, s Sample) [][]Sample {
		body := append(append([]Sample{}, again...), s)
		again = nil
		if i%5 == 0 {
			again = body
		}
		return [][]Sample{body}
	})
	if math.Abs(twice-clean) > 1e-6 {
		t.Errorf("batches sent twice were counted twice: caster %.3f°, without that %.3f°", twice, clean)
	}
	// Wi-Fi stands still for a second and a half in the middle of the turn.
	var late []Sample
	_, slow := run("late", func(i int, s Sample) [][]Sample {
		late = append(late, s)
		if i > 40 && i < 55 || i > 85 && i < 100 {
			return nil
		}
		body := late
		late = nil
		return [][]Sample{body}
	})
	if math.Abs(slow-6) > 0.07 {
		t.Errorf("batches that came late: caster %.3f°, true 6°", slow)
	}
	// And here a second of it never came.
	r, _ := run("lost", func(i int, s Sample) [][]Sample {
		if i > 40 && i <= 50 {
			return nil
		}
		return [][]Sample{{s}}
	})
	if r.hub.Frame().Params["caster_FL"].Has || !strings.Contains(r.last.Error, "угол поворота потерян") {
		t.Errorf("a second of the turn was lost: caster %+v, the phone says %q", r.hub.Frame().Params["caster_FL"], r.last.Error)
	}
	// The page itself says it missed something: the screen went off.
	r, _ = run("page asleep", func(i int, s Sample) [][]Sample {
		s.Lost = i == 45
		return [][]Sample{{s}}
	})
	if r.hub.Frame().Params["caster_FL"].Has || r.last.Error == "" {
		t.Errorf("the page slept through part of the turn: caster %+v, the phone says %q", r.hub.Frame().Params["caster_FL"], r.last.Error)
	}
}

// TestLateBatchesKeepTheirTime: three seconds of stillness that come in one
// piece are three seconds of stillness.
func TestLateBatchesKeepTheirTime(t *testing.T) {
	r := newRig(t)
	p := typicalPhone(151, 1)
	r.cmd(phoneRequest{Wheel: "FL"})
	r.cmd(phoneRequest{Cmd: "flat"})
	r.now = r.now.Add(4 * time.Second)
	var body []Sample
	for i := 1; i <= 40; i++ {
		s := p.read(flatUp(), geom.Vec3{}, 0.1)
		s.I = i
		body = append(body, s)
	}
	if st := r.cmd(phoneRequest{Run: "a", Samples: body}); st.Step != StepFlatDown {
		t.Errorf("four seconds on the table sent at once: still at %s", st.Step)
	}
}

// TestLateRequestUndoesNothing: Wi-Fi went away without a word, the page gave
// up on its request and asked again, and the first request got through in the
// end — after the person had moved the phone to the other wheel and started on
// the caster.
func TestLateRequestUndoesNothing(t *testing.T) {
	r := newRig(t)
	p := typicalPhone(29, 1)
	r.cmd(phoneRequest{Wheel: "FL", Run: "a", N: 1})
	r.calibrate(p, spinAxis(align.FL, -0.8, 0.1))
	r.cmd(phoneRequest{Wheel: "FR", Run: "a", N: 3})
	if st := r.cmd(phoneRequest{Wheel: "FR", Cmd: "caster", Run: "a", N: 4}); st.Step != StepCasterZero {
		t.Fatalf("the caster has not started: %s, %s", st.Step, st.Error)
	}
	st := r.cmd(phoneRequest{Wheel: "FL", Cmd: "flat", Run: "a", N: 2})
	if st.Wheel != "FR" || st.Step != StepCasterZero {
		t.Errorf("a request that came late moved the phone to %s, step %s", st.Wheel, st.Step)
	}
	// The page opened anew counts from one again, and an old page not at all.
	if st := r.cmd(phoneRequest{Wheel: "RL", Run: "b", N: 1}); st.Wheel != "RL" {
		t.Errorf("a page opened anew is not listened to: the wheel is still %s", st.Wheel)
	}
	if st := r.cmd(phoneRequest{Wheel: "RR"}); st.Wheel != "RR" {
		t.Errorf("a page that does not number its requests is not listened to: the wheel is still %s", st.Wheel)
	}
}

// TestCalibrationOfAnEarlierVersion: it says nothing of the sensor's error along
// the screen, which caster depends on. The phone measures all the same, and
// suggests doing that step again.
func TestCalibrationOfAnEarlierVersion(t *testing.T) {
	r := newRig(t)
	p := typicalPhone(31, 1)
	r.cmd(phoneRequest{Wheel: "FL"})
	r.calibrate(p, spinAxis(align.FL, -0.8, 0.1))
	if st := r.cmd(phoneRequest{Cmd: "caster"}); st.Step != StepCasterZero || st.Warn != "" {
		t.Errorf("a phone calibrated just now: step %s, %q", st.Step, st.Warn)
	}
	r.cmd(phoneRequest{Cmd: "cancel"})
	c := &r.l.devices[r.id].Cal
	c.BiasX, c.BiasY, c.GainXY, c.GainZ = 0, 0, 0, 0
	if st := r.cmd(phoneRequest{Cmd: "caster"}); st.Step != StepCasterZero || st.Warn == "" {
		t.Errorf("a calibration of an earlier version: step %s, %q", st.Step, st.Warn)
	}
}
