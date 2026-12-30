package phone

import (
	"errors"
	"math"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/geom"
	"github.com/AristarhUcolov/wheel-alignment/internal/live"
	"github.com/AristarhUcolov/wheel-alignment/internal/simulate"
)

// simPhone is a phone with the faults real ones have. Tests are built from the
// physical statement — "this phone, held this way against this wheel" — and
// never from the equations the code solves.
type simPhone struct {
	sign     float64   // +1 reports the reaction to gravity (Android), −1 gravity itself (iOS)
	bias     geom.Vec3 // accelerometer zero offset, m/s²
	cross    float64   // fraction of the y reading leaking into z
	mount    float64   // degrees the phone sits tipped against the bar (camera bump)
	noise    float64   // m/s², per batch after the phone's own averaging
	gyroBias geom.Vec3 // deg/s
	gain     geom.Vec3 // what each axis shows for one unit, 0 for 1
	// round is the step the browser rounds acceleration to, 0 when it does not.
	round float64
	rng   *rand.Rand
}

func typicalPhone(seed int64, sign float64) *simPhone {
	return &simPhone{
		// 0.01 m/s² per 100 ms batch is a noisy phone: about 1 mg after the
		// phone's own averaging of six readings, 0.06° per batch.
		sign: sign, bias: geom.V(0.08, -0.12, 0.25), cross: 0.01, mount: 1.2, noise: 0.01,
		gyroBias: geom.V(0.2, -0.35, 0.15), rng: rand.New(rand.NewSource(seed)),
	}
}

// frame is the phone's orientation: its x, y, z axes in the world (+Z up).
type frame struct{ x, y, z geom.Vec3 }

func (p *simPhone) read(f frame, omega geom.Vec3, dt float64) Sample {
	up := geom.V(0, 0, G)
	ax, ay, az := up.Dot(f.x), up.Dot(f.y), up.Dot(f.z)
	az += p.cross * ay
	// One batch: the mean of six readings, each with the sensor's scale, offset
	// and noise in it and rounded by the browser if it does that.
	n := func(v, gain, bias float64) float64 {
		if gain == 0 {
			gain = 1
		}
		if p.round == 0 {
			return p.sign * (v*gain + bias + p.rng.NormFloat64()*p.noise)
		}
		sum := 0.0
		for i := 0; i < 6; i++ {
			x := v*gain + bias + p.rng.NormFloat64()*p.noise*math.Sqrt(6)
			sum += math.Round(x/p.round) * p.round
		}
		return p.sign * sum / 6
	}
	s := Sample{
		DT: dt, N: 6, HasGyro: true,
		AX: n(ax, p.gain.X, p.bias.X),
		AY: n(ay, p.gain.Y, p.bias.Y),
		AZ: n(az, p.gain.Z, p.bias.Z),
		GX: omega.Dot(f.x) + p.gyroBias.X,
		GY: omega.Dot(f.y) + p.gyroBias.Y,
		GZ: omega.Dot(f.z) + p.gyroBias.Z,
	}
	return s
}

func flatUp() frame   { return frame{geom.V(1, 0, 0), geom.V(0, 1, 0), geom.V(0, 0, 1)} }
func flatDown() frame { return frame{geom.V(-1, 0, 0), geom.V(0, 1, 0), geom.V(0, 0, -1)} }

// onRim is the phone pressed screen-out against a bar across the rim of a
// wheel whose outboard spin axis is a, upright or upside down, tipped by the
// phone's own mount angle about its x axis.
func (p *simPhone) onRim(a geom.Vec3, upright bool) frame {
	zc := a.Unit()
	yc := geom.V(0, 0, 1).Sub(zc.Scale(zc.Z)).Unit()
	if !upright {
		yc = yc.Neg()
	}
	xc := yc.Cross(zc)
	d := p.mount * math.Pi / 180
	return frame{xc, yc.Scale(math.Cos(d)).Add(zc.Scale(math.Sin(d))), yc.Scale(-math.Sin(d)).Add(zc.Scale(math.Cos(d)))}
}

func rotate(f frame, r geom.Mat3) frame { return frame{r.MulVec(f.x), r.MulVec(f.y), r.MulVec(f.z)} }

type rig struct {
	t    *testing.T
	l    *Link
	hub  *live.Hub
	now  time.Time
	id   string
	last PhoneState

	// How far from straight the wheels end a caster sweep, by the gyroscope,
	// and how the phone then stands.
	back float64
	at   frame
}

func newRig(t *testing.T) *rig {
	hub := live.NewHub()
	r := &rig{t: t, hub: hub, now: time.Unix(2_000_000, 0), id: "testphone1"}
	hub.SetClock(func() time.Time { return r.now })
	r.l = NewLink(hub, t.TempDir())
	r.l.now = func() time.Time { return r.now }
	return r
}

func (r *rig) cmd(req phoneRequest) PhoneState {
	r.t.Helper()
	st, err := r.l.handle(r.id, req)
	if err != nil {
		r.t.Fatalf("command %+v: %v", req, err)
	}
	r.last = st
	return st
}

// hold keeps the phone in one orientation for d, one batch per 100 ms.
func (r *rig) hold(p *simPhone, f frame, d time.Duration) PhoneState {
	for t := time.Duration(0); t < d; t += 100 * time.Millisecond {
		r.now = r.now.Add(100 * time.Millisecond)
		r.last, _ = r.l.handle(r.id, phoneRequest{Samples: []Sample{p.read(f, geom.Vec3{}, 0.1)}})
	}
	return r.last
}

// turnOver turns the phone from screen up to screen down in a second, the way
// a hand does it: a half turn about the phone's long side, with the gyroscope
// seeing the turn.
func (r *rig) turnOver(p *simPhone) {
	const steps = 10
	axis := geom.V(0, 1, 0)
	for i := 1; i <= steps; i++ {
		th := math.Pi * float64(i) / steps
		f := rotate(flatUp(), geom.Rodrigues(axis, th))
		r.now = r.now.Add(100 * time.Millisecond)
		r.last, _ = r.l.handle(r.id, phoneRequest{Samples: []Sample{p.read(f, axis.Scale(180), 0.1)}})
	}
}

// shake is the phone being handled between positions.
func (r *rig) shake(p *simPhone, f frame) {
	for i := 0; i < 5; i++ {
		r.now = r.now.Add(100 * time.Millisecond)
		s := p.read(f, geom.Vec3{}, 0.1)
		s.AX += 2 * float64(i%2*2-1)
		r.l.handle(r.id, phoneRequest{Samples: []Sample{s}})
	}
}

func (r *rig) calibrate(p *simPhone, a geom.Vec3) {
	r.t.Helper()
	r.cmd(phoneRequest{Cmd: "flat"})
	r.hold(p, flatUp(), 3500*time.Millisecond)
	if r.last.Step != StepFlatDown {
		r.t.Fatalf("flat, screen up: still at %s (%s)", r.last.Step, r.last.Error)
	}
	r.turnOver(p)
	r.hold(p, flatDown(), 3500*time.Millisecond)
	if !r.last.Flat || r.last.Step != StepMountUp {
		r.t.Fatalf("flat calibration did not complete: %+v", r.last)
	}
	r.hold(p, p.onRim(a, true), 3500*time.Millisecond)
	if r.last.Step != StepMountDown {
		r.t.Fatalf("mount, upright: still at %s (%s)", r.last.Step, r.last.Error)
	}
	r.shake(p, p.onRim(a, false))
	r.hold(p, p.onRim(a, false), 3500*time.Millisecond)
	if !r.last.Mounted || r.last.Step != StepLive {
		r.t.Fatalf("mount calibration did not complete: %+v", r.last)
	}
}

func spinAxis(p align.Position, camber, toe float64) geom.Vec3 {
	return simulate.WheelSpec{Camber: align.Deg(camber), Toe: align.Deg(toe)}.SpinAxis(p)
}

// TestCamberThroughCalibration: a phone whose accelerometer is off by 1.5° on
// its own, tipped 1.2° by its camera bump and leaking 1% of its y axis into z,
// must still read camber to within 0.05° — on the wheel it was calibrated on,
// on another wheel, and held upside down; both platform sign conventions. The
// simulated phone is a noisy one, and the remaining error is noise in the
// calibration itself (the zero offset is found to about 0.01°); a quieter phone
// does proportionally better.
func TestCamberThroughCalibration(t *testing.T) {
	for _, sign := range []float64{1, -1} {
		r := newRig(t)
		p := typicalPhone(7, sign)
		r.cmd(phoneRequest{Wheel: "FL"})

		// Before calibration the phone must not reach the live screen: its
		// raw error is larger than any factory tolerance.
		r.hold(p, p.onRim(spinAxis(align.FL, -0.8, 0.1), true), 2*time.Second)
		if r.hub.Frame().Params["camber_FL"].Has {
			t.Fatal("an uncalibrated phone sent camber to the live screen")
		}
		raw := r.l.devices[r.id].Cal
		uncal, _ := raw.Camber(p.read(p.onRim(spinAxis(align.FL, -0.8, 0.1), true), geom.Vec3{}, 0.1))
		t.Logf("sign %+v: uncalibrated reading %.2f° for a true −0.80°", sign, uncal)

		r.calibrate(p, spinAxis(align.FL, -0.8, 0.1))

		for _, c := range []struct {
			wheel   align.Position
			camber  float64
			upright bool
		}{
			{align.FL, -0.8, true}, {align.FL, -0.8, false},
			{align.FR, 0.35, true}, {align.RR, -1.6, true}, {align.RL, 0.0, false},
		} {
			r.cmd(phoneRequest{Wheel: c.wheel.String()})
			r.shake(p, p.onRim(spinAxis(c.wheel, c.camber, 0.1), c.upright))
			// Held until settled, as a person waits for «стабильно».
			st := r.hold(p, p.onRim(spinAxis(c.wheel, c.camber, 0.1), c.upright), 5*time.Second)
			if st.Camber == nil {
				t.Fatalf("%s: no camber shown on the phone", c.wheel)
			}
			got := r.hub.Frame().Params["camber_"+c.wheel.String()]
			if !got.Has || math.Abs(got.Value-c.camber) > 0.05 {
				t.Errorf("sign %+v, %s %s: live camber %.3f°, true %.2f°", sign, c.wheel, map[bool]string{true: "upright", false: "upside down"}[c.upright], got.Value, c.camber)
			}
			if !got.Stable {
				t.Errorf("%s: a phone held still was not reported as settled", c.wheel)
			}
		}
	}
}

// TestCalibrationSurvivesRestart: the phone calibrates once, not every day.
func TestCalibrationSurvivesRestart(t *testing.T) {
	r := newRig(t)
	p := typicalPhone(3, 1)
	r.cmd(phoneRequest{Wheel: "FL"})
	r.calibrate(p, spinAxis(align.FL, 0.2, 0))
	dir := r.l.dir

	l2 := NewLink(live.NewHub(), dir)
	cal, ok := l2.cals[r.id]
	if !ok || !cal.Ready() {
		t.Fatal("calibration not reloaded")
	}
	if math.Abs(cal.Mount-r.l.devices[r.id].Cal.Mount) > 1e-9 {
		t.Error("reloaded mount offset differs")
	}
}

// TestFlatCalibrationChecks: a phone that is not flat, or never turned over,
// must not produce a calibration.
func TestFlatCalibrationChecks(t *testing.T) {
	r := newRig(t)
	p := typicalPhone(5, 1)
	r.cmd(phoneRequest{Cmd: "flat"})
	tilted := rotate(flatUp(), geom.Rodrigues(geom.V(1, 0, 0), 20*math.Pi/180))
	st := r.hold(p, tilted, 3500*time.Millisecond)
	if st.Step != StepFlatUp || st.Error == "" {
		t.Errorf("a phone tilted 20° was accepted as flat: %+v", st)
	}
	r.hold(p, flatUp(), 3500*time.Millisecond)
	st = r.hold(p, flatUp(), 4*time.Second) // never turned over
	if st.Flat {
		t.Error("calibration completed without the phone being turned over")
	}
}

// TestRunoutCompensation: a rim face tipped 0.4° relative to the wheel reads
// camber+0.4 at one position and camber−0.4 half a turn later. After the
// procedure the phone shows the true camber.
func TestRunoutCompensation(t *testing.T) {
	r := newRig(t)
	p := typicalPhone(11, 1)
	r.cmd(phoneRequest{Wheel: "RL"})
	const camber, runout = -1.2, 0.4
	r.calibrate(p, spinAxis(align.RL, camber, 0))

	r.cmd(phoneRequest{Cmd: "runout"})
	st := r.hold(p, p.onRim(spinAxis(align.RL, camber+runout, 0), true), 2500*time.Millisecond)
	if st.Step != StepRunout2 {
		t.Fatalf("runout first reading not taken: %+v", st)
	}
	// Left on the rim without rolling the car: must not be taken as the second
	// reading.
	st = r.hold(p, p.onRim(spinAxis(align.RL, camber+runout, 0), true), 2500*time.Millisecond)
	if st.Step != StepRunout2 {
		t.Fatal("second runout reading taken without the phone being moved")
	}
	r.shake(p, p.onRim(spinAxis(align.RL, camber-runout, 0), true))
	st = r.hold(p, p.onRim(spinAxis(align.RL, camber-runout, 0), true), 2500*time.Millisecond)
	if st.Runout == nil {
		t.Fatalf("no runout after the second reading: %+v", st)
	}
	if math.Abs(*st.Runout-runout) > 0.02 {
		t.Fatalf("runout %.3f, want %.2f", *st.Runout, runout)
	}
	st = r.hold(p, p.onRim(spinAxis(align.RL, camber-runout, 0), true), 2*time.Second)
	if got := r.hub.Frame().Params["camber_RL"].Value; math.Abs(got-camber) > 0.03 {
		t.Errorf("compensated camber %.3f, true %.2f", got, camber)
	}
}

// TestCasterByGyroscope: the whole guided sweep — straight, out, in, back — with
// the steering angle measured by a drifting gyroscope, on both front wheels.
// Caster must come out within a tenth of a degree, and camber must not be
// published while the wheel is turned (it is not the straight-ahead camber).
func TestCasterByGyroscope(t *testing.T) {
	for _, pos := range []align.Position{align.FL, align.FR} {
		r := newRig(t)
		p := typicalPhone(int64(pos)+20, 1)
		w := simulate.WheelSpec{Camber: align.Deg(-0.5), Toe: align.Deg(0.08), Caster: align.Deg(3.5), SAI: align.Deg(12)}
		a0 := w.SpinAxis(pos)
		r.cmd(phoneRequest{Wheel: pos.String()})
		r.calibrate(p, a0)
		f0 := p.onRim(a0, true)

		before := r.hub.Frame().Params["camber_"+pos.String()].Value
		r.cmd(phoneRequest{Cmd: "caster"})
		r.hold(p, f0, 3500*time.Millisecond)
		if r.last.Step != StepCasterOut {
			t.Fatalf("%s: straight-ahead reading not taken: %+v", pos, r.last)
		}
		k := w.SteeringAxis(pos)
		s := pos.SideSign()
		// Steer: θ is the outboard steer angle; the body turns about k by s·θ.
		steer := func(from, to float64, secs float64) frame {
			steps := int(secs / 0.1)
			var f frame
			for i := 1; i <= steps; i++ {
				th := from + (to-from)*float64(i)/float64(steps)
				rate := (to - from) / secs // deg/s of outboard steer
				f = rotate(f0, geom.Rodrigues(k, s*th*math.Pi/180))
				omega := k.Scale(s * rate)
				r.now = r.now.Add(100 * time.Millisecond)
				r.last, _ = r.l.handle(r.id, phoneRequest{Samples: []Sample{p.read(f, omega, 0.1)}})
				// Nothing may be published while the wheel is turned: the
				// camber then is not the straight-ahead camber.
				if fr := r.hub.Frame().Params["camber_"+pos.String()]; r.last.Step != StepLive && fr.Value != before {
					t.Fatalf("%s: camber %.3f published while the wheel was turned", pos, fr.Value)
				}
			}
			return f
		}
		fOut := steer(0, 19.4, 2)
		r.hold(p, fOut, 2500*time.Millisecond)
		if r.last.Step != StepCasterIn {
			t.Fatalf("%s: outward reading not taken at 19.4° (steer %v): %+v", pos, r.last.Steer, r.last)
		}
		fIn := steer(19.4, -21.1, 4)
		r.hold(p, fIn, 2500*time.Millisecond)
		if r.last.Step != StepCasterBack || r.last.Caster == nil {
			t.Fatalf("%s: inward reading not taken: %+v", pos, r.last)
		}
		steer(-21.1, 0, 2)
		r.hold(p, f0, 2500*time.Millisecond)
		if r.last.Step != StepLive {
			t.Errorf("%s: did not return to live after straightening: %s", pos, r.last.Step)
		}
		got := r.hub.Frame().Params["caster_"+pos.String()]
		if !got.Has || math.Abs(got.Value-3.5) > 0.1 {
			t.Errorf("%s: caster %.3f°, true 3.50°", pos, got.Value)
		}
		t.Logf("%s: caster %.3f° (true 3.5°), SAI %v", pos, got.Value, r.hub.Frame().Params["sai_"+pos.String()].Value)
	}
}

// TestPhonePageNeedsTheKey: nothing is served without the current key.
func TestPhonePageNeedsTheKey(t *testing.T) {
	l := NewLink(live.NewHub(), t.TempDir())
	l.SetToken("abc123")
	h := l.Handler()
	for _, c := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/p/wrong", http.StatusNotFound},
		{"POST", "/p/wrong/data", http.StatusNotFound},
		{"GET", "/p/wrong/icon.png", http.StatusNotFound},
		{"GET", "/p/abc123", http.StatusOK},
		{"GET", "/p/abc123/icon.png", http.StatusOK},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, strings.NewReader(`{"d":"x"}`)))
		if rec.Code != c.want {
			t.Errorf("%s %s: %d, want %d", c.method, c.path, rec.Code, c.want)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/p/abc123", nil))
	if n := strings.Count(rec.Body.String(), `href="/p/abc123/icon.png"`); n != 2 {
		t.Errorf("the page names its icon %d times, want 2: for the tab and for the home screen", n)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/p/abc123/data", strings.NewReader(`{"d":"phone1","wheel":"FR"}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"wheel":"FR"`) {
		t.Errorf("valid request: %d %s", rec.Code, rec.Body.String())
	}
}

func TestQRCode(t *testing.T) {
	svg, err := qrSVG("https://192.168.1.10:8701/p/abcdefghij")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(svg, "<svg") || !strings.Contains(svg, "<path") {
		t.Error("not an SVG QR code")
	}
}

// TestForgetPhone: a phone connected by mistake is disconnected from the
// desktop — its readings leave the live screen, it cannot come straight back
// while still sending, and it is let in again only when allowed.
func TestForgetPhone(t *testing.T) {
	r := newRig(t)
	p := typicalPhone(5, 1)
	r.cmd(phoneRequest{Wheel: "FR"})
	r.calibrate(p, spinAxis(align.FR, 0.3, 0))
	r.hold(p, p.onRim(spinAxis(align.FR, 0.3, 0), true), 3*time.Second)
	if !r.hub.Frame().Params["camber_FR"].Has {
		t.Fatal("setup: no camber on the live screen")
	}

	if !r.l.Forget(r.id) {
		t.Fatal("a connected phone was not found")
	}
	if r.hub.Frame().Params["camber_FR"].Has {
		t.Error("the disconnected phone's camber stayed on the live screen")
	}
	if _, err := r.l.handle(r.id, phoneRequest{Samples: []Sample{p.read(flatUp(), geom.Vec3{}, 0.1)}}); !errors.Is(err, ErrForgotten) {
		t.Errorf("a disconnected phone was let back in: %v", err)
	}
	inf := r.l.Info()
	if len(inf.Devices) != 0 || len(inf.Blocked) != 1 || inf.Blocked[0].ID != r.id {
		t.Errorf("lists after disconnecting: devices %v, blocked %v", inf.Devices, inf.Blocked)
	}

	// Over HTTP the page is told 410, so it stops instead of retrying.
	r.l.SetToken("k")
	body := `{"d":"` + r.id + `","samples":[]}`
	rec := httptest.NewRecorder()
	r.l.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/p/k/data", strings.NewReader(body)))
	if rec.Code != http.StatusGone {
		t.Errorf("status %d for a disconnected phone, want 410", rec.Code)
	}

	if !r.l.Allow(r.id) {
		t.Fatal("allow: phone not in the blocked list")
	}
	st := r.cmd(phoneRequest{Wheel: "FR"})
	if !st.Mounted {
		t.Error("the phone's calibration was lost on disconnecting — it belongs to the phone")
	}
}

// TestPhoneOnTheTableIsNotOnTheWheel: when the flat calibration ends, the phone
// lies on the table, screen down, and the next step is to press it to the rim.
// Lying there it must not be taken for pressed already, nor shown as camber,
// whichever way its sensor is out.
func TestPhoneOnTheTableIsNotOnTheWheel(t *testing.T) {
	for dir := 0; dir < 360; dir += 30 {
		r := newRig(t)
		p := typicalPhone(int64(dir), 1)
		p.bias.X, p.bias.Y = 0.15*math.Sin(rad(float64(dir))), 0.15*math.Cos(rad(float64(dir)))
		r.cmd(phoneRequest{Wheel: "FL"})
		r.cmd(phoneRequest{Cmd: "flat"})
		r.hold(p, flatUp(), 3500*time.Millisecond)
		r.turnOver(p)
		if st := r.hold(p, flatDown(), 12*time.Second); st.Step != StepMountUp || st.Error != "" {
			t.Fatalf("offset towards %d°: the phone still lies on the table, but the step is %s (%q)", dir, st.Step, st.Error)
		}
		r.shake(p, flatUp())
		if st := r.hold(p, flatUp(), 4*time.Second); st.Step != StepMountUp || st.Error == "" {
			t.Fatalf("offset towards %d°: put down screen up, the phone is at %s and says %q", dir, st.Step, st.Error)
		}

		// The calibration goes on as if nothing had happened, and a calibrated
		// phone put down on the table has no camber to show.
		on := spinAxis(align.FL, -0.8, 0)
		r.hold(p, p.onRim(on, true), 3500*time.Millisecond)
		r.shake(p, p.onRim(on, false))
		r.hold(p, p.onRim(on, false), 3500*time.Millisecond)
		if r.last.Step != StepLive || !r.last.Mounted {
			t.Fatalf("offset towards %d°: mount calibration did not complete: %+v", dir, r.last)
		}
		for name, f := range map[string]frame{"up": flatUp(), "down": flatDown()} {
			r.shake(p, f)
			if st := r.hold(p, f, 5*time.Second); st.Camber != nil {
				t.Errorf("offset towards %d°: lying screen %s, the phone shows a camber of %.1f°", dir, name, *st.Camber)
			}
			if x := r.hub.Frame().Params["camber_FL"]; x.Has && math.Abs(x.Value) > 10 {
				t.Errorf("offset towards %d°: lying screen %s, the phone sent %.1f° to the car", dir, name, x.Value)
			}
		}
	}
}

// TestCalibrationOverSlowWiFi: a phone that gets a batch through only once in a
// second or so still finishes its calibration, in about the same time.
func TestCalibrationOverSlowWiFi(t *testing.T) {
	for _, every := range []time.Duration{500, 700, 1000, 1200, 1400} {
		every *= time.Millisecond
		r := newRig(t)
		p := typicalPhone(int64(every), 1)
		hold := func(f frame, want Step) {
			t.Helper()
			for i := 0; r.last.Step != want; i++ {
				if i*int(every) > int(6*time.Second) {
					t.Fatalf("a batch every %v: still at %s after 6 s, want %s (%s)", every, r.last.Step, want, r.last.Error)
				}
				r.now = r.now.Add(every)
				r.last, _ = r.l.handle(r.id, phoneRequest{Samples: []Sample{p.read(f, geom.Vec3{}, every.Seconds())}})
			}
		}
		on := spinAxis(align.FL, -0.8, 0.1)
		r.cmd(phoneRequest{Wheel: "FL"})
		r.cmd(phoneRequest{Cmd: "flat"})
		hold(flatUp(), StepFlatDown)
		r.turnOver(p)
		hold(flatDown(), StepMountUp)
		r.shake(p, p.onRim(on, true))
		hold(p.onRim(on, true), StepMountDown)
		r.shake(p, p.onRim(on, false))
		hold(p.onRim(on, false), StepLive)
	}
}

// TestProgressOnlyInPlace: the bar fills while the phone is held as asked. With
// the phone still in the previous position it stays empty, however still the
// phone is — a full bar and nothing happening looks like a fault.
func TestProgressOnlyInPlace(t *testing.T) {
	r := newRig(t)
	p := typicalPhone(31, 1)
	on := spinAxis(align.FL, -0.8, 0.1)
	r.cmd(phoneRequest{Wheel: "FL"})
	r.cmd(phoneRequest{Cmd: "flat"})
	check := func(what string, f frame, filling bool, step Step) {
		t.Helper()
		if st := r.hold(p, f, 1500*time.Millisecond); st.Step != step || (st.Progress > 0.3) != filling {
			t.Errorf("%s: at %s with the bar at %.0f%%, want %s, filling %v", what, st.Step, 100*st.Progress, step, filling)
		}
	}
	check("on the table, screen up", flatUp(), true, StepFlatUp)
	r.hold(p, flatUp(), 2*time.Second)
	check("not turned over yet", flatUp(), false, StepFlatDown)
	r.turnOver(p)
	check("turned over", flatDown(), true, StepFlatDown)
	r.hold(p, flatDown(), 2*time.Second)
	check("still on the table", flatDown(), false, StepMountUp)
	r.shake(p, p.onRim(on, true))
	check("on the rim", p.onRim(on, true), true, StepMountUp)
	r.hold(p, p.onRim(on, true), 2*time.Second)
	check("not turned upside down yet", p.onRim(on, true), false, StepMountDown)
	r.shake(p, p.onRim(on, false))
	check("upside down", p.onRim(on, false), true, StepMountDown)
}
