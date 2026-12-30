package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/AristarhUcolov/wheel-alignment/internal/align"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
	"github.com/AristarhUcolov/wheel-alignment/internal/live"
	"github.com/AristarhUcolov/wheel-alignment/internal/measure"
)

// Two more ways readings get in by hand: total toe measured straight across an
// axle, and the sheet another alignment machine printed.

const (
	axleFront = "front"
	axleRear  = "rear"
)

// AxleRequest is an axle's total toe measured across the car with a tape or a
// toe bar: between two marks on the tyres or the rims, first ahead of the wheel
// centres and then, the car rolled until the marks are behind, once more.
//
// It is one number for the axle. It cannot say which wheel is out, and so not
// whether the steering wheel will be straight — but it takes no strings, it is
// how the toe of trucks and of old cars was always set, and on an axle where
// both wheels are set by one tie rod it is all there is to know.
type AxleRequest struct {
	Axle    string   `json:"axle"` // "front" or "rear"
	FrontMM *float64 `json:"front_mm,omitempty"`
	RearMM  *float64 `json:"rear_mm,omitempty"`
	// SpanMM is the diameter of the circle the marks go round; the rim's when
	// left out, and 0 when it is another one that is not known yet. While the
	// size is missing, the numbers wait in the form.
	SpanMM *float64 `json:"span_mm,omitempty"`
	// Off keeps the numbers in the form without using them: the person has
	// gone over to the strings.
	Off bool      `json:"off,omitempty"`
	At  time.Time `json:"at,omitzero"`
}

func (a AxleRequest) empty() bool { return a.FrontMM == nil && a.RearMM == nil && a.SpanMM == nil }

func (s *Server) liveAxle(w http.ResponseWriter, r *http.Request) {
	var req AxleRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("%s: %w", i18n.T("не удалось прочитать замер"), err))
		return
	}
	if req.Axle != axleFront && req.Axle != axleRear {
		writeErr(w, http.StatusBadRequest, errors.New(i18n.F("неизвестная ось %q (нужно front или rear)", req.Axle)))
		return
	}
	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	ss := s.sess
	if ss.axles == nil {
		ss.axles = map[string]AxleRequest{}
	}
	req.At = time.Now()
	if req.empty() {
		delete(ss.axles, req.Axle)
	} else {
		ss.axles[req.Axle] = req
	}
	err := s.applyAxle(req, align.Inches(ss.rimIn))
	s.saveJobLocked()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, s.hub.Frame())
}

// applyAxle puts an axle's total toe on the screen, or takes it off when it
// cannot be worked out or is not to be used.
func (s *Server) applyAxle(req AxleRequest, rimMM float64) error {
	front := req.Axle == axleFront
	if req.Off || req.FrontMM == nil || req.RearMM == nil {
		s.hub.ClearTotalToe(front, manualSource)
		return nil
	}
	span := rimMM
	if req.SpanMM != nil {
		span = *req.SpanMM
	}
	if span <= 0 {
		s.hub.ClearTotalToe(front, manualSource)
		return nil
	}
	a, err := measure.PlateToe{FrontMM: *req.FrontMM, RearMM: *req.RearMM, SpanMM: span}.TotalToe()
	if err == nil {
		s.hub.Touch(manualInfo)
		err = s.hub.PushTotalToe(front, a.Deg(), manualSource)
	}
	if err != nil {
		s.hub.ClearTotalToe(front, manualSource)
	}
	return err
}

// printoutSource and printoutName are how a typed-in sheet appears on the live
// screen.
const printoutSource = "printout"

var printoutName = i18n.N("Распечатка со стенда")

// PrintoutWheel is one wheel's line on the sheet, in degrees.
type PrintoutWheel struct {
	Camber *float64 `json:"camber,omitempty"`
	Toe    *float64 `json:"toe,omitempty"`
	Caster *float64 `json:"caster,omitempty"`
	SAI    *float64 `json:"sai,omitempty"`
}

// PrintoutRequest is what an alignment machine at a workshop printed: to see
// what its figures mean, what they say about the car and what to do about them,
// or to go on from them. Toe is taken the way such sheets give it — the rear
// wheels' from the car's centreline, the front wheels' from the rear axle's
// thrust line. The request is the whole sheet and replaces the one before.
type PrintoutRequest struct {
	Wheels map[string]PrintoutWheel `json:"wheels,omitempty"`
	// Total toe, for sheets that give nothing but that for an axle.
	FrontTotalToe *float64 `json:"front_total_toe,omitempty"`
	RearTotalToe  *float64 `json:"rear_total_toe,omitempty"`
	// ToeRimIn is given when the sheet has toe in millimetres: the rim the
	// angles above have been worked out for.
	ToeRimIn float64   `json:"toe_rim_in,omitempty"`
	At       time.Time `json:"at,omitzero"`
}

func (p PrintoutRequest) empty() bool {
	for _, w := range p.Wheels {
		if w != (PrintoutWheel{}) {
			return false
		}
	}
	return p.FrontTotalToe == nil && p.RearTotalToe == nil
}

// atRim is the sheet with another rim: the millimetres on the paper stay what
// they are, and the angles they stand for change. A sheet in degrees has
// nothing to do with the rim.
func (p PrintoutRequest) atRim(in float64) PrintoutRequest {
	if p.ToeRimIn == 0 || in == 0 || in == p.ToeRimIn {
		return p
	}
	at := func(v *float64) *float64 {
		if v == nil {
			return nil
		}
		a := align.ToeAngleFromMM(align.Deg(*v).ToeMM(align.Inches(p.ToeRimIn)), align.Inches(in)).Deg()
		return &a
	}
	wheels := map[string]PrintoutWheel{}
	for k, w := range p.Wheels {
		w.Toe = at(w.Toe)
		wheels[k] = w
	}
	p.Wheels, p.FrontTotalToe, p.RearTotalToe, p.ToeRimIn = wheels, at(p.FrontTotalToe), at(p.RearTotalToe), in
	return p
}

func (s *Server) livePrintout(w http.ResponseWriter, r *http.Request) {
	var req PrintoutRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("%s: %w", i18n.T("не удалось прочитать замер"), err))
		return
	}
	if req.ToeRimIn != 0 && !isRim(req.ToeRimIn) {
		writeErr(w, http.StatusBadRequest, errBadRim)
		return
	}
	wheels := map[string]PrintoutWheel{}
	for k, v := range req.Wheels {
		pos, err := parseWheel(k)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if v != (PrintoutWheel{}) {
			wheels[pos.String()] = v
		}
	}
	req.Wheels, req.At = wheels, time.Now()

	s.sess.mu.Lock()
	defer s.sess.mu.Unlock()
	req = req.atRim(s.sess.rimIn)
	s.sess.printout = &req
	if req.empty() {
		s.sess.printout = nil
	}
	err := s.applyPrintout(req)
	s.saveJobLocked()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, s.hub.Frame())
}

// reapplyPrintout puts the toe of a sheet printed in millimetres right after
// the size of the rim has become known or changed. What has been measured since
// stays on the screen. The caller holds s.sess.mu.
func (s *Server) reapplyPrintout() {
	was := s.sess.printout
	if was == nil {
		return
	}
	p := was.atRim(s.sess.rimIn)
	if p.ToeRimIn == was.ToeRimIn {
		return
	}
	s.sess.printout = &p
	for k, w := range p.Wheels {
		if pos, err := parseWheel(k); err == nil && w.Toe != nil && s.hub.Has(printoutSource, pos, live.WhatToe) {
			_ = s.hub.Push(live.Input{Wheel: pos, Toe: w.Toe, ToeFromThrust: true, Instant: true, Source: printoutSource})
		}
	}
	for front, v := range map[bool]*float64{true: p.FrontTotalToe, false: p.RearTotalToe} {
		if v != nil && s.hub.HasTotalToe(printoutSource, front) {
			_ = s.hub.PushTotalToe(front, *v, printoutSource)
		}
	}
}

// applyPrintout puts a sheet on the live screen in place of the one before. A
// number no wheel can have is left out and reported; the rest is shown.
func (s *Server) applyPrintout(req PrintoutRequest) error {
	s.hub.Clear(printoutSource)
	if req.empty() {
		s.hub.RemoveSource(printoutSource)
		return nil
	}
	s.hub.Touch(live.SourceInfo{ID: printoutSource, Kind: "printout", Name: printoutName})
	var firstErr error
	note := func(p align.Position, err error) {
		if err != nil && firstErr == nil {
			firstErr = fmt.Errorf("%s: %w", p.Label(), err)
		}
	}
	for _, p := range align.AllPositions {
		w, ok := req.Wheels[p.String()]
		if !ok {
			continue
		}
		if w.Camber != nil {
			note(p, s.hub.Push(live.Input{Wheel: p, Camber: w.Camber, Instant: true, Source: printoutSource}))
		}
		if w.Toe != nil {
			note(p, s.hub.Push(live.Input{Wheel: p, Toe: w.Toe, ToeFromThrust: true, Instant: true, Source: printoutSource}))
		}
		switch {
		case w.Caster != nil:
			note(p, s.hub.PushSweep(live.SweepInput{Wheel: p, Caster: *w.Caster, SAI: w.SAI, Source: printoutSource}))
		case w.SAI != nil:
			note(p, i18n.Err("поперечный наклон оси вводится вместе с кастером"))
		}
	}
	for _, a := range []struct {
		front bool
		v     *float64
	}{{true, req.FrontTotalToe}, {false, req.RearTotalToe}} {
		if a.v == nil {
			continue
		}
		if err := s.hub.PushTotalToe(a.front, *a.v, printoutSource); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
