package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/live"
	"github.com/AristarhUcolov/wheel-alignment/internal/measure"
	"github.com/AristarhUcolov/wheel-alignment/internal/specs"
	"github.com/AristarhUcolov/wheel-alignment/internal/suspension"
)

// The live side of the HTTP API: the session (which car, which suspension,
// which rim), the stream of frames for the adjustment screen, and the ways
// readings get in — typed by hand, sent by a sensor, or simulated.

// session is the car on the stand right now — the job. It is kept on disk;
// see job.go.
type session struct {
	mu sync.Mutex

	// path is the job's file; empty when nothing is kept (tests, no data
	// directory).
	path string

	specID    string
	frontSusp suspension.Type
	rearSusp  suspension.Type
	rimIn     float64 // 0 while nobody has said what it is
	trackF    float64
	trackR    float64
	scope     live.Scope

	// id names the job in the journal, once there is something in it;
	// started is when that was, and updated is when it last changed. content
	// is the job as of then, written what its file holds.
	id      string
	started time.Time
	updated time.Time
	content string
	written string

	// turn names this job's stay on the stand: it changes whenever another
	// one takes its place. A page left open in a second browser tab tells by
	// it that the forms it shows belong to a car that has gone.
	turn string

	before *Snapshot
	after  *Snapshot
	// The demonstration's snapshots: shown while it runs, never kept.
	demoBefore *Snapshot
	demoAfter  *Snapshot

	// manual is each wheel's typed-in readings exactly as the form holds
	// them, axles the toe taken across an axle, printout the sheet of another
	// machine, optical the last photo measurement. All are put back on screen
	// when the program starts again.
	manual    map[string]ManualLiveRequest
	axles     map[string]AxleRequest
	printout  *PrintoutRequest
	optical   *align.Result
	opticalAt time.Time

	// What only the interface reads: the preparation checklist, the
	// string-line squareness inputs, the report's header.
	box    map[string]string
	checks map[string]bool
	report ReportMeta
	notes  map[string]string
}

// Snapshot is the state of the car at one moment, for the before/after report.
type Snapshot struct {
	Label  string       `json:"label"`
	Time   time.Time    `json:"time"`
	Result align.Result `json:"result"`
	Report specs.Report `json:"report"`
	// Demo marks a snapshot of the demonstration car.
	Demo bool `json:"demo,omitempty"`
}

// SessionRequest changes the session. Zero values leave a field as it is,
// except that choosing a new vehicle resets suspension and rim to the new
// vehicle's own — see setSession for a rim the entry says nothing of.
type SessionRequest struct {
	SpecID          *string  `json:"spec_id"`
	FrontSuspension *string  `json:"front_suspension"`
	RearSuspension  *string  `json:"rear_suspension"`
	RimDiameterIn   *float64 `json:"rim_diameter_in"` // 0: not known
	TrackFrontMM    *float64 `json:"track_front_mm"`
	TrackRearMM     *float64 `json:"track_rear_mm"`
	// Scope is the part of the car the job is about: "" for all four wheels,
	// "front" or "rear" for one axle.
	Scope *string `json:"scope"`
}

// VehicleView is a spec as the interface needs it.
type VehicleView struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Make        string `json:"make"`
	Model       string `json:"model"`
	Class       string `json:"class,omitempty"`
	ClassName   string `json:"class_name,omitempty"`
	SourceKind  string `json:"source_kind"`
	SourceLabel string `json:"source_label"`
	SourceRef   string `json:"source_reference,omitempty"`
	SourceURL   string `json:"source_url,omitempty"`
	Verified    bool   `json:"verified"`
	Disclaimer  string `json:"disclaimer,omitempty"`
	Notes       string `json:"notes,omitempty"`
	Local       bool   `json:"local,omitempty"`
	HasFigures  bool   `json:"has_figures"`
	YearFrom    int    `json:"year_from,omitempty"`
	YearTo      int    `json:"year_to,omitempty"`
}

// SessionView is the whole session as the interface needs it.
type SessionView struct {
	Vehicle *VehicleView `json:"vehicle"`
	// Limits is the entry whose tolerances apply — the vehicle itself, or for
	// a catalog entry the class guidance it names. Nil when nothing applies.
	Limits *VehicleView `json:"limits"`
	Spec   *specs.Spec  `json:"spec,omitempty"`

	FrontSuspension suspension.Info `json:"front_suspension"`
	RearSuspension  suspension.Info `json:"rear_suspension"`

	// RimDiameterIn is 0 while the size of the rim is not known: the entries
	// of most cars do not give it, and one model comes on several. The
	// interface asks for it where millimetres have to become degrees.
	RimDiameterIn float64 `json:"rim_diameter_in"`
	// RimShownIn is the rim the millimetres on the screen are for: the car's
	// or, during the demonstration, the training car's.
	RimShownIn   float64 `json:"rim_shown_in,omitempty"`
	TrackFrontMM float64 `json:"track_front_mm"`
	TrackRearMM  float64 `json:"track_rear_mm"`
	Scope        string  `json:"scope"`
	Conditions   string  `json:"conditions,omitempty"`

	// Params describes every parameter on the live screen: label, tolerance,
	// whether and how it is adjusted on this car.
	Params map[string]specs.ParamSpec `json:"params"`

	// Lang is the interface language, so the page can pick its own texts.
	Lang string `json:"lang"`

	SimRunning bool `json:"sim_running"`
	SimAuto    bool `json:"sim_auto"`
	HasBefore  bool `json:"has_before"`
	HasAfter   bool `json:"has_after"`

	// The job as the interface left it: typed-in readings per wheel, the
	// string-line squareness inputs, the checklist and the report's header.
	Manual     map[string]ManualLiveRequest `json:"manual"`
	Axles      map[string]AxleRequest       `json:"axles"`
	Printout   *PrintoutRequest             `json:"printout,omitempty"`
	Box        map[string]string            `json:"box"`
	Checks     map[string]bool              `json:"checks"`
	ReportMeta ReportMeta                   `json:"report_meta"`
	Notes      map[string]string            `json:"notes"`

	// Previous is the job that has just made way for this one, in the answer
	// to starting or opening a job: one press takes the person back to it.
	Previous string `json:"previous,omitempty"`

	// Turn is the same for as long as the same job is on the stand.
	Turn string `json:"turn"`
}

func (s *Server) vehicleView(sp specs.Spec) *VehicleView {
	v := &VehicleView{
		ID: sp.ID, Title: sp.Title(), Make: sp.Make, Model: sp.Model,
		Class: string(sp.Class), SourceKind: string(sp.Source.Kind),
		SourceLabel: sp.Source.Kind.Label(), SourceRef: sp.Source.Reference,
		Verified: sp.Verified(), Disclaimer: sp.Disclaimer(), Notes: sp.Notes,
		Local: s.db.IsLocal(sp.ID), HasFigures: sp.HasFigures(),
		YearFrom: sp.YearFrom, YearTo: sp.YearTo,
	}
	if sp.Class != "" {
		v.ClassName = sp.Class.Label()
	}
	if s.db.IsSourceURL(sp.Source.URL) {
		v.SourceURL = sp.Source.URL
	}
	return v
}

// liveKeys lists every parameter the live screen shows.
func liveKeys() []string {
	var keys []string
	for _, p := range align.AllPositions {
		keys = append(keys, specs.KeyCamber+p.String(), specs.KeyToe+p.String())
		if p.IsFront() {
			keys = append(keys, specs.KeyCaster+p.String(), specs.KeySAI+p.String())
		}
	}
	return append(keys, specs.KeyFrontTotalToe, specs.KeyRearTotalToe,
		specs.KeyFrontCrossCamber, specs.KeyRearCrossCamber, specs.KeyFrontCrossCaster, specs.KeyThrustAngle)
}

// demoRimIn is the rim of the training car.
const demoRimIn = 15

// applySession pushes the session into the hub and returns its view. The
// caller holds s.sess.mu.
func (s *Server) applySessionLocked() SessionView {
	ss := s.sess
	before, after := s.snapsLocked()
	rimShown := ss.rimIn
	if rimShown == 0 && s.sim.Running() {
		rimShown = demoRimIn
	}
	view := SessionView{
		RimDiameterIn: ss.rimIn, RimShownIn: rimShown, TrackFrontMM: ss.trackF, TrackRearMM: ss.trackR, Scope: string(ss.scope),
		FrontSuspension: suspension.MustGet(ss.frontSusp),
		RearSuspension:  suspension.MustGet(ss.rearSusp),
		Params:          map[string]specs.ParamSpec{},
		SimRunning:      s.sim.Running(), SimAuto: s.sim.Auto(),
		Lang:      string(i18n.Current()),
		HasBefore: *before != nil, HasAfter: *after != nil,
		Manual: map[string]ManualLiveRequest{}, Axles: map[string]AxleRequest{}, Printout: ss.printout,
		Box: map[string]string{}, Checks: map[string]bool{},
		ReportMeta: ss.report, Notes: map[string]string{}, Turn: ss.turn,
	}
	for k, v := range ss.notes {
		view.Notes[k] = v
	}
	for k, v := range ss.manual {
		view.Manual[k] = v
	}
	for k, v := range ss.axles {
		view.Axles[k] = v
	}
	for k, v := range ss.box {
		view.Box[k] = v
	}
	for k, v := range ss.checks {
		view.Checks[k] = v
	}
	cfg := live.Config{
		FrontSuspension: ss.frontSusp, RearSuspension: ss.rearSusp,
		RimDiameterMM: align.Inches(rimShown), TrackFrontMM: ss.trackF, TrackRearMM: ss.trackR,
		Scope: ss.scope,
	}
	if sp, ok := s.db.Get(ss.specID); ok {
		view.Vehicle = s.vehicleView(sp)
		cfg.Vehicle = &sp
		if lim, ok := s.db.Limits(sp); ok {
			view.Limits = s.vehicleView(lim)
			view.Spec = &lim
			view.Conditions = specs.DescribeConditions(lim.Conditions)
			if c := specs.DescribeConditions(sp.Conditions); c != "" {
				view.Conditions = c
			}
			cfg.Limits = &lim
		}
	}
	for _, k := range liveKeys() {
		view.Params[k] = specs.Lookup(cfg.Limits, k)
	}
	s.hub.Configure(cfg)
	return view
}

// snapsLocked is where the snapshots on show are kept: the job's own, or the
// demonstration's while it is on the screen. The caller holds s.sess.mu.
func (s *Server) snapsLocked() (before, after **Snapshot) {
	if s.sim.Running() {
		return &s.sess.demoBefore, &s.sess.demoAfter
	}
	return &s.sess.before, &s.sess.after
}

// begunLocked reports whether anything has been measured of the car on the
// stand, or typed in for it. The caller holds s.sess.mu.
func (s *Server) begunLocked() bool {
	ss := s.sess
	return ss.before != nil || ss.after != nil || len(ss.manual) > 0 || len(ss.axles) > 0 || ss.printout != nil ||
		s.hub.CarFrame().Measured > 0
}

func (s *Server) getSession(w http.ResponseWriter, r *http.Request) {
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	writeJSON(w, http.StatusOK, s.applySessionLocked())
}

func (s *Server) setSession(w http.ResponseWriter, r *http.Request) {
	var req SessionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("%s: %w", i18n.T("не удалось прочитать запрос"), err))
		return
	}
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	ss := s.sess
	rimWas := ss.rimIn

	if req.SpecID != nil && *req.SpecID != ss.specID {
		id := *req.SpecID
		var rim, old float64 // of the entry chosen and of the one before
		if sp, ok := s.db.Get(ss.specID); ok {
			old = sp.RimDiameterIn
		}
		if id != "" {
			sp, ok := s.db.Get(id)
			if !ok {
				writeErr(w, http.StatusNotFound, errors.New(i18n.T("автомобиль не найден в базе")))
				return
			}
			ss.frontSusp, ss.rearSusp, rim = sp.FrontSuspension, sp.RearSuspension, sp.RimDiameterIn
		}
		// The rim is the new entry's, and not known when the entry does not
		// say: the size left over from the car before would pass for this
		// one's. But what the person has looked up themselves is of the car
		// on the stand, and stays while it is the same car; and so does the
		// rim its millimetres have been worked out with.
		typed, begun := ss.rimIn > 0 && ss.rimIn != old, s.begunLocked()
		switch {
		case typed && (begun || ss.specID == ""):
		case rim > 0 || !begun:
			ss.rimIn = rim
		}
		// The snapshots stay: they are measurements, and the verdict on them
		// is worked out when the report is shown. Choosing another entry for
		// the car on the stand — the right generation, one's own figures — is
		// a correction; the next car is a new job.
		ss.specID = id
	}
	if req.Scope != nil {
		sc := live.Scope(*req.Scope)
		if !sc.Valid() {
			writeErr(w, http.StatusBadRequest, errors.New(i18n.F("неизвестная часть машины %q", *req.Scope)))
			return
		}
		ss.scope = sc
	}
	if req.FrontSuspension != nil {
		t := suspension.Type(*req.FrontSuspension)
		if err := suspension.Validate(t, suspension.AxleFront); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		ss.frontSusp = t
	}
	if req.RearSuspension != nil {
		t := suspension.Type(*req.RearSuspension)
		if err := suspension.Validate(t, suspension.AxleRear); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		ss.rearSusp = t
	}
	if req.RimDiameterIn != nil {
		if v := *req.RimDiameterIn; v != 0 && !isRim(v) {
			writeErr(w, http.StatusBadRequest, errBadRim)
			return
		}
		ss.rimIn = *req.RimDiameterIn
	}
	if req.TrackFrontMM != nil {
		if v := *req.TrackFrontMM; v < 0 || v > 4000 {
			writeErr(w, http.StatusBadRequest, errors.New(i18n.T("колея должна быть от 0 до 4000 мм")))
			return
		}
		ss.trackF = *req.TrackFrontMM
	}
	if req.TrackRearMM != nil {
		if v := *req.TrackRearMM; v < 0 || v > 4000 {
			writeErr(w, http.StatusBadRequest, errors.New(i18n.T("колея должна быть от 0 до 4000 мм")))
			return
		}
		ss.trackR = *req.TrackRearMM
	}
	s.applySessionLocked()
	// Millimetres typed in are an angle only for a given rim: a new diameter
	// changes it.
	if ss.rimIn != rimWas {
		s.reapplyManual(rimWas)
		s.reapplyPrintout()
	}
	s.saveJobLocked()
	writeJSON(w, http.StatusOK, s.applySessionLocked())
}

// liveStream serves frames as Server-Sent Events. SSE rather than WebSockets:
// it is one-way, which is all the screen needs, it reconnects by itself, and it
// needs nothing beyond the standard library.
func (s *Server) liveStream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, errors.New(i18n.T("потоковая передача не поддерживается")))
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	ch, stop := s.hub.Subscribe()
	defer stop()

	if b, err := json.Marshal(s.hub.Frame()); err == nil {
		fmt.Fprintf(w, "data: %s\n\n", b)
		fl.Flush()
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.ctx.Done():
			return
		case b, ok := <-ch:
			if !ok {
				return
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return
			}
			fl.Flush()
		}
	}
}

func (s *Server) liveFrame(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.hub.Frame())
}

// Ways of measuring by hand other than the usual ones.
const (
	byPlumb = "plumb" // camber with a plumb line and a ruler
	byTape  = "tape"  // toe across the axle: see AxleRequest
)

// ManualLiveRequest is one wheel measured by hand during adjustment: a fresh
// gauge reading, a fresh pair of string-line distances, or both.
type ManualLiveRequest struct {
	Wheel string `json:"wheel"`

	Camber    *float64 `json:"camber"`     // gauge reading, degrees
	Camber180 *float64 `json:"camber_180"` // same spot after half a wheel turn
	Invert    bool     `json:"invert_gauge"`

	// CamberBy says how camber was taken: "" with the gauge, "plumb" with a
	// plumb line hanging outside the wheel — its distances to the top and the
	// bottom of the rim, and the same after half a wheel turn. The numbers of
	// the way not used stay in the form.
	CamberBy         string   `json:"camber_by,omitempty"`
	PlumbTopMM       *float64 `json:"plumb_top_mm,omitempty"`
	PlumbBottomMM    *float64 `json:"plumb_bottom_mm,omitempty"`
	PlumbTop180MM    *float64 `json:"plumb_top_180_mm,omitempty"`
	PlumbBottom180MM *float64 `json:"plumb_bottom_180_mm,omitempty"`
	PlumbSpanMM      *float64 `json:"plumb_span_mm,omitempty"` // the rim's edges by default, once its size is known

	// ToeBy "tape" says this wheel's axle is measured across the car, and its
	// string-line readings are not to be used.
	ToeBy string `json:"toe_by,omitempty"`

	ToeFrontMM   *float64 `json:"toe_front_mm"`
	ToeRearMM    *float64 `json:"toe_rear_mm"`
	ToeSpanMM    float64  `json:"toe_span_mm,omitempty"`
	StringInside bool     `json:"string_inside,omitempty"`

	Sweep *SweepInput `json:"sweep,omitempty"`

	// The caster sweep as typed, each reading on its own: one may be filled
	// in before the other. Sweep, when sent, takes precedence.
	SweepOut  *float64 `json:"sweep_out,omitempty"`
	SweepIn   *float64 `json:"sweep_in,omitempty"`
	HalfSweep *float64 `json:"half_sweep,omitempty"`

	// Replace makes the request the wheel's whole typed-in state: a field
	// left out is a field the person emptied, and its number leaves the
	// screen. Without it only what is sent is applied — the form of the API
	// sensors and scripts use.
	Replace bool `json:"replace,omitempty"`

	// When each quantity was last typed in, so that after a restart the
	// latest reading of a wheel is on the screen, whatever took it.
	CamberAt time.Time `json:"camber_at,omitzero"`
	ToeAt    time.Time `json:"toe_at,omitzero"`
	CasterAt time.Time `json:"caster_at,omitzero"`
}

// camber is the wheel's camber from the fields of the way it was taken; ok is
// false while they are not filled in, or cannot be worked out because the size
// of the rim is not known.
func (m ManualLiveRequest) camber(rimMM float64) (a align.Angle, ok bool, err error) {
	if m.CamberBy != byPlumb {
		if m.Camber == nil {
			return 0, false, nil
		}
		a, _ = inclinometer(*m.Camber, m.Camber180, m.Invert).Camber()
		return a, true, nil
	}
	if m.PlumbTopMM == nil || m.PlumbBottomMM == nil {
		return 0, false, nil
	}
	p := measure.Plumb{TopMM: *m.PlumbTopMM, BottomMM: *m.PlumbBottomMM}
	switch {
	case m.PlumbSpanMM != nil && *m.PlumbSpanMM > 0:
		p.SpanMM = *m.PlumbSpanMM
	case rimMM > 0:
		p.SpanMM = rimMM + measure.FlangeMM
	default:
		return 0, false, nil
	}
	if m.PlumbTop180MM != nil && m.PlumbBottom180MM != nil {
		p.Top180MM, p.Bottom180MM, p.Has180 = *m.PlumbTop180MM, *m.PlumbBottom180MM, true
	}
	a, _, err = p.Camber()
	return a, err == nil, err
}

func inclinometer(at0 float64, at180 *float64, invert bool) measure.Inclinometer {
	inc := measure.Inclinometer{At0Deg: at0, Invert: invert}
	if at180 != nil {
		inc.At180Deg, inc.Has180 = *at180, true
	}
	return inc
}

// isRim reports whether the figure can be the diameter of a road wheel's rim.
func isRim(in float64) bool { return in >= 8 && in <= 30 }

var errBadRim = i18n.Err("диаметр обода должен быть от 8 до 30 дюймов")

// errNoRim is the answer to millimetres that cannot become an angle.
var errNoRim = i18n.Err("не указан диаметр обода: без него схождение в миллиметрах невозможно перевести в угол")

// stringToe is a wheel's toe from the string-line distances at the front and
// rear rim edges; span 0 means the rim's diameter, which must be known then.
func stringToe(front, rear, span float64, inside bool, rimMM float64) (align.Angle, error) {
	if span <= 0 {
		span = rimMM
	}
	if span <= 0 {
		return 0, errNoRim
	}
	side := measure.LineOutside
	if inside {
		side = measure.LineInside
	}
	return measure.StringToe{FrontMM: front, RearMM: rear, SpanMM: span, Side: side}.Toe()
}

func measureSweep(out, in, half float64) measure.SweepReading {
	return measure.SweepReading{CamberOut: align.Deg(out), CamberIn: align.Deg(in), HalfSweep: align.Deg(half)}
}

func parseWheel(s string) (align.Position, error) {
	for _, p := range align.AllPositions {
		if strings.EqualFold(s, p.String()) {
			return p, nil
		}
	}
	return 0, errors.New(i18n.F("неизвестное колесо %q (нужно FL, FR, RL или RR)", s))
}

// manualSource is the source id for typed-in readings, manualInfo how it
// appears among the sources.
const manualSource = "manual"

var manualInfo = live.SourceInfo{ID: manualSource, Kind: "manual",
	Name: i18n.N("Ручной ввод"), Detail: i18n.N("угломер, отвес, струны, рулетка")}

func (s *Server) liveManual(w http.ResponseWriter, r *http.Request) {
	var req ManualLiveRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("%s: %w", i18n.T("не удалось прочитать замер"), err))
		return
	}
	pos, err := parseWheel(req.Wheel)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if (req.Sweep != nil || req.SweepOut != nil || req.SweepIn != nil) && !pos.IsFront() {
		writeErr(w, http.StatusBadRequest, errors.New(i18n.T("кастер меряется только на передних колёсах")))
		return
	}
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	// The form is kept as typed even when a number in it is refused: the
	// person sees the message and corrects the field, and a restart in
	// between must not lose the rest of what they entered.
	what := s.rememberManual(pos, req)
	err = s.applyManual(pos, req, align.Inches(s.sess.rimIn), what)
	s.saveJobLocked()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, s.hub.Frame())
}

// SensorSample is the open protocol for sensor heads — an ESP32 with an
// inclinometer, a laser toe gauge with a serial port, anything. One JSON object
// per reading, or an array of them, POSTed to /api/live/sample. Angles in
// degrees with the program's sign conventions: camber positive with the top of
// the wheel outboard, toe positive toe-in.
type SensorSample struct {
	Source string   `json:"source"`
	Name   string   `json:"name,omitempty"`
	Wheel  string   `json:"wheel"`
	Camber *float64 `json:"camber,omitempty"`
	Toe    *float64 `json:"toe,omitempty"`
	Caster *float64 `json:"caster,omitempty"`
}

func (s *Server) liveSample(w http.ResponseWriter, r *http.Request) {
	body := http.MaxBytesReader(w, r.Body, 1<<18)
	var raw json.RawMessage
	if err := json.NewDecoder(body).Decode(&raw); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var batch []SensorSample
	if t := strings.TrimSpace(string(raw)); strings.HasPrefix(t, "[") {
		if err := json.Unmarshal(raw, &batch); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	} else {
		var one SensorSample
		if err := json.Unmarshal(raw, &one); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		batch = []SensorSample{one}
	}
	for _, smp := range batch {
		id := strings.TrimSpace(smp.Source)
		if id == "" {
			writeErr(w, http.StatusBadRequest, errors.New(i18n.T("поле source обязательно: по нему датчик виден в строке состояния")))
			return
		}
		pos, err := parseWheel(smp.Wheel)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		name := smp.Name
		if name == "" {
			name = i18n.F("Датчик %s", id)
		}
		s.hub.Touch(live.SourceInfo{ID: "sensor:" + id, Kind: "sensor", Name: name, Wheel: pos.String()})
		if err := s.hub.Push(live.Input{Wheel: pos, Camber: smp.Camber, Toe: smp.Toe, Source: "sensor:" + id}); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if smp.Caster != nil {
			if err := s.hub.PushSweep(live.SweepInput{Wheel: pos, Caster: *smp.Caster, Source: "sensor:" + id}); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "accepted": len(batch)})
}

// pushResult puts a complete one-shot measurement on the live screen: every
// wheel's camber and geometric toe, and caster where it was measured.
func (s *Server) pushResult(res align.Result, source, name string) {
	s.hub.Clear(source)
	s.hub.Touch(live.SourceInfo{ID: source, Kind: source, Name: name})
	for _, p := range align.AllPositions {
		w, ok := res.Wheels[p.String()]
		if !ok {
			continue
		}
		in := live.Input{Wheel: p, Instant: true, Source: source}
		c, t := w.Camber.Deg(), w.ToeGeometric.Deg()
		if !w.NoCamber {
			in.Camber = &c
		}
		if !w.NoToe {
			in.Toe = &t
		}
		_ = s.hub.Push(in)
		if w.Caster != nil && p.IsFront() {
			si := live.SweepInput{Wheel: p, Caster: w.Caster.Deg(), Source: source}
			if w.SAI != nil {
				v := w.SAI.Deg()
				si.SAI = &v
			}
			_ = s.hub.PushSweep(si)
		}
	}
	// One axle on its own: what is known of its toe is the sum.
	for _, a := range []struct {
		front bool
		l     align.Position
		axle  align.AxleResult
	}{{true, align.FL, res.Front}, {false, align.RL, res.Rear}} {
		l, okL := res.Wheels[a.l.String()]
		r, okR := res.Wheels[a.l.Opposite().String()]
		if one := okL && okR && !l.NoToe && !r.NoToe; !one && !a.axle.NoTotalToe {
			_ = s.hub.PushTotalToe(a.front, a.axle.TotalToe.Deg(), source)
		}
	}
}

func (s *Server) liveClear(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source string `json:"source"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&req)
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	s.hub.Clear(req.Source)
	// The typed-in numbers go with the readings they made: left in the form,
	// they would be back on the screen after a restart.
	ss := s.sess
	if req.Source == "" || req.Source == manualSource {
		ss.manual, ss.axles = map[string]ManualLiveRequest{}, map[string]AxleRequest{}
	}
	if req.Source == "" || req.Source == printoutSource {
		ss.printout = nil
		s.hub.RemoveSource(printoutSource)
	}
	if req.Source == "" || req.Source == opticalSource {
		ss.optical, ss.opticalAt = nil, time.Time{}
	}
	s.saveJobLocked()
	writeJSON(w, http.StatusOK, s.hub.Frame())
}

// SimRequest drives the demonstration car.
type SimRequest struct {
	Action string  `json:"action"` // start | stop | restart | auto_on | auto_off | adjust
	Key    string  `json:"key,omitempty"`
	Delta  float64 `json:"delta,omitempty"`
}

func (s *Server) simControl(w http.ResponseWriter, r *http.Request) {
	var req SimRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	switch req.Action {
	case "start":
		s.sim.Start()
	case "stop":
		// The car on the stand comes back by itself, with everything measured
		// on it; the demonstration's snapshots go with the demonstration.
		s.sim.Stop()
		s.sess.mu.Lock()
		s.sess.demoBefore, s.sess.demoAfter = nil, nil
		s.sess.mu.Unlock()
	case "restart":
		s.sim.Restart()
		s.sim.Start()
	case "auto_on":
		s.sim.Start()
		s.sim.SetAuto(true)
	case "auto_off":
		s.sim.SetAuto(false)
	case "adjust":
		if req.Delta == 0 || req.Delta > 2 || req.Delta < -2 {
			writeErr(w, http.StatusBadRequest, errors.New(i18n.T("шаг регулировки должен быть от −2° до +2°")))
			return
		}
		if err := s.sim.Adjust(req.Key, req.Delta); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	default:
		writeErr(w, http.StatusBadRequest, errors.New(i18n.F("неизвестное действие %q", req.Action)))
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"running": s.sim.Running(), "auto": s.sim.Auto()})
}

// liveSnapshot freezes the current readings as the "before" or "after" state.
func (s *Server) liveSnapshot(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label string `json:"label"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Label != "before" && req.Label != "after" {
		writeErr(w, http.StatusBadRequest, errors.New(i18n.T("снимок бывает «before» или «after»")))
		return
	}
	res, err := s.hub.Result()
	if err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	cfg := s.hub.Config()
	snap := &Snapshot{Label: req.Label, Time: time.Now(), Result: res, Demo: s.sim.Running(),
		Report: specs.CompareAt(res, cfg.Limits, cfg.RimDiameterMM)}

	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	// By what the snapshot is of, not by what is on the screen now: the
	// demonstration may have ended since.
	before, after := &s.sess.before, &s.sess.after
	if snap.Demo {
		before, after = &s.sess.demoBefore, &s.sess.demoAfter
	}
	if req.Label == "before" {
		*before = snap
	} else {
		*after = snap
	}
	if !snap.Demo {
		s.saveJobLocked()
	}
	writeJSON(w, http.StatusOK, snap)
}

// withReport is a snapshot with its verdict worked out now: against the
// tolerances in force, in the language in use and at the rim known now, any of
// which may differ from when it was taken or kept on disk.
func withReport(sn *Snapshot, cfg live.Config) *Snapshot {
	if sn == nil {
		return nil
	}
	c := *sn
	c.Report = specs.CompareAt(c.Result, cfg.Limits, cfg.RimDiameterMM)
	return &c
}

// ReportView is everything the report page shows.
type ReportView struct {
	Session SessionView `json:"session"`
	Before  *Snapshot   `json:"before,omitempty"`
	After   *Snapshot   `json:"after,omitempty"`
}

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	view := s.applySessionLocked()
	cfg := s.hub.Config()
	before, after := s.snapsLocked()
	writeJSON(w, http.StatusOK, ReportView{Session: view, Before: withReport(*before, cfg), After: withReport(*after, cfg)})
}

func (s *Server) suspensions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"front": suspension.For(suspension.AxleFront),
		"rear":  suspension.For(suspension.AxleRear),
		"all":   suspension.All(),
	})
}
