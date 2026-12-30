package live

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/specs"
)

// stream sends camber from a phone standing still for d.
func stream(h *Hub, c *fakeClock, w align.Position, v float64, d time.Duration) {
	for t := time.Duration(0); t < d; t += 100 * time.Millisecond {
		_ = h.Push(Input{Wheel: w, Camber: f(v), Source: "phone:x"})
		c.add(100 * time.Millisecond)
	}
}

// TestReadingSurvivesTakingThePhoneAway: a phone reads −0.80° on a wheel, is
// pulled off — which tips it by degrees — and carried to the next one. What the
// wheel measured is −0.80°, not the last thing the phone felt in the hand.
func TestReadingSurvivesTakingThePhoneAway(t *testing.T) {
	h, c := newTestHub()
	stream(h, c, align.FL, -0.8, 3*time.Second)
	for i := 0; i < 5; i++ {
		_ = h.Push(Input{Wheel: align.FL, Camber: f(-0.8 + float64(i)), Source: "phone:x"})
		c.add(100 * time.Millisecond)
	}
	stream(h, c, align.FR, -0.4, 5*time.Second)

	p := h.Frame().Params["camber_FL"]
	if !p.Has || !near(p.Value, -0.8, 0.005) {
		t.Errorf("the wheel left behind shows %.3f°, it measured −0.80°", p.Value)
	}
	if !p.Held || p.Stale || !p.Stable {
		t.Errorf("the wheel left behind: held %v, stale %v, stable %v — want a finished reading", p.Held, p.Stale, p.Stable)
	}
	if p.AgeS < 4 {
		t.Errorf("a reading taken some 5 s ago is %.0f s old", p.AgeS)
	}
	res, err := h.Result()
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Wheels["FL"].Camber.Deg(); !near(got, -0.8, 0.005) {
		t.Errorf("the report has %.3f° for the wheel left behind", got)
	}
}

// TestNeverSettledStaysStale: a stream that never came to rest has no reading
// to fall back on, and must keep saying so.
func TestNeverSettledStaysStale(t *testing.T) {
	h, c := newTestHub()
	for i := 0; i < 20; i++ {
		_ = h.Push(Input{Wheel: align.RL, Camber: f(0.1 * float64(i)), Source: "phone:x"})
		c.add(100 * time.Millisecond)
	}
	c.add(5 * time.Second)
	if p := h.Frame().Params["camber_RL"]; !p.Stale || p.Held || p.Stable {
		t.Errorf("a reading that never settled: stale %v, held %v, stable %v", p.Stale, p.Held, p.Stable)
	}
}

// TestHold: "keep" puts down the value the reading stood at, even though the
// finger that pressed the button nudged the phone; it refuses a moving reading
// and somebody else's.
func TestHold(t *testing.T) {
	h, c := newTestHub()
	if _, err := h.Hold("phone:x", align.FL); !errors.Is(err, ErrNotSettled) {
		t.Errorf("nothing measured yet, but Hold returned %v", err)
	}
	stream(h, c, align.FL, 0.6, 3*time.Second)
	_ = h.Push(Input{Wheel: align.FL, Camber: f(1.4), Source: "phone:x"}) // the nudge
	c.add(100 * time.Millisecond)
	if _, err := h.Hold("phone:y", align.FL); err == nil {
		t.Error("one phone kept another one's reading")
	}
	v, err := h.Hold("phone:x", align.FL)
	if err != nil || !near(v, 0.6, 0.005) {
		t.Fatalf("Hold = %.3f, %v; want 0.60", v, err)
	}
	if p := h.Frame().Params["camber_FL"]; !near(p.Value, 0.6, 0.005) || !p.Held {
		t.Errorf("after Hold the screen shows %.3f°, held %v", p.Value, p.Held)
	}

	// A new measurement on the same wheel replaces the kept one.
	stream(h, c, align.FL, 0.1, 3*time.Second)
	if p := h.Frame().Params["camber_FL"]; !near(p.Value, 0.1, 0.005) || p.Held {
		t.Errorf("a fresh stream shows %.3f°, held %v; want 0.10 live", p.Value, p.Held)
	}

	// Long after the reading last stood still there is nothing to keep.
	for i := 0; i < 50; i++ {
		_ = h.Push(Input{Wheel: align.FL, Camber: f(0.1 + 0.1*float64(i%2)*float64(i)), Source: "phone:x"})
		c.add(100 * time.Millisecond)
	}
	if _, err := h.Hold("phone:x", align.FL); !errors.Is(err, ErrNotSettled) {
		t.Errorf("a reading in motion was kept: %v", err)
	}
}

// TestKeptReadingsComeBack: finished readings go into the job file and are put
// back after a restart, with their age; typed-in ones and the demonstration's
// are not the hub's to keep.
func TestKeptReadingsComeBack(t *testing.T) {
	h, c := newTestHub()
	var told atomic.Int32
	h.OnKept(func() { told.Add(1) })
	_ = h.Push(Input{Wheel: align.FL, Camber: f(-0.7), Keep: true, Source: "phone:x"})
	sai := 12.5
	_ = h.PushSweep(SweepInput{Wheel: align.FR, Caster: 4.25, SAI: &sai, Source: "phone:x"})
	_ = h.Push(Input{Wheel: align.RL, Camber: f(-1.1), Instant: true, Source: "manual"})
	_ = h.PushSweep(SweepInput{Wheel: align.FL, Caster: 1, Source: SimSource})
	for i := 0; i < 100 && told.Load() < 2; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	if told.Load() != 2 {
		t.Errorf("OnKept was called %d times for one kept reading and one real sweep", told.Load())
	}

	c.add(90 * time.Second)
	list := h.Kept("manual")
	if len(list) != 2 {
		t.Fatalf("kept: %+v, want FL's camber and FR's caster", list)
	}

	again, c2 := newTestHub()
	c2.t = c.t.Add(time.Hour)
	again.RestoreKept(list)
	fr := again.Frame()
	if p := fr.Params["camber_FL"]; !p.Held || !near(p.Value, -0.7, 1e-9) || !near(p.AgeS, 3690, 2) {
		t.Errorf("restored camber: %+v", p)
	}
	if p := fr.Params["caster_FR"]; !p.Has || !near(p.Value, 4.25, 1e-9) {
		t.Errorf("restored caster: %+v", p)
	}
	if p := fr.Params["sai_FR"]; !p.Has || !near(p.Value, 12.5, 1e-9) {
		t.Errorf("restored SAI: %+v", p)
	}
	for _, k := range []string{"camber_RL", "caster_FL"} {
		if fr.Params[k].Has {
			t.Errorf("%s came back though it is not the hub's to keep", k)
		}
	}
}

// TestTotalToeAcrossTheAxle: toe taken with a tape across the car is one number
// for the axle. It is graded and printed as such, it does not pretend to know
// either wheel, and two wheels measured one by one say more and win.
func TestTotalToeAcrossTheAxle(t *testing.T) {
	h, _ := newTestHub()
	h.Configure(Config{Limits: guidance(t), RimDiameterMM: align.Inches(15)})
	if err := h.PushTotalToe(true, 0.2, "manual"); err != nil {
		t.Fatal(err)
	}
	fr := h.Frame()
	p := fr.Params["front_total_toe"]
	if !p.Has || !near(p.Value, 0.2, 1e-9) || !p.Stable || p.Spec == nil {
		t.Fatalf("total toe from a tape: %+v", p)
	}
	for _, k := range []string{"toe_FL", "toe_FR", "thrust_angle"} {
		if fr.Params[k].Has {
			t.Errorf("%s was made up from the axle's total", k)
		}
	}
	res, err := h.Result()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, x := range specs.Compare(res, guidance(t)).Params {
		if x.Key == "front_total_toe" {
			found = near(x.Measured.Deg(), 0.2, 1e-9) && x.Status == p.Status
		} else {
			t.Errorf("the report lists %s, only the front total toe was measured", x.Key)
		}
	}
	if !found {
		t.Error("the axle's total toe is missing from the report, or graded differently")
	}

	pushAll(h, [4]float64{}, [4]float64{0.05, 0.08, 0.1, 0.1}, true, "manual")
	if got := h.Frame().Params["front_total_toe"].Value; !near(got, 0.13, 1e-6) {
		t.Errorf("both wheels measured, but the total is still %.3f° (want 0.13)", got)
	}
	h.ClearTotalToe(true, "manual")
	h.ClearWheel("manual", align.FL, WhatToe)
	if h.Frame().Params["front_total_toe"].Has {
		t.Error("the total toe stayed after it was cleared")
	}
	if err := h.PushTotalToe(false, 45, "manual"); !errors.Is(err, ErrImplausible) {
		t.Errorf("45° of total toe: %v", err)
	}
}

// TestAxleSeenByCamera: the camera goes on sending the sum of an axle's toes. It
// settles and stays when the camera is taken away, it takes the place of what
// the strings said of that axle before, and it is there after a restart.
func TestAxleSeenByCamera(t *testing.T) {
	h, c := newTestHub()
	pushAll(h, [4]float64{}, [4]float64{0.3, 0.3, 0.1, 0.1}, true, "manual")
	send := func(v float64) {
		if err := h.StreamTotalToe(true, v, "camera"); err != nil {
			t.Fatal(err)
		}
		c.add(250 * time.Millisecond)
	}
	send(0.12)
	if p := h.Frame().Params["front_total_toe"]; !p.Has || p.Stable || !near(p.Value, 0.12, 1e-6) {
		t.Errorf("the first frame of the camera: %+v", p)
	}
	for i := 0; i < 12; i++ {
		send(0.12)
	}
	c.add(time.Minute)
	fr := h.Frame()
	if p := fr.Params["front_total_toe"]; !p.Held || !p.Stable || p.Stale || !near(p.Value, 0.12, 1e-6) || p.AgeS < 59 {
		t.Errorf("a minute after the camera has gone: %+v", p)
	}
	if fr.Params["toe_FL"].Has || !fr.Params["toe_RL"].Has {
		t.Error("the camera's axle still has the strings' toe, or the other axle has lost it")
	}

	list := h.Kept("manual")
	if len(list) != 1 || list[0].Axle != ScopeFront || list[0].TotalToe == nil {
		t.Fatalf("kept: %+v, want the axle's total toe", list)
	}
	again, c2 := newTestHub()
	c2.t = c.t
	pushAll(again, [4]float64{}, [4]float64{0.3, 0.3, 0.1, 0.1}, true, "manual")
	again.RestoreKept(list)
	fr = again.Frame()
	if p := fr.Params["front_total_toe"]; !p.Held || !near(p.Value, 0.12, 1e-6) || fr.Params["toe_FL"].Has {
		t.Errorf("after a restart: %+v, the left wheel has toe: %v", p, fr.Params["toe_FL"].Has)
	}
}

// TestDemonstrationLeavesTheCarAlone: the demonstration car takes over the
// screen, but the car on the stand is still there when it is switched off, with
// what its phone went on sending in the meantime.
func TestDemonstrationLeavesTheCarAlone(t *testing.T) {
	h, c := newTestHub()
	_ = h.Push(Input{Wheel: align.FL, Camber: f(-0.7), Keep: true, Source: "phone:x"})
	_ = h.Push(Input{Wheel: align.RL, Toe: f(0.12), Instant: true, Source: "manual"})
	_ = h.PushTotalToe(true, 0.2, "manual")
	_ = h.PushSweep(SweepInput{Wheel: align.FR, Caster: 4, Source: "phone:x"})

	pushAll(h, [4]float64{3, 3, 3, 3}, [4]float64{1, 1, 1, 1}, false, SimSource)
	_ = h.PushSweep(SweepInput{Wheel: align.FR, Caster: 9, Source: SimSource})
	stream(h, c, align.RR, -1.1, 3*time.Second)
	fr := h.Frame()
	if fr.Params["camber_FL"].Value != 3 || fr.Params["caster_FR"].Value != 9 {
		t.Errorf("the demonstration is not on the screen: camber %v, caster %v", fr.Params["camber_FL"].Value, fr.Params["caster_FR"].Value)
	}
	if !h.OnRecord("phone:x", align.FL) || h.CarFrame().Params["camber_FL"].Value != -0.7 {
		t.Error("a phone on the real car is told about the demonstration's")
	}

	h.Clear(SimSource)
	fr = h.Frame()
	for k, want := range map[string]float64{"camber_FL": -0.7, "toe_RL": 0.12, "front_total_toe": 0.2, "caster_FR": 4, "camber_RR": -1.1} {
		if p := fr.Params[k]; !p.Has || !near(p.Value, want, 0.005) {
			t.Errorf("after the demonstration %s is %.3f (has %v), want %.2f", k, p.Value, p.Has, want)
		}
	}
	if fr.Measured != 5 {
		t.Errorf("%d readings after the demonstration, there were 5", fr.Measured)
	}
}

// TestPrintedToeStaysAsPrinted: alignment machines print front toe relative to
// the thrust line. Typed in from such a sheet it must show as printed, and the
// report must agree — while string-line toe on the same car is shifted.
func TestPrintedToeStaysAsPrinted(t *testing.T) {
	h, _ := newTestHub()
	for p, v := range map[align.Position]float64{align.RL: 0.3, align.RR: 0.1} {
		_ = h.Push(Input{Wheel: p, Toe: f(v), Instant: true, Source: "printout"})
	}
	_ = h.Push(Input{Wheel: align.FL, Toe: f(0.05), ToeFromThrust: true, Instant: true, Source: "printout"})
	_ = h.Push(Input{Wheel: align.FR, Toe: f(0.05), Instant: true, Source: "manual"})
	fr := h.Frame()
	if got := fr.Params["toe_FL"].Value; !near(got, 0.05, 1e-6) {
		t.Errorf("printed toe +0.05° shows as %.3f°", got)
	}
	if got := fr.Params["toe_FR"].Value; !near(got, 0.15, 1e-6) { // thrust +0.1° to the right
		t.Errorf("string toe +0.05° with a thrust of +0.10° shows as %.3f°, want +0.15°", got)
	}
	res, err := h.Result()
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Wheels["FL"]; !near(got.ToeThrust.Deg(), 0.05, 1e-9) || !near(got.ToeGeometric.Deg(), 0.15, 1e-9) {
		t.Errorf("the report has FL toe %.3f° from the thrust line, %.3f° from the centreline", got.ToeThrust.Deg(), got.ToeGeometric.Deg())
	}
}

// TestSlowCameraSettles: a camera on an old laptop gives a frame every 0.7 s.
// Standing still it must be reported as settled, and stay on record when the
// camera is turned to the next wheel.
func TestSlowCameraSettles(t *testing.T) {
	h, c := newTestHub()
	for i := 0; i < 6; i++ {
		_ = h.Push(Input{Wheel: align.FL, Camber: f(-0.5), Toe: f(0.1), Source: "camera-live"})
		c.add(700 * time.Millisecond)
	}
	if p := h.Frame().Params["camber_FL"]; !p.Stable {
		t.Error("six equal readings in a row have not settled")
	}
	c.add(20 * time.Second)
	if p := h.Frame().Params["toe_FL"]; !p.Held || !near(p.Value, 0.1, 1e-6) {
		t.Errorf("the wheel the camera has left: %+v", p)
	}
}

// TestNothingMeasuredNoReport: an empty screen gives no report.
func TestNothingMeasuredNoReport(t *testing.T) {
	h, _ := newTestHub()
	if _, err := h.Result(); !errors.Is(err, ErrNothingMeasured) {
		t.Errorf("a report of nothing: %v", err)
	}
}

func TestScope(t *testing.T) {
	for _, c := range []struct {
		s     Scope
		wants [4]bool
	}{
		{ScopeAll, [4]bool{true, true, true, true}},
		{ScopeFront, [4]bool{true, true, false, false}},
		{ScopeRear, [4]bool{false, false, true, true}},
	} {
		for _, p := range align.AllPositions {
			if got := c.s.Has(p); got != c.wants[p] {
				t.Errorf("scope %q has %s = %v", c.s, p, got)
			}
		}
		if !c.s.Valid() {
			t.Errorf("scope %q is refused", c.s)
		}
	}
	if Scope("left").Valid() {
		t.Error("an unknown scope is accepted")
	}
}
