package server_test

import (
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/live"
	"github.com/AristarhUcolov/wheel-alignment/internal/server"
)

// The size of the rim turns the millimetres of a string line, a plumb line and
// a tape into degrees. Seven entries in eight do not give it, and one model
// comes on several, so the program has to ask: a usual 15″ put in its place
// makes the toe of a bus on 22.5″ half as much again, and nothing on the screen
// says so.

func deg(rad float64) float64 { return rad * 180 / math.Pi }

func sessionOf(t *testing.T, srv http.Handler) server.SessionView {
	t.Helper()
	return decode[server.SessionView](t, get(t, srv, "/api/session"))
}

func setRim(t *testing.T, srv http.Handler, in float64) {
	t.Helper()
	mustSend[server.SessionView](t, srv, "/api/session", map[string]any{"rim_diameter_in": in})
}

// TestMillimetresWaitForTheRim: until the size of the rim is known, distances
// typed in stay in the form and off the screen. They go on it, worked out with
// the real rim, once it is given — and leave it again if it is taken back.
func TestMillimetresWaitForTheRim(t *testing.T) {
	dir := t.TempDir()
	srv := testServer(t)
	srv.SetDataDir(dir)
	sendJSON(t, srv, "/api/session", map[string]any{"spec_id": "liaz-5256"})
	if v := sessionOf(t, srv); v.RimDiameterIn != 0 || v.RimShownIn != 0 {
		t.Fatalf("the entry does not give the rim, and the program says %v″, shows %v″", v.RimDiameterIn, v.RimShownIn)
	}
	mustSend[live.Frame](t, srv, "/api/live/manual", map[string]any{"wheel": "FL", "replace": true, "camber": 0.5, "toe_front_mm": 102, "toe_rear_mm": 100})
	mustSend[live.Frame](t, srv, "/api/live/manual", map[string]any{"wheel": "FR", "replace": true, "camber_by": "plumb", "plumb_top_mm": 40, "plumb_bottom_mm": 50})
	mustSend[live.Frame](t, srv, "/api/live/manual", map[string]any{"wheel": "RL", "replace": true, "camber_by": "plumb", "plumb_top_mm": 40, "plumb_bottom_mm": 45, "plumb_span_mm": 500})
	mustSend[live.Frame](t, srv, "/api/live/axle", map[string]any{"axle": "rear", "front_mm": 1800, "rear_mm": 1803})

	waiting := func(when string) {
		t.Helper()
		P := frameOf(t, srv).Params
		for _, k := range []string{"toe_FL", "camber_FR", "rear_total_toe"} {
			if P[k].Has {
				t.Errorf("%s: %s = %.3f° with a rim nobody has given the size of", when, k, P[k].Value)
			}
		}
		// What does not need the rim is there.
		if !P["camber_FL"].Has || !near(P["camber_RL"].Value, deg(math.Asin(5.0/500)), 0.001) {
			t.Errorf("%s: camber by the gauge %+v, by the plumb line over a measured 500 mm %+v", when, P["camber_FL"], P["camber_RL"])
		}
		v := sessionOf(t, srv)
		if m := v.Manual["FL"]; m.ToeFrontMM == nil || *m.ToeFrontMM != 102 {
			t.Errorf("%s: the form lost the string: %+v", when, m)
		}
		if a := v.Axles["rear"]; a.RearMM == nil || *a.RearMM != 1803 {
			t.Errorf("%s: the form lost the tape: %+v", when, a)
		}
	}
	waiting("typed in")
	srv = reopen(t, srv, dir)
	waiting("after a restart")

	there := func(when string, in float64) {
		t.Helper()
		D := in * 25.4
		P := frameOf(t, srv).Params
		for k, want := range map[string]float64{
			"toe_FL": deg(math.Atan(2 / D)), "camber_FR": deg(math.Asin(10 / (D + 35))), "rear_total_toe": deg(math.Atan(3 / D)),
		} {
			if !P[k].Has || !near(P[k].Value, want, 0.001) {
				t.Errorf("%s: %s = %.4f°, want %.4f° on %v″", when, k, P[k].Value, want, in)
			}
		}
		if mm := P["toe_FL"].MM; mm == nil || !near(*mm, 2, 0.01) {
			t.Errorf("%s: the 2 mm measured are shown as %v", when, mm)
		}
	}
	setRim(t, srv, 22.5)
	there("the rim given", 22.5)
	srv = reopen(t, srv, dir)
	there("after a restart", 22.5)
	setRim(t, srv, 20)
	there("the rim put right", 20)
	setRim(t, srv, 0)
	waiting("the rim taken back")

	// A script is told, not left to wonder where its toe has gone.
	rec := sendJSON(t, srv, "/api/live/manual", map[string]any{"wheel": "FL", "toe_front_mm": 102, "toe_rear_mm": 100})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("a script's millimetres without a rim: %d %s", rec.Code, rec.Body.String())
	}
}

// TestTapeWaitsForTheTyre: with the marks on the tread it is the tyre's size that
// is needed, and the rim's must not stand in for it.
func TestTapeWaitsForTheTyre(t *testing.T) {
	dir := t.TempDir()
	srv := testServer(t)
	srv.SetDataDir(dir)
	setRim(t, srv, 15)
	tape := map[string]any{"axle": "front", "front_mm": 1400, "rear_mm": 1403, "span_mm": 0}
	mustSend[live.Frame](t, srv, "/api/live/axle", tape)
	for _, when := range []string{"typed in", "after a restart", "the rim put right"} {
		if p := frameOf(t, srv).Params["front_total_toe"]; p.Has {
			t.Errorf("%s: %.4f° with the marks on a tyre of unknown size", when, p.Value)
		}
		if a := sessionOf(t, srv).Axles["front"]; a.Off || a.SpanMM == nil || *a.SpanMM != 0 || *a.RearMM != 1403 {
			t.Errorf("%s: the form: %+v", when, a)
		}
		if when == "typed in" {
			srv = reopen(t, srv, dir)
		} else {
			setRim(t, srv, 16)
		}
	}
	tape["span_mm"] = 600
	if p := mustSend[live.Frame](t, srv, "/api/live/axle", tape).Params["front_total_toe"]; !near(p.Value, deg(2*math.Asin(1.5/600)), 0.002) {
		t.Errorf("the size given: %+v", p)
	}
}

// TestRimIsThisCars: the rim of the car before must not pass for the rim of the
// one chosen now, and what the person has looked up on the car must not be
// overwritten by an entry of the database.
func TestRimIsThisCars(t *testing.T) {
	const own15, own13, none, none2 = "gaz-3110", "vaz-2101-2107-classic", "liaz-5256", "kia-rio-4"
	choose := func(srv http.Handler, id string) float64 {
		t.Helper()
		return mustSend[server.SessionView](t, srv, "/api/session", map[string]any{"spec_id": id}).RimDiameterIn
	}
	expect := func(what string, got, want float64) {
		t.Helper()
		if got != want {
			t.Errorf("%s: rim %v″, want %v″", what, got, want)
		}
	}

	srv := testServer(t)
	expect("an entry that gives it", choose(srv, own15), 15)
	expect("the next car, whose entry does not", choose(srv, none), 0)
	setRim(t, srv, 22.5)
	expect("yet another car, nothing measured", choose(srv, none2), 0)
	expect("a class of cars", choose(srv, "guidance-truck-bus-beam"), 0)

	srv = testServer(t)
	setRim(t, srv, 16)
	expect("typed in before the car was chosen", choose(srv, none2), 16)

	srv = testServer(t)
	choose(srv, none)
	setRim(t, srv, 22.5)
	mustSend[live.Frame](t, srv, "/api/live/manual", map[string]any{"wheel": "FL", "replace": true, "toe_front_mm": 102, "toe_rear_mm": 100})
	expect("the same car, its model put right", choose(srv, none2), 22.5)
	expect("the same car, by an entry with a rim of its own", choose(srv, own15), 22.5)

	srv = testServer(t)
	choose(srv, own13)
	mustSend[live.Frame](t, srv, "/api/live/manual", map[string]any{"wheel": "FL", "replace": true, "toe_front_mm": 102, "toe_rear_mm": 100})
	expect("the wrong model at first, both with a rim", choose(srv, own15), 15)
	if p := frameOf(t, srv).Params["toe_FL"]; !near(p.Value, deg(math.Atan(2/(15*25.4))), 0.001) {
		t.Errorf("the toe is still for the rim of the wrong model: %.4f°", p.Value)
	}
	expect("the millimetres have been worked out with it", choose(srv, none), 15)

	for _, bad := range []float64{-1, 5, 31} {
		if rec := sendJSON(t, srv, "/api/session", map[string]any{"rim_diameter_in": bad}); rec.Code != http.StatusBadRequest {
			t.Errorf("a rim of %v″ accepted: %d", bad, rec.Code)
		}
	}
}

// TestWaitingMillimetresAreNotTheLastWord: a wheel measured with something else
// while its millimetres waited for the rim keeps the later reading.
func TestWaitingMillimetresAreNotTheLastWord(t *testing.T) {
	srv := testServer(t)
	sample := func(wheel string, toe float64) {
		t.Helper()
		time.Sleep(30 * time.Millisecond) // the clock of Windows moves in steps
		if rec := sendJSON(t, srv, "/api/live/sample", map[string]any{"source": "esp", "wheel": wheel, "toe": toe}); rec.Code != http.StatusOK {
			t.Fatal(rec.Body.String())
		}
		time.Sleep(30 * time.Millisecond)
	}
	sample("FR", 0.3)
	for _, w := range []string{"FL", "FR"} {
		mustSend[live.Frame](t, srv, "/api/live/manual", map[string]any{"wheel": w, "replace": true, "toe_front_mm": 101, "toe_rear_mm": 100})
	}
	mustSend[live.Frame](t, srv, "/api/live/axle", map[string]any{"axle": "rear", "front_mm": 1400, "rear_mm": 1404})
	sample("FL", 0.4)
	sample("RL", 0.2)
	setRim(t, srv, 15)
	P := frameOf(t, srv).Params
	if p := P["toe_FL"]; p.Source != "sensor:esp" || !near(p.Value, 0.4, 0.001) {
		t.Errorf("FL: %.3f° from %s, and the sensor measured it last, 0.400°", p.Value, p.Source)
	}
	if p := P["toe_FR"]; p.Source != "manual" || !near(p.Value, deg(math.Atan(1/(15*25.4))), 0.001) {
		t.Errorf("FR: %.3f° from %s, and the string was after the sensor", p.Value, p.Source)
	}
	if p := P["toe_RL"]; !p.Has || p.Source != "sensor:esp" {
		t.Errorf("RL: an older tape has wiped what the sensor measured: %+v", p)
	}
	// The same goes for a rim that is only put right.
	setRim(t, srv, 16)
	if p := frameOf(t, srv).Params["toe_RL"]; !p.Has || p.Source != "sensor:esp" {
		t.Errorf("RL after the rim was put right: %+v", p)
	}
}

// TestSheetInMillimetresFollowsTheRim: the paper says 1.5 mm whatever the rim is
// thought to be; it is the angle that changes. A sheet in degrees is left alone.
func TestSheetInMillimetresFollowsTheRim(t *testing.T) {
	at := func(mm, in float64) float64 { return deg(math.Atan(mm / (in * 25.4))) }
	for _, c := range []struct {
		inMM bool
		rims []float64 // what the size of the rim is put to, one after another
	}{
		{true, []float64{20}},
		{true, []float64{0, 20}}, // the field emptied first, then the right size
		{true, []float64{17, 20}},
		{false, []float64{20}},
	} {
		inMM := c.inMM
		dir := t.TempDir()
		srv := testServer(t)
		srv.SetDataDir(dir)
		setRim(t, srv, 15)
		sheet := map[string]any{"rear_total_toe": at(3, 15),
			"wheels": map[string]any{"FL": map[string]any{"camber": -0.5, "toe": at(1.5, 15)}, "FR": map[string]any{"toe": at(-1, 15)}}}
		if inMM {
			sheet["toe_rim_in"] = 15
		}
		mustSend[live.Frame](t, srv, "/api/live/printout", sheet)
		time.Sleep(30 * time.Millisecond)
		sendJSON(t, srv, "/api/live/sample", map[string]any{"source": "esp", "wheel": "FR", "toe": 0.25})
		for _, in := range c.rims {
			setRim(t, srv, in)
		}
		rim, kept := 15.0, 0.0
		if inMM {
			rim, kept = 20, 20
		}
		check := func(when string) {
			t.Helper()
			P := frameOf(t, srv).Params
			if !near(P["toe_FL"].Value, at(1.5, rim), 0.001) || !near(P["rear_total_toe"].Value, at(3, rim), 0.001) || P["camber_FL"].Value != -0.5 {
				t.Errorf("mm %v, rims %v, %s: toe %.4f°, rear axle %.4f°, camber %.2f°; want %.4f° and %.4f°", inMM, c.rims, when,
					P["toe_FL"].Value, P["rear_total_toe"].Value, P["camber_FL"].Value, at(1.5, rim), at(3, rim))
			}
			p := sessionOf(t, srv).Printout
			if p == nil || p.ToeRimIn != kept || !near(*p.Wheels["FR"].Toe, at(-1, rim), 0.001) {
				t.Errorf("mm %v, rims %v, %s: the sheet in the form: %+v", inMM, c.rims, when, p)
			}
		}
		check("the rim put right")
		if p := frameOf(t, srv).Params["toe_FR"]; p.Source != "sensor:esp" {
			t.Errorf("the sheet has wiped what the sensor measured after it: %+v", p)
		}
		srv = reopen(t, srv, dir)
		check("after a restart")
	}

	// A page that has not heard of the new rim yet sends angles for the old one.
	srv := testServer(t)
	setRim(t, srv, 20)
	sheet := map[string]any{"toe_rim_in": 15, "wheels": map[string]any{"FL": map[string]any{"toe": at(1.5, 15)}}}
	mustSend[live.Frame](t, srv, "/api/live/printout", sheet)
	if p := frameOf(t, srv).Params["toe_FL"]; !near(p.Value, at(1.5, 20), 0.001) {
		t.Errorf("1.5 mm on 20″ from a page that still has 15″: %.4f°, want %.4f°", p.Value, at(1.5, 20))
	}
	sheet["toe_rim_in"] = 400
	if rec := sendJSON(t, srv, "/api/live/printout", sheet); rec.Code != http.StatusBadRequest {
		t.Errorf("a sheet for a rim of 400″ accepted: %d", rec.Code)
	}
}

// TestReportMillimetresAreForTheRimKnownNow: the header of the report names the
// rim, and the millimetres in it are for that one — also in a snapshot taken
// before the size was put right. With no size known there are none.
func TestReportMillimetresAreForTheRimKnownNow(t *testing.T) {
	srv := testServer(t)
	sendJSON(t, srv, "/api/session", map[string]any{"spec_id": "guidance-fwd-mcpherson"})
	mustSend[live.Frame](t, srv, "/api/live/printout", map[string]any{"front_total_toe": 0.3,
		"wheels": map[string]any{"RL": map[string]any{"toe": 0.1}, "RR": map[string]any{"toe": 0.1}}})
	mustSend[server.Snapshot](t, srv, "/api/live/snapshot", map[string]string{"label": "before"})
	for _, in := range []float64{0, 15, 17} {
		setRim(t, srv, in)
		v := decode[server.ReportView](t, get(t, srv, "/api/report"))
		seen := 0
		for _, p := range v.Before.Report.Params {
			if p.Key != "front_total_toe" && p.Key != "toe_RL" && p.Key != "rear_total_toe" {
				continue
			}
			seen++
			switch want := in * 25.4 * math.Tan(p.Measured.Rad()); {
			case in == 0 && (p.MeasuredMM != nil || p.SpecMM != nil):
				t.Errorf("%s: %v mm on a rim of unknown size", p.Key, *p.MeasuredMM)
			case in > 0 && (p.MeasuredMM == nil || !near(*p.MeasuredMM, want, 0.001)):
				t.Errorf("%s: %v mm, want %.3f mm on %v″", p.Key, p.MeasuredMM, want, in)
			case in > 0 && p.Spec != nil && !near(p.SpecMM.Max, in*25.4*math.Tan(p.Spec.Max.Rad()), 0.001):
				t.Errorf("%s: the tolerance beside it is for another rim: %+v", p.Key, p.SpecMM)
			}
		}
		if seen != 3 {
			t.Errorf("%d lines of toe in the report, want 3", seen)
		}
	}
}

// TestTrainingCarHasARim: the demonstration shows millimetres too, and leaves
// the rim of the real car as it was — not known.
func TestTrainingCarHasARim(t *testing.T) {
	srv := testServer(t)
	mustSend[map[string]bool](t, srv, "/api/sim", map[string]string{"action": "start"})
	if v := sessionOf(t, srv); v.RimDiameterIn != 0 || v.RimShownIn != 15 {
		t.Errorf("rim %v″, shown %v″", v.RimDiameterIn, v.RimShownIn)
	}
	mustSend[map[string]bool](t, srv, "/api/sim", map[string]string{"action": "stop"})
	if v := sessionOf(t, srv); v.RimDiameterIn != 0 || v.RimShownIn != 0 {
		t.Errorf("after it: rim %v″, shown %v″", v.RimDiameterIn, v.RimShownIn)
	}
}

// TestRimOfAnOlderJob: 2.4.0 and before wrote 15″ where nobody had said what the
// rim was. Such a figure is asked for anew, unless the toe of a car has been
// worked out with it already; what an entry or a person gave stays.
func TestRimOfAnOlderJob(t *testing.T) {
	str := map[string]any{"FL": map[string]any{"wheel": "FL", "toe_front_mm": 101, "toe_rear_mm": 100}}
	for _, c := range []struct {
		name   string
		spec   string
		ver    int
		rim    float64
		manual any
		want   float64
	}{
		{"nothing said, nothing measured", "kia-rio-4", 1, 15, nil, 0},
		{"no car chosen", "", 1, 15, nil, 0},
		{"a car measured with strings", "kia-rio-4", 1, 15, str, 15},
		{"a bus measured with strings", "liaz-5256", 1, 15, str, 0},
		{"the rim of a class", "guidance-truck-bus-beam", 1, 16, str, 0},
		{"the entry's own", "gaz-3110", 1, 15, nil, 15},
		{"typed in", "kia-rio-4", 1, 16, nil, 16},
		{"typed in with this version", "kia-rio-4", 2, 15, nil, 15},
		{"not a rim at all", "gaz-3110", 2, 400, nil, 0},
	} {
		dir := t.TempDir()
		b, _ := json.Marshal(map[string]any{"version": c.ver, "spec_id": c.spec, "rim_diameter_in": c.rim, "manual": c.manual, "report": map[string]any{}})
		if err := os.WriteFile(filepath.Join(dir, "session.json"), b, 0o644); err != nil {
			t.Fatal(err)
		}
		srv := testServer(t)
		srv.SetDataDir(dir)
		if v := sessionOf(t, srv); v.RimDiameterIn != c.want {
			t.Errorf("%s: rim %v″, want %v″", c.name, v.RimDiameterIn, c.want)
		}
		if p := frameOf(t, srv).Params["toe_FL"]; p.Has != (c.manual != nil && c.want > 0) {
			t.Errorf("%s: toe on the screen: %v", c.name, p.Has)
		}
	}
}
