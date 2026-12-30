package server_test

import (
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/geom"
	"github.com/AristarhUcolov/wheel-alignment/internal/live"
	"github.com/AristarhUcolov/wheel-alignment/internal/server"
	"github.com/AristarhUcolov/wheel-alignment/internal/vision"
)

// mustSend posts a request that has to be accepted and decodes the answer.
func mustSend[T any](t *testing.T, srv http.Handler, path string, body any) T {
	t.Helper()
	rec := sendJSON(t, srv, path, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s %v: %d %s", path, body, rec.Code, rec.Body.String())
	}
	return decode[T](t, rec)
}

func frameOf(t *testing.T, srv http.Handler) live.Frame {
	t.Helper()
	return decode[live.Frame](t, get(t, srv, "/api/live/frame"))
}

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// reopen is the program closed and started again on the same data directory.
func reopen(t *testing.T, old *server.Server, dir string) *server.Server {
	t.Helper()
	old.Close()
	srv := testServer(t)
	srv.SetDataDir(dir)
	return srv
}

// TestTapeAcrossTheAxle: total toe taken with a tape between marks on the
// tyres, ahead of the axle and behind it. No wheel can be told apart by it, so
// no wheel gets a toe of its own; individual toes, once measured, say more and
// take over.
func TestTapeAcrossTheAxle(t *testing.T) {
	dir := t.TempDir()
	srv := testServer(t)
	srv.SetDataDir(dir)

	fr := mustSend[live.Frame](t, srv, "/api/live/axle", map[string]any{"axle": "front", "front_mm": 1400, "rear_mm": 1403, "span_mm": 600})
	want := 2 * math.Asin(1.5/600) * 180 / math.Pi
	if p := fr.Params["front_total_toe"]; !p.Has || !near(p.Value, want, 0.002) {
		t.Fatalf("total toe %.4f°, want %.4f° (3 mm on 600 mm, closed at the front = toe-in)", p.Value, want)
	}
	if fr.Params["toe_FL"].Has || fr.Params["toe_FR"].Has {
		t.Error("a tape across the axle cannot say how much of the toe is whose")
	}

	srv = reopen(t, srv, dir)
	if p := frameOf(t, srv).Params["front_total_toe"]; !p.Has || !near(p.Value, want, 0.002) {
		t.Errorf("after a restart: %+v", p)
	}
	v := decode[server.SessionView](t, get(t, srv, "/api/session"))
	if a := v.Axles["front"]; a.FrontMM == nil || *a.FrontMM != 1400 || a.SpanMM == nil || *a.SpanMM != 600 {
		t.Errorf("the form lost what was typed in: %+v", a)
	}

	// Strings on both wheels: their sum is the total now.
	sendJSON(t, srv, "/api/session", map[string]any{"rim_diameter_in": 15})
	for _, w := range []string{"FL", "FR"} {
		sendJSON(t, srv, "/api/live/manual", map[string]any{"wheel": w, "replace": true, "toe_front_mm": 51, "toe_rear_mm": 50})
	}
	fr = frameOf(t, srv)
	if sum := fr.Params["toe_FL"].Value + fr.Params["toe_FR"].Value; !near(fr.Params["front_total_toe"].Value, sum, 0.001) {
		t.Errorf("both wheels measured, the total should be their sum %.4f°, got %.4f°", sum, fr.Params["front_total_toe"].Value)
	}

	// Gone over to the strings and back: the numbers stay in the form.
	mustSend[live.Frame](t, srv, "/api/live/axle", map[string]any{"axle": "rear", "front_mm": 1300, "rear_mm": 1302})
	fr = mustSend[live.Frame](t, srv, "/api/live/axle", map[string]any{"axle": "rear", "front_mm": 1300, "rear_mm": 1302, "off": true})
	if fr.Params["rear_total_toe"].Has {
		t.Error("a tape measurement put aside is still on the screen")
	}
	v = decode[server.SessionView](t, get(t, srv, "/api/session"))
	if a := v.Axles["rear"]; a.FrontMM == nil || !a.Off {
		t.Errorf("the numbers put aside left the form: %+v", a)
	}

	for _, bad := range []map[string]any{
		{"axle": "middle", "front_mm": 1, "rear_mm": 1},
		{"axle": "front", "front_mm": 1400, "rear_mm": 1900}, // half a metre of toe
	} {
		if rec := sendJSON(t, srv, "/api/live/axle", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("%v accepted: %d", bad, rec.Code)
		}
	}
}

// TestTapeFollowsTheRim: millimetres taken at the rim's edges are an angle only
// for a given rim.
func TestTapeFollowsTheRim(t *testing.T) {
	srv := testServer(t)
	sendJSON(t, srv, "/api/session", map[string]any{"rim_diameter_in": 13})
	small := mustSend[live.Frame](t, srv, "/api/live/axle", map[string]any{"axle": "front", "front_mm": 1400, "rear_mm": 1403}).Params["front_total_toe"].Value
	sendJSON(t, srv, "/api/session", map[string]any{"rim_diameter_in": 17})
	if big := frameOf(t, srv).Params["front_total_toe"].Value; !(big > 0 && big < small) {
		t.Errorf("3 mm across the axle: %.4f° on 13″, %.4f° on 17″", small, big)
	}
}

// TestPrintout: the sheet another alignment machine printed goes on the screen
// as printed. Its front toe is from the thrust line already, and must not be
// taken from it a second time — nor in the report.
func TestPrintout(t *testing.T) {
	dir := t.TempDir()
	srv := testServer(t)
	srv.SetDataDir(dir)
	sendJSON(t, srv, "/api/session", map[string]any{"spec_id": "guidance-fwd-mcpherson"})
	sheet := map[string]any{"wheels": map[string]any{
		"FL": map[string]any{"camber": -0.5, "toe": 0.10, "caster": 3.2, "sai": 13.1},
		"FR": map[string]any{"camber": -0.4, "toe": 0.02, "caster": 3.0},
		"RL": map[string]any{"camber": -1.0, "toe": 0.30},
		"RR": map[string]any{"camber": -1.1, "toe": -0.10},
	}}
	fr := mustSend[live.Frame](t, srv, "/api/live/printout", sheet)
	check := func(fr live.Frame, when string) {
		t.Helper()
		for k, want := range map[string]float64{
			"camber_FL": -0.5, "toe_FL": 0.10, "toe_FR": 0.02, "caster_FL": 3.2, "sai_FL": 13.1,
			"toe_RL": 0.30, "thrust_angle": 0.20, "front_total_toe": 0.12,
		} {
			if p := fr.Params[k]; !p.Has || !near(p.Value, want, 0.0005) {
				t.Errorf("%s: %s is %.4f (there: %v), printed %.4f", when, k, p.Value, p.Has, want)
			}
		}
	}
	check(fr, "typed in")
	snap := mustSend[server.Snapshot](t, srv, "/api/live/snapshot", map[string]string{"label": "before"})
	if got := snap.Result.Wheels["FL"].ToeThrust.Deg(); !near(got, 0.10, 0.0005) {
		t.Errorf("toe of FL in the report %.4f°, printed 0.10°", got)
	}

	srv = reopen(t, srv, dir)
	check(frameOf(t, srv), "after a restart")
	v := decode[server.SessionView](t, get(t, srv, "/api/session"))
	if v.Printout == nil || v.Printout.Wheels["FL"].Caster == nil {
		t.Fatal("the sheet left the form after a restart")
	}

	// One number no wheel can have: it is reported, the others are shown.
	bad := map[string]any{"wheels": map[string]any{"FL": map[string]any{"camber": 50, "toe": 0.2}, "RL": map[string]any{"camber": -1}}}
	rec := sendJSON(t, srv, "/api/live/printout", bad)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("a camber of 50° accepted: %d", rec.Code)
	}
	fr = frameOf(t, srv)
	if fr.Params["camber_FL"].Has || !fr.Params["toe_FL"].Has || !fr.Params["camber_RL"].Has || fr.Params["camber_FR"].Has {
		t.Error("the sheet on the screen is not the one last sent, without its one bad number")
	}
	if rec := sendJSON(t, srv, "/api/live/printout", map[string]any{"wheels": map[string]any{"FL": map[string]any{"sai": 13}}}); rec.Code != http.StatusBadRequest {
		t.Errorf("an SAI with no caster cannot be shown, and the person must be told: %d", rec.Code)
	}

	// Totals alone, the way short sheets give them.
	fr = mustSend[live.Frame](t, srv, "/api/live/printout", map[string]any{"front_total_toe": 0.2})
	if p := fr.Params["front_total_toe"]; !p.Has || p.Value != 0.2 || fr.Measured != 1 {
		t.Errorf("total toe of the sheet: %+v, %d readings on the screen", p, fr.Measured)
	}
	fr = mustSend[live.Frame](t, srv, "/api/live/printout", map[string]any{})
	if fr.Measured != 0 || len(fr.Sources) != 0 {
		t.Errorf("an emptied sheet left %d readings and sources %+v", fr.Measured, fr.Sources)
	}
}

// TestPlumbLine: camber with a thread, a nut and a ruler — the oldest way there
// is. The line hangs outside the wheel, so a wheel leaning out at the top is
// nearer to it there.
func TestPlumbLine(t *testing.T) {
	srv := testServer(t)
	sendJSON(t, srv, "/api/session", map[string]any{"rim_diameter_in": 15})
	send := func(body map[string]any) live.Frame {
		t.Helper()
		body["wheel"], body["replace"], body["camber_by"] = "FL", true, "plumb"
		return mustSend[live.Frame](t, srv, "/api/live/manual", body)
	}
	fr := send(map[string]any{"plumb_top_mm": 40, "plumb_bottom_mm": 47.26})
	if p := fr.Params["camber_FL"]; !p.Has || !near(p.Value, 1, 0.01) {
		t.Errorf("7.26 mm nearer at the top over 416 mm is a camber of +1°, got %+v", p)
	}
	// The second reading, after half a wheel turn, takes the rim's own lean out.
	fr = send(map[string]any{"plumb_top_mm": 40, "plumb_bottom_mm": 47.26, "plumb_top_180_mm": 40, "plumb_bottom_180_mm": 40})
	if p := fr.Params["camber_FL"]; !near(p.Value, 0.5, 0.01) {
		t.Errorf("mean of +1° and 0° should be +0.5°, got %.3f°", p.Value)
	}
	fr = send(map[string]any{"plumb_top_mm": 40, "plumb_bottom_mm": 43.63, "plumb_span_mm": 208})
	if p := fr.Params["camber_FL"]; !near(p.Value, 1, 0.01) {
		t.Errorf("3.63 mm over the 208 mm given is +1°, got %.3f°", p.Value)
	}
	// Half filled in: nothing to show yet. Gauge numbers left in the form from
	// before are not used while the plumb line is chosen.
	fr = send(map[string]any{"plumb_top_mm": 40, "camber": 3})
	if fr.Params["camber_FL"].Has {
		t.Errorf("one distance out of two gave a camber: %+v", fr.Params["camber_FL"])
	}
	rec := sendJSON(t, srv, "/api/live/manual", map[string]any{"wheel": "FL", "replace": true, "camber_by": "plumb", "plumb_top_mm": 4, "plumb_bottom_mm": 300})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("a wheel lying down accepted: %d", rec.Code)
	}
}

// TestScope: a job on one axle is part of the job, and the next car starts with
// all four wheels again.
func TestScope(t *testing.T) {
	dir := t.TempDir()
	srv := testServer(t)
	srv.SetDataDir(dir)
	if v := mustSend[server.SessionView](t, srv, "/api/session", map[string]any{"scope": "front"}); v.Scope != "front" {
		t.Errorf("scope %q", v.Scope)
	}
	if rec := sendJSON(t, srv, "/api/session", map[string]any{"scope": "left"}); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown scope accepted: %d", rec.Code)
	}
	srv = reopen(t, srv, dir)
	if v := decode[server.SessionView](t, get(t, srv, "/api/session")); v.Scope != "front" {
		t.Errorf("scope after a restart: %q", v.Scope)
	}
	if v := mustSend[server.SessionView](t, srv, "/api/job/new", map[string]any{}); v.Scope != "" {
		t.Errorf("the next car inherited the scope %q", v.Scope)
	}
}

func keep(t *testing.T, srv *server.Server, w align.Position, camber float64) {
	t.Helper()
	if err := srv.Hub().Push(live.Input{Wheel: w, Camber: &camber, Keep: true, Source: "phone:1"}); err != nil {
		t.Fatal(err)
	}
}

// TestLatestReadingWinsAfterRestart: a wheel may have been measured in more
// than one way. What comes back after a restart is what was on the screen — the
// last one, whichever it was.
func TestLatestReadingWinsAfterRestart(t *testing.T) {
	dir := t.TempDir()
	srv := testServer(t)
	srv.SetDataDir(dir)
	typed := func(w string, camber float64) {
		t.Helper()
		mustSend[live.Frame](t, srv, "/api/live/manual", map[string]any{"wheel": w, "replace": true, "camber": camber})
	}
	typed("FL", 0.4)
	keep(t, srv, align.FL, -0.7) // the phone, after the gauge
	keep(t, srv, align.FR, -0.6)
	typed("FR", 0.2) // the gauge, after the phone
	keep(t, srv, align.RL, -1.1)

	srv = reopen(t, srv, dir)
	fr := frameOf(t, srv)
	for k, want := range map[string]float64{"camber_FL": -0.7, "camber_FR": 0.2, "camber_RL": -1.1} {
		if p := fr.Params[k]; !p.Has || p.Value != want {
			t.Errorf("%s after a restart: %.2f (there: %v), want %.2f", k, p.Value, p.Has, want)
		}
	}
	if p := fr.Params["camber_RL"]; !p.Held || p.Stale {
		t.Errorf("a finished reading of the phone should come back as recorded: %+v", p)
	}
}

// TestTypingToeLeavesNewerCamber: the form sends a wheel whole. Its old camber
// must not come back over the one the phone has measured since, only because a
// toe was typed in.
func TestTypingToeLeavesNewerCamber(t *testing.T) {
	srv := testServer(t)
	sendJSON(t, srv, "/api/session", map[string]any{"rim_diameter_in": 15})
	mustSend[live.Frame](t, srv, "/api/live/manual", map[string]any{"wheel": "FL", "replace": true, "camber": 0.4})
	keep(t, srv, align.FL, -0.7)
	fr := mustSend[live.Frame](t, srv, "/api/live/manual", map[string]any{"wheel": "FL", "replace": true, "camber": 0.4, "toe_front_mm": 51, "toe_rear_mm": 50})
	if p := fr.Params["camber_FL"]; p.Value != -0.7 {
		t.Errorf("camber %.2f, the phone measured −0.70 last", p.Value)
	}
	if !fr.Params["toe_FL"].Has {
		t.Error("the toe typed in is not on the screen")
	}
	fr = mustSend[live.Frame](t, srv, "/api/live/manual", map[string]any{"wheel": "FL", "replace": true, "camber": 0.5, "toe_front_mm": 51, "toe_rear_mm": 50})
	if p := fr.Params["camber_FL"]; p.Value != 0.5 {
		t.Errorf("camber %.2f after a new one was typed in", p.Value)
	}
}

// TestClearForgetsTypedNumbers: readings cleared through the API do not come
// back from the form at the next start.
func TestClearForgetsTypedNumbers(t *testing.T) {
	dir := t.TempDir()
	srv := testServer(t)
	srv.SetDataDir(dir)
	fullManual(t, srv)
	if fr := mustSend[live.Frame](t, srv, "/api/live/clear", map[string]any{}); fr.Measured != 0 {
		t.Fatalf("%d readings left", fr.Measured)
	}
	srv = reopen(t, srv, dir)
	if fr := frameOf(t, srv); fr.Measured != 0 {
		t.Errorf("%d readings came back after a restart", fr.Measured)
	}
}

// TestDemonstrationLeavesTheJobAlone: a look at the demonstration in the middle
// of a job. Its snapshots are its own, are marked, and leave with it.
func TestDemonstrationLeavesTheJobAlone(t *testing.T) {
	dir := t.TempDir()
	srv := testServer(t)
	srv.SetDataDir(dir)
	fullManual(t, srv)
	real := mustSend[server.Snapshot](t, srv, "/api/live/snapshot", map[string]string{"label": "before"})
	if real.Demo {
		t.Error("a snapshot of the car on the stand marked as a demonstration")
	}

	sendJSON(t, srv, "/api/sim", map[string]string{"action": "start"})
	if v := decode[server.SessionView](t, get(t, srv, "/api/session")); v.HasBefore {
		t.Error("the demonstration shows the real car's snapshot as its own")
	}
	var demo server.Snapshot
	for i := 0; i < 50; i++ {
		if rec := sendJSON(t, srv, "/api/live/snapshot", map[string]string{"label": "before"}); rec.Code == http.StatusOK {
			demo = decode[server.Snapshot](t, rec)
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !demo.Demo {
		t.Fatalf("a snapshot of the demonstration is not marked: %+v", demo)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "session.json")); err != nil || !strings.Contains(string(b), real.Time.Format("2006-01-02T15:04:05")) {
		t.Errorf("the job file lost the real snapshot (%v)", err)
	}
	sendJSON(t, srv, "/api/sim", map[string]string{"action": "stop"})

	rv := decode[server.ReportView](t, get(t, srv, "/api/report"))
	if rv.Before == nil || rv.Before.Demo || !rv.Before.Time.Equal(real.Time) {
		t.Errorf("after the demonstration the report shows %+v", rv.Before)
	}
	if p := frameOf(t, srv).Params["camber_FL"]; p.Value != -0.35 {
		t.Errorf("camber of FL after the demonstration %.2f, typed in −0.35", p.Value)
	}
}

// TestCorrectingTheVehicleKeepsSnapshots: finding the right generation of the
// car in the list, halfway through, is not a new car.
func TestCorrectingTheVehicleKeepsSnapshots(t *testing.T) {
	srv := testServer(t)
	sendJSON(t, srv, "/api/session", map[string]any{"spec_id": "gaz-3110"})
	fullManual(t, srv)
	mustSend[server.Snapshot](t, srv, "/api/live/snapshot", map[string]string{"label": "before"})
	v := mustSend[server.SessionView](t, srv, "/api/session", map[string]any{"spec_id": "vaz-2101-2107-classic"})
	if !v.HasBefore {
		t.Fatal("the snapshot is gone")
	}
	rv := decode[server.ReportView](t, get(t, srv, "/api/report"))
	var caster *align.Range
	for _, p := range rv.Before.Report.Params {
		if p.Key == "caster_FL" {
			caster = p.Spec
		}
	}
	if want := v.Params["caster_FL"].Spec; caster == nil || want == nil || *caster != *want {
		t.Errorf("the snapshot is graded against %+v, the car chosen now has %+v", caster, want)
	}
}

type journal struct {
	Jobs []server.JobInfo `json:"jobs"`
	More int              `json:"more"`
}

func jobList(t *testing.T, srv http.Handler) []server.JobInfo {
	t.Helper()
	return decode[journal](t, get(t, srv, "/api/jobs")).Jobs
}

func del(t *testing.T, srv http.Handler, path string) int {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, path, nil))
	return rec.Code
}

// TestJournal: a car that has left the stand can be brought back with
// everything measured on it, or measured anew without entering it again.
func TestJournal(t *testing.T) {
	dir := t.TempDir()
	srv := testServer(t)
	srv.SetDataDir(dir)
	if l := jobList(t, srv); len(l) != 0 {
		t.Fatalf("an empty job is in the journal: %+v", l)
	}

	// The first car.
	sendJSON(t, srv, "/api/session", map[string]any{"spec_id": "vaz-2101-2107-classic", "rim_diameter_in": 13, "track_front_mm": 1365})
	fullManual(t, srv)
	mustSend[server.Snapshot](t, srv, "/api/live/snapshot", map[string]string{"label": "before"})
	sendJSON(t, srv, "/api/job", map[string]any{"report": map[string]string{"plate": "А001АА", "odo": "50000", "who": "Иван"}})
	l := jobList(t, srv)
	if len(l) != 1 || !l[0].Current || l[0].Plate != "А001АА" || l[0].Before == "" || l[0].After != "" {
		t.Fatalf("the car on the stand in the journal: %+v", l)
	}
	first := l[0].ID

	// The second.
	if v := mustSend[server.SessionView](t, srv, "/api/job/new", map[string]any{}); v.Previous != first {
		t.Errorf("the way back leads to %q, the first car is %q", v.Previous, first)
	}
	if v := mustSend[server.SessionView](t, srv, "/api/job/new", map[string]any{}); v.Previous != "" {
		t.Errorf("an empty job went to the journal as %q", v.Previous)
	}
	sendJSON(t, srv, "/api/session", map[string]any{"spec_id": "gaz-3110"})
	mustSend[live.Frame](t, srv, "/api/live/manual", map[string]any{"wheel": "RL", "replace": true, "camber": -0.2})
	l = jobList(t, srv)
	if len(l) != 2 || !l[0].Current || l[1].Current || l[1].ID != first || l[1].Vehicle == "" {
		t.Fatalf("journal with two cars: %+v", l)
	}
	second := l[0].ID

	// Back to the first, after a restart: all as it was left.
	srv = reopen(t, srv, dir)
	v := mustSend[server.SessionView](t, srv, "/api/jobs/open", map[string]any{"id": first})
	if v.Vehicle == nil || v.Vehicle.ID != "vaz-2101-2107-classic" || v.RimDiameterIn != 13 || !v.HasBefore || v.ReportMeta.Plate != "А001АА" {
		t.Errorf("the first car came back as %+v, rim %v, before %v, %+v", v.Vehicle, v.RimDiameterIn, v.HasBefore, v.ReportMeta)
	}
	fr := frameOf(t, srv)
	if p := fr.Params["camber_FL"]; !p.Has || p.Value != -0.35 || !fr.Params["caster_FL"].Has {
		t.Errorf("its readings are not on the screen: %+v", p)
	}
	l = jobList(t, srv)
	if len(l) != 2 || l[0].ID != first || !l[0].Current || l[1].ID != second {
		t.Errorf("after going back to the first car: %+v", l)
	}

	// In a year, once more: the same car and owner, nothing measured.
	v = mustSend[server.SessionView](t, srv, "/api/jobs/open", map[string]any{"id": first, "again": true})
	if v.Vehicle == nil || v.RimDiameterIn != 13 || v.TrackFrontMM != 1365 || v.ReportMeta.Plate != "А001АА" || v.ReportMeta.Who != "Иван" {
		t.Errorf("the car had to be entered again: %+v %+v", v.Vehicle, v.ReportMeta)
	}
	if v.HasBefore || len(v.Manual) != 0 || v.ReportMeta.Odo != "" {
		t.Errorf("last year's readings, snapshots or mileage came along: %+v", v)
	}
	if fr := frameOf(t, srv); fr.Measured != 0 {
		t.Errorf("%d of last year's readings on the screen", fr.Measured)
	}
	l = jobList(t, srv)
	if len(l) != 3 || l[0].ID == first {
		t.Fatalf("measuring again is a job of its own: %+v", l)
	}

	if code := del(t, srv, "/api/jobs/"+second); code != http.StatusOK {
		t.Errorf("deleting: %d", code)
	}
	if l = jobList(t, srv); len(l) != 2 {
		t.Errorf("after deleting: %+v", l)
	}
	for _, id := range []string{second, "..%2f..%2fsession", "x"} {
		if code := del(t, srv, "/api/jobs/"+id); code != http.StatusNotFound {
			t.Errorf("deleting %q: %d", id, code)
		}
		if rec := sendJSON(t, srv, "/api/jobs/open", map[string]any{"id": id}); rec.Code != http.StatusNotFound {
			t.Errorf("opening %q: %d", id, rec.Code)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "session.json")); err != nil {
		t.Errorf("the current job's file: %v", err)
	}
}

// TestJournalKeepsTheDate: opening an old job to print its sheet again does not
// make it today's.
func TestJournalKeepsTheDate(t *testing.T) {
	dir := t.TempDir()
	srv := testServer(t)
	srv.SetDataDir(dir)
	fullManual(t, srv)
	mustSend[server.SessionView](t, srv, "/api/job/new", map[string]any{})
	id := jobList(t, srv)[0].ID
	file := filepath.Join(dir, "jobs", id+".json")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, `  "updated":`) {
			l = `  "updated": "2025-03-04T10:20:30Z",`
		}
		lines = append(lines, l)
	}
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Date(2025, 3, 4, 10, 20, 30, 0, time.UTC)

	mustSend[server.SessionView](t, srv, "/api/jobs/open", map[string]any{"id": id})
	srv = reopen(t, srv, dir)
	if l := jobList(t, srv); len(l) != 1 || !l[0].Updated.Equal(old) {
		t.Errorf("only looked at, and the journal says %+v", l)
	}
	sendJSON(t, srv, "/api/job", map[string]any{"report": map[string]string{"plate": "Б002ББ"}})
	if l := jobList(t, srv); len(l) != 1 || time.Since(l[0].Updated) > time.Minute {
		t.Errorf("changed today, and the journal says %+v", l)
	}
}

// TestSessionTellsItsTurn: a page left open in a second tab learns that the
// car on the stand is another one, and is not disturbed while it is the same.
func TestSessionTellsItsTurn(t *testing.T) {
	srv := testServer(t)
	srv.SetDataDir(t.TempDir())
	turn := func(path string, body any) string {
		t.Helper()
		v := mustSend[server.SessionView](t, srv, path, body)
		if v.Turn == "" {
			t.Fatalf("%s: the session does not say which job it is", path)
		}
		return v.Turn
	}
	first := turn("/api/session", map[string]any{"spec_id": "gaz-3110"})
	mustSend[any](t, srv, "/api/live/manual", map[string]any{"wheel": "FL", "camber": 0.5})
	if turn("/api/session", map[string]any{"rim_diameter_in": 16}) != first {
		t.Error("typing a figure in looks like another job")
	}
	second := turn("/api/job/new", map[string]any{})
	if second == first {
		t.Error("a new job looks like the old one")
	}
	old := jobList(t, srv)
	if len(old) != 1 {
		t.Fatalf("%d jobs in the journal", len(old))
	}
	if turn("/api/jobs/open", map[string]any{"id": old[0].ID}) == second {
		t.Error("a job opened from the journal looks like the one before it")
	}
}

// TestNewCarNeverLosesTheOldOne: if the journal cannot take the job — a full
// disk, a folder that cannot be written — the job stays where it is.
func TestNewCarNeverLosesTheOldOne(t *testing.T) {
	dir := t.TempDir()
	srv := testServer(t)
	srv.SetDataDir(dir)
	fullManual(t, srv)
	if err := os.WriteFile(filepath.Join(dir, "jobs"), []byte("not a folder"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := sendJSON(t, srv, "/api/job/new", map[string]any{}); rec.Code != http.StatusInternalServerError {
		t.Errorf("new job: %d %s", rec.Code, rec.Body.String())
	}
	if fr := frameOf(t, srv); !fr.Params["camber_FL"].Has {
		t.Error("the car was wiped although it could not be put away")
	}
}

// TestDamagedJobIsPutAside: a job file that cannot be read starts an empty job,
// and is still there for whoever wants to get the numbers out of it.
func TestDamagedJobIsPutAside(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "session.json")
	if err := os.WriteFile(file, []byte(`{"version":1,"manual":{"FL":{"camber":-0.`), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := testServer(t)
	srv.SetDataDir(dir)
	fullManual(t, srv)
	if b, err := os.ReadFile(file + ".damaged"); err != nil || !strings.Contains(string(b), `"FL"`) {
		t.Errorf("the damaged file is gone: %v", err)
	}
	srv = reopen(t, srv, dir)
	if !frameOf(t, srv).Params["camber_FL"].Has {
		t.Error("the job begun after the damaged one was not kept")
	}
}

// TestShowWindow: what a second copy of the program is told.
func TestShowWindow(t *testing.T) {
	srv := testServer(t)
	type answer struct {
		Window bool `json:"window"`
	}
	if a := mustSend[answer](t, srv, "/api/show", nil); a.Window {
		t.Error("no window, yet it says there is one")
	}
	asked := 0
	srv.SetShow(func() (bool, bool) { asked++; return true, false })
	if a := mustSend[answer](t, srv, "/api/show", nil); !a.Window || asked != 1 {
		t.Errorf("window %v, asked %d times", a.Window, asked)
	}
	about := decode[map[string]any](t, get(t, srv, "/api/about"))
	if about["app"] != server.AppName {
		t.Errorf("the program does not name itself: %v", about["app"])
	}
}

// TestQuitFromTheBrowser: the program without a window of its own is ended from
// its page. One with a window is ended by closing it, and by no page at all.
func TestQuitFromTheBrowser(t *testing.T) {
	srv := testServer(t)
	post := func() int {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/quit", nil))
		return rec.Code
	}
	if c := post(); c != http.StatusNotFound {
		t.Errorf("with a window: status %d", c)
	}
	about := decode[map[string]any](t, get(t, srv, "/api/about"))
	if about["browser"] != false || about["engine"] != "" {
		t.Errorf("with a window: %v", about)
	}
	done := make(chan struct{})
	srv.SetBrowser(func() { close(done) }, "missing")
	about = decode[map[string]any](t, get(t, srv, "/api/about"))
	if about["browser"] != true || about["engine"] != "missing" {
		t.Errorf("in the browser: %v", about)
	}
	if c := post(); c != http.StatusOK {
		t.Errorf("in the browser: status %d", c)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the program was not told to end")
	}
}

// TestCameraStartsAnew: a calibration broken off is not joined to the next one:
// the phone says when the person has pressed the button again.
func TestCameraStartsAnew(t *testing.T) {
	srv := testServer(t)
	cam := vision.Camera{Width: 640, Height: 360, Fx: 490, Fy: 490, Cx: 321, Cy: 181, Calibrated: true}
	rng := rand.New(rand.NewSource(8))
	tg := vision.Target{Cols: 8, Rows: 5, SquareMM: 32}
	sendJSON(t, srv, "/api/optical/live", map[string]any{"wheel_target": tg})
	board := func(x, rx float64) []byte {
		r := geom.Rodrigues(geom.V(1, 0, 0), geom.Rad(rx)).Mul(geom.Rodrigues(geom.V(1, 0, 0), math.Pi))
		return renderScenePNGSuper(t, cam, []sceneBoard{{tg, geom.Pose{R: r, T: geom.V(x, 0, 650)}}}, 0.004, rng, 2)
	}
	one := postFrame(t, srv, "d=c1&mode=calib&start=1", board(0, 0))
	two := postFrame(t, srv, "d=c1&mode=calib", board(150, 25))
	if one.Progress <= 0 || two.Progress <= one.Progress {
		t.Fatalf("two different views: %.2f, then %.2f (%s)", one.Progress, two.Progress, two.Message)
	}
	again := postFrame(t, srv, "d=c1&mode=calib&start=1", board(-150, -25))
	if again.Progress != one.Progress {
		t.Errorf("started anew, the progress is %.2f, want that of a single view %.2f", again.Progress, one.Progress)
	}
}
