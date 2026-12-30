package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/desktop"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/live"
	"github.com/AristarhUcolov/wheel-alignment/internal/specs"
	"github.com/AristarhUcolov/wheel-alignment/internal/suspension"
)

// The job: the car on the stand and everything the person has entered for it —
// which car, its suspension and rim, the typed-in readings, the before and
// after snapshots, the preparation checklist, the plate number for the report.
//
// It is kept in session.json in the data directory and written on every
// change, so closing the program, a flat laptop battery or a restart the next
// morning loses nothing: the program opens where the person left off. That goes
// for a phone's or a camera's finished readings too: the phone has moved on to
// the next wheel and will not send them again.
//
// A job that is over goes to the journal: see jobs.go.

// jobFile is the name of the job's file in the data directory.
const jobFile = "session.json"

// ReportMeta is what the report asks for that no sensor knows.
type ReportMeta struct {
	Plate string `json:"plate,omitempty"`
	Odo   string `json:"odo,omitempty"`
	Who   string `json:"who,omitempty"`
}

// savedSnapshot is a snapshot as kept on disk: the measurement only. The
// verdict is worked out again whenever the report is shown, against the
// tolerances and in the language in use then.
type savedSnapshot struct {
	Label  string       `json:"label"`
	Time   time.Time    `json:"time"`
	Result align.Result `json:"result"`
}

type savedJob struct {
	// Version 1 had 15″ for the rim where nobody had said what it was; since
	// version 2 it is left out then.
	Version int       `json:"version"`
	ID      string    `json:"id,omitempty"`
	Started time.Time `json:"started,omitzero"`
	Updated time.Time `json:"updated,omitzero"`
	// Vehicle is the car's name as it was then: an entry of the person's own
	// may be gone by the time the journal is read.
	Vehicle string `json:"vehicle,omitempty"`

	SpecID          string  `json:"spec_id,omitempty"`
	FrontSuspension string  `json:"front_suspension,omitempty"`
	RearSuspension  string  `json:"rear_suspension,omitempty"`
	RimDiameterIn   float64 `json:"rim_diameter_in,omitempty"`
	TrackFrontMM    float64 `json:"track_front_mm,omitempty"`
	TrackRearMM     float64 `json:"track_rear_mm,omitempty"`
	Scope           string  `json:"scope,omitempty"`

	Before *savedSnapshot `json:"before,omitempty"`
	After  *savedSnapshot `json:"after,omitempty"`

	Manual    map[string]ManualLiveRequest `json:"manual,omitempty"`
	Axles     map[string]AxleRequest       `json:"axles,omitempty"`
	Printout  *PrintoutRequest             `json:"printout,omitempty"`
	Optical   *align.Result                `json:"optical,omitempty"`
	OpticalAt time.Time                    `json:"optical_at,omitzero"`
	Kept      []live.Kept                  `json:"kept,omitempty"`

	Box    map[string]string `json:"box,omitempty"`
	Checks map[string]bool   `json:"checks,omitempty"`
	Report ReportMeta        `json:"report"`
	Notes  map[string]string `json:"notes,omitempty"`
}

// worth reports whether there is anything in the job to come back for. A car
// chosen and ticks in a checklist are not.
func (j savedJob) worth() bool {
	return j.Before != nil || j.After != nil || len(j.Manual) > 0 || len(j.Axles) > 0 || j.Printout != nil ||
		j.Optical != nil || len(j.Kept) > 0 || j.Report.Plate != ""
}

// measured reports whether a result holds any angle at all.
func measured(r align.Result) bool {
	return len(r.Wheels) > 0 || !r.Front.NoTotalToe && r.Front.TotalToe != 0 || !r.Rear.NoTotalToe && r.Rear.TotalToe != 0
}

func toSaved(sn *Snapshot) *savedSnapshot {
	if sn == nil {
		return nil
	}
	return &savedSnapshot{Label: sn.Label, Time: sn.Time, Result: sn.Result}
}

func fromSaved(sn *savedSnapshot) *Snapshot {
	if sn == nil || !measured(sn.Result) {
		return nil
	}
	return &Snapshot{Label: sn.Label, Time: sn.Time, Result: sn.Result}
}

// jobLocked is the job as it stands now. The caller holds s.sess.mu.
func (s *Server) jobLocked() savedJob {
	ss := s.sess
	j := savedJob{
		Version: 2, ID: ss.id, Started: ss.started, SpecID: ss.specID,
		FrontSuspension: string(ss.frontSusp), RearSuspension: string(ss.rearSusp),
		RimDiameterIn: ss.rimIn, TrackFrontMM: ss.trackF, TrackRearMM: ss.trackR, Scope: string(ss.scope),
		Before: toSaved(ss.before), After: toSaved(ss.after),
		Manual: ss.manual, Axles: ss.axles, Printout: ss.printout, Optical: ss.optical, OpticalAt: ss.opticalAt,
		Kept: s.hub.Kept(manualSource, printoutSource, opticalSource),
		Box:  ss.box, Checks: ss.checks, Report: ss.report, Notes: ss.notes,
	}
	if sp, ok := s.db.Get(ss.specID); ok {
		j.Vehicle = sp.Title()
	}
	if ss.id == "" && j.worth() {
		ss.started = time.Now()
		ss.id = newJobID(ss.started)
		j.ID, j.Started = ss.id, ss.started
	}
	// The date of the last change, not of the last look: a job opened from
	// the journal to print its sheet once more is still last year's job.
	if b, err := json.Marshal(j); err == nil && string(b) != ss.content {
		ss.content, ss.updated = string(b), time.Now()
	}
	j.Updated = ss.updated
	return j
}

// saveJobLocked writes the job file, if there is anything new to write. The
// caller holds s.sess.mu. A failure is logged, not returned: the measurement on
// screen matters more than its copy.
func (s *Server) saveJobLocked() {
	ss := s.sess
	if ss.path == "" {
		return
	}
	j := s.jobLocked()
	if ss.written == ss.content {
		return
	}
	if err := writeFile(ss.path, j); err != nil {
		log.Printf("работа не сохранена: %v", err)
		return
	}
	ss.written = ss.content
}

// writeFile puts something into a file as JSON.
func writeFile(path string, what any) error {
	b, err := json.MarshalIndent(what, "", "  ")
	if err != nil {
		return err
	}
	return desktop.WriteFile(path, append(b, '\n'), 0o644)
}

func readJob(path string) (savedJob, error) {
	var j savedJob
	b, err := desktop.ReadFile(path)
	if err != nil {
		return j, err
	}
	err = json.Unmarshal(b, &j)
	return j, err
}

// loadJob reads the job file kept in dir and puts it back on screen: the car,
// and the readings taken of it. A missing or damaged file starts an empty job —
// never a reason to refuse to start. A damaged one is put aside, not written
// over: somebody may still get their numbers out of it.
func (s *Server) loadJob(dir string) {
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	ss := s.sess
	ss.path, ss.written = "", ""
	if dir == "" {
		return
	}
	ss.path = filepath.Join(dir, jobFile)
	j, err := readJob(ss.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return
	case err != nil:
		log.Printf("файл работы повреждён, начинаю с чистого листа: %v", err)
		_ = os.Rename(ss.path, ss.path+".damaged")
		return
	}
	s.restoreLocked(j)
}

// blank is a job with nothing in it yet.
func (ss *session) blank() {
	ss.id, ss.started, ss.updated, ss.content = "", time.Time{}, time.Time{}, ""
	ss.turn = strconv.FormatInt(time.Now().UnixNano(), 36)
	ss.specID, ss.frontSusp, ss.rearSusp, ss.scope = "", "", "", live.ScopeAll
	ss.rimIn, ss.trackF, ss.trackR = 0, 0, 0
	ss.before, ss.after, ss.demoBefore, ss.demoAfter = nil, nil, nil, nil
	ss.manual, ss.axles, ss.printout = map[string]ManualLiveRequest{}, map[string]AxleRequest{}, nil
	ss.optical, ss.opticalAt = nil, time.Time{}
	ss.box, ss.checks, ss.report, ss.notes = nil, nil, ReportMeta{}, nil
}

// rimIsAGuess reports whether the rim in a job of version 1 is one it put there
// itself: 15″ where the entry of the car says nothing, or the rim a class of
// cars used to have. A person may have meant the same figure, but to be asked
// once more costs them two digits, and a wrong rim costs half as much toe
// again. Where millimetres have been typed in for a car it stays: the angles on
// the screen have been worked out with it, and it is mostly near enough —
// except for a truck or a bus, which has no such rims.
func (j savedJob) rimIsAGuess(sp specs.Spec) bool {
	class := sp.Source.Kind == specs.SourceClassGuidance && (j.RimDiameterIn == 13 || j.RimDiameterIn == 16)
	if sp.RimDiameterIn > 0 || j.RimDiameterIn != 15 && !class {
		return false
	}
	if sp.Class == specs.ClassTruck || sp.Class == specs.ClassBus {
		return true
	}
	for _, m := range j.Manual {
		if m.ToeFrontMM != nil || m.ToeRearMM != nil {
			return false
		}
	}
	return true
}

// restoreLocked makes a job read from a file the current one. The caller holds
// s.sess.mu.
func (s *Server) restoreLocked(j savedJob) {
	ss := s.sess
	ss.blank()
	if jobIDRe.MatchString(j.ID) {
		ss.id, ss.started = j.ID, j.Started
	}
	sp, ok := s.db.Get(j.SpecID)
	if ok || j.SpecID == "" {
		ss.specID = j.SpecID
	}
	if suspension.Validate(suspension.Type(j.FrontSuspension), suspension.AxleFront) == nil {
		ss.frontSusp = suspension.Type(j.FrontSuspension)
	}
	if suspension.Validate(suspension.Type(j.RearSuspension), suspension.AxleRear) == nil {
		ss.rearSusp = suspension.Type(j.RearSuspension)
	}
	if isRim(j.RimDiameterIn) && !(j.Version < 2 && j.rimIsAGuess(sp)) {
		ss.rimIn = j.RimDiameterIn
	}
	if sc := live.Scope(j.Scope); sc.Valid() {
		ss.scope = sc
	}
	ss.trackF, ss.trackR = max(0, j.TrackFrontMM), max(0, j.TrackRearMM)
	ss.before, ss.after = fromSaved(j.Before), fromSaved(j.After)
	ss.box, ss.checks, ss.report, ss.notes = j.Box, j.Checks, j.Report, j.Notes
	s.applySessionLocked()

	// The readings go back in the order they were taken, so that what is on
	// screen for a wheel is the last one, as it was before.
	type reading struct {
		at  time.Time
		put func()
	}
	var rs []reading
	add := func(at time.Time, put func()) { rs = append(rs, reading{at, put}) }

	rimMM := align.Inches(ss.rimIn)
	for w, req := range j.Manual {
		pos, err := parseWheel(w)
		if err != nil {
			continue
		}
		req.Wheel, req.Replace = pos.String(), false
		ss.manual[pos.String()] = req
		for _, q := range []struct {
			what live.What
			at   time.Time
		}{{live.WhatCamber, req.CamberAt}, {live.WhatToe, req.ToeAt}, {live.WhatCaster, req.CasterAt}} {
			add(q.at, func() { _ = s.applyManual(pos, req, rimMM, q.what) })
		}
	}
	for _, axle := range []string{axleFront, axleRear} {
		if req, ok := j.Axles[axle]; ok {
			req.Axle = axle
			ss.axles[axle] = req
			add(req.At, func() { _ = s.applyAxle(req, rimMM) })
		}
	}
	if j.Optical != nil && len(j.Optical.Wheels) > 0 {
		ss.optical, ss.opticalAt = j.Optical, j.OpticalAt
		add(j.OpticalAt, func() { s.pushResult(*j.Optical, opticalSource, opticalName) })
	}
	if p := j.Printout; p != nil && !p.empty() {
		ss.printout = p
		add(p.At, func() { _ = s.applyPrintout(*p) })
	}
	for _, k := range j.Kept {
		add(k.At, func() { s.hub.RestoreKept([]live.Kept{k}) })
	}
	sort.SliceStable(rs, func(a, b int) bool { return rs[a].at.Before(rs[b].at) })
	for _, r := range rs {
		r.put()
	}
	// Taken note of as it is, so that putting it back does not count as a
	// change.
	s.jobLocked()
	if !j.Updated.IsZero() {
		ss.updated = j.Updated
	}
}

// opticalSource and opticalName are how the photo measurement appears on the
// live screen.
const opticalSource = "optical"

var opticalName = i18n.N("Камера и мишени")

// JobRequest changes the parts of the job only the interface reads: the
// preparation checklist, the string-line squareness inputs, the report's
// header, and notes — the steering-lock angles, the road test. Each field
// sent replaces the stored one.
type JobRequest struct {
	Checks *map[string]bool   `json:"checks"`
	Box    *map[string]string `json:"box"`
	Report *ReportMeta        `json:"report"`
	Notes  *map[string]string `json:"notes"`
}

// Limits on what the interface may store per job: a checklist of a few dozen
// items and a plate number fit many times over.
const (
	maxJobChecks = 400
	maxJobKey    = 200
	maxJobText   = 300
	maxJobNotes  = 32
)

func (s *Server) setJob(w http.ResponseWriter, r *http.Request) {
	var req JobRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("%s: %w", i18n.T("не удалось прочитать запрос"), err))
		return
	}
	tooLong := errors.New(i18n.T("слишком длинное значение"))
	if req.Checks != nil {
		if len(*req.Checks) > maxJobChecks {
			writeErr(w, http.StatusRequestEntityTooLarge, tooLong)
			return
		}
		for k := range *req.Checks {
			if len(k) > maxJobKey {
				writeErr(w, http.StatusBadRequest, tooLong)
				return
			}
		}
	}
	if req.Box != nil {
		if len(*req.Box) > 8 {
			writeErr(w, http.StatusBadRequest, tooLong)
			return
		}
		for k, v := range *req.Box {
			if len(k) > 8 || len(v) > 40 {
				writeErr(w, http.StatusBadRequest, tooLong)
				return
			}
		}
	}
	if req.Notes != nil {
		if len(*req.Notes) > maxJobNotes {
			writeErr(w, http.StatusBadRequest, tooLong)
			return
		}
		for k, v := range *req.Notes {
			if len(k) > 40 || len(v) > maxJobText {
				writeErr(w, http.StatusBadRequest, tooLong)
				return
			}
		}
	}
	if m := req.Report; m != nil {
		for _, v := range []string{m.Plate, m.Odo, m.Who} {
			if len(v) > maxJobText {
				writeErr(w, http.StatusBadRequest, tooLong)
				return
			}
		}
	}

	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	ss := s.sess
	if req.Checks != nil {
		ss.checks = map[string]bool{}
		for k, v := range *req.Checks {
			if v {
				ss.checks[k] = true
			}
		}
	}
	if req.Box != nil {
		ss.box = map[string]string{}
		for k, v := range *req.Box {
			if v = strings.TrimSpace(v); v != "" {
				ss.box[k] = v
			}
		}
	}
	if req.Notes != nil {
		ss.notes = map[string]string{}
		for k, v := range *req.Notes {
			if v = strings.TrimSpace(v); v != "" {
				ss.notes[k] = v
			}
		}
	}
	if req.Report != nil {
		ss.report = ReportMeta{
			Plate: strings.TrimSpace(req.Report.Plate),
			Odo:   strings.TrimSpace(req.Report.Odo),
			Who:   strings.TrimSpace(req.Report.Who),
		}
	}
	s.saveJobLocked()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// clearStand takes the car off the stand: its readings leave the screen, and the
// phones and the live camera forget its wheels. Camera and phone calibrations
// stay — they belong to the equipment, not to the car. The demonstration stops.
func (s *Server) clearStand() {
	s.sim.Stop()
	s.hub.NewCar(manualSource, printoutSource, opticalSource)
	lo := s.optLive
	lo.mu.Lock()
	lo.resetLocked()
	lo.mu.Unlock()
	if s.phone != nil {
		s.phone.NewCar()
	}
}

// newJob starts the next car. The previous one, with every reading and
// snapshot, goes to the journal; should that fail, it stays where it is.
func (s *Server) newJob(w http.ResponseWriter, r *http.Request) {
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	prev, err := s.archiveLocked()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.clearStand()
	s.sess.blank()
	view := s.applySessionLocked()
	view.Previous = prev
	s.saveJobLocked()
	writeJSON(w, http.StatusOK, view)
}

// rememberManual keeps a wheel's typed-in readings as the form shows them, and
// says which of them the request changes. A request with Replace is the whole
// form; one without (a photo's camber sent to the screen, a script) changes only
// what it carries. The caller holds s.sess.mu.
func (s *Server) rememberManual(pos align.Position, req ManualLiveRequest) live.What {
	ss := s.sess
	if ss.manual == nil {
		ss.manual = map[string]ManualLiveRequest{}
	}
	old := ss.manual[pos.String()]
	now := time.Now()
	if req.Sweep != nil {
		out, in, half := req.Sweep.CamberOut, req.Sweep.CamberIn, req.Sweep.HalfSweepDeg
		req.SweepOut, req.SweepIn, req.HalfSweep = &out, &in, &half
		req.Sweep = nil
	}
	var what live.What
	if req.Replace {
		if !sameCamber(old, req) {
			what |= live.WhatCamber
		}
		if !sameToe(old, req) {
			what |= live.WhatToe
		}
		if !sameSweep(old, req) {
			what |= live.WhatCaster
		}
		req.CamberAt, req.ToeAt, req.CasterAt = old.CamberAt, old.ToeAt, old.CasterAt
	} else {
		sent := req
		req = old
		if sent.Camber != nil {
			req.Camber, req.Camber180, req.Invert, req.CamberBy = sent.Camber, sent.Camber180, sent.Invert, ""
			what |= live.WhatCamber
		}
		if sent.ToeFrontMM != nil && sent.ToeRearMM != nil {
			req.ToeFrontMM, req.ToeRearMM, req.ToeSpanMM, req.StringInside = sent.ToeFrontMM, sent.ToeRearMM, sent.ToeSpanMM, sent.StringInside
			req.ToeBy = ""
			what |= live.WhatToe
		}
		if sent.SweepOut != nil && sent.SweepIn != nil {
			req.SweepOut, req.SweepIn, req.HalfSweep = sent.SweepOut, sent.SweepIn, sent.HalfSweep
			what |= live.WhatCaster
		}
	}
	if what&live.WhatCamber != 0 {
		req.CamberAt = now
	}
	if what&live.WhatToe != 0 {
		req.ToeAt = now
	}
	if what&live.WhatCaster != 0 {
		req.CasterAt = now
	}
	req.Wheel, req.Replace = pos.String(), false
	if req.empty() {
		delete(ss.manual, pos.String())
	} else {
		ss.manual[pos.String()] = req
	}
	return what
}

func same(a, b *float64) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

func sameCamber(a, b ManualLiveRequest) bool {
	return a.CamberBy == b.CamberBy && a.Invert == b.Invert && same(a.Camber, b.Camber) && same(a.Camber180, b.Camber180) &&
		same(a.PlumbTopMM, b.PlumbTopMM) && same(a.PlumbBottomMM, b.PlumbBottomMM) &&
		same(a.PlumbTop180MM, b.PlumbTop180MM) && same(a.PlumbBottom180MM, b.PlumbBottom180MM) && same(a.PlumbSpanMM, b.PlumbSpanMM)
}

func sameToe(a, b ManualLiveRequest) bool {
	return a.ToeBy == b.ToeBy && same(a.ToeFrontMM, b.ToeFrontMM) && same(a.ToeRearMM, b.ToeRearMM) &&
		a.ToeSpanMM == b.ToeSpanMM && a.StringInside == b.StringInside
}

func sameSweep(a, b ManualLiveRequest) bool {
	return same(a.SweepOut, b.SweepOut) && same(a.SweepIn, b.SweepIn) && same(a.HalfSweep, b.HalfSweep)
}

func (m ManualLiveRequest) empty() bool {
	return m.Camber == nil && m.Camber180 == nil && m.PlumbTopMM == nil && m.PlumbBottomMM == nil &&
		m.PlumbTop180MM == nil && m.PlumbBottom180MM == nil && m.PlumbSpanMM == nil &&
		m.ToeFrontMM == nil && m.ToeRearMM == nil &&
		m.SweepOut == nil && m.SweepIn == nil && m.Sweep == nil && !m.Invert && m.CamberBy == "" && m.ToeBy == ""
}

// applyManual puts one wheel's typed-in readings on the live screen — those
// asked for, so that a toe typed in does not bring back a camber the phone has
// measured since. What can be worked out from the fields filled in is shown;
// what no longer can leaves the screen.
func (s *Server) applyManual(pos align.Position, req ManualLiveRequest, rimMM float64, what live.What) error {
	// Each quantity on its own: a mistyped camber must not keep the toe of
	// the same wheel off the screen. A refused number leaves the screen too —
	// the old one is no longer what the form says.
	var clear live.What
	var firstErr error
	fail := func(err error, what live.What) {
		clear |= what
		if firstErr == nil {
			firstErr = err
		}
	}
	push := func(in live.Input, what live.What) {
		in.Wheel, in.Instant, in.Source = pos, true, manualSource
		if err := s.hub.Push(in); err != nil {
			fail(err, what)
		}
	}
	s.hub.Touch(manualInfo)

	camber, hasCamber, err := req.camber(rimMM)
	switch {
	case what&live.WhatCamber == 0:
	case err != nil:
		fail(err, live.WhatCamber)
	case hasCamber:
		v := camber.Deg()
		push(live.Input{Camber: &v}, live.WhatCamber)
	default:
		clear |= live.WhatCamber
	}

	var toe align.Angle
	hasToe := false
	if req.ToeBy != byTape && req.ToeFrontMM != nil && req.ToeRearMM != nil {
		toe, err = stringToe(*req.ToeFrontMM, *req.ToeRearMM, req.ToeSpanMM, req.StringInside, rimMM)
		switch {
		case err == nil:
			hasToe = true
		case errors.Is(err, errNoRim) && req.Replace:
			// The form is asking for the rim, and has the numbers meanwhile.
		default:
			fail(err, live.WhatToe&what)
		}
	}
	switch {
	case what&live.WhatToe == 0:
	case hasToe:
		v := toe.Deg()
		push(live.Input{Toe: &v}, live.WhatToe)
	default:
		clear |= live.WhatToe
	}

	// Caster is worked out with the straight-ahead camber, so a new camber
	// makes it a new caster too — if it is this form's caster on the screen.
	if what&live.WhatCaster == 0 && what&live.WhatCamber != 0 && s.hub.Has(manualSource, pos, live.WhatCaster) {
		what |= live.WhatCaster
	}
	if what&live.WhatCaster == 0 {
		if clear != 0 {
			s.hub.ClearWheel(manualSource, pos, clear)
		}
		return firstErr
	}

	sweep := req.Sweep
	if sweep == nil && req.SweepOut != nil && req.SweepIn != nil {
		half := 0.0
		if req.HalfSweep != nil {
			half = *req.HalfSweep
		}
		sweep = &SweepInput{CamberOut: *req.SweepOut, CamberIn: *req.SweepIn, HalfSweepDeg: half}
	}
	switch {
	case sweep != nil && !pos.IsFront():
		fail(errors.New(i18n.T("кастер меряется только на передних колёсах")), live.WhatCaster)
	case sweep != nil:
		half := sweep.HalfSweepDeg
		if half == 0 {
			half = 20
		}
		sw := measureSweep(sweep.CamberOut, sweep.CamberIn, half)
		if hasCamber {
			sw.CamberStraight, sw.HasStraight = camber, true
			sw.ToeStraight = toe
		}
		sol, err := sw.Solve(pos)
		if err != nil {
			fail(err, live.WhatCaster)
			break
		}
		si := live.SweepInput{Wheel: pos, Caster: sol.Caster.Deg(), Source: manualSource, Warnings: sol.Warnings}
		if sol.SAI != nil {
			v := sol.SAI.Deg()
			si.SAI = &v
		}
		if err := s.hub.PushSweep(si); err != nil {
			fail(err, live.WhatCaster)
		}
	default:
		clear |= live.WhatCaster
	}
	if clear != 0 {
		s.hub.ClearWheel(manualSource, pos, clear)
	}
	return firstErr
}

// reapplyManual works the typed-in millimetres out again after the rim diameter
// has changed — they are a different angle now — where they are what the screen
// shows. Millimetres that have been waiting for the rim, rimWas being 0, go on
// the screen now, unless the wheel has been measured with something else since.
// The caller holds s.sess.mu.
func (s *Server) reapplyManual(rimWas float64) {
	rimMM := align.Inches(s.sess.rimIn)
	waiting := func(typed time.Time, measured ...time.Time) bool {
		for _, at := range measured {
			if at.After(typed) {
				return false
			}
		}
		return rimWas == 0
	}
	for w, req := range s.sess.manual {
		pos, err := parseWheel(w)
		if err != nil {
			continue
		}
		var what live.What
		for _, q := range []struct {
			what live.What
			at   time.Time
		}{{live.WhatCamber, req.CamberAt}, {live.WhatToe, req.ToeAt}} {
			if s.hub.Has(manualSource, pos, q.what) || waiting(q.at, s.hub.TakenAt(pos, q.what)) {
				what |= q.what
			}
		}
		if what != 0 {
			_ = s.applyManual(pos, req, rimMM, what)
		}
	}
	for axle, req := range s.sess.axles {
		front, l := axle == axleFront, align.RL
		if front {
			l = align.FL
		}
		if s.hub.HasTotalToe(manualSource, front) ||
			waiting(req.At, s.hub.TakenAt(l, live.WhatToe), s.hub.TakenAt(l.Opposite(), live.WhatToe)) {
			_ = s.applyAxle(req, rimMM)
		}
	}
}
